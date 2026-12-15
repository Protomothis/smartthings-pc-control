package service

// One path for every catalogue command (#127): the legacy
// /{secret}/{command} URL, POST /st/v1/command, POST /api/command (the app,
// tray, toast and WebUI) and the Telegram bot all end in dispatchCommand.
// The rules themselves — grace, last_command, the notifications — are
// service/core's Engine, shared with the Linux client (#185).

import (
	"time"

	"github.com/Protomothis/smartthings-pc-control/service/core"
)

// dispatchMode says whether a command may wait out the grace period.
type dispatchMode = core.Mode

const (
	// dispatchDefault defers a grace command while shutdown_grace is on.
	dispatchDefault = core.ModeDefault
	// dispatchGrace defers a grace command even with shutdown_grace off:
	// the driver's mode "grace" (edge-driver doc §3.3).
	dispatchGrace = core.ModeGrace
	// dispatchImmediate never defers.
	dispatchImmediate = core.ModeImmediate
)

// engine is the catalogue run for every caller. Its grace deferral goes
// through setSchedule, which wakes the tray app for the toast.
var engine = &core.Engine{
	Commands:     Commands,
	Config:       getConfig,
	Schedule:     setSchedule,
	GraceActions: graceActions,
	Emit:         emit,
	Log:          logMsg,
	Last:         lastRemote,
}

// recordCommand remembers name as last_command (core.Engine.Record).
func recordCommand(name, from string, origin scheduleOrigin) {
	engine.Record(name, from, origin)
}

// notifiesCommand reports whether a command that runs now is announced as
// remote.received / remote.force (core.NotifiesCommand).
func notifiesCommand(name, from string, origin scheduleOrigin) bool {
	return core.NotifiesCommand(name, from, origin)
}

// dispatchCommand runs the catalogue command name for a caller
// (core.Engine.Dispatch): deferred is the grace period when the command
// was scheduled, 0 when it runs now; ok is false for a name the catalogue
// does not have.
func dispatchCommand(name, from string, origin scheduleOrigin, mode dispatchMode) (deferred time.Duration, ok bool) {
	return engine.Dispatch(name, from, origin, mode)
}
