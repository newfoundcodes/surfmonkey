#!/usr/bin/env bash
# title: Page weight and request budget
# group: Speed and auditing
# summary: Record the network of a page load, list the heaviest and slowest requests and fail the build when a budget is exceeded.
# endpoints: POST /api/v1/har, POST /api/v1/performance
#
# The HAR is the same file Chrome's network panel exports: save it, open it with
# "Import HAR" in DevTools, or feed it to any HAR tool. The checks below are the part you
# own: how many requests, how many kilobytes, how long until the load event, how many
# requests failed. Run it on every deploy and a page that quietly doubled in weight
# turns the build red the day it happens instead of the day somebody notices.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

URL=${URL:-$SITE/tracked}
MAX_REQUESTS=${MAX_REQUESTS:-20}
MAX_KB=${MAX_KB:-500}
MAX_LOAD_MS=${MAX_LOAD_MS:-3000}

body=$(jq -n --arg url "$URL" '{url: $url, waitUntil: "networkidle"}')

post /api/v1/har "$body" | jq .har >"$OUT/page.har"
echo "wrote $OUT/page.har (open it in DevTools with Import HAR)"

echo
echo "heaviest requests:"
jq -r '.log.entries | sort_by(-.response.content.size)[:5][] | "  \(.response.content.size) B\t\(._resourceType)\t\(.request.url)"' "$OUT/page.har"
echo "slowest requests:"
jq -r '.log.entries | sort_by(-.time)[:5][] | "  \(.time | round) ms\t\(._resourceType)\t\(.request.url)"' "$OUT/page.har"
echo

requests=$(jq '.log.entries | length' "$OUT/page.har")
kilobytes=$(jq '[.log.entries[].response.content.size] | add / 1024 | ceil' "$OUT/page.har")
errors=$(jq '[.log.entries[] | select(.response.status >= 400)] | length' "$OUT/page.har")
load=$(post /api/v1/performance "$body" | jq '.performance.timing.loadEventMs | round')

failed=0
check() { # name, actual, budget, unit
  if [ "$2" -gt "$3" ]; then
    echo "FAIL  $1: $2 $4 (budget $3)" >&2
    failed=1
  else
    echo "ok    $1: $2 $4 (budget $3)"
  fi
}
check "requests" "$requests" "$MAX_REQUESTS" "requests"
check "weight" "$kilobytes" "$MAX_KB" "KB"
check "load event" "$load" "$MAX_LOAD_MS" "ms"
check "failed requests" "$errors" 0 "requests"
exit "$failed"
