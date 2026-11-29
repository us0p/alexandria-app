#!/usr/bin/env bash
# Tests install.sh in clean containers against a fake release served from
# this machine (ALEXANDRIA_RELEASE_URL), the way a user runs it:
#
#   scripts/test-install.sh [image ...]   (default: the images below)
#
# It needs docker and a Linux package in dist/ built on an old enough glibc
# (the release builds on Ubuntu 24.04; scripts/package-in-docker.sh does
# the same locally). In each container it checks that install.sh
#   1. installs the GTK 4 and WebKitGTK 6.0 runtime packages,
#   2. verifies the SHA-256 and the binary runs --version,
#   3. aborts on a checksum mismatch without installing anything,
#   4. upgrades when run again (a newer version replaces the old one),
#   5. --uninstall removes the app and leaves a Library untouched,
#   6. refuses unsupported platforms (32-bit, Intel Mac),
#   7. refuses a plain http:// ALEXANDRIA_RELEASE_URL that is not this
#      machine (the local test server is the only http:// allowed).
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
DIST=${DIST:-$ROOT/dist}
ARCH=$(uname -m)
case "$ARCH" in
  x86_64) GOARCH=amd64 ;;
  aarch64 | arm64) GOARCH=arm64 ;;
  *) echo "unsupported test host $ARCH" >&2; exit 1 ;;
esac
ASSET=alexandria-linux-$GOARCH.tar.gz
[[ -f $DIST/$ASSET ]] || { echo "missing $DIST/$ASSET: run make package first" >&2; exit 1; }

if [[ $# -gt 0 ]]; then
  IMAGES=("$@")
else
  # Pinned tags; the Arch image is a dated snapshot tag.
  IMAGES=(ubuntu:24.04 fedora:44 archlinux:base-20261108.0.623074)
fi

WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

# Fake release: v1.0.0 and v1.1.0 hold the same build under two VERSION
# files, so an upgrade is visible; "bad" lists a wrong checksum.
make_release() {
  local tag=$1 dir=$WORK/release/download/$1
  mkdir -p "$dir" "$WORK/pkg-$tag"
  tar -C "$WORK/pkg-$tag" -xzf "$DIST/$ASSET"
  printf '%s\n' "$tag" >"$WORK/pkg-$tag/alexandria/VERSION"
  tar -C "$WORK/pkg-$tag" -czf "$dir/$ASSET" alexandria
  (cd "$dir" && sha256sum "$ASSET" >checksums.txt)
}
make_release v1.0.0
make_release v1.1.0
mkdir -p "$WORK/release/latest"
cp -r "$WORK/release/download/v1.1.0" "$WORK/release/latest/download"
mkdir -p "$WORK/release/download/vbad"
cp "$WORK/release/download/v1.1.0/$ASSET" "$WORK/release/download/vbad/"
printf '%064d  %s\n' 0 "$ASSET" >"$WORK/release/download/vbad/checksums.txt"
cp "$ROOT/install.sh" "$WORK/install.sh"

# The container test, run as root in each image.
cat >"$WORK/in-container.sh" <<'EOS'
#!/bin/sh
set -eu
pass() { printf 'PASS %s\n' "$*"; }
fail() { printf 'FAIL %s\n' "$*"; exit 1; }
URL=http://127.0.0.1:8000/release
# The test user: installs land under its home, deps come through sudo.
. /etc/os-release
echo "== $PRETTY_NAME"
case "$ID" in
  ubuntu | debian) apt-get update -qq >/dev/null && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq curl sudo python3 >/dev/null ;;
  fedora) dnf install -y -q curl sudo python3 >/dev/null ;;
  arch) pacman -Sy --noconfirm --needed -q curl sudo python >/dev/null 2>&1 ;;
  opensuse*) zypper -q --non-interactive install curl sudo python3 tar gzip shadow >/dev/null ;;
