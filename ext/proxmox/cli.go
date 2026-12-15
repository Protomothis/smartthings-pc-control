package proxmox

// `smartthings-pc-control proxmox …`: the only place that touches the
// Proxmox VE side (pveum), run as root on the node.
//
//	proxmox status
//	proxmox enable [--power] [--yes]   make the user, roles and token, turn it on
//	proxmox power on|off               allow (or stop) starting and shutting down guests
//	proxmox use-token --id <id>        use a token made in PVE (secret on stdin)
//	proxmox disable                    turn it off here, keep the token
//	proxmox remove [--yes]             delete what enable made and proxmox.json
//	proxmox refresh-cert               pin pveproxy's current certificate again

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/Protomothis/smartthings-pc-control/ext/proxmox/pveapi"
	"github.com/Protomothis/smartthings-pc-control/ext/proxmox/pveum"
)

const cliTimeout = 60 * time.Second

// command is the CLI's name for the program (in hints).
const command = "sudo smartthings-pc-control proxmox"

const cliHelp = `usage: smartthings-pc-control proxmox <command>   (as root on the Proxmox VE node)

  status                    what is detected and configured, and whether the API answers
  enable [--power] [--yes]  create the PVE user stpc@pve, its roles and this node's token, turn it on
                            (--power: also allow starting and shutting down guests)
  power on|off              allow or stop starting and shutting down guests
  use-token --id <id>       use a token made in the PVE UI instead; the secret is read from stdin
  disable                   turn the extension off here (the token stays)
  remove [--yes]            delete what enable made (this node's token; the user and roles with
                            the last one) and proxmox.json
  refresh-cert              pin pveproxy's current certificate again (after a renewal, when the
                            service cannot read /etc/pve/local)
`

// CLIName implements cmd/linux's CLICommand.
func (*Ext) CLIName() string { return "proxmox" }

// CLIUsage implements cmd/linux's CLICommand.
func (*Ext) CLIUsage() string {
	return "proxmox   Proxmox VE guests: status, enable, power on|off, use-token, disable, remove (sudo)"
}

// RunCLI implements cmd/linux's CLICommand.
func (e *Ext) RunCLI(args []string, stdin *bufio.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, cliHelp)
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
	defer cancel()
	sub, rest := args[0], args[1:]
	var err error
	switch sub {
	case "status":
		return e.cliStatus(ctx, stdout)
	case "enable":
		fs := newFlags("enable", stderr)
		power := fs.Bool("power", false, "also allow starting and shutting down guests")
		yes := fs.Bool("yes", false, "do not ask")
		if code, ok := parse(fs, rest); !ok {
			return code
		}
		err = e.cliEnable(ctx, *power, *yes, stdin, stdout)
	case "power":
		if len(rest) != 1 || (rest[0] != "on" && rest[0] != "off") {
			fmt.Fprintln(stderr, "usage: smartthings-pc-control proxmox power on|off")
			return 2
		}
		err = e.cliPower(ctx, rest[0] == "on", stdout)
	case "use-token":
		fs := newFlags("use-token", stderr)
		id := fs.String("id", "", "the token id, user@realm!name")
		if code, ok := parse(fs, rest); !ok {
			return code
		}
		err = e.cliUseToken(ctx, *id, stdin, stdout)
	case "disable":
		err = e.cliDisable(stdout)
	case "remove":
		fs := newFlags("remove", stderr)
		yes := fs.Bool("yes", false, "do not ask")
		if code, ok := parse(fs, rest); !ok {
			return code
		}
		err = e.cliRemove(ctx, *yes, stdin, stdout)
	case "refresh-cert":
		err = e.cliRefreshCert(stdout)
	case "help", "--help", "-h":
		fmt.Fprint(stdout, cliHelp)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown proxmox command %q\n\n%s", sub, cliHelp)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "proxmox:", err)
		return 1
	}
	return 0
}

