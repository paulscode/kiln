// Package storage looks after the disk: it measures the build cache, prunes it on request,
// runs the garbage-collection policy, and guards the server's shared disk against a build
// filling it.
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	controlapi "github.com/moby/buildkit/api/services/control"

	"github.com/paulscode/kiln/daemon/internal/activity"
	"github.com/paulscode/kiln/daemon/internal/engine"
	"github.com/paulscode/kiln/daemon/internal/events"
	"github.com/paulscode/kiln/daemon/internal/governor"
	"github.com/paulscode/kiln/daemon/internal/host"
	"github.com/paulscode/kiln/daemon/internal/model"
	"github.com/paulscode/kiln/daemon/internal/settings"
)

var (
	ErrBusy        = errors.New("a prune is already running")
	ErrUnavailable = errors.New("the build engine is not running")
)

type Manager struct {
	cacheDir string
	eng      *engine.Engine
	gov      *governor.Governor
	settings *settings.Store
	hub      *events.Hub
	act      *activity.Log

	mu        sync.Mutex
	summary   model.CacheSummary
	records   []model.CacheRecord
	measured  time.Time
	measuring bool
	active    *model.PruneJob
	last      *model.PruneJob
	seq       int
	tripped   bool
	trippedAt time.Time
	hardStop  time.Time

	kick chan string // "measure" or "gc"

	// ActiveBuilds reports how many builds are running; set by the wiring.
	ActiveBuilds func() int
}

func New(cacheDir string, eng *engine.Engine, gov *governor.Governor, st *settings.Store, hub *events.Hub, act *activity.Log) *Manager {
	return &Manager{
		cacheDir: cacheDir, eng: eng, gov: gov, settings: st, hub: hub, act: act,
		summary: model.CacheSummary{ByType: []model.CacheTypeUsage{}},
		kick:    make(chan string, 4),
	}
}

// Disk reports the filesystem the cache lives on.
func (m *Manager) Disk() model.DiskInfo {
	total, free, fs, err := host.Disk(m.cacheDir)
	if err != nil {
		return model.DiskInfo{FSType: "unknown"}
	}
	return model.DiskInfo{TotalBytes: total, FreeBytes: free, UsedBytes: total - free, FSType: fs}
}

var cacheTypes = []string{"regular", "exec.cachemount", "source.local", "source.git.checkout", "frontend", "internal"}

func normType(t string) string {
	for _, known := range cacheTypes {
		if t == known {
			return t
		}
	}
	return "regular"
}

// measure asks BuildKit for its disk usage and caches the result.
func (m *Manager) measure(ctx context.Context) error {
	ctl, ok := m.eng.Control()
	if !ok {
		return ErrUnavailable
	}
	m.mu.Lock()
	if m.measuring {
		m.mu.Unlock()
		return nil
	}
	m.measuring = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.measuring = false
		m.mu.Unlock()
	}()

	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	resp, err := ctl.DiskUsage(cctx, &controlapi.DiskUsageRequest{})
	if err != nil {
		return err
	}
	records := make([]model.CacheRecord, 0, len(resp.Record))
	byType := map[string]*model.CacheTypeUsage{}
	sum := model.CacheSummary{UpdatedAt: time.Now().UTC()}
	for _, r := range resp.Record {
		rec := model.CacheRecord{
			ID:          r.ID,
			Type:        normType(r.RecordType),
			Description: r.Description,
			SizeBytes:   r.Size,
			InUse:       r.InUse,
			Shared:      r.Shared,
			Mutable:     r.Mutable,
			UsageCount:  r.UsageCount,
			Parents:     append([]string{}, r.Parents...),
		}
		if r.CreatedAt != nil {
			rec.CreatedAt = r.CreatedAt.AsTime().UTC()
		}
		if r.LastUsedAt != nil {
			t := r.LastUsedAt.AsTime().UTC()
			rec.LastUsedAt = &t
		}
		records = append(records, rec)
		u := byType[rec.Type]
		if u == nil {
			u = &model.CacheTypeUsage{Type: rec.Type}
			byType[rec.Type] = u
		}
		u.Bytes += rec.SizeBytes
		u.Count++
		sum.TotalBytes += rec.SizeBytes
		sum.Count++
		if rec.InUse {
			sum.InUseBytes += rec.SizeBytes
		} else {
			u.ReclaimableBytes += rec.SizeBytes
			sum.ReclaimableBytes += rec.SizeBytes
		}
	}
	sum.ByType = []model.CacheTypeUsage{}
	for _, t := range cacheTypes {
		if u := byType[t]; u != nil {
			sum.ByType = append(sum.ByType, *u)
		}
	}
	m.mu.Lock()
	m.summary, m.records, m.measured = sum, records, time.Now()
	m.mu.Unlock()
	m.hub.Publish("cache", sum)
	m.hub.Publish("disk", m.Disk())
	return nil
}

