// Package governor keeps builds from hurting the rest of the server. It owns a cgroup v2
// subtree that every build step runs in, and uses it for a live CPU cap, a memory cap that
// follows what the host can spare, a freezer for pausing, and the usage numbers the
// dashboard charts.
//
// Layout (under the service container's cgroup root):
//
//	kiln/
//	  daemon/          buildkitd itself
//	  builds/          caps, freezer and accounting apply here
//	    runc/          the runc shim parks itself here…
//	    <container>/   …so runc creates each build container's cgroup as a sibling
//
// See daemon/shim/kiln-runc for why the shim is needed.
package governor

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/paulscode/kiln/daemon/internal/host"
	"github.com/paulscode/kiln/daemon/internal/model"
)

const (
	cpuPeriod = 100000
	memFloor  = 256 << 20
	pidsMax   = 32768
)

type Governor struct {
	root string

	mu          sync.Mutex
	available   bool
	reason      string
	hasCPU      bool
	hasMemory   bool
	hasPids     bool
	hasIO       bool
	limits      model.LimitSettings
	cpuCores    float64 // applied cap; 0 = unlimited
	memLimit    int64   // applied cap; 0 = unlimited
	guardActive bool
	frozen      bool

	prev     raw
	prevAt   time.Time
	usedCPU  float64
	ioRead   int64
	ioWrite  int64
	oomSeen  int64
	oomBase  int64
	haveBase bool

	// OnOOM is called (outside the lock) when the kernel kills build processes for memory.
	OnOOM func(kills int64, limit int64, hostAvail int64)
}

// raw is one reading of the builds cgroup's counters.
type raw struct {
	usageUsec   uint64
	throttled   int64
	memCurrent  int64
	memPeak     int64
	memFile     int64
	memShmem    int64
	oomKills    int64
	pids        int64
	ioReadBytes uint64
	ioWriteByte uint64
	steps       int
}

func New(cgroupRoot string) *Governor { return &Governor{root: cgroupRoot} }

func (g *Governor) base() string   { return filepath.Join(g.root, "kiln") }
func (g *Governor) daemon() string { return filepath.Join(g.base(), "daemon") }

// BuildsPath is the cgroup every build step lives under.
func (g *Governor) BuildsPath() string { return filepath.Join(g.base(), "builds") }
func (g *Governor) runc() string       { return filepath.Join(g.BuildsPath(), "runc") }

func write(path, value string) error {
	return os.WriteFile(path, []byte(value), 0o644)
}

func readString(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readInt(path string) int64 {
	v, _ := strconv.ParseInt(readString(path), 10, 64)
	return v
}

// keyed reads a flat "key value" file (cpu.stat, memory.stat, memory.events).
func keyed(path string) map[string]int64 {
	out := map[string]int64{}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), " ")
		if !ok {
			continue
		}
		if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
			out[k] = n
		}
	}
	return out
}

func enable(dir string) {
	for _, c := range []string{"+cpu", "+memory", "+pids", "+io"} {
		_ = write(filepath.Join(dir, "cgroup.subtree_control"), c)
	}
}

