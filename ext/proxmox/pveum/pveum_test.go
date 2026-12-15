package pveum

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakePVE answers pveum like a node that has nothing of ours yet, records
// every argv and fails the call whose argv starts with failOn.
type fakePVE struct {
	calls  []string
	roles  string
	users  string
	tokens string
	failOn string
	tokOut string
}

func newFake() *fakePVE {
	return &fakePVE{
		roles:  `[{"roleid":"PVEAdmin","privs":"…"}]`,
		users:  `[{"userid":"root@pam"}]`,
		tokens: ``,
		tokOut: `{"full-tokenid":"stpc@pve!pve","info":{"privsep":"1"},"value":"11111111-2222-3333-4444-555555555555"}`,
	}
}

func (f *fakePVE) run(_ context.Context, args ...string) ([]byte, error) {
	line := strings.Join(args, " ")
	f.calls = append(f.calls, line)
	for _, a := range args {
		if strings.ContainsAny(a, ";|&$`\n") {
			return nil, errors.New("shell character in an argument: " + a)
		}
	}
	if f.failOn != "" && strings.HasPrefix(line, f.failOn) {
		return nil, errors.New("exit status 255: boom")
	}
	switch {
	case strings.HasPrefix(line, "role list"):
		return []byte(f.roles), nil
	case strings.HasPrefix(line, "user list"):
		return []byte(f.users), nil
	case strings.HasPrefix(line, "user token list"):
		if f.tokens == "" {
			return nil, errors.New("exit status 2: no such user ('stpc@pve')")
		}
		return []byte(f.tokens), nil
	case strings.HasPrefix(line, "user token add"):
		return []byte(f.tokOut), nil
	}
	return nil, nil
}

func TestProvision(t *testing.T) {
	f := newFake()
	m := Manager{Run: f.run}
	got, err := m.Provision(context.Background(), "pve", false)
	if err != nil {
		t.Fatal(err)
	}
	if got.TokenID != "stpc@pve!pve" || got.Secret != "11111111-2222-3333-4444-555555555555" {
		t.Errorf("provisioned %+v", got)
	}
	want := []string{
		"role list --output-format json",
		"role add STPCGuestAudit --privs VM.Audit",
		"role add STPCGuestPower --privs VM.Audit VM.PowerMgmt",
		"user list --output-format json",
		"user add stpc@pve --comment SmartThings PC Control (guest status)",
		"acl modify /vms --users stpc@pve --roles STPCGuestPower",
		"user token list stpc@pve --output-format json",
		"user token add stpc@pve pve --privsep 1 --comment SmartThings PC Control (guest status) --output-format json",
		"acl modify /vms --tokens stpc@pve!pve --roles STPCGuestAudit",
	}
	if strings.Join(f.calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("calls:\n%s\nwant:\n%s", strings.Join(f.calls, "\n"), strings.Join(want, "\n"))
	}
}

// What is there already is kept (its privileges reset) and an old token of
// the same name is replaced; --power grants the power role to the token.
func TestProvisionAgain(t *testing.T) {
	f := newFake()
	f.roles = `[{"roleid":"STPCGuestAudit"},{"roleid":"STPCGuestPower"}]`
	f.users = `[{"userid":"stpc@pve"}]`
	f.tokens = `[{"tokenid":"pve"},{"tokenid":"pve2"}]`
	if _, err := (Manager{Run: f.run}).Provision(context.Background(), "pve", true); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(f.calls, "\n")
	for _, s := range []string{"role modify STPCGuestAudit --privs VM.Audit", "role modify STPCGuestPower --privs VM.Audit VM.PowerMgmt",
		"user token remove stpc@pve pve", "acl modify /vms --tokens stpc@pve!pve --roles STPCGuestPower"} {
		if !strings.Contains(all, s) {
			t.Errorf("missing %q in\n%s", s, all)
		}
	}
	if strings.Contains(all, "user add") || strings.Contains(all, "role add") {
		t.Errorf("re-created what was there:\n%s", all)
	}
}

