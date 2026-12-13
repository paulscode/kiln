// Package builds is Kiln's record of every build the node has run: it follows BuildKit's
// build history and per-build progress streams, turns them into steps and logs, keeps them
// on disk beyond BuildKit's own retention, and answers the dashboard's queries.
package builds

import (
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/paulscode/kiln/daemon/internal/activity"
	"github.com/paulscode/kiln/daemon/internal/events"
	"github.com/paulscode/kiln/daemon/internal/model"
	"github.com/paulscode/kiln/daemon/internal/settings"
)

// Clients is what the store needs from the client registry.
type Clients interface {
	Name(id string) string
	BuildSeen(id string)
}

// Event is one message on a per-build stream.
type Event struct {
	Name string
	Data any
}

type sub struct {
	c chan Event
}

type attribution struct {
	clientID string
	connID   uint64
	at       time.Time
}

type build struct {
	d        model.BuildDetail
	steps    map[string]*model.BuildStep
	progress map[string]map[string]int // step → progress id → index in step.Progress
	warned   map[string]bool
	logs     []model.LogChunk
	// logsLoaded is true when logs holds the build's stored output (always true while running).
	logsLoaded bool
	logsUsed   time.Time
	running    bool
	connID     uint64
	subs       map[*sub]struct{}
	lastPub    time.Time
	pubPending bool
	// complete is set when BuildKit reported the build finished; statusDone when its progress
	// stream ended. The build is finalized once both are true.
	complete   *completion
	statusDone bool
	statusOpen bool
}

type completion struct {
	at     time.Time
	status string
	err    string
}

type Store struct {
	mu sync.RWMutex
	// Records waiting to be written by the writer goroutine (see saveLocked).
	pendingMu sync.Mutex
	pending   map[string][]byte
	writeMu   sync.Mutex
	wake      chan struct{}

	dir      string
	hub      *events.Hub
	act      *activity.Log
	settings *settings.Store
	clients  Clients
	platform string

	builds map[string]*build
	attrib map[string]attribution
	// removed holds refs whose records were deleted, by when. BuildKit replays its own history
	// (up to a week) on every engine start; these must not be imported again.
	removed map[string]time.Time

	// Forget asks BuildKit to drop a build from its own history; set by the wiring.
	Forget func(ref string)

	// CancelConn closes a client connection by id; set by the wiring. Returns false if gone.
	CancelConn func(connID uint64) bool
	// OnFinished is called for every build that finishes (used by notifications).
	OnFinished func(model.BuildSummary)
	// OnIdle is called when the last running build finishes (used to trigger garbage collection).
	OnIdle func()
}

// Open loads the build index from dir.
func Open(dir string, hub *events.Hub, act *activity.Log, st *settings.Store, clients Clients, platform string) *Store {
	s := &Store{
		dir: dir, hub: hub, act: act, settings: st, clients: clients, platform: platform,
		builds:  map[string]*build{},
		attrib:  map[string]attribution{},
		removed: map[string]time.Time{},
		wake:    make(chan struct{}, 1),
	}
	s.loadIndex()
	return s
}

// ───────────────────────────── derivation helpers ─────────────────────────────

var sensitiveArg = regexp.MustCompile(`(?i)(pass|secret|token|key|credential|auth|private|cookie|session)`)

var stageRe = regexp.MustCompile(`^\[(?:([^\]\s]+)\s+)?\d+/\d+\]`)

func stageOf(name string) string {
	m := stageRe.FindStringSubmatch(name)
	if m == nil {
		return ""
	}
	return m[1]
}

func isInternal(name string) bool {
	return strings.HasPrefix(name, "[internal]")
}

// repoName extracts "outcrop" from "git@github.com:paulscode/outcrop.git" and friends.
func repoName(source string) string {
	s := strings.TrimSpace(source)
	s = strings.TrimSuffix(s, "/")
	s = strings.TrimSuffix(s, ".git")
	if i := strings.LastIndexAny(s, "/:"); i >= 0 {
		s = s[i+1:]
	}
	return s
}