// Summary returns the cached cache usage, scheduling a fresh measurement when it is stale.
func (m *Manager) Summary() model.CacheSummary {
	m.mu.Lock()
	sum, age := m.summary, time.Since(m.measured)
	m.mu.Unlock()
	if age > 45*time.Second {
		m.Kick("measure")
	}
	return sum
}

// Kick asks the background loop to measure usage or run the garbage collector soon.
func (m *Manager) Kick(what string) {
	select {
	case m.kick <- what:
	default:
	}
}

// Records lists cache records, filtered and sorted.
func (m *Manager) Records(typ, sortBy, order, query string, limit int) model.CacheRecordList {
	m.mu.Lock()
	all := append([]model.CacheRecord(nil), m.records...)
	age := time.Since(m.measured)
	m.mu.Unlock()
	if age > 45*time.Second {
		m.Kick("measure")
	}
	q := strings.ToLower(strings.TrimSpace(query))
	out := all[:0:0]
	for _, r := range all {
		if typ != "" && r.Type != typ {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(r.Description+" "+r.ID), q) {
			continue
		}
		out = append(out, r)
	}
	less := func(i, j int) bool { return out[i].SizeBytes < out[j].SizeBytes }
	switch sortBy {
	case "created":
		less = func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) }
	case "lastUsed":
		used := func(r model.CacheRecord) time.Time {
			if r.LastUsedAt != nil {
				return *r.LastUsedAt
			}
			return r.CreatedAt
		}
		less = func(i, j int) bool { return used(out[i]).Before(used(out[j])) }
	}
	if order == "asc" {
		sort.SliceStable(out, less)
	} else {
		sort.SliceStable(out, func(i, j int) bool { return less(j, i) })
	}
	total := len(out)
	if limit <= 0 || limit > 2000 {
		limit = 200
	}
	if len(out) > limit {
		out = out[:limit]
	}
	if out == nil {
		out = []model.CacheRecord{}
	}
	return model.CacheRecordList{Items: out, Total: total}
}

// pruneCalls translates a request into BuildKit prune calls, run in order.
func pruneCalls(req model.PruneRequest) ([]*controlapi.PruneRequest, error) {
	switch req.Scope {
	case model.PruneUnused:
		return []*controlapi.PruneRequest{{}}, nil
	case model.PruneAll:
		return []*controlapi.PruneRequest{{All: true}}, nil
	case model.PruneOlder:
		if req.OlderThanHours < 1 {
			return nil, errors.New("olderThanHours must be at least 1")
		}
		return []*controlapi.PruneRequest{{All: true, KeepDuration: int64(time.Duration(req.OlderThanHours) * time.Hour)}}, nil
	case model.PruneKeep:
		if req.KeepBytes < 0 {
			return nil, errors.New("keepBytes cannot be negative")
		}
		// MaxUsedSpace 0 means "no limit" to BuildKit, so "keep nothing" is a plain full prune.
		if req.KeepBytes == 0 {
			return []*controlapi.PruneRequest{{All: true}}, nil
		}
		return []*controlapi.PruneRequest{{MaxUsedSpace: req.KeepBytes}, {All: true, MaxUsedSpace: req.KeepBytes}}, nil
	case model.PruneTypes:
		if len(req.Types) == 0 {
			return nil, errors.New("choose at least one cache type")
		}
		var filters []string
		for _, t := range req.Types {
			if normType(t) != t {
				return nil, fmt.Errorf("unknown cache type %q", t)
			}
			filters = append(filters, "type=="+t)
		}
		return []*controlapi.PruneRequest{{All: true, Filter: filters}}, nil
	}
	return nil, errors.New("unknown prune scope")
}

// Prune starts a prune in the background and returns its job.
func (m *Manager) Prune(req model.PruneRequest, trigger string) (model.PruneJob, error) {
	calls, err := pruneCalls(req)
	if err != nil {
		return model.PruneJob{}, err
	}
	return m.start(req, trigger, calls)
}

