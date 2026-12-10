package main

import (
	"strings"

	"github.com/Protomothis/smartthings-pc-control/internal/linuxsys"
	"github.com/Protomothis/smartthings-pc-control/service/status"
)

// wolWarningUnknown is the scan's warning when ethtool could not say
// whether any adapter wakes on a magic packet.
const wolWarningUnknown = "Wake-on-LAN state unknown: install ethtool (it reads the adapter setting)"

// wolStatus maps the physical NICs (linuxsys.Interfaces) to the adapter
// scan the /st/v1 wol block and /api/wol-status are built from, in the
// Windows scan's shape (status.WoLStatus): MACs as AA-BB-…, Up/Down.
//
// An adapter in a bridge (Proxmox's vmbr0) has no address of its own: the
// bridge's addresses are listed for it, so the WoL choice can still match
// the hub's subnet to the card that has to stay awake.
func wolStatus(ifaces []linuxsys.NetInterface, addrs func(name string) []string) status.WoLStatus {
	out := status.WoLStatus{}
	if len(ifaces) == 0 {
		out.Error = "no network adapters found"
		return out
	}
	known := false
	for _, ni := range ifaces {
		ips := addrs(ni.Name)
		if len(ips) == 0 && ni.Bridge != "" {
			ips = addrs(ni.Bridge)
		}
		a := status.NetAdapter{
			Name:       ni.Name,
			MacAddress: strings.ToUpper(strings.ReplaceAll(ni.MAC, ":", "-")),
			IPs:        ips,
			Status:     "Down",
			WoLEnabled: ni.WoL.MagicEnabled(),
			WoLCapable: ni.WoL.MagicSupported(),
		}
		if ni.OperState == "up" {
			a.Status = "Up"
		}
		if ni.WoL.Known() {
			known = true
		}
		if a.Status == "Up" && a.WoLEnabled {
			out.Ready = true
		}
		out.Adapters = append(out.Adapters, a)
	}
	if !known {
		out.Warning = wolWarningUnknown
	}
	return out
}

// wolAdvice is the one line `status` prints for an adapter whose magic
// packet wake is off: how to turn it on now. Making it permanent differs
// per distribution (ifupdown, NetworkManager, systemd-networkd), so the
// client never changes it itself (linux-agent.md §4.2).
func wolAdvice(a status.NetAdapter) string {
	switch {
	case a.WoLEnabled:
		return ""
	case !a.WoLCapable:
		return a.Name + ": the adapter does not report Wake-on-LAN by magic packet"
	}
	return a.Name + ": Wake-on-LAN is off; `sudo ethtool -s " + a.Name + " wol g` turns it on until the next boot (make it permanent in your network configuration)"
}

// stopReasonFromJobs reads `systemctl list-jobs --no-legend` while the
// daemon is being stopped: a queued reboot.target means restart, a
// poweroff or halt target shutdown. Anything else is "" (a plain stop).
func stopReasonFromJobs(out []byte) string {
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		switch f[1] {
		case "reboot.target", "kexec.target", "soft-reboot.target":
			return "restart"
		case "poweroff.target", "halt.target":
			return "shutdown"
		}
	}
	return ""
}