// A failure undoes what this run created, newest first, and nothing else.
func TestProvisionRollback(t *testing.T) {
	cases := []struct {
		failOn string
		undo   []string
	}{
		{"acl modify /vms --tokens", []string{"user token remove stpc@pve pve", "user delete stpc@pve", "role delete STPCGuestPower", "role delete STPCGuestAudit"}},
		{"user add", []string{"role delete STPCGuestPower", "role delete STPCGuestAudit"}},
		{"role add STPCGuestPower", []string{"role delete STPCGuestAudit"}},
	}
	for _, c := range cases {
		f := newFake()
		f.failOn = c.failOn
		_, err := (Manager{Run: f.run}).Provision(context.Background(), "pve", false)
		if err == nil {
			t.Errorf("%s: no error", c.failOn)
			continue
		}
		i := 0
		for i < len(f.calls) && !strings.HasPrefix(f.calls[i], c.failOn) {
			i++
		}
		after := f.calls[i+1:]
		if strings.Join(after, "\n") != strings.Join(c.undo, "\n") {
			t.Errorf("%s: undo\n%s\nwant\n%s", c.failOn, strings.Join(after, "\n"), strings.Join(c.undo, "\n"))
		}
	}
	// An unreadable token answer is a failure too.
	f := newFake()
	f.tokOut = "not json"
	if _, err := (Manager{Run: f.run}).Provision(context.Background(), "pve", false); err == nil || !strings.Contains(strings.Join(f.calls, "\n"), "user token remove stpc@pve pve") {
		t.Errorf("unreadable token kept: %v\n%s", err, strings.Join(f.calls, "\n"))
	}
}

// Remove takes this node's token, and the user and roles only when no other
// node's token is left.
func TestRemove(t *testing.T) {
	f := newFake()
	f.tokens = `[{"tokenid":"pve"},{"tokenid":"pve2"}]`
	if err := (Manager{Run: f.run}).Remove(context.Background(), "pve"); err != nil {
		t.Fatal(err)
	}
	if all := strings.Join(f.calls, "\n"); !strings.Contains(all, "user token remove stpc@pve pve") || strings.Contains(all, "user delete") {
		t.Errorf("with another node:\n%s", all)
	}
	f = newFake()
	f.tokens = `[{"tokenid":"pve"}]`
	if err := (Manager{Run: f.run}).Remove(context.Background(), "pve"); err != nil {
		t.Fatal(err)
	}
	if all := strings.Join(f.calls, "\n"); !strings.Contains(all, "user delete stpc@pve") || !strings.Contains(all, "role delete STPCGuestAudit") {
		t.Errorf("last node:\n%s", all)
	}
}

func TestSetPower(t *testing.T) {
	f := newFake()
	if err := (Manager{Run: f.run}).SetPower(context.Background(), "stpc@pve!pve", false); err != nil {
		t.Fatal(err)
	}
	want := "acl delete /vms --tokens stpc@pve!pve --roles STPCGuestPower\nacl modify /vms --tokens stpc@pve!pve --roles STPCGuestAudit"
	if got := strings.Join(f.calls, "\n"); got != want {
		t.Errorf("calls:\n%s", got)
	}
	if err := (Manager{Run: f.run}).SetPower(context.Background(), "root@pam!x", true); err == nil {
		t.Error("changed a token this program did not make")
	}
}

func TestTokenName(t *testing.T) {
	for node, want := range map[string]string{"pve": "pve", "protomox": "protomox", "node-1.lan": "node-1.lan", "1node": "node-1node", "": "", "--privsep": ""} {
		got, err := TokenName(node)
		if got != want || (want == "") != (err != nil) {
			t.Errorf("TokenName(%q) = %q, %v", node, got, err)
		}
	}
}