func (m *Manager) start(req model.PruneRequest, trigger string, calls []*controlapi.PruneRequest) (model.PruneJob, error) {
	ctl, ok := m.eng.Control()
	if !ok {
		return model.PruneJob{}, ErrUnavailable
	}
	m.mu.Lock()
	if m.active != nil {
		m.mu.Unlock()
		return model.PruneJob{}, ErrBusy
	}
	m.seq++
	job := &model.PruneJob{
		ID:        strconv.Itoa(m.seq),
		State:     "running",
		Request:   req,
		StartedAt: time.Now().UTC(),
		Trigger:   trigger,
	}
	m.active = job
	snapshot := *job
	m.mu.Unlock()
	m.hub.Publish("prune", snapshot)
	go m.runPrune(ctl, job, calls)
	return snapshot, nil
}

func (m *Manager) runPrune(ctl controlapi.ControlClient, job *model.PruneJob, calls []*controlapi.PruneRequest) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	var runErr error
	lastPub := time.Now()
	for _, call := range calls {
		stream, err := ctl.Prune(ctx, call)
		if err != nil {
			runErr = err
			break
		}
		for {
			rec, err := stream.Recv()
			if err == io.EOF {
				break
			}
			if err != nil {
				runErr = err
				break
			}
			m.mu.Lock()
			job.ReclaimedBytes += rec.Size
			job.RemovedRecords++
			snap := *job
			m.mu.Unlock()
			if time.Since(lastPub) > 400*time.Millisecond {
				lastPub = time.Now()
				m.hub.Publish("prune", snap)
			}
		}
		if runErr != nil {
			break
		}
	}
	now := time.Now().UTC()
	m.mu.Lock()
	job.CompletedAt = &now
	job.State = "done"
	if runErr != nil {
		job.State, job.Error = "error", runErr.Error()
	}
	done := *job
	m.active = nil
	// Automatic runs that freed nothing are not worth remembering as "the last prune".
	if done.Trigger == "user" || done.ReclaimedBytes > 0 || done.State == "error" {
		m.last = &done
	}
	m.mu.Unlock()
	m.hub.Publish("prune", done)
	if done.Trigger == "user" || done.ReclaimedBytes > 0 || done.State == "error" {
		who := map[string]string{"user": "Prune", "gc": "Garbage collection", "disk-guard": "Disk guard prune"}[done.Trigger]
		if done.State == "error" {
			m.act.Error("prune", fmt.Sprintf("%s failed: %s", who, done.Error))
		} else {
			m.act.Info("prune", fmt.Sprintf("%s freed %s (%d cache entries)", who, FormatBytes(done.ReclaimedBytes), done.RemovedRecords))
		}
	}
	_ = m.measure(context.Background())
}

// GC runs the garbage-collection policy once: old entries first, then whatever it takes to
// get back under the size and free-space limits.
func (m *Manager) GC(trigger string) {
	g := m.settings.Get().GC
	if !g.Enabled {
		return
	}
	keep := int64(time.Duration(g.KeepDurationHours) * time.Hour)
	calls := []*controlapi.PruneRequest{
		{KeepDuration: keep, ReservedSpace: g.ReservedBytes, MaxUsedSpace: g.MaxUsedBytes, MinFreeSpace: g.MinFreeBytes},
		{ReservedSpace: g.ReservedBytes, MaxUsedSpace: g.MaxUsedBytes, MinFreeSpace: g.MinFreeBytes},
		{All: true, ReservedSpace: g.ReservedBytes, MaxUsedSpace: g.MaxUsedBytes, MinFreeSpace: g.MinFreeBytes},
	}
	_, _ = m.start(model.PruneRequest{Scope: model.PruneKeep, KeepBytes: g.MaxUsedBytes}, trigger, calls)
}

// Overview assembles the storage page.
func (m *Manager) Overview(history model.HistoryFootprint) model.StorageOverview {
	s := m.settings.Get()
	sum := m.Summary()
	m.mu.Lock()
	defer m.mu.Unlock()
	ov := model.StorageOverview{
		Disk:    m.Disk(),
		Cache:   sum,
		History: history,
		GC:      s.GC,
		Guard:   model.DiskGuardStatus{Enabled: s.DiskGuard.Enabled, MinFreeBytes: s.DiskGuard.MinFreeBytes, Tripped: m.tripped},
	}
	if m.tripped {
		t := m.trippedAt
		ov.Guard.TrippedAt = &t
	}
	if m.last != nil {
		l := *m.last
		ov.LastPrune = &l
	}
	if m.active != nil {
		a := *m.active
		ov.ActivePrune = &a
	}
	return ov
}

// GuardTripped reports whether the disk guard is currently holding builds.
func (m *Manager) GuardTripped() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.tripped
}

