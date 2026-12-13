// Package frontdoor is the build port: the one listener workstations connect to.
//
// It terminates TLS itself, with Kiln's own CA, and then does one of two things depending
// on what the client asked for in the TLS handshake (ALPN):
//
//   - "h2" is gRPC, i.e. docker buildx or buildctl. The client must present a certificate
//     that is enrolled and not revoked. The connection is then spliced, byte for byte, to
//     buildkitd's unix socket. Nothing is rewritten, so BuildKit's protocol cannot be broken
//     here. A tap reads each request before it is passed on, to learn which client started
//     which build and to refuse requests aimed at another client's build or session (see
//     tap.go); a refused request closes the connection.
//   - anything else is treated as HTTP/1.1 and reaches only the enrollment endpoints, which
//     need a one-time code instead of a certificate.
//
// BuildKit itself never listens on the network.
package frontdoor

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/http2"
	"google.golang.org/grpc/codes"

	"github.com/paulscode/kiln/daemon/internal/activity"
	"github.com/paulscode/kiln/daemon/internal/addresses"
	"github.com/paulscode/kiln/daemon/internal/clients"
	"github.com/paulscode/kiln/daemon/internal/model"
	"github.com/paulscode/kiln/daemon/internal/netaddr"
	"github.com/paulscode/kiln/daemon/internal/pki"
)

const (
	maxPending       = 256
	maxPendingPerKey = 16 // per address (IPv6: per /64), so one stranger cannot use them all
	handshakeTimeout = 10 * time.Second
	copyBufferSize   = 128 << 10
)

// Gate decides whether a build connection may be forwarded right now. When it may not, it
// gives the gRPC status code and message to answer the client with.
type Gate interface {
	Gate() (open bool, code codes.Code, reason string)
	// Held reports whether a hold of this kind (model.Pause*) is on.
	Held(kind string) bool
}

// Attributor learns which client connection asked for which build.
type Attributor interface {
	Attribute(ref, clientID string, connID uint64)
	ConnClosed(connID uint64)
	// Owner returns the client a recorded build belongs to, or "".
	Owner(ref string) string
}

type conn struct {
	id       uint64
	clientID string
	remote   string
	// client is what to read from and write to; tls is the same connection, kept for the
	// half-close. They differ when the first bytes were read to tell the protocol.
	client  net.Conn
	tls     *tls.Conn
	up      net.Conn
	in, out atomic.Int64
}

func (c *conn) close() {
	c.tls.Close()
	if c.up != nil {
		c.up.Close()
	}
}

type Door struct {
	addr     string
	upstream string // buildkitd unix socket
	ca       *pki.Authority
	clients  *clients.Registry
	gate     Gate
	attr     Attributor
	book     *addresses.Book
	act      *activity.Log
	log      *slog.Logger
	enroll   *enroller

	ln      net.Listener
	httpLn  *chanListener
	mu      sync.Mutex
	conns   map[uint64]*conn
	nextID  uint64
	totalIn atomic.Int64
	totalOu atomic.Int64

	rejectMu   sync.Mutex
	rejectSeen map[string]time.Time
	rejectLog  *activity.Throttle
	pending    chan struct{} // slots for connections not yet authenticated
	pendingBy  map[string]int
	claims     *claims
}

type Options struct {
	Addr     string
	Upstream string
	CA       *pki.Authority
	Clients  *clients.Registry
	Gate     Gate
	Attr     Attributor
	Book     *addresses.Book
	Activity *activity.Log
	Log      *slog.Logger
	// NodeName and Platform describe this node to the enrollment script.
	NodeName func() string
	Platform string
}

func New(o Options) *Door {
	d := &Door{
		addr: o.Addr, upstream: o.Upstream, ca: o.CA, clients: o.Clients, gate: o.Gate, attr: o.Attr,
		book: o.Book, act: o.Activity, log: o.Log,
		conns:      map[uint64]*conn{},
		rejectSeen: map[string]time.Time{},
		rejectLog:  activity.NewThrottle(20),
		pending:    make(chan struct{}, maxPending),
		pendingBy:  map[string]int{},
		claims:     newClaims(),
		httpLn:     newChanListener(),
	}
	d.enroll = newEnroller(o.CA, o.Clients, o.Book, o.NodeName, o.Platform, o.Log)
	return d
}

