package gui

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows/registry"

	"github.com/Protomothis/smartthings-pc-control/internal/appid"
	"github.com/Protomothis/smartthings-pc-control/internal/release"
	"github.com/Protomothis/smartthings-pc-control/useraction"
)

// protocolScheme is the custom URI scheme the toast action buttons launch.
// It is registered per-user (HKCU, no elevation) and points back at this exe.
const protocolScheme = "stpc"

// registerToastProtocol (re-)registers stpc:// to this exe so toast buttons
// keep working after the exe moves. Called on every GUI start; idempotent.
func registerToastProtocol() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	root, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\`+protocolScheme, registry.ALL_ACCESS)
	if err != nil {
		return
	}
	defer root.Close()
	root.SetStringValue("", "URL:SmartThings PC Control")
	root.SetStringValue("URL Protocol", "")

	cmd, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\`+protocolScheme+`\shell\open\command`, registry.ALL_ACCESS)
	if err != nil {
		return
	}
	defer cmd.Close()
	cmd.SetStringValue("", fmt.Sprintf(`"%s" toast "%%1"`, exe))
}

// ensureToastShortcut creates or repairs the Start menu shortcut whose
// AUMID lets toasts show as banners (internal/appid). Called on every GUI
// start, off the UI thread; cheap (a read) when the shortcut is right.
// Best effort like registerToastProtocol: the GUI has no console to report
// to, and without the shortcut toasts still reach the notification center.
func ensureToastShortcut() { appid.EnsureToastShortcut() }

// The stpc:// actions the toast buttons launch: `exe toast stpc://<action>`.
const (
	toastArgRunNow = "runnow" // grace toast: run the scheduled command now
	toastArgCancel = "cancel" // grace toast: cancel it
	toastArgUpdate = "update" // update toast: open the update page and ask
)

// toastURI is the protocol URI of a toast action.
func toastURI(action string) string { return protocolScheme + "://" + action }

// toastAction is a toast button's request, parsed from its URI.
type toastAction int

const (
	toastNone   toastAction = iota // not ours, or an action this version does not know
	toastRunNow                    // stpc://runnow
	toastCancel                    // stpc://cancel
	toastUpdate                    // stpc://update
)

// parseToastAction reads the action of a toast button's URI. Windows hands
// it over as written in the toast, at times with a trailing slash
// ("stpc://runnow/"); case does not matter. Anything else is toastNone.
func parseToastAction(rawURL string) toastAction {
	s, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(rawURL)), protocolScheme+":")
	if !ok {
		return toastNone
	}
	s = strings.TrimLeft(s, "/")
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	switch s {
	case toastArgRunNow:
		return toastRunNow
	case toastArgCancel:
		return toastCancel
	case toastArgUpdate:
		return toastUpdate
	}
	return toastNone
}

// IsUpdateToastAction reports whether rawURL is the update toast's
// [지금 업데이트]. That one is not for the service: the `toast` process
// hands it to the app (ui.RunUpdateRequest), which opens its update page
// and asks there.
func IsUpdateToastAction(rawURL string) bool { return parseToastAction(rawURL) == toastUpdate }

// graceToastActions are the grace-period toast's Run now / Cancel buttons,
// which launch stpc:// back into this exe (registerToastProtocol).
func graceToastActions(lang Lang) []useraction.ToastAction {
	return []useraction.ToastAction{
		{Label: T(lang, "toast.runnow"), Arguments: toastURI(toastArgRunNow)},
		{Label: T(lang, "toast.cancel"), Arguments: toastURI(toastArgCancel)},
	}
}

// updateToastActions are the update toast's buttons. [지금 업데이트]
// launches stpc://update: the running app's update page with its
// question, never an install by itself. [나중에] only closes the toast —
// Windows handles a system "dismiss" without starting anything — and does
// not skip the version, so the once-per-version notice rule stands.
func updateToastActions(lang Lang) []useraction.ToastAction {
	return []useraction.ToastAction{
		{Label: T(lang, "toast.update"), Arguments: toastURI(toastArgUpdate)},
		{Label: T(lang, "toast.later"), Arguments: "dismiss", ActivationType: "system"},
	}
}

// ShowUpdateNotice pops the update-available toast with its two buttons
// and, when that fails (PowerShell unavailable, say), the plain
// notification it used to be. Blocks for the PowerShell run: call it off
// the UI thread.
func ShowUpdateNotice(l Lang, title, body string) {
	if useraction.ShowToast(title, body, updateToastActions(l)) != nil {
		_ = Notify(title, body)
	}
}

