package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/internal/health"
	"github.com/Protomothis/smartthings-pc-control/service/wolscan"

	"golang.org/x/sys/windows"

	"github.com/Protomothis/smartthings-pc-control/internal/release"
)

// This file holds the power/system notification hooks of issue #60:
// power.started, power.resumed, system.updated and system.update_available
// (power.stopping is emitted directly from the SCM handler in windows.go).

// stateFileName sits next to the exe, like config.json, and remembers what
// the service must know across restarts.
const stateFileName = "state.json"

// serviceState is the content of state.json.
type serviceState struct {
	// LastVersion is the Version of the previous run; a different current
	// Version means the binary was updated (system.updated).
	LastVersion string `json:"last_version"`
	// LastNotifiedTag is the newest release tag already announced with
	// system.update_available, so a 24h re-check stays silent.
	LastNotifiedTag string `json:"last_notified_tag,omitempty"`
	// CleanShutdown is set when the service handles a stop/shutdown and
	// cleared again on the next start (edge-driver doc §3.2): finding it
	// false at startup means the PC lost power instead of shutting down.
	CleanShutdown bool `json:"clean_shutdown"`
	// Schedule is the armed schedule, restored at the next start (#173).
	Schedule *savedSchedule `json:"schedule,omitempty"`
	// DisplayIdle is the power plan's display timeouts while a screen off
	// has them at a second (#181), written back at the next start if the
	// service stopped first.
	DisplayIdle *savedDisplayIdle `json:"display_idle,omitempty"`
}

// lastShutdownClean is what CleanShutdown said at startup, reported by
// GET /st/v1/status. It stays false until startupHooks has run.
var lastShutdownClean atomic.Bool

// latestRelease caches the newest release tag the update checker has seen
// in this process, whether or not it is newer than us. GET /st/v1/status
// reports it as update.latest (#68); it is empty until the first check
// succeeds.
var latestRelease atomic.Value // string

// noteLatestRelease records one successful release lookup.
func noteLatestRelease(tag string) {
	if tag != "" {
		latestRelease.Store(tag)
	}
}

// latestReleaseTag returns the cached tag, or "" before the first check.
func latestReleaseTag() string {
	tag, _ := latestRelease.Load().(string)
	return tag
}

// markCleanShutdown records that this stop was orderly. Called from the
// SCM handler next to power.stopping, so a crash or power cut never gets
// the flag.
func markCleanShutdown(path string) {
	stateMu.Lock()
	defer stateMu.Unlock()
	st := loadState(path)
	if st.CleanShutdown {
		return
	}
	st.CleanShutdown = true
	if err := saveState(path, st); err != nil {
		logMsg("WARNING: %s 저장 실패: %v", stateFileName, err)
	}
}

// takeCleanShutdown reads the flag and clears it in the file, so the next
// start only sees it when that start's predecessor stopped cleanly.
func takeCleanShutdown(path string) bool {
	stateMu.Lock()
	defer stateMu.Unlock()
	st := loadState(path)
	if !st.CleanShutdown {
		return false
	}
	st.CleanShutdown = false
	if err := saveState(path, st); err != nil {
		logMsg("WARNING: %s 저장 실패: %v", stateFileName, err)
	}
	return true
}

// stateMu serialises state.json access between the startup hook and the
// update checker.
var stateMu sync.Mutex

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
func loadState(path string) serviceState {
	var st serviceState
	if path == "" {
		return st
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return st
	}
	if err := json.Unmarshal(data, &st); err != nil {
		logMsg("WARNING: %s 파싱 실패 (무시): %v", stateFileName, err)
		return serviceState{}
	}
	return st
}

