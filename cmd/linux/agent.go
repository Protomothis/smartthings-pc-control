package main

// The headless client assembled from the shared packages (#185,
// docs/design/linux-agent.md §4): service/core runs the catalogue, the
// schedule slot and state.json; service/stapi, service/tgcontrol and
// service/webui are the surfaces. This file fills their Deps: the power
// commands, plus lock and keep-awake while the host has a local graphical
// session (desktop.go); everything else of the Windows desktop answers
// "not supported on this PC".

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/internal/logx"
	"github.com/Protomothis/smartthings-pc-control/internal/ratelimit"
	"github.com/Protomothis/smartthings-pc-control/service/action"
	"github.com/Protomothis/smartthings-pc-control/service/core"
	"github.com/Protomothis/smartthings-pc-control/service/notify"
	"github.com/Protomothis/smartthings-pc-control/service/power"
	"github.com/Protomothis/smartthings-pc-control/service/session"
	"github.com/Protomothis/smartthings-pc-control/service/stapi"
	"github.com/Protomothis/smartthings-pc-control/service/status"
	"github.com/Protomothis/smartthings-pc-control/service/telegram"
	"github.com/Protomothis/smartthings-pc-control/service/telemetry"
	"github.com/Protomothis/smartthings-pc-control/service/tgcontrol"
	"github.com/Protomothis/smartthings-pc-control/service/webui"
	"github.com/Protomothis/smartthings-pc-control/service/wolscan"
	"github.com/Protomothis/smartthings-pc-control/useraction"
)

// powerTimeout bounds one logind call (systemctl poweroff and friends
// return as soon as the job is queued).
const powerTimeout = 30 * time.Second

// Failed logins: five wrong secrets in a row lock the address out for a
// minute (#120), as on Windows.
const (
	maxLoginFailures  = 5
	loginLockDuration = 60 * time.Second
)

// desktopCommands are the /st/v1 commands of the Windows client that act
// in a user session or on the display and that the Linux client never
// runs, so they answer 501 unsupported (the driver: "이 PC에서 지원 안
// 함"); the media commands (action.IsMedia) likewise.
var desktopCommands = map[string]bool{
	"turnscreenoff": true,
	"turnscreenon":  true,
	"preset":        true,
	"notify":        true,
}

// sessionCommands are run only while there is a local graphical session
// (desktop.go, the "lock" and "awake" features); 501 unsupported without.
var sessionCommands = map[string]bool{
	"lock":     true,
	"awake":    true,
	"awakeoff": true,
}

// lockTimeout bounds `loginctl lock-sessions`.
const lockTimeout = 10 * time.Second

// errUnsupported is the desktop features' answer through Telegram and the
// WebUI: a useraction "unsupported" error, which action.Classify turns
// into 501 unsupported.
var errUnsupported = &session.ActionError{Code: useraction.CodeUnsupported, Message: "not supported on this PC"}

// Extension is the registration point for an optional add-on on top of
// the Linux client (linux-agent.md §7: the Proxmox extension, #186). The
// client itself knows no extension; main registers them. Anything beyond
// catalogue commands (a status block, bot commands, WebUI cards, a note on
// notifications, a setup step, a subcommand) is an optional interface of
// its own (ext.go).
type Extension interface {
	// Name is the extension's name in the log.
	Name() string
	// Commands are extra catalogue entries; they go through the same
	// grace, schedule and last_command rules as the power commands.
	Commands() map[string]core.Command
	// Start runs the extension until stop closes.
	Start(stop <-chan struct{})
}

// paths are the client's folders.
type paths struct {
	Config string // config.json
	State  string // state.json
	// Run holds webui-url (systemd RuntimeDirectory=, 0755); "" writes
	// nothing.
	Run string
}

// defaultPaths are the folders the packaging creates (linux-agent.md §4.3).
var defaultPaths = paths{
	Config: "/etc/smartthings-pc-control",
	State:  "/var/lib/smartthings-pc-control",
	Run:    "/run/smartthings-pc-control",
}

