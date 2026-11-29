#!/bin/sh
# Scenario tests for scripts/install.sh, against release-shaped archives served by a local HTTP server.
# Usage: sh scripts/install_test.sh   (needs go, python3, curl; run from the repo root)
# Each scenario runs the installer with dash (if present) and with bash.

set -eu

root="$(cd "$(dirname "$0")/.." && pwd)"
GO="${GO:-go}"
work="$(mktemp -d)"
srv=""
cleanup() {
	[ -z "$srv" ] || kill "$srv" 2>/dev/null || true
	rm -rf "$work"
}
trap cleanup EXIT INT TERM

pass=0
failn=0
ok() { pass=$((pass + 1)); printf 'ok    %s\n' "$*"; }
ko() { failn=$((failn + 1)); printf 'FAIL  %s\n' "$*"; }

# release-shaped files: hostprint_linux_<arch>.tar.gz + checksums.txt
rel="$work/release"
mkdir -p "$rel"
for arch in amd64 arm64; do
	d="$work/pkg-$arch"
	mkdir -p "$d"
	(cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH=$arch "$GO" build -trimpath -ldflags "-s -w -X main.version=0.0.0-test" -o "$d/hostprint" ./cmd/hostprint)
	cp "$root/LICENSE" "$root/NOTICE" "$root/README.md" "$d/"
	tar -czf "$rel/hostprint_linux_$arch.tar.gz" -C "$d" hostprint LICENSE NOTICE README.md
done
(cd "$rel" && sha256sum hostprint_linux_amd64.tar.gz hostprint_linux_arm64.tar.gz >checksums.txt)

