package frontdoor

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	controlapi "github.com/moby/buildkit/api/services/control"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/paulscode/kiln/daemon/internal/activity"
	"github.com/paulscode/kiln/daemon/internal/addresses"
	"github.com/paulscode/kiln/daemon/internal/clients"
	"github.com/paulscode/kiln/daemon/internal/config"
	"github.com/paulscode/kiln/daemon/internal/events"
	"github.com/paulscode/kiln/daemon/internal/pki"
)

// fakeBuildkit is a stand-in for buildkitd's control API on a unix socket.
type fakeBuildkit struct {
	controlapi.UnimplementedControlServer
	mu     sync.Mutex
	solved []string
	block  chan struct{}
}

func (f *fakeBuildkit) Solve(ctx context.Context, req *controlapi.SolveRequest) (*controlapi.SolveResponse, error) {
	f.mu.Lock()
	f.solved = append(f.solved, req.Ref)
	block := f.block
	f.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &controlapi.SolveResponse{ExporterResponse: map[string]string{"ref": req.Ref}}, nil
}

func (f *fakeBuildkit) Info(context.Context, *controlapi.InfoRequest) (*controlapi.InfoResponse, error) {
	return &controlapi.InfoResponse{}, nil
}

type gate struct {
	mu     sync.Mutex
	open   bool
	reason string
	held   string // the hold kind behind a closed gate
}

func (g *gate) Held(kind string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return !g.open && g.held == kind
}

func (g *gate) Gate() (bool, codes.Code, string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.open {
		return true, codes.OK, ""
	}
	return false, codes.FailedPrecondition, g.reason
}

func (g *gate) set(open bool, reason string) {
	g.mu.Lock()
	g.open, g.reason = open, reason
	g.mu.Unlock()
}

type attributor struct {
	mu     sync.Mutex
	refs   map[string]string
	closed []uint64
}

func (a *attributor) Attribute(ref, clientID string, connID uint64) {
	a.mu.Lock()
	a.refs[ref] = clientID
	a.mu.Unlock()
}

func (a *attributor) Owner(ref string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.refs[ref]
}

func (a *attributor) ConnClosed(id uint64) {
	a.mu.Lock()
	a.closed = append(a.closed, id)
	a.mu.Unlock()
}

func (a *attributor) client(ref string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.refs[ref]
}

type rig struct {
	t     *testing.T
	door  *Door
	addr  string
	ca    *pki.Authority
	reg   *clients.Registry
	gate  *gate
	attr  *attributor
	fake  *fakeBuildkit
	hub   *events.Hub
	caPEM []byte
}

func newRig(t *testing.T) *rig {
	t.Helper()
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := events.NewHub()
	act := activity.Open(filepath.Join(dir, "activity.json"), hub)
	ca, err := pki.Open(filepath.Join(dir, "pki"))
	if err != nil {
		t.Fatal(err)
	}
	reg, err := clients.Open(filepath.Join(dir, "clients.json"), hub, act, ca, func() int { return 30 })
	if err != nil {
		t.Fatal(err)
	}

	sock := filepath.Join(dir, "bk.sock")
	uln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeBuildkit{}
	gs := grpc.NewServer()
	controlapi.RegisterControlServer(gs, fake)
	go func() { _ = gs.Serve(uln) }()
	t.Cleanup(gs.Stop)

	g := &gate{open: true}
	attr := &attributor{refs: map[string]string{}}
	d := New(Options{
		Addr: "127.0.0.1:0", Upstream: sock, CA: ca, Clients: reg, Gate: g, Attr: attr,
		Book: addresses.New(filepath.Join(dir, "addresses.json"), "127.0.0.1:0"), Activity: act, Log: log,
		NodeName: func() string { return "Test Node" }, Platform: "linux/arm64",
	})
	reg.OnRevoke(d.DropClient)
	if err := d.Listen(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = d.Serve(ctx) }()
	return &rig{t: t, door: d, addr: d.ln.Addr().String(), ca: ca, reg: reg, gate: g, attr: attr, fake: fake, hub: hub, caPEM: ca.CAPEM()}
}

