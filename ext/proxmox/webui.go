package proxmox

// The WebUI cards: "게스트" on the control tab (while on), "Proxmox" on the
// settings tab (wherever Proxmox VE is). The page cannot run pveum: it
// shows the root CLI's one-liners to copy, takes a token made in PVE, and
// switches what is local (on/off, control, notifications).

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/Protomothis/smartthings-pc-control/ext/proxmox/pveapi"
	"github.com/Protomothis/smartthings-pc-control/ext/proxmox/pveum"
	"github.com/Protomothis/smartthings-pc-control/service/webui"
)

// WebUI implements cmd/linux's WebUIExtension.
func (e *Ext) WebUI() webui.Extension { return webExt{e} }

// webExt is the webui.Extension: a type of its own, since its ID, View
// and Setup would clash with the Ext's other methods.
type webExt struct{ e *Ext }

func (webExt) ID() string { return Name }

func (w webExt) View(lang string) (webui.ExtView, bool) { return w.e.view(lang) }

func (w webExt) Action(ctx context.Context, lang string, a webui.ExtAction) (string, error) {
	return w.e.webAction(ctx, lang, a)
}

func (w webExt) Setup(ctx context.Context, lang, form string, values map[string]string) (string, error) {
	return w.e.webSetup(ctx, lang, form, values)
}

// view is the cards from memory.
func (e *Ext) view(lang string) (webui.ExtView, bool) {
	s := e.snapshot()
	if s.det.State == StateAbsent || s.det.State == "" {
		return webui.ExtView{}, false
	}
	v := webui.ExtView{ID: Name}
	if s.active() && s.det.Ready() {
		v.Cards = append(v.Cards, e.guestCard(lang, s))
	}
	v.Cards = append(v.Cards, e.settingsCard(lang, s))
	return v, true
}

// guestCard is the control tab's list.
func (e *Ext) guestCard(lang string, s state) webui.ExtCard {
	c := webui.ExtCard{ID: "guests", Tab: "control", Title: tr(lang, "게스트", "Guests")}
	if s.pollErr != nil {
		c.Notice = &webui.ExtNotice{Text: errText(lang, s.pollErr), Tone: "bad"}
	} else if s.permsErr != nil {
		c.Notice = &webui.ExtNotice{Text: errText(lang, s.permsErr), Tone: "bad"}
	}
	if s.guestsAt.IsZero() {
		if c.Notice == nil {
			c.Notice = &webui.ExtNotice{Text: tr(lang, "게스트 목록을 읽는 중…", "Reading the guest list…")}
		}
		return c
	}
	run, total := counts(s.guests)
	tone := ""
	if run > 0 {
		tone = "ok"
	}
	c.Badge = &webui.ExtBadge{Text: fmt.Sprintf(tr(lang, "실행 %d / %d", "%d / %d running"), run, total), Tone: tone}
	power := e.canPower(s)
	for _, g := range s.guests {
		if g.Template {
			continue
		}
		it := webui.ExtItem{ID: strconv.Itoa(g.VMID), Name: label(g), Kind: fmt.Sprintf("%s %d", kindLabel(g), g.VMID), Status: g.Status}
		if g.Running() {
			it.Tone = "ok"
		}
		switch {
		case s.busy[g.VMID] != "":
			it.Status = tr(lang, "작업 중…", "working…")
			it.Tone = "warn"
		case g.Lock != "":
			it.Status += " (" + g.Lock + ")"
			it.Tone = "warn"
		case power && g.Running():
			it.Actions = []webui.ExtButton{{ID: actShutdown, Label: tr(lang, "종료", "Shut down"), Tone: "danger",
				Confirm: fmt.Sprintf(tr(lang, "%s 를 종료할까요? 게스트 OS 에 종료를 요청합니다.", "Shut down %s? The guest OS is asked to shut down."), guestName(g))}}
		case power:
			it.Actions = []webui.ExtButton{{ID: actStart, Label: tr(lang, "시작", "Start")}}
		}
		c.Items = append(c.Items, it)
	}
	if age := e.now().Sub(s.guestsAt); age > staleAfter {
		c.Hint = fmt.Sprintf(tr(lang, "%d분 전 기준", "as of %d min ago"), int(age.Minutes()))
	}
	return c
}

