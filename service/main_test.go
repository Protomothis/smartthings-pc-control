package service

import (
	"errors"
	"fmt"
	"os"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/Protomothis/smartthings-pc-control/service/power"
)

// TestMain points configDir at a folder of the test run's own, so every
// test that loads or saves config.json, tray.json or state.json does it
// there and never next to the test binary.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "stpc-service-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "config folder for the tests:", err)
		os.Exit(1)
	}
	configDir = func() string { return dir }
	// No background session readings (session_fill.go) unless a test asks
	// for them: they would run user-action for real, next to the fakes.
	sys.startFill = func(func()) {}
	// A desktop with S3 whatever the test machine is: on a modern standby
	// laptop the suspend and screen commands take another path (#162),
	// which the tests that want it fake on their own (fakePowerCaps).
	sys.powerCaps = func() (power.Capabilities, error) { return power.Capabilities{S3: true}, nil }
	// Never a real power request or display watch (#161): the tests that
	// look at the screen-off hold fake their own (fakeScreenHold).
	screenHold = power.NewScreenHold(power.ScreenHoldHooks{
		Set:   func() error { return nil },
		Clear: func() error { return nil },
		Watch: func(func(bool)) (func(), error) { return func() {}, nil },
	})
	// Never the real power plan (#181): screen off on a modern standby PC
	// sets the display timeouts. The tests that look at it fake their own
	// (fakeDisplayIdle); this one fails, so screen off takes the old path.
	displayIdleOps.active = func() (windows.GUID, error) { return windows.GUID{}, errors.New("no power plan in the tests") }
	displayIdleOps.write = func(windows.GUID, windows.GUID, uint32, uint32) error {
		return errors.New("no power plan in the tests")
	}
	displayIdleOps.apply = func(windows.GUID) error { return errors.New("no power plan in the tests") }
	// Never start a real process from a test (#167): os.Executable is the
	// test binary. The tests that want launches fake one (fakeLauncher).
	trayLauncher.Start = nil
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
