// Package engine supervises buildkitd: it writes its configuration, starts it, restarts it
// when it dies, and exposes its control API to the rest of the daemon. BuildKit listens on
// a unix socket only; the outside world reaches it through package frontdoor.
package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	controlapi "github.com/moby/buildkit/api/services/control"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/paulscode/kiln/daemon/internal/activity"
	"github.com/paulscode/kiln/daemon/internal/config"
	"github.com/paulscode/kiln/daemon/internal/events"
	"github.com/paulscode/kiln/daemon/internal/governor"
	"github.com/paulscode/kiln/daemon/internal/host"
	"github.com/paulscode/kiln/daemon/internal/model"
	"github.com/paulscode/kiln/daemon/internal/netpolicy"
	"github.com/paulscode/kiln/daemon/internal/settings"
)

const (
	readyTimeout = 120 * time.Second
	stopTimeout  = 20 * time.Second
	maxLogLines  = 2000
	maxMsgSize   = 64 << 20
)

// ReadyFunc runs each time buildkitd becomes ready. ctx ends when that buildkitd stops.
type ReadyFunc func(ctx context.Context, ctl controlapi.ControlClient)

// Counters lets the engine report numbers owned by other packages without importing them.
type Counters struct {
	ActiveBuilds func() int
	ActiveSteps  func() int
	Connections  func() int
}

type Engine struct {
	cfg      config.Config
	settings *settings.Store
	gov      *governor.Governor
	hub      *events.Hub
	act      *activity.Log
	log      *slog.Logger

	Counters Counters

	mu      sync.Mutex
	state   string
	message string
	since   time.Time
	// holds are the reasons builds are held right now (manual, disk, memory). Each guard
	// lifts only its own, so lifting one never opens the gate under another.
	holds       map[string]bool
	snapshotter string
	netMode     string // effective
	netFallback string
	emulated    []string // non-native platforms BuildKit reports despite Kiln's precautions
	version     string
	platforms   []string
	ctl         controlapi.ControlClient
	logs        []model.EngineLogLine
	lastErrLine string
	ready       []ReadyFunc
	restart     chan struct{}
	started     bool
}

func New(cfg config.Config, st *settings.Store, gov *governor.Governor, hub *events.Hub, act *activity.Log, log *slog.Logger) *Engine {
	e := &Engine{
		cfg: cfg, settings: st, gov: gov, hub: hub, act: act, log: log,
		state:   model.EngineStarting,
		since:   time.Now().UTC(),
		restart: make(chan struct{}, 1),
		holds:   map[string]bool{},
	}
	if s := st.State(); s.Paused {
		e.holds[model.PauseManual] = true
	}
	return e
}

// OnReady registers fn to run whenever buildkitd becomes ready.
func (e *Engine) OnReady(fn ReadyFunc) {
	e.mu.Lock()
	e.ready = append(e.ready, fn)
	e.mu.Unlock()
}

// Control returns the BuildKit control client while the engine is up.
func (e *Engine) Control() (controlapi.ControlClient, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ctl, e.ctl != nil
}

// Version returns BuildKit's version and the platforms it reported.
func (e *Engine) Version() (string, []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.version, append([]string(nil), e.platforms...)
}

// Emulated returns the platforms BuildKit offers through emulation. It is empty on a
// correctly isolated node.
func (e *Engine) Emulated() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.emulated...)
}

func (e *Engine) setState(state, message string) {
	e.mu.Lock()
	changed := e.state != state
	e.state, e.message = state, message
	if changed {
		e.since = time.Now().UTC()
	}
	e.mu.Unlock()
	e.Publish()
}

// Publish pushes the current status to the dashboard.
func (e *Engine) Publish() { e.hub.Publish("engine", e.Status()) }

