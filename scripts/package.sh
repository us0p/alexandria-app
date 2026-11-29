#!/usr/bin/env bash
# Builds the release package of Alexandria for one platform into dist/:
#
#   linux   dist/alexandria-linux-<arch>.tar.gz     binary, ONNX Runtime, icon, .desktop, licenses/
#   darwin  dist/alexandria-darwin-arm64.zip        Alexandria.app (ad-hoc signed by default)
#   windows dist/alexandria-windows-<arch>-setup.exe NSIS installer with the WebView2 bootstrapper
#
# `make package` runs it for the current platform, locally and in
# .github/workflows/release.yml, so both build the same thing.
#
# Settings (environment):
#   VERSION              release tag stamped into the binary (default: git describe)
#   GOOS, GOARCH         target platform (default: this machine's)
#   CC                   C compiler for cgo, e.g. a cross compiler
#   DIST                 output folder (default: dist)
#   GO_WINRES            go-winres binary, for the Windows icon and manifest (Windows only)
#   MAKENSIS             makensis binary (default: makensis)
#   MACOS_SIGN_IDENTITY  codesign identity (default "-": ad-hoc, no account needed)
#   WINDOWS_SIGN_CMD     command that signs the file given as its last argument;
#                        unset leaves the Windows files unsigned
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

GOOS=${GOOS:-$(go env GOOS)}
GOARCH=${GOARCH:-$(go env GOARCH)}
DIST=${DIST:-dist}
MAKENSIS=${MAKENSIS:-makensis}
MACOS_SIGN_IDENTITY=${MACOS_SIGN_IDENTITY:--}
WINDOWS_SIGN_CMD=${WINDOWS_SIGN_CMD:-}
VERSION=${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}
PLATFORM="$GOOS-$GOARCH"
BUILD="build/package/$PLATFORM"
ORT="build/ort/$PLATFORM"

log() { printf '==> %s\n' "$*" >&2; }
die() { printf 'package: %s\n' "$*" >&2; exit 1; }

case "$PLATFORM" in
  linux-amd64 | linux-arm64 | darwin-arm64 | windows-amd64 | windows-arm64) ;;
  darwin-amd64) die "Intel Macs are not supported: ONNX Runtime ships no macOS x64 build" ;;
  *) die "unsupported platform $PLATFORM" ;;
esac

# numeric_version turns a tag like v1.2.3-rc.1 into 1.2.3, the form
# Info.plist, the Windows version resource and NSIS need.
numeric_version() {
  local v=${1#v}
  v=${v%%[-+]*}
  if [[ $v =~ ^[0-9]+(\.[0-9]+){0,2}$ ]]; then
    while [[ $(tr -cd . <<<"$v" | wc -c) -lt 2 ]]; do v="$v.0"; done
    printf '%s\n' "$v"
  else
    printf '0.0.0\n'
  fi
}
NUMERIC=$(numeric_version "$VERSION")

# native_path gives a path a Windows program (makensis.exe) understands
# when running under Git Bash; elsewhere it is unchanged.
native_path() {
  if command -v cygpath >/dev/null 2>&1; then cygpath -w "$1"; else printf '%s\n' "$1"; fi
}

sign_windows() {
  if [[ -n $WINDOWS_SIGN_CMD ]]; then
    log "signing $1"
    # The command is configured by the workflow; word splitting is intended.
    # shellcheck disable=SC2086
    $WINDOWS_SIGN_CMD "$1"
  fi
}

rm -rf "$BUILD"
mkdir -p "$BUILD" "$DIST"

log "ONNX Runtime $PLATFORM (pinned, checksum verified)"
# embedmodel runs on this machine, whatever the target.
env -u GOOS -u GOARCH -u CC -u CXX go run ./cmd/embedmodel -runtime-only -goos "$GOOS" -goarch "$GOARCH" \
  -dir "$ORT" -archive-dir build/ort/cache

LIB=libonnxruntime.so
EXE=alexandria
LDFLAGS="-s -w -X github.com/us0p/alexandria-app/internal/version.Version=$VERSION"
case "$GOOS" in
  darwin) LIB=libonnxruntime.dylib ;;
  windows)
    LIB=onnxruntime.dll
    EXE=alexandria.exe
    LDFLAGS="$LDFLAGS -H windowsgui"
    ;;
esac

SYSO=""
if [[ $GOOS == windows ]]; then
  [[ -n ${GO_WINRES:-} ]] || die "GO_WINRES is required for Windows (make package sets it)"
  log "Windows icon, manifest and version resource"
  SYSO="cmd/alexandria/rsrc_windows_$GOARCH.syso"
  "$GO_WINRES" make --in packaging/windows/winres.json --arch "$GOARCH" \
    --out cmd/alexandria/rsrc --product-version "$NUMERIC.0" --file-version "$NUMERIC.0"
