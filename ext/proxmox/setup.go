package proxmox

// The extension's part of `smartthings-pc-control setup`: on a Proxmox VE
// node the interview asks whether to show the guests (and whether to allow
// starting and shutting them down); --proxmox on|off and
// --proxmox-power on|off do the same from a script.

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
)

// setupFlags are the values of --proxmox and --proxmox-power; nil: not given.
type setupFlags struct {
	on    *bool
	power *bool
}

// onOffFlag is a flag that takes on or off.
type onOffFlag struct {
	name string
	dst  **bool
}

func (f onOffFlag) String() string { return "" }
func (f onOffFlag) Set(s string) error {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "on", "yes", "true", "1":
		v := true
		*f.dst = &v
	case "off", "no", "false", "0":
		v := false
		*f.dst = &v
	default:
		return fmt.Errorf("--%s takes on or off, not %q", f.name, s)
	}
	return nil
}

// SetupFlags implements cmd/linux's SetupStep.
func (e *Ext) SetupFlags(fs *flag.FlagSet) {
	fs.Var(onOffFlag{"proxmox", &e.flags.on}, "proxmox", "on or off: Proxmox VE guest status (makes the PVE user and token; on a PVE node)")
	fs.Var(onOffFlag{"proxmox-power", &e.flags.power}, "proxmox-power", "on or off: allow starting and shutting down Proxmox guests")
}

// SetupGiven implements cmd/linux's SetupStep.
func (e *Ext) SetupGiven() bool { return e.flags.on != nil || e.flags.power != nil }

// SetupRun implements cmd/linux's SetupStep.
func (e *Ext) SetupRun(interactive bool, yesNo func(question string, def bool) bool, stdout, _ io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
	defer cancel()
	det := Detect(e.root)
	if interactive {
		switch det.State {
		case StateAbsent:
			return nil
		case StateNotReady:
			fmt.Fprintf(stdout, "\nProxmox VE %s found but not ready (%s); `%s enable` later shows its guests.\n", det.Version, det.Reason, command)
			return nil
		}
		return e.setupAsk(ctx, det, yesNo, stdout)
	}
	cfg, err := e.load()
	if err != nil {
		return err
	}
	switch {
	case e.flags.on != nil && *e.flags.on:
		power := cfg.Control
		if e.flags.power != nil {
			power = *e.flags.power
		}
		if cfg.Enabled && cfg.Managed && cfg.HasToken() {
			if power != cfg.Control {
				return e.setPower(ctx, power, stdout)
			}
			fmt.Fprintln(stdout, "Proxmox: already on.")
			return nil
		}
		return e.enable(ctx, power, stdout)
	case e.flags.on != nil:
		if !cfg.Enabled {
			return nil
		}
		return e.cliDisable(stdout)
	default: // --proxmox-power alone
		return e.setPower(ctx, *e.flags.power, stdout)
	}
}

// setupAsk is the interview step on a ready node.
func (e *Ext) setupAsk(ctx context.Context, det Detection, yesNo func(string, bool) bool, out io.Writer) error {
	cfg, err := e.load()
	if err != nil {
		return err
	}
	fmt.Fprintln(out)
	on := yesNo(fmt.Sprintf("5. Proxmox VE %s detected (node %s). Show its guests in SmartThings, Telegram /guests and the WebUI?", det.Version, det.Node), true)
	if !on {
		if cfg.Enabled {
			return e.cliDisable(out)
		}
		return nil
	}
	power := yesNo("   Also allow starting and shutting down guests from Telegram and the WebUI?", cfg.Control)
	if cfg.Enabled && cfg.HasToken() {
		if power == cfg.Control {
			return nil
		}
		return e.setPower(ctx, power, out)
	}
	return e.enable(ctx, power, out)
}

// NextLines implements cmd/linux's SetupStep.
func (e *Ext) NextLines() []string {
	det := Detect(e.root)
	if det.State == StateAbsent {
		return nil
	}
	cfg, err := LoadConfig(e.dir)
	if err == nil && cfg.Enabled && cfg.HasToken() {
		return []string{"Proxmox guests: Telegram /guests, WebUI Control tab   (smartthings-pc-control proxmox status)"}
	}
	return []string{command + " enable   # optional: Proxmox VE guest status"}
}
