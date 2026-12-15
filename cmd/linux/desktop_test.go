package main

import (
	"errors"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/service/status"
)

func statusOf(t *testing.T, a *agent) map[string]any {
	t.Helper()
	a.st.ResetRateLimit()
	code, st := stCall(t, a, "GET", "/st/v1/status", "")
	if code != http.StatusOK {
		t.Fatalf("status: %d", code)
	}
	return st
}

func featuresOf(st map[string]any) []string {
	out := []string{}
	list, _ := st["features"].([]any)
	for _, f := range list {
		out = append(out, f.(string))
	}
	return out
}

// With a local graphical session the client is a desktop: lock and awake
// run, the status lists them and reports the session and keep-awake state
// like the Windows client; the other desktop commands stay 501.
func TestAgentDesktopLockAndAwake(t *testing.T) {
	plat := newFakePlatform()
	sess := desktopSession()
	sess.Locked = true
	plat.setSession(sess)
	a := newTestAgent(t, plat, config.Config{SmartThings: config.SmartThingsConfig{ExposeSession: true, ExposeSessionUser: true}})

	st := statusOf(t, a)
	if got := featuresOf(st); !reflect.DeepEqual(got, []string{"awake", "lock", "hibernate"}) {
		t.Errorf("features = %q", got)
	}
	if s, _ := st["session"].(map[string]any); s["locked"] != true || s["user"] != "alice" {
		t.Errorf("session = %v", st["session"])
	}

	if code, out := stCall(t, a, "POST", "/st/v1/command", `{"command":"lock"}`); code != http.StatusOK || out["executed"] != true {
		t.Fatalf("lock: %d %v", code, out)
	}
	expectRan(t, plat, "lock")
	if lc := a.last.Get(); lc.Command != "lock" {
		t.Errorf("last_command = %+v", lc)
	}

	code, out := stCall(t, a, "POST", "/st/v1/command", `{"command":"awake","value":30}`)
	aw, _ := out["awake"].(map[string]any)
	if code != http.StatusOK || aw["on"] != true || aw["until"] == "" {
		t.Fatalf("awake: %d %v", code, out)
	}
	if len(plat.holds) != 1 {
		t.Fatalf("inhibitors taken = %d, want 1", len(plat.holds))
	}
	// A new period keeps the one inhibitor.
	if code, _ := stCall(t, a, "POST", "/st/v1/command", `{"command":"awake","value":0}`); code != http.StatusOK || len(plat.holds) != 1 {
		t.Fatalf("awake again: %d, %d inhibitors", code, len(plat.holds))
	}
	if aw, _ := statusOf(t, a)["awake"].(map[string]any); aw["on"] != true || aw["until"] != "" {
		t.Errorf("status awake = %v", aw)
	}
	if code, out := stCall(t, a, "POST", "/st/v1/command", `{"command":"awakeoff"}`); code != http.StatusOK || out["awake"].(map[string]any)["on"] != false {
		t.Fatalf("awakeoff: %d %v", code, out)
	}
	if !plat.holds[0].released {
		t.Error("awakeoff did not release the inhibitor")
	}

	a.st.ResetRateLimit()
	for _, body := range []string{`{"command":"turnscreenoff"}`, `{"command":"preset","value":1}`, `{"command":"volume","value":10}`} {
		if code, out := stCall(t, a, "POST", "/st/v1/command", body); code != http.StatusNotImplemented || out["error"] != "unsupported" {
			t.Errorf("%s: %d %v", body, code, out)
		}
	}
	if !(tgCommands{a}).Known("lock") {
		t.Error("Telegram does not offer lock on a desktop")
	}
}

