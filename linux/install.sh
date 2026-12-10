#!/usr/bin/env bash
# Installs per-user files only. Does not start the listener or change firewall/polkit.
set -euo pipefail
if [[ $EUID -eq 0 ]]; then
  echo '일반 사용자로 실행해 주세요. sudo는 사용하지 않습니다.' >&2
  exit 1
fi
src=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
app="${XDG_DATA_HOME:-$HOME/.local/share}/smartthings-pc-control"
units="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user"
config="${XDG_CONFIG_HOME:-$HOME/.config}/smartthings-pc-control/config.json"
mkdir -p "$app" "$units"
install -m 644 "$src/telemetry.py" "$app/telemetry.py"
install -m 755 "$src/pccontrol.py" "$app/pccontrol.py"
install -m 755 "$src/desktop.py" "$app/desktop.py"
if [[ ! -e "$config" ]]; then
  python3 "$app/pccontrol.py" --config "$config" init
fi
# Escape systemd quoted argument syntax, including specifiers.
python3 - "$app" "$config" "$units" <<'PY'
import pathlib, sys
app, config, units = sys.argv[1:]
def quote(s):
    return '"' + s.replace('\\', '\\\\').replace('"', '\\"').replace('%', '%%') + '"'
unit = f'''[Unit]
Description=SmartThings PC Control for Linux
After=graphical-session-pre.target
PartOf=graphical-session.target

[Service]
Type=simple
ExecStart=/usr/bin/python3 {quote(app+'/pccontrol.py')} --config {quote(config)} run
Restart=on-failure
RestartSec=5
UMask=0077
NoNewPrivileges=yes

[Install]
WantedBy=graphical-session.target
'''
pathlib.Path(units, 'smartthings-pc-control.service').write_text(unit)
applications = pathlib.Path(app).parent / 'applications'
applications.mkdir(parents=True, exist_ok=True)
# Desktop Entry escaping has two stages (string then Exec).
executable = app+'/desktop.py'
escaped = executable.replace('\\', '\\\\\\\\').replace('"', '\\\\"').replace('`', '\\\\`').replace('$', '\\\\$').replace('%', '%%')
(applications/'smartthings-pc-control.desktop').write_text(
    '[Desktop Entry]\nType=Application\nName=SmartThings PC Control\n'
    + 'Comment=Linux PC power and schedule controls\n'
    + 'Exec=/usr/bin/python3 "'+escaped+'"\n'
    + 'Icon=computer\nTerminal=false\nCategories=Utility;\n')
PY
systemctl --user daemon-reload
printf '%s\n' '설치되었습니다. 아직 서비스는 시작하지 않았습니다.' \
  "설정: $config" \
  '시작: systemctl --user enable --now smartthings-pc-control.service' \
  '중지: systemctl --user disable --now smartthings-pc-control.service'
