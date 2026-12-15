package main

import (
	"strings"

	"github.com/Protomothis/smartthings-pc-control/internal/linuxsys"
	"github.com/Protomothis/smartthings-pc-control/service/status"
)

// wolWarningUnknown is the scan's warning when ethtool could not say
// whether an adapter wakes on a magic packet: it is missing, or it may not
// read the setting (the kernel wants CAP_NET_ADMIN; the --user install and
// a unit edited without it have none, #190), or the driver has no WoL
// (virtio). Such an adapter is reported unknown, never off.
const wolWarningUnknown = "Wake-on-LAN state unknown: ethtool did not report it (install ethtool; reading it needs root with CAP_NET_ADMIN)"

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
	unknown := false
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
			WoLUnknown: !ni.WoL.Known(),
		}
		if ni.OperState == "up" {
			a.Status = "Up"
		}
		if a.WoLUnknown {
			unknown = true
		}
		if a.Status == "Up" && a.WoLEnabled {
			out.Ready = true
		}
		out.Adapters = append(out.Adapters, a)
	}
	if unknown {
		out.Warning = wolWarningUnknown
	}
	return out
}

// wolAdvice is the one line `status` prints for an adapter whose magic
// packet wake is off: how to turn it on now. An unknown state gets none
// (the scan's warning says why). Making it permanent differs
// per distribution (ifupdown, NetworkManager, systemd-networkd), so the
// client never changes it itself (linux-agent.md §4.2).
func wolAdvice(a status.NetAdapter) string {
	switch {
	case a.WoLEnabled, a.WoLUnknown:
		return ""
	case !a.WoLCapable:
		return a.Name + ": the adapter does not report Wake-on-LAN by magic packet"
	}
	return a.Name + ": Wake-on-LAN is off; `sudo ethtool -s " + a.Name + " wol g` turns it on until the next boot (make it permanent in your network configuration)"
}

// wolWord is an adapter's WoL state in the status listing.
func wolWord(a status.NetAdapter) string {
	switch {
	case a.WoLUnknown:
		return "unknown"
	case a.WoLEnabled:
		return "on"
	}
	return "off"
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
