package proxmox

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Protomothis/smartthings-pc-control/service/notify"
	"github.com/Protomothis/smartthings-pc-control/service/webui"
)

// onExt is an extension that is on with a token made in PVE holding privs.
func onExt(t *testing.T, n *fakeNode, control bool, privs ...string) *Ext {
	t.Helper()
	e := newTestExt(t, n, false)
	n.grant("ops@pve!st", testSecret, privs...)
	cfg := defaultConfig()
	cfg.Enabled, cfg.TokenID, cfg.TokenSecret, cfg.Control = true, "ops@pve!st", testSecret, control
	if err := saveConfig(e.dir, cfg, nil); err != nil {
		t.Fatal(err)
	}
	e.tick(true)
	return e
}

// events collects what the extension emits.
type events struct {
	mu   sync.Mutex
	list []map[string]string
	got  chan struct{}
}

func attach(e *Ext) *events {
	ev := &events{got: make(chan struct{}, 8)}
	e.Attach(func(category, kind string, fields map[string]string) {
		ev.mu.Lock()
		ev.list = append(ev.list, fields)
		ev.mu.Unlock()
		ev.got <- struct{}{}
	}, func() string { return "en" }, func() {})
	return ev
}

func TestStatusBlockAndGates(t *testing.T) {
	n := newNode(t)
	e := newTestExt(t, n, false)
	e.tick(true)
	if _, ok := e.StatusBlock(); ok {
		t.Error("a block while off")
	}

	e = onExt(t, n, false, "VM.Audit")
	b, ok := e.StatusBlock()
	if got, _ := json.Marshal(b); !ok || string(got) != `{"running":2,"total":3}` {
		t.Errorf("block %s %v", got, ok)
	}
	// Control off: refused before any API call.
	if _, err := e.act(context.Background(), "en", actStart, 102); codeOf(err) != codeControlOff {
		t.Errorf("control off: %v", err)
	}
	if lines := e.TelegramStatus("en"); len(lines) != 1 || !strings.Contains(lines[0], "2 of 3 running") {
		t.Errorf("status lines %q", lines)
	}

	// Control on, but the token has no VM.PowerMgmt: PVE's answer counts.
	e = onExt(t, n, true, "VM.Audit")
	if _, err := e.act(context.Background(), "en", actStart, 102); codeOf(err) != "forbidden" {
		t.Errorf("no PowerMgmt: %v", err)
	}
	if len(n.actions) != 0 {
		t.Errorf("asked PVE: %v", n.actions)
	}

	// A token that may do more is refused and shown as such.
	e = onExt(t, n, true, "VM.Audit", "VM.PowerMgmt", "Sys.Modify")
	if b, _ := e.StatusBlock(); b.(map[string]any)["error"] != codeTooBroad {
		t.Errorf("too broad block %v", b)
	}
	if _, err := e.act(context.Background(), "en", actStart, 102); codeOf(err) != codeTooBroad {
		t.Errorf("too broad act: %v", err)
	}

	// Unreachable for long: the block says so.
	e = onExt(t, n, false, "VM.Audit")
	n.mu.Lock()
	n.down = true
	n.mu.Unlock()
	advance(e, 3*time.Minute)
	e.poll(context.Background())
	if b, _ := e.StatusBlock(); b.(map[string]any)["error"] == nil {
		t.Errorf("stale block %v", b)
	}
	n.mu.Lock()
	n.down = false
	n.mu.Unlock()
}

func TestActStartShutdown(t *testing.T) {
	n := newNode(t)
	e := onExt(t, n, true, "VM.Audit", "VM.PowerMgmt")
	ev := attach(e)
	ctx := context.Background()
	for _, c := range []struct {
		action string
		vmid   int
		code   string
	}{
		{actStart, 100, codeState},    // running already
		{actShutdown, 102, codeState}, // not running
		{actStart, 9000, codeNoGuest}, // a template
		{actStart, 555, codeNoGuest},
		{"stop", 100, codeState}, // only a clean shutdown
	} {
		if _, err := e.act(ctx, "en", c.action, c.vmid); codeOf(err) != c.code {
			t.Errorf("%s %d: %v, want %s", c.action, c.vmid, err, c.code)
		}
	}
	msg, err := e.act(ctx, "en", actShutdown, 101)
	if err != nil || !strings.Contains(msg, "dns (101)") {
		t.Fatalf("shutdown 101: %q %v", msg, err)
	}
	select {
	case <-ev.got:
	case <-time.After(5 * time.Second):
		t.Fatal("no extension.action")
	}
	if got := ev.list[0]; got["ext"] != Name || got["text"] != "dns (101) shut down" {
		t.Errorf("event %v", got)
	}
	if want := "/nodes/pve/lxc/101/status/shutdown"; len(n.actions) != 1 || !strings.HasSuffix(n.actions[0], want) {
		t.Errorf("PVE asked %v", n.actions)
	}
}

