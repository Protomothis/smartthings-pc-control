#!/bin/sh
# Install or upgrade the SmartThings PC Control Linux client (tar.gz).
#
#   sudo ./install.sh [--user NAME | --root] [path/to/smartthings-pc-control]
#
# The binary defaults to the one next to this script (release tar.gz layout)
# and goes to /usr/local/bin. The service runs as root unless --user NAME
# (e.g. --user stpc) is given: that creates the system user, installs the
# polkit rule and a systemd drop-in with User=NAME, and needs polkit with
# JavaScript rules (polkit 0.106+). --root switches back. Without either
# option a re-run keeps the current mode.
#
# Safe to run again: an upgrade replaces the binary, unit, drop-in and polkit
# rule, keeps the config and state, and restarts the service. It also puts
# an app-menu entry (SmartThings PC Control: opens the local WebUI) and its
# icon under /usr/local/share, and the SSH login notice of a new release in
# /etc/update-motd.d where that folder exists.
set -eu

NAME=smartthings-pc-control
BIN=/usr/local/bin/$NAME
UNIT=/etc/systemd/system/$NAME.service
DROPIN_DIR=/etc/systemd/system/$NAME.service.d
DROPIN=$DROPIN_DIR/user.conf
RULES_DIR=/etc/polkit-1/rules.d
RULES=$RULES_DIR/50-$NAME.rules
CONF_DIR=/etc/$NAME
STATE_DIR=/var/lib/$NAME
# App-menu entry and icon. /usr/local/share, next to the binary in
# /usr/local/bin, is on the default XDG_DATA_DIRS; the .deb uses /usr/share.
APPS_DIR=/usr/local/share/applications
DESKTOP=$APPS_DIR/$NAME.desktop
ICON_DIR=/usr/local/share/icons/hicolor
ICONS="scalable/apps/$NAME.svg 48x48/apps/$NAME.png 128x128/apps/$NAME.png 256x256/apps/$NAME.png"
# SSH login notice of a new release (update-motd: Debian, Ubuntu); skipped
# where the folder does not exist.
MOTD_DIR=/etc/update-motd.d
MOTD=$MOTD_DIR/90-$NAME

HERE=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)

die() {
	echo "install.sh: $*" >&2
	exit 1
}
usage() {
	die "usage: $0 [--user NAME | --root] [path/to/$NAME]"
}

# polkitd that reads /etc/polkit-1/rules.d/*.rules (JavaScript, 0.106+).
# Debian 11 / Proxmox VE 7 ship 0.105, which only reads .pkla files.
polkit_js() {
	[ -x /usr/lib/polkit-1/polkitd ] || [ -x /usr/libexec/polkitd ] ||
		[ -x /usr/lib/policykit-1/polkitd ] || return 1
	command -v pkaction >/dev/null 2>&1 || return 1
	v=$(pkaction --version 2>/dev/null | awk '{ print $NF }')
	case $v in
	"" | 0.[0-9] | 0.[0-9].* | 0.[0-9][0-9] | 0.[0-9][0-9].* | 0.10[0-5] | 0.10[0-5].*) return 1 ;;
	esac
	return 0
}

want=keep
SRC_BIN=$HERE/$NAME
while [ "$#" -gt 0 ]; do
	case $1 in
	--user)
		[ "$#" -ge 2 ] || usage
		want=$2
		shift 2
		;;
	--user=*)
		want=${1#--user=}
		shift
		;;
	--root)
		want=root
		shift
		;;
	-*) usage ;;
	*)
		SRC_BIN=$1
		shift
		[ "$#" -eq 0 ] || usage
		;;
	esac
done

[ "$(id -u)" -eq 0 ] || die "run as root (sudo $0)"
command -v systemctl >/dev/null 2>&1 || die "systemd is required"
[ -f "$SRC_BIN" ] || die "binary not found: $SRC_BIN"
[ -f "$HERE/$NAME.service" ] || die "missing $HERE/$NAME.service"
if command -v dpkg-query >/dev/null 2>&1 &&
	dpkg-query -W -f='${Status}' "$NAME" 2>/dev/null | grep -q 'ok installed'; then
	die "$NAME is installed from the .deb package; upgrade it with the new .deb (apt install ./${NAME}_<version>_<arch>.deb) or remove it first (apt remove $NAME)"
fi

# Which user the service should run as.
current=root
if [ -f "$DROPIN" ]; then
	current=$(sed -n 's/^User=//p' "$DROPIN")
	[ -n "$current" ] || current=root
fi
[ "$want" = keep ] && want=$current
case $want in
root) ;;
"" | [!a-z_]* | *[!a-z0-9_-]*) die "invalid user name: $want" ;;
esac