func newFlags(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("proxmox "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

// parse parses args; ok false with the exit code on an error or -h.
func parse(fs *flag.FlagSet, args []string) (int, bool) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, false
		}
		return 2, false
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(fs.Output(), "unexpected argument %q\n", fs.Arg(0))
		return 2, false
	}
	return 0, true
}

// needRoot refuses a step that writes /etc or runs pveum as anyone else.
func (e *Ext) needRoot() error {
	if !e.isRoot() {
		return errors.New("run it as root: " + command + " …")
	}
	return nil
}

// ready is the node, or why the extension cannot be used here.
func (e *Ext) ready() (Detection, error) {
	d := Detect(e.root)
	switch d.State {
	case StateAbsent:
		return d, errors.New("this machine has no Proxmox VE: not installed (no pve-manager package)")
	case StateNotReady:
		return d, fmt.Errorf("the Proxmox VE %s here is not ready: %s", d.Version, d.Reason)
	}
	return d, nil
}

func (e *Ext) load() (Config, error) {
	cfg, err := LoadConfig(e.dir)
	if err != nil {
		return cfg, fmt.Errorf("%w (fix or delete it)", err)
	}
	return cfg, nil
}

func (e *Ext) save(cfg Config) error { return saveConfig(e.dir, cfg, e.keepOwner) }

func (e *Ext) manager(out io.Writer) pveum.Manager {
	return pveum.Manager{Run: e.pveum, Log: func(format string, args ...any) {
		fmt.Fprintf(out, "  "+format+"\n", args...)
	}}
}

// ask asks a yes/no question on out; Enter keeps def.
func ask(in *bufio.Reader, out io.Writer, question string, def bool) bool {
	hint := map[bool]string{true: "Y/n", false: "y/N"}[def]
	fmt.Fprintf(out, "%s [%s]: ", question, hint)
	line, _ := in.ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	case "n", "no":
		return false
	}
	return def
}

// enable makes the PVE side and turns the extension on; the CLI and
// setup share it.
func (e *Ext) enable(ctx context.Context, power bool, out io.Writer) error {
	if err := e.needRoot(); err != nil {
		return err
	}
	det, err := e.ready()
	if err != nil {
		return err
	}
	cfg, err := e.load()
	if err != nil {
		return err
	}
	if cfg.HasToken() && !cfg.Managed {
		fmt.Fprintf(out, "Replacing the token you set (%s); it stays in PVE until you delete it there.\n", cfg.TokenID)
	}
	fmt.Fprintln(out, "Creating on Proxmox VE:")
	made, err := e.manager(out).Provision(ctx, det.Node, power)
	if err != nil {
		return err
	}
	cfg.Enabled, cfg.Managed, cfg.Control = true, true, power
	cfg.TokenID, cfg.TokenSecret = made.TokenID, made.Secret
	cfg, pinned := e.pin(cfg)
	if err := e.save(cfg); err != nil {
		return fmt.Errorf("the token was made but %s could not be saved: %w (run enable again)", FileName, err)
	}
	if !pinned {
		fmt.Fprintln(out, "Warning: /etc/pve/local/pve-ssl.pem is unreadable; the service may not trust pveproxy.")
	}
	e.reportAPI(ctx, cfg, det, out)
	what := "see guests"
	if power {
		what = "see, start and shut down guests"
	}
	fmt.Fprintf(out, "Proxmox: on, token %s may %s. The service picks it up within 10 s.\n", cfg.TokenID, what)
	return nil
}

// reportAPI tries the token and prints what it sees (never fatal: the
// settings are saved already).
func (e *Ext) reportAPI(ctx context.Context, cfg Config, det Detection, out io.Writer) {
	c := e.newAPI(cfg)
	if _, err := checkTokenPerms(ctx, c); err != nil {
		fmt.Fprintf(out, "Warning: %v (%s)\n", err, fixFor(codeOf(err)))
		return
	}
	gs, err := c.Guests(ctx, det.Node)
	if err != nil {
		fmt.Fprintf(out, "Warning: guest list: %v (%s)\n", err, fixFor(codeOf(err)))
		return
	}
	run, total := counts(gs)
	fmt.Fprintf(out, "API answers: %d of %d guests running on %s.\n", run, total, det.Node)
}