// Status reports the engine for the API.
func (e *Engine) Status() model.EngineStatus {
	e.mu.Lock()
	st := model.EngineStatus{
		State:                 e.state,
		Message:               e.message,
		Since:                 e.since,
		PauseReason:           e.reasonLocked(),
		GateClosed:            len(e.holds) > 0 || e.state != model.EngineRunning,
		Snapshotter:           e.snapshotter,
		NetworkMode:           e.netMode,
		NetworkFallbackReason: e.netFallback,
	}
	if e.state == model.EngineRunning && len(e.holds) > 0 {
		st.State = model.EnginePaused
		switch e.reasonLocked() {
		case model.PauseDisk:
			st.Message = "Free disk space is below the disk guard's threshold"
		case model.PauseMemory:
			st.Message = "Other services are using the memory builds would need; new builds start when it is free again"
		default:
			st.Message = "Paused by the owner"
		}
	}
	if st.NetworkMode == "" {
		st.NetworkMode = e.settings.Get().Network.Mode
	}
	e.mu.Unlock()
	st.Frozen = e.gov.Frozen()
	if e.Counters.ActiveBuilds != nil {
		st.ActiveBuilds = e.Counters.ActiveBuilds()
	}
	if e.Counters.ActiveSteps != nil {
		st.ActiveSteps = e.Counters.ActiveSteps()
	}
	if e.Counters.Connections != nil {
		st.Connections = e.Counters.Connections()
	}
	return st
}

// Gate reports whether a new client connection may reach BuildKit right now, and if not,
// the gRPC status to answer with. A pause is a deliberate state, so it fails the build at
// once with the reason; an engine that is starting is "unavailable", which buildx retries.
func (e *Engine) Gate() (open bool, code codes.Code, reason string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case e.reasonLocked() == model.PauseDisk:
		return false, codes.FailedPrecondition, "kiln: this build node is paused: its disk is nearly full"
	case e.reasonLocked() == model.PauseMemory:
		return false, codes.FailedPrecondition, "kiln: this build node is busy: other services on it are using the memory builds need. Try again later"
	case len(e.holds) > 0:
		return false, codes.FailedPrecondition, "kiln: this build node is paused by its owner"
	case e.state != model.EngineRunning:
		return false, codes.Unavailable, "kiln: the build engine is " + e.state + ", try again shortly"
	}
	return true, codes.OK, ""
}

// Pause closes the gate. With freeze, running build steps are also stopped in place.
func (e *Engine) Pause(reason string, freeze bool) error {
	if freeze {
		if err := e.gov.Freeze(true); err != nil {
			// Do not leave some builds frozen with no pause to lift them.
			_ = e.gov.Freeze(false)
			return err
		}
	}
	e.mu.Lock()
	already := e.holds[reason]
	e.holds[reason] = true
	e.mu.Unlock()
	if reason == model.PauseManual {
		_ = e.settings.SetPaused(true, freeze)
	}
	if !already {
		msg := "Builds paused"
		if freeze {
			msg = "Builds paused and running steps frozen"
		}
		switch reason {
		case model.PauseDisk:
			msg = "Disk guard paused the node: free space is low"
		case model.PauseMemory:
			msg = "Memory guard is holding new builds: other services are using the memory"
		}
		e.act.Warn("engine.paused", msg)
	}
	e.Publish()
	return nil
}

// Resume lifts one hold. Builds run again only once no hold is left.
func (e *Engine) Resume(reason string) {
	e.mu.Lock()
	had := e.holds[reason]
	delete(e.holds, reason)
	open := len(e.holds) == 0
	e.mu.Unlock()
	if reason == model.PauseManual {
		// Only the owner's pause freezes builds, so lifting it always thaws them.
		_ = e.gov.Freeze(false)
		_ = e.settings.SetPaused(false, false)
	}
	if !had {
		return
	}
	switch {
	case !open:
		e.act.Info("engine.resumed", "One hold on builds was lifted; another still applies")
	case reason == model.PauseMemory:
		e.act.Info("engine.resumed", "Memory is free again: new builds are accepted")
	default:
		e.act.Info("engine.resumed", "Builds resumed")
	}
	e.Publish()
}

func pauseRank(reason string) int {
	switch reason {
	case model.PauseManual:
		return 3
	case model.PauseDisk:
		return 2
	case model.PauseMemory:
		return 1
	}
	return 0
}

// reasonLocked is the weightiest hold, the one the dashboard shows. Call with the lock held.
func (e *Engine) reasonLocked() string {
	best := ""
	for r := range e.holds {
		if pauseRank(r) > pauseRank(best) {
			best = r
		}
	}
	return best
}

// Held reports whether a particular hold is in place.
func (e *Engine) Held(reason string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.holds[reason]
}

// PauseReason returns why the node is paused, or "".
func (e *Engine) PauseReason() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.reasonLocked()
}

