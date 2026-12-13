package builds

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	controlapi "github.com/moby/buildkit/api/services/control"
	"google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/paulscode/kiln/daemon/internal/activity"
	"github.com/paulscode/kiln/daemon/internal/events"
	"github.com/paulscode/kiln/daemon/internal/model"
	"github.com/paulscode/kiln/daemon/internal/settings"
)

// chanStream is a fake server-streaming gRPC client fed from a channel.
type chanStream[T any] struct {
	grpc.ClientStream
	ctx context.Context
	ch  <-chan *T
}

func (s *chanStream[T]) Recv() (*T, error) {
	select {
	case <-s.ctx.Done():
		return nil, s.ctx.Err()
	case v, ok := <-s.ch:
		if !ok {
			return nil, io.EOF
		}
		return v, nil
	}
}

type fakeCtl struct {
	controlapi.ControlClient
	history chan *controlapi.BuildHistoryEvent
	mu      sync.Mutex
	status  map[string]chan *controlapi.StatusResponse
}

func newFakeCtl() *fakeCtl {
	return &fakeCtl{history: make(chan *controlapi.BuildHistoryEvent, 16), status: map[string]chan *controlapi.StatusResponse{}}
}

func (f *fakeCtl) statusChan(ref string) chan *controlapi.StatusResponse {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.status[ref] == nil {
		f.status[ref] = make(chan *controlapi.StatusResponse, 64)
	}
	return f.status[ref]
}

func (f *fakeCtl) ListenBuildHistory(ctx context.Context, _ *controlapi.BuildHistoryRequest, _ ...grpc.CallOption) (grpc.ServerStreamingClient[controlapi.BuildHistoryEvent], error) {
	return &chanStream[controlapi.BuildHistoryEvent]{ctx: ctx, ch: f.history}, nil
}

func (f *fakeCtl) Status(ctx context.Context, req *controlapi.StatusRequest, _ ...grpc.CallOption) (grpc.ServerStreamingClient[controlapi.StatusResponse], error) {
	return &chanStream[controlapi.StatusResponse]{ctx: ctx, ch: f.statusChan(req.Ref)}, nil
}

type fakeClients struct {
	mu    sync.Mutex
	seen  map[string]int
	names map[string]string
}

func (c *fakeClients) Name(id string) string { return c.names[id] }
func (c *fakeClients) BuildSeen(id string) {
	c.mu.Lock()
	c.seen[id]++
	c.mu.Unlock()
}

type rig struct {
	store   *Store
	ctl     *fakeCtl
	clients *fakeClients
	hub     *events.Hub
	dir     string
	cancel  context.CancelFunc
	done    chan struct{}
}