// agent is the client: the live configuration and every part built on it.
type agent struct {
	plat    platform
	version string
	dirs    paths
	exts    []Extension

	cfgMu sync.RWMutex
	cfg   config.Config

	notifier *core.Notifier
	state    *core.StateFile
	latest   core.LatestRelease
	// updates is the release checker once the daemon runs it: a channel
	// change (#198) asks it to check now. nil before that.
	updates   atomic.Pointer[core.UpdateChecker]
	last      core.LastCommand
	hint      power.Hint
	clean     atomic.Bool // last_shutdown_clean of this start
	machineID func() string
	desk      *desktop
	awake     *awakeCtl
	// tel samples CPU/GPU usage and power while telemetry.enabled (#188).
	tel *telemetry.Sampler

	commands  map[string]core.Command
	scheduler *power.Scheduler
	engine    *core.Engine
	st        *stapi.Server
	tg        *tgcontrol.Control
	web       *webui.Server
	logins    *ratelimit.Lockout

	// restart asks the daemon to stop and exit non-zero, which systemd's
	// Restart=on-failure answers with a new start (POST
	// /api/restart-service).
	restart func()
}

// newAgent builds the client on plat with cfg as the live configuration.
// Nothing listens or polls until the daemon starts the parts.
func newAgent(plat platform, version string, dirs paths, cfg config.Config, exts ...Extension) *agent {
	a := &agent{plat: plat, version: version, dirs: dirs, cfg: cfg, exts: exts, restart: func() {}}
	a.notifier = &core.Notifier{Config: a.config, Log: logx.Printf, Debug: os.Getenv("STPC_NOTIFY_DEBUG") != ""}
	a.state = &core.StateFile{Log: logx.Printf}
	a.machineID = sync.OnceValue(a.readMachineID)
	a.tel = telemetry.New(func() bool { return a.config().Telemetry.Enabled })
	a.logins = ratelimit.NewLockout(maxLoginFailures, loginLockDuration, func(ip string) {
		logx.Printf("Login rate limit triggered for %s (locked %v)", ip, loginLockDuration)
		a.notifier.Emit("security", "login_limited", map[string]string{"from": ip})
	})
	a.awake = newAwakeCtl(func() bool { return a.desk.presentNow() }, plat.HoldIdle, a.emitAwakeChanged)
	a.desk = &desktop{find: plat.GraphicalSession, now: time.Now, ttl: sessionTTL, onGone: a.awake.sessionGone}

	a.commands = a.catalogue(context.Background())
	a.scheduler = &power.Scheduler{
		Lookup: core.LookupIn(a.commands),
		Log:    logx.Printf,
		Save:   func(t *power.Task) { a.state.SaveSchedule(a.statePath(), t) },
		Hooks: core.SchedulerHooks(a.notifier.Emit, func(seq uint64, r tgcontrol.GraceResult, by string) {
			a.tg.FinishGraceMessage(seq, r, by)
		}),
	}
	a.engine = &core.Engine{
		Commands:     a.commands,
		Config:       a.config,
		Schedule:     a.scheduler.Schedule, // no tray app to wake for a toast
		GraceActions: func() []notify.Action { return core.GraceActions(a.config().Telegram.Lang) },
		Emit:         a.notifier.Emit,
		Log:          logx.Printf,
		Last:         &a.last,
	}

	src := sources{a}
	extra, extraStatus := extTelegram(exts)
	a.st = stapi.New(stapi.Deps{
		Config:   a.config,
		Version:  func() string { return a.version },
		Emit:     func(cat, kind string, f map[string]string) { a.notifier.Emit(cat, kind, f) },
		Features: a.features,
		Supports: a.supports,
		Status:   src,
		Commands: stCommands{a},
		Awake:    a.awake,
		Media:    noMedia{},
		Presets:  noPresets{},
		Notify:   noNotify{},
		// The add-ons' blocks (#186): absent while none has one.
		Extensions: extStatusBlocks(exts),
	})
	a.tg = tgcontrol.New(tgcontrol.Deps{
		Config:        a.config,
		Version:       func() string { return a.version },
		Emit:          func(cat, kind string, f map[string]string) { a.notifier.Emit(cat, kind, f) },
		BaseURL:       func() string { return telegramBaseURL },
		Bus:           a.notifier.Bus,
		StartedAt:     time.Now(),
		ActionTimeout: func() time.Duration { return time.Second },
		Extra:         extra,
		ExtraStatus:   extraStatus,
		Status:        src,
		Commands:      tgCommands{a},
		Awake:         a.awake,
		Media:         noMedia{},
		Presets:       noPresets{},
		Notify:        noNotify{},
	})
	a.web = webui.New(webui.Deps{
		Config:           a.config,
		SaveConfig:       a.saveConfig,
		Version:          func() string { return a.version },
		Emit:             func(cat, kind string, f map[string]string) { a.notifier.Emit(cat, kind, f) },
		Restart:          func() { a.restart() },
		Logins:           a.logins,
		Features:         func() []string { return a.features(status.Battery{}, a.config()) },
		Logs:             a.journalLines,
		TelemetryHistory: a.tel.History,
		Extensions:       extWebUI(exts),
		Status:           src,
		Hub:              hub{a.st, a},
		Commands:         uiCommands{a},
		Awake:            a.awake,
		Media:            noMedia{},
		Presets:          noPresets{},
		Notify:           noNotify{},
		Telegram:         telegramInfo{a},
		Heartbeat:        noHeartbeat{},
		Trays:            noTrays{},
	})
	for _, x := range exts {
		if at, ok := x.(Attacher); ok {
			at.Attach(func(cat, kind string, f map[string]string) { a.notifier.Emit(cat, kind, f) }, func() string { return a.config().Telegram.Lang }, func() { a.tg.Reconcile() })
		}
	}
	return a
}

