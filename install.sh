#!/bin/sh
# Instalador do Alexandria para Linux e macOS.
#
#   curl -fsSL https://raw.githubusercontent.com/us0p/alexandria-app/main/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/us0p/alexandria-app/main/install.sh | sh -s -- --version v1.2.3
#
# Opções:
#   --version <tag>  instala essa versão (padrão: a mais recente; ou ALEXANDRIA_VERSION)
#   --system         instala para todos os usuários: /opt/alexandria no Linux,
#                    /Applications no macOS (pede sudo)
#   --no-deps        não instala as dependências do sistema (Linux)
#   --uninstall      remove o app; nunca toca nas suas notas, nas pastas
#                    .alexandria/, nas configurações nem no modelo baixado
#   -h, --help       mostra esta ajuda
#
# Ambiente:
#   ALEXANDRIA_VERSION      como --version
#   ALEXANDRIA_RELEASE_URL  base das releases (padrão: https://github.com/us0p/alexandria-app/releases);
#                           os arquivos ficam em <base>/latest/download/<arquivo> e
#                           <base>/download/<tag>/<arquivo>. Útil para testes e espelhos.
#
# Rodar de novo atualiza a instalação. Cada download é conferido contra o
# checksums.txt da release antes de qualquer arquivo ser instalado.
set -eu

APP_ID=io.github.us0p.alexandria
RELEASE_URL=${ALEXANDRIA_RELEASE_URL:-https://github.com/us0p/alexandria-app/releases}
VERSION=${ALEXANDRIA_VERSION:-latest}
ACTION=install
SYSTEM=0
DEPS=1
TMP=""

say() { printf '%s\n' "$*"; }
warn() { printf 'aviso: %s\n' "$*" >&2; }
die() {
  printf 'erro: %s\n' "$*" >&2
  exit 1
}

usage() {
  cat <<'EOF_USAGE'
Instalador do Alexandria para Linux e macOS.

Uso: install.sh [--version <tag>] [--system] [--no-deps] [--uninstall]

  --version <tag>  instala essa versão (padrão: a mais recente; ou ALEXANDRIA_VERSION)
  --system         instala para todos os usuários: /opt/alexandria no Linux,
                   /Applications no macOS (pede sudo)
  --no-deps        não instala as dependências do sistema (Linux)
  --uninstall      remove o app; nunca toca nas suas notas, nas pastas
                   .alexandria/, nas configurações nem no modelo baixado
  -h, --help       mostra esta ajuda

Rodar de novo atualiza a instalação.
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
        [ $# -ge 2 ] || die "--version precisa de uma tag, por exemplo --version v1.2.3"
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
      *) die "opção desconhecida: $1 (veja --help)" ;;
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
      die "no Windows, use o instalador alexandria-windows-<arquitetura>-setup.exe da página de releases: $RELEASE_URL"
      ;;
    *) die "sistema não suportado: $os. O Alexandria roda em Linux, macOS (Apple Silicon) e Windows." ;;
  esac
  case "$machine" in
    x86_64 | amd64) ARCH=amd64 ;;
    aarch64 | arm64) ARCH=arm64 ;;
    i?86 | armv6* | armv7* | armhf | arm | x86)
      die "sistemas de 32 bits não são suportados ($machine). Use um sistema de 64 bits (x86_64 ou arm64)."
      ;;
    *) die "arquitetura não suportada: $machine. Há builds para x86_64 e arm64." ;;
  esac
  if [ "$OS" = linux ] && command -v getconf >/dev/null 2>&1 && [ "$(getconf LONG_BIT 2>/dev/null || echo 64)" = 32 ]; then
    die "sistemas de 32 bits não são suportados (kernel $machine com espaço de usuário de 32 bits)."
  fi
  if [ "$OS" = darwin ] && [ "$ARCH" = amd64 ]; then
    # A shell running under Rosetta on Apple Silicon reports x86_64.
    if [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || echo 0)" = 1 ]; then
      ARCH=arm64
    else
      die "Macs com processador Intel não são suportados: o ONNX Runtime, que o Alexandria usa, não tem build para macOS Intel. É preciso um Mac com Apple Silicon (M1 ou mais recente)."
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
    die "é preciso ser administrador para: $* (instale sudo ou rode como root)"
  fi
}

need_root_notice() {
  if [ "$(id -u)" -ne 0 ]; then
    say "$1"
    say "O sudo pode pedir a sua senha agora."
  fi
}