// Restart asks the supervisor to restart buildkitd. Running builds are canceled.
func (e *Engine) Restart() {
	e.mu.Lock()
	running := e.state == model.EngineRunning
	e.mu.Unlock()
	if running {
		// Say so at once: the caller reads the status right after asking.
		e.setState(model.EngineRestarting, "Restarting the build engine")
	}
	select {
	case e.restart <- struct{}{}:
	default:
	}
}

// Logs returns the most recent buildkitd log lines, oldest first.
func (e *Engine) Logs(tail int) []model.EngineLogLine {
	e.mu.Lock()
	defer e.mu.Unlock()
	if tail <= 0 || tail > len(e.logs) {
		tail = len(e.logs)
	}
	return append([]model.EngineLogLine{}, e.logs[len(e.logs)-tail:]...)
}

func (e *Engine) addLog(line model.EngineLogLine) {
	e.mu.Lock()
	e.logs = append(e.logs, line)
	if len(e.logs) > maxLogLines {
		e.logs = append([]model.EngineLogLine(nil), e.logs[len(e.logs)-maxLogLines:]...)
	}
	if line.Level == "error" || line.Level == "warn" {
		e.lastErrLine = line.Message
	}
	e.mu.Unlock()
}

// parseLogLine understands buildkitd's JSON log format and passes anything else through.
func parseLogLine(raw string) model.EngineLogLine {
	line := model.EngineLogLine{At: time.Now().UTC(), Level: "info", Message: raw}
	if !strings.HasPrefix(raw, "{") {
		return line
	}
	var rec map[string]any
	if json.Unmarshal([]byte(raw), &rec) != nil {
		return line
	}
	if m, ok := rec["msg"].(string); ok {
		line.Message = m
	}
	if errStr, ok := rec["error"].(string); ok && errStr != "" && !strings.Contains(line.Message, errStr) {
		line.Message += ": " + errStr
	}
	switch l, _ := rec["level"].(string); l {
	case "warning", "warn":
		line.Level = "warn"
	case "error", "fatal", "panic":
		line.Level = "error"
	case "debug", "trace":
		line.Level = "debug"
	}
	if ts, ok := rec["time"].(string); ok {
		if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			line.At = t.UTC()
		}
	}
	return line
}

// maxLogLine is how much of one buildkitd log line is kept. Longer lines (a build can make
// buildkitd log its whole command) are cut, never allowed to stop the reader.
const maxLogLine = 64 << 10

// readLine returns the next line from br, cut to maxLogLine. It reads all of an over-long
// line so the next call starts at the next line.
func readLine(br *bufio.Reader) (string, error) {
	var b []byte
	for {
		frag, err := br.ReadSlice('\n')
		if len(b) < maxLogLine {
			b = append(b, frag[:min(len(frag), maxLogLine-len(b))]...)
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil && len(b) == 0 {
			return "", err
		}
		return strings.TrimRight(string(b), "\r\n"), nil
	}
}

// pump reads buildkitd's output for as long as it runs. It must never stop reading early:
// a pipe nobody drains blocks every buildkitd goroutine that logs, and builds hang.
func (e *Engine) pump(r io.Reader) {
	defer func() { _, _ = io.Copy(io.Discard, r) }()
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		text, err := readLine(br)
		if err != nil {
			return
		}
		line := parseLogLine(text)
		// These three are noise on every start: Kiln neither uses CDI nor runs containerd.
		if strings.Contains(line.Message, "CDI setup error") || strings.Contains(line.Message, "skipping containerd worker") ||
			strings.Contains(line.Message, "only the default worker can be used") {
			continue
		}
		// Probes for optional kernel features, logged as warnings when the feature is absent.
		if strings.Contains(line.Message, "fsverity") || strings.Contains(line.Message, "failed to prepare cgroup controllers") {
			line.Level = "debug"
		}
		e.addLog(line)
		switch line.Level {
		case "error":
			e.log.Error("buildkitd: " + line.Message)
		case "warn":
			e.log.Warn("buildkitd: " + line.Message)
		case "debug":
			e.log.Debug("buildkitd: " + line.Message)
		default:
			e.log.Info("buildkitd: " + line.Message)
		}
	}
}

func tomlString(s string) string { return strconv.Quote(s) }