// showGraceToast pops a Windows toast with Run now / Cancel buttons for the
// scheduled command. title and message are already localised (they differ
// by origin, see #54). It is the PC notification's toast path
// (useraction.ShowToast): escaped XML, a fixed script, and the Start menu
// shortcut's AUMID (with any other app ID Windows keeps the toast out of
// sight in the notification center). Returns an error so the caller can
// fall back to a plain notification (Notify).
func showGraceToast(lang Lang, title, message string) error {
	return useraction.ShowToast(title, message, graceToastActions(lang))
}

// GraceNotice is the toast for a schedule that appeared or changed hands
// (a remote grace deferral replacing a local timer, or vice versa), so it
// can be run or cancelled straight from the notification. Both windows
// raise it from their schedule poll; no toolkit here.
type GraceNotice struct {
	// Key tells schedules apart: a new key is a new notice.
	Key string
	// Title is the toast's title; Text its line, the countdown sentence
	// the tray shows too ("'종료' 실행까지 05:30 남음").
	Title, Text string
	// Body is the line of the plain notification shown when the toast
	// with buttons cannot be.
	Body string
}

// NewGraceNotice describes the active schedule s; the zero GraceNotice
// (empty Key) when none is active. Origin decides the wording (#54): a
// remote grace deferral is "SmartThings … grace period", a timer set here
// is "scheduled from this app".
func NewGraceNotice(l Lang, s Schedule) GraceNotice {
	if !s.Active {
		return GraceNotice{}
	}
	remain := FormatCountdown(l, time.Duration(s.RemainingSec)*time.Second)
	cmd := CommandLabel(l, s.Command)
	countdownKey, titleKey := "schedule.countdown", "notify.schedule.title"
	if s.Origin == "remote" {
		countdownKey, titleKey = "schedule.countdown.remote", "notify.grace.title"
	}
	return GraceNotice{
		Key:   s.Origin + ":" + s.Command,
		Title: T(l, titleKey),
		Text:  fmt.Sprintf(T(l, countdownKey), cmd, remain),
		Body:  fmt.Sprintf(T(l, "notify.grace.body"), cmd, remain),
	}
}

// GraceWatch remembers the schedule last announced, so each one is
// announced once. Safe from any goroutine.
type GraceWatch struct {
	mu   sync.Mutex
	last string
}

// Next returns the notice to show for s, if s is a schedule not yet
// announced; a schedule that ends resets the watch.
func (g *GraceWatch) Next(l Lang, s Schedule) (GraceNotice, bool) {
	n := NewGraceNotice(l, s)
	g.mu.Lock()
	defer g.mu.Unlock()
	if n.Key == g.last {
		return n, false
	}
	g.last = n.Key
	return n, n.Key != ""
}

// ShowGraceNotice pops n as a Windows toast with Run now / Cancel buttons
// and, when that fails (PowerShell unavailable, say), as a plain
// notification. Blocks for the PowerShell run: call it off the UI thread.
func ShowGraceNotice(l Lang, n GraceNotice) {
	if showGraceToast(l, n.Title, n.Text) != nil {
		_ = Notify(n.Title, n.Body)
	}
}

// Notify shows a plain Windows notification (no buttons) under the app's
// Start menu AUMID, like the PC notifications (useraction.ShowToast).
// Blocks for the PowerShell run: call it off the UI thread.
func Notify(title, body string) error {
	return useraction.ShowToast(title, body, nil)
}

// HandleToastAction is invoked as `exe toast stpc://...` when the user
// clicks a grace toast button. It talks to the service API and exits.
// The update toast's button is the app's, not the service's (main.go
// checks IsUpdateToastAction first); an unknown action does nothing.
func HandleToastAction(rawURL string) {
	// A process of its own (`exe toast …`): Run never set webUIPort here.
	runToastAction(NewClient(localWebUIPort()), rawURL)
}

// toastAPI is what the toast buttons use of the service; *Client, or a
// fake in the tests.
type toastAPI interface {
	GetConfig() (Config, error)
	LocalLogin() error
	GetSchedule() (Schedule, error)
	CancelSchedule(by string) error
	TestCommand(name string) (string, error)
}

