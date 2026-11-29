#!/bin/sh
# Alexandria installer for Linux and macOS.
#
#   curl -fsSL https://raw.githubusercontent.com/us0p/alexandria-app/main/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/us0p/alexandria-app/main/install.sh | sh -s -- --version v1.2.3
#
# Options:
#   --version <tag>  install this version (default: the latest; or ALEXANDRIA_VERSION)
#   --system         install for every user: /opt/alexandria on Linux,
#                    /Applications on macOS (asks for sudo)
#   --no-deps        do not install the system dependencies (Linux)
#   --uninstall      remove the app; never touches your notes, the
#                    .alexandria/ folders, your settings or the downloaded model
#   -h, --help       show this help
#
# Environment:
#   ALEXANDRIA_VERSION      like --version
#   ALEXANDRIA_RELEASE_URL  base URL of the releases (default: https://github.com/us0p/alexandria-app/releases);
#                           files live at <base>/latest/download/<file> and
#                           <base>/download/<tag>/<file>. Useful for tests and mirrors.
#                           It must be https://; plain http:// is accepted only on
#                           localhost, 127.0.0.1 or [::1] (a local test server).
#
# Downloads use HTTPS only, redirects included: checksums.txt comes over the
# same channel as the archive, so a downgrade to plain HTTP would let an
# attacker replace both. Every download is checked against the release's
# checksums.txt before any file is installed. Running it again upgrades.
set -eu

APP_ID=io.github.us0p.alexandria
RELEASE_URL=${ALEXANDRIA_RELEASE_URL:-https://github.com/us0p/alexandria-app/releases}
VERSION=${ALEXANDRIA_VERSION:-latest}
ACTION=install
SYSTEM=0
DEPS=1
TMP=""

say() { printf '%s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die() {
  printf 'error: %s\n' "$*" >&2
  exit 1
}

usage() {
  cat <<'EOF_USAGE'
Alexandria installer for Linux and macOS.

Usage: install.sh [--version <tag>] [--system] [--no-deps] [--uninstall]

  --version <tag>  install this version (default: the latest; or ALEXANDRIA_VERSION)
  --system         install for every user: /opt/alexandria on Linux,
                   /Applications on macOS (asks for sudo)
  --no-deps        do not install the system dependencies (Linux)
  --uninstall      remove the app; never touches your notes, the
                   .alexandria/ folders, your settings or the downloaded model
  -h, --help       show this help

Environment:
  ALEXANDRIA_VERSION      like --version
  ALEXANDRIA_RELEASE_URL  base URL of the releases; https:// only (plain http://
                          is accepted only on localhost, 127.0.0.1 or [::1])

Running it again upgrades the installation.
EOF_USAGE
}

cleanup() {
  if [ -n "$TMP" ]; then rm -rf "$TMP"; fi
}
trap cleanup EXIT
trap 'exit 130' INT TERM

parse_args() {
  while [ $# -gt 0 ]; do
    case "$1" in
      --version)
        [ $# -ge 2 ] || die "--version needs a tag, for example --version v1.2.3"
        VERSION=$2
        shift
        ;;
      --version=*) VERSION=${1#--version=} ;;
      --system) SYSTEM=1 ;;
      --no-deps) DEPS=0 ;;
      --uninstall) ACTION=uninstall ;;
      -h | --help)
        usage
        exit 0
        ;;
      *) die "unknown option: $1 (see --help)" ;;
    esac
    shift
  done
  [ -n "$VERSION" ] || VERSION=latest
}

