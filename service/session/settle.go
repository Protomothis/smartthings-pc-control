package session

import (
	"sync"
	"time"
)

// TargetSettle is how long a new choice must keep winning FindUser before
// the target moves to it (System's Settler).
const TargetSettle = 20 * time.Second

// Settler keeps FindUser's choice steady (#183). The choice follows the
// lock state, so a session that keeps connecting and dropping — seen live
// with a local RDP tool reconnecting every 16 seconds next to a locked
// console — moved the target back and forth every few seconds: each move
// cleared the samples, read the new session again and pushed a
// session.locked or session.unlocked event to the hub.
//
// With a Settler the target moves only once the new choice has won every
// lookup for After. A session that drops out sooner leaves the target
// where it was. A target whose user is gone (logged off: no token) is
// replaced at once.
type Settler struct {
	After time.Duration
	now   func() time.Time

	mu        sync.Mutex
	stable    uint32 // the target the lookups return
	known     bool   // stable is set
	cand      uint32 // the other choice the last lookups made
	candSince time.Time
	candKnown bool
}

// NewSettler is a Settler with the given delay on the wall clock.
func NewSettler(after time.Duration) *Settler {
	return &Settler{After: after, now: time.Now}
}

// hold reports, for the session the lookup picked, whether the target
// stays on another one: keep is that session and ok is true. Otherwise
// pick is (now) the target.
func (s *Settler) hold(pick uint32) (keep uint32, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.known || pick == s.stable {
		s.stable, s.known, s.candKnown = pick, true, false
		return 0, false
	}
	now := s.now()
	if !s.candKnown || s.cand != pick {
		s.cand, s.candSince, s.candKnown = pick, now, true
	}
	if now.Sub(s.candSince) >= s.After {
		s.stable, s.candKnown = pick, false
		return 0, false
	}
	return s.stable, true
}

// adopt makes id the target at once (the held one lost its user).
func (s *Settler) adopt(id uint32) {
	s.mu.Lock()
	s.stable, s.known, s.candKnown = id, true, false
	s.mu.Unlock()
}

// forget drops the target: nobody is logged in.
func (s *Settler) forget() {
	s.mu.Lock()
	s.known, s.candKnown = false, false
	s.mu.Unlock()
}
