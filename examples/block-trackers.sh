#!/usr/bin/env bash
# title: Block ads and trackers
# group: Speed and auditing
# summary: Load a page without the requests that are not for the reader, and see what that saved.
# endpoints: POST /api/v1/har, POST /api/v1/performance, POST /api/v1/screenshot
#
# `blockUrls` takes URL patterns (`*` matches anything) and `blockResourceTypes` whole
# categories such as `Image` or `Font`. A blocked request never leaves the browser, so it
# costs no time and no bandwidth, and the page usually looks the same, only sooner. Blocked
# requests appear in the HAR with status 0, which is how you check that a pattern matches
# what you meant it to. The same two fields work on every one-shot endpoint, so a
# screenshot, a PDF or a scrape can skip the noise too.
#
# The patterns below are written for the fixture, whose "trackers" live on the page's own
# host. For the usual third parties on a real site you do not have to write them:
# `blockPresets: ["no-trackers"]` stops the hosts of advertising, analytics and tracking
# services from a list that comes with Surfmonkey, and `blockPresets: ["fast-text"]` stops
# images, media and fonts, which is all that a request for the text of a page needs to skip.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

URL=${URL:-$SITE/tracked}
BLOCK_URLS=${BLOCK_URLS:-'["*/ads/*","*/track.gif*","*google-analytics.com*","*googletagmanager.com*","*doubleclick.net*"]'}

plain=$(jq -n --arg url "$URL" '{url: $url, waitUntil: "networkidle"}')
blocked=$(jq -n --arg url "$URL" --argjson block "$BLOCK_URLS" '{url: $url, waitUntil: "networkidle", blockUrls: $block}')

measure() { # label, request body: one line of what the page load cost
  local network load
  network=$(post /api/v1/har "$2" | jq -c '.har.log.entries | {
    loaded: (map(select(.response.status > 0)) | length),
    blocked: (map(select(.response.status == 0)) | length),
    bytes: (map(.response.content.size) | add)}')
  load=$(post /api/v1/performance "$2" | jq '.performance.timing.loadEventMs | round')
  printf '%-14s %2d requests loaded, %2d blocked, %5d bytes, load event after %4d ms\n' "$1" \
    "$(jq .loaded <<<"$network")" "$(jq .blocked <<<"$network")" "$(jq .bytes <<<"$network")" "$load"
}

measure "as it comes:" "$plain"
measure "with blocking:" "$blocked"

post /api/v1/screenshot "$(jq -n --argjson request "$blocked" '$request + {fullPage: true}')" >"$OUT/no-trackers.png"
echo "wrote $OUT/no-trackers.png"