fi
cleanup() { if [[ -n $SYSO ]]; then rm -f "$SYSO"; fi; }
trap cleanup EXIT

log "building $EXE $VERSION for $PLATFORM"
CGO_ENABLED=1 GOOS=$GOOS GOARCH=$GOARCH go build -trimpath -tags production \
  -ldflags "$LDFLAGS" -o "$BUILD/bin/$EXE" ./cmd/alexandria

# licenses copies Alexandria's own MIT license (LICENSE) next to the
# third-party notices it bundles: ONNX Runtime (MIT) and IBM Plex (OFL).
licenses() {
  mkdir -p "$1"
  cp LICENSE "$1/Alexandria-LICENSE.txt"
  cp packaging/licenses/* "$1/"
  cp internal/web/static/fonts/OFL.txt "$1/IBMPlex-OFL.txt"
}

case "$GOOS" in
  linux)
    APPDIR="$BUILD/alexandria"
    mkdir -p "$APPDIR"
    mv "$BUILD/bin/$EXE" "$APPDIR/$EXE"
    cp "$ORT/$LIB" "$APPDIR/$LIB"
    cp packaging/icons/alexandria.png "$APPDIR/io.github.us0p.alexandria.png"
    cp packaging/linux/io.github.us0p.alexandria.desktop "$APPDIR/"
    licenses "$APPDIR/licenses"
    printf '%s\n' "$VERSION" >"$APPDIR/VERSION"
    OUT="$DIST/alexandria-linux-$GOARCH.tar.gz"
    tar -C "$BUILD" --owner=0 --group=0 --numeric-owner -czf "$OUT" alexandria
    ;;
  darwin)
    APP="$BUILD/Alexandria.app"
    mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Frameworks" "$APP/Contents/Resources"
    mv "$BUILD/bin/$EXE" "$APP/Contents/MacOS/$EXE"
    cp "$ORT/$LIB" "$APP/Contents/Frameworks/$LIB"
    cp packaging/icons/alexandria.icns "$APP/Contents/Resources/alexandria.icns"
    licenses "$APP/Contents/Resources/licenses"
    sed "s/@VERSION@/$NUMERIC/g" packaging/darwin/Info.plist >"$APP/Contents/Info.plist"
    if command -v codesign >/dev/null 2>&1; then
      log "codesign ($MACOS_SIGN_IDENTITY)"
      opts=(--force --sign "$MACOS_SIGN_IDENTITY")
      if [[ $MACOS_SIGN_IDENTITY != "-" ]]; then opts+=(--options runtime --timestamp); fi
      # Sign the library first, then the bundle around it.
      codesign "${opts[@]}" "$APP/Contents/Frameworks/$LIB"
      codesign "${opts[@]}" "$APP"
      codesign --verify --strict --verbose=2 "$APP"
    else
      log "codesign not found: the bundle is not signed (only a Mac can sign it)"
    fi
    OUT="$DIST/alexandria-darwin-arm64.zip"
    rm -f "$OUT"
    if command -v ditto >/dev/null 2>&1; then
      ditto -c -k --sequesterRsrc --keepParent "$APP" "$OUT"
    else
      (cd "$BUILD" && zip -qry "$ROOT/$OUT" Alexandria.app)
    fi
    ;;
  windows)
    STAGE="$BUILD/stage"
    mkdir -p "$STAGE"
    mv "$BUILD/bin/$EXE" "$STAGE/$EXE"
    cp "$ORT/$LIB" "$STAGE/$LIB"
    licenses "$STAGE/licenses"
    sign_windows "$STAGE/$EXE"
    WAILS_DIR=$(go list -m -f '{{.Dir}}' github.com/wailsapp/wails/v3)
    WEBVIEW2="$WAILS_DIR/internal/commands/webview2/MicrosoftEdgeWebview2Setup.exe"
    [[ -f $WEBVIEW2 ]] || die "WebView2 bootstrapper not found at $WEBVIEW2"
    OUT="$DIST/alexandria-windows-$GOARCH-setup.exe"
    command -v "$MAKENSIS" >/dev/null 2>&1 || die "makensis not found: install NSIS 3"
    nsis_args=(-V2 "-DVERSION=$NUMERIC" "-DARCH=$GOARCH"
      "-DSTAGE=$(native_path "$ROOT/$STAGE")"
      "-DWEBVIEW2=$(native_path "$WEBVIEW2")"
      "-DOUTFILE=$(native_path "$ROOT/$OUT")")
    if [[ -n $WINDOWS_SIGN_CMD ]]; then nsis_args+=("-DSIGN_CMD=$WINDOWS_SIGN_CMD \"%1\""); fi
    log "NSIS installer"
    "$MAKENSIS" "${nsis_args[@]}" "$(native_path "$ROOT/packaging/windows/alexandria.nsi")"
    ;;
esac

log "done: $OUT"
printf '%s\n' "$OUT"