esac
useradd -m tester
echo 'tester ALL=(ALL) NOPASSWD: ALL' >/etc/sudoers.d/tester
(cd /work && python3 -m http.server 8000 >/dev/null 2>&1 &)
for _ in 1 2 3 4 5 6 7 8 9 10; do curl -fs "$URL/latest/download/checksums.txt" >/dev/null && break; sleep 0.5; done
as_tester() { sudo -H -u tester env ALEXANDRIA_RELEASE_URL=$URL PATH="$PATH" sh -c "cd ~ && $*"; }
H=/home/tester

# A dummy Library with app data, which nothing may touch.
mkdir -p $H/notes/.alexandria/events $H/.config/alexandria $H/.cache/alexandria
echo '# Nota' >$H/notes/a.md
echo '{}' >$H/notes/.alexandria/events/log.jsonl
echo '{"provider":"gemini"}' >$H/.config/alexandria/settings.json
echo model >$H/.cache/alexandria/model.onnx
chown -R tester:tester $H
before=$(find $H/notes $H/.config/alexandria $H/.cache/alexandria -type f -exec sha256sum {} + | sort)

# 3. A wrong checksum aborts before anything is installed.
if as_tester sh /work/install.sh --version vbad >/tmp/bad.log 2>&1; then fail "checksum mismatch did not abort"; fi
grep -q "SHA-256 of alexandria-linux-.* does not match" /tmp/bad.log || { cat /tmp/bad.log; fail "no mismatch message"; }
[ ! -e $H/.local/share/alexandria ] || fail "a mismatched download was installed"
pass "checksum mismatch aborts and installs nothing"

# 1, 2. Install v1.0.0: deps, checksum, binary.
as_tester sh /work/install.sh --version 1.0.0 >/tmp/install.log 2>&1 || { cat /tmp/install.log; fail "install"; }
cat /tmp/install.log
grep -q "SHA-256 verified" /tmp/install.log || fail "checksum not reported verified"
pass "checksum verified"
grep -q "warning: downloading over plain HTTP from $URL" /tmp/install.log || fail "no warning for the local http:// URL"
pass "the local http:// test server is allowed, with a warning"
# The runtime packages install.sh must have installed, per distribution.
case "$ID" in
  ubuntu | debian) PKGS="libgtk-4-1 libwebkitgtk-6.0-4"; installed() { dpkg-query -W -f='${Status}' "$1" | grep -q "install ok installed"; } ;;
  fedora) PKGS="gtk4 webkitgtk6.0"; installed() { rpm -q "$1" >/dev/null; } ;;
  opensuse*) PKGS="libgtk-4-1 libwebkitgtk-6_0-4"; installed() { rpm -q "$1" >/dev/null; } ;;
  arch) PKGS="gtk4 webkitgtk-6.0"; installed() { pacman -Q "$1" >/dev/null; } ;;
  *) fail "no package list for $ID" ;;
esac
for p in $PKGS; do installed "$p" || fail "dependency $p not installed"; done
pass "deps installed: $PKGS"
out=$(sudo -H -u tester "$H/.local/bin/alexandria" --version) || fail "alexandria --version failed"
case "$out" in "alexandria "?*) ;; *) fail "unexpected --version output: $out" ;; esac
pass "binary runs: $out"
ldd $H/.local/share/alexandria/alexandria | grep -q "not found" && fail "unresolved libraries: $(ldd $H/.local/share/alexandria/alexandria | grep 'not found')"
pass "every shared library resolves"
[ "$(cat $H/.local/share/alexandria/VERSION)" = v1.0.0 ] || fail "wrong version installed"
[ -f $H/.local/share/applications/io.github.us0p.alexandria.desktop ] || fail "no .desktop entry"
grep -q "^Exec=$H/.local/share/alexandria/alexandria" $H/.local/share/applications/io.github.us0p.alexandria.desktop || fail ".desktop Exec"
[ -f $H/.local/share/icons/hicolor/256x256/apps/io.github.us0p.alexandria.png ] || fail "no icon"
[ -f $H/.local/share/alexandria/libonnxruntime.so ] || fail "no bundled ONNX Runtime"
pass "launcher, .desktop entry, icon and ONNX Runtime in place"

