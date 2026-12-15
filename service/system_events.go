package service

import (
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/health"
	"github.com/Protomothis/smartthings-pc-control/service/core"

	"golang.org/x/sys/windows"
)

// This file holds the power/system notification hooks of issue #60:
// power.started, power.resumed, system.updated and system.update_available
// (power.stopping is emitted directly from the SCM handler in windows.go).
// state.json, the release check and power.started themselves are
// service/core, shared with the Linux client (#185).

// stateFileName sits next to the exe, like config.json, and remembers what
// the service must know across restarts.
const stateFileName = core.StateFileName

// serviceState is the content of state.json (core.State).
type serviceState = core.State

// lastShutdownClean is what CleanShutdown said at startup, reported by
// GET /st/v1/status. It stays false until startupHooks has run.
var lastShutdownClean atomic.Bool

// latestRelease caches the newest release tag the update checker has seen
// in this process (core.LatestRelease); GET /st/v1/status reports it as
// update.latest (#68).
var latestRelease core.LatestRelease

// noteLatestRelease records one successful release lookup on the
// configured channel.
func noteLatestRelease(tag string) { latestRelease.NoteIn(tag, getConfig().UpdateChannel) }

// latestReleaseTag returns the cached tag of the configured channel, or ""
// before the first check on it (#198).
func latestReleaseTag() string { return latestRelease.TagIn(getConfig().UpdateChannel) }

// updateChecker is the running release checker, for a check right after
// the update channel changed (kickUpdateCheck); nil until startupHooks.
var updateChecker atomic.Pointer[core.UpdateChecker]

// kickUpdateCheck checks for releases now (#198); a no-op outside the
// running service.
func kickUpdateCheck() {
	if c := updateChecker.Load(); c != nil {
		c.Kick()
	}
}

// stateFile serialises state.json access between the startup hook, the
// schedule slot, the update checker and the stop.
var stateFile = &core.StateFile{Log: logMsg}

// markCleanShutdown records that this stop was orderly. Called from the
// SCM handler next to power.stopping, so a crash or power cut never gets
// the flag.
func markCleanShutdown(path string) { stateFile.MarkCleanShutdown(path) }

// takeCleanShutdown reads the flag and clears it in the file, so the next
// start only sees it when that start's predecessor stopped cleanly.
func takeCleanShutdown(path string) bool { return stateFile.TakeCleanShutdown(path) }

// statePath returns the state.json path in the config folder (next to the
// exe), or "" when that is unknown (then the state is simply not
// persisted).
func statePath() string {
	dir := configDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, stateFileName)
}

// loadState reads path; a missing or unreadable file is an empty state.
func loadState(path string) serviceState { return stateFile.Load(path) }

// saveState writes st to path (no-op for "").
func saveState(path string, st serviceState) error { return core.SaveState(path, st) }

// recordVersion compares version with state.json's last_version, emits
// system.updated when a previous, different version is recorded, and then
// stores version (core.StateFile.RecordVersion).
func recordVersion(path, version string) bool {
	return stateFile.RecordVersion(path, version, emit)
}

// newUpdateChecker returns the production release checker for version.
func newUpdateChecker(statePath, version string) *core.UpdateChecker {
	c := core.NewUpdateChecker(stateFile, statePath, version, &latestRelease, emit, logMsg)
	c.Channel = func() string { return getConfig().UpdateChannel }
	return c
}

