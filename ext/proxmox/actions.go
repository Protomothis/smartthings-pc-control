package proxmox

// Starting and shutting down a guest, for Telegram and the WebUI alike.
// Every request passes the same gates: the extension on with a token on a
// ready node, control on here, and the token's own VM.PowerMgmt on the
// guest (from /access/permissions, asked again when older than 5 min);
// the token may hold nothing beyond VM.Audit and VM.PowerMgmt. Stop is
// always a clean shutdown (status/shutdown), never status/stop.

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/Protomothis/smartthings-pc-control/ext/proxmox/pveapi"
	"github.com/Protomothis/smartthings-pc-control/ext/proxmox/pveum"
)

// Actions.
const (
	actStart    = "start"
	actShutdown = "shutdown"
)

// taskTimeout bounds following a task: a guest's own shutdown may take
// minutes (PVE's default shutdown timeout is 180 s).
const taskTimeout = 4 * time.Minute

// tr picks the language.
func tr(lang, ko, en string) string {
	if lang == "en" {
		return en
	}
	return ko
}

// gate is the first reason the extension cannot act now, nil when it can
// show guests; power also asks for control.
func (e *Ext) gate(s state, power bool) error {
	switch {
	case !s.cfg.Enabled || !s.cfg.HasToken():
		return &codeError{code: codeDisabled, msg: "the Proxmox extension is off"}
	case !s.det.Ready():
		return &codeError{code: codeNotReady, msg: "Proxmox VE is not ready: " + s.det.Reason}
	case power && !s.cfg.Control:
		return &codeError{code: codeControlOff, msg: "starting and shutting down guests is off here"}
	}
	return nil
}

// powerPerms are the token's privileges, asked again when stale, and an
// error when it may not power vmid or holds too much.
func (e *Ext) powerPerms(ctx context.Context, vmid int) error {
	s := e.snapshot()
	perms, err := s.perms, s.permsErr
	fresh := false
	ask := func() {
		perms, err = checkTokenPerms(ctx, e.newAPI(s.cfg))
		fresh = true
		e.mu.Lock()
		e.st.perms, e.st.permsAt, e.st.permsErr = perms, e.now(), err
		e.mu.Unlock()
	}
	if s.permsAt.IsZero() || e.now().Sub(s.permsAt) >= permsEvery || perms == nil {
		ask()
	}
	path := "/vms/" + strconv.Itoa(vmid)
	if !fresh && (err != nil || !perms.Has(path, pveum.PrivPower)) {
		// A refusal from the cache may be out of date (rights granted on
		// the PVE side since): check once more before saying no.
		ask()
	}
	if err != nil {
		return err
	}
	if !perms.Has(path, pveum.PrivPower) {
		return &codeError{code: pveapi.CodeForbidden, msg: "the token has no VM.PowerMgmt on this guest"}
	}
	return nil
}

// canPower reports whether the buttons should show (no API call).
func (e *Ext) canPower(s state) bool {
	if e.gate(s, true) != nil || s.permsErr != nil || s.perms == nil {
		return false
	}
	return s.perms.Has(pveum.ACLPath, pveum.PrivPower)
}

// guest is vmid from the last poll.
func (s state) guest(vmid int) (pveapi.Guest, bool) {
	for _, g := range s.guests {
		if g.VMID == vmid && !g.Template {
			return g, true
		}
	}
	return pveapi.Guest{}, false
}

// act asks PVE to start or shut down vmid and follows the task in the
// background; the answer is what was asked (the end comes as a
// notification and in the next poll).
func (e *Ext) act(ctx context.Context, lang, action string, vmid int) (string, error) {
	s := e.snapshot()
	if err := e.gate(s, true); err != nil {
		return "", err
	}
	g, ok := s.guest(vmid)
	if !ok {
		return "", &codeError{code: codeNoGuest, msg: fmt.Sprintf("guest %d is not on node %s", vmid, s.det.Node)}
	}
	if b := s.busy[vmid]; b != "" {
		return "", &codeError{code: codeBusy, msg: fmt.Sprintf("%s is busy (%s)", guestName(g), b)}
	}
	switch {
	case action == actStart && g.Running():
		return "", &codeError{code: codeState, msg: guestName(g) + " is running already"}
	case action == actShutdown && !g.Running():
		return "", &codeError{code: codeState, msg: guestName(g) + " is not running"}
	case action != actStart && action != actShutdown:
		return "", &codeError{code: codeState, msg: "unknown action " + action}
	}
	if err := e.powerPerms(ctx, vmid); err != nil {
		return "", err
	}
	c := e.newAPI(s.cfg)
	call := c.Start
	if action == actShutdown {
		call = c.Shutdown
	}
	upid, err := call(ctx, s.det.Node, g.Kind, vmid)
	if err != nil {
		return "", err
	}
	e.mu.Lock()
	if e.st.busy == nil {
		e.st.busy = map[int]string{}
	}
	e.st.busy[vmid] = action
	e.mu.Unlock()
	e.logf("Proxmox: %s %s (%d) asked", action, g.Name, vmid)
	// The task outlives the request (a Telegram press, a WebUI post).
	e.follows.Go(func() { e.follow(context.WithoutCancel(ctx), c, s.det.Node, upid, action, g) })
	return tr(lang,
		fmt.Sprintf("%s %s 요청함", guestName(g), map[string]string{actStart: "시작", actShutdown: "종료"}[action]),
		fmt.Sprintf("%s: %s requested", guestName(g), action)), nil
}

