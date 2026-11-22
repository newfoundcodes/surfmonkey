#!/usr/bin/env bash
# title: Scrape a page that draws itself with JavaScript
# group: Extraction
# summary: Wait for the content to exist, not for a fixed number of seconds, and read it once it does.
# endpoints: POST /api/v1/extract
#
# A single-page app sends an empty shell and builds the page afterwards, so reading the
# document at the `load` event finds nothing. Sleeping "long enough" is slow when the app is
# quick and wrong when it is not. Say what you are waiting for instead: `waitForSelector`
# (an element exists, add `waitForVisible` to require it on screen), `waitForFunction` (any
# JavaScript expression becomes true) or `waitForUrl` (a client-side route changed the
# address). The first request below shows the empty result you get without a wait.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

URL=${URL:-$SITE/spa}
READY_SELECTOR=${READY_SELECTOR:-#ready}

read_items() { # extra request fields as JSON
  post /api/v1/extract "$(jq -n --arg url "$URL" --argjson extra "$1" '{
    url: $url,
    root: "#list .item",
    fields: [{name: "text", xpath: "."}]
  } + $extra')"
}

echo "without waiting: $(read_items '{"waitUntil": "load"}' | jq .count) items"

read_items "$(jq -n --arg ready "$READY_SELECTOR" '{waitForSelector: $ready}')" | jq .items >"$OUT/spa-items.json"
echo "waiting for $READY_SELECTOR: $(jq length "$OUT/spa-items.json") items"
jq -r '.[].text | "  " + .' "$OUT/spa-items.json"
