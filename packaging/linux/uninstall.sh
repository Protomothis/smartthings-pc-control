#!/bin/sh
# Remove the SmartThings PC Control Linux client.
#
#   sudo ./uninstall.sh            keep config, state and the stpc user
#   sudo ./uninstall.sh --purge    remove those as well
#
# Safe to run again; parts that are already gone are skipped.
set -eu

NAME=smartthings-pc-control
SVC_USER=stpc
BIN=/usr/bin/$NAME
UNIT=/etc/systemd/system/$NAME.service
RULES=/etc/polkit-1/rules.d/50-$NAME.rules
CONF_DIR=/etc/$NAME
STATE_DIR=/var/lib/$NAME

die() {
	echo "uninstall.sh: $*" >&2
	exit 1
}

purge=0
case "${1:-}" in
"") ;;
--purge) purge=1 ;;
*) die "usage: $0 [--purge]" ;;
esac
[ "$#" -le 1 ] || die "usage: $0 [--purge]"
[ "$(id -u)" -eq 0 ] || die "run as root (sudo $0)"

if [ -f "$UNIT" ]; then
	systemctl disable --now "$NAME" || true
fi
rm -f "$UNIT" "$RULES" "$BIN" "$BIN.new"
if command -v systemctl >/dev/null 2>&1; then
	systemctl daemon-reload
	systemctl reset-failed "$NAME" >/dev/null 2>&1 || true
fi

if [ "$purge" -eq 1 ]; then
	rm -rf "$CONF_DIR" "$STATE_DIR"
	if getent passwd "$SVC_USER" >/dev/null 2>&1; then
		userdel "$SVC_USER"
	fi
	echo "removed $NAME, its config, state and user $SVC_USER"
else
	echo "removed $NAME; kept $CONF_DIR, $STATE_DIR and user $SVC_USER (--purge removes them)"
fi
