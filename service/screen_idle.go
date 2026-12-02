package service

// Screen off on a modern standby PC by Windows' idle timer (#181; see
// service/power/displayidle.go for why). The active plan's display
// timeouts are set to one second, the display goes off on its own while
// the screen-off hold keeps the PC out of standby, and the old values are
// written back. The old values go to state.json before anything is
// changed, so a service that dies in between puts them back at its next
// start: a laptop must never be left with a one-second display timeout.

import (
	"fmt"
	"time"

	"golang.org/x/sys/windows"

	"github.com/Protomothis/smartthings-pc-control/service/power"
)

const (
	// displayIdleOffSeconds is the timeout written for the moment.
	displayIdleOffSeconds = 1
	// displayIdleWait is how long screen off waits for the display to go
	// off on the idle timer before writing the old values back. It does
	// not go off while someone is using the PC (the timer counts from the
	// last input).
	displayIdleWait = 10 * time.Second
)

// savedDisplayIdle is the plan's display timeouts before a screen off
// changed them, in state.json until they are written back.
type savedDisplayIdle struct {
	Scheme   string              `json:"scheme"`
	Settings []savedDisplayValue `json:"settings"`
}

type savedDisplayValue struct {
	Setting string `json:"setting"`
	AC      uint32 `json:"ac"`
	DC      uint32 `json:"dc"`
}

// displayIdleOps is the power-plan calls; the tests fake them.
var displayIdleOps = struct {
	active func() (windows.GUID, error)
	read   func(scheme, setting windows.GUID) (ac, dc uint32, err error)
	write  func(scheme, setting windows.GUID, ac, dc uint32) error
	apply  func(scheme windows.GUID) error
	save   func(*savedDisplayIdle) error
	load   func() *savedDisplayIdle
}{
	active: power.ActiveScheme,
	read:   power.ReadDisplayTimeout,
	write:  power.WriteDisplayTimeout,
	apply:  power.ApplyScheme,
	save:   saveDisplayIdleState,
	load:   loadDisplayIdleState,
}

// displayIdleSettings is VIDEOIDLE, which must be read, and VIDEOCONLOCK
// (the same while locked), which a plan may not carry.
var displayIdleSettings = []struct {
	guid     windows.GUID
	required bool
}{
	{power.DisplayIdle, true},
	{power.DisplayIdleLocked, false},
}

// displayIdleOff saves the active plan's display timeouts and sets them to
// a second. Nothing is changed unless the old values are saved first.
func displayIdleOff() error {
	ops := displayIdleOps
	if old := ops.load(); old != nil {
		// A screen off still waiting, or an earlier run that died: put
		// those values back first so they are the ones kept.
		restoreDisplayIdle("before a new screen off")
	}
	scheme, err := ops.active()
	if err != nil {
		return err
	}
	saved := &savedDisplayIdle{Scheme: scheme.String()}
	var guids []windows.GUID
	for _, s := range displayIdleSettings {
		ac, dc, err := ops.read(scheme, s.guid)
		if err != nil {
			if s.required {
				return fmt.Errorf("reading the display timeout: %w", err)
			}
			continue
		}
		saved.Settings = append(saved.Settings, savedDisplayValue{Setting: s.guid.String(), AC: ac, DC: dc})
		guids = append(guids, s.guid)
	}
	if err := ops.save(saved); err != nil {
		return fmt.Errorf("saving the display timeouts to %s: %w", stateFileName, err)
	}
	for _, g := range guids {
		if err := ops.write(scheme, g, displayIdleOffSeconds, displayIdleOffSeconds); err != nil {
			restoreDisplayIdle("setting the timeout failed")
			return fmt.Errorf("setting the display timeout: %w", err)
		}
	}
	if err := ops.apply(scheme); err != nil {
		restoreDisplayIdle("applying the plan failed")
		return fmt.Errorf("applying the power plan: %w", err)
	}
	return nil
}

// restoreDisplayIdle writes the saved display timeouts back and forgets
// them; nothing to do when none are saved. why goes to the log on failure,
// and the values stay saved for the next try (the next start at the
// latest).
func restoreDisplayIdle(why string) {
	ops := displayIdleOps
	saved := ops.load()
	if saved == nil {
		return
	}
	scheme, err := windows.GUIDFromString(saved.Scheme)
	if err != nil {
		logMsg("WARNING: display timeouts in %s unreadable, dropped: %v", stateFileName, err)
		_ = ops.save(nil)
		return
	}
	for _, v := range saved.Settings {
		g, err := windows.GUIDFromString(v.Setting)
		if err != nil {
			continue
		}
		if err := ops.write(scheme, g, v.AC, v.DC); err != nil {
			logMsg("WARNING: writing the display timeout back failed (%s): %v; trying again at the next start", why, err)
			return
		}
	}
	if err := ops.apply(scheme); err != nil {
		logMsg("WARNING: applying the power plan after writing the display timeout back failed (%s): %v", why, err)
	}
	if err := ops.save(nil); err != nil {
		logMsg("WARNING: clearing the display timeouts in %s failed: %v", stateFileName, err)
	}
}

// screenOffByIdle turns the display off by the idle timer under a taken
// screen-off hold. done is true when the screen off is over one way or
// another: the display went off (off), or the hold ended — a screen on came
// in. Not done means the caller turns it off the old way.
func screenOffByIdle() (done, off bool) {
	if err := displayIdleOff(); err != nil {
		logMsg("screen off: modern standby - turning the display off by the idle timer failed: %v; using SC_MONITORPOWER (the PC may go into standby)", err)
		return false, false
	}
	off, held := screenHold.WaitOff(displayIdleWait)
	restoreDisplayIdle("screen off")
	switch {
	case off:
		logMsg("screen off: modern standby - the display went off by the idle timer; the PC stays awake until the display is on again")
		return true, true
	case !held:
		return true, false
	}
	logMsg("screen off: modern standby - the display did not go off by the idle timer within %s (is someone using the PC?); using SC_MONITORPOWER (the PC may go into standby)", displayIdleWait)
	return false, false
}

// saveDisplayIdleState puts v into state.json (nil removes it).
func saveDisplayIdleState(v *savedDisplayIdle) error {
	path := statePath()
	if path == "" {
		return fmt.Errorf("no state file")
	}
	stateMu.Lock()
	defer stateMu.Unlock()
	st := loadState(path)
	if v == nil && st.DisplayIdle == nil {
		return nil
	}
	st.DisplayIdle = v
	return saveState(path, st)
}

// loadDisplayIdleState is the saved display timeouts, nil when none.
func loadDisplayIdleState() *savedDisplayIdle {
	path := statePath()
	if path == "" {
		return nil
	}
	stateMu.Lock()
	defer stateMu.Unlock()
	return loadState(path).DisplayIdle
}
