#!/usr/bin/env bash
# Cross-compiles surfmonkey for the supported platforms into ./dist. Each
# binary embeds the Chromium build pinned in internal/bundled/browsers.lock.json
# (downloaded on demand); set SLIM=1 to build without the embedded browser.
# Usage: [SLIM=1] scripts/build.sh [version] [platform ...]
#        scripts/build.sh --list [platform ...]
#
# The platforms are the ones of scripts/platforms, the one list that the
# workflows and the tools read as well. A platform is os/arch, or a name for
# several: all, embedded (what a build with no platform builds), slim (the ones
# that have no browser to embed, which are built without it whatever SLIM is)
# or an operating system (darwin, windows, ...). --list prints the os/arch of
# what the names stand for and builds nothing.
#
# The binary is reproducible: the date it carries is the time of the commit
# (SOURCE_DATE_EPOCH, see scripts/source-date.sh) and not the time of the build,
# and -trimpath keeps the folder of the checkout out of it, so the same commit
# built with the same Go gives the same bytes anywhere. tools/repro checks it.
set -euo pipefail
cd "$(dirname "$0")/.."

PLATFORMS=scripts/platforms
# platforms prints the os/arch of the platforms of the list that a name stands for.
platforms() {
  awk -v want="$1" '
    { sub(/\r$/, "") }
    /^[ \t]*(#|$)/ { next }
    { split($1, p, "/") }
    want == "all" || want == $1 || want == $2 || want == p[1] { print $1 }
  ' "$PLATFORMS"
}
# kind_of prints what the build of an os/arch carries, embedded or slim.
kind_of() {
  awk -v want="$1" '{ sub(/\r$/, "") } $1 == want { print $2 }' "$PLATFORMS"
}
# expand prints the os/arch that the names stand for, each once.
expand() {
  local name found
  for name in "$@"; do
    found="$(platforms "$name")"
    if [ -z "$found" ]; then
      echo "build.sh: $name is not a platform of $PLATFORMS (an os/arch, all, embedded, slim or an operating system)" >&2
      exit 2
    fi
    echo "$found"
  done | awk '!seen[$0]++'
}

if [ "${1:-}" = "--list" ]; then
  shift
  if [ $# -eq 0 ]; then set -- all; fi
  expand "$@"
  exit 0
fi

VERSION="${1:-$(git describe --tags --always --dirty 2>/dev/null | sed 's/^v//' || echo 0.0.0-dev)}"
shift || true
if [ $# -eq 0 ]; then set -- embedded; fi
expanded="$(expand "$@")"
TARGETS=()
while IFS= read -r line; do
  TARGETS+=("$line")
done <<< "$expanded"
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
  if [ "${SLIM:-}" != "1" ] && [ "$(kind_of "$target")" = "embedded" ]; then
    go run ./tools/bundle fetch --os "$os" --arch "$arch" --flavor "${FLAVOR:-chrome-headless-shell}"
    tags=(-tags bundled)
  fi
  echo "building ${target} -> ${bin}"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath ${tags[@]+"${tags[@]}"} -ldflags "$LDFLAGS" -o "$bin" ./cmd/surfmonkey
done
echo "version ${VERSION} built into dist/"
