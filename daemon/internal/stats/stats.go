// Package stats samples what builds are using (from the governor's cgroup), what the host
// has left, and the build port's traffic, and keeps short histories for the dashboard's
// charts: 5 minutes at 2 s, 1 hour at 30 s and 24 hours at 5 min.
package stats

import (
	"path/filepath"
	"sync"
	"time"

	"github.com/paulscode/kiln/daemon/internal/events"
	"github.com/paulscode/kiln/daemon/internal/fsutil"
	"github.com/paulscode/kiln/daemon/internal/governor"
	"github.com/paulscode/kiln/daemon/internal/host"
	"github.com/paulscode/kiln/daemon/internal/model"
)

const (
	interval  = 2 * time.Second
	fineLen   = 150 // 5 min
	mediumSec = 30
	mediumLen = 120 // 1 h
	coarseSec = 300
	coarseLen = 288 // 24 h
)

// ring is a fixed-capacity series, oldest first.
type ring struct {
	buf []model.Sample
	max int
}

func (r *ring) add(s model.Sample) {
	r.buf = append(r.buf, s)
	if len(r.buf) > r.max {
		r.buf = append([]model.Sample(nil), r.buf[len(r.buf)-r.max:]...)
	}
}

// bucket averages samples into one sample per period.
type bucket struct {
	periodSec int64
	slot      int64
	n         int64
	sum       model.Sample
	sumCPU    float64
	sumHost   float64
}

func (b *bucket) add(s model.Sample, out *ring) {
	slot := s.T / 1000 / b.periodSec
	if b.n > 0 && slot != b.slot {
		out.add(b.flush())
	}
	b.slot = slot
	b.n++
	b.sumCPU += s.CPU
	b.sumHost += s.HostCPU
	b.sum.Mem += s.Mem
	b.sum.HostMemAvail += s.HostMemAvail
	b.sum.IORead += s.IORead
	b.sum.IOWrite += s.IOWrite
	b.sum.NetIn += s.NetIn
	b.sum.NetOut += s.NetOut
	if s.ActiveSteps > b.sum.ActiveSteps {
		b.sum.ActiveSteps = s.ActiveSteps
	}
	if s.ActiveBuilds > b.sum.ActiveBuilds {
		b.sum.ActiveBuilds = s.ActiveBuilds
	}
}

func (b *bucket) flush() model.Sample {
	n := b.n
	out := model.Sample{
		T:            b.slot * b.periodSec * 1000,
		CPU:          b.sumCPU / float64(n),
		HostCPU:      b.sumHost / float64(n),
		Mem:          b.sum.Mem / n,
		HostMemAvail: b.sum.HostMemAvail / n,
		IORead:       b.sum.IORead / n,
		IOWrite:      b.sum.IOWrite / n,
		NetIn:        b.sum.NetIn / n,
		NetOut:       b.sum.NetOut / n,
		ActiveSteps:  b.sum.ActiveSteps,
		ActiveBuilds: b.sum.ActiveBuilds,
	}
	*b = bucket{periodSec: b.periodSec}
	return out
}

// Sources are the numbers the sampler reads from other packages.
type Sources struct {
	// Traffic returns cumulative bytes received from and sent to clients on the build port.
	Traffic      func() (in, out int64)
	ActiveBuilds func() int
}

type Sampler struct {
	gov  *governor.Governor
	hub  *events.Hub
	src  Sources
	path string

	mu      sync.RWMutex
	fine    ring
	medium  ring
	coarse  ring
	mb, cb  bucket
	prevCPU host.CPUTimes
	haveCPU bool
	prevIn  int64
	prevOut int64
	prevAt  time.Time
	last    model.Sample
}

type saved struct {
	Medium []model.Sample `json:"medium"`
	Coarse []model.Sample `json:"coarse"`
}

