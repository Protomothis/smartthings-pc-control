package stapi

import (
	"net/http"
	"runtime"
	"sync"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/internal/httpx"
	"github.com/Protomothis/smartthings-pc-control/internal/logx"
	"github.com/Protomothis/smartthings-pc-control/service/session"
	"github.com/Protomothis/smartthings-pc-control/service/status"
)

// ---- status (§3.2) ---------------------------------------------------------

// Status is the §3.2 status document. Push bodies carry the very same
// object (§3.5), so the driver never needs a diff.
type Status struct {
	Protocol       int    `json:"protocol"`
	ServiceVersion string `json:"service_version"`
	// Platform is the client's OS, runtime.GOOS ("windows" or "linux", #185).
	// A service without the key is Windows.
	Platform          string              `json:"platform"`
	MachineID         string              `json:"machine_id"`
	Hostname          string              `json:"hostname"`
	Power             string              `json:"power"`
	UptimeSeconds     int64               `json:"uptime_seconds"`
	LastShutdownClean bool                `json:"last_shutdown_clean"`
	SecretSet         bool                `json:"secret_set"`
	Grace             status.Grace        `json:"grace"`
	Schedule          map[string]any      `json:"schedule"`
	LastCommand       *status.LastCommand `json:"last_command"`
	Update            status.Update       `json:"update"`
	WoL               status.WoL          `json:"wol"`
	Display           string              `json:"display"`
	Session           status.Session      `json:"session"`
	// Features names the v1.2.0 additions this service offers
	// (docs/design/media-notify.md §3); the driver checks it before it
	// shows or sends anything that needs them. An older service has no
	// key at all. Always an array, never null.
	Features []string `json:"features"`
	// Awake is the keep-awake state (#111, §12).
	Awake status.Awake `json:"awake"`
	// Battery is the newest GetSystemPowerStatus reading (#112, §13). A
	// desktop reports present=false, and "battery" is then left out of
	// Features so the driver keeps the profile without a battery.
	Battery status.Battery `json:"battery"`
	// Activity is the opt-in running-app block (#110, #123, §11): one
	// entry per filled watch slot (1–5) in slot order, and the top one
	// (the running app in the lowest slot).
	Activity status.Activity `json:"activity"`
	// Audio is the default playback device's last known state (#104, §3).
	Audio status.Audio `json:"audio"`
	// Media is the system media session (#117, §15): the status, and the
	// track with the media.now_playing opt-in.
	Media status.Media `json:"media"`
	// Presets are the registered preset slots and their names (#109, §10),
	// in slot order; never null. What a slot runs never leaves this PC.
	Presets []status.PresetRef `json:"presets"`
	// Tray says whether the tray app takes the user-session commands
	// (#164); without it they answer 409 tray_unavailable. The driver
	// does not read it (yet); unknown keys are ignored there.
	Tray status.Tray `json:"tray"`
	// Telemetry is CPU/memory/GPU usage and power (#188, #199): always an object, each
	// figure a number or null. "telemetry" is in Features only while at
	// least one figure is known. It never causes a push: the figures ride
	// on polls and on pushes sent for other events.
	Telemetry status.Telemetry `json:"telemetry"`
	// Extensions are the optional add-ons' blocks (Deps.Extensions, #186):
	// "proxmox" is {"running":n,"total":m} or {"error":code}. Absent while
	// no add-on has one, and never listed in Features. The driver does not
	// read it (yet).
	Extensions map[string]any `json:"extensions,omitempty"`
}

// extensions is Deps.Extensions, nil when there is none or it is empty.
func (s *Server) extensions() map[string]any {
	if s.d.Extensions == nil {
		return nil
	}
	if m := s.d.Extensions(); len(m) > 0 {
		return m
	}
	return nil
}

// withTelemetry is the features list with "telemetry" added when t has a
// figure. It sits outside features (and Deps.Features) because it depends
// on the machine and the moment, the same on every client.
func withTelemetry(features []string, t status.Telemetry) []string {
	if t.Any() {
		return append(features, "telemetry")
	}
	return features
}

