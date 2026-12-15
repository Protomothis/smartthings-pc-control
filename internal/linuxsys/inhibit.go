package linuxsys

// idleInhibitArgs is the systemd-inhibit argument vector after the tool
// itself: an idle inhibitor in block mode held for as long as sleepPath
// (an absolute path to sleep) runs. Only idle is blocked, as on Windows
// (ES_SYSTEM_REQUIRED holds off the idle timer only): an explicit
// poweroff, reboot or suspend still happens.
func idleInhibitArgs(sleepPath, who, why string) []string {
	return []string{
		"--what=idle",
		"--mode=block",
		"--who=" + who,
		"--why=" + why,
		sleepPath, "infinity",
	}
}
