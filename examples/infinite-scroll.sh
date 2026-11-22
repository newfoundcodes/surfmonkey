#!/usr/bin/env bash
# title: Scrape an infinite scroll
# group: Extraction
# summary: Scroll to the bottom until nothing new loads, then read every post.
# endpoints: POST /api/v1/sessions, POST …/pages/{pageId}/actions, POST …/pages/{pageId}/dom/extract
#
# The step language has no loops on purpose, so the loop lives in the script: scroll
# to the bottom, wait until more items than before exist (the wait is `optional`, so
# running out of items is not an error), and count. When the count stops growing the
# feed is complete and one `extract` reads all of it. Waiting for the items, not for
# a number of seconds, is what keeps this fast on a fast page and correct on a slow one.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

URL=${URL:-$SITE/feed}
ITEM_SELECTOR=${ITEM_SELECTOR:-.post}
MAX_ROUNDS=${MAX_ROUNDS:-30}

created=$(post /api/v1/sessions "$(jq -n --arg url "$URL" '{url: $url, openPage: true}')")
session=$(jq -r .session.id <<<"$created")
page=$(jq -r .page.id <<<"$created")
trap 'delete "/api/v1/sessions/$session" >/dev/null 2>&1 || true' EXIT
pagePath=/api/v1/sessions/$session/pages/$page

count=0
for round in $(seq 1 "$MAX_ROUNDS"); do
  result=$(post "$pagePath/actions" "$(jq -n --arg item "$ITEM_SELECTOR" --argjson count "$count" '{steps: [
    {type: "scrollToBottom"},
    {type: "wait", function: ("document.querySelectorAll(\"" + $item + "\").length > " + ($count | tostring)), timeout: 4000, optional: true},
    {type: "evaluate", expression: ("document.querySelectorAll(\"" + $item + "\").length")}
  ]}')")
  now=$(jq '.steps[-1].result.result' <<<"$result")
  echo "round $round: $now items"
  if [ "$now" -le "$count" ]; then
    break
  fi
  count=$now
done

post "$pagePath/dom/extract" "$(jq -n --arg item "$ITEM_SELECTOR" '{root: $item, fields: [
  {name: "title", selector: ".title"},
  {name: "body", selector: ".body"}
]}')" | jq .items >"$OUT/posts.json"

if [ "$(jq length "$OUT/posts.json")" -eq 0 ]; then
  echo "no $ITEM_SELECTOR element on $URL: has the page changed?" >&2
  exit 1
fi
echo "wrote $OUT/posts.json: $(jq length "$OUT/posts.json") posts"
