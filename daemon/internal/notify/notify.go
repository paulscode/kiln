// Package notify delivers Kiln's notifications to ntfy topics and generic webhooks.
package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/paulscode/kiln/daemon/internal/model"
)

// Message is one notification.
type Message struct {
	// Event is one of the NotifyEvent values in the API contract.
	Event string `json:"event"`
	Title string `json:"title"`
	Body  string `json:"body"`
	// Level is info, warn or error.
	Level string    `json:"level"`
	Node  string    `json:"node"`
	At    time.Time `json:"at"`
	// Build is set for build events.
	Build *model.BuildSummary `json:"build,omitempty"`
}

type Notifier struct {
	targets  func() []model.NotifyTarget
	nodeName func() string
	log      *slog.Logger
	client   *http.Client
	queue    chan job
}

type job struct {
	target model.NotifyTarget
	msg    Message
}

func New(targets func() []model.NotifyTarget, nodeName func() string, log *slog.Logger) *Notifier {
	return &Notifier{
		targets: targets, nodeName: nodeName, log: log,
		client: &http.Client{Timeout: 15 * time.Second},
		queue:  make(chan job, 256),
	}
}

func wants(t model.NotifyTarget, event string) bool {
	if !t.Enabled {
		return false
	}
	for _, e := range t.Events {
		if e == event {
			return true
		}
	}
	return false
}

// Send queues msg for every target subscribed to its event.
func (n *Notifier) Send(msg Message) {
	msg.Node = n.nodeName()
	if msg.At.IsZero() {
		msg.At = time.Now().UTC()
	}
	for _, t := range n.targets() {
		if !wants(t, msg.Event) {
			continue
		}
		select {
		case n.queue <- job{target: t, msg: msg}:
		default:
			n.log.Warn("notification queue is full; dropping a notification", "target", t.Name)
		}
	}
}

// BuildFinished turns a finished build into the notifications targets asked for.
func (n *Notifier) BuildFinished(b model.BuildSummary) {
	dur := (time.Duration(b.DurationMs) * time.Millisecond).Round(time.Second)
	what := fmt.Sprintf("%s (%s)", b.Project, strings.Join(b.Platforms, ", "))
	for _, t := range n.targets() {
		var msg *Message
		long := b.DurationMs >= int64(t.MinDurationSec)*1000
		switch {
		case b.Status == model.BuildFailed && wants(t, "build.failed"):
			msg = &Message{Event: "build.failed", Level: "error", Title: "Build failed: " + what, Body: fmt.Sprintf("Failed after %s. %s", dur, b.Error)}
		case b.Status == model.BuildSucceeded && wants(t, "build.succeeded") && long:
			msg = &Message{Event: "build.succeeded", Level: "info", Title: "Build finished: " + what, Body: fmt.Sprintf("Succeeded in %s.", dur)}
		case b.Status == model.BuildSucceeded && wants(t, "build.slow") && t.MinDurationSec > 0 && long:
			msg = &Message{Event: "build.slow", Level: "info", Title: "Long build finished: " + what, Body: fmt.Sprintf("Succeeded in %s.", dur)}
		}
		if msg == nil {
			continue
		}
		msg.Node, msg.At = n.nodeName(), time.Now().UTC()
		bc := b
		msg.Build = &bc
		select {
		case n.queue <- job{target: t, msg: *msg}:
		default:
		}
	}
}

// Test delivers a test message to one target right now and reports the outcome.
func (n *Notifier) Test(ctx context.Context, t model.NotifyTarget) error {
	return n.deliver(ctx, t, Message{
		Event: "test", Level: "info", Title: "Kiln test notification",
		Body: "If you can read this, notifications from this Kiln node work.",
		Node: n.nodeName(), At: time.Now().UTC(),
	})
}

func (n *Notifier) deliver(ctx context.Context, t model.NotifyTarget, msg Message) error {
	var req *http.Request
	var err error
	switch t.Type {
	case "ntfy":
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, t.URL, strings.NewReader(msg.Body))
		if err != nil {
			return err
		}
		req.Header.Set("Title", headerSafe("["+msg.Node+"] "+msg.Title))
		switch msg.Level {
		case "error":
			req.Header.Set("Priority", "high")
			req.Header.Set("Tags", "x")
		case "warn":
			req.Header.Set("Tags", "warning")
		default:
			req.Header.Set("Tags", "white_check_mark")
		}
		if t.Token != "" {
			req.Header.Set("Authorization", "Bearer "+t.Token)
		}
	default:
		body, merr := json.Marshal(msg)
		if merr != nil {
			return merr
		}
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, t.URL, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Kiln-Event", msg.Event)
		if t.Secret != "" {
			mac := hmac.New(sha256.New, []byte(t.Secret))
			mac.Write(body)
			req.Header.Set("X-Kiln-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		}
	}
	req.Header.Set("User-Agent", "kiln")
	resp, err := n.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("the server answered %s", resp.Status)
	}
	return nil
}

// Run delivers queued notifications until stop is closed, retrying a few times.
func (n *Notifier) Run(stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		case j := <-n.queue:
			delay := 2 * time.Second
			for attempt := 1; attempt <= 4; attempt++ {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				err := n.deliver(ctx, j.target, j.msg)
				cancel()
				if err == nil {
					break
				}
				n.log.Warn("notification delivery failed", "target", j.target.Name, "attempt", attempt, "error", err)
				if attempt == 4 {
					break
				}
				select {
				case <-stop:
					return
				case <-time.After(delay):
				}
				delay *= 3
			}
		}
	}
}

// headerSafe drops what an HTTP header cannot carry (any control character would make the
// request fail, and the notification with it) and keeps it to a sensible length.
func headerSafe(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	if len(s) > 250 {
		s = s[:250]
	}
	return s
}
