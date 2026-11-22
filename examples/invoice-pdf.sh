#!/usr/bin/env bash
# title: Invoice PDF from a template
# group: Documents
# summary: An HTML template and a JSON document in, a PDF out; the data is escaped for you.
# endpoints: POST /api/v1/pdf
#
# Keep the layout in `templates/invoice.html` and send it with the data of one
# invoice as `templateData`. The server fills it in as a Go `html/template`, so a
# customer called `Ada <Lovelace> & Co` cannot break the markup, and
# `templateStrict` turns a misspelt field into an error instead of an empty cell.
# The helpers `money`, `date` and `mul` format the numbers and dates.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

INVOICE_TEMPLATE=${INVOICE_TEMPLATE:-$HERE/templates/invoice.html}
INVOICE_DATA=${INVOICE_DATA:-$HERE/templates/invoice.json}

post /api/v1/pdf "$(jq -n --rawfile html "$INVOICE_TEMPLATE" --slurpfile data "$INVOICE_DATA" '{
  html: $html,
  templateData: $data[0],
  templateStrict: true,
  format: "A4",
  margin: "20mm",
  printBackground: true,
  metadata: {title: ("Invoice " + $data[0].number), author: "Example Ltd"}
}')" >"$OUT/invoice.pdf"

echo "wrote $OUT/invoice.pdf"
