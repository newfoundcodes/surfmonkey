#!/usr/bin/env bash
# title: Log in and capture the page behind it
# group: Sessions and logins
# summary: Fill in a login form, check that it worked and screenshot the account page, all in one request.
# endpoints: POST /api/v1/automate
#
# `automate` opens a fresh page, runs the steps in order and returns what each
# one did. The `assert` step turns "did we land on the account page?" into a
# failure with your own message instead of a screenshot of an error page. A step that
# fails fails the whole request (HTTP 422) and the error names the step, so the script
# needs no error handling of its own. `finalScreenshot` is taken after the last step
# and comes back as base64. Nothing is kept afterwards: the page and its cookies are
# gone when the request ends.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

LOGIN_USER=${LOGIN_USER:-demo}
LOGIN_PASSWORD=${LOGIN_PASSWORD:-secret}

response=$(post /api/v1/automate "$(jq -n --arg site "$SITE" --arg user "$LOGIN_USER" --arg password "$LOGIN_PASSWORD" '{
  url: ($site + "/login"),
  steps: [
    {type: "fill", selector: "#username", value: $user},
    {type: "fill", selector: "#password", value: $password},
    {type: "click", selector: "#login", waitForNavigation: true},
    {type: "assert", expression: "location.pathname === \"/account\"", message: "the login did not reach the account page"},
    {type: "extract", name: "orders", root: "#orders .order", fields: [
      {name: "id", selector: ".id"},
      {name: "total", selector: ".total", regex: "([0-9.]+)"}
    ]}
  ],
  finalScreenshot: {fullPage: true}
}')")

jq -r .screenshot.data <<<"$response" | base64 --decode >"$OUT/account.png"
jq '.steps[] | select(.name == "orders") | .result.items' <<<"$response" >"$OUT/orders.json"

echo "wrote $OUT/account.png and $OUT/orders.json ($(jq length "$OUT/orders.json") orders)"