func (e *Ext) cliEnable(ctx context.Context, power, yes bool, in *bufio.Reader, out io.Writer) error {
	if err := e.needRoot(); err != nil {
		return err
	}
	det, err := e.ready()
	if err != nil {
		return err
	}
	name, err := pveum.TokenName(det.Node)
	if err != nil {
		return err
	}
	role := pveum.RoleAudit
	if power {
		role = pveum.RolePower
	}
	fmt.Fprintf(out, `This creates on Proxmox VE %s (shared by the whole cluster):
  user  %s (no password: it cannot log in)
  roles %s (%s) and %s (%s)
  ACL   %s for the user (%s)
  token %s, privilege separated, with %s on %s
`, det.Version, pveum.User, pveum.RoleAudit, pveum.RolePrivs[pveum.RoleAudit], pveum.RolePower, pveum.RolePrivs[pveum.RolePower],
		pveum.ACLPath, pveum.RolePower, pveum.TokenID(name), role, pveum.ACLPath)
	if !yes && !ask(in, out, "Continue?", true) {
		return errors.New("nothing changed")
	}
	return e.enable(ctx, power, out)
}

// setPower allows or stops guest power: the token's role when this
// program made it, and the control switch.
func (e *Ext) setPower(ctx context.Context, on bool, out io.Writer) error {
	if err := e.needRoot(); err != nil {
		return err
	}
	cfg, err := e.load()
	if err != nil {
		return err
	}
	if !cfg.HasToken() {
		return errors.New("the extension has no token yet: " + command + " enable")
	}
	if cfg.Managed {
		if err := e.manager(out).SetPower(ctx, cfg.TokenID, on); err != nil {
			return err
		}
	} else if on {
		fmt.Fprintf(out, "Note: %s was made in PVE; it needs VM.PowerMgmt on /vms there.\n", cfg.TokenID)
	}
	cfg.Control = on
	if err := e.save(cfg); err != nil {
		return err
	}
	if on {
		fmt.Fprintln(out, "Proxmox: guests may be started and shut down (Telegram /guests, the WebUI).")
	} else {
		fmt.Fprintln(out, "Proxmox: guests are shown only.")
	}
	return nil
}

func (e *Ext) cliPower(ctx context.Context, on bool, out io.Writer) error {
	return e.setPower(ctx, on, out)
}

// useToken checks a token made in PVE and turns the extension on with it;
// the CLI and the WebUI's form share it.
func (e *Ext) useToken(ctx context.Context, id, secret string) (Config, Detection, error) {
	det, err := e.ready()
	if err != nil {
		return Config{}, det, &codeError{code: codeNotReady, msg: err.Error()}
	}
	id, secret = strings.TrimSpace(id), strings.TrimSpace(secret)
	if err := checkToken(id, secret); err != nil {
		return Config{}, det, &codeError{code: codeBadToken, msg: err.Error()}
	}
	cfg, err := e.load()
	if err != nil {
		return cfg, det, err
	}
	if cfg.Managed && cfg.HasToken() {
		return cfg, det, &codeError{code: codeManaged, msg: "a token made by `proxmox enable` is in use; run " + command + " remove first"}
	}
	try := cfg
	try.TokenID, try.TokenSecret = id, secret
	try, _ = e.pin(try)
	c := e.newAPI(try)
	perms, err := checkTokenPerms(ctx, c)
	if err != nil {
		return cfg, det, err
	}
	if _, err := c.Guests(ctx, det.Node); err != nil {
		return cfg, det, err
	}
	try.Enabled, try.Managed = true, false
	// Control stays as it was, and only where the token can do it.
	try.Control = try.Control && perms.Has(pveum.ACLPath, pveum.PrivPower)
	if err := e.save(try); err != nil {
		return cfg, det, err
	}
	return try, det, nil
}

