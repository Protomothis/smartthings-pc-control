package service

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/Protomothis/smartthings-pc-control/service/power"
)

// displayIdleFake is a power plan in memory: the timeouts by setting, the
// calls in order, and the state.json slot.
type displayIdleFake struct {
	plan     map[windows.GUID][2]uint32
	calls    []string
	saved    *savedDisplayIdle
	saveErr  error
	writeErr error
	// onApply runs at each apply with the plan as it is then (the display
	// goes off when the timeout is a second).
	onApply func(map[windows.GUID][2]uint32)
}

var testScheme = windows.GUID{Data1: 0x381b4222, Data2: 0xf694, Data3: 0x41f0, Data4: [8]byte{0x96, 0x85, 0xff, 0x5b, 0xb2, 0x60, 0xdf, 0x2e}}

func fakeDisplayIdle(t *testing.T) *displayIdleFake {
	t.Helper()
	f := &displayIdleFake{plan: map[windows.GUID][2]uint32{
		power.DisplayIdle:       {300, 180},
		power.DisplayIdleLocked: {60, 60},
	}}
	saved := displayIdleOps
	displayIdleOps.active = func() (windows.GUID, error) { return testScheme, nil }
	displayIdleOps.read = func(_, s windows.GUID) (uint32, uint32, error) {
		v, ok := f.plan[s]
		if !ok {
			return 0, 0, errors.New("no such setting")
		}
		return v[0], v[1], nil
	}
	displayIdleOps.write = func(_, s windows.GUID, ac, dc uint32) error {
		if f.writeErr != nil {
			return f.writeErr
		}
		f.calls = append(f.calls, "write")
		f.plan[s] = [2]uint32{ac, dc}
		return nil
	}
	displayIdleOps.apply = func(windows.GUID) error {
		f.calls = append(f.calls, "apply")
		if f.onApply != nil {
			f.onApply(f.plan)
		}
		return nil
	}
	displayIdleOps.save = func(v *savedDisplayIdle) error {
		if f.saveErr != nil {
			return f.saveErr
		}
		if v == nil {
			f.calls = append(f.calls, "forget")
		} else {
			f.calls = append(f.calls, "save")
		}
		f.saved = v
		return nil
	}
	displayIdleOps.load = func() *savedDisplayIdle { return f.saved }
	t.Cleanup(func() { displayIdleOps = saved })
	return f
}

// #181: on a modern standby PC screen off saves the display timeouts,
// sets them to a second, waits for the display to go off and writes them
// back — no SC_MONITORPOWER, which Windows treats as asking for sleep.
func TestScreenOffOnModernStandbyUsesTheIdleTimer(t *testing.T) {
	fakePowerCaps(t, modernStandbyLaptop, nil)
	hold := fakeScreenHold(t)
	idle := fakeDisplayIdle(t)
	runs, _ := stubScreenRun(t)
	buf := captureLog(t)
	idle.onApply = func(plan map[windows.GUID][2]uint32) {
		if plan[power.DisplayIdle] == [2]uint32{1, 1} {
			go hold.display(false)
		}
	}

	Commands["turnscreenoff"].Execute()
	if len(*runs) != 0 {
		t.Errorf("SC_MONITORPOWER still ran: %q", *runs)
	}
	if want := []string{"save", "write", "write", "apply", "write", "write", "apply", "forget"}; !reflect.DeepEqual(idle.calls, want) {
		t.Errorf("calls %q, want %q", idle.calls, want)
	}
	if idle.plan[power.DisplayIdle] != [2]uint32{300, 180} || idle.plan[power.DisplayIdleLocked] != [2]uint32{60, 60} {
		t.Errorf("timeouts not written back: %v", idle.plan)
	}
	if idle.saved != nil {
		t.Error("the saved timeouts are left in state.json")
	}
	if !screenHold.Held() || getDisplayState() != "off" {
		t.Errorf("held %v, display %q", screenHold.Held(), getDisplayState())
	}
	if !strings.Contains(buf.String(), "the display went off by the idle timer") {
		t.Errorf("log %q", buf.String())
	}
	screenHold.Release("test")
}