func (r *rig) pool() *x509.CertPool {
	p := x509.NewCertPool()
	p.AppendCertsFromPEM(r.caPEM)
	return p
}

// enroll adds a client and returns a TLS certificate for it, generated like the script does.
func (r *rig) enroll(name string) (string, tls.Certificate) {
	r.t.Helper()
	c, enr, err := r.reg.Create(name, "", 0)
	if err != nil {
		r.t.Fatal(err)
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	csrDER, _ := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "kiln-client"}}, key)
	csr := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})
	res, err := r.reg.Enroll(enr.Code, csr, "127.0.0.1")
	if err != nil {
		r.t.Fatal(err)
	}
	keyDER, _ := x509.MarshalECPrivateKey(key)
	cert, err := tls.X509KeyPair(res.CertPEM, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
	if err != nil {
		r.t.Fatal(err)
	}
	return c.ID, cert
}

func (r *rig) dial(certs ...tls.Certificate) controlapi.ControlClient {
	r.t.Helper()
	creds := credentials.NewTLS(&tls.Config{RootCAs: r.pool(), ServerName: config.ServerName, Certificates: certs})
	conn, err := grpc.NewClient(r.addr, grpc.WithTransportCredentials(creds))
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { conn.Close() })
	return controlapi.NewControlClient(conn)
}

func insecureCreds() credentials.TransportCredentials { return insecure.NewCredentials() }

