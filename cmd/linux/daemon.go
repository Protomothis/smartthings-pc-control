package main

// `smartthings-pc-control run`: the systemd service (Type=notify).

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/internal/logx"
	"github.com/Protomothis/smartthings-pc-control/service/core"
)

const (
	// httpReadHeaderTimeout bounds a client's request headers (gosec
	// G112, Slowloris), as on Windows.
	httpReadHeaderTimeout = 10 * time.Second
	// setupPoll is how often a daemon without a secret looks at
	// config.json again.
	setupPoll = 5 * time.Second
	// stopJobsTimeout bounds the `systemctl list-jobs` look at a stop.
	stopJobsTimeout = time.Second
)

// setupHint is the log line of a daemon that has no secret yet.
const setupHint = "No secret set: the hub API stays off until one is set. Run `sudo smartthings-pc-control setup`."

// daemon is one run of the service.
type daemon struct {
	plat    platform
	version string
	dirs    paths
	exts    []Extension
	// poll is setupPoll; the tests shorten it.
	poll time.Duration
	// listen opens a TCP listener (net.Listen); the tests use port 0.
	listen func(addr string) (net.Listener, error)
	// ssdp runs the discovery responder (off in the tests: UDP 1900).
	ssdp bool
	// externalIP is power.started's public IP lookup (nil: wolscan).
	externalIP func() string
	// started is closed once the servers listen (tests).
	started chan struct{}
	agent   *agent
}

func newDaemon(plat platform, version string, dirs paths, exts ...Extension) *daemon {
	return &daemon{
		plat: plat, version: version, dirs: dirs, exts: exts,
		poll: setupPoll,
		ssdp: true,
		listen: func(addr string) (net.Listener, error) {
			return (&net.ListenConfig{}).Listen(context.Background(), "tcp", addr)
		},
		started: make(chan struct{}),
	}
}

// run serves until ctx ends (SIGTERM/SIGINT) and returns the exit code: 0
// for a stop, 1 when the servers could not start or the WebUI asked for a
// restart (systemd's Restart=on-failure then starts the service again).
//
// It never exits for a missing config.json or secret: the packages start
// the unit right after installing it. Until `setup` has set a secret it
// tells systemd it is ready, says what to do in the log and the status
// line, and waits — the hub API without a secret would let anyone on the
// LAN power the machine off.
func (d *daemon) run(ctx context.Context) int {
	logx.Printf("SmartThings PC Control %s (linux) starting; config %s, state %s", d.version, d.dirs.Config, d.dirs.State)
	if err := os.MkdirAll(d.dirs.State, 0o700); err != nil {
		logx.Printf("WARNING: state folder %s: %v (state.json is not kept)", d.dirs.State, err)
	}
	cfg, ok := d.waitForSecret(ctx)
	if !ok {
		d.notifyStopping()
		return 0
	}

	a := newAgent(d.plat, d.version, d.dirs, cfg, d.exts...)
	d.agent = a
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var restart atomic.Bool
	a.restart = func() {
		logx.Printf("Restart requested from the WebUI")
		restart.Store(true)
		cancel()
	}

	// The bus first: everything below may emit. The Telegram sink follows
	// the live config; the hub push rides on a raw tap.
	sink := &core.TelegramSink{Config: a.config, BaseURL: func() string { return telegramBaseURL }, Log: logx.Printf}
	// The add-ons' lines (#186: the Proxmox guests a host power-off takes
	// with it); nil without one.
	sink.Note = extNote(d.exts)
	sink.SetOnSent(a.tg.RememberGraceMessage)
	a.notifier.Start(sink, a.st.PushTap)

	statePath := a.statePath()
	a.clean.Store(a.state.TakeCleanShutdown(statePath))
	a.state.RecordVersion(statePath, d.version, a.notifier.Emit)
	a.state.RestoreSchedule(statePath, a.scheduler)

	cmdSrv, webSrv, err := d.serve(a, cfg)
	if err != nil {
		logx.Printf("ERROR: %v", err)
		a.notifier.Stop()
		return 1
	}
	a.tg.Start()
	if d.ssdp {
		a.st.StartSSDP()
	}
	// Before READY: whoever waited for the start may ask for the channel.
	if err := writeUpdateChannel(d.dirs.Run, a.config().UpdateChannel); err != nil {
		logx.Printf("WARNING: %s: %v (a plain user's `update --check` falls back to stable)", updateChannelFile, err)
	}
	if err := d.plat.NotifyReady(); err != nil {
		logx.Printf("sd_notify READY: %v", err)
	}
	d.notifyStatus(fmt.Sprintf("hub API on port %d", cfg.Port))
	close(d.started)

	stop := make(chan struct{})
	go core.EmitStarted(a.notifier.Emit, d.version, d.bootTime(), d.externalIP)
	// Update check: a notification only, the daemon never updates itself
	// (linux-agent.md §6.4); the event names the command that does.
	checker := core.NewUpdateChecker(a.state, statePath, d.version, &a.latest, a.notifier.Emit, logx.Printf)
	checker.Command = updateCommand
	checker.Channel = func() string { return a.config().UpdateChannel }
	a.updates.Store(checker)
	// The SSH login banner's notice (motd.go) follows every lookup.
	pruneUpdateNotice(d.dirs.State, d.version)
	checker.Result = func(latest string, newer bool) { syncUpdateNotice(d.dirs.State, d.version, latest, newer) }
	go checker.Run(stop)
	go a.watchDesktop(stop, awakeCheckEvery)
	// CPU/GPU usage and power (#188); idle while telemetry.enabled is off.
	go a.tel.Run(stop)
	for _, ext := range d.exts {
		logx.Printf("Extension %s starting", ext.Name())
		go ext.Start(stop)
	}

	<-ctx.Done()
	d.notifyStopping()
	reason := d.stopReason()
	logx.Printf("Service stopping (%s)", reason)
	a.state.MarkCleanShutdown(statePath)
	// The push sink delivers this one synchronously, before anything is
	// torn down (edge-driver doc §3.5).
	a.notifier.Emit("power", "stopping", map[string]string{"reason": reason})
	close(stop)
	a.awake.Shutdown() // the idle inhibitor goes with the daemon
	a.tg.Stop()
	a.st.StopSSDP()
	shutdown(cmdSrv)
	shutdown(webSrv)
	removeWebUIURL(d.dirs.Run)
	removeUpdateChannel(d.dirs.Run)
	a.notifier.Stop() // delivers what is queued
	if restart.Load() {
		return 1
	}
	return 0
}