func (e *Ext) cliUseToken(ctx context.Context, id string, in *bufio.Reader, out io.Writer) error {
	if err := e.needRoot(); err != nil {
		return err
	}
	if id == "" {
		return errors.New("--id user@realm!name is needed; the secret is read from stdin")
	}
	fmt.Fprintln(out, "Token secret (one line on stdin):")
	secret, _ := in.ReadString('\n')
	cfg, det, err := e.useToken(ctx, id, secret)
	if err != nil {
		return fmt.Errorf("%w (%s)", err, fixFor(codeOf(err)))
	}
	e.reportAPI(ctx, cfg, det, out)
	fmt.Fprintf(out, "Proxmox: on with %s. The service picks it up within 10 s.\n", cfg.TokenID)
	return nil
}

func (e *Ext) cliDisable(out io.Writer) error {
	if err := e.needRoot(); err != nil {
		return err
	}
	cfg, err := e.load()
	if err != nil {
		return err
	}
	cfg.Enabled = false
	if err := e.save(cfg); err != nil {
		return err
	}
	fmt.Fprintln(out, "Proxmox: off. The token stays (`"+command+" remove` deletes it).")
	return nil
}

func (e *Ext) cliRemove(ctx context.Context, yes bool, in *bufio.Reader, out io.Writer) error {
	if err := e.needRoot(); err != nil {
		return err
	}
	cfg, err := e.load()
	if err != nil {
		return err
	}
	if cfg.Managed {
		det := Detect(e.root)
		if !yes && !ask(in, out, fmt.Sprintf("Delete token %s from Proxmox VE (and %s with its roles if no other node uses them)?", cfg.TokenID, pveum.User), false) {
			return errors.New("nothing changed")
		}
		if det.State == StateAbsent {
			return errors.New("no Proxmox VE is installed here; delete the token in the PVE UI (Datacenter › Permissions › API Tokens)")
		}
		name, ok := strings.CutPrefix(cfg.TokenID, pveum.User+"!")
		if !ok {
			return fmt.Errorf("%s is not a token of %s", cfg.TokenID, pveum.User)
		}
		fmt.Fprintln(out, "Removing from Proxmox VE:")
		if err := e.manager(out).Remove(ctx, name); err != nil {
			return err
		}
	} else if cfg.HasToken() {
		fmt.Fprintf(out, "%s was made in PVE; delete it there if you no longer need it.\n", cfg.TokenID)
	}
	if err := removeConfig(e.dir); err != nil {
		return err
	}
	fmt.Fprintf(out, "Proxmox: removed (%s deleted).\n", FileName)
	return nil
}

func (e *Ext) cliRefreshCert(out io.Writer) error {
	if err := e.needRoot(); err != nil {
		return err
	}
	cfg, err := e.load()
	if err != nil {
		return err
	}
	c, path, err := e.certFromFiles()
	if err != nil {
		return fmt.Errorf("no readable certificate under /etc/pve/local: %w", err)
	}
	cfg.CertSHA256, cfg.CertPEM = pveapi.Fingerprint(c), pveapi.EncodePEM(c)
	if err := e.save(cfg); err != nil {
		return err
	}
	fmt.Fprintf(out, "Pinned %s (SHA-256 %s, valid until %s).\n", path, cfg.CertSHA256, c.NotAfter.Format("2006-01-02"))
	return nil
}