# detect_platform sets OS (linux or darwin) and ARCH (amd64 or arm64), or
# stops on a platform without a release.
detect_platform() {
  os=$(uname -s)
  machine=$(uname -m)
  case "$os" in
    Linux) OS=linux ;;
    Darwin) OS=darwin ;;
    MINGW* | MSYS* | CYGWIN* | Windows_NT)
      die "on Windows, use the alexandria-windows-<architecture>-setup.exe installer from the releases page: $RELEASE_URL"
      ;;
    *) die "unsupported system: $os. Alexandria runs on Linux, macOS (Apple Silicon) and Windows." ;;
  esac
  case "$machine" in
    x86_64 | amd64) ARCH=amd64 ;;
    aarch64 | arm64) ARCH=arm64 ;;
    i?86 | armv6* | armv7* | armhf | arm | x86)
      die "32-bit systems are not supported ($machine). Use a 64-bit system (x86_64 or arm64)."
      ;;
    *) die "unsupported architecture: $machine. There are builds for x86_64 and arm64." ;;
  esac
  if [ "$OS" = linux ] && command -v getconf >/dev/null 2>&1 && [ "$(getconf LONG_BIT 2>/dev/null || echo 64)" = 32 ]; then
    die "32-bit systems are not supported (a $machine kernel with a 32-bit user space)."
  fi
  if [ "$OS" = darwin ] && [ "$ARCH" = amd64 ]; then
    # A shell running under Rosetta on Apple Silicon reports x86_64.
    if [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || echo 0)" = 1 ]; then
      ARCH=arm64
    else
      die "Intel Macs are not supported: ONNX Runtime, which Alexandria uses, has no build for Intel macOS. You need a Mac with Apple Silicon (M1 or newer)."
    fi
  fi
}

# Privilege escalation, used only where it is needed and said so first.
as_root() {
  if [ "$(id -u)" -eq 0 ]; then
    "$@"
  elif command -v sudo >/dev/null 2>&1; then
    sudo "$@"
  elif command -v doas >/dev/null 2>&1; then
    doas "$@"
  else
    die "administrator rights are needed for: $* (install sudo or run as root)"
  fi
}

need_root_notice() {
  if [ "$(id -u)" -ne 0 ]; then
    say "$1"
    say "sudo may ask for your password now."
  fi
}

