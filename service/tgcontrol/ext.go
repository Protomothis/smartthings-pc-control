package tgcontrol

// Slash commands and inline buttons that optional add-ons bring (#186):
// the Linux client's Proxmox extension adds /guests and its ▶/⏹ buttons.
// The bot knows nothing of what they do; it routes the command by name and
// every button whose data starts with "ext:<Prefix>:" to the add-on, and
// lists the command in the menu while the add-on says it is on.

import (
	"context"
	"fmt"
	"html"
	"strings"
	"sync"

	"github.com/Protomothis/smartthings-pc-control/service/telegram"
)

// ExtCallbackVerb opens the callback data of an add-on's buttons:
// "ext:<Prefix>:<the add-on's own data>". Telegram allows 64 bytes in all.
const ExtCallbackVerb = "ext"

// ExtCommand is one slash command of an add-on.
type ExtCommand struct {
	// Name is the command without the slash ("guests").
	Name string
	// Prefix routes the buttons: data "ext:<Prefix>:<arg>" goes to
	// Callback with arg.
	Prefix string
	// Enabled reports whether the add-on is on; while it is off the
	// command is left out of the menu and answers as unknown. Nil is on.
	Enabled func() bool
	// Desc is the menu and /help line in lang ("ko" or "en").
	Desc func(lang string) string
	// Handle answers the command: the reply (HTML, the add-on escapes
	// what it did not write) and its buttons, nil for none.
	Handle func(ctx context.Context, lang string, args []string) (string, *telegram.InlineKeyboard)
	// Callback answers a press on one of its buttons: the text the message
	// is edited to ("" leaves it), the keyboard it keeps (nil drops it)
	// and the toast. The press comes from an allowed chat with Telegram
	// control on; anything that changes something must still check the
	// add-on's own gates.
	Callback func(ctx context.Context, lang string, arg string) (edit string, kb *telegram.InlineKeyboard, toast string)
}

func (x ExtCommand) on() bool { return x.Enabled == nil || x.Enabled() }

// ExtButton is an add-on's button: "ext:<prefix>:<arg>".
func ExtButton(text, prefix, arg string) telegram.InlineButton {
	return telegram.InlineButton{Text: text, CallbackData: ExtCallbackVerb + ":" + prefix + ":" + arg}
}

// extKeyboards keeps the keyboard of the last add-on button press per
// callback data, for EditKeyboard: the poller asks for it right after
// HandleCallback, on the same goroutine.
type extKeyboards struct {
	mu sync.Mutex
	m  map[string]*telegram.InlineKeyboard
}

func (k *extKeyboards) put(data string, kb *telegram.InlineKeyboard) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.m == nil {
		k.m = map[string]*telegram.InlineKeyboard{}
	}
	k.m[data] = kb
}

func (k *extKeyboards) take(data string) *telegram.InlineKeyboard {
	k.mu.Lock()
	defer k.mu.Unlock()
	kb := k.m[data]
	delete(k.m, data)
	return kb
}

func (c *Control) lang() string {
	if c.d.Config().Telegram.Lang == "en" {
		return "en"
	}
	return "ko"
}

// extCommand is the add-on command cmd while it is on.
func (c *Control) extCommand(cmd string) (ExtCommand, bool) {
	for _, x := range c.d.Extra {
		if x.Name == cmd && x.Handle != nil && x.on() {
			return x, true
		}
	}
	return ExtCommand{}, false
}

// extCallback routes "ext:<prefix>:<arg>" (arg is what follows "ext:").
func (c *Control) extCallback(ctx context.Context, data, arg string) (string, string, error) {
	prefix, rest, _ := strings.Cut(arg, ":")
	for _, x := range c.d.Extra {
		if x.Prefix == prefix && x.Callback != nil && x.on() {
			edit, kb, toast := x.Callback(ctx, c.lang(), rest)
			if kb != nil {
				c.extKB.put(data, kb)
			}
			return edit, toast, nil
		}
	}
	return "", c.text("unknown_button"), fmt.Errorf("callback %q: no such extension", data)
}

// extBotCommands are the menu entries of the add-ons that are on.
func (c *Control) extBotCommands(lang string) []telegram.BotCommand {
	var out []telegram.BotCommand
	for _, x := range c.d.Extra {
		if x.on() && x.Desc != nil {
			out = append(out, telegram.BotCommand{Command: x.Name, Description: x.Desc(lang)})
		}
	}
	return out
}

// extKey is the part of the poller key the add-ons decide: the commands
// that are on, so turning one on or off restarts the poller and sends the
// menu again (setMyCommands runs at the start).
func (c *Control) extKey() string {
	var on []string
	for _, x := range c.d.Extra {
		if x.on() {
			on = append(on, x.Name)
		}
	}
	return strings.Join(on, ",")
}

// extHelp is the /help lines of the add-on commands that are on.
func (c *Control) extHelp() string {
	var b strings.Builder
	for _, x := range c.d.Extra {
		if x.on() && x.Desc != nil {
			fmt.Fprintf(&b, "\n/%s – %s", x.Name, html.EscapeString(x.Desc(c.lang())))
		}
	}
	return b.String()
}

// extStatus is the add-ons' /status lines, each on its own line.
func (c *Control) extStatus() string {
	if c.d.ExtraStatus == nil {
		return ""
	}
	var b strings.Builder
	for _, line := range c.d.ExtraStatus(c.lang()) {
		if line != "" {
			b.WriteString("\n" + line)
		}
	}
	return b.String()
}