// Listen binds the build port.
func (d *Door) Listen() error {
	ln, err := net.Listen("tcp", d.addr)
	if err != nil {
		return fmt.Errorf("build port: %w", err)
	}
	d.ln = ln
	return nil
}

// Listening reports whether the build port is bound.
func (d *Door) Listening() bool { return d.ln != nil }

func (d *Door) tlsConfig() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		// Server preference: a client that offers http/1.1 at all (curl, a browser) is an
		// enrollment client. gRPC clients offer only h2.
		NextProtos: []string{"http/1.1", "h2"},
		ClientAuth: tls.VerifyClientCertIfGiven,
		GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
			cert, err := d.ca.ServerCertificate()
			if err != nil {
				return nil, err
			}
			return &tls.Config{
				MinVersion:   tls.VersionTLS12,
				NextProtos:   []string{"http/1.1", "h2"},
				ClientAuth:   tls.VerifyClientCertIfGiven,
				ClientCAs:    d.ca.Pool(),
				Certificates: []tls.Certificate{*cert},
			}, nil
		},
	}
}

// Serve accepts connections until ctx ends.
func (d *Door) Serve(ctx context.Context) error {
	if d.ln == nil {
		return errors.New("build port is not listening")
	}
	srv := &http.Server{
		Handler:           d.enroll.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          slog.NewLogLogger(d.log.Handler(), slog.LevelDebug),
	}
	// One request per connection: enrollment needs no more, and a kept-alive connection would
	// let a stranger hold it open indefinitely.
	srv.SetKeepAlivesEnabled(false)
	go func() { _ = srv.Serve(d.httpLn) }()
	go func() {
		<-ctx.Done()
		d.ln.Close()
		d.httpLn.Close()
		_ = srv.Close()
		d.mu.Lock()
		for _, c := range d.conns {
			c.close()
		}
		d.mu.Unlock()
	}()
	cfg := d.tlsConfig()
	for {
		raw, err := d.ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			// Anything else (out of file descriptors, say) passes: back off and keep serving
			// rather than take every running build down with the daemon.
			d.log.Warn("build port: accept failed", "error", err)
			time.Sleep(250 * time.Millisecond)
			continue
		}
		// At most maxPending connections may sit before authentication, and maxPendingPerKey
		// from one address; past that, new ones are closed at once rather than let a
		// stranger hold open file descriptors or crowd out enrolled workstations.
		key := netaddr.Key(remoteIP(raw.RemoteAddr()))
		d.rejectMu.Lock()
		full := d.pendingBy[key] >= maxPendingPerKey
		if !full {
			select {
			case d.pending <- struct{}{}:
				d.pendingBy[key]++
			default:
				full = true
			}
		}
		d.rejectMu.Unlock()
		if full {
			raw.Close()
			continue
		}
		go d.handle(ctx, raw, cfg, key)
	}
}

func remoteIP(addr net.Addr) string {
	host, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		return addr.String()
	}
	return host
}

