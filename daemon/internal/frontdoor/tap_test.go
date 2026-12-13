package frontdoor

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/rand"
	"testing"
	"time"

	controlapi "github.com/moby/buildkit/api/services/control"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/hpack"
)

// clientStream renders what a gRPC client writes for a handful of requests.
type clientStream struct {
	buf bytes.Buffer
	fr  *http2.Framer
	hb  bytes.Buffer
	enc *hpack.Encoder
}

func newClientStream() *clientStream {
	c := &clientStream{}
	c.buf.WriteString(http2.ClientPreface)
	c.fr = http2.NewFramer(&c.buf, nil)
	c.enc = hpack.NewEncoder(&c.hb)
	_ = c.fr.WriteSettings()
	return c
}

func (c *clientStream) headers(stream uint32, path string, split, padded bool, extra ...hpack.HeaderField) {
	c.hb.Reset()
	for _, f := range append([]hpack.HeaderField{
		{Name: ":method", Value: "POST"}, {Name: ":scheme", Value: "https"}, {Name: ":path", Value: path},
		{Name: ":authority", Value: "kiln"}, {Name: "content-type", Value: "application/grpc"},
		{Name: "user-agent", Value: "grpc-go/1.85.1"}, {Name: "te", Value: "trailers"},
	}, extra...) {
		_ = c.enc.WriteField(f)
	}
	block := append([]byte(nil), c.hb.Bytes()...)
	p := http2.HeadersFrameParam{StreamID: stream, BlockFragment: block, EndHeaders: true}
	if padded {
		p.PadLength = 7
	}
	if split && len(block) > 4 {
		p.BlockFragment, p.EndHeaders = block[:4], false
		_ = c.fr.WriteHeaders(p)
		_ = c.fr.WriteContinuation(stream, true, block[4:])
		return
	}
	_ = c.fr.WriteHeaders(p)
}

func grpcFrame(msg []byte) []byte {
	out := make([]byte, 5+len(msg))
	binary.BigEndian.PutUint32(out[1:5], uint32(len(msg)))
	copy(out[5:], msg)
	return out
}

func (c *clientStream) solve(stream uint32, ref string, splitHeaders, padded bool, pieces int) {
	c.headers(stream, solvePath, splitHeaders, padded)
	req := &controlapi.SolveRequest{Ref: ref, Frontend: "dockerfile.v0", FrontendAttrs: map[string]string{"platform": "linux/arm64"}}
	msg, _ := req.MarshalVT()
	body := grpcFrame(msg)
	for i := 0; i < pieces; i++ {
		lo, hi := len(body)*i/pieces, len(body)*(i+1)/pieces
		if padded {
			_ = c.fr.WriteDataPadded(stream, i == pieces-1, body[lo:hi], []byte{0, 0, 0})
		} else {
			_ = c.fr.WriteData(stream, i == pieces-1, body[lo:hi])
		}
	}
}

func (c *clientStream) other(stream uint32, path string, dataBytes int) {
	c.headers(stream, path, false, false)
	_ = c.fr.WriteData(stream, true, bytes.Repeat([]byte{0xAB}, dataBytes))
}

// feedInChunks feeds data in random pieces, and reports whether the tap let all of it through.
func feedInChunks(t *tap, data []byte, rnd *rand.Rand) bool {
	for len(data) > 0 {
		n := 1 + rnd.Intn(97)
		if rnd.Intn(8) == 0 {
			n = 1 + rnd.Intn(9000)
		}
		n = min(n, len(data))
		if !t.feed(data[:n]) {
			return false
		}
		data = data[n:]
	}
	return true
}

// recorder is a tap policy that allows everything and remembers the Solve refs.
type recorder struct{ refs []string }

func (r *recorder) solve(ref string, internal bool, _ []string) string {
	if ref != "" && !internal {
		r.refs = append(r.refs, ref)
	}
	return ""
}
func (r *recorder) newSolve() string        { return "" }
func (r *recorder) bridge([]string) string  { return "" }
func (r *recorder) session([]string) string { return "" }

func TestTapFindsSolveRefsHoweverTheBytesArrive(t *testing.T) {
	c := newClientStream()
	c.other(1, "/moby.buildkit.v1.Control/Info", 5)
	c.solve(3, "ref-plain", false, false, 1)
	c.other(5, "/moby.buildkit.v1.Control/Session", 70000)
	c.solve(7, "ref-continuation", true, false, 3)
	_ = c.fr.WritePing(false, [8]byte{1, 2, 3})
	_ = c.fr.WriteWindowUpdate(0, 65535)
	c.solve(9, "ref-padded", false, true, 2)
	c.headers(11, solvePath, false, false) // a Solve that is reset before its body arrives
	_ = c.fr.WriteRSTStream(11, http2.ErrCodeCancel)
	c.solve(13, "ref-last", false, false, 5)
	want := []string{"ref-plain", "ref-continuation", "ref-padded", "ref-last"}

	for seed := int64(0); seed < 40; seed++ {
		rec := &recorder{}
		tp := newTap(rec)
		if !feedInChunks(tp, c.buf.Bytes(), rand.New(rand.NewSource(seed))) {
			t.Fatalf("seed %d: the tap refused a valid stream: %s", seed, tp.why)
		}
		got := rec.refs
		if len(got) != len(want) {
			t.Fatalf("seed %d: got %v, want %v", seed, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("seed %d: got %v, want %v", seed, got, want)
			}
		}
	}
}