// imageName extracts "pickhash" from "docker.io/paulscode/pickhash:0.1.0".
func imageName(ref string) string {
	s := strings.TrimSpace(strings.Split(ref, ",")[0])
	if i := strings.LastIndex(s, "/"); i >= 0 {
		s = s[i+1:]
	}
	if i := strings.IndexAny(s, ":@"); i >= 0 {
		s = s[:i]
	}
	return s
}

// contextDir returns the last element of a build context's path inside its repository, or
// "" when the context is the repository root.
func contextDir(p string) string {
	p = strings.Trim(strings.TrimSpace(p), "/")
	if p == "" || p == "." {
		return ""
	}
	if i := strings.LastIndex(p, "/"); i >= 0 {
		p = p[i+1:]
	}
	if p == "." || p == ".." {
		return ""
	}
	return p
}

// redactSource removes credentials embedded in a VCS URL.
func redactSource(source string) string {
	if strings.Contains(source, "://") {
		if u, err := url.Parse(source); err == nil {
			u.User = nil
			return u.String()
		}
		// Unparseable: keep only what follows the last '@' before the path, or nothing.
		i := strings.Index(source, "://")
		rest := source[i+3:]
		if at := strings.LastIndex(rest, "@"); at >= 0 {
			return source[:i+3] + rest[at+1:]
		}
		return source
	}
	// scp-style "user@host:path" carries a user name only, never a password.
	return source
}

// Limits on what a client's build can make Kiln keep: these strings come from the client
// and reach the dashboard, notifications and the history files.
const (
	maxAttributions  = 10000
	maxStepsPerBuild = 5000
	maxNameLen       = 2048
	maxErrorLen      = 16 << 10
	maxFieldLen      = 512
	maxArgLen        = 4096
)

func cleanMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[clean(k, maxFieldLen, false)] = clean(v, maxArgLen, false)
	}
	return out
}

// clean makes a client-supplied string safe to show: no control characters (newlines and
// tabs in multi-line fields excepted), no bidirectional overrides or invisible characters
// that could disguise one name as another, and at most max bytes.
func clean(s string, max int, multiline bool) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			if multiline {
				b.WriteRune(r)
			} else {
				b.WriteRune(' ')
			}
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0):
		case r >= 0x200b && r <= 0x200f, r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069, r == 0xfeff:
		default:
			b.WriteRune(r)
		}
		if b.Len() >= max {
			break
		}
	}
	out := b.String()
	if len(out) > max {
		out = out[:max]
		for len(out) > 0 && !utf8.ValidString(out) {
			out = out[:len(out)-1]
		}
	}
	return out
}

// describe fills the summary fields derived from the frontend attributes of a build.
func describe(d *model.BuildDetail, frontend string, attrs map[string]string, exporters []string, exporterNames []string, defaultPlatform string) {
	d.Frontend = frontend
	d.Target = attrs["target"]
	d.Dockerfile = attrs["filename"]
	if d.Dockerfile == "Dockerfile" {
		d.Dockerfile = ""
	}
	d.Platforms = nil
	for _, p := range strings.Split(attrs["platform"], ",") {
		if p = strings.TrimSpace(p); p != "" {
			d.Platforms = append(d.Platforms, p)
		}
	}
	if len(d.Platforms) == 0 {
		d.Platforms = []string{defaultPlatform}
	}
	if src := attrs["vcs:source"]; src != "" {
		d.Source = redactSource(src)
	}
	if rev := attrs["vcs:revision"]; rev != "" {
		if strings.HasSuffix(rev, "-dirty") {
			d.Dirty = true
			rev = strings.TrimSuffix(rev, "-dirty")
		}
		d.Revision = rev
	}
	d.BuildArgs = map[string]string{}
	d.Labels = map[string]string{}
	for k, v := range attrs {
		if name, ok := strings.CutPrefix(k, "build-arg:"); ok {
			if sensitiveArg.MatchString(name) && v != "" {
				v = "••••"
			}
			d.BuildArgs[name] = v
		} else if name, ok := strings.CutPrefix(k, "label:"); ok {
			d.Labels[name] = v
		}
	}
	d.Target = clean(d.Target, maxFieldLen, false)
	d.Dockerfile = clean(d.Dockerfile, maxFieldLen, false)
	d.Source = clean(d.Source, maxFieldLen, false)
	d.Revision = clean(d.Revision, 128, false)
	for i := range d.Platforms {
		d.Platforms[i] = clean(d.Platforms[i], 64, false)
	}
	d.BuildArgs = cleanMap(d.BuildArgs)
	d.Labels = cleanMap(d.Labels)
	d.Exporters = exporters
	if d.Exporters == nil {
		d.Exporters = []string{}
	}
	switch {
	case d.Source != "" && repoName(d.Source) != "":
		d.Project = repoName(d.Source)
	case d.Labels["org.opencontainers.image.title"] != "":
		d.Project = d.Labels["org.opencontainers.image.title"]
	case len(exporterNames) > 0 && imageName(exporterNames[0]) != "":
		d.Project = imageName(exporterNames[0])
	case contextDir(attrs["vcs:localdir:context"]) != "":
		// No remote to name the project after: the build context's directory is the next best hint.
		d.Project = contextDir(attrs["vcs:localdir:context"])
	case d.Target != "":
		d.Project = d.Target
	default:
		d.Project = "unknown"
	}
	d.Project = clean(d.Project, 128, false)
	if d.Project == "" {
		d.Project = "unknown"
	}
}

