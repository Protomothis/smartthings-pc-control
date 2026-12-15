//go:build linux

package main

import (
	"context"
	"net"

	"github.com/Protomothis/smartthings-pc-control/internal/linuxsys"
)

// sysPlatform is the real system through internal/linuxsys.
type sysPlatform struct{ power *linuxsys.Power }

func newPlatform() platform { return &sysPlatform{power: linuxsys.NewPower()} }

func (*sysPlatform) MachineID() (string, error)       { return linuxsys.MachineID() }
func (*sysPlatform) Host() (linuxsys.HostInfo, error) { return linuxsys.Host() }
func (*sysPlatform) Interfaces(ctx context.Context) ([]linuxsys.NetInterface, error) {
	return linuxsys.Interfaces(ctx, linuxsys.ExecRunner)
}
func (p *sysPlatform) Power() powerControl { return p.power }
func (*sysPlatform) Jobs(ctx context.Context) ([]byte, error) {
	return linuxsys.ExecRunner(ctx, "systemctl", "list-jobs", "--no-legend", "--no-pager")
}
func (*sysPlatform) Journal(ctx context.Context, lines int) ([]byte, error) {
	return linuxsys.ExecRunner(ctx, journalArgs(lines)...)
}
func (*sysPlatform) NotifyReady() error          { return linuxsys.NotifyReady() }
func (*sysPlatform) NotifyStopping() error       { return linuxsys.NotifyStopping() }
func (*sysPlatform) NotifyStatus(s string) error { return linuxsys.NotifyStatus(s) }

func (*sysPlatform) GraphicalSession(ctx context.Context) (linuxsys.Session, bool, error) {
	return linuxsys.GraphicalSession(ctx, linuxsys.ExecRunner)
}
func (*sysPlatform) LockSessions(ctx context.Context) error {
	return linuxsys.LockSessions(ctx, linuxsys.ExecRunner)
}
func (*sysPlatform) HoldIdle() (inhibition, error) {
	h, err := linuxsys.HoldIdle("SmartThings PC Control", "keep-awake asked for from SmartThings, Telegram or the WebUI")
	if err != nil {
		return nil, err
	}
	return h, nil
}

func (*sysPlatform) Addrs(name string) []string {
	ifi, err := net.InterfaceByName(name)
	if err != nil {
		return nil
	}
	addrs, err := ifi.Addrs()
	if err != nil {
		return nil
	}
	var out []string
	for _, a := range addrs {
		ip, _, err := net.ParseCIDR(a.String())
		if err == nil && !ip.IsLinkLocalUnicast() {
			out = append(out, ip.String())
		}
	}
	return out
}
