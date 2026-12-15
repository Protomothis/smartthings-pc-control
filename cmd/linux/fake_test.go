package main

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/linuxsys"
)

// fakePlatform is a machine for the tests: the power calls land on a
// channel, nothing touches the system.
type fakePlatform struct {
	canSuspend, canHibernate bool
	ifaces                   []linuxsys.NetInterface
	addrs                    map[string][]string
	jobs                     string
	// journal is what Journal prints; journalLines the last call's line count.
	journal      string
	journalErr   error
	journalLines int

	mu       sync.Mutex
	ran      chan string
	notified []string

	// session is the graphical session GraphicalSession reports (nil: a
	// server); holds are the idle inhibitors taken; holdErr refuses one.
	session  *linuxsys.Session
	holds    []*fakeInhibition
	holdErr  error
	lockErr  error
	sessions int // GraphicalSession calls
}

func (f *fakePlatform) setSession(s *linuxsys.Session) {
	f.mu.Lock()
	f.session = s
	f.mu.Unlock()
}

func (f *fakePlatform) GraphicalSession(context.Context) (linuxsys.Session, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sessions++
	if f.session == nil {
		return linuxsys.Session{}, false, nil
	}
	return *f.session, true, nil
}

func (f *fakePlatform) LockSessions(context.Context) error {
	f.ran <- "lock"
	return f.lockErr
}

func (f *fakePlatform) HoldIdle() (inhibition, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.holdErr != nil {
		return nil, f.holdErr
	}
	h := &fakeInhibition{done: make(chan struct{})}
	f.holds = append(f.holds, h)
	return h, nil
}

// fakeInhibition is a held idle inhibitor; end makes it die on its own.
type fakeInhibition struct {
	once     sync.Once
	done     chan struct{}
	released bool
}

func (h *fakeInhibition) Release() error {
	h.released = true
	h.once.Do(func() { close(h.done) })
	return nil
}
func (h *fakeInhibition) end()                  { h.once.Do(func() { close(h.done) }) }
func (h *fakeInhibition) Done() <-chan struct{} { return h.done }
func (h *fakeInhibition) Err() error            { return errors.New("killed") }

// desktopSession is a local Wayland session.
func desktopSession() *linuxsys.Session {
	return &linuxsys.Session{ID: "2", User: "alice", Type: "wayland", Class: "user", Seat: "seat0", Active: true}
}

func newFakePlatform() *fakePlatform {
	return &fakePlatform{canHibernate: true, ran: make(chan string, 8), addrs: map[string][]string{}}
}

func (f *fakePlatform) MachineID() (string, error) {
	return "6c3f0e7a-0000-4000-8000-000000000001", nil
}
func (f *fakePlatform) Host() (linuxsys.HostInfo, error) {
	return linuxsys.HostInfo{Hostname: "pve", OSName: "Debian", Boot: time.Now().Add(-time.Hour)}, nil
}
func (f *fakePlatform) Interfaces(context.Context) ([]linuxsys.NetInterface, error) {
	return f.ifaces, nil
}
func (f *fakePlatform) Addrs(name string) []string           { return f.addrs[name] }
func (f *fakePlatform) Power() powerControl                  { return fakePower{f} }
func (f *fakePlatform) Jobs(context.Context) ([]byte, error) { return []byte(f.jobs), nil }
func (f *fakePlatform) Journal(_ context.Context, lines int) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.journalLines = lines
	return []byte(f.journal), f.journalErr
}
func (f *fakePlatform) NotifyReady() error          { f.note("READY=1"); return nil }
func (f *fakePlatform) NotifyStopping() error       { f.note("STOPPING=1"); return nil }
func (f *fakePlatform) NotifyStatus(s string) error { f.note("STATUS=" + s); return nil }

func (f *fakePlatform) note(s string) {
	f.mu.Lock()
	f.notified = append(f.notified, s)
	f.mu.Unlock()
}

func (f *fakePlatform) notes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.notified...)
}

type fakePower struct{ f *fakePlatform }

func (p fakePower) PowerOff(context.Context) error { p.f.ran <- "poweroff"; return nil }
func (p fakePower) Reboot(context.Context) error   { p.f.ran <- "reboot"; return nil }
func (p fakePower) Suspend(context.Context) error  { p.f.ran <- "suspend"; return nil }
func (p fakePower) Hibernate(context.Context) error {
	p.f.ran <- "hibernate"
	return errors.New("no swap")
}
func (p fakePower) CanSuspend(context.Context) (bool, error) {
	return p.f.canSuspend, nil
}
func (p fakePower) CanHibernate(context.Context) (bool, error) {
	return p.f.canHibernate, nil
}
