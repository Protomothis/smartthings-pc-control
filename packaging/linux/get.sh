#!/bin/sh
# One-line installer for the SmartThings PC Control Linux client.
#
#   curl -fsSL https://raw.githubusercontent.com/Protomothis/smartthings-pc-control/main/packaging/linux/get.sh | sudo sh
#   ... | sudo sh -s -- --version v1.3.0      a given release (or STPC_VERSION=v1.3.0)
#   ... | sudo sh -s -- --user stpc           run as a dedicated user (tar.gz install)
#
# Downloads the newest release (never a prerelease) from github.com, checks
# it against the release's SHA256SUMS and installs it: the .deb with apt-get
# on Debian-family systems, otherwise the tar.gz with its install.sh. Running
# it again upgrades in place. Everything sits in main(), called on the last
# line, so a download cut short cannot run half a script.
set -eu

REPO=Protomothis/smartthings-pc-control
NAME=smartthings-pc-control

die() {
	echo "get.sh: $*" >&2
	exit 1
}

fetch() { # url dest
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --proto '=https' --tlsv1.2 -o "$2" "$1"
	elif command -v wget >/dev/null 2>&1; then
		wget -q --https-only -O "$2" "$1"
	else
		die "curl or wget is required"
	fi
}

sha256() { # file
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | awk '{ print $1 }'
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | awk '{ print $1 }'
	else
		die "sha256sum is required to verify the download"
	fi
}

main() {
	version=${STPC_VERSION:-}
	user=
	while [ "$#" -gt 0 ]; do
		case $1 in
		--version)
			[ "$#" -ge 2 ] || die "--version needs a value, e.g. --version v1.3.0"
			version=$2
			shift 2
			;;
		--version=*)
			version=${1#--version=}
			shift
			;;
		--user)
			[ "$#" -ge 2 ] || die "--user needs a name, e.g. --user stpc"
			user=$2
			shift 2
			;;
		--user=*)
			user=${1#--user=}
			shift
			;;
		*) die "usage: get.sh [--version vX.Y.Z] [--user NAME]" ;;
		esac
	done

	[ "$(id -u)" -eq 0 ] || die "run as root: curl -fsSL <url> | sudo sh"
	command -v systemctl >/dev/null 2>&1 || die "systemd is required"

	case $(uname -m) in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) die "unsupported CPU: $(uname -m) (releases exist for x86_64 and aarch64)" ;;
	esac

	if [ -n "$version" ]; then
		case $version in
		v*) ;;
		*) version=v$version ;;
		esac
		case $version in
		v[0-9]*) ;;
		*) die "invalid version: $version" ;;
		esac
		case $version in
		*[!A-Za-z0-9.-]*) die "invalid version: $version" ;;
		esac
		base=https://github.com/$REPO/releases/download/$version
	else
		# GitHub's "latest" release is never a prerelease.
		base=https://github.com/$REPO/releases/latest/download
	fi

	# The .deb on Debian-family systems, unless --user is wanted (only
	# install.sh does that) or a tar.gz install is already there to upgrade.
	kind=deb
	if [ -n "$user" ] || ! command -v dpkg >/dev/null 2>&1 ||
		! command -v apt-get >/dev/null 2>&1 ||
		[ -f "/etc/systemd/system/$NAME.service" ]; then
		kind=tar.gz
	fi
	file=${NAME}_linux_${arch}.$kind

	tmp=$(mktemp -d)
	chmod 0755 "$tmp" # apt reads the .deb as _apt
	trap 'rm -rf "$tmp"' EXIT
	trap 'exit 1' HUP INT TERM

	echo "downloading $base/$file"
	fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS" ||
		die "cannot download $base/SHA256SUMS (does the release exist?)"
	fetch "$base/$file" "$tmp/$file" || die "cannot download $base/$file"

	want=$(awk -v f="$file" '$2 == f || $2 == "*" f { print $1; exit }' "$tmp/SHA256SUMS")
	[ -n "$want" ] || die "SHA256SUMS has no entry for $file; not installing"
	got=$(sha256 "$tmp/$file")
	[ "$got" = "$want" ] || die "SHA-256 mismatch for $file (got $got, want $want); not installing"
	echo "verified SHA-256 of $file"

	if [ "$kind" = deb ]; then
		DEBIAN_FRONTEND=noninteractive apt-get install -y "$tmp/$file" </dev/null
	else
		mkdir "$tmp/x"
		tar -xzf "$tmp/$file" -C "$tmp/x"
		dir=$(find "$tmp/x" -mindepth 1 -maxdepth 1 -type d -name "${NAME}_*" | head -n 1)
		[ -n "$dir" ] && [ -f "$dir/install.sh" ] || die "unexpected archive layout in $file"
		if [ -n "$user" ]; then
			sh "$dir/install.sh" --user "$user" "$dir/$NAME" </dev/null
		else
			sh "$dir/install.sh" "$dir/$NAME" </dev/null
		fi
	fi

	echo
	echo "done. next: sudo $NAME setup"
	echo "logs: journalctl -u $NAME -f"
}

main "$@"
