package tgcontrol

import (
	"context"
	"strings"
	"testing"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
	"github.com/Protomothis/smartthings-pc-control/service/telegram"
)

// fakeExt is an add-on with /guests and "ext:pve:" buttons that records
// what reached it.
type fakeExt struct {
	on       bool
	args     []string
	callback []string
}

func (f *fakeExt) command() ExtCommand {
	return ExtCommand{
		Name:    "guests",
		Prefix:  "pve",
		Enabled: func() bool { return f.on },
		Desc:    func(lang string) string { return map[string]string{"ko": "게스트", "en": "Guests"}[lang] },
		Handle: func(_ context.Context, _ string, args []string) (string, *telegram.InlineKeyboard) {
			f.args = args
			return "guest list", &telegram.InlineKeyboard{InlineKeyboard: [][]telegram.InlineButton{{ExtButton("⏹", "pve", "confirm:shutdown:101")}}}
		},
		Callback: func(_ context.Context, _ string, arg string) (string, *telegram.InlineKeyboard, string) {
			f.callback = append(f.callback, arg)
			if strings.HasPrefix(arg, "confirm:") {
				return "shut 101 down?", &telegram.InlineKeyboard{InlineKeyboard: [][]telegram.InlineButton{{ExtButton("OK", "pve", "shutdown:101")}}}, ""
			}
			return "done", nil, "ok"
		},
	}
}

// An add-on's command and buttons reach it only while it is on; the bot
// keeps the keyboard it asked for exactly for that press, and its lines
// join /help, /status and the command menu.
func TestExtCommandRouting(t *testing.T) {
	f := &fakeExt{}
	c := newTestControl(t, config.Config{})
	c.d.Extra = []ExtCommand{f.command()}
	c.d.ExtraStatus = func(lang string) []string { return []string{"guests: 2/5 (" + lang + ")"} }
	ctx := context.Background()

	// Off: unknown command, unknown button, not in the menu or /help.
	if h, _, _ := c.handleCommand(ctx, "1", "guests", nil); !strings.Contains(h, "/guests") || f.args != nil {
		t.Errorf("off: /guests answered %q", h)
	}
	if _, toast, err := c.handleCallback(ctx, "1", 1, "", "ext:pve:start:101"); err == nil || toast == "" || len(f.callback) != 0 {
		t.Errorf("off: button reached the add-on (toast %q, err %v)", toast, err)
	}
	if got := c.extBotCommands("ko"); len(got) != 0 {
		t.Errorf("off: menu %v", got)
	}
	offKey := c.extKey()

	f.on = true
	if c.extKey() == offKey {
		t.Error("turning the add-on on does not change the poller key (menu would stay stale)")
	}
	h, kb, _ := c.handleCommand(ctx, "1", "guests", []string{"all"})
	if h != "guest list" || kb == nil || len(f.args) != 1 || f.args[0] != "all" {
		t.Errorf("/guests = %q %v, args %v", h, kb, f.args)
	}
	if got := kb.InlineKeyboard[0][0].CallbackData; got != "ext:pve:confirm:shutdown:101" {
		t.Errorf("button data %q", got)
	}
	// A confirm press keeps the add-on's keyboard for that press only.
	edit, _, err := c.handleCallback(ctx, "1", 1, "", "ext:pve:confirm:shutdown:101")
	if err != nil || edit != "shut 101 down?" {
		t.Errorf("confirm = %q, %v", edit, err)
	}
	if kb := c.EditKeyboard("ext:pve:confirm:shutdown:101"); kb == nil || kb.InlineKeyboard[0][0].CallbackData != "ext:pve:shutdown:101" {
		t.Errorf("confirm keyboard = %v", kb)
	}
	if kb := c.EditKeyboard("ext:pve:confirm:shutdown:101"); kb != nil {
		t.Error("the keyboard outlived its press")
	}
	if _, toast, _ := c.handleCallback(ctx, "1", 1, "", "ext:pve:shutdown:101"); toast != "ok" || f.callback[1] != "shutdown:101" {
		t.Errorf("shutdown press: toast %q, calls %v", toast, f.callback)
	}
	if c.EditKeyboard("ext:pve:shutdown:101") != nil {
		t.Error("a press without a keyboard kept one")
	}
	// Another prefix is not this add-on's.
	if _, _, err := c.handleCallback(ctx, "1", 1, "", "ext:other:start:101"); err == nil {
		t.Error("ext:other: was routed")
	}
	// Built-in commands win over an add-on of the same name.
	c.d.Extra = append(c.d.Extra, ExtCommand{Name: "status", Enabled: func() bool { return true }, Handle: func(context.Context, string, []string) (string, *telegram.InlineKeyboard) {
		return "hijacked", nil
	}})
	if h, _, _ := c.handleCommand(ctx, "1", "status", nil); h == "hijacked" {
		t.Error("an add-on replaced /status")
	}
	if !strings.Contains(c.statusText(), "guests: 2/5 (ko)") {
		t.Errorf("/status lacks the add-on line: %q", c.statusText())
	}
	if h, _, _ := c.handleCommand(ctx, "1", "help", nil); !strings.Contains(h, "/guests – 게스트") {
		t.Errorf("/help lacks /guests: %q", h)
	}
	if got := c.extBotCommands("en"); len(got) != 1 || got[0].Command != "guests" || got[0].Description != "Guests" {
		t.Errorf("menu = %v", got)
	}
}