func (b *build) counts() model.StepCounts {
	var c model.StepCounts
	for _, st := range b.steps {
		if st.Internal {
			continue
		}
		c.Total++
		switch st.Status {
		case model.StepDone:
			c.Completed++
		case model.StepCached:
			c.Completed++
			c.Cached++
		case model.StepError:
			c.Errored++
		case model.StepRunning:
			c.Running++
		}
	}
	return c
}

// summary returns the build's summary as of now. Call with the store lock held.
func (b *build) summary() model.BuildSummary {
	s := b.d.BuildSummary
	if b.running {
		s.Steps = b.counts()
		s.DurationMs = time.Since(s.StartedAt).Milliseconds()
	}
	if s.Platforms == nil {
		s.Platforms = []string{}
	}
	if s.Exporters == nil {
		s.Exporters = []string{}
	}
	return s
}

func (b *build) stepList() []model.BuildStep {
	out := make([]model.BuildStep, 0, len(b.steps))
	for _, st := range b.steps {
		cp := *st
		cp.Inputs = append([]string{}, st.Inputs...)
		cp.Progress = append([]model.StepProgress(nil), st.Progress...)
		out = append(out, cp)
	}
	// BuildKit announces steps roughly in reverse dependency order; people read them in the
	// order they ran. Steps that have not started keep their announcement order, last.
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].StartedAt, out[j].StartedAt
		switch {
		case a != nil && b != nil && !a.Equal(*b):
			return a.Before(*b)
		case (a == nil) != (b == nil):
			return a != nil
		}
		return out[i].Index < out[j].Index
	})
	return out
}

// ───────────────────────────── queries ─────────────────────────────

// Filter selects builds for List.
type Filter struct {
	Status   string
	Project  string
	Client   string
	Platform string
	Query    string
	Limit    int
	Cursor   string
}

func matches(s *model.BuildSummary, f Filter) bool {
	if f.Status != "" && s.Status != f.Status {
		return false
	}
	if f.Project != "" && s.Project != f.Project {
		return false
	}
	if f.Client != "" && s.ClientID != f.Client {
		return false
	}
	if f.Platform != "" {
		found := false
		for _, p := range s.Platforms {
			if p == f.Platform {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	if q := strings.ToLower(strings.TrimSpace(f.Query)); q != "" {
		hay := strings.ToLower(strings.Join([]string{s.ID, s.Project, s.Source, s.Revision, s.Target, s.ClientName, s.Error, s.Dockerfile}, "\n"))
		if !strings.Contains(hay, q) {
			return false
		}
	}
	return true
}

func (s *Store) sortedLocked() []*build {
	out := make([]*build, 0, len(s.builds))
	for _, b := range s.builds {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].d.StartedAt, out[j].d.StartedAt
		if a.Equal(b) {
			return out[i].d.ID > out[j].d.ID
		}
		return a.After(b)
	})
	return out
}

// List returns builds newest first.
func (s *Store) List(f Filter) model.BuildList {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 50
	}
	offset, _ := strconv.Atoi(f.Cursor)
	if offset < 0 {
		offset = 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	res := model.BuildList{Items: []model.BuildSummary{}}
	for _, b := range s.sortedLocked() {
		sum := b.summary()
		if !matches(&sum, f) {
			continue
		}
		if res.Total >= offset && len(res.Items) < f.Limit {
			res.Items = append(res.Items, sum)
		}
		res.Total++
	}
	if offset+len(res.Items) < res.Total {
		res.NextCursor = strconv.Itoa(offset + len(res.Items))
	}
	return res
}

// Active returns the running builds, oldest first.
func (s *Store) Active() []model.BuildSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []model.BuildSummary{}
	for _, b := range s.sortedLocked() {
		if b.running {
			out = append(out, b.summary())
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.Before(out[j].StartedAt) })
	return out
}

