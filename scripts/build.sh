#!/usr/bin/env bash
# Cross-compiles surfmonkey for every supported platform into ./dist.
# Usage: scripts/build.sh [version] [os/arch ...]
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${1:-$(git describe --tags --always --dirty 2>/dev/null | sed 's/^v//' || echo 0.0.0-dev)}"
shift || true
TARGETS=("$@")
if [ ${#TARGETS[@]} -eq 0 ]; then
  TARGETS=(linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64)
fi
COMMIT="$(git rev-parse --short HEAD 2>/dev/null || echo unknown)"
DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
LDFLAGS="-s -w -X github.com/newfoundcodes/surfmonkey/internal/version.Version=${VERSION} -X github.com/newfoundcodes/surfmonkey/internal/version.Commit=${COMMIT} -X github.com/newfoundcodes/surfmonkey/internal/version.Date=${DATE} -X github.com/newfoundcodes/surfmonkey/internal/version.BuiltBy=${BUILT_BY:-script}"
for target in "${TARGETS[@]}"; do
  os="${target%/*}"
  arch="${target#*/}"
  out="dist/surfmonkey-${os}-${arch}"
  bin="${out}/surfmonkey"
  [ "$os" = "windows" ] && bin="${bin}.exe"
  mkdir -p "$out"
  echo "building ${target} -> ${bin}"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags "$LDFLAGS" -o "$bin" ./cmd/surfmonkey
done
echo "version ${VERSION} built into dist/"
