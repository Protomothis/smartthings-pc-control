package service

// The schedule slot (service/power.Scheduler) wired to the catalogue, the
// notifications and the Telegram grace message (service/core), and the
// views of it.

import (
	"time"

	"github.com/Protomothis/smartthings-pc-control/service/core"
	"github.com/Protomothis/smartthings-pc-control/service/power"
	"github.com/Protomothis/smartthings-pc-control/service/tgcontrol"
)

// scheduleOrigin and its values under the names the service code has
// always used.
type scheduleOrigin = power.Origin

const (
	originUI          = power.OriginUI
	originRemote      = power.OriginRemote
	originTelegram    = power.OriginTelegram
	originSmartThings = power.OriginSmartThings
)

// replacedSchedule is the summary of a schedule a newer one cancelled.
type replacedSchedule = power.Replaced

// formatDelay renders a delay for log lines and notifications ("30 sec",
// "5 min", "1 h 30 min", "1 d 3 h").
func formatDelay(d time.Duration) string { return power.FormatDelay(d) }

// scheduler is the single schedule slot. Its hooks (core.SchedulerHooks)
// announce each change and stamp the Telegram grace message of a schedule
// that ends (#62).
var scheduler = &power.Scheduler{
	Lookup: core.LookupIn(Commands),
	Log:    logMsg,
	Save:   saveSchedule,
	Hooks: core.SchedulerHooks(emit, func(seq uint64, result tgcontrol.GraceResult, by string) {
		tgCtl.FinishGraceMessage(seq, result, by)
	}),
}

// getSchedule returns the current scheduled task info, the /api/schedule
// wire form (core.ScheduleView).
func getSchedule() map[string]interface{} { return core.ScheduleView(scheduler) }

// wakeTrayApp launches the tray app in the background and logs the outcome.
// It never affects the scheduled command: a failure (no user logged in,
// token error, ...) only means no toast is shown.
func wakeTrayApp(command string) {
	launch := sys.trayLaunch // read before the goroutine: tests swap it back
	go func() {
		if err := launch(); err != nil {
			logMsg("Tray app wake failed for %s (grace toast may not appear): %v", command, err)
			emit("system", "tray_wake_failed", map[string]string{"command": command, "error": err.Error()})
			return
		}
		logMsg("Tray app launched in user session for %s grace toast", command)
	}()
}

// setSchedule creates a new scheduled task. origin says who requested it;
// remote grace schedules additionally wake the tray app (see wakeTrayApp).
func setSchedule(command string, delay time.Duration, origin scheduleOrigin) error {
	if err := scheduleTask(command, delay, origin); err != nil {
		return err
	}
	if origin.WakesTrayApp() {
		wakeTrayApp(command)
	}
	return nil
}

// scheduleTask arms the timer for command (power.Scheduler.Schedule):
// there is a single schedule slot, and an existing schedule is cancelled
// and remembered as replaced on the new one (#54).
func scheduleTask(command string, delay time.Duration, origin scheduleOrigin) error {
	return scheduler.Schedule(command, delay, origin)
}

// cancelScheduleBy cancels the current scheduled task. by says who asked
// (api/webui/app/toast/tray/telegram) and is reported in the notification:
// remote.grace_cancelled for a grace deferral, schedule.cancelled otherwise.
func cancelScheduleBy(by string) bool {
	_, ok := takeSchedule(by)
	return ok
}

// takeSchedule cancels the current scheduled task on behalf of by and
// returns its command.
func takeSchedule(by string) (string, bool) {
	return scheduler.End(by, false)
}

// takeScheduleForRun ends the current scheduled task because by is about
// to execute its command right away (/now, the runnow: button). The
// notifications are the same as a cancel; only the Telegram grace message
// is stamped "executed" instead of "cancelled".
func takeScheduleForRun(by string) (string, bool) {
	return scheduler.End(by, true)
}

// activeScheduleSeq returns the seq of the current schedule when it runs
// command on behalf of origin (#62).
func activeScheduleSeq(command string, origin scheduleOrigin) (uint64, bool) {
	return scheduler.ActiveSeq(command, origin)
}

// savedSchedule is the armed schedule in state.json (#173).
type savedSchedule = core.SavedSchedule

// saveSchedule is the scheduler's Save: the slot into state.json, or out
// of it when t is nil (core.StateFile.SaveSchedule).
func saveSchedule(t *power.Task) { stateFile.SaveSchedule(statePath(), t) }

// restoreSchedule arms the schedule an earlier run saved, once at start.
// One whose time passed while the service was not running is dropped
// with a line in the log; a schedule made since the start is kept.
func restoreSchedule(path string) { stateFile.RestoreSchedule(path, scheduler) }