// ActiveCount is the number of running builds.
func (s *Store) ActiveCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, b := range s.builds {
		if b.running {
			n++
		}
	}
	return n
}

// Recent returns the most recently finished builds.
func (s *Store) Recent(n int) []model.BuildSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []model.BuildSummary{}
	for _, b := range s.sortedLocked() {
		if b.running {
			continue
		}
		out = append(out, b.summary())
		if len(out) == n {
			break
		}
	}
	return out
}

// Get returns one build in full.
func (s *Store) Get(id string) (model.BuildDetail, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, ok := s.builds[id]
	if !ok {
		return model.BuildDetail{}, false
	}
	return s.detailLocked(b), true
}

func (s *Store) detailLocked(b *build) model.BuildDetail {
	d := b.d
	d.BuildSummary = b.summary()
	d.StepList = b.stepList()
	if d.BuildArgs == nil {
		d.BuildArgs = map[string]string{}
	}
	if d.Labels == nil {
		d.Labels = map[string]string{}
	}
	d.Cancelable = b.running && b.connID != 0 && s.CancelConn != nil
	return d
}

// Logs returns a build's captured output, optionally for one step.
func (s *Store) Logs(id, step string) (model.BuildLogs, bool) {
	s.mu.Lock()
	b, ok := s.builds[id]
	if !ok {
		s.mu.Unlock()
		return model.BuildLogs{}, false
	}
	if !b.logsLoaded {
		b.logs = s.readLogs(id)
		b.logsLoaded = true
	}
	b.logsUsed = time.Now()
	res := model.BuildLogs{Chunks: []model.LogChunk{}, Truncated: b.d.LogTruncated}
	for _, c := range b.logs {
		if step == "" || c.Step == step {
			res.Chunks = append(res.Chunks, c)
		}
	}
	s.mu.Unlock()
	return res, true
}

// Cancel stops a running build by dropping the client connection that started it.
func (s *Store) Cancel(id string) (found, canceled bool) {
	s.mu.RLock()
	b, ok := s.builds[id]
	var conn uint64
	if ok && b.running {
		conn = b.connID
	}
	fn := s.CancelConn
	s.mu.RUnlock()
	if !ok {
		return false, false
	}
	if conn == 0 || fn == nil {
		return true, false
	}
	return true, fn(conn)
}

// Delete removes a finished build's record.
func (s *Store) Delete(id string) (found bool, err error) {
	s.mu.Lock()
	b, ok := s.builds[id]
	if !ok {
		s.mu.Unlock()
		return false, nil
	}
	if b.running {
		s.mu.Unlock()
		return true, errRunning
	}
	delete(s.builds, id)
	s.removed[id] = time.Now()
	s.saveRemovedLocked()
	forget := s.Forget
	s.mu.Unlock()
	s.removeFiles(id)
	if forget != nil {
		forget(id)
	}
	s.hub.Publish("build.removed", map[string]string{"id": id})
	return true, nil
}

