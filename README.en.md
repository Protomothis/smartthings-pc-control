<div align="center">

<img src="assets/logo/png/logo-128.png" alt="" width="96">

# SmartThings PC Control

**Turn your Windows PC and Linux server on, off and down from SmartThings and Telegram.**

Shut the PC down from bed, schedule a shutdown while you're out, wake it every morning with a routine.<br>
One exe to install, and it is ready even before anyone signs in.

[![Release](https://img.shields.io/github/v/release/Protomothis/smartthings-pc-control?style=flat-square&color=3182f6)](https://github.com/Protomothis/smartthings-pc-control/releases/latest)
[![Windows 10 · 11](https://img.shields.io/badge/Windows-10%20·%2011-0078D6?style=flat-square&logo=windows)](#install)
[![MIT](https://img.shields.io/github/license/Protomothis/smartthings-pc-control?style=flat-square)](LICENSE)
[![Sponsor](https://img.shields.io/github/sponsors/Protomothis?style=flat-square&logo=githubsponsors&label=Sponsor&color=EA4AAA)](https://github.com/sponsors/Protomothis)

[**⬇ Download**](https://github.com/Protomothis/smartthings-pc-control/releases/latest) · [Install](#install) · [Wiki](https://github.com/Protomothis/smartthings-pc-control/wiki/Home-EN) · [한국어](README.md)

<br>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/readme/en/home-wide-dark.png">
  <img src="docs/readme/en/home-wide.png" alt="The app&#39;s home screen: quick actions, media, schedule, presets, connections and settings" width="100%">
</picture>

</div>

<br>

## What it does

| Feature | What it does |
|---|---|
| ⚡ **Power** | Shutdown, restart, sleep, hibernate, lock, screen off/on. A remote shutdown waits out a grace period (5 min by default) you can cancel from anywhere. |
| 📡 **Real power state** | The SmartThings app shows on, asleep, hibernating, off, waking and shutdown pending as they are. |
| ⏰ **Wake and schedule** | Turning the switch on wakes the PC with Wake-on-LAN. Schedule a command up to 7 days ahead in the app (3 days from the SmartThings app); it survives a reboot, and you can cancel it any time. |
| ☀️ **Keep awake** | Hold off idle sleep for a while. Shutdown and sleep you ask for still happen. |
| 🔊 **Volume and media** | Volume, mute, play/pause, next and previous. Sharing what is playing is opt-in. |
| 💬 **PC notifications** | A SmartThings routine or Telegram `/say` puts a line of text on the PC's screen. |
| 🚀 **Presets** | Up to ten programs, URLs or scripts registered in the app, run remotely by slot number. |
| 👀 **Running-app detection** | Use whether a watched program (up to five) is running as a routine condition. Opt-in. |
| 🔋 **Laptop battery** | Level and charging state in SmartThings, Telegram and the app. |
| ✈️ **Telegram** | Get notifications from a bot and control the PC with `/status`, `/shutdown 30` and more. No open ports. |
| 🔒 **Signed auto-update** | Installs only signed releases and rolls back if an update fails. Choose releases only or prereleases (rc) too. |
| 🖥️ **Linux server** | Power off, restart, schedule, wake and watch a Proxmox host, home server or NAS too (from v1.3.0, beta). |

> [!NOTE]
> Volume, media, notifications and presets run in the tray app of the signed-in user. If the tray is not running, the service starts it again.

<br>

## A look around

Everything you use often is on one home screen; the rest is a tap away behind each card. Widen the window and the cards spread into two or three columns. The app follows the Windows dark mode.

<table>
  <tr>
    <td width="50%" valign="top"><img src="docs/readme/en/smartthings.png" alt="SmartThings page: hub connection and this PC&#39;s ID"><br><sub><b>SmartThings</b> · hub connection and this PC&#39;s ID</sub></td>
    <td width="50%" valign="top"><img src="docs/readme/en/telegram.png" alt="Telegram page: bot token and chat ID"><br><sub><b>Telegram</b> · bot and chat ID</sub></td>
  </tr>
  <tr>
    <td valign="top"><img src="docs/readme/en/presets.png" alt="Presets"><br><sub><b>Presets</b> · programs, URLs and scripts to run remotely</sub></td>
    <td valign="top"><img src="docs/readme/en/sharing.png" alt="Sharing page"><br><sub><b>Sharing</b> · what goes to SmartThings</sub></td>
  </tr>
</table>

<br>

## How it works

<p align="center"><img src="docs/readme/en/how-it-works.svg" alt="SmartThings app → the Edge driver on the hub → the PC Control service on the same LAN → the tray app. A Telegram bot passes commands to the service over the internet" width="100%"></p>

- The **service** runs whenever Windows is on, even before sign-in, and handles power commands, schedules and state.
- The **tray app** runs volume, media, notifications and presets on the signed-in user's desktop.
- The dedicated **Edge driver** talks to the PC from inside the hub, without going through the cloud.

<br>

## Install

### Windows PC

1. Download the installer `SmartThingsPCControl-Setup-<version>.exe` from [Releases](https://github.com/Protomothis/smartthings-pc-control/releases/latest) and run it (approve UAC). A single exe without the installer works too.
2. On the app's home screen open **Settings → Service Settings**, set a **Secret** and press [Save].

> [!WARNING]
> Releases aren't code-signed yet, so SmartScreen may warn. Click **More info → Run anyway** to install.

### Linux server (from v1.3.0, beta)

```sh
curl -fsSL https://raw.githubusercontent.com/Protomothis/smartthings-pc-control/main/packaging/linux/get.sh | sudo sh
sudo smartthings-pc-control setup     # set the secret
```

On headless servers (amd64, arm64, systemd): power off, restart, schedules, WoL, status, Telegram and a WebUI. `.deb` and tar.gz installs are available too.

### Connect to SmartThings

1. Open the [channel invite](https://bestow-regional.api.smartthings.com/invite/Kr2zNWYgpp2A), press **[Enroll]** and pick your hub, then **[Install]** the **SmartThings PC Control** driver.
2. With the PC on, open the SmartThings app → **[+] → Add device → Scan nearby**.
3. Enter the same **secret** in the new device's settings. The hub and the PC must be on the **same subnet**.

Install, update, uninstall and troubleshooting in detail: [**Install on Windows**](https://github.com/Protomothis/smartthings-pc-control/wiki/Windows-Install-EN) and [**Install on Linux**](https://github.com/Protomothis/smartthings-pc-control/wiki/Linux-Install-EN) in the wiki. For Telegram see [Telegram](https://github.com/Protomothis/smartthings-pc-control/wiki/Telegram-EN).

If something goes wrong, see [Troubleshooting and FAQ](https://github.com/Protomothis/smartthings-pc-control/wiki/Troubleshooting-and-FAQ-EN) (Defender false positive, discovery, WoL, log locations), or tell us with **Settings → Report a problem** on the app's home screen.

<br>

## Security

- The driver sends the secret in the `X-PC-Secret` header. **With no secret, anyone on your LAN can control the PC**, so always set one.
- The local API listens on `127.0.0.1` only; the browser WebUI opens to the LAN only with a secret and remote access turned on.
- The config file with the secret is readable by administrators (root) only. Auto-update installs only after checking the signature and SHA-256. Details: [Security](https://github.com/Protomothis/smartthings-pc-control/wiki/Security-EN) in the wiki.

<br>

## Privacy

PC Control sends data only where you point it, and collects no usage statistics or analytics (the usage card, when you turn it on, goes only to the hub on your LAN). These are all of its outbound connections.

| Connection | When | What is sent | How to turn it off |
|---|---|---|---|
| SmartThings hub (same LAN) | Once you connect a hub | PC state and events, command replies | Nothing without a hub |
| Telegram (`api.telegram.org`) | Once you enter a bot token | Notifications and command replies | Turn it off in **Connections → Telegram** |
| GitHub (`api.github.com`, `github.com`) | Update checks (at startup and once a day) and downloading an update | A request for the release list only, with no install details or identifiers | **Update → Check for updates on startup** in the app. The service's new-version notice can't be turned off yet |
| `api.ipify.org` | When the service starts and when you view the WoL status | A request for the public IP only; the result is used only in the start notification and the WoL screen | Can't be turned off yet |

A **Report a problem** report leaves the PC only when you post it to a GitHub issue or save it as a zip yourself, with personal details masked.

<br>

## Docs and development

- [Wiki](https://github.com/Protomothis/smartthings-pc-control/wiki/Home-EN): [Install on Windows](https://github.com/Protomothis/smartthings-pc-control/wiki/Windows-Install-EN) · [Install on Linux](https://github.com/Protomothis/smartthings-pc-control/wiki/Linux-Install-EN) · [SmartThings Edge Driver](https://github.com/Protomothis/smartthings-pc-control/wiki/SmartThings-Edge-Driver-EN) · [CLI and API Reference](https://github.com/Protomothis/smartthings-pc-control/wiki/CLI-and-API-Reference-EN)
- Changes: [CHANGELOG](CHANGELOG.md) · [driver CHANGELOG](edge/CHANGELOG.md)
- Development: [CONTRIBUTING.md](CONTRIBUTING.md) · driver [`edge/README.md`](edge/README.md) · design [`docs/design/`](docs/design/)
- Built with Go and [Gio](https://gioui.org). Runs on Windows 10 and 11 and on systemd Linux (amd64, arm64).

<br>

## Sponsor

This project is free, and every feature will stay free. If it helps you, a ⭐ **star** or [GitHub Sponsors](https://github.com/sponsors/Protomothis) keeps it going: sponsorship pays for real-device testing such as Android phones and SmartThings hubs. Bug reports and wiki fixes help just as much.

<br>

<div align="center">
<sub><a href="LICENSE">MIT License</a> · SmartThings is a trademark of Samsung Electronics. This is a personal project, not affiliated with Samsung.</sub>
</div>