if [ "$want" != root ]; then
	[ -f "$HERE/50-$NAME.rules" ] || die "missing $HERE/50-$NAME.rules"
	if ! polkit_js; then
		echo "install.sh: --user $want needs polkit with JavaScript rules (0.106+)," >&2
		echo "  which lets that user power the host off through logind." >&2
		echo "  This host has no polkitd or an older one (Proxmox VE 7: 0.105)." >&2
		echo "  Run without --user (as root, the default), or install polkitd" >&2
		echo "  first (Debian 12 / Proxmox VE 8: apt install polkitd)." >&2
		exit 1
	fi
	if ! getent passwd "$want" >/dev/null 2>&1; then
		nologin=/usr/sbin/nologin
		[ -x "$nologin" ] || nologin=/sbin/nologin
		[ -x "$nologin" ] || nologin=/bin/false
		useradd --system --user-group --home-dir "$STATE_DIR" --no-create-home \
			--shell "$nologin" --comment "SmartThings PC Control" "$want"
		echo "created system user $want"
	fi
	group=$(id -gn "$want")
else
	group=root
fi

# Binary: copy next to the target and rename, so a running service keeps
# its old file until the restart below.
install -d -m 0755 "$(dirname "$BIN")"
install -m 0755 -o root -g root "$SRC_BIN" "$BIN.new"
mv -f "$BIN.new" "$BIN"

sed "s|^ExecStart=[^ ]*|ExecStart=$BIN|" "$HERE/$NAME.service" >"$UNIT.new"
chmod 0644 "$UNIT.new"
mv -f "$UNIT.new" "$UNIT"

# App-menu entry ("smartthings-pc-control open" opens the local WebUI) and
# its icon: harmless on a server, so not tied to a desktop being there.
if [ -f "$HERE/$NAME.desktop" ]; then
	install -d -m 0755 "$APPS_DIR"
	sed "s|^Exec=[^ ]*|Exec=$BIN|" "$HERE/$NAME.desktop" >"$DESKTOP.new"
	chmod 0644 "$DESKTOP.new"
	mv -f "$DESKTOP.new" "$DESKTOP"
fi
for icon in $ICONS; do
	[ -f "$HERE/icons/hicolor/$icon" ] || continue
	install -d -m 0755 "$(dirname "$ICON_DIR/$icon")"
	install -m 0644 "$HERE/icons/hicolor/$icon" "$ICON_DIR/$icon"
done
# Menu and icon caches, where the tools are there (never required); an icon
# cache only where one is kept already, else it would hide later icons.
if command -v update-desktop-database >/dev/null 2>&1; then
	update-desktop-database -q "$APPS_DIR" || true
fi
if [ -f "$ICON_DIR/icon-theme.cache" ] && command -v gtk-update-icon-cache >/dev/null 2>&1; then
	gtk-update-icon-cache -q -t "$ICON_DIR" || true
fi
if [ -d "$MOTD_DIR" ] && [ -f "$HERE/motd/90-$NAME" ]; then
	install -m 0755 -o root -g root "$HERE/motd/90-$NAME" "$MOTD.new"
	mv -f "$MOTD.new" "$MOTD"
fi

if [ "$want" = root ]; then
	rm -f "$DROPIN" "$RULES"
	rmdir "$DROPIN_DIR" 2>/dev/null || true
	if [ "$current" != root ]; then
		echo "switched to running as root; user $current is kept (userdel $current removes it)"
	fi
else
	install -d -m 0755 "$DROPIN_DIR"
	{
		echo "# Written by install.sh --user $want; install.sh --root removes it."
		echo "[Service]"
		echo "User=$want"
		echo "Group=$group"
		echo "CapabilityBoundingSet="
		echo "RemoveIPC=yes"
	} >"$DROPIN.new"
	chmod 0644 "$DROPIN.new"
	mv -f "$DROPIN.new" "$DROPIN"

	install -d -m 0755 "$RULES_DIR"
	sed "s/\"stpc\"/\"$want\"/" "$HERE/50-$NAME.rules" >"$RULES.new"
	chmod 0644 "$RULES.new"
	mv -f "$RULES.new" "$RULES"
fi

# Config (secrets) and state: only the service's user may read them. Hand
# them over on every run, so switching modes leaves nothing unreadable.
install -d -m 0700 "$CONF_DIR" "$STATE_DIR"
chown -R "$want:$group" "$CONF_DIR" "$STATE_DIR"

systemctl daemon-reload
if systemctl is-active --quiet "$NAME"; then
	systemctl enable "$NAME"
	systemctl restart "$NAME"
	echo "upgraded and restarted $NAME (running as $want)"
else
	systemctl enable --now "$NAME"
	echo "installed and started $NAME (running as $want)"
fi
if [ ! -f "$CONF_DIR/config.json" ]; then
	echo "next: sudo $NAME setup"
fi
echo "WebUI: SmartThings PC Control in the app menu, or $NAME open (sign in with the secret)"
echo "logs: journalctl -u $NAME -f"
