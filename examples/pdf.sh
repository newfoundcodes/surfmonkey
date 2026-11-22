#!/usr/bin/env bash
# title: Print a page to PDF with page numbers
# group: Documents
# summary: A4 with margins, a running header and "page 1 of 3" in the footer.
# endpoints: POST /api/v1/pdf
#
# The header and footer are small HTML templates; Chromium fills in the
# `title`, `date`, `pageNumber` and `totalPages` elements. `printBackground`
# keeps the page's colours, which a browser leaves out of a print by default.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

URL=${URL:-$SITE/article}

post /api/v1/pdf "$(jq -n --arg url "$URL" '{
  url: $url,
  format: "A4",
  margin: "20mm",
  printBackground: true,
  displayHeaderFooter: true,
  headerTemplate: "<div style=\"font-size:9px;width:100%;text-align:right;padding-right:20mm\"><span class=\"title\"></span></div>",
  footerTemplate: "<div style=\"font-size:9px;width:100%;text-align:center\">Page <span class=\"pageNumber\"></span> of <span class=\"totalPages\"></span></div>"
}')" >"$OUT/article.pdf"

echo "wrote $OUT/article.pdf"