func TestEventNote(t *testing.T) {
	n := newNode(t)
	e := onExt(t, n, false, "VM.Audit")
	stop := notify.Event{Category: "power", Kind: "stopping", Fields: map[string]string{"reason": "shutdown"}}
	if got := e.EventNote(stop, "en"); got != "Running Proxmox guests (2): web (100), dns (101)" {
		t.Errorf("note %q", got)
	}
	for _, ev := range []notify.Event{
		{Category: "power", Kind: "stopping", Fields: map[string]string{"reason": "suspend"}},
		{Category: "remote", Kind: "grace_scheduled", Fields: map[string]string{"command": "lock"}},
		{Category: "system", Kind: "started"},
	} {
		if got := e.EventNote(ev, "en"); got != "" {
			t.Errorf("%s.%s note %q", ev.Category, ev.Kind, got)
		}
	}
	grace := notify.Event{Category: "remote", Kind: "grace_scheduled", Fields: map[string]string{"command": "restart"}}
	advance(e, 5*time.Minute)
	if got := e.EventNote(grace, "ko"); !strings.Contains(got, "2대") || !strings.Contains(got, "(5분 전 기준)") {
		t.Errorf("stale note %q", got)
	}
	if err := e.update(func(c *Config) error { c.NotifyGuests = false; return nil }); err != nil {
		t.Fatal(err)
	}
	if got := e.EventNote(stop, "en"); got != "" {
		t.Errorf("notify_guests off: %q", got)
	}
}

func TestTelegramGuests(t *testing.T) {
	n := newNode(t)
	e := onExt(t, n, true, "VM.Audit", "VM.PowerMgmt")
	attach(e)
	cmd := e.TelegramCommands()[0]
	if !cmd.Enabled() {
		t.Fatal("/guests off")
	}
	text, kb := cmd.Handle(context.Background(), "en", nil)
	if !strings.Contains(text, "2 of 3 running") || strings.Contains(text, "tmpl") {
		t.Errorf("text %q", text)
	}
	var data []string
	for _, row := range kb.InlineKeyboard {
		for _, b := range row {
			data = append(data, b.CallbackData)
		}
	}
	if got := strings.Join(data, " "); got != "ext:pve:ask:shutdown:100 ext:pve:ask:shutdown:101 ext:pve:start:102 ext:pve:list" {
		t.Errorf("buttons %s", got)
	}
	// Asking does nothing yet; confirming shuts down.
	if edit, kb, _ := cmd.Callback(context.Background(), "en", "ask:shutdown:100"); !strings.Contains(edit, "Shut down web (100)?") || kb.InlineKeyboard[0][0].CallbackData != "ext:pve:confirm:shutdown:100" {
		t.Errorf("ask: %q %v", edit, kb)
	}
	if len(n.actions) != 0 {
		t.Fatal("ask acted")
	}
	if _, _, toast := cmd.Callback(context.Background(), "en", "confirm:shutdown:100"); !strings.Contains(toast, "requested") {
		t.Errorf("confirm toast %q", toast)
	}
	for _, bad := range []string{"start", "start:x", "confirm:start:1", "shutdown:100", "ask:start:102"} {
		if _, _, toast := cmd.Callback(context.Background(), "en", bad); toast != "?" {
			t.Errorf("%q toast %q", bad, toast)
		}
	}

	// Without control the list has no power buttons.
	e = onExt(t, n, false, "VM.Audit", "VM.PowerMgmt")
	_, kb = e.TelegramCommands()[0].Handle(context.Background(), "en", nil)
	if len(kb.InlineKeyboard) != 1 {
		t.Errorf("buttons without control: %v", kb.InlineKeyboard)
	}
}