func ctxT(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestEnrolledClientReachesBuildkitAndIsAttributed(t *testing.T) {
	r := newRig(t)
	id, cert := r.enroll("laptop")
	ctl := r.dial(cert)

	resp, err := ctl.Solve(ctxT(t), &controlapi.SolveRequest{Ref: "build-ref-1", Frontend: "dockerfile.v0",
		FrontendAttrs: map[string]string{"platform": "linux/arm64", "filename": strings.Repeat("x", 5000)}})
	if err != nil {
		t.Fatalf("Solve through the door failed: %v", err)
	}
	if resp.ExporterResponse["ref"] != "build-ref-1" {
		t.Fatalf("unexpected response: %v", resp.ExporterResponse)
	}
	waitFor(t, "attribution", func() bool { return r.attr.client("build-ref-1") == id })

	// A second request on the same connection exercises HPACK's dynamic table in the tap.
	if _, err := ctl.Solve(ctxT(t), &controlapi.SolveRequest{Ref: "build-ref-2"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second attribution", func() bool { return r.attr.client("build-ref-2") == id })
	if c, _ := r.reg.Get(id); c.Connections != 1 {
		t.Fatalf("expected 1 live connection for the client, got %d", c.Connections)
	}
	if in, out := r.door.Traffic(); in == 0 || out == 0 {
		t.Fatalf("traffic counters did not move: in=%d out=%d", in, out)
	}
}

func TestInternalSolvesAreNotAttributed(t *testing.T) {
	r := newRig(t)
	_, cert := r.enroll("laptop")
	ctl := r.dial(cert)
	if _, err := ctl.Solve(ctxT(t), &controlapi.SolveRequest{Ref: "internal-ref", Internal: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctl.Solve(ctxT(t), &controlapi.SolveRequest{Ref: "marker"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "marker attribution", func() bool { return r.attr.client("marker") != "" })
	if r.attr.client("internal-ref") != "" {
		t.Fatal("an internal solve was attributed as a build")
	}
}

func TestNoCertificateIsRefused(t *testing.T) {
	r := newRig(t)
	ctl := r.dial()
	_, err := ctl.Solve(ctxT(t), &controlapi.SolveRequest{Ref: "nope"})
	if err == nil {
		t.Fatal("a client without a certificate reached BuildKit")
	}
	if len(r.fake.solved) != 0 {
		t.Fatal("the request was forwarded")
	}
	if status.Code(err) != codes.Unauthenticated || !strings.Contains(err.Error(), "client certificate is required") {
		t.Fatalf("the refusal did not explain itself: %v", err)
	}
}

func TestForeignCertificateIsRefused(t *testing.T) {
	r := newRig(t)
	// A certificate from a different Kiln CA must not be accepted.
	other, err := pki.Open(filepath.Join(t.TempDir(), "other"))
	if err != nil {
		t.Fatal(err)
	}
	iss, err := other.IssueBundle("intruder", "intruder", 1)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := tls.X509KeyPair(iss.CertPEM, iss.KeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	ctl := r.dial(cert)
	if _, err := ctl.Solve(ctxT(t), &controlapi.SolveRequest{Ref: "nope"}); err == nil {
		t.Fatal("a certificate from another CA reached BuildKit")
	}
	if len(r.fake.solved) != 0 {
		t.Fatal("the request was forwarded")
	}
}

func TestRevocationIsImmediateAndDropsLiveConnections(t *testing.T) {
	r := newRig(t)
	id, cert := r.enroll("laptop")
	ctl := r.dial(cert)
	if _, err := ctl.Solve(ctxT(t), &controlapi.SolveRequest{Ref: "before"}); err != nil {
		t.Fatal(err)
	}

	// Start a build that hangs, then revoke: the in-flight call must fail.
	r.fake.mu.Lock()
	r.fake.block = make(chan struct{})
	r.fake.mu.Unlock()
	errc := make(chan error, 1)
	go func() {
		_, err := ctl.Solve(context.Background(), &controlapi.SolveRequest{Ref: "during"})
		errc <- err
	}()
	waitFor(t, "the hanging solve to arrive", func() bool {
		r.fake.mu.Lock()
		defer r.fake.mu.Unlock()
		return len(r.fake.solved) == 2
	})
	if _, err := r.reg.Revoke(id); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("the in-flight build survived revocation")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the in-flight build was not interrupted by revocation")
	}
	waitFor(t, "connections to drop", func() bool { return r.door.Count() == 0 })

	// And the certificate no longer gets in.
	r.fake.mu.Lock()
	r.fake.block = nil
	r.fake.mu.Unlock()
	ctl2 := r.dial(cert)
	_, err := ctl2.Solve(ctxT(t), &controlapi.SolveRequest{Ref: "after"})
	if err == nil {
		t.Fatal("a revoked certificate reached BuildKit")
	}
	if status.Code(err) != codes.PermissionDenied || !strings.Contains(err.Error(), "not accepted") {
		t.Fatalf("the refusal did not explain itself: %v", err)
	}
}

func TestClosedGateRefusesWithReason(t *testing.T) {
	r := newRig(t)
	_, cert := r.enroll("laptop")
	r.gate.set(false, "kiln: this build node is paused by its owner")
	ctl := r.dial(cert)
	_, err := ctl.Solve(ctxT(t), &controlapi.SolveRequest{Ref: "paused"})
	if err == nil {
		t.Fatal("a build got through a closed gate")
	}
	if status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "paused by its owner") {
		t.Fatalf("the client was not told why: %v", err)
	}
	r.gate.set(true, "")
	ctl2 := r.dial(cert)
	if _, err := ctl2.Solve(ctxT(t), &controlapi.SolveRequest{Ref: "resumed"}); err != nil {
		t.Fatalf("after reopening the gate: %v", err)
	}
}

func TestCancelConnInterruptsItsBuild(t *testing.T) {
	r := newRig(t)
	_, cert := r.enroll("laptop")
	ctl := r.dial(cert)
	r.fake.mu.Lock()
	r.fake.block = make(chan struct{})
	r.fake.mu.Unlock()
	errc := make(chan error, 1)
	go func() {
		_, err := ctl.Solve(context.Background(), &controlapi.SolveRequest{Ref: "long"})
		errc <- err
	}()
	waitFor(t, "the build to be attributed", func() bool { return r.attr.client("long") != "" })
	r.door.mu.Lock()
	var id uint64
	for k := range r.door.conns {
		id = k
	}
	r.door.mu.Unlock()
	if !r.door.CancelConn(id) {
		t.Fatal("CancelConn did not find the connection")
	}
	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("the build was not interrupted")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the build kept running after its connection was closed")
	}
}

// httpClient talks to the enrollment side of the port the way curl does: no client
// certificate, HTTP/1.1, trusting only the pinned CA.
func (r *rig) httpClient() *http.Client {
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{RootCAs: r.pool(), ServerName: config.ServerName},
			ForceAttemptHTTP2: false,
		},
	}
}

func TestEnrollmentOverTheBuildPort(t *testing.T) {
	r := newRig(t)
	c, enr, err := r.reg.Create("desk", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	hc := r.httpClient()

	resp, err := hc.Get("https://" + r.addr + "/enroll/" + enr.Code + "?builder=kiln&node=test-node-arm64&local=1")
	if err != nil {
		t.Fatal(err)
	}
	script, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	s := string(script)
	for _, want := range []string{"#!/bin/sh", "KILN_BUILDER='kiln'", "KILN_NODE='test-node-arm64'", "KILN_LOCAL='1'",
		"KILN_PIN='" + r.ca.Info().Pin + "'", "KILN_PLATFORM='linux/arm64'", "servername=$KILN_SERVERNAME", "{{.Server.Os}}/{{.Server.Arch}}"} {
		if !strings.Contains(s, want) {
			t.Errorf("the script is missing %q", want)
		}
	}
	// The script must be valid POSIX shell.
	if sh, err := os.CreateTemp(t.TempDir(), "enroll-*.sh"); err == nil {
		sh.Write(script)
		sh.Close()
		if out, err := runSh("-n", sh.Name()); err != nil {
			t.Fatalf("sh -n rejected the script: %v\n%s", err, out)
		}
	}

	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	csrDER, _ := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "x"}}, key)
	csr := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})
	post, err := hc.Post("https://"+r.addr+"/enroll/"+enr.Code, "application/x-pem-file", strings.NewReader(string(csr)))
	if err != nil {
		t.Fatal(err)
	}
	chain, _ := io.ReadAll(post.Body)
	post.Body.Close()
	if post.StatusCode != 200 {
		t.Fatalf("enrollment failed: %s %s", post.Status, chain)
	}
	if n := strings.Count(string(chain), "BEGIN CERTIFICATE"); n != 2 {
		t.Fatalf("expected the client certificate and the CA, got %d certificates", n)
	}
	if got, _ := r.reg.Get(c.ID); got.Status != "active" || got.Fingerprint == "" {
		t.Fatalf("the client was not activated: %+v", got)
	}

	// The code is single use.
	again, err := hc.Post("https://"+r.addr+"/enroll/"+enr.Code, "application/x-pem-file", strings.NewReader(string(csr)))
	if err != nil {
		t.Fatal(err)
	}
	again.Body.Close()
	if again.StatusCode != http.StatusForbidden {
		t.Fatalf("a used code was accepted again: %s", again.Status)
	}

	// The issued certificate works on the gRPC side of the same port.
	block, _ := pem.Decode(chain)
	keyDER, _ := x509.MarshalECPrivateKey(key)
	cert, err := tls.X509KeyPair(pem.EncodeToMemory(block), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.dial(cert).Solve(ctxT(t), &controlapi.SolveRequest{Ref: "enrolled"}); err != nil {
		t.Fatalf("the freshly enrolled certificate was refused: %v", err)
	}
}

