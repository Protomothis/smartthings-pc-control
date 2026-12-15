package proxmox

// The status block, the note on a host shutdown's Telegram message and
// the bot's /guests: all from memory (the last poll), never an API call
// while the host stops.

import (
	"context"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/Protomothis/smartthings-pc-control/ext/proxmox/pveapi"
	"github.com/Protomothis/smartthings-pc-control/service/notify"
	"github.com/Protomothis/smartthings-pc-control/service/telegram"
	"github.com/Protomothis/smartthings-pc-control/service/tgcontrol"
)

// noteMax is how many guests a note names.
const noteMax = 8

// active reports whether the extension shows anything: on, with a token,
// where Proxmox VE is (ready or not).
func (s state) active() bool {
	return s.cfg.Enabled && s.cfg.HasToken() && s.det.State != StateAbsent && s.det.State != ""
}

// StatusBlock implements cmd/linux's StatusBlock: {"running":n,"total":m}
// for this node's guests (templates left out), or {"error":code}.
func (e *Ext) StatusBlock() (any, bool) {
	s := e.snapshot()
	if !s.active() {
		return nil, false
	}
	if !s.det.Ready() {
		return map[string]any{"error": codeNotReady}, true
	}
	if s.permsErr != nil && codeOf(s.permsErr) == codeTooBroad {
		return map[string]any{"error": codeTooBroad}, true
	}
	if s.pollErr != nil && (s.guestsAt.IsZero() || e.now().Sub(s.guestsAt) > staleAfter) {
		return map[string]any{"error": codeOf(s.pollErr)}, true
	}
	if s.guestsAt.IsZero() {
		return nil, false
	}
	run, total := counts(s.guests)
	return map[string]any{"running": run, "total": total}, true
}

// stopEvents are the notifications a guest note goes on, and the field
// that must name a host shutdown or restart.
var stopEvents = map[string]string{
	"power.stopping":         "reason",
	"remote.grace_scheduled": "command",
	"schedule.created":       "command",
}

var hostStops = map[string]bool{"shutdown": true, "restart": true, "forceshutdown": true, "reboot": true, "poweroff": true}

// EventNote implements cmd/linux's EventNote: the running guests under a
// host shutdown, restart or schedule of one.
func (e *Ext) EventNote(ev notify.Event, lang string) string {
	field, ok := stopEvents[ev.Category+"."+ev.Kind]
	if !ok || !hostStops[ev.Fields[field]] {
		return ""
	}
	s := e.snapshot()
	if !s.active() || !s.cfg.NotifyGuests || s.guestsAt.IsZero() {
		return ""
	}
	var names []string
	for _, g := range s.guests {
		if g.Running() && !g.Template {
			names = append(names, guestName(g))
		}
	}
	if len(names) == 0 {
		return ""
	}
	n := len(names)
	more := ""
	if len(names) > noteMax {
		more = tr(lang, fmt.Sprintf(" 외 %d대", len(names)-noteMax), fmt.Sprintf(" and %d more", len(names)-noteMax))
		names = names[:noteMax]
	}
	note := tr(lang,
		fmt.Sprintf("실행 중인 Proxmox 게스트 %d대: %s%s", n, strings.Join(names, ", "), more),
		fmt.Sprintf("Running Proxmox guests (%d): %s%s", n, strings.Join(names, ", "), more))
	if age := e.now().Sub(s.guestsAt); age > staleAfter {
		note += tr(lang, fmt.Sprintf(" (%d분 전 기준)", int(age/time.Minute)), fmt.Sprintf(" (as of %d min ago)", int(age/time.Minute)))
	}
	return note
}

// TelegramCommands implements cmd/linux's TelegramCommands: /guests.
func (e *Ext) TelegramCommands() []tgcontrol.ExtCommand {
	return []tgcontrol.ExtCommand{{
		Name:   "guests",
		Prefix: "pve",
		Enabled: func() bool {
			s := e.snapshot()
			return s.active() && s.det.Ready()
		},
		Desc: func(lang string) string {
			return tr(lang, "Proxmox 게스트 상태", "Proxmox guests")
		},
		Handle: func(_ context.Context, lang string, _ []string) (string, *telegram.InlineKeyboard) {
			return e.guestsMessage(lang)
		},
		Callback: e.telegramCallback,
	}}
}

// TelegramStatus implements cmd/linux's TelegramCommands: a /status line.
func (e *Ext) TelegramStatus(lang string) []string {
	b, ok := e.StatusBlock()
	if !ok {
		return nil
	}
	m := b.(map[string]any)
	if code, bad := m["error"].(string); bad {
		return []string{"🧩 Proxmox: " + html.EscapeString(errText(lang, &codeError{code: code, msg: code}))}
	}
	return []string{fmt.Sprintf(tr(lang, "🧩 Proxmox 게스트: 실행 %d / 전체 %d", "🧩 Proxmox guests: %d of %d running"), m["running"], m["total"])}
}