// follow waits for the task, says how it ended and polls again.
func (e *Ext) follow(ctx context.Context, c api, node, upid, action string, g pveapi.Guest) {
	ctx, cancel := context.WithTimeout(ctx, taskTimeout)
	defer cancel()
	err := c.WaitTask(ctx, node, upid)
	e.mu.Lock()
	delete(e.st.busy, g.VMID)
	notify := e.st.cfg.NotifyActions
	e.mu.Unlock()
	if err != nil {
		e.logf("Proxmox: %s %s (%d) failed: %v", action, g.Name, g.VMID, err)
	} else {
		e.logf("Proxmox: %s %s (%d) done", action, g.Name, g.VMID)
	}
	e.poll(ctx)
	if notify {
		e.emit("extension", "action", actionFields(e.language(), action, g, err))
	}
}

// actionFields are the extension.action notification's fields.
func actionFields(lang, action string, g pveapi.Guest, err error) map[string]string {
	name := guestName(g)
	var title, text string
	switch {
	case err != nil:
		title = tr(lang, "Proxmox 게스트 작업 실패", "Proxmox guest action failed")
		text = tr(lang,
			fmt.Sprintf("%s %s 실패: %v", name, map[string]string{actStart: "시작", actShutdown: "종료"}[action], err),
			fmt.Sprintf("%s: %s failed: %v", name, action, err))
	case action == actStart:
		title = tr(lang, "Proxmox 게스트 시작", "Proxmox guest started")
		text = tr(lang, name+" 시작됨", name+" started")
	default:
		title = tr(lang, "Proxmox 게스트 종료", "Proxmox guest shut down")
		text = tr(lang, name+" 종료됨", name+" shut down")
	}
	return map[string]string{"ext": Name, "title": title, "text": text}
}

// guestName is "name (101)", or the id alone.
func guestName(g pveapi.Guest) string {
	if g.Name == "" {
		return strconv.Itoa(g.VMID)
	}
	return fmt.Sprintf("%s (%d)", g.Name, g.VMID)
}

// kindLabel is VM or CT.
func kindLabel(g pveapi.Guest) string {
	if g.Kind == pveapi.KindCT {
		return "CT"
	}
	return "VM"
}

// errText is a refusal in lang with its fix.
func errText(lang string, err error) string {
	code := codeOf(err)
	switch code {
	case pveapi.CodeUnauthorized:
		return tr(lang, "토큰이 거부됨: ", "token refused: ") + command + " enable"
	case pveapi.CodeForbidden:
		return tr(lang, "토큰 권한 부족: ", "the token lacks the privilege: ") + command + " power on"
	case pveapi.CodeUnreachable:
		return tr(lang, "Proxmox API 응답 없음: systemctl status pveproxy", "Proxmox API does not answer: systemctl status pveproxy")
	case pveapi.CodeCertChanged, pveapi.CodeNoCert:
		return tr(lang, "pveproxy 인증서가 바뀜: ", "pveproxy's certificate changed: ") + command + " refresh-cert"
	case codeTooBroad:
		return tr(lang, "토큰 권한이 너무 넓음(VM.Audit·VM.PowerMgmt 만 허용): ", "the token may do too much (only VM.Audit and VM.PowerMgmt): ") + command + " enable"
	case codeDisabled:
		return tr(lang, "Proxmox 확장이 꺼져 있음", "the Proxmox extension is off")
	case codeNotReady:
		return tr(lang, "Proxmox VE 준비 안 됨", "Proxmox VE is not ready")
	case codeControlOff:
		return tr(lang, "게스트 제어가 꺼져 있음(설정 탭 또는 ", "guest control is off (settings tab or ") + command + " power on)"
	case codeNoGuest:
		return tr(lang, "그런 게스트가 없음", "no such guest")
	case codeBusy:
		return tr(lang, "이미 작업 중", "busy already")
	case codeState:
		return err.Error()
	}
	return err.Error()
}
