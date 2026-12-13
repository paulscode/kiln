package frontdoor

import (
	"bytes"
	"encoding/binary"
	"strings"

	controlapi "github.com/moby/buildkit/api/services/control"
	"golang.org/x/net/http/httpguts"
	"golang.org/x/net/http2/hpack"
)

// tap watches the client→buildkitd byte stream, frame by frame, before the bytes are
// passed on. It follows HTTP/2 framing just closely enough to read each request's headers
// and the body of BuildKit "Solve" requests. That tells Kiln which client started which
// build (BuildKit itself does not record that), and lets it refuse the requests BuildKit
// would let one client make against another client's build:
//
//   - a frontend (LLBBridge) call names its build only by a header; BuildKit accepts any
//     running build's id from anyone. Kiln passes it only for builds this client started.
//   - a session stream registers under a client-chosen id, replacing any session already
//     registered under it. Kiln refuses an id another client's connection holds.
//
// It never changes the bytes. When feed returns false the connection must be closed before
// those bytes are written. That includes anything the tap cannot follow: it fails closed,
// because a request it cannot read is a request it cannot check.
type tap struct {
	pol  tapPolicy
	dead bool
	why  string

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

	dec        *hpack.Decoder
	lastOpen   uint32 // highest stream id a HEADERS frame has opened
	badHeader  bool   // the block being decoded has a field grpc-go would refuse
	sawRegular bool   // ...and has had a regular (non-pseudo) field
	pseudo     map[string]bool
	path       string
	buildIDs   []string
	sessions   []string
	solves     map[uint32]*bytes.Buffer
}

// tapPolicy is what the tap asks before letting a request through. Each method returns
// "" to allow, or the reason for refusing.
type tapPolicy interface {
	// solve is a Control/Solve request with this ref, using these sessions; internal
	// solves leave no history.
	solve(ref string, internal bool, sessions []string) string
	// newSolve is the start of a Control/Solve request, before its body is read.
	newSolve() string
	// bridge is a frontend (LLBBridge) call carrying these build ids.
	bridge(buildIDs []string) string
	// session is a session stream registering these ids.
	session(ids []string) string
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
	controlService = "moby.buildkit.v1.Control"
	bridgeService  = "moby.buildkit.v1.frontend.LLBBridge"
	buildIDHeader  = "buildkit-controlapi-buildid"
	sessionHeader  = "x-docker-expose-session-uuid"
	maxHeaderBlock = 1 << 20
	maxSolveBody   = 16 << 20
	maxSolves      = 64
	// maxBuffered bounds what one connection's tap holds across all streams at once.
	maxBuffered = 32 << 20
)

func newTap(pol tapPolicy) *tap {
	t := &tap{pol: pol, prefaceLeft: len(clientPreface), solves: map[uint32]*bytes.Buffer{}, pseudo: map[string]bool{}}
	t.dec = hpack.NewDecoder(4096, func(f hpack.HeaderField) {
		// Refuse whatever grpc-go's framer would refuse. It answers such a block by resetting
		// only that stream, so a block the tap read but the server never acted on must not
		// pass either: the two would no longer agree on what each stream is.
		if !validField(f) {
			t.badHeader = true
		}
		// The framer's other rules: pseudo-headers come first, each at most once.
		if strings.HasPrefix(f.Name, ":") {
			if t.sawRegular || t.pseudo[f.Name] {
				t.badHeader = true
			}
			t.pseudo[f.Name] = true
		} else {
			t.sawRegular = true
		}
		switch strings.ToLower(f.Name) {
		case ":path":
			t.path = f.Value
		case buildIDHeader:
			t.buildIDs = append(t.buildIDs, f.Value)
		case sessionHeader:
			t.sessions = append(t.sessions, f.Value)
		}
	})
	// buildkitd's server keeps HTTP/2's default 4096-byte table and refuses a client that
	// asks for more; so does the tap.
	t.dec.SetAllowedMaxDynamicTableSize(4096)
	t.dec.SetMaxStringLength(64 << 10)
	return t
}

// feed shows the tap the next bytes of the stream. It returns false if they must not be
// passed on; the connection is then finished. It must not retain p.
func (t *tap) feed(p []byte) (ok bool) {
	if t.dead {
		return false
	}
	defer func() {
		if recover() != nil {
			t.fail("unreadable request stream")
			ok = false
		}
	}()
	for len(p) > 0 && !t.dead {
		p = t.step(p)
	}
	return !t.dead
}

func (t *tap) fail(why string) {
	if !t.dead {
		t.dead, t.why = true, why
	}
}