// Attribute links a build ref to the client connection that requested it (learned from the
// build port, usually moments before BuildKit reports the build).
func (s *Store) Attribute(ref, clientID string, connID uint64) {
	s.mu.Lock()
	for k, a := range s.attrib {
		if time.Since(a.at) > 24*time.Hour {
			delete(s.attrib, k)
		}
	}
	// The build port refuses a Solve whose ref another client holds, so a claim reaching
	// here is the requester's own. Still, a running build's owner never changes: its ref
	// could otherwise be taken over in the dashboard by a second Solve that BuildKit then
	// refuses. A finished ref claimed again is a new build (see started); the old record
	// keeps its owner.
	b, ok := s.builds[ref]
	if ok && b.running && b.d.ClientID != "" {
		s.mu.Unlock()
		return
	}
	if a, claimed := s.attrib[ref]; claimed && ok && b.running && a.clientID != clientID {
		s.mu.Unlock()
		return
	}
	if len(s.attrib) >= maxAttributions {
		var oldest string
		var at time.Time
		for k, a := range s.attrib {
			if oldest == "" || a.at.Before(at) {
				oldest, at = k, a.at
			}
		}
		delete(s.attrib, oldest)
	}
	s.attrib[ref] = attribution{clientID: clientID, connID: connID, at: time.Now()}
	var sum model.BuildSummary
	ok = ok && b.running
	if ok {
		b.d.ClientID = clientID
		b.d.ClientName = s.clients.Name(clientID)
		b.connID = connID
		sum = b.summary()
	}
	s.mu.Unlock()
	if ok {
		s.hub.Publish("build", sum)
	}
}

// Owner returns the client a recorded build belongs to, or "".
func (s *Store) Owner(ref string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b, ok := s.builds[ref]; ok {
		return b.d.ClientID
	}
	if a, ok := s.attrib[ref]; ok {
		return a.clientID
	}
	return ""
}

// ConnClosed forgets a connection so its builds stop being offered for cancel.
func (s *Store) ConnClosed(connID uint64) {
	s.mu.Lock()
	for _, b := range s.builds {
		if b.connID == connID {
			b.connID = 0
		}
	}
	s.mu.Unlock()
}

// Subscribe opens a live stream for one build. The snapshot it returns is consistent with
// the events that follow.
func (s *Store) Subscribe(id string) (detail model.BuildDetail, logs []model.LogChunk, ch <-chan Event, cancel func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, found := s.builds[id]
	if !found {
		return model.BuildDetail{}, nil, nil, nil, false
	}
	detail = s.detailLocked(b)
	if !b.running {
		return detail, nil, nil, func() {}, true
	}
	logs = append([]model.LogChunk(nil), b.logs...)
	sb := &sub{c: make(chan Event, 2048)}
	if b.subs == nil {
		b.subs = map[*sub]struct{}{}
	}
	b.subs[sb] = struct{}{}
	return detail, logs, sb.c, func() {
		s.mu.Lock()
		delete(b.subs, sb)
		s.mu.Unlock()
	}, true
}

// emit sends a per-build event to subscribers. Call with the lock held. A subscriber that
// cannot keep up is closed; the dashboard reconnects and resynchronises.
func (b *build) emit(name string, data any) {
	for sb := range b.subs {
		select {
		case sb.c <- Event{Name: name, Data: data}:
		default:
			close(sb.c)
			delete(b.subs, sb)
		}
	}
}

// ───────────────────────────── statistics ─────────────────────────────

func median(v []int64) int64 {
	if len(v) == 0 {
		return 0
	}
	c := append([]int64(nil), v...)
	sort.Slice(c, func(i, j int) bool { return c[i] < c[j] })
	return c[len(c)/2]
}

func sameShape(a, b *model.BuildSummary) bool {
	return a.Project == b.Project && a.Target == b.Target && strings.Join(a.Platforms, ",") == strings.Join(b.Platforms, ",")
}

// typicalLocked is the median duration of the last successful builds shaped like sum.
func (s *Store) typicalLocked(sum *model.BuildSummary) int64 {
	var durations []int64
	for _, b := range s.sortedLocked() {
		if b.running || b.d.Status != model.BuildSucceeded || b.d.ID == sum.ID || !sameShape(&b.d.BuildSummary, sum) {
			continue
		}
		durations = append(durations, b.d.DurationMs)
		if len(durations) == 10 {
			break
		}
	}
	return median(durations)
}

