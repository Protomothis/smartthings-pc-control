package main

// Keep-awake on a Linux desktop (#185, idea from #187): the same wire
// semantics as the Windows client (#111, media-notify.md §12) — awake
// value = minutes (0 until turned off), awakeoff, the status awake block
// and the awake.changed push — held as a logind idle inhibitor
// (systemd-inhibit, linuxsys.IdleInhibitor). Only the idle timer is held
// off; an explicit poweroff, reboot or suspend still happens.
//
// Like Windows the state is not persisted: a daemon restart lets the
// machine sleep again. It also ends when the graphical session goes
// (desktop.onGone), so the status never claims awake on a host that no
// longer lists the feature.

import (
	"fmt"
	"sync"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/internal/logx"
	"github.com/Protomothis/smartthings-pc-control/service/power"
	"github.com/Protomothis/smartthings-pc-control/service/status"
)

// awakeCheckEvery is the wall-clock check (as power.AwakeCheckEvery on
// Windows): the timer runs on the monotonic clock, which stops while the
// machine sleeps; it also notices a session that went away.
const awakeCheckEvery = 30 * time.Second

// awakeCtl is the keep-awake state machine. available says whether there
// is a graphical session to keep awake; hold takes the inhibitor.
type awakeCtl struct {
	available func() bool
	hold      func() (inhibition, error)
	now       func() time.Time
	afterFunc func(time.Duration, func()) func() bool
	onChange  func(status.AwakeView)

	mu        sync.Mutex
	on        bool
	until     time.Time // zero: until turned off
	seq       uint64    // the current period; older timers do nothing
	stopTimer func() bool
	held      inhibition
}

func newAwakeCtl(available func() bool, hold func() (inhibition, error), onChange func(status.AwakeView)) *awakeCtl {
	return &awakeCtl{
		available: available,
		hold:      hold,
		now:       time.Now,
		afterFunc: func(d time.Duration, f func()) func() bool { return time.AfterFunc(d, f).Stop },
		onChange:  onChange,
	}
}

// Now is the controller's clock (tgcontrol shows "until" against it).
func (c *awakeCtl) Now() time.Time { return c.now() }

// View is the current state, ending a period already over so a status
// read never reports a stale "on".
func (c *awakeCtl) View() status.AwakeView {
	c.mu.Lock()
	if c.dueLocked() {
		c.expireLocked("period ended")
		return status.AwakeView{}
	}
	v := c.viewLocked()
	c.mu.Unlock()
	return v
}

// TurnOn keeps the machine awake for minutes (0: until turned off); while
// on it starts a new period from now. Without a graphical session it is
// the "not supported on this PC" error (Telegram, the WebUI; /st/v1 says
// 501 before it gets here).
func (c *awakeCtl) TurnOn(minutes int) (status.AwakeView, error) {
	if !config.ValidAwakeMinutes(minutes) {
		return status.AwakeView{}, fmt.Errorf("minutes must be between 0 and %d", config.AwakeMaxMinutes)
	}
	if !c.available() {
		return c.View(), errUnsupported
	}
	c.mu.Lock()
	if c.held == nil {
		h, err := c.hold()
		if err != nil {
			v := c.viewLocked()
			c.mu.Unlock()
			return v, fmt.Errorf("idle inhibitor: %w", err)
		}
		c.held = h
		go c.watch(h)
	}
	c.stopTimerLocked()
	c.seq++
	c.on = true
	c.until = time.Time{}
	if minutes > 0 {
		d := time.Duration(minutes) * time.Minute
		c.until = c.now().Add(d)
		seq := c.seq
		c.stopTimer = c.afterFunc(d, func() { c.expire(seq) })
	}
	v := c.viewLocked()
	c.mu.Unlock()
	if minutes == 0 {
		logx.Printf("Keep-awake: on until turned off")
	} else {
		logx.Printf("Keep-awake: on for %s (until %s)", power.FormatDelay(time.Duration(minutes)*time.Minute), v.Until.Format("15:04"))
	}
	c.changed(v)
	return v, nil
}

// TurnOff lets the machine sleep again; wasOn is false when it already
// could. Allowed without a session, so an "on" can always be ended.
func (c *awakeCtl) TurnOff() (v status.AwakeView, wasOn bool, err error) {
	c.mu.Lock()
	wasOn = c.on
	err = c.offLocked()
	v = c.viewLocked()
	c.mu.Unlock()
	if wasOn {
		logx.Printf("Keep-awake: off")
		c.changed(v)
	}
	return v, wasOn, err
}

// Tick is the periodic check: a period past its wall-clock end goes off.
func (c *awakeCtl) Tick() { c.View() }

// Shutdown releases the inhibitor as the daemon stops. No event: the hub
// has just been told power.stopping.
func (c *awakeCtl) Shutdown() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.offLocked(); err != nil {
		logx.Printf("Keep-awake: releasing the idle inhibitor at stop failed: %v", err)
	}
}

// sessionGone ends keep-awake with the graphical session (desktop.onGone).
func (c *awakeCtl) sessionGone() {
	c.mu.Lock()
	if !c.on {
		c.mu.Unlock()
		return
	}
	c.expireLocked("graphical session gone")
}

// watch notices the inhibitor ending on its own (systemd-inhibit killed,
// logind restarted): the state goes off rather than claiming a lock
// nobody holds.
func (c *awakeCtl) watch(h inhibition) {
	<-h.Done()
	c.mu.Lock()
	if c.held != h {
		c.mu.Unlock() // released on purpose
		return
	}
	c.held = nil
	if !c.on {
		c.mu.Unlock()
		return
	}
	logx.Printf("Keep-awake: idle inhibitor ended on its own (%v)", h.Err())
	c.expireLocked("inhibitor ended")
}

func (c *awakeCtl) expire(seq uint64) {
	c.mu.Lock()
	if !c.on || c.seq != seq {
		c.mu.Unlock()
		return
	}
	if left := c.until.Sub(c.now()); left > 0 {
		// The monotonic timer beat the wall clock; wait out the rest.
		c.stopTimer = c.afterFunc(left, func() { c.expire(seq) })
		c.mu.Unlock()
		return
	}
	c.expireLocked("period ended")
}

// expireLocked turns the state off, unlocks c.mu and reports the change.
func (c *awakeCtl) expireLocked(why string) {
	if err := c.offLocked(); err != nil {
		logx.Printf("Keep-awake: releasing the idle inhibitor failed: %v", err)
	}
	v := c.viewLocked()
	c.mu.Unlock()
	logx.Printf("Keep-awake: off (%s)", why)
	c.changed(v)
}

// offLocked clears the period and releases the inhibitor. The state goes
// off even if the release fails. c.mu is held.
func (c *awakeCtl) offLocked() error {
	c.stopTimerLocked()
	c.seq++
	c.on = false
	c.until = time.Time{}
	h := c.held
	c.held = nil
	if h == nil {
		return nil
	}
	return h.Release()
}

func (c *awakeCtl) dueLocked() bool {
	return c.on && !c.until.IsZero() && !c.now().Before(c.until)
}

func (c *awakeCtl) stopTimerLocked() {
	if c.stopTimer != nil {
		c.stopTimer()
		c.stopTimer = nil
	}
}

func (c *awakeCtl) viewLocked() status.AwakeView {
	return status.AwakeView{On: c.on, Until: c.until}
}

func (c *awakeCtl) changed(v status.AwakeView) {
	if c.onChange != nil {
		c.onChange(v)
	}
}