// features lists what this service supports right now. Some entries depend
// on the machine (a battery) rather than on the version, and some on a
// setting: "activity" is listed only while activity.enabled is on, the
// media entries only while media.enabled is.
func features(b status.Battery, cfg config.Config) []string {
	out := []string{"awake"}
	if b.Present {
		out = append(out, "battery")
	}
	if cfg.Activity.Enabled {
		out = append(out, "activity")
	}
	out = append(out, mediaFeatures(cfg)...)
	// Unlike media, "notify" (#106) is listed whatever notify_pc.enabled
	// says: the driver sends and shows the 403 notify_disabled as "PC 알림
	// 꺼짐", where a missing feature would read as "not supported".
	out = append(out, "notify")
	// "presets" (#109) likewise, even with no preset registered: the driver
	// then says "slot empty" instead of "not supported", and hides the empty
	// slots through status presets.
	out = append(out, "presets")
	return out
}

// features is Deps.Features, or the Windows set without one.
func (s *Server) features(b status.Battery, cfg config.Config) []string {
	if s.d.Features != nil {
		return s.d.Features(b, cfg)
	}
	return features(b, cfg)
}

// mediaFeatures are the §3 features entries media.enabled turns on, plus
// "nowplaying" with the media.now_playing opt-in (#117).
func mediaFeatures(cfg config.Config) []string {
	if !cfg.Media.Enabled {
		return nil
	}
	if cfg.Media.NowPlaying {
		return []string{"audio", "media", "nowplaying"}
	}
	return []string{"audio", "media"}
}

// presetList is the status "presets" array: slot order, never null.
func presetList(ps []config.Preset) []status.PresetRef {
	out := make([]status.PresetRef, 0, len(ps))
	for _, p := range config.NormalizePresets(ps) {
		out = append(out, status.PresetRef{Slot: p.Slot, Name: p.Name})
	}
	return out
}

// ---- wol (§3.2, #96) -------------------------------------------------------

// wolCacheTTL is how long the adapter scan is kept: the driver polls the
// status every 10–30s and each scan runs a PowerShell query.
const wolCacheTTL = time.Minute

// wolCache keeps the newest adapter scan. The value has a lock of its own,
// held only to copy it, and the scan another: a status build that has to
// scan (about a second of PowerShell, up to three more when the public IP
// is due) must never hold up the power.stopping push, which takes whatever
// is here without scanning (wolCached).
type wolCache struct {
	scanMu sync.Mutex // one scan at a time
	mu     sync.Mutex // val and at
	val    status.WoLStatus
	at     time.Time
}

// wolFresh returns the cached scan while it is younger than wolCacheTTL.
func (s *Server) wolFresh() (status.WoLStatus, bool) {
	s.wol.mu.Lock()
	defer s.wol.mu.Unlock()
	if s.wol.at.IsZero() || time.Since(s.wol.at) > wolCacheTTL {
		return status.WoLStatus{}, false
	}
	return s.wol.val, true
}

// wolScan returns the adapter scan, refreshing it at most once per
// wolCacheTTL.
func (s *Server) wolScan() status.WoLStatus {
	if v, ok := s.wolFresh(); ok {
		return v
	}
	s.wol.scanMu.Lock()
	defer s.wol.scanMu.Unlock()
	// Whoever held scanMu before us may have refreshed it meanwhile.
	if v, ok := s.wolFresh(); ok {
		return v
	}
	v := s.d.Status.WoLScan()
	s.wol.mu.Lock()
	s.wol.val, s.wol.at = v, time.Now()
	s.wol.mu.Unlock()
	return v
}

// wolCached returns the newest scan whatever its age and never scans; it
// is empty before the first scan. The power.stopping push reads this.
func (s *Server) wolCached() status.WoLStatus {
	s.wol.mu.Lock()
	defer s.wol.mu.Unlock()
	return s.wol.val
}

// ResetWoLCache drops the cached scan, so the next status scans again
// (tests).
func (s *Server) ResetWoLCache() {
	s.wol.mu.Lock()
	s.wol.val, s.wol.at = status.WoLStatus{}, time.Time{}
	s.wol.mu.Unlock()
}

