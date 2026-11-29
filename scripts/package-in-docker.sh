#!/usr/bin/env bash
# Runs `make package` for Linux inside ubuntu:24.04, the release runner's
# system, so the binary links the same glibc, GTK 4 and WebKitGTK 6.0 as a
# release. Useful on a newer distribution, whose glibc an older one lacks,
# and before scripts/test-install.sh. Go comes from the official golang
# image of go.mod's version; the module cache is this machine's (read-only).
# dist/ is written as the current user.
#
#   scripts/package-in-docker.sh [VERSION]
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
IMAGE=${IMAGE:-ubuntu:24.04}
VERSION=${1:-$(git -C "$ROOT" describe --tags --always --dirty 2>/dev/null || echo dev)}
GO_VERSION=$(awk '$1 == "go" { print $2 }' "$ROOT/go.mod")
# Under build/_go: the leading underscore keeps `go ./...` and the linters out.
GOROOT_HOST="$ROOT/build/_go/$GO_VERSION/go"
if [[ ! -x $GOROOT_HOST/bin/go ]]; then
  mkdir -p "$(dirname "$GOROOT_HOST")"
  cid=$(docker create "golang:$GO_VERSION-bookworm")
  docker cp "$cid:/usr/local/go" "$GOROOT_HOST"
  docker rm "$cid" >/dev/null
fi
GOMODCACHE_HOST=$(go env GOMODCACHE)
# A git worktree points at the main repository's .git: mount it at the same
# path so git (and go's VCS stamping) work inside the container.
GIT_COMMON=$(cd "$ROOT" && cd "$(git rev-parse --git-common-dir)" && pwd)

docker run --rm \
  -v "$ROOT:/src" -v "$GIT_COMMON:$GIT_COMMON:ro" -v "$GOROOT_HOST:/goroot:ro" -v "$GOMODCACHE_HOST:/gomod:ro" \
  -e VERSION="$VERSION" -e HOST_UID="$(id -u)" -e HOST_GID="$(id -g)" \
  -w /src "$IMAGE" bash -euc '
    apt-get update -qq
    DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends \
      build-essential pkg-config git ca-certificates libgtk-4-dev libwebkitgtk-6.0-dev >/dev/null
    git config --global --add safe.directory /src
    export PATH=/goroot/bin:$PATH GOROOT=/goroot GOMODCACHE=/gomod GOTOOLCHAIN=local GOCACHE=/tmp/gocache
    VERSION=$VERSION scripts/package.sh
    chown -R "$HOST_UID:$HOST_GID" dist build
  '