func TestTapRefusesGarbageWithoutPanicking(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	for i := 0; i < 200; i++ {
		junk := make([]byte, 1+rnd.Intn(4000))
		rnd.Read(junk)
		rec := &recorder{}
		tp := newTap(rec)
		if tp.feed(junk) {
			t.Fatal("the tap passed garbage")
		}
		if len(rec.refs) > 0 {
			t.Fatal("garbage produced a build ref")
		}
	}
	// A valid preface followed by frames with corrupt header blocks must also be survivable.
	for i := 0; i < 200; i++ {
		c := newClientStream()
		c.solve(1, "ref", false, false, 1)
		data := append([]byte(nil), c.buf.Bytes()...)
		for j := 0; j < 6; j++ {
			data[len(http2.ClientPreface)+rnd.Intn(len(data)-len(http2.ClientPreface))] ^= byte(1 + rnd.Intn(255))
		}
		tp := newTap(&recorder{})
		feedInChunks(tp, data, rnd)
	}
}

func BenchmarkTapBulkData(b *testing.B) {
	c := newClientStream()
	c.headers(1, "/moby.buildkit.v1.Control/Session", false, false)
	chunk := bytes.Repeat([]byte{1}, 16384)
	for i := 0; i < 64; i++ {
		_ = c.fr.WriteData(1, false, chunk)
	}
	data := c.buf.Bytes()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tp := newTap(&recorder{})
		for off := 0; off < len(data); off += copyBufferSize {
			tp.feed(data[off:min(off+copyBufferSize, len(data))])
		}
	}
}

// rigPolicy runs the tap against the door's real claim rules, for one client's connection.
func rigPolicy(cl *claims, client string, conn uint64, gate func() string) tapPolicy {
	return claimPolicy{cl, client, conn, gate}
}

type claimPolicy struct {
	cl     *claims
	client string
	conn   uint64
	gate   func() string
}

func (p claimPolicy) solve(ref string, _ bool, sessions []string) string {
	if why := p.cl.take("session", p.client, p.conn, sessions...); why != "" {
		return why
	}
	return p.cl.take("build", p.client, p.conn, ref)
}
func (p claimPolicy) newSolve() string {
	if p.gate != nil {
		return p.gate()
	}
	return ""
}
func (p claimPolicy) bridge(ids []string) string { return p.cl.take("build", p.client, p.conn, ids...) }
func (p claimPolicy) session(ids []string) string {
	return p.cl.take("session", p.client, p.conn, ids...)
}

func bridgeCall(c *clientStream, stream uint32, header, buildID string) {
	c.headers(stream, "/moby.buildkit.v1.frontend.LLBBridge/Return", false, false, hpack.HeaderField{Name: header, Value: buildID})
	_ = c.fr.WriteData(stream, true, grpcFrame(nil))
}