// waitForSecret loads config.json and, while it has no secret, waits for
// one (ok false when ctx ends first).
func (d *daemon) waitForSecret(ctx context.Context) (config.Config, bool) {
	cfg := config.Load(d.dirs.Config)
	if cfg.Secret != "" {
		return cfg, true
	}
	logx.Printf("%s", setupHint)
	if err := d.plat.NotifyReady(); err != nil {
		logx.Printf("sd_notify READY: %v", err)
	}
	d.notifyStatus("waiting for setup: run sudo smartthings-pc-control setup")
	t := time.NewTicker(d.poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return cfg, false
		case <-t.C:
		}
		if cfg = config.Load(d.dirs.Config); cfg.Secret != "" {
			logx.Printf("Secret set; starting")
			return cfg, true
		}
	}
}

// serve opens the hub API port and the WebUI on the next one (loopback,
// or every address with remote access: webUIListen). A hub API port that
// cannot be opened is an error: nothing would reach the client. The WebUI
// is not: it is logged and the hub API serves on.
func (d *daemon) serve(a *agent, cfg config.Config) (cmd, web *http.Server, err error) {
	ln, err := d.listen(":" + strconv.Itoa(cfg.Port))
	if err != nil {
		return nil, nil, fmt.Errorf("hub API port %d: %w", cfg.Port, err)
	}
	mux := http.NewServeMux()
	mux.Handle("/st/v1/", a.st.Handler())
	cmd = newServer(mux)
	go serveOn(cmd, ln, "hub API")
	logx.Printf("Hub API listening on :%d", cfg.Port)

	webPort := cfg.Port + 1
	addr, remote, ok := webUIListen(cfg)
	if !ok {
		return cmd, nil, nil // run only gets here with a secret
	}
	wln, err := d.listen(addr)
	if err != nil {
		// The hub API works without it; say why the WebUI does not.
		logx.Printf("ERROR: WebUI port %d: %v (is another program using it?)", webPort, err)
		return cmd, nil, nil
	}
	h := a.web.LoopbackHandler(webPort)
	if remote {
		h = a.web.Handler(webPort, true)
	}
	web = newServer(h)
	go serveOn(web, wln, "WebUI")
	if remote {
		logx.Printf("WebUI listening on http://0.0.0.0:%d (remote access enabled)", webPort)
	} else {
		logx.Printf("WebUI listening on http://127.0.0.1:%d (this machine only; `setup --remote-webui` opens it to the LAN)", webPort)
	}
	if err := writeWebUIURL(d.dirs.Run, localWebUIURL(webPort)); err != nil {
		logx.Printf("WARNING: %s: %v (the app-menu entry falls back to the default port)", webUIURLFile, err)
	}
	return cmd, web, nil
}

func newServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: httpReadHeaderTimeout,
		ErrorLog:          logx.ErrorLog(),
	}
}

func serveOn(s *http.Server, ln net.Listener, what string) {
	if err := s.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logx.Printf("ERROR: %s server: %v", what, err)
	}
}

func shutdown(s *http.Server) {
	if s == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.Shutdown(ctx)
}

// stopReason explains a stop for power.stopping (§6.2): a power command
// this client ran in the last two minutes, else what systemd is about to
// do (a queued reboot or poweroff target), else app_stop — the service
// goes away and the machine stays on.
func (d *daemon) stopReason() string {
	if d.agent != nil {
		if r := d.agent.hint.Reason(""); r != "" {
			return r
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), stopJobsTimeout)
	defer cancel()
	if out, err := d.plat.Jobs(ctx); err == nil {
		if r := stopReasonFromJobs(out); r != "" {
			return r
		}
	}
	return "app_stop"
}

// bootTime is the machine's boot time, now when it cannot be read.
func (d *daemon) bootTime() time.Time {
	h, err := d.plat.Host()
	if err != nil || h.Boot.IsZero() {
		return time.Now()
	}
	return h.Boot
}

func (d *daemon) notifyStatus(s string) {
	if err := d.plat.NotifyStatus(s); err != nil {
		logx.Printf("sd_notify STATUS: %v", err)
	}
}

func (d *daemon) notifyStopping() {
	if err := d.plat.NotifyStopping(); err != nil {
		logx.Printf("sd_notify STOPPING: %v", err)
	}
}
