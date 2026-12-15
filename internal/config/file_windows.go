package config

import "golang.org/x/sys/windows"

// privateFilesOn is PrivateFilesOn on Windows: elevated, or LocalSystem.
func privateFilesOn() bool {
	tok := windows.GetCurrentProcessToken()
	if tok.IsElevated() {
		return true
	}
	u, err := tok.GetTokenUser()
	return err == nil && u.User.Sid.IsWellKnown(windows.WinLocalSystemSid)
}
