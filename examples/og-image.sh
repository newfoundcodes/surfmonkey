#!/usr/bin/env bash
# title: Social card image from HTML
# group: Capture
# summary: A 1200 by 630 PNG for Open Graph and Twitter cards, drawn from a template and the title of a post.
# endpoints: POST /api/v1/screenshot
#
# Draw the card in HTML and CSS, then take a screenshot of exactly the card: the
# `viewport` is the size of the image and `html` is the page. The title goes in
# as `templateData`, so any text is escaped. `fonts` can carry the brand's own
# typefaces when the server does not have them installed.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

CARD_TITLE=${CARD_TITLE:-How headless browsers render pages}
CARD_AUTHOR=${CARD_AUTHOR:-Ada Lovelace}

read -r -d '' CARD <<'HTML' || true
<!doctype html>
<style>
  html, body { margin: 0; width: 1200px; height: 630px; }
  body { display: flex; flex-direction: column; justify-content: space-between; box-sizing: border-box;
         padding: 72px; font: 700 64px/1.15 "Helvetica Neue", Arial, sans-serif; color: #fff;
         background: linear-gradient(135deg, #1f3a5f, #3f6fb5); }
  .site { font: 600 28px/1 "Helvetica Neue", Arial, sans-serif; letter-spacing: .04em; opacity: .85; }
  .by { font: 400 32px/1 "Helvetica Neue", Arial, sans-serif; opacity: .9; }
</style>
<div class="site">SURFMONKEY</div>
<div>{{ .title }}</div>
<div class="by">{{ .author }}</div>
HTML

post /api/v1/screenshot "$(jq -n --arg html "$CARD" --arg title "$CARD_TITLE" --arg author "$CARD_AUTHOR" '{
  html: $html,
  templateData: {title: $title, author: $author},
  viewport: {width: 1200, height: 630},
  format: "png"
}')" >"$OUT/og-image.png"

echo "wrote $OUT/og-image.png"