// Projects aggregates builds per project.
func (s *Store) Projects() []model.ProjectStats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	byName := map[string]*model.ProjectStats{}
	durations := map[string][]int64{}
	cached, total := map[string]int{}, map[string]int{}
	platforms := map[string]map[string]bool{}
	for _, b := range s.sortedLocked() { // newest first
		d := &b.d.BuildSummary
		p := byName[d.Project]
		if p == nil {
			p = &model.ProjectStats{Project: d.Project, Source: d.Source, LastBuildAt: d.StartedAt, LastStatus: d.Status, Recent: []model.ProjectRecent{}, Platforms: []string{}}
			byName[d.Project] = p
			platforms[d.Project] = map[string]bool{}
		}
		p.Builds++
		for _, pl := range d.Platforms {
			platforms[d.Project][pl] = true
		}
		if b.running {
			continue
		}
		switch d.Status {
		case model.BuildSucceeded:
			p.Succeeded++
			durations[d.Project] = append(durations[d.Project], d.DurationMs)
		case model.BuildFailed:
			p.Failed++
		}
		if len(p.Recent) < 30 {
			p.Recent = append(p.Recent, model.ProjectRecent{ID: d.ID, DurationMs: d.DurationMs, OK: d.Status == model.BuildSucceeded, At: d.StartedAt})
			cached[d.Project] += d.Steps.Cached
			total[d.Project] += d.Steps.Total
		}
	}
	out := make([]model.ProjectStats, 0, len(byName))
	for name, p := range byName {
		p.MedianDurationMs = median(durations[name])
		if total[name] > 0 {
			p.CacheHitRate = float64(cached[name]) / float64(total[name])
		}
		// Recent was collected newest first; the contract wants oldest first.
		for i, j := 0, len(p.Recent)-1; i < j; i, j = i+1, j-1 {
			p.Recent[i], p.Recent[j] = p.Recent[j], p.Recent[i]
		}
		for pl := range platforms[name] {
			p.Platforms = append(p.Platforms, pl)
		}
		sort.Strings(p.Platforms)
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastBuildAt.After(out[j].LastBuildAt) })
	return out
}

// Days returns per-day statistics for the last n days including today, oldest first. Days
// are cut in loc (the viewer's time zone); nil means the server's.
func (s *Store) Days(n int, loc *time.Location) []model.DayStats {
	if n < 1 {
		n = 1
	}
	if loc == nil {
		loc = time.Local
	}
	now := time.Now().In(loc)
	days := make([]model.DayStats, n)
	index := map[string]int{}
	for i := 0; i < n; i++ {
		date := now.AddDate(0, 0, -(n - 1 - i)).Format("2006-01-02")
		days[i].Date = date
		index[date] = i
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, b := range s.builds {
		if b.running {
			continue
		}
		i, ok := index[b.d.StartedAt.In(loc).Format("2006-01-02")]
		if !ok {
			continue
		}
		d := &days[i]
		d.Builds++
		switch b.d.Status {
		case model.BuildSucceeded:
			d.Succeeded++
		case model.BuildFailed:
			d.Failed++
		case model.BuildCanceled:
			d.Canceled++
		}
		d.DurationMs += b.d.DurationMs
		d.CachedSteps += b.d.Steps.Cached
		d.TotalSteps += b.d.Steps.Total
	}
	return days
}

// Summary is the statistics page in one call.
func (s *Store) Summary(n int, loc *time.Location) model.StatsSummary {
	days := s.Days(n, loc)
	var t model.StatsTotals
	var cached, total, canceled int
	for _, d := range days {
		t.Builds += d.Builds
		t.Succeeded += d.Succeeded
		t.Failed += d.Failed
		t.DurationMs += d.DurationMs
		cached += d.CachedSteps
		total += d.TotalSteps
		canceled += d.Canceled
	}
	if total > 0 {
		t.CacheHitRate = float64(cached) / float64(total)
	}
	if judged := t.Succeeded + t.Failed; judged > 0 {
		t.SuccessRate = float64(t.Succeeded) / float64(judged)
	}
	return model.StatsSummary{Days: days, Totals: t, Projects: s.Projects()}
}

// Count is how many build records are kept.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.builds)
}
