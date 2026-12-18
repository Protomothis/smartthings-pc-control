# Linux client packaging

Files for the headless Linux client (home servers, Proxmox VE hosts; design:
[`docs/design/linux-agent.md`](https://github.com/Protomothis/smartthings-pc-control/blob/main/docs/design/linux-agent.md)).
The release ships them as `smartthings-pc-control_<version>_linux_<arch>.tar.gz`
and as `smartthings-pc-control_<version>_<arch>.deb` (amd64, arm64), plus
version-less copies (`smartthings-pc-control_linux_<arch>.tar.gz` / `.deb`,
so `releases/latest/download/<name>` is always the newest) and `SHA256SUMS`
covering all of them.

| File | Installed to | Purpose |
|---|---|---|
| `smartthings-pc-control` | `/usr/local/bin/` (tar.gz), `/usr/bin/` (.deb) | the client |
| `smartthings-pc-control.service` | `/etc/systemd/system/` (tar.gz), `/usr/lib/systemd/system/` (.deb) | systemd unit (`Type=notify`, root, hardened) |
| `50-smartthings-pc-control.rules` | `/etc/polkit-1/rules.d/`, only with `--user` | lets that user power off, reboot, suspend and hibernate via logind, and lock the sessions on a desktop |
| `install.sh` / `uninstall.sh` | — | tar.gz install or upgrade / remove (`--purge` also removes config, state and the `--user` account) |
| `get.sh` | — | one-line installer: newest non-prerelease (or `--version`), SHA-256 checked against `SHA256SUMS`, .deb via apt-get on Debian-family, else tar.gz + `install.sh`; `--user` forces the tar.gz |
| `smartthings-pc-control.desktop`, icons (`stage-icons.sh` from `assets/logo/`) | `/usr/local/share/applications/`, `/usr/local/share/icons/hicolor/` (tar.gz), `/usr/share/…` (.deb) | app-menu entry "SmartThings PC Control": runs `smartthings-pc-control open`, which opens the local WebUI |
| `build-tar.sh` / `build-deb.sh`, `debian/` | — | build the release files (`release.yml`); `debian/` holds the .deb maintainer scripts |

```sh
# one line (re-run to upgrade; add "sh -s -- --user stpc" or "--version v1.3.0")
curl -fsSL https://raw.githubusercontent.com/Protomothis/smartthings-pc-control/main/packaging/linux/get.sh | sudo sh

# tar.gz
sudo ./install.sh                 # binary next to the script, or: sudo ./install.sh ./smartthings-pc-control
sudo ./install.sh --user stpc     # run as a dedicated user instead of root (needs polkit 0.106+)
sudo ./install.sh --root          # back to root
sudo ./uninstall.sh [--purge]

# .deb
sudo apt install ./smartthings-pc-control_<version>_<arch>.deb
sudo apt remove smartthings-pc-control     # apt purge also removes config and state

sudo smartthings-pc-control setup          # secret, WebUI remote access, Telegram
sudo smartthings-pc-control update         # upgrade, signature-checked (update-linux.json); --check, --pre/--stable, --version, --force
sudo smartthings-pc-control update --channel pre   # save the update channel (pre or stable), then check
# a newer release also shows at SSH login (/etc/update-motd.d/90-smartthings-pc-control, where update-motd exists)
```

- **Root by default.** Power goes through logind; the unit keeps only
  `CAP_SYS_BOOT`, which logind accepts without polkit (many Proxmox VE hosts
  have no polkitd, and PVE 7's polkit 0.105 cannot read JavaScript rules),
  and `CAP_NET_ADMIN`, without which the kernel does not let ethtool read
  the Wake-on-LAN setting.
  `--user NAME` (tar.gz only) creates the system user, installs the polkit
  rule and the drop-in `/etc/systemd/system/smartthings-pc-control.service.d/user.conf`
  (`User=`, `Group=`, no capabilities); it refuses to run without polkit
  0.106+. A re-run without `--user`/`--root` keeps the current mode.
- **Desktops.** With a local graphical session (x11/wayland, on a seat) the
  client also locks (`loginctl lock-sessions`) and keeps the machine awake
  (a `systemd-inhibit --what=idle` child). Lock depends on polkit: logind
  asks it unless the caller has `CAP_SYS_ADMIN`, which the unit does not
  keep. polkit always allows root, and desktops ship polkitd; with `--user`
  the rule above allows it. Keep-awake needs no extra right.
- Config: `/etc/smartthings-pc-control/config.json`, state:
  `/var/lib/smartthings-pc-control/` (both 0700, owned by the service user).
- **WebUI.** Once a secret is set the WebUI listens on
  `http://127.0.0.1:<port+1>` (5002 by default; sign in with the secret);
  `setup --remote-webui` opens it to the LAN as well, and `setup --telemetry on`
  adds CPU/memory/GPU usage and power to the status (off by default). `smartthings-pc-control
  open` (the app-menu entry) reads the address from
  `/run/smartthings-pc-control/webui-url`, which the service writes without
  any secret, and hands it to `xdg-open`.
- Ports: **5001/tcp** (hub API), **1900/udp** (SSDP discovery, multicast
  239.255.255.250) and, with remote access, the WebUI port. The installers
  do not touch the firewall; open these to the LAN if one is active (e.g.
  the Proxmox firewall).
- Logs: `journalctl -u smartthings-pc-control -f` (add `-b` for this boot).
- Do not mix the two: `install.sh` refuses when the .deb is installed, and the
  .deb warns when a tar.gz unit in `/etc/systemd/system` would override it.
- Wake-on-LAN: the client reports whether the physical NIC has magic packet
  (`g`) enabled (`ethtool <nic>`; on Proxmox the NIC behind `vmbr0`). Many
  drivers reset it at boot, and how to make `ethtool -s <nic> wol g` stick
  is distro-specific (ifupdown `post-up`, a systemd .link file with
  `WakeOnLan=magic`, NetworkManager, …), so the installers do not change it.
  Reading it needs `CAP_NET_ADMIN`: under `--user` (no capabilities) the
  state shows as unknown, never as off.

Building locally (Linux; `build-deb.sh` needs `dpkg-deb`, or `STAGE_ONLY=1`
to only list the staged tree):

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags "-s -w -X main.Version=v1.3.0" -o smartthings-pc-control ./cmd/linux
sh packaging/linux/build-tar.sh 1.3.0 amd64 ./smartthings-pc-control dist
sh packaging/linux/build-deb.sh 1.3.0 amd64 ./smartthings-pc-control dist
```
