// Package telemetry samples the machine's load for the status "telemetry"
// block (#188): CPU and GPU utilisation, memory in use (#199), CPU package
// and GPU board power.
//
// One goroutine (Sampler.Run) reads every Every and keeps the newest
// reading behind a mutex; building a status only copies it, so a poll or a
// push never waits on a counter. The readers are per platform: PDH,
// GetSystemTimes, GlobalMemoryStatusEx and NVML on Windows
// (reader_windows.go), /proc, powercap
// and nvidia-smi on Linux (reader_linux.go). A figure the machine cannot
// give stays nil, which the status reports as null.
//
// Telemetry never raises an event, so it never causes a push (§3.5): the
// numbers ride along on polls and on pushes sent for other reasons.
package telemetry

import (
	"math"
	"sync"
	"time"

	"github.com/Protomothis/smartthings-pc-control/service/status"
)

// DefaultEvery is the sample interval. The driver polls every 10–30 s, so a
// reading is never older than one poll, and the counters are rates over the
// interval anyway.
const DefaultEvery = 5 * time.Second

// reader is one platform's counters. read is called from the sampler
// goroutine only; close releases what the reader opened (PDH query, NVML).
type reader interface {
	read() status.Telemetry
	close()
}

// Sampler keeps the newest reading.
type Sampler struct {
	// Enabled is telemetry.enabled, read on every tick: while it is off
	// the reader is closed and nothing is sampled.
	Enabled func() bool
	// Every is the interval (DefaultEvery when zero).
	Every time.Duration

	newReader func() reader
	// now stamps the history (time.Now when nil; tests).
	now func() time.Time

	mu   sync.Mutex
	last status.Telemetry
	// watts is whether a reading of this run had a power figure (#194,
	// status.Telemetry.WattsReadable); false again while telemetry is off.
	watts bool
	// gpu is the same for a GPU utilisation figure (GPUReadable).
	gpu bool
	// hist is the ring of the newest HistoryLen readings (#193), oldest at
	// histAt once full; emptied while telemetry is off.
	hist   []Sample
	histAt int
	r      reader // the sampler goroutine's only
}

// HistoryLen is how many readings History keeps: 15 minutes at
// DefaultEvery, for the WebUI's usage graphs (#193). About 10 KB.
const HistoryLen = 180

// Sample is one reading of the history and when it was taken.
type Sample struct {
	At time.Time
	status.Telemetry
}

// New is a sampler on this platform's counters.
func New(enabled func() bool) *Sampler {
	return &Sampler{Enabled: enabled, newReader: newPlatformReader}
}

// Latest is the newest reading, Enabled unset: the status gates it with the
// configuration it is built from (status.Telemetry.Gate).
func (s *Sampler) Latest() status.Telemetry {
	if s == nil {
		return status.Telemetry{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

// Run samples until stop closes. The first tick is immediate; rate figures
// (CPU %, GPU %, power from an energy counter) need two readings and so
// appear from the second tick on.
func (s *Sampler) Run(stop <-chan struct{}) {
	every := s.Every
	if every <= 0 {
		every = DefaultEvery
	}
	defer s.closeReader()
	s.tick()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			s.tick()
		}
	}
}

// tick takes one reading, or with telemetry off drops the reader and the
// last reading.
func (s *Sampler) tick() {
	if s.Enabled != nil && !s.Enabled() {
		s.closeReader()
		s.store(status.Telemetry{})
		return
	}
	if s.r == nil {
		s.r = s.newReader()
	}
	s.store(rounded(s.r.read()))
}

func (s *Sampler) closeReader() {
	if s.r != nil {
		s.r.close()
		s.r = nil
	}
}

func (s *Sampler) store(t status.Telemetry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Enabled != nil && !s.Enabled() {
		// Off: the graphs and the flags start over when it is on again.
		s.last, s.watts, s.gpu = t, false, false
		s.hist, s.histAt = nil, 0
		return
	}
	if t.CPUWatts != nil || t.GPUWatts != nil {
		s.watts = true
	}
	if t.GPUPercent != nil {
		s.gpu = true
	}
	t.WattsReadable, t.GPUReadable = s.watts, s.gpu
	s.last = t
	if !t.Any() {
		// Nothing readable this tick (the first rate reading): not a point.
		return
	}
	now := time.Now
	if s.now != nil {
		now = s.now
	}
	smp := Sample{At: now(), Telemetry: t}
	if len(s.hist) < HistoryLen {
		s.hist = append(s.hist, smp)
		return
	}
	s.hist[s.histAt] = smp
	s.histAt = (s.histAt + 1) % HistoryLen
}

// History is the kept readings, oldest first, taken after since (all of
// them for the zero time). The slice is the caller's.
func (s *Sampler) History(since time.Time) []Sample {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Sample, 0, len(s.hist))
	for i := range s.hist {
		smp := s.hist[(s.histAt+i)%len(s.hist)]
		if smp.At.After(since) {
			out = append(out, smp)
		}
	}
	return out
}

// rounded is t with every figure rounded to one decimal; a NaN or infinite
// figure (a counter glitch) becomes nil.
func rounded(t status.Telemetry) status.Telemetry {
	return status.Telemetry{
		CPUPercent: round1(t.CPUPercent),
		GPUPercent: round1(t.GPUPercent),
		MemPercent: round1(t.MemPercent),
		CPUWatts:   round1(t.CPUWatts),
		GPUWatts:   round1(t.GPUWatts),
	}
}

func round1(v *float64) *float64 {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
		return nil
	}
	r := math.Round(*v*10) / 10
	return &r
}

// ptr is v as a figure.
func ptr(v float64) *float64 { return &v }

// clampPercent keeps a utilisation inside 0–100: counters summed over
// processes can overshoot, and a clock step can make a delta negative.
func clampPercent(v float64) float64 { return max(0, min(100, v)) }