// writeConfig generates buildkitd.toml from the current settings.
func (e *Engine) writeConfig(netMode string) error {
	s := e.settings.Get()
	var b strings.Builder
	fmt.Fprintf(&b, "# Generated by kilnd on every start. Do not edit: change settings in the Kiln dashboard.\n")
	fmt.Fprintf(&b, "root = %s\n\n", tomlString(e.cfg.BuildkitRoot()))
	fmt.Fprintf(&b, "[log]\n  format = \"json\"\n  level = %s\n\n", tomlString(buildkitLogLevel(e.cfg.LogLevel)))
	fmt.Fprintf(&b, "[grpc]\n  address = [%s]\n\n", tomlString("unix://"+e.cfg.BuildkitSocket()))
	// Kiln keeps its own build records; BuildKit's history only has to cover a restart of kilnd.
	fmt.Fprintf(&b, "[history]\n  maxAge = 604800\n  maxEntries = 200\n\n")
	fmt.Fprintf(&b, "[worker.containerd]\n  enabled = false\n\n")
	fmt.Fprintf(&b, "[worker.oci]\n  enabled = true\n  snapshotter = \"auto\"\n")
	// Native platforms only, stated explicitly: BuildKit's detection would also list
	// anything a QEMU binfmt handler on the host can emulate.
	quoted := make([]string, 0, 4)
	for _, p := range host.NativePlatforms() {
		quoted = append(quoted, tomlString(p))
	}
	fmt.Fprintf(&b, "  platforms = [%s]\n", strings.Join(quoted, ", "))
	fmt.Fprintf(&b, "  binary = %s\n", tomlString(e.cfg.RuncShim))
	// Where BuildKit puts build containers when it names their cgroup itself (outside a user
	// namespace). Inside one (StartOS) it leaves the path to runc, and the shim steers it.
	if parent := e.gov.CgroupParent(); parent != "" {
		fmt.Fprintf(&b, "  defaultCgroupParent = %s\n", tomlString(parent))
	}
	if s.Limits.MaxParallelism > 0 {
		fmt.Fprintf(&b, "  max-parallelism = %d\n", s.Limits.MaxParallelism)
	}
	if netMode == model.NetHost {
		fmt.Fprintf(&b, "  networkMode = \"host\"\n")
	} else {
		fmt.Fprintf(&b, "  networkMode = \"bridge\"\n  bridgeName = %s\n  bridgeSubnet = %s\n", tomlString(netpolicy.Bridge), tomlString(netpolicy.Subnet))
	}
	// kilnd runs the garbage collector itself (so policy changes apply at once); these rules
	// are the same policy, as a backstop inside BuildKit.
	g := s.GC
	fmt.Fprintf(&b, "  gc = %t\n", g.Enabled)
	if g.Enabled {
		fmt.Fprintf(&b, "\n  [[worker.oci.gcpolicy]]\n    keepDuration = \"%dh\"\n    reservedSpace = %d\n    maxUsedSpace = %d\n    minFreeSpace = %d\n",
			g.KeepDurationHours, g.ReservedBytes, g.MaxUsedBytes, g.MinFreeBytes)
		fmt.Fprintf(&b, "\n  [[worker.oci.gcpolicy]]\n    reservedSpace = %d\n    maxUsedSpace = %d\n    minFreeSpace = %d\n",
			g.ReservedBytes, g.MaxUsedBytes, g.MinFreeBytes)
		fmt.Fprintf(&b, "\n  [[worker.oci.gcpolicy]]\n    all = true\n    reservedSpace = %d\n    maxUsedSpace = %d\n    minFreeSpace = %d\n",
			g.ReservedBytes, g.MaxUsedBytes, g.MinFreeBytes)
	}
	if err := os.MkdirAll(filepath.Dir(e.cfg.BuildkitConfig()), 0o700); err != nil {
		return err
	}
	return os.WriteFile(e.cfg.BuildkitConfig(), []byte(b.String()), 0o600)
}

func buildkitLogLevel(l string) string {
	switch l {
	case "debug", "trace":
		return "debug"
	case "warn", "error":
		return l
	}
	return "info"
}

func (e *Engine) pidFile() string { return filepath.Join(e.cfg.RunDir, "buildkitd.pid") }