// runToastAction carries out one toast button.
func runToastAction(c toastAPI, rawURL string) {
	act := parseToastAction(rawURL)
	if act != toastRunNow && act != toastCancel {
		return // not a service action: no call, not even the login
	}
	// The schedule API needs a session when a secret is configured. This
	// process is the same exe in the same session as the tray, so the
	// service vouches for it like for the tray (#131); GetConfig only
	// tells whether a session is needed. Refused, the calls below fail
	// with 401 and nothing happens — the toast has no window to ask in.
	if _, err := c.GetConfig(); errors.Is(err, errUnauthorized) {
		_ = c.LocalLogin() // refused: see above
	}

	switch act {
	case toastCancel:
		c.CancelSchedule("toast")
	case toastRunNow:
		s, err := c.GetSchedule()
		if err != nil || !s.Active {
			return
		}
		if err := c.CancelSchedule("toast"); err != nil {
			return
		}
		c.TestCommand(s.Command)
	}
}

// trayConfigFile is the service's user-readable copy of the settings the
// app needs without a session (service/private_files.go). config.json
// itself, with the secret, is SYSTEM and Administrators only since #131;
// the app no longer reads it at all.
const trayConfigFile = "tray.json"

// localConfig is tray.json: what the GUI needs before it can talk to the
// service — the SmartThings port, because the WebUI/API listens on
// port+1 — and the heartbeat's switches.
type localConfig struct {
	Port int `json:"port"`
	// SmartThings carries the one flag the idle heartbeat needs (#77);
	// reading the file is cheaper than an authenticated /api/config call
	// every 30s, and the service rewrites it on every save.
	SmartThings struct {
		ExposeSession bool `json:"expose_session"`
	} `json:"smartthings"`
	// Media gates the heartbeat's audio block (#104). A pointer because a
	// missing key means on, the service's default.
	Media struct {
		Enabled *bool `json:"enabled"`
		// NowPlaying is the opt-in for the track in the media block
		// (#117); missing means off.
		NowPlaying bool `json:"now_playing"`
	} `json:"media"`
	// Debug turns the app's crash record on at start, before the service
	// answers (#133, debug.go); missing means off.
	Debug bool `json:"debug"`
	// UpdateChannel is the update channel (#198) for the checks the app
	// makes before it has read /api/config; missing means stable.
	UpdateChannel string `json:"update_channel"`
}

// readLocalConfig parses tray.json next to the exe; zero values when the
// file is missing or unreadable (an older service, or one that has not
// started yet: the default port, and port.go follows the real one later).
func readLocalConfig() localConfig {
	exe, err := os.Executable()
	if err != nil {
		return localConfig{}
	}
	return readLocalConfigFile(filepath.Join(filepath.Dir(exe), trayConfigFile))
}

// readLocalConfigFile is readLocalConfig for one path.
func readLocalConfigFile(path string) localConfig {
	var cfg localConfig
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg
	}
	json.Unmarshal(data, &cfg)
	return cfg
}

// localExposeSession reports whether the service currently publishes the
// session block (smartthings.expose_session, edge-driver doc §3.2). A
// missing key means off, matching the service's default.
func localExposeSession() bool { return readLocalConfig().SmartThings.ExposeSession }

// localMediaEnabled reports media.enabled (#104); a missing key (or no
// tray.json at all) means on, matching the service's default.
func localMediaEnabled() bool {
	on := readLocalConfig().Media.Enabled
	return on == nil || *on
}

// localNowPlaying reports the media.now_playing opt-in (#117): whether the
// heartbeat's media block may carry the track and the app.
func localNowPlaying() bool { return readLocalConfig().Media.NowPlaying }

// LocalUpdateChannel is tray.json's update channel (#198): "stable"
// when the key or the file is missing.
func LocalUpdateChannel() string { return release.NormalizeChannel(readLocalConfig().UpdateChannel) }

// defaultWebUIPort is the API port when tray.json is absent (SmartThings
// port 5001 + 1).
const defaultWebUIPort = 5002

// localWebUIPort returns the service's WebUI/API port (SmartThings port +
// 1, matching service/webui_wiring.go), defaulting to 5002 when tray.json has
// no usable port. Read at startup, and again while the service is
// unreachable to follow a port change once it has restarted (port.go).
func localWebUIPort() int {
	if p := readLocalConfig().Port; p >= 1 && p < 65535 {
		return p + 1
	}
	return defaultWebUIPort
}