// guestsMessage is /guests: the list, with ▶/⏹ buttons when allowed.
func (e *Ext) guestsMessage(lang string) (string, *telegram.InlineKeyboard) {
	s := e.snapshot()
	if err := e.gate(s, false); err != nil {
		return html.EscapeString(errText(lang, err)), nil
	}
	if s.guestsAt.IsZero() {
		if s.pollErr != nil {
			return html.EscapeString(errText(lang, s.pollErr)), nil
		}
		return tr(lang, "게스트 목록을 아직 읽지 못했습니다. 잠시 뒤 다시 시도하세요.", "The guest list is not read yet; try again in a moment."), nil
	}
	run, total := counts(s.guests)
	var b strings.Builder
	fmt.Fprintf(&b, "<b>%s</b> · %s\n", html.EscapeString(s.det.Node), fmt.Sprintf(tr(lang, "실행 %d / 전체 %d", "%d of %d running"), run, total))
	power := e.canPower(s)
	var rows [][]telegram.InlineButton
	for _, g := range s.guests {
		if g.Template {
			continue
		}
		mark := "⚪"
		if g.Running() {
			mark = "🟢"
		}
		extra := ""
		if busy := s.busy[g.VMID]; busy != "" {
			extra = " ⏳"
		}
		fmt.Fprintf(&b, "%s %s <code>%d</code> %s · %s%s\n", mark, kindLabel(g), g.VMID, html.EscapeString(g.Name), html.EscapeString(g.Status), extra)
		if !power || g.Lock != "" || s.busy[g.VMID] != "" {
			continue
		}
		id := strconv.Itoa(g.VMID)
		if g.Running() {
			rows = append(rows, []telegram.InlineButton{tgcontrol.ExtButton("⏹ "+tr(lang, "종료 ", "Shut down ")+label(g), "pve", "ask:"+actShutdown+":"+id)})
		} else {
			rows = append(rows, []telegram.InlineButton{tgcontrol.ExtButton("▶ "+tr(lang, "시작 ", "Start ")+label(g), "pve", actStart+":"+id)})
		}
	}
	if age := e.now().Sub(s.guestsAt); age > staleAfter {
		fmt.Fprintf(&b, tr(lang, "<i>(%d분 전 기준)</i>\n", "<i>(as of %d min ago)</i>\n"), int(age/time.Minute))
	}
	rows = append(rows, []telegram.InlineButton{tgcontrol.ExtButton("🔄 "+tr(lang, "새로고침", "Refresh"), "pve", "list")})
	return strings.TrimRight(b.String(), "\n"), &telegram.InlineKeyboard{InlineKeyboard: rows}
}

// label is a short button label: the name, else the id.
func label(g pveapi.Guest) string {
	if g.Name != "" {
		return g.Name
	}
	return strconv.Itoa(g.VMID)
}

// telegramCallback answers "ext:pve:<arg>":
//
//	list                     the list again
//	start:<id>               start
//	ask:shutdown:<id>        ask to confirm a shutdown
//	confirm:shutdown:<id>    shut down
func (e *Ext) telegramCallback(ctx context.Context, lang, arg string) (string, *telegram.InlineKeyboard, string) {
	parts := strings.Split(arg, ":")
	if parts[0] == "list" {
		text, kb := e.guestsMessage(lang)
		return text, kb, ""
	}
	if len(parts) < 2 {
		return "", nil, "?"
	}
	vmid, err := strconv.Atoi(parts[len(parts)-1])
	if err != nil || vmid <= 0 {
		return "", nil, "?"
	}
	switch {
	case parts[0] == actStart && len(parts) == 2:
		return e.telegramAct(ctx, lang, actStart, vmid)
	case parts[0] == "ask" && parts[1] == actShutdown && len(parts) == 3:
		s := e.snapshot()
		g, ok := s.guest(vmid)
		if !ok || !e.canPower(s) {
			text, kb := e.guestsMessage(lang)
			return text, kb, errText(lang, &codeError{code: codeNoGuest})
		}
		text := html.EscapeString(fmt.Sprintf(tr(lang, "%s 를 종료할까요? (게스트 OS 종료 요청)", "Shut down %s? (asks the guest OS to shut down)"), guestName(g)))
		kb := &telegram.InlineKeyboard{InlineKeyboard: [][]telegram.InlineButton{{
			tgcontrol.ExtButton("⏹ "+tr(lang, "종료", "Shut down"), "pve", "confirm:"+actShutdown+":"+strconv.Itoa(vmid)),
			tgcontrol.ExtButton(tr(lang, "취소", "Cancel"), "pve", "list"),
		}}}
		return text, kb, ""
	case parts[0] == "confirm" && parts[1] == actShutdown && len(parts) == 3:
		return e.telegramAct(ctx, lang, actShutdown, vmid)
	}
	return "", nil, "?"
}

// telegramAct runs an action and shows the list again with the result as
// the toast.
func (e *Ext) telegramAct(ctx context.Context, lang, action string, vmid int) (string, *telegram.InlineKeyboard, string) {
	msg, err := e.act(ctx, lang, action, vmid)
	if err != nil {
		msg = errText(lang, err)
	}
	text, kb := e.guestsMessage(lang)
	return text, kb, msg
}
