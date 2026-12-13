package builds

import (
	"context"
	"fmt"
	"strings"
	"time"

	controlapi "github.com/moby/buildkit/api/services/control"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/paulscode/kiln/daemon/internal/activity"
	"github.com/paulscode/kiln/daemon/internal/model"
)

const (
	// A stored log chunk absorbs output that follows it this closely, to keep the count down.
	coalesceWindowMs = 100
	coalesceMaxBytes = 16 << 10
	maxProgressItems = 40
	publishInterval  = 700 * time.Millisecond
	saveInterval     = 30 * time.Second
)

func tsPtr(ts *timestamppb.Timestamp) *time.Time {
	if ts == nil {
		return nil
	}
	t := ts.AsTime().UTC()
	return &t
}

func firstLine(s string, max int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > max {
		s = s[:max] + "…"
	}
	return s
}

// Attach follows BuildKit's build history for as long as ctx lives. It is the engine's
// ready hook: it runs once per buildkitd incarnation.
func (s *Store) Attach(ctx context.Context, ctl controlapi.ControlClient) {
	defer s.interruptAll("Interrupted: the build engine stopped while this build was running")
	for ctx.Err() == nil {
		stream, err := ctl.ListenBuildHistory(ctx, &controlapi.BuildHistoryRequest{})
		if err == nil {
			for {
				ev, rerr := stream.Recv()
				if rerr != nil {
					break
				}
				if ev.Record == nil {
					continue
				}
				switch ev.Type {
				case controlapi.BuildHistoryEventType_STARTED:
					s.started(ctx, ctl, ev.Record)
				case controlapi.BuildHistoryEventType_COMPLETE:
					s.completed(ev.Record)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func exporterInfo(rec *controlapi.BuildHistoryRecord) (types, names []string) {
	seen := map[string]bool{}
	for _, e := range rec.Exporters {
		if e == nil {
			continue
		}
		if !seen[e.Type] {
			seen[e.Type] = true
			types = append(types, e.Type)
		}
		if n := e.Attrs["name"]; n != "" {
			names = append(names, n)
		}
	}
	return types, names
}

// newBuildLocked creates the in-memory record for a build BuildKit just reported.
func (s *Store) newBuildLocked(rec *controlapi.BuildHistoryRecord) *build {
	started := time.Now().UTC()
	if t := tsPtr(rec.CreatedAt); t != nil {
		started = *t
	}
	b := &build{
		steps:      map[string]*model.BuildStep{},
		progress:   map[string]map[string]int{},
		warned:     map[string]bool{},
		logsLoaded: true,
		running:    true,
	}
	b.d.ID = rec.Ref
	b.d.Status = model.BuildRunning
	b.d.StartedAt = started
	types, names := exporterInfo(rec)
	describe(&b.d, rec.Frontend, rec.FrontendAttrs, types, names, s.platform)
	if a, ok := s.attrib[rec.Ref]; ok {
		b.d.ClientID = a.clientID
		b.d.ClientName = s.clients.Name(a.clientID)
		b.connID = a.connID
	}
	b.d.TypicalDurationMs = s.typicalLocked(&b.d.BuildSummary)
	s.builds[rec.Ref] = b
	return b
}

func (s *Store) started(ctx context.Context, ctl controlapi.ControlClient, rec *controlapi.BuildHistoryRecord) {
	s.mu.Lock()
	b := s.builds[rec.Ref]
	created := false
	if b != nil && !b.running {
		if t := tsPtr(rec.CreatedAt); t == nil || t.Equal(b.d.StartedAt) {
			// The same run reported again (the history stream reconnected while BuildKit
			// still listed the finished build as active): nothing new.
			s.mu.Unlock()
			return
		}
	}
	if b == nil || !b.running {
		// A finished ref seen starting again is a new build: BuildKit accepts a ref that is
		// no longer running, and replaces its own record of the old one. Kiln does the same
		// rather than let the new build run unrecorded.
		b = s.newBuildLocked(rec)
		created = true
	}
	follow := !b.statusOpen && !b.statusDone
	if follow {
		b.statusOpen = true
	}
	sum := b.summary()
	s.mu.Unlock()

	if created {
		s.hub.Publish("build", sum)
		who := ""
		if sum.ClientName != "" {
			who = " for " + sum.ClientName
		}
		s.act.Info("build.started", fmt.Sprintf("Build of %s (%s) started%s", sum.Project, strings.Join(sum.Platforms, ", "), who),
			activity.Build(sum.ID), activity.Client(sum.ClientID))
	}
	if follow {
		go s.follow(ctx, ctl, rec.Ref)
	}
}

func completionOf(rec *controlapi.BuildHistoryRecord) *completion {
	c := &completion{at: time.Now().UTC(), status: model.BuildSucceeded}
	if t := tsPtr(rec.CompletedAt); t != nil {
		c.at = *t
	}
	if rec.Error != nil && rec.Error.Code != 0 {
		c.err = clean(rec.Error.Message, maxErrorLen, true)
		c.status = model.BuildFailed
		// gRPC code 1 is CANCELLED: the client went away or pressed Ctrl-C.
		if rec.Error.Code == 1 || strings.Contains(c.err, "context canceled") {
			c.status = model.BuildCanceled
		}
	}
	return c
}

func (s *Store) completed(rec *controlapi.BuildHistoryRecord) {
	s.mu.Lock()
	b := s.builds[rec.Ref]
	if b == nil && s.skipImportLocked(rec) {
		s.mu.Unlock()
		return
	}
	if b == nil {
		// A build that ran while Kiln was not watching: keep what BuildKit remembers of it.
		b = s.newBuildLocked(rec)
		b.complete = completionOf(rec)
		b.d.Steps = model.StepCounts{
			Total:     int(rec.NumTotalSteps),
			Completed: int(rec.NumCompletedSteps),
			Cached:    int(rec.NumCachedSteps),
		}
		b.d.Warnings = int(rec.NumWarnings)
		after := s.finalizeLocked(b, true)
		s.mu.Unlock()
		after()
		return
	}
	if !b.running {
		s.mu.Unlock()
		return
	}
	b.complete = completionOf(rec)
	if b.statusDone || !b.statusOpen {
		after := s.finalizeLocked(b, false)
		s.mu.Unlock()
		after()
		return
	}
	s.mu.Unlock()
	// The progress stream normally ends right after; do not wait for it forever.
	ref := rec.Ref
	time.AfterFunc(5*time.Second, func() {
		s.mu.Lock()
		after := func() {}
		if b := s.builds[ref]; b != nil && b.running && b.complete != nil {
			after = s.finalizeLocked(b, false)
		}
		s.mu.Unlock()
		after()
	})
}

// follow consumes one build's progress stream.
func (s *Store) follow(ctx context.Context, ctl controlapi.ControlClient, ref string) {
	stream, err := ctl.Status(ctx, &controlapi.StatusRequest{Ref: ref})
	if err == nil {
		for {
			resp, rerr := stream.Recv()
			if rerr != nil {
				break
			}
			s.apply(ref, resp)
		}
	}
	s.mu.Lock()
	after := func() {}
	if b := s.builds[ref]; b != nil {
		b.statusDone, b.statusOpen = true, false
		if b.running && b.complete != nil {
			after = s.finalizeLocked(b, false)
		}
	}
	s.mu.Unlock()
	after()
}

func stepStatus(v *controlapi.Vertex) string {
	switch {
	case v.Error != "":
		if strings.Contains(v.Error, "context canceled") {
			return model.StepCanceled
		}
		return model.StepError
	case v.Completed != nil:
		if v.Cached {
			return model.StepCached
		}
		return model.StepDone
	case v.Started != nil:
		return model.StepRunning
	}
	return model.StepPending
}

// apply folds one progress message into the build and forwards it to live subscribers.
func (s *Store) apply(ref string, resp *controlapi.StatusResponse) {
	s.mu.Lock()
	b := s.builds[ref]
	if b == nil || !b.running {
		s.mu.Unlock()
		return
	}
	touched := map[string]bool{}
	for _, v := range resp.Vertexes {
		st := b.steps[v.Digest]
		if st == nil {
			if len(b.steps) >= maxStepsPerBuild {
				continue
			}
			st = &model.BuildStep{ID: clean(v.Digest, 128, false), Index: len(b.steps), Inputs: []string{}}
			b.steps[v.Digest] = st
		}
		st.Name = clean(v.Name, maxNameLen, false)
		st.Stage = stageOf(st.Name)
		st.Internal = isInternal(st.Name)
		inputs := v.Inputs
		if len(inputs) > 64 {
			inputs = inputs[:64]
		}
		st.Inputs = append([]string{}, inputs...)
		st.Cached = v.Cached
		st.StartedAt = tsPtr(v.Started)
		st.CompletedAt = tsPtr(v.Completed)
		st.DurationMs = 0
		if st.StartedAt != nil && st.CompletedAt != nil {
			st.DurationMs = st.CompletedAt.Sub(*st.StartedAt).Milliseconds()
		}
		st.Error = clean(v.Error, maxErrorLen, true)
		st.Status = stepStatus(v)
		if st.Status != model.StepRunning {
			st.Progress = nil
			delete(b.progress, st.ID)
		}
		touched[st.ID] = true
	}
	for _, vs := range resp.Statuses {
		st := b.steps[vs.Vertex]
		if st == nil || st.Status != model.StepRunning {
			continue
		}
		idx := b.progress[st.ID]
		if idx == nil {
			idx = map[string]int{}
			b.progress[st.ID] = idx
		}
		item := model.StepProgress{ID: clean(vs.ID, maxFieldLen, false), Name: clean(vs.Name, maxFieldLen, false), Current: vs.Current, Total: vs.Total, Done: vs.Completed != nil}
		if item.Name == "" {
			item.Name = vs.ID
		}
		if i, ok := idx[vs.ID]; ok && i < len(st.Progress) {
			st.Progress[i] = item
		} else if len(st.Progress) < maxProgressItems {
			idx[vs.ID] = len(st.Progress)
			st.Progress = append(st.Progress, item)
		}
		touched[st.ID] = true
	}
	limit := s.settings.Get().History.MaxLogBytesPerBuild
	for _, l := range resp.Logs {
		if len(l.Msg) == 0 {
			continue
		}
		data := strings.ToValidUTF8(string(l.Msg), "�")
		var t int64
		if ts := tsPtr(l.Timestamp); ts != nil {
			if t = ts.Sub(b.d.StartedAt).Milliseconds(); t < 0 {
				t = 0
			}
		}
		stream := 1
		if l.Stream == 2 {
			stream = 2
		}
		chunk := model.LogChunk{Step: l.Vertex, T: t, Stream: stream, Data: data}
		b.emit("log", chunk)
		if st := b.steps[l.Vertex]; st != nil {
			st.LogBytes += int64(len(data))
			touched[st.ID] = true
		}
		if b.d.LogBytes+int64(len(data)) > limit {
			b.d.LogTruncated = true
			continue
		}
		b.d.LogBytes += int64(len(data))
		if n := len(b.logs); n > 0 {
			last := &b.logs[n-1]
			if last.Step == chunk.Step && last.Stream == chunk.Stream && t-last.T < coalesceWindowMs && len(last.Data) < coalesceMaxBytes {
				last.Data += data
				continue
			}
		}
		b.logs = append(b.logs, chunk)
	}
	for _, w := range resp.Warnings {
		key := w.Vertex + "\x00" + string(w.Short)
		if !b.warned[key] {
			b.warned[key] = true
			b.d.Warnings++
		}
	}
	for id := range touched {
		// A copy that shares nothing: subscribers marshal it without the store's lock.
		cp := *b.steps[id]
		cp.Inputs = append([]string{}, cp.Inputs...)
		cp.Progress = append([]model.StepProgress(nil), cp.Progress...)
		b.emit("step", cp)
	}
	var pub *model.BuildSummary
	if time.Since(b.lastPub) >= publishInterval {
		sum := b.summary()
		pub = &sum
		b.lastPub, b.pubPending = time.Now(), false
		b.emit("build", sum)
	} else {
		b.pubPending = true
	}
	s.mu.Unlock()
	if pub != nil {
		s.hub.Publish("build", *pub)
	}
}

// finalizeLocked closes out a build. Call with the lock held; run the returned function
// after releasing it (it notifies other packages).
func (s *Store) finalizeLocked(b *build, imported bool) func() {
	if !b.running {
		return func() {}
	}
	c := b.complete
	if c == nil {
		c = &completion{at: time.Now().UTC(), status: model.BuildCanceled}
	}
	b.running = false
	b.connID = 0
	d := &b.d
	d.Status = c.status
	at := c.at
	if at.Before(d.StartedAt) {
		at = d.StartedAt
	}
	d.CompletedAt = &at
	d.DurationMs = at.Sub(d.StartedAt).Milliseconds()
	if c.err != "" {
		d.ErrorDetail = c.err
		d.Error = firstLine(c.err, 300)
	}
	// Steps that never finished did not run to completion: say so rather than leave them spinning.
	for _, st := range b.steps {
		if st.Status == model.StepRunning || st.Status == model.StepPending {
			if d.Status == model.BuildSucceeded {
				st.Status = model.StepDone
			} else {
				st.Status = model.StepCanceled
			}
			st.Progress = nil
		}
	}
	if !imported {
		d.Steps = b.counts()
	}
	b.progress, b.warned = nil, nil
	b.logsUsed = time.Now()
	sum := b.summary()
	s.saveLocked(b)
	logs := b.logs
	b.emit("build", sum)
	b.emit("end", map[string]string{"status": sum.Status})
	for sb := range b.subs {
		close(sb.c)
	}
	b.subs = nil
	idle := true
	for _, other := range s.builds {
		if other.running {
			idle = false
			break
		}
	}
	onFinished, onIdle := s.OnFinished, s.OnIdle
	id := d.ID
	return func() {
		s.writeLogs(id, logs)
		s.hub.Publish("build", sum)
		if imported {
			return
		}
		level, verb := "info", "succeeded"
		switch sum.Status {
		case model.BuildFailed:
			level, verb = "error", "failed"
		case model.BuildCanceled:
			level, verb = "warn", "was canceled"
		}
		msg := fmt.Sprintf("Build of %s (%s) %s after %s", sum.Project, strings.Join(sum.Platforms, ", "), verb, (time.Duration(sum.DurationMs) * time.Millisecond).Round(time.Second))
		if sum.Error != "" && sum.Status == model.BuildFailed {
			msg += ": " + sum.Error
		}
		s.act.Add("build.finished", level, msg, activity.Build(sum.ID), activity.Client(sum.ClientID))
		if sum.ClientID != "" {
			s.clients.BuildSeen(sum.ClientID)
		}
		if onFinished != nil {
			onFinished(sum)
		}
		if idle && onIdle != nil {
			onIdle()
		}
	}
}

// interruptAll finishes every running build as canceled, with a reason.
func (s *Store) interruptAll(reason string) {
	s.mu.Lock()
	var after []func()
	for _, b := range s.builds {
		if !b.running {
			continue
		}
		if b.complete == nil {
			b.complete = &completion{at: time.Now().UTC(), status: model.BuildCanceled, err: reason}
		}
		after = append(after, s.finalizeLocked(b, false))
	}
	s.mu.Unlock()
	for _, fn := range after {
		fn()
	}
}

// Pulse publishes running builds whose last change was throttled, and checkpoints their
// records so a crash leaves a trace. Call about once a second.
func (s *Store) Pulse() {
	var pubs []model.BuildSummary
	s.mu.Lock()
	for _, b := range s.builds {
		if !b.running {
			continue
		}
		if b.pubPending && time.Since(b.lastPub) >= publishInterval {
			sum := b.summary()
			pubs = append(pubs, sum)
			b.lastPub, b.pubPending = time.Now(), false
			b.emit("build", sum)
		}
		if time.Since(b.logsUsed) >= saveInterval {
			b.logsUsed = time.Now()
			s.saveLocked(b)
		}
	}
	s.mu.Unlock()
	for _, sum := range pubs {
		s.hub.Publish("build", sum)
	}
}
