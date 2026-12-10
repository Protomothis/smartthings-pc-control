// Package health samples what a long-running process holds — goroutines,
// OS threads, kernel handles — so a leak shows up in the log long before
// the PC slows down. A report (2026-11) described the app and Explorer
// using most of the CPU after days of uptime; these lines are what would
// tell a pile-up apart from something outside the app.
package health

import (
	"fmt"
	"runtime"
	"time"
)

// Sample is one reading of this process.
type Sample struct {
	Goroutines int
	Threads    int // OS threads alive in this process; 0 when unknown
	Handles    int // kernel handles (open descriptors on Linux); 0 when unknown
}

// Read samples this process.
func Read() Sample {
	return Sample{Goroutines: runtime.NumGoroutine(), Threads: liveThreads(), Handles: handleCount()}
}

func (s Sample) String() string {
	return fmt.Sprintf("goroutines=%d threads=%d handles=%d", s.Goroutines, s.Threads, s.Handles)
}

// Limits is when a sample is worth a log line.
type Limits struct{ Goroutines, Threads, Handles int }

// Over reports whether s passes any of l.
func (s Sample) Over(l Limits) bool {
	return s.Goroutines > l.Goroutines || s.Threads > l.Threads || s.Handles > l.Handles
}

// Watch logs a sample every checkEvery while one is over l, and one every
// baselineEvery anyway (and the first at the start), until stop closes.
// The baseline lines are what a later "over" line is compared with.
func Watch(stop <-chan struct{}, l Limits, logf func(format string, args ...any)) {
	watch(stop, l, logf, checkEvery, baselineEvery)
}

const (
	checkEvery    = 10 * time.Minute
	baselineEvery = 6 * time.Hour
)

// The cpu= figure of each line is the CPU used since the previous check
// (since the start on the first line), so a baseline line says how busy
// the process was in the last 10 minutes rather than on average since it
// started days ago.
func watch(stop <-chan struct{}, l Limits, logf func(string, ...any), check, baseline time.Duration) {
	cpu := newCPUMeter()
	logf("health: %v %s", Read(), formatCPU(cpu.next()))
	t := time.NewTicker(check)
	defer t.Stop()
	last := time.Now()
	for {
		select {
		case <-stop:
			return
		case now := <-t.C:
			s, c := Read(), formatCPU(cpu.next())
			switch {
			case s.Over(l):
				logf("health: %v %s — above the usual (goroutines %d, threads %d, handles %d)", s, c, l.Goroutines, l.Threads, l.Handles)
				last = now
			case now.Sub(last) >= baseline:
				logf("health: %v %s", s, c)
				last = now
			}
		}
	}
}