func TestTapStopsOneClientActingOnAnothersBuild(t *testing.T) {
	cl := newClaims()

	// The victim starts a build and opens its session; its frontend calls may race ahead
	// of its own Solve, as buildx's do.
	v := newClientStream()
	bridgeCall(v, 1, buildIDHeader, "victim-ref")
	v.solve(3, "victim-ref", false, false, 1)
	v.headers(5, "/moby.buildkit.v1.Control/Session", false, false, hpack.HeaderField{Name: "X-Docker-Expose-Session-Uuid", Value: "victim-session"})
	vt := newTap(rigPolicy(cl, "victim", 1, nil))
	if !vt.feed(v.buf.Bytes()) {
		t.Fatalf("the victim's own build was refused: %s", vt.why)
	}

	attacks := map[string]func(c *clientStream){
		"frontend call":           func(c *clientStream) { bridgeCall(c, 1, buildIDHeader, "victim-ref") },
		"frontend call, odd case": func(c *clientStream) { bridgeCall(c, 1, "BuildKit-ControlAPI-BuildID", "victim-ref") },
		"build id on another service": func(c *clientStream) {
			c.headers(1, "//moby.buildkit.v1.frontend.LLBBridge/Return", false, false, hpack.HeaderField{Name: buildIDHeader, Value: "victim-ref"})
		},
		"reuse of the ref": func(c *clientStream) { c.solve(1, "victim-ref", false, false, 1) },
		"session takeover": func(c *clientStream) {
			c.headers(1, "/moby.buildkit.v1.Control/Session", false, false, hpack.HeaderField{Name: sessionHeader, Value: "victim-session"})
		},
		"solve in another's session": func(c *clientStream) {
			c.headers(1, solvePath, false, false)
			msg, _ := (&controlapi.SolveRequest{Ref: "fresh", Session: "victim-session"}).MarshalVT()
			_ = c.fr.WriteData(1, true, grpcFrame(msg))
		},
		"local context from another's session": func(c *clientStream) {
			c.headers(1, solvePath, false, false)
			msg, _ := (&controlapi.SolveRequest{Ref: "fresh2", FrontendAttrs: map[string]string{"Local-SessionID:context": "victim-session"}}).MarshalVT()
			_ = c.fr.WriteData(1, true, grpcFrame(msg))
		},
		"two build ids": func(c *clientStream) {
			c.headers(1, "/moby.buildkit.v1.frontend.LLBBridge/Return", false, false, hpack.HeaderField{Name: buildIDHeader, Value: "mine"}, hpack.HeaderField{Name: buildIDHeader, Value: "victim-ref"})
		},
		"compressed solve": func(c *clientStream) {
			c.headers(1, solvePath, false, false)
			_ = c.fr.WriteData(1, true, []byte{1, 0, 0, 0, 0})
		},
	}
	for name, attack := range attacks {
		a := newClientStream()
		attack(a)
		at := newTap(rigPolicy(cl, "attacker", 2, nil))
		if feedInChunks(at, a.buf.Bytes(), rand.New(rand.NewSource(1))) {
			t.Errorf("%s: was let through", name)
		}
	}

	// The attacker's own build, frontend calls and session are fine.
	a := newClientStream()
	a.solve(1, "attacker-ref", false, false, 1)
	bridgeCall(a, 3, buildIDHeader, "attacker-ref")
	at := newTap(rigPolicy(cl, "attacker", 3, nil))
	if !at.feed(a.buf.Bytes()) {
		t.Fatalf("the attacker's own build was refused: %s", at.why)
	}

	// After the victim disconnects its ids stay its own through the grace period, and
	// are free after it.
	now := time.Now()
	cl.now = func() time.Time { return now }
	cl.release(1)
	if why := cl.take("build", "attacker", 4, "victim-ref"); why == "" {
		t.Fatal("a just-closed build was claimable by another client")
	}
	if why := cl.take("build", "victim", 5, "victim-ref"); why != "" {
		t.Fatalf("the victim could not reconnect to its build: %s", why)
	}
	cl.release(5)
	now = now.Add(claimGrace + time.Second)
	if why := cl.take("build", "attacker", 6, "victim-ref"); why != "" {
		t.Fatalf("an expired claim was still held: %s", why)
	}
}

func TestTapHoldsNewBuildsWhileTheGateIsClosed(t *testing.T) {
	closed := "kiln: paused"
	c := newClientStream()
	c.other(1, "/moby.buildkit.v1.Control/Status", 5)
	tp := newTap(rigPolicy(newClaims(), "a", 1, func() string { return closed }))
	if !tp.feed(c.buf.Bytes()) {
		t.Fatalf("a non-Solve request was refused: %s", tp.why)
	}
	c.buf.Reset()
	c.solve(3, "ref", false, false, 1)
	if tp.feed(c.buf.Bytes()) || tp.why != closed {
		t.Fatalf("a Solve went through a closed gate (why %q)", tp.why)
	}
}

func TestOneClientCannotFillTheClaimsTable(t *testing.T) {
	cl := newClaims()
	n := 0
	for conn := uint64(1); conn < 100; conn++ {
		for i := 0; i < maxClaimsPerConn; i++ {
			if cl.take("build", "greedy", conn, fmt.Sprintf("r%d-%d", conn, i)) != "" {
				goto full
			}
			n++
		}
	}
full:
	if n != maxClaimsPerClient {
		t.Fatalf("one client claimed %d ids, want the cap %d", n, maxClaimsPerClient)
	}
	if why := cl.take("build", "other", 1000, "theirs"); why != "" {
		t.Fatalf("another client was locked out: %s", why)
	}
	// Once the greedy client's connections close and the grace passes, its count is free again.
	now := time.Now()
	cl.now = func() time.Time { return now }
	for conn := uint64(1); conn < 100; conn++ {
		cl.release(conn)
	}
	now = now.Add(claimGrace + time.Second)
	if why := cl.take("build", "greedy", 2000, "again"); why != "" {
		t.Fatalf("expired claims still counted: %s", why)
	}
}
