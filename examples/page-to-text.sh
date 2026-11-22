#!/usr/bin/env bash
# title: Read a page as text for a language model
# group: Extraction
# summary: The title, the description and the visible text of a page after its scripts ran, as one Markdown file.
# endpoints: POST /api/v1/render
#
# `render` loads the page once and returns the parts you ask for: here the visible text
# (what a reader would see, with the line breaks of the layout) and the metadata. A
# `remove` step runs first and takes the navigation, sidebars and footer out of the
# document, so the text is the article and not the site around it. That is the shape
# language-model pipelines want, from one page load.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

URL=${URL:-$SITE/article}
REMOVE=${REMOVE:-header nav footer aside}

post /api/v1/render "$(jq -n --arg url "$URL" --arg remove "$REMOVE" '{
  url: $url,
  include: ["text", "metadata"],
  actions: [{type: "remove", selectors: ($remove | split(" "))}],
  blockResourceTypes: ["Image", "Font", "Media"]
}')" >"$OUT/page.json"

jq -r '"# \(.metadata.title // "Untitled")\n\n" + (if .metadata.description != "" then "> \(.metadata.description)\n\n" else "" end) + .text' \
  "$OUT/page.json" >"$OUT/page.md"

echo "wrote $OUT/page.md ($(wc -w <"$OUT/page.md" | tr -d ' ') words)"