func (e *Ext) cliStatus(ctx context.Context, out io.Writer) int {
	det := Detect(e.root)
	switch det.State {
	case StateAbsent:
		fmt.Fprintln(out, "Proxmox VE: not installed here")
		return 1
	case StateNotReady:
		fmt.Fprintf(out, "Proxmox VE: %s installed, not ready: %s\n", det.Version, det.Reason)
	default:
		fmt.Fprintf(out, "Proxmox VE: %s, node %s\n", det.Version, det.Node)
	}
	cfg, err := LoadConfig(e.dir)
	if err != nil {
		fmt.Fprintf(out, "Settings:   %v\n", err)
		return 1
	}
	for _, line := range cfgLines(cfg) {
		fmt.Fprintln(out, line)
	}
	if !cfg.HasToken() || !det.Ready() {
		return 0
	}
	c := e.newAPI(cfg)
	if v, err := c.Version(ctx); err != nil {
		fmt.Fprintf(out, "API:        %v (%s)\n", err, fixFor(codeOf(err)))
		return 1
	} else {
		fmt.Fprintf(out, "API:        answers (pveproxy %s)\n", v)
	}
	perms, err := checkTokenPerms(ctx, c)
	if perms != nil {
		var privs []string
		for p := range perms.Privileges() {
			privs = append(privs, p)
		}
		fmt.Fprintf(out, "Privileges: %s\n", strings.Join(slices.Sorted(slices.Values(privs)), ", "))
	}
	if err != nil {
		fmt.Fprintf(out, "            %v (%s)\n", err, fixFor(codeOf(err)))
		return 1
	}
	gs, err := c.Guests(ctx, det.Node)
	if err != nil {
		fmt.Fprintf(out, "Guests:     %v (%s)\n", err, fixFor(codeOf(err)))
		return 1
	}
	run, total := counts(gs)
	fmt.Fprintf(out, "Guests:     %d of %d running\n", run, total)
	return 0
}

// cfgLines describe proxmox.json without its secret.
func cfgLines(cfg Config) []string {
	tok := "none"
	if cfg.HasToken() {
		tok = cfg.TokenID
		if cfg.Managed {
			tok += " (made by enable)"
		} else {
			tok += " (made in PVE)"
		}
	}
	return []string{
		fmt.Sprintf("Extension:  %s, token %s", onOff(cfg.Enabled), tok),
		fmt.Sprintf("Control:    %s (start and shut down guests), Telegram notes on host shutdown %s, action messages %s",
			onOff(cfg.Control), onOff(cfg.NotifyGuests), onOff(cfg.NotifyActions)),
	}
}

// CLIStatus implements cmd/linux's CLICommand: the `status` lines; none
// where Proxmox VE is absent.
func (e *Ext) CLIStatus() []string {
	det := Detect(e.root)
	if det.State == StateAbsent {
		return nil
	}
	cfg, err := LoadConfig(e.dir)
	if err != nil {
		return []string{"Proxmox:   " + err.Error()}
	}
	head := fmt.Sprintf("Proxmox:   VE %s, node %s", det.Version, det.Node)
	if !det.Ready() {
		head = fmt.Sprintf("Proxmox:   VE %s found, not ready (%s)", det.Version, det.Reason)
	}
	switch {
	case cfg.Enabled && cfg.HasToken():
		return []string{head, fmt.Sprintf("  extension on, token %s, control %s (smartthings-pc-control proxmox status)", cfg.TokenID, onOff(cfg.Control))}
	default:
		return []string{head, "  extension off (" + command + " enable: guest status in SmartThings, Telegram, WebUI)"}
	}
}

// fixFor is how to fix an error code, for the CLI.
func fixFor(code string) string {
	switch code {
	case pveapi.CodeUnauthorized:
		return "the token is unknown or its secret wrong: " + command + " enable, or use-token again"
	case pveapi.CodeForbidden:
		return "the token lacks the privilege: " + command + " power on, or give it VM.Audit/VM.PowerMgmt on /vms in PVE"
	case pveapi.CodeUnreachable:
		return "pveproxy does not answer on 127.0.0.1:8006: systemctl status pveproxy"
	case pveapi.CodeCertChanged, pveapi.CodeNoCert:
		return "pveproxy's certificate is not the trusted one: " + command + " refresh-cert"
	case codeTooBroad:
		return "use a token with only VM.Audit (and VM.PowerMgmt), e.g. " + command + " enable"
	case codeManaged:
		return command + " remove, then use-token"
	}
	return "see journalctl -u smartthings-pc-control"
}

// counts are the running and all guests, templates left out.
func counts(gs []pveapi.Guest) (running, total int) {
	for _, g := range gs {
		if g.Template {
			continue
		}
		total++
		if g.Running() {
			running++
		}
	}
	return running, total
}