// WoLView builds the §3.2 wol block from the (cached) adapter scan, with
// the adapter cfg selects marked, and alongside it the pick the automatic
// rule would make whatever wol_mac says. The app's adapter dropdown labels
// its first entry with that second value ("자동 (이더넷 ·
// B4-2E-99-45-B4-F5)"), so it has to be computed even while a manual MAC
// is in force. Both are null when this PC has no adapter with a MAC. The
// config is read on every call, so a changed wol_mac takes effect on the
// next poll without a restart.
func (s *Server) WoLView(cfg config.SmartThingsConfig) (block status.WoL, auto *status.WoLSelected) {
	return s.wolViewOf(s.wolScan(), cfg)
}

// wolViewOf is WoLView over a scan the caller already has.
func (s *Server) wolViewOf(scan status.WoLStatus, cfg config.SmartThingsConfig) (block status.WoL, auto *status.WoLSelected) {
	hubIP := s.lastHubLocalIP()

	sel, haveSel := selectWoLAdapter(scan.Adapters, cfg.WoLMAC, hubIP)
	if autoSel, ok := selectWoLAdapter(scan.Adapters, "", hubIP); ok {
		auto = selectedView(autoSel)
	}

	block = status.WoL{Adapters: []status.WoLAdapter{}}
	if haveSel {
		block.Selected = selectedView(sel)
		// §3.2: readiness is about the adapter that will actually be woken,
		// not about "some adapter, somewhere, has WoL on".
		block.Ready = sel.WoLEnabled
	}
	for _, a := range scan.Adapters {
		mac := config.NormalizeMAC(a.MacAddress)
		block.Adapters = append(block.Adapters, status.WoLAdapter{
			Name:       a.Name,
			MAC:        a.MacAddress,
			IP:         adapterIPv4(a),
			WoLEnabled: a.WoLEnabled,
			WoLCapable: a.WoLCapable,
			WoLUnknown: a.WoLUnknown,
			Selected:   haveSel && mac != "" && mac == sel.MAC,
		})
	}
	return block, auto
}

// selectedView is the wire form of a choice.
func selectedView(s wolSelection) *status.WoLSelected {
	return &status.WoLSelected{
		Name:       s.Name,
		MAC:        s.MAC,
		IP:         s.IP,
		WoLEnabled: s.WoLEnabled,
		WoLCapable: s.WoLCapable,
		WoLUnknown: s.WoLUnknown,
		Source:     s.Source,
	}
}

// ---- schedule and session --------------------------------------------------

// scheduleView is the schedule slot under the §3.2 key names. The wire
// form of /api/schedule (executeAt/remainingSec) stays as it is for the
// app.
func (s *Server) scheduleView() map[string]any {
	sch := s.d.Status.Schedule()
	if sch["active"] != true {
		return map[string]any{"active": false}
	}
	return map[string]any{
		"active":            true,
		"command":           sch["command"],
		"origin":            sch["origin"],
		"remaining_seconds": sch["remainingSec"],
		"execute_at":        sch["executeAt"], // RFC3339, local offset
	}
}

// sessionInfo builds the session block for the live config. The lock
// state and the user name come from WTS; the idle time comes from the tray
// app's heartbeat (#77) and is independent of them, so a machine with no
// tray app still reports the lock state and one with WTS refusing still
// reports the idle time.
//
// fromCache (the power.stopping push) asks WTS nothing and reports what the
// last status build learned instead.
func (s *Server) sessionInfo(cfg config.SmartThingsConfig, fromCache bool) status.Session {
	if !cfg.ExposeSession {
		return status.Session{Exposed: false}
	}
	out := status.Session{Exposed: true}
	if idle, ok := s.d.Status.IdleSeconds(); ok {
		out.IdleSeconds = &idle
	}
	var info session.Info
	if fromCache {
		var ok bool
		if info, ok = s.memo.lastSession(); !ok {
			return out
		}
	} else {
		var err error
		info, err = s.d.Status.Session()
		s.memo.noteSession(info, err == nil)
		if err != nil {
			// Nobody is logged in, or WTS refused: locked stays null
			// rather than guessing.
			logx.Printf("ST API: session info unavailable: %v", err)
			return out
		}
	}
	locked := info.Locked
	out.Locked = &locked
	if cfg.ExposeSessionUser {
		out.User = info.User
	}
	return out
}

