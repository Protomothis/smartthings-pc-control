package service

import (
	"context"
	"errors"

	"github.com/Protomothis/smartthings-pc-control/internal/systool"
	"github.com/Protomothis/smartthings-pc-control/service/power"
	"github.com/Protomothis/smartthings-pc-control/useraction"
)

// Command represents a PC control command
type Command struct {
	Response string // HTTP response message
	Execute  func()
}

// Display state (edge-driver doc §3.2 "display"). The service cannot ask the
// monitor what it is doing, so this is simply the last screen command it
// sent (dev.display): "on" after turnscreenon, "off" after turnscreenoff,
// "unknown" until either has run in this process.

// setDisplayState records the effect of a screen command and, when the
// state actually changed, pushes display.changed to the SmartThings hub
// (edge-driver doc §3.5). It is device state, not a notification, so it
// goes to the bus taps only and never to Telegram.
func setDisplayState(state string) {
	if dev.display.Set(state) {
		emitDevice("display", "changed", map[string]string{"display": state})
	}
}

// getDisplayState returns "on", "off" or "unknown".
func getDisplayState() string { return dev.display.Get() }

// powerHint is the last power command this service ran (power.Hint), the
// best explanation of a stop Windows does not explain (edge-driver doc
// §3.5, power.stopping's reason).
var powerHint power.Hint

// notePowerCommand remembers command when it is one that ends the session.
func notePowerCommand(command string) { powerHint.Note(command) }

// stoppingReason explains a stop for power.stopping: a power command run
// in the last two minutes, else fallback.
func stoppingReason(fallback string) string { return powerHint.Reason(fallback) }

// resetPowerCommandHint forgets the hint (tests).
func resetPowerCommandHint() { powerHint.Reset() }

// errScreenOnStandby is system.exec_failed's error for a `screen on` that
// timed out on a modern standby PC (#161).
var errScreenOnStandby = errors.New("modern standby: the PC is in standby after screen off; Windows only leaves it on real input or the power button")

// screenHold keeps a modern standby PC awake while a remote screen off has
// the display off (#161, setScreen); tests replace it.
var screenHold = power.NewScreenHold(power.ScreenHoldHooks{Logf: logMsg})

// consoleUserAction is runUserActionIn pinned to the console session
// (userRun.screen).
func consoleUserAction(ctx context.Context, args ...string) (UserActionResult, error) {
	return runUserActionIn(ctx, sessionConsole, args...)
}

