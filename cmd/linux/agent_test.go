package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/internal/linuxsys"
)

const testSecret = "s3cret-test"

func newTestAgent(t *testing.T, plat *fakePlatform, cfg config.Config) *agent {
	t.Helper()
	cfg.Secret = testSecret
	a := newAgent(plat, "v1.3.0-test", paths{Config: t.TempDir(), State: t.TempDir()}, cfg.WithDefaults())
	a.desk.ttl = 0 // every read asks the fake, so a test can log in and out
	t.Cleanup(func() { a.scheduler.End("test", false); a.awake.Shutdown() })
	return a
}

// stCall sends one authenticated /st/v1 request.
func stCall(t *testing.T, a *agent, method, path, body string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr = "10.0.0.20:51234"
	r.Header.Set("X-PC-Secret", testSecret)
	w := httptest.NewRecorder()
	a.st.Handler().ServeHTTP(w, r)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func expectRan(t *testing.T, plat *fakePlatform, want string) {
	t.Helper()
	select {
	case got := <-plat.ran:
		if got != want {
			t.Fatalf("ran %s, want %s", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("%s did not run", want)
	}
}

// The desktop commands, and sleep where logind refuses it, answer 501
// unsupported; the status lists no desktop feature, and of the sleep
// commands only the one logind allows (#191: the driver hides the other).
func TestAgentRefusesDesktopCommands(t *testing.T) {
	plat := newFakePlatform() // no suspend, hibernate allowed
	a := newTestAgent(t, plat, config.Config{})

	for _, body := range []string{
		`{"command":"lock"}`, `{"command":"turnscreenoff"}`, `{"command":"turnscreenon"}`,
		`{"command":"awake"}`, `{"command":"preset","value":1}`, `{"command":"volume","value":10}`,
		`{"command":"playpause"}`, `{"command":"suspend"}`,
	} {
		if code, out := stCall(t, a, "POST", "/st/v1/command", body); code != http.StatusNotImplemented || out["error"] != "unsupported" {
			t.Errorf("%s: %d %v", body, code, out)
		}
	}
	if code, _ := stCall(t, a, "POST", "/st/v1/notify", `{"title":"x","text":"y"}`); code != http.StatusNotImplemented {
		t.Errorf("notify: %d", code)
	}
	if code, _ := stCall(t, a, "POST", "/st/v1/command", `{"command":"bogus"}`); code != http.StatusBadRequest {
		t.Errorf("unknown command: %d", code)
	}

	a.st.ResetRateLimit() // ten requests a second per source (§3.1)
	code, st := stCall(t, a, "GET", "/st/v1/status", "")
	if code != http.StatusOK {
		t.Fatalf("status: %d", code)
	}
	if f, ok := st["features"].([]any); !ok || len(f) != 1 || f[0] != "hibernate" {
		t.Errorf("features = %#v, want [hibernate]", st["features"])
	}
	plat.canHibernate = false
	bare := newTestAgent(t, plat, config.Config{}) // the catalogue is read at start
	if got := featuresOf(statusOf(t, bare)); len(got) != 0 {
		t.Errorf("features without sleep = %q, want []", got)
	}
	if st["machine_id"] != "6c3f0e7a-0000-4000-8000-000000000001" || st["power"] != "on" {
		t.Errorf("status = %v", st)
	}
}

// The power commands keep the Windows semantics (§3.3): the grace period
// defers them and DELETE /st/v1/schedule cancels; immediate runs logind at
// once; a refused hibernate is system.exec_failed, not a crash.
func TestAgentPowerCommands(t *testing.T) {
	plat := newFakePlatform()
	a := newTestAgent(t, plat, config.Config{ShutdownGrace: true, GraceSeconds: 60})

	code, out := stCall(t, a, "POST", "/st/v1/command", `{"command":"shutdown"}`)
	if code != http.StatusOK || out["executed"] != false {
		t.Fatalf("grace shutdown: %d %v", code, out)
	}
	if sch, _ := out["schedule"].(map[string]any); sch["active"] != true || sch["origin"] != "remote" {
		t.Errorf("schedule = %v", out["schedule"])
	}
	if code, out := stCall(t, a, "DELETE", "/st/v1/schedule", ""); code != http.StatusOK || out["cancelled"] != true {
		t.Errorf("cancel: %d %v", code, out)
	}

	if code, out := stCall(t, a, "POST", "/st/v1/command", `{"command":"restart","mode":"immediate"}`); code != http.StatusOK || out["executed"] != true {
		t.Fatalf("immediate restart: %d %v", code, out)
	}
	expectRan(t, plat, "reboot")
	if lc := a.last.Get(); lc.Command != "restart" || lc.Origin != "smartthings" {
		t.Errorf("last_command = %+v", lc)
	}

	if code, _ := stCall(t, a, "POST", "/st/v1/command", `{"command":"hibernate","mode":"immediate"}`); code != http.StatusOK {
		t.Fatalf("hibernate: %d", code)
	}
	expectRan(t, plat, "hibernate")

	if code, out := stCall(t, a, "POST", "/st/v1/command", `{"command":"shutdown","minutes":30}`); code != http.StatusOK {
		t.Fatalf("schedule: %d %v", code, out)
	}
	if cur, ok := a.scheduler.Current(); !ok || cur.Command != "shutdown" || cur.Origin.String() != "smartthings" {
		t.Errorf("scheduled %+v %v", cur, ok)
	}
}

// Telegram offers only what the catalogue has.
func TestAgentTelegramGraceCommands(t *testing.T) {
	plat := newFakePlatform()
	a := newTestAgent(t, plat, config.Config{})
	got := strings.Join(tgCommands{a}.GraceCommands(), ",")
	if got != "hibernate,restart,shutdown" {
		t.Errorf("grace commands = %s", got)
	}
	plat2 := newFakePlatform()
	plat2.canSuspend = true
	if got := strings.Join(tgCommands{newTestAgent(t, plat2, config.Config{})}.GraceCommands(), ","); got != "hibernate,restart,shutdown,suspend" {
		t.Errorf("with suspend = %s", got)
	}
}

// The NICs map to the Windows scan's shape; a bridged NIC lends the
// bridge's address so the hub's subnet still finds it.
func TestWoLStatus(t *testing.T) {
	ifaces := []linuxsys.NetInterface{
		{Name: "enp1s0", MAC: "b4:2e:99:45:b4:f5", OperState: "up", Bridge: "vmbr0", WoL: linuxsys.WoL{Supported: "pumbg", Enabled: "g"}},
		{Name: "wlp2s0", MAC: "aa:bb:cc:dd:ee:ff", OperState: "down", Wireless: true, WoL: linuxsys.WoL{Supported: "pumbg", Enabled: "d"}},
	}
	addrs := map[string][]string{"vmbr0": {"192.168.1.10"}}
	got := wolStatus(ifaces, func(n string) []string { return addrs[n] })
	if !got.Ready || len(got.Adapters) != 2 || got.Warning != "" {
		t.Fatalf("scan = %+v", got)
	}
	a := got.Adapters[0]
	if a.MacAddress != "B4-2E-99-45-B4-F5" || a.Status != "Up" || !a.WoLEnabled || len(a.IPs) != 1 || a.IPs[0] != "192.168.1.10" {
		t.Errorf("enp1s0 = %+v", a)
	}
	if b := got.Adapters[1]; b.WoLEnabled || !b.WoLCapable || wolAdvice(b) == "" {
		t.Errorf("wlp2s0 = %+v", b)
	}
	if s := wolStatus([]linuxsys.NetInterface{{Name: "eth0", MAC: "00:11:22:33:44:55"}}, func(string) []string { return nil }); s.Warning == "" || s.Ready {
		t.Errorf("no ethtool: %+v", s)
	}
}

// #190: inside the rc2 unit (no CAP_NET_ADMIN) ethtool printed the link
// settings but, for Wake-on, only "netlink error: Operation not permitted"
// on stderr. That adapter is unknown - not "off", which the driver showed
// as "WoL 꺼짐" on a NIC with Wake-on: g.
func TestWoLUnreadableIsUnknown(t *testing.T) {
	denied := linuxsys.ParseEthtoolWoL([]byte("Settings for enp130s0:\n\tSpeed: 2500Mb/s\n\tLink detected: yes\n"))
	plat := newFakePlatform()
	plat.ifaces = []linuxsys.NetInterface{{Name: "enp130s0", MAC: "b4:2e:99:45:b4:f5", OperState: "up", WoL: denied}}
	a := newTestAgent(t, plat, config.Config{})

	scan := sources{a}.WoLScan()
	ad := scan.Adapters[0]
	if !ad.WoLUnknown || scan.Warning != wolWarningUnknown || wolWord(ad) != "unknown" || wolAdvice(ad) != "" {
		t.Fatalf("scan = %+v", scan)
	}
	wol, _ := statusOf(t, a)["wol"].(map[string]any)
	sel, _ := wol["selected"].(map[string]any)
	if sel["wol_unknown"] != true {
		t.Errorf("wol = %v", wol)
	}
	// A read adapter carries no wol_unknown key at all (the Windows wire form).
	plat.ifaces[0].WoL = linuxsys.WoL{Supported: "pumbg", Enabled: "g"}
	a.st.ResetWoLCache()
	wol, _ = statusOf(t, a)["wol"].(map[string]any)
	sel, _ = wol["selected"].(map[string]any)
	if _, ok := sel["wol_unknown"]; ok || sel["wol_enabled"] != true || wol["ready"] != true {
		t.Errorf("wol after a read = %v", wol)
	}
}

func TestStopReasonFromJobs(t *testing.T) {
	for out, want := range map[string]string{
		"":                                   "",
		"812 reboot.target start waiting\n":  "restart",
		"77 poweroff.target start waiting\n": "shutdown",
		"5 nginx.service stop running\n9 halt.target start waiting": "shutdown",
		"5 nginx.service restart running\n":                         "",
	} {
		if got := stopReasonFromJobs([]byte(out)); got != want {
			t.Errorf("%q: %q, want %q", out, got, want)
		}
	}
}