// Setup creates the cgroup subtree and applies the limits. When cgroups are not delegated
// to the service the governor reports itself unavailable and every control becomes a no-op.
func (g *Governor) Setup(limits model.LimitSettings) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.limits = limits
	if _, err := os.Stat(filepath.Join(g.root, "cgroup.controllers")); err != nil {
		g.available, g.reason = false, "cgroup v2 is not available in this service container"
		return
	}
	// Controllers may only be switched on for the children of a cgroup that has no member
	// processes. Writing to a populated root would turn it into a "threaded" domain and make
	// every child unusable, so it is only touched once it is known to be empty.
	if g.rootIsEmpty() {
		enable(g.root)
	}
	for _, dir := range []string{g.base(), g.daemon(), g.BuildsPath()} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			g.available, g.reason = false, fmt.Sprintf("cannot create the builds cgroup: %v", err)
			return
		}
	}
	enable(g.base())
	if err := os.MkdirAll(g.runc(), 0o755); err != nil {
		g.available, g.reason = false, fmt.Sprintf("cannot create the builds cgroup: %v", err)
		return
	}
	enable(g.BuildsPath())

	ctrl := " " + readString(filepath.Join(g.BuildsPath(), "cgroup.controllers")) + " "
	g.hasCPU = strings.Contains(ctrl, " cpu ")
	g.hasMemory = strings.Contains(ctrl, " memory ")
	g.hasPids = strings.Contains(ctrl, " pids ")
	g.hasIO = strings.Contains(ctrl, " io ")
	if !g.hasCPU && !g.hasMemory {
		g.available, g.reason = false, "the CPU and memory controllers are not delegated to this service"
		return
	}
	g.available, g.reason = true, ""

	// A previous run that died may have left build processes or a frozen cgroup behind.
	_ = write(filepath.Join(g.BuildsPath(), "cgroup.freeze"), "0")
	g.killLocked()
	if g.hasPids {
		_ = write(filepath.Join(g.BuildsPath(), "pids.max"), strconv.Itoa(pidsMax))
	}
	g.applyLocked()
}

// rootIsEmpty reports whether the cgroup root has no member processes, first stepping
// aside if kilnd itself is the only one. On StartOS the service's root cgroup is empty to
// begin with; in a plain container kilnd is pid 1 in it and moves itself into a child.
// Processes that are not kilnd's are never moved.
func (g *Governor) rootIsEmpty() bool {
	procsFile := filepath.Join(g.root, "cgroup.procs")
	procs := strings.Fields(readString(procsFile))
	if len(procs) == 0 {
		return true
	}
	self := strconv.Itoa(os.Getpid())
	if len(procs) != 1 || procs[0] != self {
		return false
	}
	dir := filepath.Join(g.root, "kiln-supervisor")
	if os.MkdirAll(dir, 0o755) != nil {
		return false
	}
	if write(filepath.Join(dir, "cgroup.procs"), self) != nil {
		return false
	}
	return len(strings.Fields(readString(procsFile))) == 0
}

// Available reports whether limits can be enforced, and if not, why.
func (g *Governor) Available() (bool, string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.available, g.reason
}

// Adopt moves a process (buildkitd) into the daemon cgroup.
func (g *Governor) Adopt(pid int) {
	g.mu.Lock()
	ok := g.available
	g.mu.Unlock()
	if ok {
		_ = write(filepath.Join(g.daemon(), "cgroup.procs"), strconv.Itoa(pid))
	}
}

// SetLimits applies new limit settings immediately, to running builds too.
func (g *Governor) SetLimits(limits model.LimitSettings) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.limits = limits
	if g.available {
		g.applyLocked()
	}
}

func (g *Governor) applyLocked() {
	if g.hasCPU {
		cores := 0.0
		if g.limits.CPUPercent < 100 {
			cores = float64(host.CPUs()) * float64(g.limits.CPUPercent) / 100
			if cores < 0.25 {
				cores = 0.25
			}
		}
		value := "max " + strconv.Itoa(cpuPeriod)
		if cores > 0 {
			value = fmt.Sprintf("%d %d", int64(cores*cpuPeriod), cpuPeriod)
		}
		if err := write(filepath.Join(g.BuildsPath(), "cpu.max"), value); err == nil {
			g.cpuCores = cores
		}
	}
	if g.hasMemory {
		// A settings change is applied exactly, however small.
		g.applyMemoryLocked(g.targetMemoryLocked(), true)
	}
}

// memoryCeilingLocked is the most builds may ever use under the current settings; 0 = unlimited.
func (g *Governor) memoryCeilingLocked(total int64) int64 {
	switch g.limits.MemoryMode {
	case model.MemoryUnlimited:
		return 0
	case model.MemoryFixed:
		return g.limits.MemoryBytes
	}
	ceil := total - reserveFor(g.limits.MemoryReserveBytes, total)
	if g.limits.MemoryBytes > 0 && g.limits.MemoryBytes < ceil {
		ceil = g.limits.MemoryBytes
	}
	if ceil < memFloor {
		ceil = memFloor
	}
	return ceil
}