func TestEnrollmentRejectsBadInputAndThrottles(t *testing.T) {
	r := newRig(t)
	hc := r.httpClient()
	_, enr, _ := r.reg.Create("desk", "", 0)

	// Values that would break out of the generated shell script are refused, not embedded.
	for _, q := range []string{"builder=ki'ln", "node=$(id)", "host=1.2.3.4%3Bid", "host=a%27b", "port=99999", "mode=evil", "builder=a%20b", "node=x%0Aid"} {
		resp, err := hc.Get("https://" + r.addr + "/enroll/" + enr.Code + "?" + q)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if !strings.Contains(string(body), "exit 1") || strings.Contains(string(body), "docker buildx create") {
			t.Errorf("query %q produced a real script:\n%s", q, body)
		}
		if strings.Contains(string(body), "$(id)") || strings.Contains(string(body), ";id") {
			t.Errorf("query %q was echoed into the script:\n%s", q, body)
		}
	}

	// Guessing codes gets an address locked out.
	for i := 0; i < failLimit+2; i++ {
		resp, err := hc.Post("https://"+r.addr+"/enroll/AAAA-BBBB-CCCC", "application/x-pem-file", strings.NewReader("x"))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if i >= failLimit && resp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("attempt %d was not throttled: %s", i, resp.Status)
		}
	}
}

