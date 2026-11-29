#!/bin/sh
# Install hostprint: https://github.com/polettoespana/hostprint
#
#   curl -fsSL https://hostprint.online/install.sh | sh
#
# What it does, in order:
#   1. picks the Linux build for this machine (amd64 or arm64);
#   2. downloads it and checksums.txt from the GitHub release (the latest one, or HOSTPRINT_VERSION);
#   3. checks the archive's SHA-256 against checksums.txt and stops on a mismatch;
#   4. puts the hostprint binary in ~/.local/bin (or HOSTPRINT_INSTALL_DIR). No sudo, no other file is touched.
# Run it again to update. To uninstall, delete the hostprint file it installed.
#
# Options (environment variables, set them after the pipe: `curl … | HOSTPRINT_VERSION=v0.2.0 sh`):
#   HOSTPRINT_VERSION      a release tag, e.g. v0.2.0 (default: the latest release)
#   HOSTPRINT_INSTALL_DIR  where to put the binary (default: $HOME/.local/bin)
#
# The checksum catches a broken download. It cannot catch a tampered release, since it comes from the same
# place: to trust nothing but the source, build hostprint from source instead (see docs/quick-start.md).
#
# The whole script is a function called on the last line, so a download cut short runs nothing.

set -eu

REPO="https://github.com/polettoespana/hostprint"

say() { printf '%s\n' "$*"; }
fail() {
	printf 'hostprint install: %s\n' "$*" >&2
	exit 1
}

download() { # url file
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --proto '=https,http' -o "$2" "$1" || fail "download failed: $1"
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$2" "$1" || fail "download failed: $1"
	else
		fail "needs curl or wget to download"
	fi
}

main() {
	[ "$(uname -s)" = Linux ] || fail "hostprint runs on Linux only for now (this is $(uname -s))"
	case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) fail "no build for this processor ($(uname -m)): build from source, see $REPO#readme" ;;
	esac
	for tool in tar sha256sum mktemp install; do
		command -v "$tool" >/dev/null 2>&1 || fail "needs $tool, which is not installed"
	done

	version="${HOSTPRINT_VERSION:-latest}"
	case "$version" in
	latest) base="$REPO/releases/latest/download" ;;
	v[0-9]*) base="$REPO/releases/download/$version" ;;
	*) fail "HOSTPRINT_VERSION must look like v0.2.0 (got: $version)" ;;
	esac
	base="${HOSTPRINT_BASE_URL:-$base}" # tests only: a local server
	dir="${HOSTPRINT_INSTALL_DIR:-${HOME:?HOME is not set}/.local/bin}"
	archive="hostprint_linux_$arch.tar.gz"

	tmp="$(mktemp -d)"
	trap 'rm -rf "$tmp"' EXIT
	trap 'rm -rf "$tmp"; exit 130' INT
	trap 'rm -rf "$tmp"; exit 143' TERM
	trap 'rm -rf "$tmp"; exit 129' HUP

	say "Downloading hostprint ($version, linux/$arch)…"
	download "$base/$archive" "$tmp/$archive"
	download "$base/checksums.txt" "$tmp/checksums.txt"

	want="$(awk -v f="$archive" '$2 == f || $2 == "*" f { print $1 }' "$tmp/checksums.txt")"
	[ -n "$want" ] || fail "$archive is not listed in checksums.txt"
	got="$(sha256sum "$tmp/$archive" | awk '{ print $1 }')"
	[ "$want" = "$got" ] || fail "checksum mismatch for $archive: nothing installed (expected $want, got $got)"

	tar -xzf "$tmp/$archive" -C "$tmp" hostprint || fail "cannot unpack $archive"
	mkdir -p "$dir" || fail "cannot create $dir"
	install -m 0755 "$tmp/hostprint" "$dir/hostprint" || fail "cannot write $dir/hostprint"

	say "Installed: $dir/hostprint ($("$dir/hostprint" version))"

	case ":${PATH:-}:" in
	*":$dir:"*)
		found="$(command -v hostprint 2>/dev/null || true)"
		if [ -n "$found" ] && [ "$found" != "$dir/hostprint" ]; then
			say "Note: another hostprint comes first in your PATH: $found. Remove it, or run $dir/hostprint."
		fi
		;;
	*)
		say "Note: $dir is not in your PATH yet."
		if [ "$dir" = "$HOME/.local/bin" ]; then
			say "  On Ubuntu, log out and back in: it is added at login once the folder exists."
			say "  Or add this line to ~/.profile:  export PATH=\"$dir:\$PATH\""
		else
			say "  Add this line to ~/.profile:  export PATH=\"$dir:\$PATH\""
		fi
		say "  Until then, run it as: $dir/hostprint"
		;;
	esac
	say "Next: hostprint scan   (docs: https://hostprint.online/docs/quick-start/)"
}

main "$@"
