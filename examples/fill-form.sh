#!/usr/bin/env bash
# title: Fill in and submit a form
# group: Sessions and logins
# summary: Text, a drop-down, a radio button, a checkbox and a submit, then read what the site says back.
# endpoints: POST /api/v1/automate
#
# Each step names the control by a selector and the value to put in it: `fill` for text
# fields, `select` for drop-downs, `click` for radio buttons and `check` for checkboxes.
# `/api/v1/forms` lists the controls of a page with ready-made selectors when you do not
# know them. The last steps check for the thank-you page and read it: a form that appears
# to submit but is rejected shows up as a failed `assert` (the request fails with the
# step named), not as a silent success.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

FORM_NAME=${FORM_NAME:-Ada Lovelace}
FORM_EMAIL=${FORM_EMAIL:-ada@example.com}

response=$(post /api/v1/automate "$(jq -n --arg site "$SITE" --arg name "$FORM_NAME" --arg email "$FORM_EMAIL" '{
  url: ($site + "/form"),
  steps: [
    {type: "fill", selector: "#name", value: $name},
    {type: "fill", selector: "#email", value: $email},
    {type: "select", selector: "#topic", values: ["support"]},
    {type: "click", selector: "input[name=plan][value=pro]"},
    {type: "check", selector: "#newsletter"},
    {type: "fill", selector: "#message", value: "Could you send me the price list?"},
    {type: "click", selector: "#send", waitForNavigation: true},
    {type: "assert", expression: "document.querySelector(\"#thanks\") !== null", message: "the form was not accepted"},
    {type: "text", name: "received", selector: "#received"}
  ],
  finalScreenshot: {fullPage: true}
}')")

jq -r '.steps[] | select(.name == "received") | .result' <<<"$response" | tee "$OUT/form-received.txt"
jq -r .screenshot.data <<<"$response" | base64 --decode >"$OUT/form-submitted.png"
echo "wrote $OUT/form-submitted.png"
