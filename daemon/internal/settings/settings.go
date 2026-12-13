// Package settings owns the user-facing configuration (settings.json) and the small piece
// of persistent runtime state (state.json: the node id and whether the owner paused builds).
package settings

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/paulscode/kiln/daemon/internal/fsutil"
	"github.com/paulscode/kiln/daemon/internal/host"
	"github.com/paulscode/kiln/daemon/internal/model"
)

const (
	KiB = int64(1) << 10
	MiB = int64(1) << 20
	GiB = int64(1) << 30
)

// State is runtime state that must survive a restart but is not a user setting.
type State struct {
	NodeID string `json:"nodeId"`
	// Paused is true while the owner has paused the node; it is honoured again after a restart.
	Paused bool `json:"paused"`
	// PauseFreeze records whether that pause also froze running builds.
	PauseFreeze bool `json:"pauseFreeze"`
}

type Store struct {
	mu        sync.RWMutex
	path      string
	statePath string
	cur       model.Settings
	state     State
	subs      []func(old, cur model.Settings)
}

func clamp(v, lo, hi int64) int64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Defaults derives first-run settings from the machine: how much disk the cache may take,
// how much memory to leave for the rest of the server, and so on.
func Defaults(nodeName, cacheDir string) model.Settings {
	memTotal, _ := host.Memory()
	diskTotal, _, _, _ := host.Disk(cacheDir)
	if diskTotal <= 0 {
		diskTotal = 100 * GiB
	}
	maxUsed := clamp(diskTotal/5, 20*GiB, 200*GiB)
	if maxUsed > diskTotal/2 {
		maxUsed = diskTotal / 2
	}
	minFree := clamp(diskTotal/10, 10*GiB, 100*GiB)
	if minFree > diskTotal/4 {
		minFree = diskTotal / 4
	}
	reserved := clamp(maxUsed/4, 1*GiB, 10*GiB)
	guard := clamp(diskTotal*3/100, 5*GiB, 25*GiB)
	if guard > diskTotal/8 {
		guard = diskTotal / 8
	}
	// Only a safety margin for the OS and StartOS itself. Builds and other services (an LLM,
	// say) take turns with the rest: in automatic mode builds may use whatever is free at the
	// moment and give way as soon as something else needs it, so nothing is set aside while
	// either one is idle.
	reserve := clamp(memTotal/32, 1*GiB, 4*GiB)
	if memTotal > 0 && reserve > memTotal/2 {
		reserve = memTotal / 2
	}
	return model.Settings{
		NodeName: CleanNodeName(nodeName),
		Limits: model.LimitSettings{
			CPUPercent:         75,
			MemoryMode:         model.MemoryAuto,
			MemoryBytes:        0,
			MemoryReserveBytes: reserve,
			MaxParallelism:     0,
		},
		GC: model.GcPolicy{
			Enabled:           true,
			MaxUsedBytes:      maxUsed,
			MinFreeBytes:      minFree,
			ReservedBytes:     reserved,
			KeepDurationHours: 24 * 30,
		},
		DiskGuard: model.DiskGuardSettings{Enabled: true, MinFreeBytes: guard},
		Network:   model.NetworkSettings{Mode: model.NetIsolated},
		History: model.HistorySettings{
			MaxBuilds:           500,
			MaxAgeDays:          90,
			MaxLogBytesPerBuild: 8 * MiB,
		},
		ClientCertDays: 365,
		Notifications:  []model.NotifyTarget{},
	}
}

// CleanNodeName turns a hostname into a display/node name: no domain suffix, safe characters.
func CleanNodeName(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, ".local")
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.', r == ' ':
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if len(out) > 48 {
		out = out[:48]
	}
	if out == "" {
		out = "kiln"
	}
	return out
}

func randID(n int) string {
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	for i := range buf {
		buf[i] = alphabet[int(buf[i])%len(alphabet)]
	}
	return string(buf)
}

