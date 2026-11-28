#!/usr/bin/env bash
# Cross-compiles surfmonkey for every supported platform into ./dist. Each
# binary embeds the Chromium build pinned in internal/bundled/browsers.lock.json
# (downloaded on demand); set SLIM=1 to build without the embedded browser.
# Usage: [SLIM=1] scripts/build.sh [version] [os/arch ...]
#
# The binary is reproducible: the date it carries is the time of the commit
# (SOURCE_DATE_EPOCH, see scripts/source-date.sh) and not the time of the build,
# and -trimpath keeps the folder of the checkout out of it, so the same commit
# built with the same Go gives the same bytes anywhere. tools/repro checks it.
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${1:-$(git describe --tags --always --dirty 2>/dev/null | sed 's/^v//' || echo 0.0.0-dev)}"
shift || true
TARGETS=("$@")
if [ ${#TARGETS[@]} -eq 0 ]; then
  TARGETS=(linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64)
fi
# The first 12 characters of the hash and not git's --short, whose length grows with the number of objects in the repository: a
# shallow checkout and a full one would name the same commit differently, and the binaries would differ in those characters.
COMMIT="$(git rev-parse HEAD 2>/dev/null | cut -c1-12 || echo unknown)"
DATE="$(scripts/source-date.sh)"
LDFLAGS="-s -w -X github.com/newfoundcodes/surfmonkey/internal/version.Version=${VERSION} -X github.com/newfoundcodes/surfmonkey/internal/version.Commit=${COMMIT} -X github.com/newfoundcodes/surfmonkey/internal/version.Date=${DATE} -X github.com/newfoundcodes/surfmonkey/internal/version.BuiltBy=${BUILT_BY:-script}"
for target in "${TARGETS[@]}"; do
  os="${target%/*}"
  arch="${target#*/}"
  out="dist/surfmonkey-${os}-${arch}"
  bin="${out}/surfmonkey"
  [ "$os" = "windows" ] && bin="${bin}.exe"
  mkdir -p "$out"
  tags=()
  if [ "${SLIM:-}" != "1" ]; then
    go run ./tools/bundle fetch --os "$os" --arch "$arch" --flavor "${FLAVOR:-chrome-headless-shell}"
    tags=(-tags bundled)
  fi
  echo "building ${target} -> ${bin}"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath ${tags[@]+"${tags[@]}"} -ldflags "$LDFLAGS" -o "$bin" ./cmd/surfmonkey
done
echo "version ${VERSION} built into dist/"
