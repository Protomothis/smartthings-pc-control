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
func (*sysPlatform) NotifyReady() error          { return linuxsys.NotifyReady() }
func (*sysPlatform) NotifyStopping() error       { return linuxsys.NotifyStopping() }
func (*sysPlatform) NotifyStatus(s string) error { return linuxsys.NotifyStatus(s) }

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
