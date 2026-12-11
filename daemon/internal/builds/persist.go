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
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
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
		}
		s.builds[d.ID] = b
	}
}

// saveLocked writes a build's record. Call with the lock held.
func (s *Store) saveLocked(b *build) {
	d := s.detailLocked(b)
	d.Cancelable = false
	_ = fsutil.WriteJSON(s.recordPath(d.ID), d, 0o600)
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
			continue
		}
		if b.logsLoaded && time.Since(b.logsUsed) > 10*time.Minute {
			b.logs, b.logsLoaded = nil, false
		}
	}
	s.mu.Unlock()
	sort.Strings(remove)
	for _, id := range remove {
		s.removeFiles(id)
		s.hub.Publish("build.removed", map[string]string{"id": id})
	}
}

// Run does periodic maintenance until stop is closed.
func (s *Store) Run(stop <-chan struct{}) {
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
