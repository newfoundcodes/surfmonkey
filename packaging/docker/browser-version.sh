#!/usr/bin/env bash
# browser-version.sh [LOCKFILE]: print the Chromium version that the embedded
# browser is pinned to, as key=value lines for $GITHUB_OUTPUT:
#
#   version=158.0.8127.36   the exact build
#   minor=158.0             Chrome's major.minor (the minor is always 0)
#   major=158
#
# The docker workflow turns these into the chromium-<minor> and
# chromium-<version> image tags of the variants that embed the browser.
# It stops with a message when the version is missing or is not four
# dot-separated numbers, so a malformed lock file never produces a tag.
set -euo pipefail

lock="${1:-internal/bundled/browsers.lock.json}"

if [[ ! -f "$lock" ]]; then
  echo "browser-version: ${lock} not found" >&2
  exit 1
fi
if ! command -v jq >/dev/null 2>&1; then
  echo "browser-version: jq is required" >&2
  exit 1
fi

version="$(jq -er '.version' "$lock" 2>/dev/null)" || {
  echo "browser-version: ${lock} has no \"version\" field" >&2
  exit 1
}
if [[ ! "$version" =~ ^([0-9]+)\.([0-9]+)\.[0-9]+\.[0-9]+$ ]]; then
  echo "browser-version: \"${version}\" in ${lock} is not a Chromium version (expected MAJOR.MINOR.BUILD.PATCH)" >&2
  exit 1
fi

echo "version=${version}"
echo "minor=${BASH_REMATCH[1]}.${BASH_REMATCH[2]}"
echo "major=${BASH_REMATCH[1]}"