// ---- configuration ---------------------------------------------------------

func (a *agent) config() config.Config {
	a.cfgMu.RLock()
	defer a.cfgMu.RUnlock()
	return a.cfg
}

func (a *agent) setConfig(cfg config.Config) {
	a.cfgMu.Lock()
	a.cfg = cfg
	a.cfgMu.Unlock()
}

// saveConfig stores cfg (the WebUI's settings), makes the stored copy live
// and lets Telegram control follow it. The file keeps its folder's owner
// (keepDirOwner) and mode 0600.
func (a *agent) saveConfig(cfg config.Config) error {
	old := a.config().UpdateChannel
	stored, err := config.Save(a.dirs.Config, cfg)
	if err != nil {
		return err
	}
	if err := keepDirOwner(a.dirs.Config, filepath.Join(a.dirs.Config, config.FileName)); err != nil {
		logx.Printf("WARNING: %s owner not kept: %v", config.FileName, err)
	}
	a.setConfig(stored)
	a.tg.Reconcile()
	if stored.UpdateChannel != old {
		a.channelChanged(stored.UpdateChannel)
	}
	return nil
}

func (a *agent) statePath() string {
	if a.dirs.State == "" {
		return ""
	}
	return filepath.Join(a.dirs.State, core.StateFileName)
}

// ---- the catalogue -----------------------------------------------------------

// catalogue is the Linux command set: the power commands through logind,
// and lock (run only with a graphical session).
// Sleep and hibernate are there only when logind says they can be done
// right now (CanSuspend/CanHibernate "yes"); asked once at start.
func (a *agent) catalogue(ctx context.Context) map[string]core.Command {
	p := a.plat.Power()
	m := map[string]core.Command{
		"ping":          {Response: "OK"},
		"shutdown":      {Response: "Shutting down...", Execute: a.powerAction("shutdown", p.PowerOff)},
		"forceshutdown": {Response: "Force shutting down...", Execute: a.powerAction("forceshutdown", p.PowerOff)},
		"restart":       {Response: "Restarting...", Execute: a.powerAction("restart", p.Reboot)},
		// Offered only with a graphical session (supports, offered).
		"lock": {Response: "Locking...", Execute: a.lockSessions},
	}
	for _, c := range []struct {
		name, response string
		can            func(context.Context) (bool, error)
		run            func(context.Context) error
	}{
		{"suspend", "Suspending...", p.CanSuspend, p.Suspend},
		{"hibernate", "Hibernating...", p.CanHibernate, p.Hibernate},
	} {
		ctxCan, cancel := context.WithTimeout(ctx, 5*time.Second)
		ok, err := c.can(ctxCan)
		cancel()
		switch {
		case err != nil:
			logx.Printf("Power: %s unavailable (%v)", c.name, err)
		case !ok:
			logx.Printf("Power: %s not offered (logind says it cannot be done here)", c.name)
		default:
			m[c.name] = core.Command{Response: c.response, Execute: a.powerAction(c.name, c.run)}
		}
	}
	for _, ext := range a.exts {
		for name, cmd := range ext.Commands() {
			if _, taken := m[name]; taken {
				logx.Printf("Extension %s: command %s already exists, ignored", ext.Name(), name)
				continue
			}
			m[name] = cmd
		}
	}
	return m
}

