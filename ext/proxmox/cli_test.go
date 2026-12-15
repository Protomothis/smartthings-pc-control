package proxmox

import (
	"bufio"
	"bytes"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Protomothis/smartthings-pc-control/ext/proxmox/pveum"
)

func runCLI(e *Ext, stdin string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := e.RunCLI(args, bufio.NewReader(strings.NewReader(stdin)), &out, &errb)
	return code, out.String(), errb.String()
}

// enable makes the PVE side, saves proxmox.json 0600 with the token and
// the pinned certificate, and the token works; power and remove follow it.
func TestCLIEnablePowerRemove(t *testing.T) {
	n := newNode(t)
	e := newTestExt(t, n, true)

	if code, out, errb := runCLI(e, "n\n", "enable"); code != 1 || !strings.Contains(errb, "nothing changed") || !strings.Contains(out, "stpc@pve!pve") {
		t.Fatalf("enable answered no = %d\n%s%s", code, out, errb)
	}
	code, out, errb := runCLI(e, "", "enable", "--yes")
	if code != 0 {
		t.Fatalf("enable = %d\n%s%s", code, out, errb)
	}
	if strings.Contains(out, testSecret) {
		t.Error("enable printed the token secret")
	}
	if !strings.Contains(out, "2 of 3 guests running") {
		t.Errorf("enable output:\n%s", out)
	}
	cfg, err := LoadConfig(e.dir)
	if err != nil || !cfg.Enabled || !cfg.Managed || cfg.Control || cfg.TokenID != "stpc@pve!pve" || cfg.TokenSecret != testSecret || len(cfg.CertSHA256) != 64 || cfg.CertPEM == "" {
		t.Fatalf("saved %+v, %v", cfg, err)
	}
	if fi, err := os.Stat(filepath.Join(e.dir, FileName)); err != nil || (fi.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/') {
		t.Errorf("proxmox.json mode %v, %v", fi.Mode(), err)
	}
	if n.privs["stpc@pve!pve"][pveum.PrivPower] {
		t.Error("enable without --power granted VM.PowerMgmt")
	}

	if code, out, errb := runCLI(e, "", "power", "on"); code != 0 || !n.privs["stpc@pve!pve"][pveum.PrivPower] {
		t.Fatalf("power on = %d\n%s%s", code, out, errb)
	}
	if cfg, _ := LoadConfig(e.dir); !cfg.Control {
		t.Error("power on left control off")
	}
	if code, _, _ := runCLI(e, "", "power", "maybe"); code != 2 {
		t.Error("power maybe accepted")
	}

	if code, out, _ := runCLI(e, "", "status"); code != 0 || !strings.Contains(out, "VM.Audit, VM.PowerMgmt") || !strings.Contains(out, "2 of 3 running") || strings.Contains(out, testSecret) {
		t.Errorf("status = %d\n%s", code, out)
	}
	if lines := strings.Join(e.CLIStatus(), "\n"); !strings.Contains(lines, "extension on, token stpc@pve!pve, control on") {
		t.Errorf("CLIStatus:\n%s", lines)
	}

	if code, out, errb := runCLI(e, "", "remove", "--yes"); code != 0 {
		t.Fatalf("remove = %d\n%s%s", code, out, errb)
	}
	if _, ok := n.tokens["stpc@pve!pve"]; ok {
		t.Error("remove left the token")
	}
	if all := strings.Join(n.pveum, "\n"); !strings.Contains(all, "user delete stpc@pve") {
		t.Errorf("remove did not take the user with the last token:\n%s", all)
	}
	if _, err := os.Stat(filepath.Join(e.dir, FileName)); !os.IsNotExist(err) {
		t.Errorf("proxmox.json kept: %v", err)
	}
}