// reapStale stops a buildkitd left over from a previous kilnd; it would hold the state lock.
func (e *Engine) reapStale() {
	data, err := os.ReadFile(e.pidFile())
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 1 {
		return
	}
	cmdline, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil || !strings.Contains(string(cmdline), "buildkitd") {
		return
	}
	e.log.Warn("stopping a buildkitd left over from a previous run", "pid", pid)
	_ = syscall.Kill(pid, syscall.SIGTERM)
	for i := 0; i < 50; i++ {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	time.Sleep(200 * time.Millisecond)
}

// clearStaleNamespaces removes network-namespace handles a buildkitd that did not stop
// cleanly left in its state directory. No buildkitd is running at this point, so every
// one of them is stale; left alone, BuildKit warns about each on every start.
func (e *Engine) clearStaleNamespaces() {
	dir := filepath.Join(e.cfg.BuildkitRoot(), "net", "cni")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		path := filepath.Join(dir, ent.Name())
		_ = syscall.Unmount(path, syscall.MNT_DETACH)
		_ = os.Remove(path)
	}
}

type proc struct {
	cmd  *exec.Cmd
	done chan struct{}
	err  error
}

func (e *Engine) spawn(netMode string) (*proc, error) {
	if err := os.MkdirAll(e.cfg.RunDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(e.cfg.BuildkitSocket()), 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(e.cfg.BuildkitRoot(), 0o711); err != nil {
		return nil, err
	}
	e.reapStale()
	e.clearStaleNamespaces()
	if !host.IsolateBinfmt() {
		e.log.Warn("could not isolate this service from the host's emulators; BuildKit may offer emulated platforms")
	}
	_ = os.Remove(e.cfg.BuildkitSocket())
	if err := e.writeConfig(netMode); err != nil {
		return nil, err
	}
	cmd := exec.Command(e.cfg.Buildkitd, "--config", e.cfg.BuildkitConfig())
	cmd.Env = append(os.Environ(), e.gov.Env()...)
	cmd.Env = append(cmd.Env, "KILN_RUNC="+e.cfg.Runc)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("could not start buildkitd: %w", err)
	}
	e.gov.Adopt(cmd.Process.Pid)
	_ = os.WriteFile(e.pidFile(), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
	p := &proc{cmd: cmd, done: make(chan struct{})}
	var pumps sync.WaitGroup
	pumps.Add(2)
	go func() { defer pumps.Done(); e.pump(stdout) }()
	go func() { defer pumps.Done(); e.pump(stderr) }()
	go func() {
		pumps.Wait()
		p.err = cmd.Wait()
		_ = os.Remove(e.pidFile())
		close(p.done)
	}()
	return p, nil
}

func (e *Engine) stop(p *proc) {
	if p == nil {
		return
	}
	select {
	case <-p.done:
	default:
		_ = p.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-p.done:
		case <-time.After(stopTimeout):
			_ = p.cmd.Process.Kill()
			<-p.done
		}
	}
	// Whatever buildkitd did not clean up: no build step may outlive it.
	e.gov.KillBuilds()
}

func (e *Engine) dial() (*grpc.ClientConn, error) {
	sock := e.cfg.BuildkitSocket()
	return grpc.NewClient("passthrough:///buildkitd",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		}),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(maxMsgSize), grpc.MaxCallSendMsgSize(maxMsgSize)),
	)
}

