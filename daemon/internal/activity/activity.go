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
	mu     sync.Mutex
	path   string
	hub    *events.Hub
	items  []model.ActivityEvent // oldest first
	seq    int64
	dirty  bool
	notify func(model.ActivityEvent)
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

// OnEvent registers a callback invoked for every new event (used by notifications).
func (l *Log) OnEvent(fn func(model.ActivityEvent)) {
	l.mu.Lock()
	l.notify = fn
	l.mu.Unlock()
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
	if len(l.items) > maxEvents {
		l.items = append([]model.ActivityEvent(nil), l.items[len(l.items)-maxEvents:]...)
	}
	l.dirty = true
	notify := l.notify
	l.mu.Unlock()
	l.hub.Publish("activity", ev)
	if notify != nil {
		notify(ev)
	}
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
