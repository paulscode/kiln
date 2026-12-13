// Command kilnd is Kiln's control daemon: it supervises BuildKit, guards the build port
// with per-workstation certificates, keeps builds within the limits the owner set, and
// serves the dashboard.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	controlapi "github.com/moby/buildkit/api/services/control"

	"github.com/paulscode/kiln/daemon/internal/activity"
	"github.com/paulscode/kiln/daemon/internal/addresses"
	"github.com/paulscode/kiln/daemon/internal/api"
	"github.com/paulscode/kiln/daemon/internal/builds"
	"github.com/paulscode/kiln/daemon/internal/clients"
	"github.com/paulscode/kiln/daemon/internal/config"
	"github.com/paulscode/kiln/daemon/internal/engine"
	"github.com/paulscode/kiln/daemon/internal/events"
	"github.com/paulscode/kiln/daemon/internal/frontdoor"
	"github.com/paulscode/kiln/daemon/internal/governor"
	"github.com/paulscode/kiln/daemon/internal/host"
	"github.com/paulscode/kiln/daemon/internal/model"
	"github.com/paulscode/kiln/daemon/internal/netpolicy"
	"github.com/paulscode/kiln/daemon/internal/notify"
	"github.com/paulscode/kiln/daemon/internal/pki"
	"github.com/paulscode/kiln/daemon/internal/runcshim"
	"github.com/paulscode/kiln/daemon/internal/settings"
	"github.com/paulscode/kiln/daemon/internal/stats"
	"github.com/paulscode/kiln/daemon/internal/storage"
)

// version is stamped at build time: -ldflags "-X main.version=0.1.0".
var version = "0.0.0-dev"

func main() {
	if filepath.Base(os.Args[0]) == runcshim.Name {
		runcshim.Main()
	}
	config.Version = version
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	switch cmd {
	case "version", "--version", "-v":
		fmt.Println(version)
	case "probe-compat32":
		// Internal: see host.NativePlatforms.
		if !host.ProbeCompat32() {
			os.Exit(1)
		}
	case "serve":
		if err := serve(); err != nil {
			fmt.Fprintln(os.Stderr, "kilnd:", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "usage: kilnd [serve|version]\n")
		os.Exit(2)
	}
}

func logger(level string) *slog.Logger {
	lv := slog.LevelInfo
	switch level {
	case "debug", "trace":
		lv = slog.LevelDebug
	case "warn":
		lv = slog.LevelWarn
	case "error":
		lv = slog.LevelError
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lv}))
}

