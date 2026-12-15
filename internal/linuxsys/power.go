package linuxsys

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// Runner runs a system tool and returns its standard output. argv[0] is
// the tool's bare name ("systemctl", "busctl", "ethtool"); the real runner
// starts it by absolute path without a shell. Tests pass a fake.
type Runner func(ctx context.Context, argv ...string) ([]byte, error)

// Power turns the host off or puts it to sleep through systemd, which asks
// logind; logind asks polkit, so the service user needs the polkit rule in
// packaging/linux.
type Power struct {
	Run Runner
}

// PowerOff shuts the host down (a Proxmox host stops its guests itself,
// pve-guests.service).
func (p *Power) PowerOff(ctx context.Context) error { return p.systemctl(ctx, "poweroff") }

// Reboot restarts the host.
func (p *Power) Reboot(ctx context.Context) error { return p.systemctl(ctx, "reboot") }

// Suspend suspends the host to RAM.
func (p *Power) Suspend(ctx context.Context) error { return p.systemctl(ctx, "suspend") }

// Hibernate suspends the host to disk.
func (p *Power) Hibernate(ctx context.Context) error { return p.systemctl(ctx, "hibernate") }

// --no-ask-password: the service has no terminal or agent to ask on; a
// denied action fails at once instead of waiting.
func (p *Power) systemctl(ctx context.Context, verb string) error {
	if _, err := p.Run(ctx, "systemctl", "--no-ask-password", verb); err != nil {
		return fmt.Errorf("systemctl %s: %w", verb, err)
	}
	return nil
}

// CanPowerOff reports whether logind would let this process power off.
func (p *Power) CanPowerOff(ctx context.Context) (bool, error) { return p.can(ctx, "CanPowerOff") }

// CanSuspend reports whether logind would let this process suspend.
func (p *Power) CanSuspend(ctx context.Context) (bool, error) { return p.can(ctx, "CanSuspend") }

// CanHibernate reports whether logind would let this process hibernate
// (it says "na" without a swap device big enough).
func (p *Power) CanHibernate(ctx context.Context) (bool, error) { return p.can(ctx, "CanHibernate") }

// can asks logind's Can* method. Only "yes" counts: "challenge" needs an
// interactive authentication the service cannot give, and "no"/"na" are
// plain refusals.
func (p *Power) can(ctx context.Context, method string) (bool, error) {
	out, err := p.Run(ctx, "busctl", "call", "--system",
		"org.freedesktop.login1", "/org/freedesktop/login1", "org.freedesktop.login1.Manager", method)
	if err != nil {
		return false, fmt.Errorf("login1 %s: %w", method, err)
	}
	v, err := ParseBusctlString(out)
	if err != nil {
		return false, fmt.Errorf("login1 %s: %w", method, err)
	}
	return v == "yes", nil
}

// ParseBusctlString reads busctl's reply for a method returning one
// string, `s "yes"`.
func ParseBusctlString(out []byte) (string, error) {
	s := strings.TrimSpace(string(out))
	rest, ok := strings.CutPrefix(s, "s ")
	if !ok {
		return "", fmt.Errorf("busctl: not a string reply: %q", truncate(s))
	}
	v, err := strconv.Unquote(rest)
	if err != nil {
		return "", fmt.Errorf("busctl: bad string %q", truncate(rest))
	}
	return v, nil
}

func truncate(s string) string {
	const limit = 200
	if len(s) > limit {
		return s[:limit] + "…"
	}
	return s
}