func (t *tap) step(p []byte) []byte {
	if t.prefaceLeft > 0 {
		n := min(t.prefaceLeft, len(p))
		off := len(clientPreface) - t.prefaceLeft
		if string(p[:n]) != clientPreface[off:off+n] {
			t.fail("not an HTTP/2 client")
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
			t.fail("oversized frame")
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

// validField reports whether grpc-go's HTTP/2 framer accepts a header field: a lowercase
// token for a name (or one of the request pseudo-headers) and no control characters in the
// value.
func validField(f hpack.HeaderField) bool {
	if strings.HasPrefix(f.Name, ":") {
		switch f.Name {
		case ":method", ":scheme", ":path", ":authority":
		default:
			return false
		}
	} else if f.Name == "" || !httpguts.ValidHeaderFieldName(f.Name) || strings.ToLower(f.Name) != f.Name {
		return false
	}
	return httpguts.ValidHeaderFieldValue(f.Value)
}

// frame handles one complete frame.
func (t *tap) frame() {
	if t.headerOf != 0 && t.ftype != frameContinuation {
		// HTTP/2 allows nothing between a header block's frames.
		t.fail("frame inside a header block")
		return
	}
	switch t.ftype {
	case frameHeaders:
		// Every header block must open a new stream: a client's stream ids are odd and only
		// ever increase, and a gRPC client sends no trailers. Anything else (a stream id
		// used again, perhaps after the server reset it) is refused, so that each request
		// the server sees is one the tap checked as a new request.
		if t.stream%2 == 0 || t.stream <= t.lastOpen {
			t.fail("HEADERS on a stream that is not new")
			return
		}
		t.lastOpen = t.stream
		frag, ok := t.unpad(t.payload, true)
		if !ok {
			t.fail("malformed HEADERS frame")
			return
		}
		t.block.Reset()
		t.headerOf = t.stream
		t.endOnHdr = t.flags&flagEndStream != 0
		t.headerFragment(frag)
	case frameContinuation:
		if t.headerOf != t.stream {
			t.fail("malformed CONTINUATION frame")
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
			t.fail("malformed DATA frame")
			return
		}
		if buf.Len()+len(data) > maxSolveBody || t.buffered()+len(data) > maxBuffered {
			t.fail("Solve request too large")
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
		t.fail("header block too large")
		return
	}
	t.block.Write(frag)
	if t.flags&flagEndHeaders == 0 {
		return
	}
	// The whole block must go through the decoder even when we do not care about this
	// stream: HPACK is stateful across the connection.
	t.path, t.buildIDs, t.sessions, t.badHeader, t.sawRegular = "", t.buildIDs[:0], t.sessions[:0], false, false
	clear(t.pseudo)
	if _, err := t.dec.Write(t.block.Bytes()); err != nil {
		t.fail("unreadable header block")
		return
	}
	if err := t.dec.Close(); err != nil {
		t.fail("unreadable header block")
		return
	}
	t.block.Reset()
	stream := t.headerOf
	t.headerOf = 0
	if t.badHeader {
		t.fail("invalid header field")
		return
	}
	service, method := grpcMethod(t.path)
	switch {
	case service == bridgeService || len(t.buildIDs) > 0:
		// Any request naming a build is checked, whichever service it claims to be for.
		if why := t.pol.bridge(t.buildIDs); why != "" {
			t.fail(why)
		}
	}
	if t.dead {
		return
	}
	if len(t.sessions) > 0 {
		if why := t.pol.session(t.sessions); why != "" {
			t.fail(why)
			return
		}
	}
	if service == controlService && method == "Solve" {
		if why := t.pol.newSolve(); why != "" {
			t.fail(why)
			return
		}
		if t.endOnHdr {
			return // no body: BuildKit refuses it
		}
		if len(t.solves) >= maxSolves {
			t.fail("too many Solve requests at once")
			return
		}
		t.solves[stream] = &bytes.Buffer{}
	}
}

// grpcMethod splits a request path the way grpc-go routes it.
func grpcMethod(path string) (service, method string) {
	p := strings.TrimPrefix(path, "/")
	i := strings.LastIndex(p, "/")
	if i < 0 {
		return "", ""
	}
	return p[:i], p[i+1:]
}

func (t *tap) buffered() int {
	n := 0
	for _, b := range t.solves {
		n += b.Len()
	}
	return n
}

// solve decodes a gRPC-framed SolveRequest and hands its build ref to the policy. A Solve
// the tap cannot read (compressed, or not one message) is refused: its build would be
// one Kiln cannot account for.
func (t *tap) solve(body []byte) {
	if len(body) < 5 || body[0] != 0 {
		t.fail("compressed Solve requests are not accepted")
		return
	}
	n := int(binary.BigEndian.Uint32(body[1:5]))
	if n != len(body)-5 {
		t.fail("malformed Solve request")
		return
	}
	var req controlapi.SolveRequest
	if err := req.UnmarshalVT(body[5:]); err != nil {
		t.fail("malformed Solve request")
		return
	}
	sessions := []string{req.Session, req.SourcePolicySession}
	for k, v := range req.FrontendAttrs {
		if strings.HasPrefix(strings.ToLower(k), "local-sessionid:") {
			sessions = append(sessions, v)
		}
	}
	if why := t.pol.solve(req.Ref, req.Internal, sessions); why != "" {
		t.fail(why)
	}
}