// The page never sees the secret; switches and the pasted token work.
func TestWebUI(t *testing.T) {
	n := newNode(t)
	e := newTestExt(t, n, false)
	e.tick(true)
	w := e.WebUI()
	v, ok := w.View("en")
	if !ok || len(v.Cards) != 1 || v.Cards[0].Form == nil {
		t.Fatalf("off view %+v", v)
	}
	n.grant("ops@pve!st", testSecret, "VM.Audit", "VM.PowerMgmt")
	if _, err := w.Setup(context.Background(), "en", "token", map[string]string{"token_id": "ops@pve!st", "token_secret": "nope"}); !isExtErr(err, 400) {
		t.Errorf("bad secret: %v", err)
	}
	msg, err := w.Setup(context.Background(), "en", "token", map[string]string{"token_id": "ops@pve!st", "token_secret": testSecret})
	if err != nil || !strings.Contains(msg, "ops@pve!st") {
		t.Fatalf("setup %q %v", msg, err)
	}
	v, _ = w.View("en")
	b, _ := json.Marshal(v)
	if strings.Contains(string(b), testSecret) {
		t.Error("the view carries the secret")
	}
	if len(v.Cards) != 2 || v.Cards[0].Tab != "control" || len(v.Cards[0].Items) != 3 || v.Cards[0].Items[0].Actions != nil {
		t.Fatalf("on view %s", b)
	}
	on := true
	if _, err := w.Action(context.Background(), "en", webui.ExtAction{Action: "control", Value: &on}); err != nil {
		t.Fatal(err)
	}
	v, _ = w.View("en")
	if acts := v.Cards[0].Items[0].Actions; len(acts) != 1 || acts[0].ID != actShutdown || acts[0].Confirm == "" {
		t.Errorf("guest actions %+v", acts)
	}
	if _, err := w.Action(context.Background(), "en", webui.ExtAction{Item: "102", Action: actStart}); err != nil {
		t.Errorf("start: %v", err)
	}
	if _, err := w.Action(context.Background(), "en", webui.ExtAction{Item: "100", Action: actStart}); !isExtErr(err, 409) {
		t.Errorf("start running: %v", err)
	}
	if _, err := w.Action(context.Background(), "en", webui.ExtAction{Action: "disable"}); err != nil {
		t.Fatal(err)
	}
	if v, _ := w.View("en"); len(v.Cards) != 1 || v.Cards[0].Buttons[0].ID != "enable" {
		t.Errorf("disabled view %+v", v)
	}
	// Absent: nothing at all. The start's follow-up reads root.
	e.follows.Wait()
	e.root = fakeRoot(t, "", "", "")
	e.detect()
	if _, ok := w.View("en"); ok {
		t.Error("a view where Proxmox VE is absent")
	}
}

func isExtErr(err error, status int) bool {
	var xe *webui.ExtError
	return errors.As(err, &xe) && xe.Status == status
}

// proxmox.json is read again when it changes: another token drops what the
// old one saw; a broken file turns the extension off and is logged.
func TestReload(t *testing.T) {
	n := newNode(t)
	e := onExt(t, n, false, "VM.Audit")
	if _, ok := e.StatusBlock(); !ok {
		t.Fatal("no block")
	}
	changed := 0
	e.Attach(func(string, string, map[string]string) {}, func() string { return "ko" }, func() { changed++ })
	if err := e.update(func(c *Config) error { c.Enabled = false; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.StatusBlock(); ok || changed != 1 {
		t.Errorf("after off: changed %d", changed)
	}
	p := filepath.Join(e.dir, FileName)
	if err := os.WriteFile(p, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Minute)
	_ = os.Chtimes(p, future, future)
	e.tick(false)
	if s := e.snapshot(); s.cfgErr == nil || s.cfg.Enabled {
		t.Errorf("broken file: %+v", s.cfgErr)
	}
}

// Rights granted on the PVE side after the daemon cached a refusal (proxmox
// power on: ACL first, then the file) count at the next action, not 5
// minutes later.
func TestPowerGrantedLaterCounts(t *testing.T) {
	n := newNode(t)
	e := onExt(t, n, true, "VM.Audit")
	ctx := context.Background()
	if _, err := e.act(ctx, "en", actStart, 102); codeOf(err) != "forbidden" {
		t.Fatalf("before the grant: %v", err)
	}
	n.grant("ops@pve!st", testSecret, "VM.Audit", "VM.PowerMgmt")
	if _, err := e.act(ctx, "en", actStart, 102); err != nil {
		t.Fatalf("after the grant: %v", err)
	}
}
