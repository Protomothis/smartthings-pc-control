#!/bin/sh
# Build the .deb of the Linux client from a built binary.
#
#   packaging/linux/build-deb.sh <version> <amd64|arm64> <binary> [outdir]
#
# Writes <outdir>/smartthings-pc-control_<version>_<arch>.deb (outdir
# defaults to dist). Needs only dpkg-deb (dpkg 1.19+ for --root-owner-group),
# no debhelper. STAGE_ONLY=1 stops before dpkg-deb and lists the staged tree
# and control file instead, for machines without dpkg.
#
# Layout: /usr/bin/smartthings-pc-control, the systemd unit in
# /usr/lib/systemd/system (ExecStart= rewritten to /usr/bin), docs and the
# polkit rule (unused: the package runs the service as root) in
# /usr/share/doc/smartthings-pc-control, the app-menu entry in
# /usr/share/applications with its icon in /usr/share/icons/hicolor, and
# the SSH login update notice in /etc/update-motd.d. That script is the one
# conffile (dpkg keeps it on remove, deletes it on purge; it prints nothing
# once the binary is gone). config.json is not packaged:
# "smartthings-pc-control setup" writes it.
set -eu

NAME=smartthings-pc-control
MAINTAINER="Protomothis <protomothis@users.noreply.github.com>"
HOMEPAGE=https://github.com/Protomothis/smartthings-pc-control

die() {
	echo "build-deb.sh: $*" >&2
	exit 1
}

[ "$#" -ge 3 ] && [ "$#" -le 4 ] ||
	die "usage: $0 <version> <amd64|arm64> <binary> [outdir]"
version=${1#v}
arch=$2
bin=$3
out=${4:-dist}

case $arch in
amd64 | arm64) ;;
*) die "unsupported arch: $arch" ;;
esac
case $version in
[0-9]*) ;;
*) die "version must start with a digit: $version" ;;
esac
# 1.3.0-rc1 -> 1.3.0~rc1, so a prerelease sorts before the release.
debver=$(printf '%s' "$version" | sed 's/-/~/')
case $debver in
*[!A-Za-z0-9.+~]*) die "version has characters dpkg does not allow: $version" ;;
esac
[ -f "$bin" ] || die "binary not found: $bin"

HERE=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
REPO=$(CDPATH='' cd -- "$HERE/../.." && pwd)

umask 022
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
root=$stage/root
doc=$root/usr/share/doc/$NAME

mkdir -p "$root/DEBIAN" "$root/usr/bin" "$root/usr/lib/systemd/system" "$doc"
cp "$bin" "$root/usr/bin/$NAME"
chmod 0755 "$root/usr/bin/$NAME"
sed "s|^ExecStart=[^ ]*|ExecStart=/usr/bin/$NAME|" "$HERE/$NAME.service" \
	>"$root/usr/lib/systemd/system/$NAME.service"
cp "$HERE/README.md" "$doc/README.md"
cp "$HERE/50-$NAME.rules" "$doc/50-$NAME.rules.example"
cp "$REPO/LICENSE" "$doc/copyright"
chmod 0644 "$root/usr/lib/systemd/system/$NAME.service" "$doc"/*

# App-menu entry (runs "smartthings-pc-control open") and its icon. The
# desktop-file-utils and hicolor-icon-theme dpkg triggers refresh the menu
# and icon caches where those packages are installed.
mkdir -p "$root/usr/share/applications"
sed "s|^Exec=[^ ]*|Exec=/usr/bin/$NAME|" "$HERE/$NAME.desktop" \
	>"$root/usr/share/applications/$NAME.desktop"
chmod 0644 "$root/usr/share/applications/$NAME.desktop"
sh "$HERE/stage-icons.sh" "$REPO" "$root/usr/share/icons/hicolor"

# SSH login update notice, run by update-motd (pam_motd) where installed.
mkdir -p "$root/etc/update-motd.d"
cp "$HERE/motd/90-$NAME" "$root/etc/update-motd.d/90-$NAME"
chmod 0755 "$root/etc/update-motd.d/90-$NAME"
echo "/etc/update-motd.d/90-$NAME" >"$root/DEBIAN/conffiles"
chmod 0644 "$root/DEBIAN/conffiles"

for s in postinst prerm postrm; do
	cp "$HERE/debian/$s" "$root/DEBIAN/$s"
	chmod 0755 "$root/DEBIAN/$s"
done

size=$(du -sk --exclude=DEBIAN "$root" | cut -f1)
cat >"$root/DEBIAN/control" <<EOF
Package: $NAME
Version: $debver
Architecture: $arch
Maintainer: $MAINTAINER
Installed-Size: $size
Depends: systemd
Section: admin
Priority: optional
Homepage: $HOMEPAGE
Description: SmartThings PC Control, headless Linux client
 Lets a SmartThings hub (through the SmartThings PC Control Edge driver)
 and a Telegram bot power this server off, restart, suspend or wake it,
 with grace periods and schedules. Runs as a systemd service; set it up
 with "sudo smartthings-pc-control setup".
EOF
chmod 0644 "$root/DEBIAN/control"

if [ "${STAGE_ONLY:-}" = 1 ]; then
	(cd "$root" && find . | sort)
	cat "$root/DEBIAN/control"
	exit 0
fi

command -v dpkg-deb >/dev/null 2>&1 || die "dpkg-deb not found (STAGE_ONLY=1 stages without it)"
mkdir -p "$out"
out=$(CDPATH= cd -- "$out" && pwd)
deb=$out/${NAME}_${version}_${arch}.deb
dpkg-deb --root-owner-group -Zxz --build "$root" "$deb"
echo "$deb"