func New(dataDir string, gov *governor.Governor, hub *events.Hub, src Sources) *Sampler {
	s := &Sampler{
		gov: gov, hub: hub, src: src,
		path:   filepath.Join(dataDir, "stats.json"),
		fine:   ring{max: fineLen},
		medium: ring{max: mediumLen},
		coarse: ring{max: coarseLen},
		mb:     bucket{periodSec: mediumSec},
		cb:     bucket{periodSec: coarseSec},
	}
	var sv saved
	if _, err := fsutil.ReadJSON(s.path, &sv); err == nil {
		now := time.Now()
		for _, smp := range sv.Medium {
			if smp.T >= now.Add(-time.Hour).UnixMilli() {
				s.medium.add(smp)
			}
		}
		for _, smp := range sv.Coarse {
			if smp.T >= now.Add(-24*time.Hour).UnixMilli() {
				s.coarse.add(smp)
			}
		}
	}
	return s
}

func (s *Sampler) sample() model.Sample {
	now := time.Now()
	u := s.gov.Tick()
	_, avail := host.Memory()
	smp := model.Sample{
		T:            now.UnixMilli(),
		CPU:          u.CPUCores,
		Mem:          u.MemBytes,
		HostMemAvail: avail,
		IORead:       u.IOReadRate,
		IOWrite:      u.IOWriteRate,
		ActiveSteps:  u.Steps,
	}
	if cur, ok := host.ReadCPUTimes(); ok {
		if s.haveCPU {
			smp.HostCPU = host.Usage(s.prevCPU, cur)
		}
		s.prevCPU, s.haveCPU = cur, true
	}
	if s.src.Traffic != nil {
		in, out := s.src.Traffic()
		if !s.prevAt.IsZero() {
			if dt := now.Sub(s.prevAt).Seconds(); dt > 0 {
				smp.NetIn = int64(float64(in-s.prevIn) / dt)
				smp.NetOut = int64(float64(out-s.prevOut) / dt)
			}
		}
		s.prevIn, s.prevOut = in, out
	}
	s.prevAt = now
	if s.src.ActiveBuilds != nil {
		smp.ActiveBuilds = s.src.ActiveBuilds()
	}
	return smp
}

// Last returns the most recent sample.
func (s *Sampler) Last() model.Sample {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.last
}

// ActiveSteps is the number of build steps executing as of the last sample.
func (s *Sampler) ActiveSteps() int { return s.Last().ActiveSteps }

// Series returns the stored samples for a range: "5m", "1h" or "24h".
func (s *Sampler) Series(rng string) model.SampleSeries {
	s.mu.RLock()
	defer s.mu.RUnlock()
	switch rng {
	case "1h":
		return model.SampleSeries{StepSec: mediumSec, Samples: append([]model.Sample{}, s.medium.buf...)}
	case "24h":
		return model.SampleSeries{StepSec: coarseSec, Samples: append([]model.Sample{}, s.coarse.buf...)}
	}
	return model.SampleSeries{StepSec: int(interval / time.Second), Samples: append([]model.Sample{}, s.fine.buf...)}
}

// Save writes the day-long series to disk.
func (s *Sampler) Save() { s.save() }

func (s *Sampler) save() {
	s.mu.RLock()
	sv := saved{Medium: append([]model.Sample(nil), s.medium.buf...), Coarse: append([]model.Sample(nil), s.coarse.buf...)}
	s.mu.RUnlock()
	_ = fsutil.WriteJSON(s.path, sv, 0o600)
}

// Run samples until stop is closed. onTick runs after every sample (the wiring uses it to
// publish limits and to sweep stale cgroups).
func (s *Sampler) Run(stop <-chan struct{}, onTick func(n int, smp model.Sample)) {
	t := time.NewTicker(interval)
	defer t.Stop()
	n := 0
	for {
		select {
		case <-stop:
			s.save()
			return
		case <-t.C:
			smp := s.sample()
			s.mu.Lock()
			s.last = smp
			s.fine.add(smp)
			s.mb.add(smp, &s.medium)
			s.cb.add(smp, &s.coarse)
			s.mu.Unlock()
			s.hub.Publish("sample", smp)
			n++
			if onTick != nil {
				onTick(n, smp)
			}
			if n%150 == 0 {
				s.save()
			}
		}
	}
}
