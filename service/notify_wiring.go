package service

// The notification bus (service/core.Notifier) wired to the live config,
// the log and the SmartThings push tap.

import (
	"os"

	"github.com/Protomothis/smartthings-pc-control/service/core"
	"github.com/Protomothis/smartthings-pc-control/service/notify"
)

// notifyDebug makes the sink-less bus log every event it would have
// delivered. Set STPC_NOTIFY_DEBUG=1 in the service environment.
var notifyDebug = os.Getenv("STPC_NOTIFY_DEBUG") != ""

// notifier is the process-wide notification pipeline (design doc §4). Its
// bus is nil until startNotifier runs (and in most tests), which makes
// emit a no-op.
var notifier = &core.Notifier{Config: getConfig, Log: logMsg, Debug: notifyDebug}

// emit queues a catalogue event next to the logMsg call that reports it.
// Field values must already be human-readable (formatDelay, 15:04:05).
// Safe to call before startNotifier or after stopNotifier.
func emit(cat, kind string, fields map[string]string, actions ...notify.Action) {
	notifier.Emit(cat, kind, fields, actions...)
}

// emitDevice reports a device-state change (display.changed,
// session.locked/unlocked, awake.changed, battery.changed) to the bus taps
// only — the SmartThings push sink in practice. Device state is not a
// notification (edge-driver doc §3.5), so it never reaches Telegram.
func emitDevice(cat, kind string, fields map[string]string) {
	notifier.EmitDevice(cat, kind, fields)
}

// startNotifier builds the bus on top of sink (core.Notifier.Start); a nil
// sink installs a debug sink so the pipeline still runs. The SmartThings
// hub push (#68) rides on a raw tap so device state reaches the Edge
// driver unfiltered; it is a no-op without subscriptions. Calling it
// again replaces (and closes) the previous bus.
func startNotifier(sink notify.Sink) {
	notifier.Start(sink, stSrv.PushTap)
}

// stopNotifier closes the bus (delivering what is already queued) and
// turns emit back into a no-op.
func stopNotifier() { notifier.Stop() }

// graceActions are the buttons on remote.grace_scheduled (design doc §8)
// in telegram.lang.
func graceActions() []notify.Action {
	return core.GraceActions(getConfig().Telegram.Lang)
}