// powerAction is a catalogue command's Execute: note it for power.stopping's
// reason, run it, log it, and raise system.exec_failed when logind refuses.
//
// Sleep does not stop the daemon, so nothing else tells the hub the PC is
// going away (the Windows client hears the suspend broadcast): it sends
// power.stopping itself first — the push sink delivers that one
// synchronously, bounded by its deadline.
func (a *agent) powerAction(name string, run func(context.Context) error) func() {
	return func() {
		a.hint.Note(name)
		if name == "suspend" || name == "hibernate" {
			a.notifier.Emit("power", "stopping", map[string]string{"reason": name})
		}
		ctx, cancel := context.WithTimeout(context.Background(), powerTimeout)
		defer cancel()
		if err := run(ctx); err != nil {
			logx.Printf("%s error: %v", name, err)
			a.notifier.Emit("system", "exec_failed", map[string]string{"command": name, "error": err.Error()})
			return
		}
		logx.Printf("%s ok", name)
	}
}

// lockSessions is the "lock" command: logind locks every session, as the
// Windows client locks them all. Not a power command, so no stop hint.
func (a *agent) lockSessions() {
	if _, ok := a.desk.current(); !ok {
		// Logged out between the check and the run.
		logx.Printf("lock error: no local graphical session")
		a.notifier.Emit("system", "exec_failed", map[string]string{"command": "lock", "error": "no local graphical session"})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), lockTimeout)
	defer cancel()
	if err := a.plat.LockSessions(ctx); err != nil {
		logx.Printf("lock error: %v", err)
		a.notifier.Emit("system", "exec_failed", map[string]string{"command": "lock", "error": err.Error()})
		return
	}
	logx.Printf("lock ok")
}

// features is stapi's Deps.Features: "awake" and "lock" while there is a
// local graphical session, and "suspend" and "hibernate" when the
// catalogue offers them (logind said yes at start, #191) - the driver keeps
// them off a Linux menu otherwise. Never nil.
func (a *agent) features(status.Battery, config.Config) []string {
	out := []string{}
	if a.desk.presentNow() {
		out = append(out, desktopFeatures...)
	}
	for _, name := range powerFeatures {
		if a.engine.Known(name) {
			out = append(out, name)
		}
	}
	return out
}

// powerFeatures are the sleep commands the status lists when logind allows
// them here (edge-driver.md §3.2).
var powerFeatures = []string{"suspend", "hibernate"}

// supports is stapi's Deps.Supports: the desktop commands, lock and
// keep-awake without a graphical session, and sleep or hibernate where
// logind does not allow them, are 501 unsupported. Anything else —
// including names nobody knows — goes on to the catalogue. It agrees with
// features: lock and awake are listed exactly when they are supported.
func (a *agent) supports(name string) bool {
	if desktopCommands[name] || action.IsMedia(name) {
		return false
	}
	if sessionCommands[name] {
		return a.desk.presentNow()
	}
	if name == "suspend" || name == "hibernate" {
		return a.engine.Known(name)
	}
	return true
}

// offered reports whether the catalogue command name may run now: lock
// only with a graphical session, so Telegram and the WebUI treat it as
// unknown on a server, as before.
func (a *agent) offered(name string) bool {
	if !a.engine.Known(name) {
		return false
	}
	return !sessionCommands[name] || a.desk.presentNow()
}

// emitAwakeChanged is the awake.changed push (device state, taps only), as
// on Windows.
func (a *agent) emitAwakeChanged(v status.AwakeView) {
	w := v.Wire()
	on := "false"
	if w.On {
		on = "true"
	}
	a.notifier.EmitDevice("awake", "changed", map[string]string{"on": on, "until": w.Until})
}

// graceCommands are the grace commands this catalogue has.
func (a *agent) graceCommands() []string {
	var out []string
	for _, name := range core.GraceCommandList() {
		if a.engine.Known(name) {
			out = append(out, name)
		}
	}
	return out
}

// ---- status sources ------------------------------------------------------------

// readMachineID is the app-specific machine id, or the host name with a
// log line when /etc/machine-id cannot be read.
func (a *agent) readMachineID() string {
	id, err := a.plat.MachineID()
	if err != nil || id == "" {
		logx.Printf("ST API: machine id unreadable (%v); falling back to the hostname", err)
		return hostname()
	}
	return id
}

func hostname() string {
	if h, err := os.Hostname(); err == nil && h != "" {
		return h
	}
	return "PC"
}

// errNoSession is the session query's answer without a local graphical
// session: a server (the status then leaves session.locked null).
var errNoSession = errors.New("no local graphical session")

// sources is the client's state as the surfaces read it.
type sources struct{ a *agent }