// guard checks free space against the disk guard. Below the threshold the node stops
// taking builds and prunes; far below it, running builds are stopped, because a full disk
// would take every other service on the server down with it.
func (m *Manager) guard() {
	s := m.settings.Get().DiskGuard
	disk := m.Disk()
	if disk.TotalBytes == 0 {
		return
	}
	m.mu.Lock()
	tripped := m.tripped
	m.mu.Unlock()
	if !s.Enabled || s.MinFreeBytes <= 0 {
		if tripped {
			m.release()
		}
		return
	}
	switch {
	case !tripped && disk.FreeBytes < s.MinFreeBytes:
		m.mu.Lock()
		m.tripped, m.trippedAt = true, time.Now().UTC()
		m.mu.Unlock()
		m.act.Error("guard.disk", fmt.Sprintf("Disk guard: only %s free (threshold %s). New builds are refused and the cache is being pruned.",
			FormatBytes(disk.FreeBytes), FormatBytes(s.MinFreeBytes)))
		_ = m.eng.Pause(model.PauseDisk, false)
		if disk.FreeBytes < s.MinFreeBytes/4 {
			// Already critical: whatever is writing is not going to wait for the next look.
			m.hardStopBuilds(disk.FreeBytes)
		}
		_, _ = m.Prune(model.PruneRequest{Scope: model.PruneAll}, "disk-guard")
	case tripped && disk.FreeBytes > s.MinFreeBytes+s.MinFreeBytes/5:
		m.release()
	case tripped && disk.FreeBytes < s.MinFreeBytes/4:
		// Still falling: running builds are what is writing.
		m.hardStopBuilds(disk.FreeBytes)
		// Keep the gate shut and keep making room, as below.
		if !m.eng.Held(model.PauseDisk) {
			_ = m.eng.Pause(model.PauseDisk, false)
		}
		_, _ = m.Prune(model.PruneRequest{Scope: model.PruneAll}, "disk-guard")
	case tripped:
		// Hold the gate shut for as long as the guard is tripped, whatever else reopened it.
		if !m.eng.Held(model.PauseDisk) {
			_ = m.eng.Pause(model.PauseDisk, false)
		}
		// Keep trying to make room while held.
		_, _ = m.Prune(model.PruneRequest{Scope: model.PruneAll}, "disk-guard")
	}
}

// hardStopBuilds kills every running build container, at most once a minute.
func (m *Manager) hardStopBuilds(free int64) {
	m.mu.Lock()
	recent := time.Since(m.hardStop) < time.Minute
	if !recent {
		m.hardStop = time.Now()
	}
	m.mu.Unlock()
	if !recent && m.ActiveBuilds != nil && m.ActiveBuilds() > 0 {
		m.act.Error("guard.disk", fmt.Sprintf("Disk guard: %s free and still falling. Running builds were stopped to protect the server.", FormatBytes(free)))
		m.gov.KillBuilds()
	}
}

func (m *Manager) release() {
	m.mu.Lock()
	m.tripped = false
	m.mu.Unlock()
	m.act.Info("guard.disk", "Disk guard: free space recovered, builds are accepted again")
	m.eng.Resume(model.PauseDisk)
}

// Attach is the engine's ready hook: measure once the engine is up.
func (m *Manager) Attach(ctx context.Context, _ controlapi.ControlClient) {
	_ = m.measure(ctx)
}

// Run drives measurement, garbage collection and the disk guard until stop is closed.
func (m *Manager) Run(stop <-chan struct{}) {
	guardTick := time.NewTicker(5 * time.Second)
	measureTick := time.NewTicker(5 * time.Minute)
	gcTick := time.NewTicker(30 * time.Minute)
	defer guardTick.Stop()
	defer measureTick.Stop()
	defer gcTick.Stop()
	var gcDue <-chan time.Time
	for {
		select {
		case <-stop:
			return
		case <-guardTick.C:
			m.guard()
		case <-measureTick.C:
			go func() { _ = m.measure(context.Background()) }()
		case <-gcTick.C:
			m.GC("gc")
		case <-gcDue:
			gcDue = nil
			m.GC("gc")
		case what := <-m.kick:
			if what == "gc" {
				// Shortly after the last build finishes, not in the middle of a burst of them.
				gcDue = time.After(20 * time.Second)
				go func() { _ = m.measure(context.Background()) }()
			} else {
				// Off the loop: a slow measurement must never delay the disk guard.
				go func() { _ = m.measure(context.Background()) }()
			}
		}
	}
}

// FormatBytes renders a size for log and activity messages.
func FormatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
