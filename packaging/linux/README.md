# Linux client packaging

Files for the headless Linux client (Proxmox VE hosts, home servers; design:
[`docs/design/linux-agent.md`](../../docs/design/linux-agent.md)).

| File | Installed to | Purpose |
|---|---|---|
| `smartthings-pc-control.service` | `/etc/systemd/system/` | systemd unit (`Type=notify`, user `stpc`, hardened) |
| `50-smartthings-pc-control.rules` | `/etc/polkit-1/rules.d/` | lets `stpc` power off, reboot, suspend and hibernate via logind |
| `install.sh` / `uninstall.sh` | — | install or upgrade / remove (`--purge` also removes config, state and the user) |

```sh
sudo ./install.sh            # binary next to the script, or: sudo ./install.sh ./smartthings-pc-control
sudo ./uninstall.sh [--purge]
```

Requirements: systemd and polkit with JavaScript rules (polkit 0.106+, e.g.
Debian 12 / Proxmox VE 8; `apt install polkitd` if it is missing).

- Config: `/etc/smartthings-pc-control/config.json`, state:
  `/var/lib/smartthings-pc-control/` (both 0700, owned by `stpc`).
- Ports: **5001/tcp** (hub API, WebUI) and **1900/udp** (SSDP discovery,
  multicast 239.255.255.250). The installer does not touch the firewall;
  open these to the LAN if one is active (e.g. the Proxmox firewall).
- Logs: `journalctl -u smartthings-pc-control -f` (add `-b` for this boot).
- Wake-on-LAN: the client reports whether the physical NIC has magic packet
  (`g`) enabled (`ethtool <nic>`; on Proxmox the NIC behind `vmbr0`). Many
  drivers reset it at boot, and how to make `ethtool -s <nic> wol g` stick
  is distro-specific (ifupdown `post-up`, a systemd .link file with
  `WakeOnLan=magic`, NetworkManager, …), so the installer does not change it.
