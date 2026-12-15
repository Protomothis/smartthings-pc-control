#!/bin/sh
# Remove the SmartThings PC Control Linux client installed by install.sh.
#
#   sudo ./uninstall.sh            keep config, state and the --user account
#   sudo ./uninstall.sh --purge    remove those as well
#
# A .deb install is removed with apt (apt remove / apt purge) instead.
# Safe to run again; parts that are already gone are skipped.
set -eu

NAME=smartthings-pc-control
BIN=/usr/local/bin/$NAME
UNIT=/etc/systemd/system/$NAME.service
DROPIN_DIR=/etc/systemd/system/$NAME.service.d
DROPIN=$DROPIN_DIR/user.conf
RULES=/etc/polkit-1/rules.d/50-$NAME.rules
CONF_DIR=/etc/$NAME
STATE_DIR=/var/lib/$NAME
APPS_DIR=/usr/local/share/applications
DESKTOP=$APPS_DIR/$NAME.desktop
ICON_DIR=/usr/local/share/icons/hicolor
ICONS="scalable/apps/$NAME.svg 48x48/apps/$NAME.png 128x128/apps/$NAME.png 256x256/apps/$NAME.png"
MOTD=/etc/update-motd.d/90-$NAME
GECOS="SmartThings PC Control"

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
if command -v dpkg-query >/dev/null 2>&1 &&
	dpkg-query -W -f='${Status}' "$NAME" 2>/dev/null | grep -q 'ok installed'; then
	die "$NAME is installed from the .deb package; use apt remove $NAME (apt purge also removes the config)"
fi

# The --user account, if any: named in the drop-in, or the default "stpc"
# left behind by install.sh --root (recognised by its comment).
svc_user=
if [ -f "$DROPIN" ]; then
	svc_user=$(sed -n 's/^User=//p' "$DROPIN")
fi
if [ -z "$svc_user" ] &&
	[ "$(getent passwd stpc 2>/dev/null | cut -d: -f5)" = "$GECOS" ]; then
	svc_user=stpc
fi

# The Proxmox extension (#186): a token made by `proxmox enable` lives in
# Proxmox VE, not here. Only its own CLI deletes it, and the binary is
# about to go: say so (nothing is changed on the PVE side).
if [ -f "$CONF_DIR/proxmox.json" ] &&
	grep -Eq '"managed":[[:space:]]*true' "$CONF_DIR/proxmox.json"; then
	echo "note: the Proxmox VE user stpc@pve and this node's API token stay in PVE." >&2
	echo "      To delete them, stop now (Ctrl+C) and run: sudo $NAME proxmox remove --yes" >&2
	echo "      or later in the PVE UI: Datacenter > Permissions > API Tokens / Users." >&2
	sleep 5
fi

if [ -f "$UNIT" ] && command -v systemctl >/dev/null 2>&1; then
	systemctl disable --now "$NAME" || true
fi
rm -f "$UNIT" "$DROPIN" "$RULES" "$BIN" "$BIN.new"
rmdir "$DROPIN_DIR" 2>/dev/null || true
rm -f "$DESKTOP" "$DESKTOP.new" "$MOTD" "$MOTD.new"
for icon in $ICONS; do
	rm -f "$ICON_DIR/$icon"
done
if command -v update-desktop-database >/dev/null 2>&1 && [ -d "$APPS_DIR" ]; then
	update-desktop-database -q "$APPS_DIR" || true
fi
if [ -f "$ICON_DIR/icon-theme.cache" ] && command -v gtk-update-icon-cache >/dev/null 2>&1; then
	gtk-update-icon-cache -q -t "$ICON_DIR" || true
fi
if command -v systemctl >/dev/null 2>&1; then
	systemctl daemon-reload
	systemctl reset-failed "$NAME" >/dev/null 2>&1 || true
fi

if [ "$purge" -eq 1 ]; then
	rm -rf "$CONF_DIR" "$STATE_DIR"
	if [ -n "$svc_user" ] && getent passwd "$svc_user" >/dev/null 2>&1; then
		userdel "$svc_user"
		echo "removed $NAME, its config, state and user $svc_user"
	else
		echo "removed $NAME, its config and state"
	fi
else
	kept="$CONF_DIR, $STATE_DIR"
	[ -z "$svc_user" ] || kept="$kept and user $svc_user"
	echo "removed $NAME; kept $kept (--purge removes them)"
fi