func (s sources) MachineID() string       { return s.a.machineID() }
func (sources) Hostname() string          { return hostname() }
func (s sources) LastShutdownClean() bool { return s.a.clean.Load() }
func (s sources) Update() status.Update {
	ch := s.a.config().UpdateChannel
	return core.UpdateInfo(s.a.version, s.a.latest.TagIn(ch), ch, func() string {
		s.a.state.Lock()
		defer s.a.state.Unlock()
		return s.a.state.Load(s.a.statePath()).LastNotifiedTag
	})
}
func (s sources) Schedule() map[string]any         { return core.ScheduleView(s.a.scheduler) }
func (s sources) LastCommand() *status.LastCommand { return s.a.last.Block() }
func (sources) Display() string                    { return "unknown" }
func (sources) IdleSeconds() (int64, bool)         { return 0, false }

// Session is the graphical session's lock state (logind's LockedHint,
// which the desktop's screen locker sets) and user, as the Windows client
// reports its WTS session; errNoSession on a server.
func (s sources) Session() (session.Info, error) {
	sess, ok := s.a.desk.current()
	if !ok {
		return session.Info{}, errNoSession
	}
	return session.Info{Locked: sess.Locked, User: sess.User}, nil
}
func (sources) Battery() status.Battery { return status.Battery{Percent: -1} }
func (sources) Activity(config.Config) status.Activity {
	return status.Activity{Apps: []status.ActivityApp{}}
}
func (sources) Audio(config.Config) status.Audio { return status.Audio{} }
func (sources) Media(config.Config) status.Media { return status.Media{Status: "none"} }
func (sources) TrayConnected() bool              { return false }
func (s sources) Telemetry() status.Telemetry    { return s.a.tel.Latest() }
func (sources) Processes() ([]string, error)     { return nil, nil }
func (s sources) LastRemote() tgcontrol.Remote {
	lr := s.a.last.Get()
	return tgcontrol.Remote{Command: lr.Command, From: lr.From, At: lr.At}
}

// WoLScan reads the NICs and their Wake-on-LAN state (stapi caches it for
// a minute) plus the public IP, like the Windows scan.
func (s sources) WoLScan() status.WoLStatus {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ifaces, err := s.a.plat.Interfaces(ctx)
	if err != nil {
		return status.WoLStatus{Error: "failed to list interfaces: " + err.Error()}
	}
	out := wolStatus(ifaces, s.a.plat.Addrs)
	if out.Error == "" {
		out.ExternalIP = wolscan.ExternalIP()
	}
	return out
}

// ---- commands per caller -------------------------------------------------------

// stCommands is the catalogue on behalf of SmartThings.
type stCommands struct{ a *agent }

func (c stCommands) Known(name string) bool { return c.a.offered(name) }
func (c stCommands) Dispatch(name, from string, mode stapi.Mode) time.Duration {
	m := core.ModeDefault
	switch mode {
	case stapi.ModeImmediate:
		m = core.ModeImmediate
	case stapi.ModeGrace:
		m = core.ModeGrace
	}
	deferred, _ := c.a.engine.Dispatch(name, from, power.OriginSmartThings, m)
	return deferred
}
func (c stCommands) Record(name, from string) { c.a.engine.Record(name, from, power.OriginSmartThings) }
func (c stCommands) Schedule(name string, delay time.Duration) error {
	return c.a.scheduler.Schedule(name, delay, power.OriginSmartThings)
}
func (c stCommands) Cancel(by string) bool {
	_, ok := c.a.scheduler.End(by, false)
	return ok
}

// tgCommands is the catalogue on behalf of the bot: at once, the bot asked
// for a confirmation (or a delay) already.
type tgCommands struct{ a *agent }

func (c tgCommands) Known(name string) bool  { return c.a.offered(name) }
func (c tgCommands) GraceCommands() []string { return c.a.graceCommands() }
func (c tgCommands) RunNow(name string) bool {
	if !c.a.offered(name) {
		return false
	}
	_, ok := c.a.engine.Dispatch(name, "telegram", power.OriginTelegram, core.ModeImmediate)
	return ok
}
func (c tgCommands) Schedule(name string, delay time.Duration) error {
	return c.a.scheduler.Schedule(name, delay, power.OriginTelegram)
}
func (c tgCommands) Take(by string) (string, bool)       { return c.a.scheduler.End(by, false) }
func (c tgCommands) TakeForRun(by string) (string, bool) { return c.a.scheduler.End(by, true) }
func (c tgCommands) GraceSeq(command string) (uint64, bool) {
	return c.a.scheduler.ActiveSeq(command, power.OriginRemote)
}

