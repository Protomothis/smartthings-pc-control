#!/bin/sh
# Copy the app icon into a hicolor icon tree, for build-deb.sh and
# build-tar.sh alike.
#
#   packaging/linux/stage-icons.sh <repo> <dest/hicolor>
#
# Writes scalable/apps/smartthings-pc-control.svg (assets/logo/logo.svg)
# and {48x48,128x128,256x256}/apps/smartthings-pc-control.png (the
# rendered assets/logo/png ones), all 0644.
set -eu

NAME=smartthings-pc-control

[ "$#" -eq 2 ] || {
	echo "usage: $0 <repo> <dest/hicolor>" >&2
	exit 1
}
repo=$1
dest=$2

mkdir -p "$dest/scalable/apps"
cp "$repo/assets/logo/logo.svg" "$dest/scalable/apps/$NAME.svg"
chmod 0644 "$dest/scalable/apps/$NAME.svg"
for size in 48 128 256; do
	mkdir -p "$dest/${size}x$size/apps"
	cp "$repo/assets/logo/png/logo-$size.png" "$dest/${size}x$size/apps/$NAME.png"
	chmod 0644 "$dest/${size}x$size/apps/$NAME.png"
done