func serve() error {
	cfg := config.FromEnv()
	log := logger(cfg.LogLevel)
	started := time.Now().UTC()

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	stop := ctx.Done()

	for _, dir := range []string{cfg.DataDir, cfg.CacheDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("preparing %s: %w", dir, err)
		}
	}

	st, err := settings.Open(cfg.DataDir, cfg.CacheDir, cfg.NodeName)
	if err != nil {
		return fmt.Errorf("opening settings: %w", err)
	}
	hub := events.NewHub()
	act := activity.Open(filepath.Join(cfg.DataDir, "activity.json"), hub)
	ca, err := pki.Open(cfg.PKIDir())
	if err != nil {
		return err
	}
	reg, err := clients.Open(filepath.Join(cfg.DataDir, "clients.json"), hub, act, ca, func() int { return st.Get().ClientCertDays })
	if err != nil {
		return err
	}
	book := addresses.New(cfg.AddressesFile, cfg.BuildAddr)

	gov := governor.New(cfg.CgroupRoot)
	gov.Setup(st.Get().Limits)
	if ok, why := gov.Available(); !ok {
		log.Warn("resource limits are unavailable; builds will run uncapped", "reason", why)
	}

	eng := engine.New(cfg, st, gov, hub, act, log)
	bs := builds.Open(cfg.HistoryDir(), hub, act, st, reg, host.Platform())
	sm := storage.New(cfg.CacheDir, eng, gov, st, hub, act)
	nodeName := func() string { return st.Get().NodeName }
	notifier := notify.New(func() []model.NotifyTarget { return st.Get().Notifications }, nodeName, log)
	door := frontdoor.New(frontdoor.Options{
		Addr:     cfg.BuildAddr,
		Upstream: cfg.BuildkitSocket(),
		CA:       ca,
		Clients:  reg,
		Gate:     eng,
		Attr:     bs,
		Book:     book,
		Activity: act,
		Log:      log,
		NodeName: nodeName,
		Platform: host.Platform(),
	})
	sampler := stats.New(cfg.DataDir, gov, hub, stats.Sources{Traffic: door.Traffic, ActiveBuilds: bs.ActiveCount})

	// Cross-wiring between packages that must not import each other.
	eng.Counters = engine.Counters{ActiveBuilds: bs.ActiveCount, ActiveSteps: sampler.ActiveSteps, Connections: door.Count}
	eng.OnReady(bs.Attach)
	eng.OnReady(sm.Attach)
	bs.CancelConn = door.CancelConn
	bs.Forget = func(ref string) {
		ctl, ok := eng.Control()
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = ctl.UpdateBuildHistory(ctx, &controlapi.UpdateBuildHistoryRequest{Ref: ref, Delete: true})
	}
	bs.OnFinished = notifier.BuildFinished
	bs.OnIdle = func() { sm.Kick("gc") }
	// Running containers count too: a build Kiln has no record of (BuildKit keeps none for
	// internal solves) still writes to the disk.
	sm.ActiveBuilds = func() int { return bs.ActiveCount() + sampler.ActiveSteps() }
	reg.OnRevoke(door.DropClient)
	gov.OnOOM = func(kills, limit, avail int64) {
		msg := fmt.Sprintf("Memory guard: %d build process(es) were stopped for exceeding the memory available to builds (cap %s, host had %s available).",
			kills, storage.FormatBytes(limit), storage.FormatBytes(avail))
		act.Warn("guard.memory", msg)
		notifier.Send(notify.Message{Event: "guard", Level: "warn", Title: "Memory guard stopped a build step", Body: msg})
	}
	st.OnChange(func(old, cur model.Settings) {
		// The current value, not this change's: two saves in quick succession can deliver
		// their notices out of order.
		gov.SetLimits(st.Get().Limits)
		if old.History != cur.History {
			go bs.Maintain()
		}
		if old.GC != cur.GC {
			sm.Kick("gc")
		}
	})

	if err := door.Listen(); err != nil {
		return err
	}
	srv := &api.Server{
		Cfg: cfg, Settings: st, Hub: hub, Activity: act, CA: ca, Clients: reg, Engine: eng, Governor: gov,
		Builds: bs, Storage: sm, Stats: sampler, Door: door, Book: book, Notifier: notifier, Log: log, Started: started,
	}
	handler := srv.Handler()

	go act.Run(stop)
	go reg.Run(stop)
	go book.Run(stop)
	go bs.Run(stop)
	go sm.Run(stop)
	go notifier.Run(stop)
	go srv.Run(stop)
	netpolicy.ServerAddrs = book.Hosts
	book.OnChange(func() {
		if es := eng.Status(); es.NetworkMode == model.NetIsolated && (es.State == model.EngineRunning || es.State == model.EnginePaused) {
			if err := netpolicy.BlockServerAddrs(); err != nil {
				log.Warn("could not add the server's new addresses to the build firewall", "error", err)
			}
		}
	})
	go netpolicy.IsolatePorts(stop, func(err error) {
		log.Warn("could not isolate build steps from each other on the build bridge", "error", err)
		act.Warn("engine.error", "Build steps could not be isolated from each other on the build network: "+err.Error())
	})
	go netpolicy.Watch(stop,
		func() string {
			es := eng.Status()
			if es.State != model.EngineRunning && es.State != model.EnginePaused {
				return ""
			}
			return es.NetworkMode
		},
		func(err error) {
			if err != nil {
				// Fail closed: restarting the engine re-applies the rules or stops builds.
				log.Error("could not restore the build firewall rules; restarting the build engine", "error", err)
				eng.Restart()
				return
			}
			log.Warn("the build firewall rules had been removed and were restored")
		})

	// The memory guard. In automatic mode builds take turns with the server's other heavy
	// users (an LLM, say): while those hold the memory, new builds are refused with the reason
	// instead of starting and being killed part way; when it is free again they are accepted.
	memoryGuard := func() {
		room, ceiling, ok := gov.Room()
		holdBelow, releaseAbove := governor.MemoryThresholds(ceiling)
		held := eng.Held(model.PauseMemory)
		switch {
		case ok && !held && room < holdBelow:
			_ = eng.Pause(model.PauseMemory, false)
		case held && (!ok || room >= releaseAbove):
			eng.Resume(model.PauseMemory)
		}
	}

	var lastEngine model.EngineStatus
	go sampler.Run(stop, func(n int, smp model.Sample) {
		bs.Pulse()
		memoryGuard()
		// Limits change every tick while something is building; otherwise a slow heartbeat is enough.
		if smp.ActiveSteps > 0 || smp.ActiveBuilds > 0 || n%5 == 0 {
			hub.Publish("limits", gov.Status())
		}
		if es := eng.Status(); es != lastEngine {
			lastEngine = es
			hub.Publish("engine", es)
		}
		if n%15 == 0 {
			hub.Publish("disk", sm.Disk())
		}
		if n%30 == 0 {
			gov.Sweep()
		}
	})

	engineDone := make(chan struct{})
	go func() { defer close(engineDone); eng.Run(ctx) }()
	go func() {
		if err := door.Serve(ctx); err != nil {
			log.Error("the build port stopped", "error", err)
			cancel()
		}
	}()

	log.Info("kilnd started", "version", version, "ui", cfg.UIAddr, "build", cfg.BuildAddr, "arch", host.Arch(), "node", st.Get().NodeName)
	err = srv.Serve(ctx, handler)
	cancel()

	// Give BuildKit time to stop cleanly; StartOS waits for us.
	select {
	case <-engineDone:
	case <-time.After(30 * time.Second):
		log.Warn("the build engine did not stop in time")
	}
	// The periodic savers stop with ctx; write what they hold before the process exits.
	// Builds the engine's stop interrupted were queued after the writer stopped.
	bs.FlushRecords()
	reg.Flush()
	sampler.Save()
	srv.Flush()
	act.Flush()
	log.Info("kilnd stopped")
	return err
}
