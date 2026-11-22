#!/usr/bin/env bash
# title: Screenshot a full page
# group: Capture
# summary: The whole page as a PNG at twice the resolution, in one request.
# endpoints: POST /api/v1/screenshot
#
# `fullPage` captures the page from top to bottom, not just what fits in the
# window, and `deviceScaleFactor: 2` renders it the way a retina screen would, so
# text stays sharp when the image is shown at half its size. Fonts are waited for
# and animations are switched off, so the same page gives the same picture.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

URL=${URL:-$SITE/}

post /api/v1/screenshot "$(jq -n --arg url "$URL" '{
  url: $url,
  fullPage: true,
  viewport: {width: 1280, height: 800, deviceScaleFactor: 2},
  waitForFonts: true,
  disableAnimations: true
}')" >"$OUT/screenshot.png"

echo "wrote $OUT/screenshot.png"
