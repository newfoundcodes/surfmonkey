#!/usr/bin/env bash
# title: Merge pages and documents into one PDF
# group: Documents
# summary: A cover page, a live page and an appendix printed into a single PDF with its own metadata.
# endpoints: POST /api/v1/pdf/merge, POST /api/v1/pdf/info
#
# Every entry of `documents` is printed with its own options (a URL or HTML, a
# paper size, landscape) and the results are joined in order, so a report can
# mix a generated cover, a page of the application and a wide table without
# running three requests and a PDF tool. `pdf/info` reads the result back.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

URL=${URL:-$SITE/article}

post /api/v1/pdf/merge "$(jq -n --arg url "$URL" '{
  documents: [
    {html: "<div style=\"height:90vh;display:flex;align-items:center;justify-content:center;font:700 40px Arial\">Quarterly report</div>", format: "A4"},
    {url: $url, format: "A4", margin: "20mm", printBackground: true},
    {html: "<h1>Appendix</h1><table border=1 cellpadding=6><tr><th>Metric</th><th>Q3</th><th>Q4</th></tr><tr><td>Pages rendered</td><td>1,204,330</td><td>1,611,902</td></tr></table>", format: "A4", landscape: true}
  ],
  metadata: {title: "Quarterly report", author: "Example Ltd"}
}')" >"$OUT/report.pdf"

# Read the result back: the endpoint takes the PDF itself as the body.
post /api/v1/pdf/info @"$OUT/report.pdf" application/pdf | jq -c '{pages, title, author}'

echo "wrote $OUT/report.pdf"