// use-token reads the secret from stdin and refuses a token that may do
// more than see and power guests, or that cannot see them.
func TestCLIUseToken(t *testing.T) {
	n := newNode(t)
	e := newTestExt(t, n, true)
	n.grant("ops@pve!wide", testSecret, "VM.Audit", "Sys.Modify")
	n.grant("ops@pve!blind", testSecret)
	n.grant("ops@pve!view", testSecret, "VM.Audit")

	cases := []struct {
		id, stdin string
		code      int
		want      string
	}{
		{"ops@pve!wide", testSecret + "\n", 1, "may do more than see"},
		{"ops@pve!wide", "", 1, "not a PVE token secret"},
		{"no-bang", testSecret + "\n", 1, "user@realm!name"},
		{"ops@pve!view", "wrong-secret-1234\n", 1, "unauthorized"},
		{"ops@pve!view", testSecret + "\n", 0, "on with ops@pve!view"},
	}
	for _, c := range cases {
		code, out, errb := runCLI(e, c.stdin, "use-token", "--id", c.id)
		if code != c.code || !strings.Contains(out+errb, c.want) {
			t.Errorf("%s %q: %d\n%s%s", c.id, c.stdin, code, out, errb)
		}
		if strings.Contains(out+errb, testSecret) {
			t.Errorf("%s: printed the secret", c.id)
		}
	}
	cfg, _ := LoadConfig(e.dir)
	if !cfg.Enabled || cfg.Managed || cfg.TokenID != "ops@pve!view" {
		t.Errorf("saved %+v", cfg)
	}
	// A blind token: refused.
	if code, _, errb := runCLI(e, testSecret+"\n", "use-token", "--id", "ops@pve!blind"); code != 1 || !strings.Contains(errb, "cannot see guests") {
		t.Errorf("blind token: %d %s", code, errb)
	}
	// Not root: nothing is touched.
	e.isRoot = func() bool { return false }
	for _, args := range [][]string{{"enable", "--yes"}, {"disable"}, {"remove", "--yes"}, {"power", "on"}, {"refresh-cert"}} {
		if code, _, errb := runCLI(e, "", args...); code != 1 || !strings.Contains(errb, "as root") {
			t.Errorf("%v as a user: %d %s", args, code, errb)
		}
	}
}

// Where Proxmox VE is absent or not ready, enable refuses and says why.
func TestCLINotANode(t *testing.T) {
	n := newNode(t)
	e := newTestExt(t, n, true)
	e.root = fakeRoot(t, "", mountExt4, "")
	if code, _, errb := runCLI(e, "", "enable", "--yes"); code != 1 || !strings.Contains(errb, "not installed") {
		t.Errorf("absent: %d %s", code, errb)
	}
	if e.CLIStatus() != nil || e.NextLines() != nil {
		t.Error("status lines where Proxmox VE is absent")
	}
	e.root = fakeRoot(t, dpkgPVE, mountExt4, "")
	if code, _, errb := runCLI(e, "", "enable", "--yes"); code != 1 || !strings.Contains(errb, "not ready") {
		t.Errorf("not ready: %d %s", code, errb)
	}
	if len(n.pveum) != 0 {
		t.Errorf("pveum ran: %v", n.pveum)
	}
}

// setup: the interview asks on a ready node, the flags do the same.
func TestSetupStep(t *testing.T) {
	n := newNode(t)
	e := newTestExt(t, n, true)
	answers := []bool{true, false}
	var asked []string
	yesNo := func(q string, def bool) bool {
		asked = append(asked, q)
		a := answers[0]
		answers = answers[1:]
		return a
	}
	if err := e.SetupRun(true, yesNo, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 2 || !strings.Contains(asked[0], "Proxmox VE 9.3.1 detected") {
		t.Errorf("asked %q", asked)
	}
	if cfg, _ := LoadConfig(e.dir); !cfg.Enabled || cfg.Control {
		t.Errorf("after the interview %+v", cfg)
	}

	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	e.SetupFlags(fs)
	if err := fs.Parse([]string{"--proxmox-power", "on"}); err != nil || !e.SetupGiven() {
		t.Fatal(err)
	}
	if err := e.SetupRun(false, nil, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := LoadConfig(e.dir); !cfg.Control || !n.privs["stpc@pve!pve"][pveum.PrivPower] {
		t.Errorf("--proxmox-power on: %+v", cfg)
	}
	e.flags = setupFlags{}
	if err := fs.Parse([]string{"--proxmox", "off"}); err != nil {
		t.Fatal(err)
	}
	if err := e.SetupRun(false, nil, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := LoadConfig(e.dir); cfg.Enabled {
		t.Error("--proxmox off left it on")
	}
	if err := fs.Parse([]string{"--proxmox", "maybe"}); err == nil {
		t.Error("--proxmox maybe accepted")
	}

	// Absent: the interview asks nothing.
	e.root = fakeRoot(t, "", "", "")
	asked = nil
	if err := e.SetupRun(true, yesNo, io.Discard, io.Discard); err != nil || len(asked) != 0 {
		t.Errorf("absent asked %q, %v", asked, err)
	}
}
