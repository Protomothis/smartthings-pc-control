package power

// The PC's sleep states (#162), as the start-up log line and the suspend
// command see them. Windows reads them with GetPwrCapabilities
// (caps_windows.go); Linux has no equivalent here yet (#185).

import "strings"

// Capabilities is what the service reads from SYSTEM_POWER_CAPABILITIES.
type Capabilities struct {
	// S3 is SystemS3: classic sleep, what SetSuspendState(FALSE) enters.
	S3 bool
	// S4 is SystemS4 (hibernation supported) and HiberFile
	// HiberFilePresent (hibernation turned on).
	S4, HiberFile bool
	// AoAc is the S0 low power idle model: modern standby.
	AoAc bool
}

// ModernStandby reports whether the PC sleeps in S0 low power idle.
func (c Capabilities) ModernStandby() bool { return c.AoAc }

// String is the start-up log line's text, "modern standby (S0 low power
// idle), no S3, hibernate on".
func (c Capabilities) String() string {
	var parts []string
	if c.AoAc {
		parts = append(parts, "modern standby (S0 low power idle)")
	}
	if c.S3 {
		parts = append(parts, "S3 sleep")
	} else {
		parts = append(parts, "no S3")
	}
	switch {
	case c.S4 && c.HiberFile:
		parts = append(parts, "hibernate on")
	case c.S4:
		parts = append(parts, "hibernate off")
	default:
		parts = append(parts, "no hibernate")
	}
	return strings.Join(parts, ", ")
}
