package main

import (
	"context"

	"github.com/Protomothis/smartthings-pc-control/internal/linuxsys"
)

// platform is what the client asks of the system (internal/linuxsys on
// Linux, platform_linux.go). The daemon logic only sees this interface, so
// it builds and is tested on any OS with a fake.
type platform interface {
	// MachineID is the app-specific id derived from /etc/machine-id.
	MachineID() (string, error)
	// Host is the host name, OS name and boot time.
	Host() (linuxsys.HostInfo, error)
	// Interfaces lists the physical NICs with their Wake-on-LAN state.
	Interfaces(ctx context.Context) ([]linuxsys.NetInterface, error)
	// Addrs are the IP addresses of the interface name, link-local ones
	// left out.
	Addrs(name string) []string
	// Power runs and reports the logind power actions.
	Power() powerControl
	// Jobs is `systemctl list-jobs` (what the system is about to do when
	// the daemon is stopped).
	Jobs(ctx context.Context) ([]byte, error)
	// Notify sends one sd_notify state: READY=1, STOPPING=1 or a status
	// line.
	NotifyReady() error
	NotifyStopping() error
	NotifyStatus(s string) error
}

// powerControl is linuxsys.Power.
type powerControl interface {
	PowerOff(ctx context.Context) error
	Reboot(ctx context.Context) error
	Suspend(ctx context.Context) error
	Hibernate(ctx context.Context) error
	CanSuspend(ctx context.Context) (bool, error)
	CanHibernate(ctx context.Context) (bool, error)
}

var _ powerControl = (*linuxsys.Power)(nil)