// settingsCard is the settings tab's card.
func (e *Ext) settingsCard(lang string, s state) webui.ExtCard {
	c := webui.ExtCard{ID: "settings", Tab: "settings", Title: "Proxmox"}
	if !s.det.Ready() {
		c.Badge = &webui.ExtBadge{Text: tr(lang, "준비 안 됨", "not ready"), Tone: "warn"}
		c.Notice = &webui.ExtNotice{Tone: "warn", Text: fmt.Sprintf(tr(lang,
			"Proxmox VE %s 가 설치돼 있지만 준비되지 않았습니다: %s. 30초마다 다시 봅니다.",
			"Proxmox VE %s is installed but not ready: %s. Looking again every 30 s."), s.det.Version, s.det.Reason)}
		return c
	}
	enableCmds := []webui.ExtCopy{
		{Label: tr(lang, "게스트 상태만 보기", "Show guest status"), Text: command + " enable"},
		{Label: tr(lang, "시작·종료도 허용", "Also allow start and shutdown"), Text: command + " enable --power"},
	}
	if !s.cfg.Enabled || !s.cfg.HasToken() {
		c.Badge = &webui.ExtBadge{Text: tr(lang, "꺼짐", "off")}
		c.Lines = []webui.ExtLine{{Label: tr(lang, "감지", "Detected"), Value: fmt.Sprintf("Proxmox VE %s · %s", s.det.Version, s.det.Node)}}
		c.Commands = enableCmds
		if s.cfg.HasToken() {
			c.Buttons = []webui.ExtButton{{ID: "enable", Label: tr(lang, "다시 켜기", "Turn on again")}}
			c.Hint = fmt.Sprintf(tr(lang, "토큰 %s 이 남아 있습니다.", "Token %s is still set."), s.cfg.TokenID)
			return c
		}
		c.Form = &webui.ExtForm{ID: "token", Title: tr(lang, "또는 PVE 에서 만든 토큰 붙여 넣기", "Or paste a token made in PVE"),
			Fields: []webui.ExtField{
				{Name: "token_id", Label: tr(lang, "토큰 ID", "Token ID"), Type: "text", Placeholder: "user@pve!name"},
				{Name: "token_secret", Label: tr(lang, "시크릿", "Secret"), Type: "password"},
			},
			Submit: tr(lang, "확인 후 켜기", "Check and turn on")}
		c.Hint = tr(lang,
			"root 셸에서 위 명령을 실행하세요(PVE 사용자 stpc@pve·역할·이 노드 토큰을 만듭니다). 붙여 넣는 토큰은 VM.Audit(시작·종료는 VM.PowerMgmt)만 가져야 합니다.",
			"Run one of these in a root shell (it creates the PVE user stpc@pve, its roles and this node's token). A pasted token may hold only VM.Audit (and VM.PowerMgmt for start and shutdown).")
		return c
	}
	c.Badge = &webui.ExtBadge{Text: tr(lang, "켜짐", "on"), Tone: "ok"}
	tok := s.cfg.TokenID
	if s.cfg.Managed {
		tok += tr(lang, " (enable 로 만듦)", " (made by enable)")
	} else {
		tok += tr(lang, " (PVE 에서 만듦)", " (made in PVE)")
	}
	perms := tr(lang, "확인 중…", "checking…")
	if s.perms != nil {
		var ps []string
		for p := range s.perms.Privileges() {
			ps = append(ps, p)
		}
		perms = strings.Join(slices.Sorted(slices.Values(ps)), ", ")
		if perms == "" {
			perms = tr(lang, "없음", "none")
		}
	}
	c.Lines = []webui.ExtLine{
		{Label: tr(lang, "노드", "Node"), Value: fmt.Sprintf("%s · Proxmox VE %s", s.det.Node, s.det.Version)},
		{Label: tr(lang, "토큰", "Token"), Value: tok},
		{Label: tr(lang, "권한", "Privileges"), Value: perms},
	}
	if s.permsErr != nil {
		c.Notice = &webui.ExtNotice{Text: errText(lang, s.permsErr), Tone: "bad"}
	}
	hasPower := s.perms != nil && s.perms.Has(pveum.ACLPath, pveum.PrivPower)
	ctrlSub := tr(lang, "텔레그램 /guests 와 제어 탭에서 시작·종료(종료는 확인 후 게스트 OS 종료)", "Start and shut down from Telegram /guests and the control tab (shutdown asks first, then the guest OS shuts down)")
	if !hasPower && !s.cfg.Control {
		ctrlSub = tr(lang, "토큰에 VM.PowerMgmt 가 없습니다: ", "The token has no VM.PowerMgmt: ") + command + " power on"
	}
	c.Toggles = []webui.ExtToggle{
		{ID: "control", Label: tr(lang, "게스트 시작·종료 허용", "Allow guest start and shutdown"), Sub: ctrlSub, On: s.cfg.Control, Disabled: !hasPower && !s.cfg.Control},
		{ID: "notify_guests", Label: tr(lang, "호스트 종료 알림에 실행 중 게스트 표시", "List running guests in host shutdown messages"), On: s.cfg.NotifyGuests},
		{ID: "notify_actions", Label: tr(lang, "게스트 시작·종료 결과 알림", "Notify guest start and shutdown results"), On: s.cfg.NotifyActions},
	}
	c.Commands = []webui.ExtCopy{
		{Label: tr(lang, "PVE 쪽 시작·종료 권한 주기/빼기", "Grant or drop start/shutdown on the PVE side"), Text: command + " power on   # or: power off"},
		{Label: tr(lang, "PVE 사용자·토큰까지 지우기", "Delete the PVE user and token too"), Text: command + " remove"},
	}
	c.Buttons = []webui.ExtButton{
		{ID: "refresh", Label: tr(lang, "지금 새로고침", "Refresh now")},
		{ID: "disable", Label: tr(lang, "이 PC 에서 끄기", "Turn off here"), Tone: "danger",
			Confirm: tr(lang, "Proxmox 확장을 끌까요? PVE 의 토큰은 남습니다.", "Turn the Proxmox extension off? The PVE token stays.")},
	}
	return c
}