# 4. Re-running upgrades to the latest.
as_tester sh /work/install.sh >/tmp/upgrade.log 2>&1 || { cat /tmp/upgrade.log; fail "upgrade"; }
grep -q "Upgrading from v1.0.0 to v1.1.0" /tmp/upgrade.log || { cat /tmp/upgrade.log; fail "no upgrade message"; }
[ "$(cat $H/.local/share/alexandria/VERSION)" = v1.1.0 ] || fail "not upgraded"
grep -q "Dependencies already installed" /tmp/upgrade.log || fail "deps reinstalled on upgrade"
pass "re-running upgrades v1.0.0 -> v1.1.0 (deps already present, no sudo)"

# 5. Uninstall leaves the Library and app data alone.
as_tester sh /work/install.sh --uninstall >/tmp/uninstall.log 2>&1 || { cat /tmp/uninstall.log; fail "uninstall"; }
cat /tmp/uninstall.log
for f in $H/.local/share/alexandria $H/.local/bin/alexandria $H/.local/share/applications/io.github.us0p.alexandria.desktop $H/.local/share/icons/hicolor/256x256/apps/io.github.us0p.alexandria.png; do
  [ ! -e "$f" ] && [ ! -L "$f" ] || fail "$f left behind"
done
after=$(find $H/notes $H/.config/alexandria $H/.cache/alexandria -type f -exec sha256sum {} + | sort)
[ "$before" = "$after" ] || fail "uninstall changed the Library or app data"
pass "--uninstall removes the app and leaves the Library, settings and model untouched"
as_tester sh /work/install.sh --uninstall | grep -q "Alexandria is not installed" || fail "second uninstall"
pass "--uninstall is idempotent"

# 6. Unsupported platforms fail clearly (uname is faked).
mkdir -p /tmp/fake
for case in "Linux i686 32-bit" "Linux armv7l 32-bit" "Darwin x86_64 Intel" "FreeBSD amd64 unsupported"; do
  set -- $case
  printf '#!/bin/sh\ncase "$1" in -s) echo %s ;; -m) echo %s ;; esac\n' "$1" "$2" >/tmp/fake/uname
  chmod +x /tmp/fake/uname
  if PATH=/tmp/fake:$PATH sh /work/install.sh >/tmp/unsup.log 2>&1; then fail "$1 $2 accepted"; fi
  grep -q "$3" /tmp/unsup.log || { cat /tmp/unsup.log; fail "$1 $2 message"; }
  pass "$1 $2 refused: $(cat /tmp/unsup.log)"
done

# 7. Downloads are HTTPS only: a plain http:// release URL that is not this
# machine is refused before anything is downloaded or installed, even when
# it tries to hide behind user info.
for bad in http://example.com/release http://127.0.0.1@example.com/release http://localhost.example.com/release; do
  if sudo -H -u tester env ALEXANDRIA_RELEASE_URL=$bad PATH="$PATH" sh /work/install.sh >/tmp/http.log 2>&1; then fail "$bad accepted"; fi
  grep -q "refusing plain HTTP" /tmp/http.log || { cat /tmp/http.log; fail "$bad message"; }
  [ ! -e $H/.local/share/alexandria ] || fail "$bad installed something"
  pass "$bad refused: $(cat /tmp/http.log)"
done
echo "ALL PASSED"
EOS

chmod -R a+rX "$WORK"

status=0
for image in "${IMAGES[@]}"; do
  echo "################ $image"
  if docker run --rm -v "$WORK:/work:ro" "$image" sh /work/in-container.sh; then
    echo "################ $image: PASS"
  else
    echo "################ $image: FAIL"
    status=1
  fi
done
exit $status
