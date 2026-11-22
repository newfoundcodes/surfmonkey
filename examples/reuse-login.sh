#!/usr/bin/env bash
# title: Log in once, reuse the login
# group: Sessions and logins
# summary: Save the cookies and local storage of a login to a file and start later sessions already logged in.
# endpoints: POST /api/v1/sessions, POST …/pages/{pageId}/actions, GET …/storage-state, GET …/pages/{pageId}/screenshot, DELETE /api/v1/sessions/{sessionId}
#
# Logging in is the slow, fragile part of most flows, and sometimes rate limited or
# protected by a second factor. Do it once, export the **storage state** (the format
# Playwright uses, so the file moves between the two), and open every later session
# with it. The first run logs in and writes `state.json`; the next runs skip the
# login. Treat the file like a password: it is one. A session is a browser context
# that lives until you delete it (or its time to live runs out), so the script deletes
# each one as soon as it is done with it.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

STATE_FILE=${STATE_FILE:-$OUT/state.json}
LOGIN_USER=${LOGIN_USER:-demo}
LOGIN_PASSWORD=${LOGIN_PASSWORD:-secret}

session=
cleanup() {
  if [ -n "$session" ]; then
    delete "/api/v1/sessions/$session" >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

if [ ! -s "$STATE_FILE" ]; then
  echo "no $STATE_FILE yet: logging in"
  created=$(post /api/v1/sessions "$(jq -n --arg url "$SITE/login" '{url: $url, openPage: true}')")
  session=$(jq -r .session.id <<<"$created")
  page=$(jq -r .page.id <<<"$created")

  post "/api/v1/sessions/$session/pages/$page/actions" "$(jq -n --arg user "$LOGIN_USER" --arg password "$LOGIN_PASSWORD" '{steps: [
    {type: "fill", selector: "#username", value: $user},
    {type: "fill", selector: "#password", value: $password},
    {type: "click", selector: "#login", waitForNavigation: true},
    {type: "assert", expression: "location.pathname === \"/account\"", message: "the login did not reach the account page"}
  ]}')" >/dev/null

  # The cookies of every open page plus the local storage of the origins you name.
  get "/api/v1/sessions/$session/storage-state?origins=$SITE" >"$STATE_FILE"
  delete "/api/v1/sessions/$session" >/dev/null
  session=
  echo "saved $STATE_FILE: $(jq '.cookies | length' "$STATE_FILE") cookies"
fi

# A new session that starts with the saved state, straight on the page behind the login.
created=$(post /api/v1/sessions "$(jq -n --slurpfile state "$STATE_FILE" --arg url "$SITE/account" '{storageState: $state[0], url: $url, openPage: true}')")
session=$(jq -r .session.id <<<"$created")
page=$(jq -r .page.id <<<"$created")

get "/api/v1/sessions/$session/pages/$page/screenshot?fullPage=true" >"$OUT/account-reused.png"
echo "wrote $OUT/account-reused.png, logged in from $STATE_FILE"
