package frontdoor

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"testing"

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

func (c *clientStream) headers(stream uint32, path string, split, padded bool) {
	c.hb.Reset()
	for _, f := range []hpack.HeaderField{
		{Name: ":method", Value: "POST"}, {Name: ":scheme", Value: "https"}, {Name: ":path", Value: path},
		{Name: ":authority", Value: "kiln"}, {Name: "content-type", Value: "application/grpc"},
		{Name: "user-agent", Value: "grpc-go/1.85.1"}, {Name: "te", Value: "trailers"},
	} {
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

func feedInChunks(t *tap, data []byte, rnd *rand.Rand) {
	for len(data) > 0 {
		n := 1 + rnd.Intn(97)
		if rnd.Intn(8) == 0 {
			n = 1 + rnd.Intn(9000)
		}
		n = min(n, len(data))
		t.feed(data[:n])
		data = data[n:]
	}
}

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
		var got []string
		tp := newTap(func(ref string) { got = append(got, ref) })
		feedInChunks(tp, c.buf.Bytes(), rand.New(rand.NewSource(seed)))
		if tp.dead {
			t.Fatalf("seed %d: the tap gave up on a valid stream", seed)
		}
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

func TestTapSwitchesOffOnGarbageWithoutPanicking(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	for i := 0; i < 200; i++ {
		junk := make([]byte, 1+rnd.Intn(4000))
		rnd.Read(junk)
		called := false
		tp := newTap(func(string) { called = true })
		tp.feed(junk)
		if called {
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
		tp := newTap(func(string) {})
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
		tp := newTap(func(string) {})
		for off := 0; off < len(data); off += copyBufferSize {
			tp.feed(data[off:min(off+copyBufferSize, len(data))])
		}
	}
}