// saveState writes st to path (no-op for "").
func saveState(path string, st serviceState) error {
	if path == "" {
		return nil
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return config.WritePrivateFile(path, data) // #131, like config.json
}

// isReleaseVersion reports whether v is a tagged build ("v1.2.3"); "dev"
// and "" never take part in version comparisons.
func isReleaseVersion(v string) bool {
	_, ok := release.ParseVersion(v)
	return ok
}

// recordVersion compares version with state.json's last_version, emits
// system.updated when a previous, different version is recorded, and then
// stores version. Non-release versions leave the file untouched. Reports
// whether an event was emitted.
func recordVersion(path, version string) bool {
	if !isReleaseVersion(version) {
		return false
	}
	stateMu.Lock()
	defer stateMu.Unlock()
	st := loadState(path)
	updated := st.LastVersion != "" && st.LastVersion != version
	if updated {
		logMsg("Version changed: %s → %s", st.LastVersion, version)
		emit("system", "updated", map[string]string{
			"version":  version,
			"previous": st.LastVersion,
		})
	}
	if st.LastVersion != version {
		st.LastVersion = version
		if err := saveState(path, st); err != nil {
			logMsg("WARNING: %s 저장 실패: %v", stateFileName, err)
		}
	}
	return updated
}

// Release check schedule (design doc §3: "서비스가 24h마다 확인").
const (
	updateCheckFirst = 10 * time.Minute
	updateCheckEvery = 24 * time.Hour
)

// updateChecker polls GitHub Releases and emits system.update_available
// once per newly seen tag.
type updateChecker struct {
	statePath string
	version   string
	url       string
	client    *http.Client
	first     time.Duration
	every     time.Duration
	// after replaces time.After so tests drive the schedule.
	after func(time.Duration) <-chan time.Time
}

// newUpdateChecker returns the production checker for version.
func newUpdateChecker(statePath, version string) *updateChecker {
	return &updateChecker{
		statePath: statePath,
		version:   version,
		url:       release.API,
		client:    &http.Client{Timeout: 15 * time.Second},
		first:     updateCheckFirst,
		every:     updateCheckEvery,
		after:     time.After,
	}
}

// run checks first after c.first, then every c.every, until stop closes.
func (c *updateChecker) run(stop <-chan struct{}) {
	if !isReleaseVersion(c.version) {
		return
	}
	wait := c.first
	for {
		select {
		case <-stop:
			return
		case <-c.after(wait):
		}
		c.check(context.Background())
		wait = c.every
	}
}

// check performs one release lookup and emits system.update_available
// when the latest tag is newer than c.version and not announced before.
// Reports whether an event was emitted.
func (c *updateChecker) check(ctx context.Context) bool {
	if !isReleaseVersion(c.version) {
		return false
	}
	rel, err := release.Fetch(ctx, c.client, c.url)
	if err != nil {
		logMsg("Update check failed: %v", err)
		return false
	}
	// Cache it either way: GET /st/v1/status reports update.latest even
	// when this build is already the newest.
	noteLatestRelease(rel.TagName)
	if !release.IsNewer(c.version, rel.TagName) {
		return false
	}
	stateMu.Lock()
	defer stateMu.Unlock()
	st := loadState(c.statePath)
	if st.LastNotifiedTag == rel.TagName {
		return false
	}
	url := rel.HTMLURL
	if url == "" {
		url = release.Page
	}
	logMsg("Update available: %s (current %s)", rel.TagName, c.version)
	emit("system", "update_available", map[string]string{
		"version": rel.TagName,
		"current": c.version,
		"url":     url,
	})
	st.LastNotifiedTag = rel.TagName
	if err := saveState(c.statePath, st); err != nil {
		logMsg("WARNING: %s 저장 실패: %v", stateFileName, err)
	}
	return true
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
	go newUpdateChecker(path, Version).run(stop)
	// session.locked/unlocked for the SmartThings push (#68); it checks
	// smartthings.expose_session on every tick and costs nothing while
	// the option is off.
	go watchSessionLock(stop)
	// Keep-awake (#111): the wall-clock expiry check; the request itself
	// is released when stop closes (and by Execute before that).
	startAwake(stop)
	// Battery (#112): first reading now, then every minute.
	startBatteryMonitor(stop)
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
func emitStarted() {
	ip := wolscan.ExternalIP()
	if ip == "" {
		ip = "-"
	}
	version := Version
	if version == "" {
		version = "dev"
	}
	emit("power", "started", map[string]string{
		"version":     version,
		"boot_time":   bootTime().Format("2006-01-02 15:04:05"),
		"external_ip": ip,
	})
}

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