func (d *Door) handle(ctx context.Context, raw net.Conn, cfg *tls.Config, key string) {
	var released bool
	release := func() {
		if !released {
			released = true
			d.rejectMu.Lock()
			if d.pendingBy[key]--; d.pendingBy[key] <= 0 {
				delete(d.pendingBy, key)
			}
			d.rejectMu.Unlock()
			<-d.pending
		}
	}
	defer release()
	if tc, ok := raw.(*net.TCPConn); ok {
		// Notice a workstation that vanished, so its build is canceled rather than orphaned.
		_ = tc.SetKeepAlive(true)
		_ = tc.SetKeepAlivePeriod(30 * time.Second)
	}
	tc := tls.Server(raw, cfg)
	hctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	err := tc.HandshakeContext(hctx)
	cancel()
	remote := remoteIP(raw.RemoteAddr())
	if err != nil {
		d.log.Debug("build port: TLS handshake failed", "remote", remote, "error", err)
		tc.Close()
		return
	}
	state := tc.ConnectionState()
	d.log.Debug("build port: connection", "remote", remote, "alpn", state.NegotiatedProtocol, "sni", state.ServerName,
		"clientCert", len(state.PeerCertificates) > 0, "tls", tls.VersionName(state.Version))
	var client net.Conn = tc
	proto := state.NegotiatedProtocol
	if proto == "" {
		// No ALPN at all. docker buildx's remote driver does this (it speaks HTTP/2 with
		// prior knowledge), so the first bytes decide: an HTTP/2 client opens with "PRI ".
		pc, isH2 := sniff(tc)
		if pc == nil {
			tc.Close()
			return
		}
		client, proto = pc, "http/1.1"
		if isH2 {
			proto = "h2"
		}
	}
	if proto != "h2" {
		d.httpLn.deliver(client)
		return
	}

	if len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 {
		d.reject(client, remote, "", codes.Unauthenticated, "kiln: a client certificate is required; enroll this workstation from the Kiln dashboard", "no client certificate")
		return
	}
	id, name, ok, why := d.clients.Authorize(pki.Fingerprint(state.PeerCertificates[0]))
	if !ok {
		d.reject(client, remote, id, codes.PermissionDenied, "kiln: this client certificate is not accepted: "+why, why+nameSuffix(name))
		return
	}
	if open, code, reason := d.gate.Gate(); !open {
		d.log.Debug("build port: gate closed", "remote", remote, "client", name, "reason", reason)
		refuse(client, code, reason)
		return
	}
	up, err := net.DialTimeout("unix", d.upstream, 5*time.Second)
	if err != nil {
		d.log.Warn("build port: cannot reach the build engine", "error", err)
		refuse(client, codes.Unavailable, "kiln: the build engine is not available, try again shortly")
		return
	}

	c := &conn{clientID: id, remote: remote, client: client, tls: tc, up: up}
	d.mu.Lock()
	d.nextID++
	c.id = d.nextID
	d.conns[c.id] = c
	d.mu.Unlock()
	// A revoke that landed while this connection was being set up could not see it to drop it.
	if _, _, still, _ := d.clients.Authorize(pki.Fingerprint(state.PeerCertificates[0])); !still {
		d.mu.Lock()
		delete(d.conns, c.id)
		d.mu.Unlock()
		up.Close()
		refuse(client, codes.PermissionDenied, "kiln: this client certificate is not accepted: it was revoked")
		return
	}
	d.clients.ConnOpened(id, remote)
	release() // authenticated: no longer counts against the pre-authentication limit
	// The handshake checked the certificate's dates; a connection must not outlive them.
	expiry := time.AfterFunc(time.Until(state.PeerCertificates[0].NotAfter), func() {
		d.log.Info("build port: closed a connection whose certificate expired", "client", name, "remote", remote)
		c.close()
	})
	defer expiry.Stop()

	d.splice(c)

	d.mu.Lock()
	delete(d.conns, c.id)
	d.mu.Unlock()
	d.attr.ConnClosed(c.id)
	d.clients.ConnClosed(id, c.in.Load(), c.out.Load())
}

func nameSuffix(name string) string {
	if name == "" {
		return ""
	}
	return " (" + name + ")"
}

// reject refuses a connection that failed authentication, and records it (at most once a
// minute per remote address, so a retrying client cannot flood the activity feed).
func (d *Door) reject(c net.Conn, remote, clientID string, code codes.Code, clientMsg, logMsg string) {
	refuse(c, code, clientMsg)
	key := netaddr.Key(remote)
	d.rejectMu.Lock()
	now := time.Now()
	last, seen := d.rejectSeen[key]
	fresh := !seen || now.Sub(last) > time.Minute
	if fresh {
		if len(d.rejectSeen) >= 4096 {
			// Bounded: forget the whole table rather than grow with an attacker's addresses.
			d.rejectSeen = map[string]time.Time{}
		}
		d.rejectSeen[key] = now
	}
	d.rejectMu.Unlock()
	if !fresh {
		return
	}
	ok, held := d.rejectLog.Allow()
	if held > 0 {
		d.act.Warn("client.rejected", fmt.Sprintf("Refused %d more connection(s) from other addresses in the last minute", held))
	}
	if ok {
		d.act.Warn("client.rejected", fmt.Sprintf("Refused a connection from %s: %s", remote, logMsg), activity.Client(clientID))
	}
}

