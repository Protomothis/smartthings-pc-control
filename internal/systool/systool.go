// Package systool starts the Windows tools the program still shells out
// to (netsh, sc, shutdown, wevtutil, PowerShell, cmd) by absolute path.
//
// The service runs as LocalSystem, and exec.Command("netsh") would search
// the current directory and PATH for it; a writable folder early on PATH
// would then run as SYSTEM. Every external tool therefore goes through
// this one helper, which only ever names files under the Windows
// directory the kernel reports (GetSystemWindowsDirectory, not the
// %SystemRoot% of an environment a caller may have built).
//
// On Linux (#185) the same rule holds for the system tools there
// (systemctl, ethtool…): they are started from the fixed system folders,
// never looked up on PATH (systool_linux.go).
package systool