// setScreen runs `user-action screen <state>` ("off" or "on") in the
// session on the physical console — a service has no interactive desktop
// (session 0 isolation) — and records the display state. It replaced a
// PowerShell SendMessage(HWND_BROADCAST) that one hung window could block
// forever (#121); the action uses SendMessageTimeoutW and runUserAction
// bounds the whole run (userActions.Timeout). Since #164 it runs in the
// console session's tray app; without one it is errTrayUnavailable.
//
// Unlike the other user actions it never follows the unlocked-session
// target: next to a locked console that is an RDP session, whose display
// is virtual, so SC_MONITORPOWER there leaves the real monitor alone. A
// locked console is used as it is, as before the unlocked-session target
// existed: the broadcast goes to its own desktop's windows. A
// console at the logon screen is errNoConsoleSession (see
// findConsoleUserSession), logged and not retried elsewhere.
//
// A run that timed out still counts: the broadcast was under way and the
// monitor reacts to the first window that handles it. Any other failure
// (nobody logged in at the console, no tray app there) leaves the state
// alone.
//
// On a modern standby PC (#161) the display going off is the system going
// into standby: Windows throttles desktop processes, and leaves standby on
// real input or the power button — injected input and SC_MONITORPOWER are
// not documented ways out. `screen off` says so in the log; a `screen on`
// that times out there is not assumed to have worked: it is logged as the
// PC being in standby, raised as system.exec_failed (Telegram) and the
// display state stays as it was. The Telegram reply carries the same note
// (tgcontrol, Deps.ModernStandby).
//
// So `screen off` there first takes the screen-off hold (screenHold,
// service/power/screenhold.go): a system-required power request that keeps
// Windows from going on from "display off" into standby — indefinitely on
// AC, about five minutes past the sleep timeout on battery — until the
// display is on again. The tray app keeps running and `screen on` works as
// on a desktop. The suspend command, the power button and the lid still
// put the PC to sleep (suspendToStandby releases the hold; Windows drops
// requests on a user-initiated sleep). If the hold cannot be taken, screen
// off behaves as before the hold existed.
//
// The hold alone was not enough (#181): Windows handles SC_MONITORPOWER on
// those PCs like the user asking for sleep, enters standby and drops the
// request. So under the hold the display is turned off by Windows' own
// idle timer instead (screenOffByIdle: the plan's display timeouts at one
// second for a moment), which leaves the PC running with the display off.
// Only if that cannot be done does screen off fall back to SC_MONITORPOWER.
func setScreen(state string) {
	standby := modernStandby()
	held := false
	if standby && state == "off" {
		if err := screenHold.Hold(); err != nil {
			logMsg("screen off: modern standby - on this PC the display off puts it into standby; screen on may not wake it (only real input or the power button does); keeping it awake failed: %v", err)
		} else {
			held = true
			logMsg("screen off: modern standby - holding a system-required power request so the PC stays awake with the display off and screen on still works (until the display is on again; on battery Windows still sleeps about 5 minutes after its sleep timeout)")
			// SC_MONITORPOWER counts as asking for sleep there and Windows
			// drops the request (#181); the idle timer does not.
			if done, off := screenOffByIdle(); done {
				if off {
					setDisplayState("off")
				}
				return
			}
		}
	}
	_, err := userRun.screen(context.Background(), useraction.ActionScreen, state)
	if held && err != nil && !errors.Is(err, errUserActionTimeout) {
		screenHold.Release("screen off failed")
	}
	switch {
	case err == nil:
	case standby && state == "on" && errors.Is(err, errUserActionTimeout):
		logMsg("screen on: modern standby - the PC is in standby after screen off; Windows only leaves it on real input or the power button (%v)", err)
		reportExecFailure("turnscreenon", errScreenOnStandby, nil)
		return
	case errors.Is(err, errUserActionTimeout):
		logMsg("screen %s: %v (assuming it took effect)", state, err)
	default:
		logMsg("screen %s: %v", state, err)
		return
	}
	setDisplayState(state)
}

// graceCommands are deferred by the grace period. forceshutdown is the
// escape hatch and always runs immediately; lock/screen-off are harmless.
var graceCommands = map[string]bool{
	"shutdown":  true,
	"restart":   true,
	"suspend":   true,
	"hibernate": true,
}

// Commands is the registry of all supported commands
var Commands = map[string]Command{
	"ping": {
		Response: "OK",
		Execute:  nil, // ping doesn't execute anything
	},
	"shutdown": {
		Response: "Shutting down...",
		Execute:  func() { executeCommand("shutdown", systool.Shutdown, "/s", "/t", "5") },
	},
	"forceshutdown": {
		Response: "Force shutting down...",
		Execute:  func() { executeCommand("forceshutdown", systool.Shutdown, "/s", "/f", "/t", "0") },
	},
	"restart": {
		Response: "Restarting...",
		Execute:  func() { executeCommand("restart", systool.Shutdown, "/r", "/t", "5") },
	},
	// hibernate stays on shutdown.exe: /h is one fast call that already
	// reports a disabled hibernation in its own words.
	"hibernate": {
		Response: "Hibernating...",
		Execute:  func() { executeCommand("hibernate", systool.Shutdown, "/h") },
	},
	"suspend": {
		Response: "Suspending...",
		Execute:  suspendPC, // SetSuspendState, display off on modern standby (power_api.go)
	},
	"lock": {
		Response: "Locking...",
		Execute:  func() { lockAllSessions() },
	},
	"turnscreenoff": {
		Response: "Screen off...",
		Execute:  func() { setScreen("off") },
	},
	// turnscreenon wakes the monitor again (edge-driver doc §3.3): a zero
	// mouse move, then SC_MONITORPOWER -1 (useraction/screen.go).
	"turnscreenon": {
		Response: "Screen on...",
		Execute:  func() { setScreen("on") },
	},
}