// refuse answers a gRPC client that is being turned away with a proper gRPC status, so
// `docker buildx` prints the reason instead of an unexplained connection error.
//
// The status code matters to buildx: it retries "Unavailable" for a while (right for an
// engine that is restarting), and reports anything else immediately.
func refuse(tc net.Conn, code codes.Code, msg string) {
	defer tc.Close()
	_ = tc.SetDeadline(time.Now().Add(10 * time.Second))
	var once sync.Once
	answered := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A "trailers-only" gRPC response: headers that carry the status, and no body.
		hd := w.Header()
		hd.Set("Content-Type", "application/grpc")
		hd.Set("Grpc-Status", strconv.Itoa(int(code)))
		hd.Set("Grpc-Message", grpcMessage(msg))
		w.WriteHeader(http.StatusOK)
		once.Do(func() { close(answered) })
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		(&http2.Server{MaxConcurrentStreams: 8, IdleTimeout: 5 * time.Second}).ServeConn(tc, &http2.ServeConnOpts{Handler: h})
	}()
	select {
	case <-answered:
		// Let the reply reach the client (and any sibling requests be answered) before closing.
		select {
		case <-done:
		case <-time.After(500 * time.Millisecond):
		}
	case <-done:
	case <-time.After(8 * time.Second):
	}
}

// grpcMessage percent-encodes a status message as the gRPC HTTP/2 protocol requires.
func grpcMessage(msg string) string {
	var b strings.Builder
	for i := 0; i < len(msg); i++ {
		c := msg[i]
		if c >= 0x20 && c <= 0x7e && c != '%' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// connPolicy is what one connection's tap checks requests against.
type connPolicy struct {
	d *Door
	c *conn
}

func (p connPolicy) solve(ref string, internal bool, sessions []string) string {
	// A ref Kiln has a record of belongs to that record's client, finished or not: using
	// it again would replace the record (and its logs) with the new build's.
	if owner := p.d.attr.Owner(ref); ref != "" && owner != "" && owner != p.c.clientID {
		return "this build belongs to another client"
	}
	if why := p.d.claims.take("session", p.c.clientID, p.c.id, sessions...); why != "" {
		return why
	}
	if why := p.d.claims.take("build", p.c.clientID, p.c.id, ref); why != "" {
		return why
	}
	if ref != "" && !internal {
		p.d.attr.Attribute(ref, p.c.clientID, p.c.id)
	}
	return ""
}

// newSolve keeps a node whose disk is nearly full from starting builds on a connection
// that was opened before the disk guard tripped. Refusing closes the whole connection,
// which also ends the other builds on it (a bake's targets share one), so the softer holds
// (a pause, the memory guard) only refuse new connections and let these finish.
func (p connPolicy) newSolve() string {
	if p.d.gate.Held(model.PauseDisk) {
		if _, _, reason := p.d.gate.Gate(); reason != "" {
			return reason
		}
		return "kiln: this build node is paused: its disk is nearly full"
	}
	return ""
}

func (p connPolicy) bridge(ids []string) string {
	return p.d.claims.take("build", p.c.clientID, p.c.id, ids...)
}

func (p connPolicy) session(ids []string) string {
	return p.d.claims.take("session", p.c.clientID, p.c.id, ids...)
}

// splice shuttles bytes between the client and buildkitd until either side closes.
func (d *Door) splice(c *conn) {
	tap := newTap(connPolicy{d, c})
	defer d.claims.release(c.id)
	done := make(chan struct{}, 2)
	go func() {
		if why := d.copy(c.up, c.client, &c.in, &d.totalIn, tap); why != "" {
			d.log.Warn("build port: closed a connection", "client", c.clientID, "remote", c.remote, "reason", why)
			if ok, held := d.rejectLog.Allow(); ok {
				if held > 0 {
					d.act.Warn("client.rejected", fmt.Sprintf("Refused %d more connection(s) in the last minute", held))
				}
				d.act.Warn("client.rejected", fmt.Sprintf("Closed a build connection from %s: %s", c.remote, why), activity.Client(c.clientID))
			}
			c.close()
		}
		// Let buildkitd see the end of the request stream but keep reading its replies.
		if u, ok := c.up.(*net.UnixConn); ok {
			_ = u.CloseWrite()
		}
		done <- struct{}{}
	}()
	go func() {
		d.copy(c.client, c.up, &c.out, &d.totalOu, nil)
		_ = c.tls.CloseWrite()
		done <- struct{}{}
	}()
	<-done
	// One direction ended. Give the other a moment to drain, then tear both down.
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
	c.close()
}

// copy moves bytes from src to dst until either fails. With a tap, it returns the tap's
// reason if the tap refused the bytes (which are then not written).
func (d *Door) copy(dst io.Writer, src io.Reader, per, total *atomic.Int64, tap *tap) string {
	buf := make([]byte, copyBufferSize)
	for {
		n, rerr := src.Read(buf)
		if n > 0 {
			if tap != nil && !tap.feed(buf[:n]) {
				return tap.why
			}
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return ""
			}
			per.Add(int64(n))
			total.Add(int64(n))
		}
		if rerr != nil {
			return ""
		}
	}
}

// Count is the number of open build connections.
func (d *Door) Count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.conns)
}