// uiCommands is the catalogue on behalf of the browser WebUI.
type uiCommands struct{ a *agent }

func (c uiCommands) RunNow(name, by string) bool {
	if !c.a.offered(name) {
		return false
	}
	_, ok := c.a.engine.Dispatch(name, by, power.OriginUI, core.ModeImmediate)
	return ok
}
func (c uiCommands) Schedule(command string, delay time.Duration) error {
	return c.a.scheduler.Schedule(command, delay, power.OriginUI)
}
func (c uiCommands) ScheduleAt(command string, at time.Time) error {
	return c.a.scheduler.ScheduleAt(command, at, power.OriginUI)
}
func (c uiCommands) CancelSchedule(by string) bool {
	_, ok := c.a.scheduler.End(by, false)
	return ok
}

// ---- what a server does not have -------------------------------------------------

type noMedia struct{}

func (noMedia) Run(context.Context, string, *int) (session.Result, error) {
	return session.Result{}, errUnsupported
}
func (noMedia) AudioView(useraction.Audio) status.Audio { return status.Audio{} }
func (noMedia) SessionPresent() bool                    { return false }
func (noMedia) Audio(config.Config) status.Audio        { return status.Audio{} }
func (noMedia) Media(config.Config) status.Media        { return status.Media{Status: "none"} }
func (noMedia) ReadAudio(context.Context) (useraction.Audio, error) {
	return useraction.Audio{}, errUnsupported
}
func (noMedia) ReadNowPlaying(context.Context) (useraction.NowPlaying, error) {
	return useraction.NowPlaying{}, errUnsupported
}

type noPresets struct{}

func (noPresets) Run(context.Context, config.Preset, string) error { return errUnsupported }
func (noPresets) Record(config.Preset, string, string)             {}

type noNotify struct{}

func (noNotify) Send(context.Context, config.NotifyPCConfig, string, string, string) (action.NotifyResult, error) {
	return action.NotifyResult{}, errUnsupported
}

// noHeartbeat and noTrays stand behind the tray endpoints, which the
// WebUI refuses on Linux anyway (no local peer trust, webui/os_linux.go).
type noHeartbeat struct{}

func (noHeartbeat) Now() time.Time                         { return time.Now() }
func (noHeartbeat) Target() (uint32, error)                { return 0, errNoSession }
func (noHeartbeat) Ignored(uint32, uint32)                 {}
func (noHeartbeat) Idle(int64)                             {}
func (noHeartbeat) Audio(useraction.Audio, time.Time)      {}
func (noHeartbeat) Media(useraction.NowPlaying, time.Time) {}

type noTrays struct{}

func (noTrays) Poll(context.Context, uint32, uint32) (session.Job, bool) { return session.Job{}, false }
func (noTrays) Reply(uint32, string, []byte) error                       { return session.ErrUnknownJob }
func (noTrays) Quit(uint32)                                              {}

// hub is the SmartThings side the WebUI shows. The client never touches
// the firewall (linux-agent.md §4.3), so there is no rule to report on.
type hub struct {
	*stapi.Server
	a *agent
}

func (hub) SSDPFirewallRule() bool { return true }
func (h hub) CommandFirewallRule() (int, bool, bool) {
	return h.a.config().Port, true, true
}

// telegramInfo is what the WebUI's notify tab asks about Telegram.
type telegramInfo struct{ a *agent }

func (telegramInfo) Client(token string) *telegram.Client {
	return core.NewTelegramClient(token, telegramBaseURL, logx.Printf)
}
func (telegramInfo) PCName(tg config.TelegramConfig) string { return core.TelegramPCName(tg) }
func (t telegramInfo) Polling() bool                        { return t.a.tg.Running() }
func (t telegramInfo) Conflict() (bool, time.Time)          { return t.a.tg.Conflict() }

// channelChanged follows a new update channel (#198): the file a plain
// user's `update --check` reads, and a check now so the status and the
// notification do not wait for the next daily one.
func (a *agent) channelChanged(channel string) {
	if err := writeUpdateChannel(a.dirs.Run, channel); err != nil {
		logx.Printf("WARNING: %s: %v", updateChannelFile, err)
	}
	if c := a.updates.Load(); c != nil {
		c.Kick()
	}
}
