package webui

// Linux (#185): no tray app and no user session, so the local trust path
// (the loopback peer lookup behind the tray endpoints and the local login,
// #131) has nothing to find. Every lookup fails, which refuses the peer:
// the Linux client is set up from the LAN WebUI with the secret instead
// (docs/design/linux-agent.md §4.4).

import (
	"errors"
	"fmt"
	"time"

	"golang.org/x/sys/unix"
)

// Token stands in for a Windows user token; Deps.UserToken is never set
// on Linux.
type Token uintptr

// sinceBoot is the machine's uptime (sysinfo), 0 when it cannot be read.
func sinceBoot() time.Duration {
	var si unix.Sysinfo_t
	if err := unix.Sysinfo(&si); err != nil {
		return 0
	}
	return time.Duration(si.Uptime) * time.Second
}

// errNoLocalTrust is every peer lookup's answer on Linux.
var errNoLocalTrust = fmt.Errorf("local peer trust: %w", errors.ErrUnsupported)

// readTCPTable has no owner-PID table to read on Linux.
func readTCPTable() ([]tcpRow, error) { return nil, errNoLocalTrust }

// inspectProcess has no tray process to inspect on Linux.
func (s *Server) inspectProcess(pid uint32) (peerProcess, error) {
	return peerProcess{PID: pid}, errNoLocalTrust
}

// localAdministrators has no Administrators group on Linux.
func localAdministrators() ([]string, error) { return nil, errNoLocalTrust }

// targetUserSID is "": there is no user session the presets run in.
func (s *Server) targetUserSID() string { return "" }
