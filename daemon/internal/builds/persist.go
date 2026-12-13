package builds

import (
	"bufio"
	"compress/gzip"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	controlapi "github.com/moby/buildkit/api/services/control"

	"github.com/paulscode/kiln/daemon/internal/fsutil"
	"github.com/paulscode/kiln/daemon/internal/model"
)

var errRunning = errors.New("the build is still running")

// ErrRunning is returned when a record cannot be deleted because its build is running.
var ErrRunning = errRunning

// fileName maps a build ref to a safe file stem. Refs are short alphanumeric ids; anything
// else is hex-encoded so a hostile ref cannot escape the history directory.
func fileName(id string) string {
	ok := id != "" && len(id) <= 96
	for _, c := range id {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			ok = false
			break
		}
	}
	if ok {
		return id
	}
	return "x" + hex.EncodeToString([]byte(id))
}

func (s *Store) recordPath(id string) string { return filepath.Join(s.dir, fileName(id)+".json") }
func (s *Store) logPath(id string) string    { return filepath.Join(s.dir, fileName(id)+".log.gz") }

func (s *Store) loadIndex() {
	_ = os.MkdirAll(s.dir, 0o700)
	s.loadRemoved()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		var d model.BuildDetail
		if _, err := fsutil.ReadJSON(filepath.Join(s.dir, e.Name()), &d); err != nil || d.ID == "" {
			continue
		}
		b := &build{d: d, steps: map[string]*model.BuildStep{}}
		for i := range d.StepList {
			st := d.StepList[i]
			b.steps[st.ID] = &st
		}
		b.d.StepList = nil
		// A record still marked running was interrupted by a restart of the whole service.
		if b.d.Status == model.BuildRunning {
			b.d.Status = model.BuildCanceled
			if b.d.Error == "" {
				b.d.Error = "Interrupted: the service restarted while this build was running"
			}
			now := time.Now().UTC()
			b.d.CompletedAt = &now
			b.d.DurationMs = now.Sub(b.d.StartedAt).Milliseconds()
			s.builds[d.ID] = b
			// Saved now, so the next restart does not move its end again.
			s.saveLocked(b)
			s.FlushRecords()
			continue
		}
		s.builds[d.ID] = b
	}
	// Leftovers from a crash: output whose record is gone, and half-written files.
	for _, e := range entries {
		name := e.Name()
		switch {
		case strings.HasSuffix(name, ".tmp") || strings.Contains(name, ".tmp-"):
			_ = os.Remove(filepath.Join(s.dir, name))
		case strings.HasSuffix(name, ".log.gz"):
			id := strings.TrimSuffix(name, ".log.gz")
			if _, err := os.Stat(filepath.Join(s.dir, id+".json")); err != nil {
				_ = os.Remove(filepath.Join(s.dir, name))
			}
		}
	}
}

// saveLocked writes a build's record. Call with the lock held.
// saveLocked queues a build's record for writing. Call with the lock held: the record is
// encoded now, and written to disk by the writer goroutine, so no fsync happens under the
// lock (the build port's byte stream waits on it to attribute builds).
func (s *Store) saveLocked(b *build) {
	d := s.detailLocked(b)
	d.Cancelable = false
	data, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return
	}
	s.pendingMu.Lock()
	if s.pending == nil {
		s.pending = map[string][]byte{}
	}
	// Only the newest version of a record matters; a queued older one is replaced.
	s.pending[d.ID] = append(data, '\n')
	s.pendingMu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// FlushRecords writes every queued record now.
func (s *Store) FlushRecords() {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.pendingMu.Lock()
	batch := s.pending
	s.pending = nil
	s.pendingMu.Unlock()
	for id, data := range batch {
		// A record deleted while queued stays deleted.
		s.mu.RLock()
		_, kept := s.builds[id]
		s.mu.RUnlock()
		if kept {
			_ = fsutil.WriteFileAtomic(s.recordPath(id), data, 0o600)
		}
	}
}

