package engine

import (
	"bufio"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paulscode/kiln/daemon/internal/activity"
	"github.com/paulscode/kiln/daemon/internal/config"
	"github.com/paulscode/kiln/daemon/internal/events"
	"github.com/paulscode/kiln/daemon/internal/governor"
	"github.com/paulscode/kiln/daemon/internal/model"
	"github.com/paulscode/kiln/daemon/internal/settings"
)

func newEngine(t *testing.T) *Engine {
	t.Helper()
	dir := t.TempDir()
	st, err := settings.Open(dir, dir, "n")
	if err != nil {
		t.Fatal(err)
	}
	hub := events.NewHub()
	gov := governor.New(filepath.Join(dir, "no-cgroups"))
	gov.Setup(st.Get().Limits)
	e := New(config.Config{}, st, gov, hub, activity.Open(filepath.Join(dir, "a.json"), hub), slog.New(slog.NewTextHandler(io.Discard, nil)))
	e.state = model.EngineRunning
	return e
}

func gateOpen(e *Engine) bool { open, _, _ := e.Gate(); return open }

func TestLiftingOneHoldNeverOpensTheGateUnderAnother(t *testing.T) {
	e := newEngine(t)
	if !gateOpen(e) {
		t.Fatal("the gate starts closed")
	}
	_ = e.Pause(model.PauseMemory, false)
	_ = e.Pause(model.PauseManual, false)
	if e.PauseReason() != model.PauseManual {
		t.Fatalf("shown reason = %q, want the owner's", e.PauseReason())
	}
	e.Resume(model.PauseManual)
	if gateOpen(e) || e.PauseReason() != model.PauseMemory {
		t.Fatalf("the owner's resume opened the gate under the memory hold (reason %q)", e.PauseReason())
	}
	_ = e.Pause(model.PauseDisk, false)
	e.Resume(model.PauseDisk)
	if gateOpen(e) {
		t.Fatal("the disk guard's release opened the gate under the memory hold")
	}
	e.Resume(model.PauseMemory)
	if !gateOpen(e) || e.PauseReason() != "" {
		t.Fatal("the gate did not open once every hold was lifted")
	}
	// A guard lifting a hold it never placed must not lift the owner's.
	_ = e.Pause(model.PauseManual, false)
	e.Resume(model.PauseDisk)
	e.Resume(model.PauseMemory)
	if gateOpen(e) {
		t.Fatal("a guard lifted the owner's pause")
	}
}

func TestTheOwnersPauseSurvivesARestart(t *testing.T) {
	e := newEngine(t)
	_ = e.Pause(model.PauseManual, false)
	again := New(config.Config{}, e.settings, e.gov, e.hub, e.act, e.log)
	again.state = model.EngineRunning
	if gateOpen(again) || again.PauseReason() != model.PauseManual {
		t.Fatal("the owner's pause was lost across a restart")
	}
}

func TestLogPumpSurvivesHugeLines(t *testing.T) {
	huge := strings.Repeat("x", 3<<20)
	in := "first\n" + huge + "\nlast\n"
	br := bufio.NewReaderSize(strings.NewReader(in), 64<<10)
	var got []string
	for {
		l, err := readLine(br)
		if err != nil {
			break
		}
		got = append(got, l)
	}
	if len(got) != 3 || got[0] != "first" || got[2] != "last" || len(got[1]) != maxLogLine {
		t.Fatalf("got %d lines, middle %d bytes", len(got), len(got[1]))
	}
}