// targetMemoryLocked computes the cap to apply now. In auto mode builds may use whatever the
// host can spare beyond the reserve: MemAvailable plus what builds already hold (leaving out
// their page cache, which MemAvailable already counts as reclaimable), minus the reserve.
func (g *Governor) targetMemoryLocked() int64 {
	total, avail := host.Memory()
	ceil := g.memoryCeilingLocked(total)
	if g.limits.MemoryMode != model.MemoryAuto || total == 0 {
		g.guardActive = false
		return ceil
	}
	cur := readInt(filepath.Join(g.BuildsPath(), "memory.current"))
	st := keyed(filepath.Join(g.BuildsPath(), "memory.stat"))
	held := cur - st["file"] + st["shmem"]
	if held < 0 {
		held = 0
	}
	want := avail + held - reserveFor(g.limits.MemoryReserveBytes, total)
	if want > ceil {
		want = ceil
	}
	if want < memFloor {
		want = memFloor
	}
	// "Active" means the guard is what is limiting builds right now: the cap sits below the
	// configured ceiling and builds are close to it.
	g.guardActive = want < ceil-ceil/50 && cur >= want/10*8
	return want
}

func (g *Governor) applyMemoryLocked(limit int64, force bool) {
	// The automatic cap is recomputed every couple of seconds: rewrite it only on a
	// meaningful change. A settings change is applied exactly.
	if force {
		if limit == g.memLimit {
			return
		}
	} else if limit != 0 && g.memLimit != 0 {
		diff := limit - g.memLimit
		if diff < 0 {
			diff = -diff
		}
		step := g.memLimit / 50
		if step < 64<<20 {
			step = 64 << 20
		}
		if diff < step {
			return
		}
	} else if limit == g.memLimit {
		return
	}
	value := "max"
	if limit > 0 {
		value = strconv.FormatInt(limit, 10)
	}
	if err := write(filepath.Join(g.BuildsPath(), "memory.max"), value); err == nil {
		g.memLimit = limit
	}
}

// Freeze stops (true) or resumes (false) every running build step in place.
func (g *Governor) Freeze(on bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.available {
		if on {
			return errors.New("builds cannot be frozen on this system: " + g.reason)
		}
		return nil
	}
	// Only the build containers are frozen, never the runc processes that supervise them:
	// a frozen runc could not reap a container that is canceled or killed while paused, so
	// the build would hang until resume. Containers that start while paused are caught by
	// freezeNewLocked on the next tick.
	g.frozen = on
	// A freeze on the parent (left by an older version) would cover runc too.
	_ = write(filepath.Join(g.BuildsPath(), "cgroup.freeze"), "0")
	var firstErr error
	for _, dir := range containerCgroups(g.BuildsPath(), false) {
		if err := setFreeze(dir, on); err != nil && firstErr == nil && !errors.Is(err, os.ErrNotExist) {
			firstErr = err
		}
	}
	return firstErr
}

func setFreeze(dir string, on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	return write(filepath.Join(dir, "cgroup.freeze"), v)
}

// freezeNewLocked freezes build containers that started after the pause began.
func (g *Governor) freezeNewLocked() {
	for _, dir := range containerCgroups(g.BuildsPath(), true) {
		if readString(filepath.Join(dir, "cgroup.freeze")) == "0" {
			_ = setFreeze(dir, true)
		}
	}
}

// Frozen reports whether builds are currently frozen.
func (g *Governor) Frozen() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.frozen
}

func (g *Governor) killLocked() {
	_ = write(filepath.Join(g.BuildsPath(), "cgroup.kill"), "1")
}

// KillBuilds kills every process in every build step. Builds fail; nothing else is touched.
func (g *Governor) KillBuilds() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.available {
		g.killLocked()
	}
}

