#!/usr/bin/env bash
# title: Monitor a page for changes
# group: Testing and monitoring
# summary: Watch one element, such as a price, and report when its text changes; exit status 1 means "changed".
# endpoints: POST /api/v1/text, POST /api/v1/screenshot
#
# Run it from cron, a CI schedule or a loop. It reads the visible text of one element
# (the whole page changes all the time, a clock or a banner should not wake anyone), compares it
# with what it saw last time and, when it differs, prints the before and after, saves a
# picture of the element and posts to `WEBHOOK` if you set one. The first run only records the value.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

URL=${URL:-$SITE/changing}
WATCH=${WATCH:-#price}
STATE_FILE=${STATE_FILE:-$OUT/monitor-state.txt}

current=$(post /api/v1/text "$(jq -n --arg url "$URL" --arg selector "$WATCH" '{url: $url, selector: $selector}')" | jq -r .content)

if [ ! -f "$STATE_FILE" ]; then
  printf '%s\n' "$current" >"$STATE_FILE"
  echo "watching $WATCH on $URL: now '$current'"
  exit 0
fi

previous=$(cat "$STATE_FILE")
if [ "$current" = "$previous" ]; then
  echo "no change: '$current'"
  exit 0
fi

echo "CHANGED: '$previous' -> '$current'"
printf '%s\n' "$current" >"$STATE_FILE"

post /api/v1/screenshot "$(jq -n --arg url "$URL" --arg selector "$WATCH" '{url: $url, selector: $selector, padding: 12}')" >"$OUT/monitor-changed.png"
echo "saved $OUT/monitor-changed.png"

if [ -n "${WEBHOOK:-}" ]; then
  curl -sS -X POST "$WEBHOOK" -H 'Content-Type: application/json' \
    -d "$(jq -n --arg url "$URL" --arg before "$previous" --arg after "$current" '{text: "\($url) changed: \($before) -> \($after)"}')" >/dev/null
fi
exit 1