// handleStatus serves GET /st/v1/status.
func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, s.BuildStatus(s.d.Config()))
}

// statusMemo is what the last full status build learned from the sources
// that are not plain memory reads — the WTS session query and the update
// record (state.json until the release checker has run) — for the
// power.stopping push, which must not wait on either (§3.5).
type statusMemo struct {
	mu        sync.Mutex
	session   session.Info
	sessionOK bool
	update    status.Update
	updateOK  bool
}

func (m *statusMemo) noteSession(info session.Info, ok bool) {
	m.mu.Lock()
	m.session, m.sessionOK = info, ok
	m.mu.Unlock()
}

// lastSession is the newest successful session query; false when the last
// query failed or none has run.
func (m *statusMemo) lastSession() (session.Info, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.session, m.sessionOK
}

func (m *statusMemo) noteUpdate(u status.Update) {
	m.mu.Lock()
	m.update, m.updateOK = u, true
	m.mu.Unlock()
}

func (m *statusMemo) lastUpdate() (status.Update, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.update, m.updateOK
}

// updateView is the update block: from the source, or with fromCache from
// the last build (the source itself only before the first one).
func (s *Server) updateView(fromCache bool) status.Update {
	if fromCache {
		if u, ok := s.memo.lastUpdate(); ok {
			return u
		}
	}
	u := s.d.Status.Update()
	s.memo.noteUpdate(u)
	return u
}

// BuildStatus assembles the §3.2 status document for cfg.
func (s *Server) BuildStatus(cfg config.Config) Status { return s.buildStatus(cfg, false) }

// StoppingStatus is the status document the power.stopping push carries
// (§3.5): the same document, but built from memory only. The WoL block is
// the newest adapter scan whatever its age, and the session and update
// blocks are what the last full build saw — nothing here runs PowerShell,
// asks WTS, reads a file or goes to the network, so the push leaves within
// its deadline. Every other block is an in-memory reading in any case.
func (s *Server) StoppingStatus(cfg config.Config) Status { return s.buildStatus(cfg, true) }

func (s *Server) buildStatus(cfg config.Config, fromCache bool) Status {
	src := s.d.Status
	bat := src.Battery()
	scan := s.wolCached()
	if !fromCache {
		scan = s.wolScan()
	}
	block, _ := s.wolViewOf(scan, cfg.SmartThings)
	tel := src.Telemetry().Gate(cfg.Telemetry.Enabled)
	return Status{
		Protocol:       Protocol,
		ServiceVersion: s.d.Version(),
		Platform:       runtime.GOOS,
		MachineID:      src.MachineID(),
		Hostname:       src.Hostname(),
		// Answering at all proves the PC is awake (§3.2); sleep and
		// shutdown are the driver's job to infer.
		Power: "on",
		// Uptime describes the PC, not this process: the driver shows it
		// next to the power state.
		UptimeSeconds:     int64(sinceBoot() / time.Second),
		LastShutdownClean: src.LastShutdownClean(),
		SecretSet:         cfg.Secret != "",
		Grace:             status.Grace{Enabled: cfg.ShutdownGrace, Seconds: int(cfg.GraceDuration() / time.Second)},
		Schedule:          s.scheduleView(),
		LastCommand:       src.LastCommand(),
		Update:            s.updateView(fromCache),
		WoL:               block,
		Display:           src.Display(),
		Session:           s.sessionInfo(cfg.SmartThings, fromCache),
		Features:          withTelemetry(s.features(bat, cfg), tel),
		Awake:             s.d.Awake.View().Wire(),
		Battery:           bat,
		Activity:          src.Activity(cfg),
		Audio:             src.Audio(cfg),
		Media:             src.Media(cfg),
		Presets:           presetList(cfg.Presets),
		Tray:              status.Tray{Connected: src.TrayConnected()},
		Telemetry:         tel,
		Extensions:        s.extensions(),
	}
}