// writeRecords is the writer goroutine; it stops, after a last flush, when stop closes.
func (s *Store) writeRecords(stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			s.FlushRecords()
			return
		case <-s.wake:
			s.FlushRecords()
		}
	}
}

func (s *Store) writeLogs(id string, logs []model.LogChunk) {
	if len(logs) == 0 {
		return
	}
	path := s.logPath(id)
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return
	}
	zw := gzip.NewWriter(f)
	bw := bufio.NewWriter(zw)
	enc := json.NewEncoder(bw)
	for i := range logs {
		if err := enc.Encode(&logs[i]); err != nil {
			break
		}
	}
	_ = bw.Flush()
	_ = zw.Close()
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return
	}
	_ = os.Rename(tmp, path)
}

func (s *Store) readLogs(id string) []model.LogChunk {
	f, err := os.Open(s.logPath(id))
	if err != nil {
		return nil
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil
	}
	defer zr.Close()
	var out []model.LogChunk
	dec := json.NewDecoder(bufio.NewReader(zr))
	for {
		var c model.LogChunk
		if err := dec.Decode(&c); err != nil {
			break
		}
		out = append(out, c)
	}
	return out
}

func (s *Store) removeFiles(id string) {
	_ = os.Remove(s.recordPath(id))
	_ = os.Remove(s.logPath(id))
}

// Footprint reports how much disk the build records use.
func (s *Store) Footprint() model.HistoryFootprint {
	return model.HistoryFootprint{Builds: s.Count(), Bytes: fsutil.DirSize(s.dir)}
}

// Maintain applies the retention settings and drops cached logs nobody is reading.
func (s *Store) Maintain() {
	h := s.settings.Get().History
	cutoff := time.Now().AddDate(0, 0, -h.MaxAgeDays)
	var remove []string
	s.mu.Lock()
	sorted := s.sortedLocked()
	kept := 0
	for _, b := range sorted {
		if b.running {
			continue
		}
		kept++
		if kept > h.MaxBuilds || b.d.StartedAt.Before(cutoff) {
			remove = append(remove, b.d.ID)
			delete(s.builds, b.d.ID)
			s.removed[b.d.ID] = time.Now()
			continue
		}
		if b.logsLoaded && time.Since(b.logsUsed) > 10*time.Minute {
			b.logs, b.logsLoaded = nil, false
		}
	}
	for ref, at := range s.removed {
		// BuildKit keeps its own history for a week; after that nothing can bring it back.
		if time.Since(at) > 8*24*time.Hour {
			delete(s.removed, ref)
		}
	}
	s.saveRemovedLocked()
	forget := s.Forget
	s.mu.Unlock()
	sort.Strings(remove)
	for _, id := range remove {
		s.removeFiles(id)
		if forget != nil {
			forget(id)
		}
		s.hub.Publish("build.removed", map[string]string{"id": id})
	}
}

// Run does periodic maintenance until stop is closed.
func (s *Store) Run(stop <-chan struct{}) {
	go s.writeRecords(stop)
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	s.Maintain()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			s.Maintain()
		}
	}
}

func (s *Store) removedPath() string { return filepath.Join(s.dir, ".removed.json") }

func (s *Store) loadRemoved() {
	var m map[string]time.Time
	if _, err := fsutil.ReadJSON(s.removedPath(), &m); err == nil && m != nil {
		s.removed = m
	}
}

// saveRemovedLocked persists the removed refs. Call with the lock held.
func (s *Store) saveRemovedLocked() {
	_ = fsutil.WriteJSON(s.removedPath(), s.removed, 0o600)
}

// skipImportLocked decides whether a build BuildKit reports, but Kiln has no record of,
// stays out: one deleted or expired here, or one that retention would remove at once.
func (s *Store) skipImportLocked(rec *controlapi.BuildHistoryRecord) bool {
	if _, gone := s.removed[rec.Ref]; gone {
		return true
	}
	if rec.CreatedAt != nil {
		h := s.settings.Get().History
		if rec.CreatedAt.AsTime().Before(time.Now().AddDate(0, 0, -h.MaxAgeDays)) {
			return true
		}
	}
	return false
}
