package devstate

// GetSystemPowerStatus reports no battery on Linux for now (#185): the
// client targets servers, and /sys/class/power_supply is optional in the
// first phase (docs/design/linux-agent.md §4.2). AC is reported online.
func GetSystemPowerStatus() (PowerStatus, error) {
	return PowerStatus{
		ACLineStatus:       acLineOnline,
		BatteryFlag:        batteryFlagNoBattery,
		BatteryLifePercent: 255,
	}, nil
}