# check_release_url sets LOCAL_HTTP=1 when ALEXANDRIA_RELEASE_URL is a plain
# http:// URL on this machine (a test server), and refuses every other
# http:// URL and any other scheme: downloads are HTTPS only.
LOCAL_HTTP=0
check_release_url() {
  case "$RELEASE_URL" in
    https://*) return 0 ;;
    http://*) ;;
    *) die "ALEXANDRIA_RELEASE_URL must be an https:// URL: $RELEASE_URL" ;;
  esac
  authority=${RELEASE_URL#http://}
  authority=${authority%%/*}
  case "$authority" in
    *@*) host="" ;; # user info could hide the real host; refuse it
    \[*\]*) host=${authority#\[}; host=${host%%\]*} ;;
    *) host=${authority%%:*} ;;
  esac
  case "$host" in
    localhost | 127.0.0.1 | ::1)
      LOCAL_HTTP=1
      warn "downloading over plain HTTP from $RELEASE_URL: allowed only because it is this machine (for tests)"
      ;;
    *) die "refusing plain HTTP for ALEXANDRIA_RELEASE_URL ($RELEASE_URL): use https://. Only localhost, 127.0.0.1 and [::1] may use http://, for local tests." ;;
  esac
}

# fetch downloads $1 to $2 over HTTPS only, redirects included, so the
# archive and checksums.txt cannot be swapped on a downgraded connection.
# The only exception is a local test server (check_release_url).
fetch() {
  if command -v curl >/dev/null 2>&1; then
    if [ "$LOCAL_HTTP" -eq 1 ]; then
      curl -fsSL --retry 3 --proto '=http,https' --proto-redir '=https' -o "$2" "$1"
    else
      curl -fsSL --retry 3 --proto '=https' --proto-redir '=https' -o "$2" "$1"
    fi
  elif command -v wget >/dev/null 2>&1; then
    if [ "$LOCAL_HTTP" -eq 1 ]; then
      wget -q -O "$2" "$1"
      return
    fi
    case "$1" in
      https://*) ;;
      *) die "refusing to download a non-HTTPS URL: $1" ;;
    esac
    # wget cannot refuse an HTTPS-to-HTTP redirect by itself (--https-only
    # covers only recursive downloads), so read the redirects it followed
    # and discard the file if any of them left HTTPS.
    wget --https-only -S -O "$2" "$1" 2>"$2.log" || {
      rm -f "$2" "$2.log"
      return 1
    }
    if grep -qi '^ *location: *http:' "$2.log"; then
      rm -f "$2" "$2.log"
      die "$1 redirected to plain HTTP; refusing the download"
    fi
    rm -f "$2.log"
  else
    die "curl or wget is needed to download Alexandria"
  fi
}

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  elif command -v openssl >/dev/null 2>&1; then
    openssl dgst -sha256 "$1" | awk '{print $NF}'
  else
    die "sha256sum, shasum or openssl is needed to verify the download"
  fi
}

release_file_url() {
  if [ "$VERSION" = latest ]; then
    printf '%s/latest/download/%s\n' "$RELEASE_URL" "$1"
  else
    case "$VERSION" in
      v*) tag=$VERSION ;;
      *) tag=v$VERSION ;;
    esac
    printf '%s/download/%s/%s\n' "$RELEASE_URL" "$tag" "$1"
  fi
}

# download_release fetches the archive for this platform into $TMP and
# stops unless its SHA-256 matches the release's checksums.txt.
download_release() {
  case "$OS" in
    linux) ASSET="alexandria-linux-$ARCH.tar.gz" ;;
    darwin) ASSET="alexandria-darwin-arm64.zip" ;;
  esac
  TMP=$(mktemp -d 2>/dev/null || mktemp -d -t alexandria)
  say "Downloading $ASSET ($VERSION)…"
  fetch "$(release_file_url checksums.txt)" "$TMP/checksums.txt" ||
    die "could not download checksums.txt from $(release_file_url checksums.txt)"
  fetch "$(release_file_url "$ASSET")" "$TMP/$ASSET" ||
    die "could not download $(release_file_url "$ASSET")"
  want=$(awk -v f="$ASSET" '$2 == f || $2 == "*" f { print $1; exit }' "$TMP/checksums.txt")
  [ -n "$want" ] || die "checksums.txt does not list $ASSET; download aborted"
  got=$(sha256_of "$TMP/$ASSET")
  if [ "$got" != "$want" ]; then
    die "the SHA-256 of $ASSET does not match (expected $want, got $got). The file may be corrupted or tampered with; nothing was installed."
  fi
  say "SHA-256 verified: $got"
}

# --- Linux -----------------------------------------------------------------

# linux_deps sets PM and PKGS: the package manager and the runtime
# packages (not -dev) of GTK 4 and WebKitGTK 6.0 that the app links.
linux_deps() {
  if command -v apt-get >/dev/null 2>&1; then
    PM=apt PKGS="libgtk-4-1 libwebkitgtk-6.0-4"
  elif command -v dnf >/dev/null 2>&1; then
    PM=dnf PKGS="gtk4 webkitgtk6.0"
  elif command -v zypper >/dev/null 2>&1; then
    PM=zypper PKGS="libgtk-4-1 libwebkitgtk-6_0-4"
  elif command -v pacman >/dev/null 2>&1; then
    PM=pacman PKGS="gtk4 webkitgtk-6.0"
  else
    PM="" PKGS=""
  fi
}

pkg_installed() {
  case "$PM" in
    apt) dpkg-query -W -f='${Status}' "$1" 2>/dev/null | grep -q "install ok installed" ;;
    dnf | zypper) rpm -q "$1" >/dev/null 2>&1 ;;
    pacman) pacman -Q "$1" >/dev/null 2>&1 ;;
    *) return 1 ;;
  esac
}

install_linux_deps() {
  linux_deps
  if [ -z "$PM" ]; then
    warn "no known package manager (apt, dnf, zypper, pacman). Install GTK 4 and WebKitGTK 6.0 manually."
    return 0
  fi
  missing=""
  for p in $PKGS; do
    pkg_installed "$p" || missing="$missing $p"
  done
  if [ -z "$missing" ]; then
    say "Dependencies already installed: $PKGS"
    return 0
  fi
  need_root_notice "Alexandria needs the GTK 4 and WebKitGTK 6.0 system libraries to open its window. Installing with $PM:$missing"
  # $missing is a list of package names; splitting it is intended.
  # shellcheck disable=SC2086
  case "$PM" in
    apt)
      as_root env DEBIAN_FRONTEND=noninteractive apt-get update -q
      as_root env DEBIAN_FRONTEND=noninteractive apt-get install -y -q $missing
      ;;
    dnf) as_root dnf install -y $missing ;;
    zypper) as_root zypper --non-interactive install $missing ;;
    pacman)
      # Arch does not support partial upgrades, so pacman syncs and upgrades.
      as_root pacman -Syu --needed --noconfirm $missing
      ;;
  esac
}

linux_paths() {
  data_home=${XDG_DATA_HOME:-$HOME/.local/share}
  if [ "$SYSTEM" -eq 1 ]; then
    APP_DIR=/opt/alexandria
    BIN_DIR=/usr/local/bin
    APPS_DIR=/usr/local/share/applications
    ICON_DIR=/usr/local/share/icons/hicolor/256x256/apps
  else
    APP_DIR=$data_home/alexandria
    BIN_DIR=$HOME/.local/bin
    APPS_DIR=$data_home/applications
    ICON_DIR=$data_home/icons/hicolor/256x256/apps
  fi
}

# run_in_place runs a command, as root for a --system install.
run_in_place() {
  if [ "$SYSTEM" -eq 1 ]; then as_root "$@"; else "$@"; fi
}

refresh_desktop() {
  if command -v update-desktop-database >/dev/null 2>&1; then
    run_in_place update-desktop-database -q "$APPS_DIR" 2>/dev/null || true
  fi
  if command -v gtk-update-icon-cache >/dev/null 2>&1; then
    run_in_place gtk-update-icon-cache -q -t "${ICON_DIR%/256x256/apps}" 2>/dev/null || true
  fi
}

install_linux() {
  linux_paths
  if [ "$DEPS" -eq 1 ]; then install_linux_deps; fi
  download_release
  mkdir -p "$TMP/x"
  tar -xzf "$TMP/$ASSET" -C "$TMP/x"
  [ -x "$TMP/x/alexandria/alexandria" ] || die "the package does not contain the alexandria executable"
  new_version=$(cat "$TMP/x/alexandria/VERSION" 2>/dev/null || echo "$VERSION")
  if [ -f "$APP_DIR/VERSION" ]; then
    say "Upgrading from $(cat "$APP_DIR/VERSION") to $new_version in $APP_DIR"
  else
    say "Installing $new_version in $APP_DIR"
  fi
  if [ "$SYSTEM" -eq 1 ]; then
    need_root_notice "The install for every user (--system) writes to /opt and /usr/local."
  fi
  run_in_place mkdir -p "$(dirname "$APP_DIR")" "$BIN_DIR" "$APPS_DIR" "$ICON_DIR"
  run_in_place rm -rf "$APP_DIR.new"
  run_in_place cp -R "$TMP/x/alexandria" "$APP_DIR.new"
  run_in_place rm -rf "$APP_DIR"
  run_in_place mv "$APP_DIR.new" "$APP_DIR"
  run_in_place ln -sf "$APP_DIR/alexandria" "$BIN_DIR/alexandria"
  run_in_place cp "$APP_DIR/$APP_ID.png" "$ICON_DIR/$APP_ID.png"
  sed "s|^Exec=.*|Exec=$APP_DIR/alexandria|" "$APP_DIR/$APP_ID.desktop" >"$TMP/$APP_ID.desktop"
  run_in_place cp "$TMP/$APP_ID.desktop" "$APPS_DIR/$APP_ID.desktop"
  refresh_desktop

  if ! "$APP_DIR/alexandria" --version >/dev/null 2>&1; then
    warn "Alexandria was installed but did not start. Check that GTK 4 and WebKitGTK 6.0 are installed: $APP_DIR/alexandria --version"
  fi
  say "Done: $("$APP_DIR/alexandria" --version 2>/dev/null || echo "alexandria $new_version") installed."
  say "Open it from the applications menu or run: alexandria"
  case ":$PATH:" in
    *":$BIN_DIR:"*) ;;
    *) say "Tip: $BIN_DIR is not in your PATH. Add it in your shell to run \`alexandria\` from a terminal." ;;
  esac
}

# remove_link deletes the launcher only when it points into our app folder.
remove_link() {
  if [ -L "$1" ]; then
    case "$(readlink "$1")" in
      "$2"/*) run_in_place rm -f "$1" ;;
    esac
  fi
}

uninstall_linux_scope() {
  linux_paths
  if [ ! -e "$APP_DIR" ] && [ ! -e "$APPS_DIR/$APP_ID.desktop" ] && [ ! -L "$BIN_DIR/alexandria" ]; then
    return 1
  fi
  if [ "$SYSTEM" -eq 1 ]; then
    need_root_notice "Removing the install for every user in /opt and /usr/local."
  fi
  remove_link "$BIN_DIR/alexandria" "$APP_DIR"
  run_in_place rm -f "$APPS_DIR/$APP_ID.desktop" "$ICON_DIR/$APP_ID.png"
  run_in_place rm -rf "$APP_DIR"
  refresh_desktop
  say "Removed: $APP_DIR"
  return 0
}

uninstall_linux() {
  removed=0
  saved=$SYSTEM
  SYSTEM=0
  if uninstall_linux_scope; then removed=1; fi
  SYSTEM=1
  if [ -e /opt/alexandria ] || [ -e "/usr/local/share/applications/$APP_ID.desktop" ]; then
    if uninstall_linux_scope; then removed=1; fi
  fi
  SYSTEM=$saved
  if [ "$removed" -eq 0 ]; then say "Alexandria is not installed."; fi
  say "Kept: your notes and the Libraries' .alexandria/ folders, your settings (${XDG_CONFIG_HOME:-$HOME/.config}/alexandria) and the downloaded model (${XDG_CACHE_HOME:-$HOME/.cache}/alexandria)."
  say "The GTK 4 and WebKitGTK 6.0 libraries stay installed, since other programs may use them."
}

# --- macOS -----------------------------------------------------------------

mac_dir() {
  if [ "$SYSTEM" -eq 1 ]; then APPS=/Applications; else APPS=$HOME/Applications; fi
}

# mac_run runs a command, with sudo only when the folder is not writable.
mac_run() {
  if [ -w "$APPS" ]; then "$@"; else as_root "$@"; fi
}

install_darwin() {
  mac_dir
  download_release
  mkdir -p "$TMP/x"
  if command -v ditto >/dev/null 2>&1; then
    ditto -x -k "$TMP/$ASSET" "$TMP/x"
  else
    unzip -q "$TMP/$ASSET" -d "$TMP/x"
  fi
  [ -d "$TMP/x/Alexandria.app" ] || die "the package does not contain Alexandria.app"
  mkdir -p "$APPS" 2>/dev/null || as_root mkdir -p "$APPS"
  if [ ! -w "$APPS" ]; then
    need_root_notice "Installing into $APPS needs administrator rights."
  fi
  if [ -d "$APPS/Alexandria.app" ]; then say "Upgrading $APPS/Alexandria.app"; fi
  mac_run rm -rf "$APPS/Alexandria.app.new"
  mac_run cp -R "$TMP/x/Alexandria.app" "$APPS/Alexandria.app.new"
  mac_run rm -rf "$APPS/Alexandria.app"
  mac_run mv "$APPS/Alexandria.app.new" "$APPS/Alexandria.app"
  # A download through curl is not quarantined, but a copy may be; the app
  # is not notarized yet, so Gatekeeper would block it.
  mac_run xattr -dr com.apple.quarantine "$APPS/Alexandria.app" 2>/dev/null || true
  say "Done: $("$APPS/Alexandria.app/Contents/MacOS/alexandria" --version 2>/dev/null || echo Alexandria) installed in $APPS."
  say "Open it from Launchpad or run: open \"$APPS/Alexandria.app\""
}

uninstall_darwin() {
  removed=0
  for APPS in "$HOME/Applications" /Applications; do
    if [ -d "$APPS/Alexandria.app" ]; then
      mac_run rm -rf "$APPS/Alexandria.app"
      say "Removed: $APPS/Alexandria.app"
      removed=1
    fi
  done
  if [ "$removed" -eq 0 ]; then say "Alexandria is not installed."; fi
  say "Kept: your notes and the Libraries' .alexandria/ folders, your settings and the downloaded model (in ~/Library/Application Support/alexandria and ~/Library/Caches/alexandria)."
}

main() {
  parse_args "$@"
  if [ "$ACTION" = install ]; then check_release_url; fi
  detect_platform
  case "$ACTION-$OS" in
    install-linux) install_linux ;;
    install-darwin) install_darwin ;;
    uninstall-linux) uninstall_linux ;;
    uninstall-darwin) uninstall_darwin ;;
  esac
}

main "$@"