// Logging out withdraws the features, ends keep-awake (and its push), and
// lock is unknown to Telegram and the WebUI again; logging in brings them
// back without a restart.
func TestAgentFollowsTheSession(t *testing.T) {
	plat := newFakePlatform()
	plat.setSession(desktopSession())
	a := newTestAgent(t, plat, config.Config{})
	var changes []status.AwakeView
	a.awake.onChange = func(v status.AwakeView) { changes = append(changes, v) }

	if _, err := a.awake.TurnOn(0); err != nil {
		t.Fatal(err)
	}
	plat.setSession(nil)
	if got := featuresOf(statusOf(t, a)); !reflect.DeepEqual(got, []string{"hibernate"}) {
		t.Errorf("features after log-out = %q", got)
	}
	if v := a.awake.View(); v.On || !plat.holds[0].released {
		t.Errorf("keep-awake after log-out: %+v, released %v", v, plat.holds[0].released)
	}
	if n := len(changes); n != 2 || changes[1].On {
		t.Errorf("awake changes = %+v", changes)
	}
	for _, body := range []string{`{"command":"lock"}`, `{"command":"awake"}`, `{"command":"awakeoff"}`} {
		if code, _ := stCall(t, a, "POST", "/st/v1/command", body); code != http.StatusNotImplemented {
			t.Errorf("%s after log-out: %d", body, code)
		}
	}
	if (tgCommands{a}).Known("lock") || (uiCommands{a}).RunNow("lock", "webui") {
		t.Error("lock still offered without a session")
	}
	if _, err := a.awake.TurnOn(10); !errors.Is(err, errUnsupported) {
		t.Errorf("TurnOn without a session: %v", err)
	}

	plat.setSession(desktopSession())
	if got := featuresOf(statusOf(t, a)); len(got) != 3 {
		t.Errorf("features after log-in = %q", got)
	}
}

// An inhibitor that dies on its own turns keep-awake off; one logind
// refuses is a 500 and leaves it off.
func TestAwakeInhibitorFailures(t *testing.T) {
	plat := newFakePlatform()
	plat.setSession(desktopSession())
	a := newTestAgent(t, plat, config.Config{})
	if _, err := a.awake.TurnOn(0); err != nil {
		t.Fatal(err)
	}
	plat.holds[0].end()
	deadline := time.Now().Add(2 * time.Second)
	for a.awake.View().On && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if a.awake.View().On {
		t.Fatal("keep-awake still on after the inhibitor ended")
	}

	plat.holdErr = errors.New("Access denied")
	if code, out := stCall(t, a, "POST", "/st/v1/command", `{"command":"awake"}`); code != http.StatusInternalServerError {
		t.Errorf("refused inhibitor: %d %v", code, out)
	}
	if a.awake.View().On {
		t.Error("on after a refused inhibitor")
	}
}

// A period ends on its timer, and on the wall clock when the timer was
// late (sleep stops the monotonic clock); the inhibitor goes with it.
func TestAwakePeriodExpires(t *testing.T) {
	plat := newFakePlatform()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	var fire func()
	c := newAwakeCtl(func() bool { return true }, plat.HoldIdle, nil)
	c.now = func() time.Time { return now }
	c.afterFunc = func(_ time.Duration, f func()) func() bool { fire = f; return func() bool { return true } }

	v, err := c.TurnOn(30)
	if err != nil || !v.On || !v.Until.Equal(now.Add(30*time.Minute)) {
		t.Fatalf("on: %+v %v", v, err)
	}
	now = now.Add(10 * time.Minute)
	fire() // early: re-armed for the rest
	if !c.View().On {
		t.Fatal("ended before its time")
	}
	now = now.Add(25 * time.Minute)
	c.Tick()
	if c.View().On || !plat.holds[0].released {
		t.Error("period past its end still on")
	}
	if _, err := c.TurnOn(config.AwakeMaxMinutes + 1); err == nil {
		t.Error("out-of-range minutes accepted")
	}
}

// One logind reading serves the TTL; a session gone ends keep-awake.
func TestDesktopCachesTheReading(t *testing.T) {
	plat := newFakePlatform()
	plat.setSession(desktopSession())
	now := time.Unix(1000, 0)
	gone := 0
	d := &desktop{find: plat.GraphicalSession, now: func() time.Time { return now }, ttl: 5 * time.Second, onGone: func() { gone++ }}
	for range 3 {
		if !d.presentNow() {
			t.Fatal("no session")
		}
	}
	if plat.sessions != 1 {
		t.Errorf("loginctl readings = %d, want 1", plat.sessions)
	}
	plat.setSession(nil)
	if !d.presentNow() {
		t.Error("cached reading dropped early")
	}
	now = now.Add(6 * time.Second)
	if d.presentNow() || gone != 1 {
		t.Errorf("after the TTL: present, gone=%d", gone)
	}
}