func newRig(t *testing.T, dir string) *rig {
	t.Helper()
	hub := events.NewHub()
	act := activity.Open(filepath.Join(dir, "activity.json"), hub)
	st, err := settings.Open(dir, dir, "node")
	if err != nil {
		t.Fatal(err)
	}
	cl := &fakeClients{seen: map[string]int{}, names: map[string]string{"c1": "laptop"}}
	store := Open(filepath.Join(dir, "history"), hub, act, st, cl, "linux/arm64")
	r := &rig{store: store, ctl: newFakeCtl(), clients: cl, hub: hub, dir: dir, done: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	go func() { defer close(r.done); store.Attach(ctx, r.ctl) }()
	t.Cleanup(func() { cancel(); <-r.done })
	return r
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func ts(t time.Time) *timestamppb.Timestamp { return timestamppb.New(t) }

func record(ref string, start time.Time) *controlapi.BuildHistoryRecord {
	return &controlapi.BuildHistoryRecord{
		Ref:      ref,
		Frontend: "dockerfile.v0",
		FrontendAttrs: map[string]string{
			"platform": "linux/arm64", "target": "runtime", "filename": "Dockerfile",
			"vcs:source": "https://user:hunter2@github.com/example/photo-vault.git", "vcs:revision": "0123abc-dirty",
			"build-arg:VERSION": "1.2.3", "build-arg:NPM_TOKEN": "sekrit", "label:org.example": "x",
		},
		Exporters: []*controlapi.Exporter{{Type: "oci"}},
		CreatedAt: ts(start),
	}
}

func TestBuildIsFollowedFromStartToFinish(t *testing.T) {
	r := newRig(t, t.TempDir())
	start := time.Now().Add(-90 * time.Second).UTC()
	r.store.Attribute("b1", "c1", 7)
	r.store.CancelConn = func(id uint64) bool { return id == 7 }
	var cbMu sync.Mutex
	var finished []model.BuildSummary
	idle := 0
	r.store.OnFinished = func(s model.BuildSummary) { cbMu.Lock(); finished = append(finished, s); cbMu.Unlock() }
	r.store.OnIdle = func() { cbMu.Lock(); idle++; cbMu.Unlock() }

	r.ctl.history <- &controlapi.BuildHistoryEvent{Type: controlapi.BuildHistoryEventType_STARTED, Record: record("b1", start)}
	waitFor(t, "the build to appear", func() bool { return r.store.ActiveCount() == 1 })

	d, _ := r.store.Get("b1")
	if d.Project != "photo-vault" || d.Target != "runtime" || d.Revision != "0123abc" || !d.Dirty {
		t.Errorf("derived fields wrong: project=%q target=%q rev=%q dirty=%v", d.Project, d.Target, d.Revision, d.Dirty)
	}
	if strings.Contains(d.Source, "hunter2") {
		t.Errorf("credentials in the VCS URL were kept: %q", d.Source)
	}
	if d.BuildArgs["VERSION"] != "1.2.3" || d.BuildArgs["NPM_TOKEN"] == "sekrit" {
		t.Errorf("build args not handled: %v", d.BuildArgs)
	}
	if d.ClientID != "c1" || d.ClientName != "laptop" || !d.Cancelable {
		t.Errorf("attribution missing: %+v cancelable=%v", d.BuildSummary, d.Cancelable)
	}

	_, _, live, cancelSub, ok := r.store.Subscribe("b1")
	if !ok || live == nil {
		t.Fatal("could not subscribe to a running build")
	}
	defer cancelSub()

	st := r.ctl.statusChan("b1")
	st <- &controlapi.StatusResponse{Vertexes: []*controlapi.Vertex{
		{Digest: "sha256:a", Name: "[internal] load build definition from Dockerfile", Started: ts(start), Completed: ts(start.Add(time.Second))},
		{Digest: "sha256:b", Name: "[builder 1/3] FROM docker.io/library/alpine", Started: ts(start), Completed: ts(start.Add(2 * time.Second)), Cached: true},
		{Digest: "sha256:c", Name: "[builder 2/3] RUN make", Inputs: []string{"sha256:b"}, Started: ts(start.Add(2 * time.Second))},
	}}
	st <- &controlapi.StatusResponse{
		Statuses: []*controlapi.VertexStatus{{ID: "extracting sha256:fea5", Vertex: "sha256:c", Current: 10, Total: 100}},
		Logs: []*controlapi.VertexLog{
			{Vertex: "sha256:c", Timestamp: ts(start.Add(3 * time.Second)), Stream: 1, Msg: []byte("compiling main.c\n")},
			{Vertex: "sha256:c", Timestamp: ts(start.Add(3 * time.Second).Add(10 * time.Millisecond)), Stream: 1, Msg: []byte("compiling util.c\n")},
			{Vertex: "sha256:c", Timestamp: ts(start.Add(4 * time.Second)), Stream: 2, Msg: []byte("warning: \xff bad utf8\n")},
		},
		Warnings: []*controlapi.VertexWarning{{Vertex: "sha256:c", Short: []byte("FromAsCasing")}, {Vertex: "sha256:c", Short: []byte("FromAsCasing")}},
	}
	waitFor(t, "progress to be applied", func() bool {
		d, _ := r.store.Get("b1")
		return len(d.StepList) == 3 && d.LogBytes > 0
	})
	d, _ = r.store.Get("b1")
	if d.Steps.Total != 2 || d.Steps.Cached != 1 || d.Steps.Running != 1 {
		t.Errorf("step counts (internal steps excluded): %+v", d.Steps)
	}
	if d.StepList[2].Stage != "builder" || d.StepList[2].Status != model.StepRunning || len(d.StepList[2].Progress) != 1 || !d.StepList[0].Internal {
		t.Errorf("step details wrong: %+v", d.StepList)
	}
	if d.Warnings != 1 {
		t.Errorf("warnings = %d, want 1 (duplicates collapse)", d.Warnings)
	}
	logs, _ := r.store.Logs("b1", "sha256:c")
	if len(logs.Chunks) != 2 || logs.Chunks[0].Data != "compiling main.c\ncompiling util.c\n" || logs.Chunks[0].T != 3000 {
		t.Errorf("log chunks not coalesced as expected: %+v", logs.Chunks)
	}
	if !strings.Contains(logs.Chunks[1].Data, "�") || logs.Chunks[1].Stream != 2 {
		t.Errorf("invalid UTF-8 not replaced: %q", logs.Chunks[1].Data)
	}

	// Finish: the step completes, BuildKit reports the build complete, the stream ends.
	st <- &controlapi.StatusResponse{Vertexes: []*controlapi.Vertex{
		{Digest: "sha256:c", Name: "[builder 2/3] RUN make", Inputs: []string{"sha256:b"}, Started: ts(start.Add(2 * time.Second)), Completed: ts(start.Add(60 * time.Second))},
	}}
	done := record("b1", start)
	done.CompletedAt = ts(start.Add(61 * time.Second))
	r.ctl.history <- &controlapi.BuildHistoryEvent{Type: controlapi.BuildHistoryEventType_COMPLETE, Record: done}
	close(st)
	waitFor(t, "the build to finish", func() bool { return r.store.ActiveCount() == 0 })

	d, _ = r.store.Get("b1")
	if d.Status != model.BuildSucceeded || d.DurationMs != 61000 || d.Steps.Completed != 2 || d.Cancelable {
		t.Errorf("final state wrong: status=%s dur=%d steps=%+v cancelable=%v", d.Status, d.DurationMs, d.Steps, d.Cancelable)
	}
	waitFor(t, "callbacks", func() bool {
		cbMu.Lock()
		defer cbMu.Unlock()
		r.clients.mu.Lock()
		defer r.clients.mu.Unlock()
		return len(finished) == 1 && idle == 1 && r.clients.seen["c1"] == 1
	})

	// The live subscriber saw the steps, the logs and the end, in order, and was closed.
	var names []string
	for ev := range live {
		names = append(names, ev.Name)
	}
	joined := strings.Join(names, ",")
	if !strings.Contains(joined, "step") || !strings.Contains(joined, "log") || !strings.HasSuffix(joined, "build,end") {
		t.Errorf("subscriber events: %s", joined)
	}

	// Everything survives a restart of the daemon.
	r.cancel()
	<-r.done
	r.store.FlushRecords() // as kilnd does at shutdown
	again := Open(filepath.Join(r.dir, "history"), r.hub, activity.Open(filepath.Join(r.dir, "a2.json"), r.hub), r.store.settings, r.clients, "linux/arm64")
	d2, ok := again.Get("b1")
	if !ok || d2.Status != model.BuildSucceeded || len(d2.StepList) != 3 || d2.Project != "photo-vault" {
		t.Fatalf("record did not survive a reload: %+v", d2.BuildSummary)
	}
	logs2, _ := again.Logs("b1", "")
	if len(logs2.Chunks) != 2 {
		t.Fatalf("logs did not survive a reload: %+v", logs2)
	}
}

func TestFailedAndCanceledBuilds(t *testing.T) {
	r := newRig(t, t.TempDir())
	start := time.Now().Add(-10 * time.Second).UTC()
	for _, tc := range []struct {
		ref, msg string
		code     int32
		want     string
	}{
		{"fail", "process \"/bin/sh -c exit 3\" did not complete successfully: exit code: 3\nmore detail", 2, model.BuildFailed},
		{"cancel", "context canceled", 1, model.BuildCanceled},
	} {
		r.ctl.history <- &controlapi.BuildHistoryEvent{Type: controlapi.BuildHistoryEventType_STARTED, Record: record(tc.ref, start)}
		st := r.ctl.statusChan(tc.ref)
		st <- &controlapi.StatusResponse{Vertexes: []*controlapi.Vertex{{Digest: "sha256:x", Name: "[1/1] RUN exit 3", Started: ts(start)}}}
		waitFor(t, "step", func() bool { d, _ := r.store.Get(tc.ref); return len(d.StepList) == 1 })
		rec := record(tc.ref, start)
		rec.CompletedAt = ts(start.Add(5 * time.Second))
		rec.Error = &status.Status{Code: tc.code, Message: tc.msg}
		r.ctl.history <- &controlapi.BuildHistoryEvent{Type: controlapi.BuildHistoryEventType_COMPLETE, Record: rec}
		close(st)
		waitFor(t, tc.ref+" to finish", func() bool { d, _ := r.store.Get(tc.ref); return d.Status == tc.want })
		d, _ := r.store.Get(tc.ref)
		if strings.Contains(d.Error, "\n") || d.ErrorDetail != tc.msg {
			t.Errorf("%s: error=%q detail=%q", tc.ref, d.Error, d.ErrorDetail)
		}
		if d.StepList[0].Status != model.StepCanceled {
			t.Errorf("%s: an unfinished step was left as %q", tc.ref, d.StepList[0].Status)
		}
	}
	sum := r.store.Summary(7, time.UTC)
	if sum.Totals.Builds != 2 || sum.Totals.Failed != 1 || sum.Days[len(sum.Days)-1].Canceled != 1 {
		t.Errorf("statistics: %+v", sum.Totals)
	}
}

func TestRunningBuildsAreClosedWhenTheEngineStops(t *testing.T) {
	r := newRig(t, t.TempDir())
	r.ctl.history <- &controlapi.BuildHistoryEvent{Type: controlapi.BuildHistoryEventType_STARTED, Record: record("orphan", time.Now().UTC())}
	waitFor(t, "the build to appear", func() bool { return r.store.ActiveCount() == 1 })
	r.cancel() // the engine went away
	<-r.done
	d, _ := r.store.Get("orphan")
	if d.Status != model.BuildCanceled || !strings.Contains(d.Error, "engine stopped") {
		t.Fatalf("an orphaned build was left as %s (%q)", d.Status, d.Error)
	}
}

func TestListFiltersPaginatesAndDeletes(t *testing.T) {
	r := newRig(t, t.TempDir())
	base := time.Now().Add(-time.Hour).UTC()
	for i, proj := range []string{"alpha", "beta", "alpha", "gamma", "alpha"} {
		rec := record("r"+string(rune('0'+i)), base.Add(time.Duration(i)*time.Minute))
		rec.FrontendAttrs["vcs:source"] = "https://example.com/x/" + proj + ".git"
		rec.CompletedAt = ts(base.Add(time.Duration(i)*time.Minute + 30*time.Second))
		// Complete without a start: a build that ran while nothing was watching.
		r.ctl.history <- &controlapi.BuildHistoryEvent{Type: controlapi.BuildHistoryEventType_COMPLETE, Record: rec}
	}
	waitFor(t, "imports", func() bool { return r.store.Count() == 5 })
	all := r.store.List(Filter{Limit: 2})
	if all.Total != 5 || len(all.Items) != 2 || all.Items[0].ID != "r4" || all.NextCursor == "" {
		t.Fatalf("first page wrong: total=%d items=%d next=%q", all.Total, len(all.Items), all.NextCursor)
	}
	page2 := r.store.List(Filter{Limit: 2, Cursor: all.NextCursor})
	if len(page2.Items) != 2 || page2.Items[0].ID != "r2" {
		t.Fatalf("second page wrong: %+v", page2.Items)
	}
	if got := r.store.List(Filter{Project: "alpha"}); got.Total != 3 {
		t.Errorf("project filter: %d", got.Total)
	}
	if got := r.store.List(Filter{Query: "GAMMA"}); got.Total != 1 {
		t.Errorf("text search: %d", got.Total)
	}
	projects := r.store.Projects()
	if len(projects) != 3 || projects[0].Project != "alpha" || projects[0].Builds != 3 || projects[0].MedianDurationMs != 30000 {
		t.Errorf("projects: %+v", projects)
	}
	if found, err := r.store.Delete("r4"); !found || err != nil {
		t.Fatalf("delete: %v %v", found, err)
	}
	if _, ok := r.store.Get("r4"); ok || r.store.Count() != 4 {
		t.Error("the record is still there after delete")
	}
}

func TestHostileRefsCannotEscapeTheHistoryDirectory(t *testing.T) {
	for _, ref := range []string{"../../etc/passwd", "a/b", "..", "", strings.Repeat("x", 500), "ok-ref_1"} {
		name := fileName(ref)
		if strings.ContainsAny(name, "/.") || name == "" {
			t.Errorf("fileName(%q) = %q", ref, name)
		}
	}
}

func TestDeletedAndExpiredBuildsAreNotReimported(t *testing.T) {
	dir := t.TempDir()
	r := newRig(t, dir)
	var forgotten []string
	var fmu sync.Mutex
	r.store.Forget = func(ref string) { fmu.Lock(); forgotten = append(forgotten, ref); fmu.Unlock() }
	done := func(ref string, at time.Time) *controlapi.BuildHistoryEvent {
		rec := record(ref, at)
		rec.CompletedAt = ts(at.Add(time.Second))
		return &controlapi.BuildHistoryEvent{Type: controlapi.BuildHistoryEventType_COMPLETE, Record: rec}
	}
	r.ctl.history <- done("keep", time.Now().Add(-time.Hour))
	r.ctl.history <- done("gone", time.Now().Add(-time.Hour))
	waitFor(t, "imports", func() bool { return r.store.Count() == 2 })
	if _, err := r.store.Delete("gone"); err != nil {
		t.Fatal(err)
	}
	fmu.Lock()
	if len(forgotten) != 1 || forgotten[0] != "gone" {
		t.Errorf("BuildKit was not asked to forget the deleted build: %v", forgotten)
	}
	fmu.Unlock()

	// The engine restarts and replays its history: the deleted build must stay deleted, and a
	// build older than the retention window must not come in at all.
	r.cancel()
	<-r.done
	r.store.FlushRecords() // as kilnd does at shutdown
	r2 := newRig(t, dir)
	r2.ctl.history <- done("gone", time.Now().Add(-time.Hour))
	r2.ctl.history <- done("ancient", time.Now().AddDate(0, 0, -400))
	r2.ctl.history <- done("marker", time.Now())
	waitFor(t, "marker", func() bool { _, ok := r2.store.Get("marker"); return ok })
	for _, ref := range []string{"gone", "ancient"} {
		if _, ok := r2.store.Get(ref); ok {
			t.Errorf("%s was imported again", ref)
		}
	}
	if _, ok := r2.store.Get("keep"); !ok {
		t.Error("a kept build was lost")
	}
}

func TestClientStringsAreCleanedAndAttributionCannotBeStolen(t *testing.T) {
	r := newRig(t, t.TempDir())
	r.store.Attribute("victim", "c1", 1)
	rec := record("victim", time.Now().UTC())
	rec.FrontendAttrs["vcs:source"] = "https://user:pa/ss@git.example.com/x/proj.git"
	rec.FrontendAttrs["label:org.opencontainers.image.title"] = "x"
	rec.FrontendAttrs["target"] = "evil\n‮TARGET​" + strings.Repeat("a", 2000)
	r.ctl.history <- &controlapi.BuildHistoryEvent{Type: controlapi.BuildHistoryEventType_STARTED, Record: rec}
	waitFor(t, "build", func() bool { _, ok := r.store.Get("victim"); return ok })
	r.store.Attribute("victim", "attacker", 2) // a Solve reusing a running build's ref
	d, _ := r.store.Get("victim")
	if d.ClientID != "c1" {
		t.Errorf("a second claim took the build over: client %q", d.ClientID)
	}
	if strings.Contains(d.Source, "pa/ss") || strings.Contains(d.Source, "user") {
		t.Errorf("credentials survived in the source: %q", d.Source)
	}
	if strings.ContainsAny(d.Target, "\n‮​") || len(d.Target) > maxFieldLen {
		t.Errorf("target not cleaned: %q (%d bytes)", d.Target[:40], len(d.Target))
	}
}

func TestAReusedRefIsANewBuildNotAHiddenOne(t *testing.T) {
	r := newRig(t, t.TempDir())
	start := time.Now().UTC().Add(-time.Hour)
	r.store.Attribute("ref", "c1", 1)
	r.ctl.history <- &controlapi.BuildHistoryEvent{Type: controlapi.BuildHistoryEventType_STARTED, Record: record("ref", start)}
	done := record("ref", start)
	done.CompletedAt = ts(start.Add(time.Minute))
	r.ctl.history <- &controlapi.BuildHistoryEvent{Type: controlapi.BuildHistoryEventType_COMPLETE, Record: done}
	close(r.ctl.statusChan("ref"))
	waitFor(t, "the first build to finish", func() bool {
		d, ok := r.store.Get("ref")
		return ok && d.Status == model.BuildSucceeded
	})

	// The same ref again, from another client, after the first build finished.
	r.ctl.mu.Lock()
	delete(r.ctl.status, "ref")
	r.ctl.mu.Unlock()
	r.store.Attribute("ref", "c2", 2)
	if d, _ := r.store.Get("ref"); d.ClientID != "c1" {
		t.Fatalf("the finished build's owner was rewritten to %q", d.ClientID)
	}
	r.ctl.history <- &controlapi.BuildHistoryEvent{Type: controlapi.BuildHistoryEventType_STARTED, Record: record("ref", time.Now().UTC())}
	waitFor(t, "the reused ref to show as running", func() bool { return r.store.ActiveCount() == 1 })
	if d, _ := r.store.Get("ref"); d.ClientID != "c2" || d.Status != model.BuildRunning {
		t.Fatalf("reused ref: client %q status %s", d.ClientID, d.Status)
	}
}