func (g *Governor) read() raw {
	b := g.BuildsPath()
	var r raw
	cpu := keyed(filepath.Join(b, "cpu.stat"))
	r.usageUsec = uint64(cpu["usage_usec"])
	r.throttled = cpu["nr_throttled"]
	r.memCurrent = readInt(filepath.Join(b, "memory.current"))
	r.memPeak = readInt(filepath.Join(b, "memory.peak"))
	r.oomKills = keyed(filepath.Join(b, "memory.events"))["oom_kill"]
	r.pids = readInt(filepath.Join(b, "pids.current"))
	if data, err := os.ReadFile(filepath.Join(b, "io.stat")); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			for _, f := range strings.Fields(line) {
				if v, ok := strings.CutPrefix(f, "rbytes="); ok {
					n, _ := strconv.ParseUint(v, 10, 64)
					r.ioReadBytes += n
				} else if v, ok := strings.CutPrefix(f, "wbytes="); ok {
					n, _ := strconv.ParseUint(v, 10, 64)
					r.ioWriteByte += n
				}
			}
		}
	}
	r.steps = len(containerCgroups(b, true))
	return r
}

// containerCgroups lists the cgroups of build containers under the builds cgroup. They sit
// directly in it when runc names them (inside a user namespace), or one level down in
// "buildkit/" when BuildKit does. With populated set, only those with live processes count.
func containerCgroups(builds string, populated bool) []string {
	var out []string
	add := func(dir string) {
		if !populated || strings.Contains(readString(filepath.Join(dir, "cgroup.events")), "populated 1") {
			out = append(out, dir)
		}
	}
	entries, err := os.ReadDir(builds)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "runc" {
			continue
		}
		dir := filepath.Join(builds, e.Name())
		if e.Name() != "buildkit" {
			add(dir)
			continue
		}
		nested, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, n := range nested {
			if n.IsDir() {
				add(filepath.Join(dir, n.Name()))
			}
		}
	}
	return out
}

// Usage is one sampling interval's worth of build resource use.
type Usage struct {
	CPUCores    float64
	MemBytes    int64
	IOReadRate  int64
	IOWriteRate int64
	Steps       int
}

// Tick samples the builds cgroup, re-evaluates the memory guard and reports usage. Call it
// on a steady interval (2 s).
func (g *Governor) Tick() Usage {
	g.mu.Lock()
	if !g.available {
		g.mu.Unlock()
		return Usage{}
	}
	now := time.Now()
	cur := g.read()
	if !g.prevAt.IsZero() {
		dt := now.Sub(g.prevAt).Seconds()
		if dt > 0 {
			if cur.usageUsec >= g.prev.usageUsec {
				g.usedCPU = float64(cur.usageUsec-g.prev.usageUsec) / 1e6 / dt
			}
			if cur.ioReadBytes >= g.prev.ioReadBytes {
				g.ioRead = int64(float64(cur.ioReadBytes-g.prev.ioReadBytes) / dt)
			}
			if cur.ioWriteByte >= g.prev.ioWriteByte {
				g.ioWrite = int64(float64(cur.ioWriteByte-g.prev.ioWriteByte) / dt)
			}
		}
	}
	if !g.haveBase {
		g.oomBase, g.haveBase = cur.oomKills, true
	}
	newKills := cur.oomKills - g.oomBase - g.oomSeen
	if newKills > 0 {
		g.oomSeen += newKills
	}
	g.prev, g.prevAt = cur, now
	if g.frozen {
		g.freezeNewLocked()
	}
	if g.hasMemory && g.limits.MemoryMode == model.MemoryAuto {
		g.applyMemoryLocked(g.targetMemoryLocked(), false)
	}
	u := Usage{CPUCores: g.usedCPU, MemBytes: cur.memCurrent, IOReadRate: g.ioRead, IOWriteRate: g.ioWrite, Steps: cur.steps}
	limit, cb := g.memLimit, g.OnOOM
	g.mu.Unlock()
	if newKills > 0 && cb != nil {
		_, avail := host.Memory()
		cb(newKills, limit, avail)
	}
	return u
}

