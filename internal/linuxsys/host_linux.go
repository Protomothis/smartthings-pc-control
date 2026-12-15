package linuxsys

import (
	"os"
	"time"
)

// MachineID returns this program's app-specific id for /etc/machine-id,
// as a UUID string. The raw machine id is never returned.
func MachineID() (string, error) {
	id, err := machineIDFrom("/etc/machine-id")
	if err != nil {
		return "", err
	}
	return id.String(), nil
}

// Host returns the host name, OS name and boot time. A missing
// os-release leaves OSName "Linux"; a missing /proc/uptime is an error.
func Host() (HostInfo, error) {
	var h HostInfo
	h.Hostname, _ = os.Hostname()
	h.OSName = "Linux"
	for _, p := range []string{"/etc/os-release", "/usr/lib/os-release"} {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		fields, err := ParseOSRelease(f)
		f.Close()
		if err == nil {
			h.OSName = OSPrettyName(fields)
			break
		}
	}
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return h, err
	}
	if h.Uptime, err = ParseUptime(string(b)); err != nil {
		return h, err
	}
	h.Boot = time.Now().Add(-h.Uptime).Truncate(time.Second)
	return h, nil
}