func TestUnknownHTTPPathsAre404(t *testing.T) {
	r := newRig(t)
	hc := r.httpClient()
	for _, p := range []string{"/api/v1/overview", "/healthz", "/enroll", "/moby.buildkit.v1.Control/Solve"} {
		resp, err := hc.Get("https://" + r.addr + p)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s answered %s on the build port", p, resp.Status)
		}
	}
}

// docker buildx's remote driver offers no ALPN protocol at all and simply starts speaking
// HTTP/2. The port must recognise that as gRPC, and a no-ALPN HTTP/1.1 client as HTTP.
func TestClientsWithoutALPNAreRoutedByTheirFirstBytes(t *testing.T) {
	r := newRig(t)
	id, cert := r.enroll("buildx")

	dialTLS := func(certs ...tls.Certificate) (net.Conn, error) {
		c, err := tls.Dial("tcp", r.addr, &tls.Config{RootCAs: r.pool(), ServerName: config.ServerName, Certificates: certs})
		if err == nil && c.ConnectionState().NegotiatedProtocol != "" {
			t.Fatalf("test setup: expected no ALPN, got %q", c.ConnectionState().NegotiatedProtocol)
		}
		return c, err
	}
	conn, err := grpc.NewClient("passthrough:///kiln",
		grpc.WithTransportCredentials(insecureCreds()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return dialTLS(cert) }))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := controlapi.NewControlClient(conn).Solve(ctxT(t), &controlapi.SolveRequest{Ref: "no-alpn"}); err != nil {
		t.Fatalf("a no-ALPN gRPC client was not served: %v", err)
	}
	waitFor(t, "attribution", func() bool { return r.attr.client("no-alpn") == id })

	// The same kind of client without a certificate is refused with a readable gRPC status.
	anon, err := grpc.NewClient("passthrough:///kiln",
		grpc.WithTransportCredentials(insecureCreds()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return dialTLS() }))
	if err != nil {
		t.Fatal(err)
	}
	defer anon.Close()
	_, err = controlapi.NewControlClient(anon).Solve(ctxT(t), &controlapi.SolveRequest{Ref: "anon"})
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("a no-ALPN client without a certificate: %v", err)
	}

	// A no-ALPN HTTP/1.1 client reaches the enrollment side.
	raw, err := dialTLS()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(raw, "GET /ca.pem HTTP/1.1\r\nHost: kiln\r\nConnection: close\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(raw)
	if !strings.HasPrefix(string(body), "HTTP/1.1 200") || !strings.Contains(string(body), "BEGIN CERTIFICATE") {
		t.Fatalf("no-ALPN HTTP/1.1 request: %q", string(body))
	}
}
