#!/bin/sh
# Build the tar.gz of the Linux client from a built binary.
#
#   packaging/linux/build-tar.sh <version> <amd64|arm64> <binary> [outdir]
#
# Writes <outdir>/smartthings-pc-control_<version>_linux_<arch>.tar.gz
# (outdir defaults to dist) with one folder of the same name holding the
# binary, systemd unit, polkit rule, app-menu entry and icons, the login
# update notice (motd/), install.sh,
# uninstall.sh, README.md and LICENSE: unpack, cd into it, sudo ./install.sh.
set -eu

NAME=smartthings-pc-control

die() {
	echo "build-tar.sh: $*" >&2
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
[ -f "$bin" ] || die "binary not found: $bin"

HERE=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
REPO=$(CDPATH='' cd -- "$HERE/../.." && pwd)

umask 022
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
dir=${NAME}_${version}_linux_${arch}
mkdir -p "$stage/$dir"

cp "$bin" "$stage/$dir/$NAME"
cp "$HERE/install.sh" "$HERE/uninstall.sh" "$stage/$dir/"
chmod 0755 "$stage/$dir/$NAME" "$stage/$dir/install.sh" "$stage/$dir/uninstall.sh"
cp "$HERE/$NAME.service" "$HERE/50-$NAME.rules" "$HERE/README.md" "$REPO/LICENSE" "$stage/$dir/"
chmod 0644 "$stage/$dir/$NAME.service" "$stage/$dir/50-$NAME.rules" \
	"$stage/$dir/README.md" "$stage/$dir/LICENSE"

# App-menu entry and its icon (hicolor tree, as install.sh copies it).
cp "$HERE/$NAME.desktop" "$stage/$dir/"
chmod 0644 "$stage/$dir/$NAME.desktop"
sh "$HERE/stage-icons.sh" "$REPO" "$stage/$dir/icons/hicolor"

# SSH login update notice (install.sh puts it in /etc/update-motd.d).
mkdir -p "$stage/$dir/motd"
cp "$HERE/motd/90-$NAME" "$stage/$dir/motd/"
chmod 0755 "$stage/$dir/motd/90-$NAME"

mkdir -p "$out"
out=$(CDPATH= cd -- "$out" && pwd)
tgz=$out/$dir.tar.gz
tar -C "$stage" --owner=0 --group=0 --numeric-owner -czf "$tgz" "$dir"
echo "$tgz"
