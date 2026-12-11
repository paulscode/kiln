package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

func itoa(n int) string { return strconv.Itoa(n) }

func atoi(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

const (
	ssePing         = 15 * time.Second
	sseWriteTimeout = 20 * time.Second
)

// stream is a server-sent event response.
type stream struct {
	w  http.ResponseWriter
	rc *http.ResponseController
}

func openStream(w http.ResponseWriter) *stream {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("Connection", "keep-alive")
	// Ask any proxy in front not to buffer the stream.
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	st := &stream{w: w, rc: http.NewResponseController(w)}
	_ = st.comment("connected")
	return st
}

// write sends raw bytes with a deadline, so a client that stopped reading is dropped.
func (st *stream) write(b []byte) error {
	_ = st.rc.SetWriteDeadline(time.Now().Add(sseWriteTimeout))
	if _, err := st.w.Write(b); err != nil {
		return err
	}
	return st.rc.Flush()
}

func (st *stream) comment(text string) error { return st.write([]byte(": " + text + "\n\n")) }

func (st *stream) send(name string, data []byte) error {
	return st.write(fmt.Appendf(nil, "event: %s\ndata: %s\n\n", name, data))
}

func (st *stream) sendJSON(name string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return st.send(name, data)
}

// globalEvents is GET /events: everything the dashboard needs to stay live.
func (s *Server) globalEvents(w http.ResponseWriter, r *http.Request) {
	sub := s.Hub.Subscribe(512)
	defer sub.Close()
	st := openStream(w)
	if st.sendJSON("hello", map[string]any{"node": s.node()}) != nil {
		return
	}
	ping := time.NewTicker(ssePing)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-sub.Dropped:
			// Fell too far behind: end the stream; the dashboard reconnects and refetches.
			return
		case ev := <-sub.C:
			if st.send(ev.Name, ev.Data) != nil {
				return
			}
		case <-ping.C:
			if st.comment("ping") != nil {
				return
			}
		}
	}
}

// buildEvents is GET /builds/{id}/events. For a running build it first replays the steps
// and output so far, then follows live, so a client that builds its view from this stream
// alone has neither gaps nor duplicates. For a finished build it sends the summary and ends.
func (s *Server) buildEvents(w http.ResponseWriter, r *http.Request) {
	detail, logs, ch, cancel, ok := s.Builds.Subscribe(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "No such build")
		return
	}
	defer cancel()
	st := openStream(w)
	if st.sendJSON("build", detail.BuildSummary) != nil {
		return
	}
	if ch == nil {
		_ = st.sendJSON("end", map[string]string{"status": detail.Status})
		return
	}
	for i := range detail.StepList {
		if st.sendJSON("step", detail.StepList[i]) != nil {
			return
		}
	}
	for i := range logs {
		if st.sendJSON("log", logs[i]) != nil {
			return
		}
	}
	ping := time.NewTicker(ssePing)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, open := <-ch:
			if !open {
				return
			}
			if st.sendJSON(ev.Name, ev.Data) != nil {
				return
			}
			if ev.Name == "end" {
				return
			}
		case <-ping.C:
			if st.comment("ping") != nil {
				return
			}
		}
	}
}