// Sweep removes cgroups left behind by build containers that have exited.
func (g *Governor) Sweep() {
	g.mu.Lock()
	ok := g.available
	g.mu.Unlock()
	if !ok {
		return
	}
	for _, dir := range containerCgroups(g.BuildsPath(), false) {
		info, err := os.Stat(dir)
		if err != nil || time.Since(info.ModTime()) < time.Minute {
			continue
		}
		if strings.Contains(readString(filepath.Join(dir, "cgroup.events")), "populated 0") {
			_ = os.Remove(dir)
		}
	}
}

// Status reports the limits and current use for the dashboard.
func (g *Governor) Status() model.LimitsStatus {
	total, avail := host.Memory()
	g.mu.Lock()
	defer g.mu.Unlock()
	st := model.LimitsStatus{
		Available:         g.available,
		UnavailableReason: g.reason,
		CPU:               model.LimitsCPU{TotalCores: host.CPUs()},
		Memory:            model.LimitsMemory{HostTotalBytes: total, HostAvailableBytes: avail},
	}
	if !g.available {
		return st
	}
	if g.cpuCores > 0 {
		c := g.cpuCores
		st.CPU.LimitCores = &c
	}
	st.CPU.UsedCores = g.usedCPU
	st.CPU.ThrottledPeriods = g.prev.throttled
	if g.memLimit > 0 {
		m := g.memLimit
		st.Memory.LimitBytes = &m
	}
	st.Memory.UsedBytes = g.prev.memCurrent
	st.Memory.PeakBytes = g.prev.memPeak
	st.Memory.GuardActive = g.guardActive
	st.Memory.OOMKills = g.oomSeen
	st.Pids.Current = g.prev.pids
	if g.hasPids {
		m := int64(pidsMax)
		st.Pids.Max = &m
	}
	return st
}

// CgroupParent is the builds cgroup as a path relative to the cgroup root, for BuildKit's
// defaultCgroupParent. It is "" when limits are unavailable.
func (g *Governor) CgroupParent() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.available {
		return ""
	}
	return "kiln/builds"
}

// reserveFor is the safety margin actually applied: never more than half the machine, so a
// mistyped margin cannot leave builds nothing at all.
func reserveFor(reserve, total int64) int64 {
	if total > 0 && reserve > total/2 {
		return total / 2
	}
	return reserve
}

// The memory guard holds new builds while the automatic cap is below the hold threshold and
// releases them once it is back above the release threshold.
const (
	memHoldBelow    = int64(1) << 30
	memReleaseAbove = int64(2) << 30
)

// MemoryThresholds returns the hold and release thresholds for a given ceiling (the most the
// automatic cap can be). Under a low ceiling the fixed thresholds could be out of reach, so
// they scale down with it: a hold can always be released.
func MemoryThresholds(ceiling int64) (holdBelow, releaseAbove int64) {
	if ceiling > 0 && memReleaseAbove > ceiling*3/4 {
		return ceiling / 3, ceiling * 3 / 4
	}
	return memHoldBelow, memReleaseAbove
}

// Room is the memory builds may use right now under the automatic cap (what is free plus
// what builds already hold, less the reserve), and the most it can ever be under the
// current settings. ok is false unless the cap is automatic.
func (g *Governor) Room() (room, ceiling int64, ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.available || !g.hasMemory || g.limits.MemoryMode != model.MemoryAuto {
		return 0, 0, false
	}
	total, _ := host.Memory()
	return g.memLimit, g.memoryCeilingLocked(total), g.memLimit > 0
}

// Env returns the environment the runc shim needs to find the builds cgroup.
func (g *Governor) Env() []string {
	return []string{"KILN_BUILDS_CGROUP=" + g.BuildsPath()}
}
