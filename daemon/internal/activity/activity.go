// Package activity keeps the node's audit feed: who connected, what was pruned, what the
// guards did. It is a bounded ring persisted to one JSON file.
package activity

import (
	"strconv"
	"sync"
	"time"

	"github.com/paulscode/kiln/daemon/internal/events"
	"github.com/paulscode/kiln/daemon/internal/fsutil"
	"github.com/paulscode/kiln/daemon/internal/model"
)

const maxEvents = 2000

type Log struct {
	mu    sync.Mutex
	path  string
	hub   *events.Hub
	items []model.ActivityEvent // oldest first
	seq   int64
	dirty bool
}

type file struct {
	Seq   int64                 `json:"seq"`
	Items []model.ActivityEvent `json:"items"`
}

// Open loads the feed from path.
func Open(path string, hub *events.Hub) *Log {
	l := &Log{path: path, hub: hub}
	var f file
	if _, err := fsutil.ReadJSON(path, &f); err == nil {
		l.items, l.seq = f.Items, f.Seq
	}
	return l
}

// Opt adds optional references to an event.
type Opt func(*model.ActivityEvent)

func Build(id string) Opt  { return func(e *model.ActivityEvent) { e.BuildID = id } }
func Client(id string) Opt { return func(e *model.ActivityEvent) { e.ClientID = id } }

// Add records an event and publishes it to the dashboard.
func (l *Log) Add(kind, level, message string, opts ...Opt) {
	l.mu.Lock()
	l.seq++
	ev := model.ActivityEvent{
		ID:      strconv.FormatInt(l.seq, 10),
		At:      time.Now().UTC(),
		Kind:    kind,
		Level:   level,
		Message: message,
	}
	for _, o := range opts {
		o(&ev)
	}
	l.items = append(l.items, ev)
	for len(l.items) > maxEvents {
		l.evictOneLocked()
	}
	l.dirty = true
	l.mu.Unlock()
	l.hub.Publish("activity", ev)
}

// noise are the kinds an unauthenticated stranger can cause. When the feed is full they go
// first, so nobody can push a record of who enrolled or signed in out of the feed by
// knocking on the door.
var noise = map[string]bool{"client.rejected": true, "auth.failed": true, "client.connected": true, "client.disconnected": true}

func (l *Log) evictOneLocked() {
	for i, ev := range l.items {
		if noise[ev.Kind] {
			l.items = append(l.items[:i], l.items[i+1:]...)
			return
		}
	}
	l.items = l.items[1:]
}

// Throttle lets through at most limit events a minute and counts the rest, so a flood is
// recorded as one summary line instead of thousands.
type Throttle struct {
	mu      sync.Mutex
	limit   int
	window  time.Time
	n       int
	dropped int
}

func NewThrottle(limit int) *Throttle { return &Throttle{limit: limit} }

// Allow reports whether to record this event, and how many were held back in the window
// that just ended (to be recorded as a summary).
func (t *Throttle) Allow() (ok bool, heldBack int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	if now.Sub(t.window) >= time.Minute {
		heldBack = t.dropped
		t.window, t.n, t.dropped = now, 0, 0
	}
	if t.n < t.limit {
		t.n++
		return true, heldBack
	}
	t.dropped++
	return false, heldBack
}

func (l *Log) Info(kind, msg string, opts ...Opt)  { l.Add(kind, "info", msg, opts...) }
func (l *Log) Warn(kind, msg string, opts ...Opt)  { l.Add(kind, "warn", msg, opts...) }
func (l *Log) Error(kind, msg string, opts ...Opt) { l.Add(kind, "error", msg, opts...) }

// List returns up to limit events, newest first, older than the cursor (an event id).
func (l *Log) List(limit int, cursor string) model.ActivityList {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	before := int64(1<<62 - 1)
	if cursor != "" {
		if v, err := strconv.ParseInt(cursor, 10, 64); err == nil {
			before = v
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	out := model.ActivityList{Items: []model.ActivityEvent{}}
	for i := len(l.items) - 1; i >= 0; i-- {
		ev := l.items[i]
		id, _ := strconv.ParseInt(ev.ID, 10, 64)
		if id >= before {
			continue
		}
		if len(out.Items) == limit {
			out.NextCursor = out.Items[len(out.Items)-1].ID
			break
		}
		out.Items = append(out.Items, ev)
	}
	return out
}

// Flush writes the feed to disk if it changed.
func (l *Log) Flush() {
	l.mu.Lock()
	if !l.dirty {
		l.mu.Unlock()
		return
	}
	f := file{Seq: l.seq, Items: append([]model.ActivityEvent(nil), l.items...)}
	l.dirty = false
	l.mu.Unlock()
	_ = fsutil.WriteJSON(l.path, f, 0o600)
}

// Run flushes periodically until stop is closed, then once more.
func (l *Log) Run(stop <-chan struct{}) {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			l.Flush()
			return
		case <-t.C:
			l.Flush()
		}
	}
}