// startupHooks runs the once-per-start notifications after the servers
// have been launched: system.updated, power.started (in the background,
// so the external-IP lookup never delays startup) and the release checker.
func startupHooks(stop <-chan struct{}) {
	path := statePath()
	// Read (and clear) the clean-shutdown flag before anything else can
	// touch state.json; GET /st/v1/status reports it for this run.
	lastShutdownClean.Store(takeCleanShutdown(path))
	recordVersion(path, Version)
	// A schedule saved by the previous run (#173).
	restoreSchedule(path)
	// Display timeouts a screen off left at a second (#181).
	restoreDisplayIdle("the service stopped during a screen off")
	go emitStarted()
	checker := newUpdateChecker(path, Version)
	updateChecker.Store(checker)
	go checker.Run(stop)
	// session.locked/unlocked for the SmartThings push (#68); it checks
	// smartthings.expose_session on every tick and costs nothing while
	// the option is off.
	go watchSessionLock(stop)
	// Keep-awake (#111): the wall-clock expiry check; the request itself
	// is released when stop closes (and by Execute before that).
	startAwake(stop)
	// Battery (#112): first reading now, then every minute.
	startBatteryMonitor(stop)
	// CPU/GPU usage and power (#188): every 5 s while telemetry.enabled.
	startTelemetry(stop)
	// Running-app detection (#110): reads activity.enabled on every tick
	// and does not look at processes while it is off.
	go watchActivity(stop)
	// Audio and media state when no tray app reports for the target
	// session: read it there shortly after the start (session_fill.go).
	startSessionFill(stop)
	// A tray app missing from the sessions commands go to (the install
	// script ends every tray on an update) is started once, after a grace
	// period for the login autostart (#167).
	go launchMissingTrays(stop)
	// What the service holds, in service.log every 6 hours and whenever it
	// looks like a pile-up: a leak shows long before the PC slows down.
	go health.Watch(stop, serviceHealthLimits, logMsg)
	// CPU that stays high is captured (a profile and a goroutine dump) in
	// diag\ of the install folder, which the tray app may read and pack
	// into a report (#176).
	if dir := installDir(); dir != "" {
		go health.WatchCPU(stop, health.DiagDir(dir), logMsg)
	}
}

// serviceHealthLimits are well above what the service holds normally
// (around 20 threads and 500 handles).
var serviceHealthLimits = health.Limits{Goroutines: 500, Threads: 100, Handles: 3000}

// emitStarted emits power.started with the boot time and the public IP
// ("-" when the lookup fails). It blocks on the lookup (3s timeout) and is
// therefore run in its own goroutine.
func emitStarted() { core.EmitStarted(emit, Version, bootTime(), nil) }

// bootTime derives the system boot time from the uptime counter
// (GetTickCount64, which keeps counting through sleep).
func bootTime() time.Time {
	return time.Now().Add(-windows.DurationSinceBoot())
}

// Power broadcast event types delivered with SERVICE_CONTROL_POWEREVENT
// (WinUser.h PBT_* values).
const (
	pbtAPMSuspend         = 0x0004 // PBT_APMSUSPEND
	pbtAPMResumeAutomatic = 0x0012 // PBT_APMRESUMEAUTOMATIC
)

// powerTracker turns the suspend/resume broadcasts into power.resumed with
// the time spent asleep.
type powerTracker struct {
	mu          sync.Mutex
	suspendedAt time.Time
	// now replaces time.Now in tests.
	now func() time.Time
}

// handle processes one power broadcast; every event type other than
// suspend and automatic resume is ignored. Reports whether power.resumed
// was emitted.
func (p *powerTracker) handle(eventType uint32) bool {
	now := time.Now
	if p.now != nil {
		now = p.now
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	switch eventType {
	case pbtAPMSuspend:
		p.suspendedAt = now()
		logMsg("Power: suspending")
		// The Edge driver's power state machine reaches sleeping /
		// hibernated through power.stopping (edge-driver doc §6.2), and
		// the service is not stopped when Windows sleeps — so the suspend
		// broadcast is where that event comes from. PBT_APMSUSPEND does
		// not say which of the two it is; the last command run does.
		// The push sink delivers this one synchronously (≤1.5s), which is
		// the point: after this returns the machine may be asleep.
		emit("power", "stopping", map[string]string{"reason": stoppingReason("suspend")})
		return false
	case pbtAPMResumeAutomatic:
		since := "-"
		if !p.suspendedAt.IsZero() {
			since = formatSpan(now().Sub(p.suspendedAt))
			p.suspendedAt = time.Time{}
		}
		logMsg("Power: resumed from sleep (asleep %s)", since)
		emit("power", "resumed", map[string]string{"since": since})
		return true
	}
	return false
}

// formatSpan renders a sleep duration for people: "45 sec", "12 min",
// "3h 05m".
func formatSpan(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d sec", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d/time.Minute))
	default:
		h := int(d / time.Hour)
		m := int((d % time.Hour) / time.Minute)
		return fmt.Sprintf("%dh %02dm", h, m)
	}
}