// Without a way back nothing is changed: the old values must be in
// state.json first. Screen off then goes the old way.
func TestScreenOffIdleTimerNeedsTheSavedValues(t *testing.T) {
	fakePowerCaps(t, modernStandbyLaptop, nil)
	fakeScreenHold(t)
	idle := fakeDisplayIdle(t)
	runs, _ := stubScreenRun(t)
	buf := captureLog(t)
	idle.saveErr = errors.New("disk full")

	Commands["turnscreenoff"].Execute()
	if len(idle.calls) != 0 || idle.plan[power.DisplayIdle] != [2]uint32{300, 180} {
		t.Errorf("the plan changed without saved values: calls %q plan %v", idle.calls, idle.plan)
	}
	if want := [][]string{{"screen", "off"}}; !reflect.DeepEqual(*runs, want) {
		t.Errorf("runs %q, want the SC_MONITORPOWER fallback", *runs)
	}
	if !strings.Contains(buf.String(), "turning the display off by the idle timer failed") {
		t.Errorf("log %q", buf.String())
	}
	screenHold.Release("test")
}

// A failed write puts back what was written; a plan without VIDEOCONLOCK
// still works with VIDEOIDLE alone.
func TestDisplayIdleOffFailures(t *testing.T) {
	idle := fakeDisplayIdle(t)
	captureLog(t)
	delete(idle.plan, power.DisplayIdleLocked)
	if err := displayIdleOff(); err != nil {
		t.Fatal(err)
	}
	if len(idle.saved.Settings) != 1 || idle.plan[power.DisplayIdle] != [2]uint32{1, 1} {
		t.Fatalf("saved %+v plan %v", idle.saved, idle.plan)
	}
	restoreDisplayIdle("test")
	if idle.plan[power.DisplayIdle] != [2]uint32{300, 180} || idle.saved != nil {
		t.Fatalf("restore: plan %v saved %+v", idle.plan, idle.saved)
	}

	delete(idle.plan, power.DisplayIdle)
	if err := displayIdleOff(); err == nil || idle.saved != nil {
		t.Errorf("no VIDEOIDLE: err %v, saved %+v", err, idle.saved)
	}
}

// Values a run left at a second (it died during a screen off) are written
// back at the next start; a failed write keeps them for the next try.
func TestRestoreDisplayIdleAtStart(t *testing.T) {
	idle := fakeDisplayIdle(t)
	buf := captureLog(t)
	idle.plan[power.DisplayIdle] = [2]uint32{1, 1}
	idle.saved = &savedDisplayIdle{Scheme: testScheme.String(), Settings: []savedDisplayValue{{Setting: power.DisplayIdle.String(), AC: 600, DC: 300}}}

	idle.writeErr = errors.New("access denied")
	restoreDisplayIdle("start")
	if idle.saved == nil || !strings.Contains(buf.String(), "trying again at the next start") {
		t.Errorf("a failed write dropped the values: saved %+v log %q", idle.saved, buf.String())
	}
	idle.writeErr = nil
	restoreDisplayIdle("start")
	if idle.plan[power.DisplayIdle] != [2]uint32{600, 300} || idle.saved != nil {
		t.Errorf("plan %v saved %+v", idle.plan, idle.saved)
	}
}

// The saved values survive in state.json (the real save and load).
func TestDisplayIdleStateFile(t *testing.T) {
	v := &savedDisplayIdle{Scheme: testScheme.String(), Settings: []savedDisplayValue{{Setting: power.DisplayIdle.String(), AC: 600, DC: 300}}}
	if err := saveDisplayIdleState(v); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = saveDisplayIdleState(nil) })
	if got := loadDisplayIdleState(); !reflect.DeepEqual(got, v) {
		t.Fatalf("loaded %+v, want %+v", got, v)
	}
	if err := saveDisplayIdleState(nil); err != nil || loadDisplayIdleState() != nil {
		t.Fatalf("not forgotten: %v", err)
	}
}