fetch() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --retry 3 --proto '=https,http' -o "$2" "$1"
  elif command -v wget >/dev/null 2>&1; then
    wget -q -O "$2" "$1"
  else
    die "é preciso curl ou wget para baixar o Alexandria"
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
    die "é preciso sha256sum, shasum ou openssl para conferir o download"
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
  say "Baixando $ASSET ($VERSION)…"
  fetch "$(release_file_url checksums.txt)" "$TMP/checksums.txt" ||
    die "não foi possível baixar checksums.txt de $(release_file_url checksums.txt)"
  fetch "$(release_file_url "$ASSET")" "$TMP/$ASSET" ||
    die "não foi possível baixar $(release_file_url "$ASSET")"
  want=$(awk -v f="$ASSET" '$2 == f || $2 == "*" f { print $1; exit }' "$TMP/checksums.txt")
  [ -n "$want" ] || die "checksums.txt não lista $ASSET; download abortado"
  got=$(sha256_of "$TMP/$ASSET")
  if [ "$got" != "$want" ]; then
    die "o SHA-256 de $ASSET não confere (esperado $want, recebido $got). O arquivo pode estar corrompido ou adulterado; nada foi instalado."
  fi
  say "SHA-256 conferido: $got"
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
    warn "nenhum gerenciador de pacotes conhecido (apt, dnf, zypper, pacman). Instale o GTK 4 e o WebKitGTK 6.0 manualmente."
    return 0
  fi
  missing=""
  for p in $PKGS; do
    pkg_installed "$p" || missing="$missing $p"
  done
  if [ -z "$missing" ]; then
    say "Dependências já instaladas: $PKGS"
    return 0
  fi
  need_root_notice "O Alexandria precisa das bibliotecas do sistema GTK 4 e WebKitGTK 6.0 para abrir a janela. Instalando com $PM:$missing"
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
  [ -x "$TMP/x/alexandria/alexandria" ] || die "o pacote não contém o executável alexandria"
  new_version=$(cat "$TMP/x/alexandria/VERSION" 2>/dev/null || echo "$VERSION")
  if [ -f "$APP_DIR/VERSION" ]; then
    say "Atualizando de $(cat "$APP_DIR/VERSION") para $new_version em $APP_DIR"
  else
    say "Instalando $new_version em $APP_DIR"
  fi
  if [ "$SYSTEM" -eq 1 ]; then
    need_root_notice "A instalação para todos os usuários (--system) escreve em /opt e /usr/local."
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
    warn "o Alexandria foi instalado, mas não abriu. Confira se o GTK 4 e o WebKitGTK 6.0 estão instalados: $APP_DIR/alexandria --version"
  fi
  say "Pronto: $("$APP_DIR/alexandria" --version 2>/dev/null || echo "alexandria $new_version") instalado."
  say "Abra pelo menu de aplicativos ou rode: alexandria"
  case ":$PATH:" in
    *":$BIN_DIR:"*) ;;
    *) say "Dica: $BIN_DIR não está no PATH. Adicione-o ao seu shell para rodar \`alexandria\` no terminal." ;;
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
    need_root_notice "Removendo a instalação para todos os usuários em /opt e /usr/local."
  fi
  remove_link "$BIN_DIR/alexandria" "$APP_DIR"
  run_in_place rm -f "$APPS_DIR/$APP_ID.desktop" "$ICON_DIR/$APP_ID.png"
  run_in_place rm -rf "$APP_DIR"
  refresh_desktop
  say "Removido: $APP_DIR"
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
  if [ "$removed" -eq 0 ]; then say "O Alexandria não está instalado."; fi
  say "Mantidos: suas notas e as pastas .alexandria/ das Libraries, as configurações (${XDG_CONFIG_HOME:-$HOME/.config}/alexandria) e o modelo baixado (${XDG_CACHE_HOME:-$HOME/.cache}/alexandria)."
  say "As bibliotecas GTK 4 e WebKitGTK 6.0 continuam instaladas, pois outros programas podem usá-las."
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
  [ -d "$TMP/x/Alexandria.app" ] || die "o pacote não contém Alexandria.app"
  mkdir -p "$APPS" 2>/dev/null || as_root mkdir -p "$APPS"
  if [ ! -w "$APPS" ]; then
    need_root_notice "Instalar em $APPS precisa de permissão de administrador."
  fi
  if [ -d "$APPS/Alexandria.app" ]; then say "Atualizando $APPS/Alexandria.app"; fi
  mac_run rm -rf "$APPS/Alexandria.app.new"
  mac_run cp -R "$TMP/x/Alexandria.app" "$APPS/Alexandria.app.new"
  mac_run rm -rf "$APPS/Alexandria.app"
  mac_run mv "$APPS/Alexandria.app.new" "$APPS/Alexandria.app"
  # A download through curl is not quarantined, but a copy may be; the app
  # is not notarized yet, so Gatekeeper would block it.
  mac_run xattr -dr com.apple.quarantine "$APPS/Alexandria.app" 2>/dev/null || true
  say "Pronto: $("$APPS/Alexandria.app/Contents/MacOS/alexandria" --version 2>/dev/null || echo Alexandria) instalado em $APPS."
  say "Abra pelo Launchpad ou rode: open \"$APPS/Alexandria.app\""
}

uninstall_darwin() {
  removed=0
  for APPS in "$HOME/Applications" /Applications; do
    if [ -d "$APPS/Alexandria.app" ]; then
      mac_run rm -rf "$APPS/Alexandria.app"
      say "Removido: $APPS/Alexandria.app"
      removed=1
    fi
  done
  if [ "$removed" -eq 0 ]; then say "O Alexandria não está instalado."; fi
  say "Mantidos: suas notas e as pastas .alexandria/ das Libraries, as configurações e o modelo baixado (em ~/Library/Application Support/alexandria e ~/Library/Caches/alexandria)."
}

main() {
  parse_args "$@"
  detect_platform
  case "$ACTION-$OS" in
    install-linux) install_linux ;;
    install-darwin) install_darwin ;;
    uninstall-linux) uninstall_linux ;;
    uninstall-darwin) uninstall_darwin ;;
  esac
}

main "$@"
