#!/usr/bin/env bash
# title: Screenshot as a phone in dark mode
# group: Capture
# summary: What an iPhone sees when its owner prefers a dark theme.
# endpoints: POST /api/v1/screenshot, GET /api/v1/reference/devices
#
# `device` applies a preset: the screen size, pixel ratio, user agent and touch
# input of a real device, so responsive layouts and device checks behave as they
# would there. `colorScheme` switches `prefers-color-scheme`, which is how sites
# decide to draw their dark theme. List the presets with `GET /api/v1/reference/devices`.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

URL=${URL:-$SITE/}
PHONE=${PHONE:-iPhone 14 Pro}

post /api/v1/screenshot "$(jq -n --arg url "$URL" --arg device "$PHONE" '{
  url: $url,
  device: $device,
  colorScheme: "dark",
  fullPage: true,
  format: "jpeg",
  quality: 85
}')" >"$OUT/phone-dark.jpg"

echo "wrote $OUT/phone-dark.jpg ($PHONE)"
