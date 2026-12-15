package core

// The schedule slot (service/power.Scheduler) wired to the catalogue, the
// notifications, the Telegram grace message and state.json, and its wire
// view.

import (
	"time"

	"github.com/Protomothis/smartthings-pc-control/service/power"
	"github.com/Protomothis/smartthings-pc-control/service/tgcontrol"
)

// FinishGraceFunc stamps the Telegram grace message of the schedule seq
// once it ends (tgcontrol.Control.FinishGraceMessage, #62).
type FinishGraceFunc func(seq uint64, result tgcontrol.GraceResult, by string)

// SchedulerHooks announce each change of the slot: a remote grace deferral
// is reported as remote.* (remote.grace_scheduled itself comes from
// Engine.Dispatch, which knows the caller and carries the cancel buttons),
// everything else as schedule.*; and the Telegram grace message of a
// schedule that ends is stamped once (#62); a nil finish skips that.
func SchedulerHooks(emit EmitFunc, finish FinishGraceFunc) power.Hooks {
	fin := func(seq uint64, result tgcontrol.GraceResult, by string) {
		if finish != nil {
			finish(seq, result, by)
		}
	}
	return power.Hooks{
		Replaced: func(old power.Task, command string, origin power.Origin) {
			emit("schedule", "replaced", map[string]string{
				"command": command, "origin": origin.String(),
				"old_command": old.Command, "old_origin": old.Origin.String(),
			})
			fin(old.Seq, tgcontrol.GraceReplaced, "")
		},
		Created: func(t power.Task, delay time.Duration) {
			if t.Origin == power.OriginRemote {
				return
			}
			emit("schedule", "created", map[string]string{
				"command": t.Command, "origin": t.Origin.String(),
				"delay": power.FormatDelay(delay), "execute_at": t.ExecuteAt.Format("15:04:05"),
			})
		},
		Fired: func(t power.Task) {
			if t.Origin == power.OriginRemote {
				emit("remote", "executed", map[string]string{"command": t.Command})
			} else {
				emit("schedule", "executed", map[string]string{"command": t.Command, "origin": t.Origin.String()})
			}
			fin(t.Seq, tgcontrol.GraceExecuted, "timer")
		},
		Ended: func(t power.Task, by string, runNow bool) {
			if t.Origin == power.OriginRemote {
				emit("remote", "grace_cancelled", map[string]string{"command": t.Command, "by": by})
			} else {
				emit("schedule", "cancelled", map[string]string{
					"command": t.Command, "origin": t.Origin.String(), "by": by,
				})
			}
			result := tgcontrol.GraceCancelled
			if runNow {
				result = tgcontrol.GraceExecuted
			}
			fin(t.Seq, result, by)
		},
	}
}

// LookupIn is a Scheduler.Lookup over a catalogue.
func LookupIn(commands map[string]Command) func(string) (func(), bool) {
	return func(command string) (func(), bool) {
		cmd, ok := commands[command]
		return cmd.Execute, ok
	}
}

// ScheduleView is the slot in the /api/schedule wire form: {"active":
// false}, or the command, origin, executeAt (RFC3339), remainingSec and,
// when it displaced one, replaced.
func ScheduleView(s *power.Scheduler) map[string]any {
	t, ok := s.Current()
	if !ok {
		return map[string]any{"active": false}
	}
	remaining := time.Until(t.ExecuteAt).Seconds()
	if remaining < 0 {
		remaining = 0
	}
	info := map[string]any{
		"active":       true,
		"command":      t.Command,
		"origin":       t.Origin.String(),
		"executeAt":    t.ExecuteAt.Format(time.RFC3339),
		"remainingSec": int(remaining),
	}
	if t.Replaced != nil {
		info["replaced"] = t.Replaced
	}
	return info
}

// SaveSchedule is a Scheduler's Save: the slot into state.json at path,
// or out of it when t is nil. It runs under the scheduler's lock; the
// state file's own lock is never held while taking that one.
func (f *StateFile) SaveSchedule(path string, t *power.Task) {
	if path == "" {
		return
	}
	f.update(path, " (예약은 서비스가 다시 시작되면 사라짐)", func(st *State) bool {
		var next *SavedSchedule
		if t != nil {
			next = &SavedSchedule{Command: t.Command, Origin: t.Origin.String(), At: t.ExecuteAt}
		}
		if next == nil && st.Schedule == nil {
			return false
		}
		st.Schedule = next
		return true
	})
}

// RestoreSchedule arms on s the schedule an earlier run saved at path,
// once at start. One whose time passed while the service was not running
// is dropped with a line in the log; a schedule made since the start is
// kept.
func (f *StateFile) RestoreSchedule(path string, s *power.Scheduler) {
	if path == "" {
		return
	}
	f.Lock()
	saved := f.Load(path).Schedule
	f.Unlock()
	if saved == nil {
		return
	}
	if _, busy := s.Current(); busy {
		f.logf("Saved schedule %s at %s not restored: a newer schedule took the slot", saved.Command, saved.At.Format("2006-01-02 15:04"))
		return
	}
	if err := s.Restore(saved.Command, saved.At, power.ParseOrigin(saved.Origin)); err != nil {
		f.logf("Saved schedule %s dropped: %v", saved.Command, err)
		f.SaveSchedule(path, nil)
	}
}
