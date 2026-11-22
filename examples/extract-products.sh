#!/usr/bin/env bash
# title: Extract a list of products as JSON
# group: Extraction
# summary: Turn a repeated structure on a page into records, with a number pulled out of the price.
# endpoints: POST /api/v1/extract
#
# `root` selects the container of one record and every field is looked up inside it,
# so a field that is missing in one card does not shift the rest. `attribute` reads
# an attribute of the element (relative links come back absolute), `xpath` can reach
# an attribute of the container itself, `regex` keeps the part you want, and
# `default` stands in when nothing matches. `blockResourceTypes` skips the
# images, fonts and media, which a scrape does not need and which make it slow. A page
# that matches nothing is not an error to the API, it is an empty list, and an empty
# list is almost always a selector that stopped matching, so the script treats it as one.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

URL=${URL:-$SITE/products}

post /api/v1/extract "$(jq -n --arg url "$URL" '{
  url: $url,
  root: ".product",
  fields: [
    {name: "sku", xpath: "./@data-sku"},
    {name: "name", selector: ".name"},
    {name: "url", selector: ".name", attribute: "href"},
    {name: "price", selector: ".price", regex: "([0-9.]+)"},
    {name: "stock", selector: ".stock", default: "unknown"}
  ],
  blockResourceTypes: ["Image", "Font", "Media"]
}')" | jq '.items' >"$OUT/products.json"

if [ "$(jq length "$OUT/products.json")" -eq 0 ]; then
  echo "no .product element on $URL: has the page changed?" >&2
  exit 1
fi
echo "wrote $OUT/products.json: $(jq length "$OUT/products.json") products"
jq -r '.[:3][] | "  \(.sku)  \(.name)  \(.price)  \(.stock)"' "$OUT/products.json"
