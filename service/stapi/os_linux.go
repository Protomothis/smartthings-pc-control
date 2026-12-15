package stapi

import (
	"time"

	"golang.org/x/sys/unix"
)

// osVersion is the OS part of the SSDP SERVER header, "Linux/6.8.12-4-pve"
// (the kernel release), "Linux" when it cannot be read.
func osVersion() string {
	var u unix.Utsname
	if err := unix.Uname(&u); err != nil {
		return "Linux"
	}
	release := unix.ByteSliceToString(u.Release[:])
	if release == "" {
		return "Linux"
	}
	return "Linux/" + release
}

// sinceBoot is the machine's uptime (sysinfo), 0 when it cannot be read.
func sinceBoot() time.Duration {
	var si unix.Sysinfo_t
	if err := unix.Sysinfo(&si); err != nil {
		return 0
	}
	return time.Duration(si.Uptime) * time.Second
}
