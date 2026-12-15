//go:build !linux

package main

import (
	"context"
	"errors"

	"github.com/Protomothis/smartthings-pc-control/internal/linuxsys"
)

// errNotLinux is every system call's answer outside Linux: the package
// builds there so its logic is tested on the Windows development machine,
// but the client itself only runs on Linux.
var errNotLinux = errors.New("the Linux client runs on Linux only")

type otherPlatform struct{}

func newPlatform() platform { return otherPlatform{} }

func (otherPlatform) MachineID() (string, error) { return "", errNotLinux }
func (otherPlatform) Host() (linuxsys.HostInfo, error) {
	return linuxsys.HostInfo{}, errNotLinux
}
func (otherPlatform) Interfaces(context.Context) ([]linuxsys.NetInterface, error) {
	return nil, errNotLinux
}
func (otherPlatform) Addrs(string) []string                { return nil }
func (otherPlatform) Power() powerControl                  { return otherPower{} }
func (otherPlatform) Jobs(context.Context) ([]byte, error) { return nil, errNotLinux }
func (otherPlatform) Journal(context.Context, int) ([]byte, error) {
	return nil, errNotLinux
}
func (otherPlatform) NotifyReady() error        { return nil }
func (otherPlatform) NotifyStopping() error     { return nil }
func (otherPlatform) NotifyStatus(string) error { return nil }
func (otherPlatform) GraphicalSession(context.Context) (linuxsys.Session, bool, error) {
	return linuxsys.Session{}, false, errNotLinux
}
func (otherPlatform) LockSessions(context.Context) error { return errNotLinux }
func (otherPlatform) HoldIdle() (inhibition, error)      { return nil, errNotLinux }

type otherPower struct{}

func (otherPower) PowerOff(context.Context) error             { return errNotLinux }
func (otherPower) Reboot(context.Context) error               { return errNotLinux }
func (otherPower) Suspend(context.Context) error              { return errNotLinux }
func (otherPower) Hibernate(context.Context) error            { return errNotLinux }
func (otherPower) CanSuspend(context.Context) (bool, error)   { return false, errNotLinux }
func (otherPower) CanHibernate(context.Context) (bool, error) { return false, errNotLinux }