// waitReady polls until buildkitd answers, then records what it reports about itself.
func (e *Engine) waitReady(ctx context.Context, p *proc, ctl controlapi.ControlClient) error {
	deadline := time.Now().Add(readyTimeout)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.done:
			return fmt.Errorf("buildkitd exited during startup: %s", e.exitDetail(p))
		default:
		}
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		resp, err := ctl.ListWorkers(cctx, &controlapi.ListWorkersRequest{})
		cancel()
		if err == nil && len(resp.Record) > 0 {
			w := resp.Record[0]
			var platforms []string
			for _, pl := range w.Platforms {
				s := pl.OS + "/" + pl.Architecture
				if pl.Variant != "" {
					s += "/" + pl.Variant
				}
				platforms = append(platforms, s)
			}
			version := ""
			ictx, icancel := context.WithTimeout(ctx, 3*time.Second)
			if info, err := ctl.Info(ictx, &controlapi.InfoRequest{}); err == nil && info.BuildkitVersion != nil {
				version = info.BuildkitVersion.Version
			}
			icancel()
			var emulated []string
			for _, p := range platforms {
				if !host.IsNative(p) {
					emulated = append(emulated, p)
				}
			}
			e.mu.Lock()
			e.platforms = platforms
			e.emulated = emulated
			e.version = version
			e.snapshotter = w.Labels["org.mobyproject.buildkit.worker.snapshotter"]
			e.mu.Unlock()
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("buildkitd did not become ready in time")
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func (e *Engine) exitDetail(p *proc) string {
	e.mu.Lock()
	last := e.lastErrLine
	e.mu.Unlock()
	detail := "exited"
	if p.err != nil {
		detail = p.err.Error()
	}
	if last != "" {
		detail += ": " + last
	}
	return detail
}

// runOnce starts buildkitd and blocks until it stops. It returns true when the stop was
// requested (shutdown or restart) rather than a failure.
func (e *Engine) runOnce(ctx context.Context) (requested bool, err error) {
	want := e.settings.Get().Network.Mode
	netMode, fallback := want, ""
	e.mu.Lock()
	e.lastErrLine = ""
	e.mu.Unlock()

	p, err := e.spawn(netMode)
	if err != nil {
		return false, err
	}
	conn, err := e.dial()
	if err != nil {
		e.stop(p)
		return false, err
	}
	ctl := controlapi.NewControlClient(conn)
	err = e.waitReady(ctx, p, ctl)
	if err != nil && ctx.Err() == nil && netMode != model.NetHost {
		// Isolation fails closed: without the private bridge, builds would share the service's
		// network and reach the dashboard, the build port and the rest of the server. Only the
		// owner can choose that, by setting the build network to "host".
		err = fmt.Errorf("the private build network could not be set up (%v). Builds stay stopped; to run them on the service's own network instead, set Build network to Host in Settings", err)
	}
	if err != nil {
		conn.Close()
		e.stop(p)
		return ctx.Err() != nil, err
	}

	if netMode == model.NetHost {
		netpolicy.Clear()
	} else if perr := netpolicy.Apply(netMode); perr != nil {
		// Fails closed as well: a half-installed rule set may leave this container reachable.
		conn.Close()
		e.stop(p)
		return false, fmt.Errorf("the build firewall rules could not be installed (%v). Builds stay stopped; to run them without these rules, set Build network to Host in Settings", perr)
	}

	runCtx, cancel := context.WithCancel(ctx)
	e.mu.Lock()
	e.ctl = ctl
	e.netMode, e.netFallback = netMode, fallback
	hooks := append([]ReadyFunc(nil), e.ready...)
	version := e.version
	first := !e.started
	e.started = true
	e.mu.Unlock()
	e.setState(model.EngineRunning, "")
	if first {
		e.act.Info("engine.started", "Build engine started (BuildKit "+version+")")
	} else {
		e.act.Info("engine.started", "Build engine restarted")
	}
	if fallback != "" {
		e.act.Warn("engine.error", fallback)
	}
	// A pause with freeze that was in force before a restart of kilnd still applies.
	if st := e.settings.State(); st.Paused && st.PauseFreeze {
		_ = e.gov.Freeze(true)
	}
	var hooksDone sync.WaitGroup
	for _, h := range hooks {
		hooksDone.Add(1)
		go func(h ReadyFunc) { defer hooksDone.Done(); h(runCtx, ctl) }(h)
	}

	requested = false
	select {
	case <-ctx.Done():
		requested = true
	case <-e.restart:
		requested = true
	case <-p.done:
		err = fmt.Errorf("buildkitd stopped unexpectedly: %s", e.exitDetail(p))
	}
	e.mu.Lock()
	e.ctl = nil
	e.mu.Unlock()
	cancel()
	conn.Close()
	e.stop(p)
	hooksDone.Wait()
	return requested, err
}

// Run supervises buildkitd until ctx ends.
func (e *Engine) Run(ctx context.Context) {
	backoff := time.Second
	for {
		e.setState(func() string {
			e.mu.Lock()
			defer e.mu.Unlock()
			if e.started {
				return model.EngineRestarting
			}
			return model.EngineStarting
		}(), "")
		startedAt := time.Now()
		requested, err := e.runOnce(ctx)
		if ctx.Err() != nil {
			e.setState(model.EngineStopped, "")
			return
		}
		if requested {
			backoff = time.Second
			continue
		}
		msg := "buildkitd stopped"
		if err != nil {
			msg = err.Error()
		}
		e.log.Error("build engine failed", "error", msg)
		e.act.Error("engine.error", "Build engine failed: "+msg)
		e.setState(model.EngineError, msg)
		if time.Since(startedAt) > 2*time.Minute {
			backoff = time.Second
		}
		select {
		case <-ctx.Done():
			e.setState(model.EngineStopped, "")
			return
		case <-e.restart:
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}