// Open loads settings.json and state.json from dataDir, creating them with defaults.
func Open(dataDir, cacheDir, nodeName string) (*Store, error) {
	s := &Store{
		path:      filepath.Join(dataDir, "settings.json"),
		statePath: filepath.Join(dataDir, "state.json"),
	}
	s.cur = Defaults(nodeName, cacheDir)
	found, err := fsutil.ReadJSON(s.path, &s.cur)
	if err == nil {
		err = validate(&s.cur)
	}
	if err != nil {
		// Settings that cannot be used must not stop the node. Start from defaults, but keep
		// the file exactly as it was, so nothing the owner set (secrets included) is lost.
		if raw, rerr := os.ReadFile(s.path); rerr == nil {
			_ = fsutil.WriteFileAtomic(s.path+".invalid", raw, 0o600)
		}
		log.Printf("settings.json could not be used (%v); starting from defaults, the old file is kept as settings.json.invalid", err)
		s.cur = Defaults(nodeName, cacheDir)
		found = false
	}
	if !found {
		if err := fsutil.WriteJSON(s.path, s.cur, 0o600); err != nil {
			return nil, err
		}
	}
	if _, err := fsutil.ReadJSON(s.statePath, &s.state); err != nil {
		s.state = State{}
	}
	if s.state.NodeID == "" {
		s.state.NodeID = randID(6)
		if err := fsutil.WriteJSON(s.statePath, s.state, 0o600); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Get returns a copy of the current settings.
func (s *Store) Get() model.Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return clone(s.cur)
}

// Public returns the settings with write-only secrets removed, for the API.
func (s *Store) Public() model.Settings { return Redact(s.Get()) }

// Redact blanks write-only secrets and sets the has* flags instead.
func Redact(in model.Settings) model.Settings {
	out := clone(in)
	for i := range out.Notifications {
		t := &out.Notifications[i]
		t.HasSecret, t.HasToken = t.Secret != "", t.Token != ""
		t.Secret, t.Token = "", ""
	}
	return out
}

func clone(in model.Settings) model.Settings {
	out := in
	out.Notifications = make([]model.NotifyTarget, len(in.Notifications))
	for i, t := range in.Notifications {
		t.Events = append([]string(nil), t.Events...)
		out.Notifications[i] = t
	}
	return out
}

// State returns the persisted runtime state.
func (s *Store) State() State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

// SetPaused records the owner's pause so it survives a restart.
func (s *Store) SetPaused(paused, freeze bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Paused, s.state.PauseFreeze = paused, paused && freeze
	return fsutil.WriteJSON(s.statePath, s.state, 0o600)
}

// OnChange registers fn to run after every successful update, with the old and new values.
func (s *Store) OnChange(fn func(old, cur model.Settings)) {
	s.mu.Lock()
	s.subs = append(s.subs, fn)
	s.mu.Unlock()
}

// Update overlays a deep-partial JSON document on the current settings, validates and saves.
func (s *Store) Update(partial []byte) (old, cur model.Settings, err error) {
	s.mu.Lock()
	old = clone(s.cur)
	next := clone(s.cur)
	prevTargets := map[string]model.NotifyTarget{}
	for _, t := range old.Notifications {
		prevTargets[t.ID] = t
	}
	// A list in the request replaces the stored one. Decoding into the existing slice would
	// leave fields the request omits (write-only secrets) from whichever target used to sit
	// at that position, handing one target's secret to another.
	var keys map[string]json.RawMessage
	if json.Unmarshal(partial, &keys) == nil {
		if _, ok := keys["notifications"]; ok {
			next.Notifications = nil
		}
	}
	if err = json.Unmarshal(partial, &next); err != nil {
		s.mu.Unlock()
		return old, old, fmt.Errorf("invalid settings: %w", err)
	}
	// Secrets are write-only: an omitted secret on an existing target means "unchanged".
	for i := range next.Notifications {
		t := &next.Notifications[i]
		if t.ID == "" {
			t.ID = randID(8)
		}
		// A stored secret is kept only for the address it was saved for.
		if prev, ok := prevTargets[t.ID]; ok && strings.TrimSpace(t.URL) == prev.URL {
			if t.Secret == "" && t.HasSecret {
				t.Secret = prev.Secret
			}
			if t.Token == "" && t.HasToken {
				t.Token = prev.Token
			}
		}
		t.HasSecret, t.HasToken = false, false
	}
	if err = validate(&next); err != nil {
		s.mu.Unlock()
		return old, old, err
	}
	if err = fsutil.WriteJSON(s.path, next, 0o600); err != nil {
		s.mu.Unlock()
		return old, old, err
	}
	s.cur = next
	subs := append([]func(old, cur model.Settings){}, s.subs...)
	s.mu.Unlock()
	cur = clone(next)
	for _, fn := range subs {
		fn(old, cur)
	}
	return old, cur, nil
}

var validEvents = map[string]bool{
	"build.failed": true, "build.succeeded": true, "build.slow": true, "guard": true, "cert.expiring": true,
}

func validate(s *model.Settings) error {
	s.NodeName = CleanNodeName(s.NodeName)
	l := &s.Limits
	if l.CPUPercent < 5 || l.CPUPercent > 100 {
		return errors.New("CPU share must be between 5 and 100 percent")
	}
	switch l.MemoryMode {
	case model.MemoryAuto, model.MemoryFixed, model.MemoryUnlimited:
	default:
		return errors.New("memory mode must be auto, fixed or unlimited")
	}
	if l.MemoryBytes < 0 || l.MemoryReserveBytes < 0 {
		return errors.New("memory sizes cannot be negative")
	}
	if l.MemoryMode == model.MemoryFixed && l.MemoryBytes < 256*MiB {
		return errors.New("a fixed memory cap must be at least 256 MiB")
	}
	if l.MaxParallelism < 0 || l.MaxParallelism > 256 {
		return errors.New("parallel steps must be between 0 and 256")
	}
	g := &s.GC
	// The dashboard works in decimal gigabytes.
	if g.MaxUsedBytes < 1_000_000_000 {
		return errors.New("the cache limit must be at least 1 GB")
	}
	if g.MinFreeBytes < 0 || g.ReservedBytes < 0 {
		return errors.New("cache sizes cannot be negative")
	}
	if g.ReservedBytes > g.MaxUsedBytes {
		g.ReservedBytes = g.MaxUsedBytes
	}
	if g.KeepDurationHours < 1 || g.KeepDurationHours > 24*365*5 {
		return errors.New("keep duration must be between 1 hour and 5 years")
	}
	if s.DiskGuard.MinFreeBytes < 0 {
		return errors.New("the disk guard threshold cannot be negative")
	}
	switch s.Network.Mode {
	case model.NetIsolated, model.NetLAN, model.NetHost:
	default:
		return errors.New("network mode must be isolated, lan or host")
	}
	h := &s.History
	if h.MaxBuilds < 10 || h.MaxBuilds > 20000 {
		return errors.New("history must keep between 10 and 20000 builds")
	}
	if h.MaxAgeDays < 1 || h.MaxAgeDays > 3650 {
		return errors.New("history age must be between 1 and 3650 days")
	}
	if h.MaxLogBytesPerBuild < 64*KiB || h.MaxLogBytesPerBuild > 256*MiB {
		return errors.New("captured output per build must be between 64 KiB and 256 MiB")
	}
	if s.ClientCertDays < 1 || s.ClientCertDays > 3650 {
		return errors.New("certificate lifetime must be between 1 and 3650 days")
	}
	if len(s.Notifications) > 20 {
		return errors.New("at most 20 notification targets")
	}
	if s.Notifications == nil {
		s.Notifications = []model.NotifyTarget{}
	}
	for i := range s.Notifications {
		t := &s.Notifications[i]
		t.Name = strings.TrimSpace(t.Name)
		if t.Name == "" {
			t.Name = t.Type
		}
		if t.Type != "ntfy" && t.Type != "webhook" {
			return errors.New("a notification target must be ntfy or webhook")
		}
		u, err := url.Parse(strings.TrimSpace(t.URL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("notification target %q needs an http(s) URL", t.Name)
		}
		t.URL = u.String()
		if t.MinDurationSec < 0 {
			t.MinDurationSec = 0
		}
		if t.Events == nil {
			t.Events = []string{}
		}
		for _, e := range t.Events {
			if !validEvents[e] {
				return fmt.Errorf("unknown notification event %q", e)
			}
		}
	}
	return nil
}
