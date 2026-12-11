package frontdoor

import (
	"bytes"
	"encoding/binary"

	controlapi "github.com/moby/buildkit/api/services/control"
	"golang.org/x/net/http2/hpack"
)

// tap is a read-only observer of the client→buildkitd byte stream. It follows HTTP/2
// framing just closely enough to spot BuildKit "Solve" requests and read the build ref out
// of them, which is how Kiln knows which client started which build (BuildKit itself does
// not record that).
//
// It never changes or delays the bytes it is shown. On anything it does not understand it
// switches itself off for the rest of the connection; attribution is then simply missing.
type tap struct {
	onSolve func(ref string)
	dead    bool

	prefaceLeft int
	hdr         [9]byte
	hdrLen      int
	// current frame
	length   int // payload bytes remaining
	ftype    byte
	flags    byte
	stream   uint32
	payload  []byte // collected payload, for frame types we read
	collect  bool
	headerOf uint32 // stream whose header block is open (awaiting END_HEADERS)
	block    bytes.Buffer
	endOnHdr bool

	dec    *hpack.Decoder
	path   string
	solves map[uint32]*bytes.Buffer
}

const (
	frameData         = 0x0
	frameHeaders      = 0x1
	frameRSTStream    = 0x3
	frameContinuation = 0x9

	flagEndStream  = 0x1
	flagEndHeaders = 0x4
	flagPadded     = 0x8
	flagPriority   = 0x20

	clientPreface  = "PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"
	solvePath      = "/moby.buildkit.v1.Control/Solve"
	maxHeaderBlock = 1 << 20
	maxSolveBody   = 16 << 20
	maxSolves      = 64
)

func newTap(onSolve func(ref string)) *tap {
	t := &tap{onSolve: onSolve, prefaceLeft: len(clientPreface), solves: map[uint32]*bytes.Buffer{}}
	t.dec = hpack.NewDecoder(4096, func(f hpack.HeaderField) {
		if f.Name == ":path" {
			t.path = f.Value
		}
	})
	// The client's encoder may have been allowed a larger table by buildkitd; accept that.
	t.dec.SetAllowedMaxDynamicTableSize(1 << 20)
	t.dec.SetMaxStringLength(64 << 10)
	return t
}

// close is a no-op: the tap holds nothing that outlives its connection. (It must not touch
// the tap's state, which belongs to the goroutine calling feed.)
func (t *tap) close() {}

// feed shows the tap the next bytes of the stream. It must not retain p.
func (t *tap) feed(p []byte) {
	if t.dead {
		return
	}
	defer func() {
		if recover() != nil {
			t.dead = true
		}
	}()
	for len(p) > 0 && !t.dead {
		p = t.step(p)
	}
}

func (t *tap) step(p []byte) []byte {
	if t.prefaceLeft > 0 {
		n := min(t.prefaceLeft, len(p))
		off := len(clientPreface) - t.prefaceLeft
		if string(p[:n]) != clientPreface[off:off+n] {
			t.dead = true
			return nil
		}
		t.prefaceLeft -= n
		return p[n:]
	}
	if t.hdrLen < 9 {
		n := copy(t.hdr[t.hdrLen:], p)
		t.hdrLen += n
		p = p[n:]
		if t.hdrLen < 9 {
			return p
		}
		t.length = int(t.hdr[0])<<16 | int(t.hdr[1])<<8 | int(t.hdr[2])
		t.ftype, t.flags = t.hdr[3], t.hdr[4]
		t.stream = binary.BigEndian.Uint32(t.hdr[5:9]) & 0x7fffffff
		t.payload = t.payload[:0]
		switch t.ftype {
		case frameHeaders, frameContinuation, frameRSTStream:
			t.collect = true
		case frameData:
			_, t.collect = t.solves[t.stream]
		default:
			t.collect = false
		}
		if t.collect && t.length > maxSolveBody {
			t.dead = true
			return nil
		}
		if t.length == 0 {
			t.frame()
			t.hdrLen = 0
		}
		return p
	}
	n := min(t.length, len(p))
	if t.collect {
		t.payload = append(t.payload, p[:n]...)
	}
	t.length -= n
	p = p[n:]
	if t.length == 0 {
		t.frame()
		t.hdrLen = 0
	}
	return p
}

// unpad strips the optional padding (and, for HEADERS, the priority fields).
func (t *tap) unpad(b []byte, priority bool) ([]byte, bool) {
	if t.flags&flagPadded != 0 {
		if len(b) < 1 {
			return nil, false
		}
		pad := int(b[0])
		b = b[1:]
		if pad > len(b) {
			return nil, false
		}
		b = b[:len(b)-pad]
	}
	if priority && t.flags&flagPriority != 0 {
		if len(b) < 5 {
			return nil, false
		}
		b = b[5:]
	}
	return b, true
}

// frame handles one complete frame.
func (t *tap) frame() {
	switch t.ftype {
	case frameHeaders:
		frag, ok := t.unpad(t.payload, true)
		if !ok {
			t.dead = true
			return
		}
		t.block.Reset()
		t.headerOf = t.stream
		t.endOnHdr = t.flags&flagEndStream != 0
		t.headerFragment(frag)
	case frameContinuation:
		if t.headerOf != t.stream {
			t.dead = true
			return
		}
		t.headerFragment(t.payload)
	case frameData:
		if !t.collect {
			return
		}
		buf := t.solves[t.stream]
		data, ok := t.unpad(t.payload, false)
		if !ok || buf == nil {
			delete(t.solves, t.stream)
			return
		}
		if buf.Len()+len(data) > maxSolveBody {
			delete(t.solves, t.stream)
			return
		}
		buf.Write(data)
		if t.flags&flagEndStream != 0 {
			delete(t.solves, t.stream)
			t.solve(buf.Bytes())
		}
	case frameRSTStream:
		delete(t.solves, t.stream)
	}
}

func (t *tap) headerFragment(frag []byte) {
	if t.block.Len()+len(frag) > maxHeaderBlock {
		t.dead = true
		return
	}
	t.block.Write(frag)
	if t.flags&flagEndHeaders == 0 {
		return
	}
	// The whole block must go through the decoder even when we do not care about this
	// stream: HPACK is stateful across the connection.
	t.path = ""
	if _, err := t.dec.Write(t.block.Bytes()); err != nil {
		t.dead = true
		return
	}
	if err := t.dec.Close(); err != nil {
		t.dead = true
		return
	}
	t.block.Reset()
	stream := t.headerOf
	t.headerOf = 0
	if t.path == solvePath && !t.endOnHdr && len(t.solves) < maxSolves {
		t.solves[stream] = &bytes.Buffer{}
	}
}

// solve decodes a gRPC-framed SolveRequest and reports its build ref.
func (t *tap) solve(body []byte) {
	if len(body) < 5 || body[0] != 0 { // compressed messages are not decoded
		return
	}
	n := int(binary.BigEndian.Uint32(body[1:5]))
	if n > len(body)-5 {
		return
	}
	var req controlapi.SolveRequest
	if err := req.UnmarshalVT(body[5 : 5+n]); err != nil {
		return
	}
	if req.Ref != "" && !req.Internal && t.onSolve != nil {
		t.onSolve(req.Ref)
	}
}