// Traffic returns cumulative bytes received from and sent to clients.
func (d *Door) Traffic() (in, out int64) { return d.totalIn.Load(), d.totalOu.Load() }

// DropClient closes every connection of a client (after a revoke or delete).
func (d *Door) DropClient(clientID string) {
	d.mu.Lock()
	var drop []*conn
	for _, c := range d.conns {
		if c.clientID == clientID {
			drop = append(drop, c)
		}
	}
	d.mu.Unlock()
	for _, c := range drop {
		c.close()
	}
}

// CancelConn closes one connection, which cancels the builds it started.
func (d *Door) CancelConn(id uint64) bool {
	d.mu.Lock()
	c, ok := d.conns[id]
	d.mu.Unlock()
	if ok {
		c.close()
	}
	return ok
}

// prefixConn replays bytes that were read from a connection to identify its protocol.
type prefixConn struct {
	net.Conn
	prefix []byte
}

func (p *prefixConn) Read(b []byte) (int, error) {
	if len(p.prefix) > 0 {
		n := copy(b, p.prefix)
		p.prefix = p.prefix[n:]
		return n, nil
	}
	return p.Conn.Read(b)
}

// sniff reads the first bytes a client sends and reports whether they open an HTTP/2
// connection. It returns nil if the client sends nothing in time.
func sniff(tc *tls.Conn) (net.Conn, bool) {
	const magic = "PRI "
	buf := make([]byte, len(magic))
	_ = tc.SetReadDeadline(time.Now().Add(handshakeTimeout))
	n, err := io.ReadFull(tc, buf)
	_ = tc.SetReadDeadline(time.Time{})
	if err != nil && n == 0 {
		return nil, false
	}
	return &prefixConn{Conn: tc, prefix: buf[:n]}, string(buf[:n]) == magic
}

// chanListener hands already-accepted connections to an http.Server.
type chanListener struct {
	ch     chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newChanListener() *chanListener {
	return &chanListener{ch: make(chan net.Conn, 16), closed: make(chan struct{})}
}

func (l *chanListener) deliver(c net.Conn) {
	select {
	case l.ch <- c:
	case <-l.closed:
		c.Close()
	case <-time.After(2 * time.Second):
		c.Close()
	}
}

func (l *chanListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *chanListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *chanListener) Addr() net.Addr { return &net.TCPAddr{} }