// webErr is err as the page's refusal.
func webErr(lang string, err error) error {
	status := http.StatusConflict
	switch codeOf(err) {
	case pveapi.CodeUnauthorized, pveapi.CodeForbidden, codeTooBroad, codeControlOff:
		status = http.StatusForbidden
	case pveapi.CodeUnreachable, pveapi.CodeCertChanged, pveapi.CodeNoCert, pveapi.CodeAPI, pveapi.CodeBadResponse, pveapi.CodeTaskFailed:
		status = http.StatusBadGateway
	case codeNoGuest:
		status = http.StatusNotFound
	case codeBadToken:
		status = http.StatusBadRequest
	}
	return &webui.ExtError{Status: status, Code: codeOf(err), Message: errText(lang, err)}
}

// webAction runs a guest button, a switch or a card button.
func (e *Ext) webAction(ctx context.Context, lang string, a webui.ExtAction) (string, error) {
	if a.Item != "" {
		vmid, err := strconv.Atoi(a.Item)
		if err != nil || vmid <= 0 {
			return "", &webui.ExtError{Status: http.StatusBadRequest, Code: "bad_item", Message: "bad guest id"}
		}
		msg, err := e.act(ctx, lang, a.Action, vmid)
		if err != nil {
			return "", webErr(lang, err)
		}
		return msg, nil
	}
	switch a.Action {
	case "refresh":
		s := e.snapshot()
		if err := e.gate(s, false); err != nil {
			return "", webErr(lang, err)
		}
		e.poll(ctx)
		return tr(lang, "새로고침함", "Refreshed"), nil
	case "control", "notify_guests", "notify_actions":
		if a.Value == nil {
			return "", &webui.ExtError{Status: http.StatusBadRequest, Code: "bad_value", Message: "value missing"}
		}
		return e.setSwitch(ctx, lang, a.Action, *a.Value)
	case "disable", "enable":
		return e.setEnabled(lang, a.Action == "enable")
	}
	return "", &webui.ExtError{Status: http.StatusBadRequest, Code: "bad_action", Message: "unknown action"}
}

// update changes proxmox.json and reads it back at once.
func (e *Ext) update(change func(*Config) error) error {
	cfg, err := e.load()
	if err != nil {
		return err
	}
	if err := change(&cfg); err != nil {
		return err
	}
	if err := e.save(cfg); err != nil {
		return err
	}
	e.reload(true)
	return nil
}

func (e *Ext) setSwitch(ctx context.Context, lang, id string, on bool) (string, error) {
	if id == "control" && on {
		s := e.snapshot()
		if err := e.gate(s, false); err != nil {
			return "", webErr(lang, err)
		}
		perms, err := checkTokenPerms(ctx, e.newAPI(s.cfg))
		e.mu.Lock()
		e.st.perms, e.st.permsAt, e.st.permsErr = perms, e.now(), err
		e.mu.Unlock()
		if err != nil {
			return "", webErr(lang, err)
		}
		if !perms.Has(pveum.ACLPath, pveum.PrivPower) {
			return "", webErr(lang, &codeError{code: pveapi.CodeForbidden, msg: "no VM.PowerMgmt"})
		}
	}
	err := e.update(func(c *Config) error {
		switch id {
		case "control":
			c.Control = on
		case "notify_guests":
			c.NotifyGuests = on
		case "notify_actions":
			c.NotifyActions = on
		}
		return nil
	})
	if err != nil {
		return "", webErr(lang, err)
	}
	e.logf("Proxmox: %s %s (WebUI)", id, onOff(on))
	return tr(lang, "저장함", "Saved"), nil
}

func (e *Ext) setEnabled(lang string, on bool) (string, error) {
	err := e.update(func(c *Config) error {
		if on && !c.HasToken() {
			return &codeError{code: codeDisabled, msg: "no token"}
		}
		c.Enabled = on
		return nil
	})
	if err != nil {
		return "", webErr(lang, err)
	}
	if on {
		e.tick(true)
		return tr(lang, "켰습니다", "Turned on"), nil
	}
	return tr(lang, "껐습니다. PVE 의 토큰은 남아 있습니다.", "Turned off. The PVE token stays."), nil
}

// webSetup takes the pasted token.
func (e *Ext) webSetup(ctx context.Context, lang, form string, values map[string]string) (string, error) {
	if form != "token" {
		return "", &webui.ExtError{Status: http.StatusBadRequest, Code: "bad_form", Message: "unknown form"}
	}
	cfg, _, err := e.useToken(ctx, values["token_id"], values["token_secret"])
	if err != nil {
		return "", webErr(lang, err)
	}
	e.logf("Proxmox: token %s set from the WebUI", cfg.TokenID)
	e.tick(true)
	return fmt.Sprintf(tr(lang, "토큰 %s 으로 켰습니다", "Turned on with %s"), cfg.TokenID), nil
}