# a release whose checksum does not match
bad="$work/bad"
mkdir -p "$bad"
cp "$rel"/*.tar.gz "$bad/"
awk '{ print "0000000000000000000000000000000000000000000000000000000000000000", $2 }' "$rel/checksums.txt" >"$bad/checksums.txt"

port=$((20000 + $$ % 20000))
python3 -m http.server "$port" -b 127.0.0.1 -d "$work" >/dev/null 2>&1 &
srv=$!
i=0
until curl -fs "http://127.0.0.1:$port/release/checksums.txt" >/dev/null 2>&1; do
	i=$((i + 1))
	[ "$i" -lt 50 ] || { echo "local server did not start"; exit 1; }
	sleep 0.1
done

# fake tools directory, to simulate a missing tool or another processor
fakebin="$work/fakebin"
mkdir -p "$fakebin"
printf '#!/bin/sh\nif [ "${1:-}" = -m ]; then echo armv7l; else echo Linux; fi\n' >"$fakebin/uname"
chmod +x "$fakebin/uname"

shells="bash"
command -v dash >/dev/null 2>&1 && shells="dash bash"

for sh in $shells; do
	# 1. happy path: installs into ~/.local/bin, prints the version, PATH hint
	d="$work/$sh-ok/.local/bin"
	out="$(HOME="$work/$sh-ok" HOSTPRINT_BASE_URL="http://127.0.0.1:$port/release" $sh "$root/scripts/install.sh" 2>&1)" &&
		[ -x "$d/hostprint" ] && "$d/hostprint" version | grep -q '0.0.0-test' &&
		printf '%s' "$out" | grep -q 'Installed:' && printf '%s' "$out" | grep -q 'not in your PATH' &&
		ok "$sh: installs into ~/.local/bin, version, PATH hint" || ko "$sh: happy path: $out"

	# 2. custom dir already in PATH, run twice (update), shadowing copy warned
	d="$work/$sh-dir"
	mkdir -p "$work/$sh-shadow"
	cp "$work/pkg-amd64/hostprint" "$work/$sh-shadow/hostprint"
	out="$(PATH="$d:$PATH" HOSTPRINT_INSTALL_DIR="$d" HOSTPRINT_BASE_URL="http://127.0.0.1:$port/release" $sh "$root/scripts/install.sh" 2>&1 &&
		PATH="$work/$sh-shadow:$d:$PATH" HOSTPRINT_INSTALL_DIR="$d" HOSTPRINT_BASE_URL="http://127.0.0.1:$port/release" $sh "$root/scripts/install.sh" 2>&1)" &&
		[ -x "$d/hostprint" ] && ! printf '%s' "$out" | grep -q 'not in your PATH' &&
		printf '%s' "$out" | grep -q 'another hostprint comes first' &&
		ok "$sh: custom dir, reinstall, shadowed copy warned" || ko "$sh: custom dir: $out"

	# 3. checksum mismatch: fails, installs nothing
	d="$work/$sh-bad"
	if out="$(HOSTPRINT_INSTALL_DIR="$d" HOSTPRINT_BASE_URL="http://127.0.0.1:$port/bad" $sh "$root/scripts/install.sh" 2>&1)"; then
		ko "$sh: checksum mismatch accepted"
	elif [ -e "$d/hostprint" ]; then
		ko "$sh: checksum mismatch installed a file"
	else
		printf '%s' "$out" | grep -q 'checksum mismatch' && ok "$sh: checksum mismatch → nothing installed" || ko "$sh: mismatch message: $out"
	fi

	# 4. unsupported processor
	if out="$(PATH="$fakebin:$PATH" HOSTPRINT_INSTALL_DIR="$work/$sh-arm" HOSTPRINT_BASE_URL="http://127.0.0.1:$port/release" $sh "$root/scripts/install.sh" 2>&1)"; then
		ko "$sh: armv7l accepted"
	else
		printf '%s' "$out" | grep -q 'no build for this processor (armv7l)' && ok "$sh: unsupported processor → message" || ko "$sh: arch message: $out"
	fi

	# 5. missing sha256sum: a PATH with only the tools the script needs, minus sha256sum
	min="$work/$sh-min"
	mkdir -p "$min"
	for t in uname tar mktemp install curl awk rm mkdir cat; do ln -sf "$(command -v $t)" "$min/$t"; done
	if out="$(PATH="$min" HOSTPRINT_INSTALL_DIR="$work/$sh-nosum" HOSTPRINT_BASE_URL="http://127.0.0.1:$port/release" "$(command -v $sh)" "$root/scripts/install.sh" 2>&1)"; then
		ko "$sh: ran without sha256sum"
	else
		printf '%s' "$out" | grep -q 'needs sha256sum' && ok "$sh: missing sha256sum → message" || ko "$sh: missing tool message: $out"
	fi

	# 6. bad HOSTPRINT_VERSION
	if out="$(HOSTPRINT_VERSION=latest-ish HOSTPRINT_INSTALL_DIR="$work/$sh-ver" $sh "$root/scripts/install.sh" 2>&1)"; then
		ko "$sh: bad version accepted"
	else
		printf '%s' "$out" | grep -q 'must look like v0.2.0' && ok "$sh: bad HOSTPRINT_VERSION → message" || ko "$sh: version message: $out"
	fi

	# 8. aarch64 machine → the arm64 archive (the binary cannot run here: only its type is checked)
	printf '#!/bin/sh\nif [ "${1:-}" = -m ]; then echo aarch64; else echo Linux; fi\n' >"$work/fakebin-arm/uname" 2>/dev/null ||
		{ mkdir -p "$work/fakebin-arm"; printf '#!/bin/sh\nif [ "${1:-}" = -m ]; then echo aarch64; else echo Linux; fi\n' >"$work/fakebin-arm/uname"; }
	chmod +x "$work/fakebin-arm/uname"
	d="$work/$sh-a64"
	PATH="$work/fakebin-arm:$PATH" HOSTPRINT_INSTALL_DIR="$d" HOSTPRINT_BASE_URL="http://127.0.0.1:$port/release" $sh "$root/scripts/install.sh" >/dev/null 2>&1 || true
	if [ -e "$d/hostprint" ] && cmp -s "$d/hostprint" "$work/pkg-arm64/hostprint"; then
		ok "$sh: aarch64 → arm64 build installed"
	else
		ko "$sh: aarch64 did not install the arm64 build"
	fi

	# 7. a download cut short runs nothing (the script ends before `main "$@"`)
	head -c 2000 "$root/scripts/install.sh" >"$work/cut.sh"
	if HOSTPRINT_INSTALL_DIR="$work/$sh-cut" HOSTPRINT_BASE_URL="http://127.0.0.1:$port/release" $sh "$work/cut.sh" >/dev/null 2>&1; [ ! -e "$work/$sh-cut" ]; then
		ok "$sh: truncated script installs nothing"
	else
		ko "$sh: truncated script did something"
	fi
done

printf '\n%d passed, %d failed\n' "$pass" "$failn"
[ "$failn" -eq 0 ]
