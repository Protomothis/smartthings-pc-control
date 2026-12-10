#!/bin/sh
# Install or upgrade the SmartThings PC Control Linux client.
#
#   sudo ./install.sh [path/to/smartthings-pc-control]
#
# The binary defaults to the one next to this script (release tar.gz layout).
# Safe to run again: an upgrade replaces the binary, unit and polkit rule,
# keeps the config and state, and restarts the service.
set -eu

NAME=smartthings-pc-control
SVC_USER=stpc
BIN=/usr/bin/$NAME
UNIT=/etc/systemd/system/$NAME.service
RULES_DIR=/etc/polkit-1/rules.d
RULES=$RULES_DIR/50-$NAME.rules
CONF_DIR=/etc/$NAME
STATE_DIR=/var/lib/$NAME

HERE=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
SRC_BIN=${1:-$HERE/$NAME}

die() {
	echo "install.sh: $*" >&2
	exit 1
}

[ "$(id -u)" -eq 0 ] || die "run as root (sudo $0)"
command -v systemctl >/dev/null 2>&1 || die "systemd is required"
[ -f "$SRC_BIN" ] || die "binary not found: $SRC_BIN"
[ -f "$HERE/$NAME.service" ] || die "missing $HERE/$NAME.service"
[ -f "$HERE/50-$NAME.rules" ] || die "missing $HERE/50-$NAME.rules"

# Dedicated system user without a login shell.
if ! getent passwd "$SVC_USER" >/dev/null 2>&1; then
	nologin=/usr/sbin/nologin
	[ -x "$nologin" ] || nologin=/sbin/nologin
	[ -x "$nologin" ] || nologin=/bin/false
	useradd --system --user-group --home-dir "$STATE_DIR" --no-create-home \
		--shell "$nologin" --comment "SmartThings PC Control" "$SVC_USER"
	echo "created system user $SVC_USER"
fi

# Binary: copy next to the target and rename, so a running service keeps
# its old file until the restart below.
install -m 0755 -o root -g root "$SRC_BIN" "$BIN.new"
mv -f "$BIN.new" "$BIN"

install -m 0644 -o root -g root "$HERE/$NAME.service" "$UNIT"
install -d -m 0755 "$RULES_DIR"
install -m 0644 -o root -g root "$HERE/50-$NAME.rules" "$RULES"

# Config (secrets) and state: only the service user may read them.
install -d -m 0700 -o "$SVC_USER" -g "$SVC_USER" "$CONF_DIR" "$STATE_DIR"

if ! command -v pkcheck >/dev/null 2>&1 &&
	[ ! -x /usr/lib/polkit-1/polkitd ] && [ ! -x /usr/libexec/polkitd ]; then
	echo "warning: polkit is not installed; power commands will be refused." >&2
	echo "         Debian/Proxmox: apt install polkitd" >&2
fi

systemctl daemon-reload
if systemctl is-active --quiet "$NAME"; then
	systemctl enable "$NAME"
	systemctl restart "$NAME"
	echo "upgraded and restarted $NAME"
else
	systemctl enable --now "$NAME"
	echo "installed and started $NAME"
fi
echo "logs: journalctl -u $NAME -f"
