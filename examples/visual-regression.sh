#!/usr/bin/env bash
# title: Visual regression check for CI
# group: Testing and monitoring
# summary: Compare a page with a stored baseline and fail the build when more than a tolerated share of pixels changed.
# endpoints: POST /api/v1/screenshot, POST /api/v1/compare
#
# The first run has no baseline, so it takes one and stops. Every later run captures the
# page the same way, sends the baseline and the new capture to `compare` and exits with 1
# when `diffPercent` is above `MAX_DIFF`, leaving a picture of what changed in `diff.png`.
# Commit the baseline next to your tests; to accept a deliberate change, delete it (or
# run with `UPDATE_BASELINE=1`) and commit the new one. The capture options are what keeps the
# comparison honest: a fixed viewport, no animations, fonts loaded, volatile elements hidden.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

URL=${URL:-$SITE/visual}
BASELINE=${BASELINE:-$OUT/baseline.png}
MAX_DIFF=${MAX_DIFF:-0.1} # percent of pixels allowed to differ

capture=$(jq -n --arg url "$URL" '{
  url: $url,
  fullPage: true,
  viewport: {width: 1280, height: 800, deviceScaleFactor: 1},
  locale: "en-US",
  timezone: "UTC",
  colorScheme: "light",
  disableAnimations: true,
  waitForFonts: true,
  hideSelectors: [".live-clock"],
  waitUntil: "networkidle"
}')

if [ ! -s "$BASELINE" ] || [ "${UPDATE_BASELINE:-}" = 1 ]; then
  mkdir -p "$(dirname "$BASELINE")"
  post /api/v1/screenshot "$capture" >"$BASELINE"
  echo "baseline saved to $BASELINE"
  exit 0
fi

result=$(post /api/v1/compare "$(jq -n --argjson capture "$capture" --rawfile baseline <(base64 <"$BASELINE" | tr -d '\n') '{
  beforeImage: $baseline,
  after: $capture,
  threshold: 0.1,
  ignoreAntialiasing: true,
  includeDiffImage: true
}')")

jq '{match, diffPercent, diffPixels, sizeMismatch, boundingBox}' <<<"$result"
jq -r .diffImage <<<"$result" | base64 --decode >"$OUT/diff.png"

if jq -e --argjson max "$MAX_DIFF" '.diffPercent <= $max and (.sizeMismatch | not)' <<<"$result" >/dev/null; then
  echo "ok: the page matches the baseline (tolerance $MAX_DIFF%)"
else
  echo "FAIL: the page differs from the baseline by more than $MAX_DIFF%; see $OUT/diff.png" >&2
  exit 1
fi
