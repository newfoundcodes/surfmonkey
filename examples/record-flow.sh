#!/usr/bin/env bash
# title: Record a flow as a video
# group: Testing and monitoring
# summary: Start a screen recording, log in step by step, stop it and keep the video, for a bug report or a demo.
# endpoints: POST /api/v1/sessions, POST …/recording/start, POST …/actions, POST …/recording/stop
#
# `/api/v1/record` records a page for a fixed time; to record something that *happens*,
# use a session: start the recording, run the steps, stop it. `type` types the characters
# one at a time, which reads better on video than `fill`, and the pauses give the viewer
# time to follow. Attach the file to a ticket, or keep it as the evidence of a failed run.
# The container depends on the browser build (recent Chrome writes MP4, older builds WebM),
# so the video is fetched as JSON, which says which extension it needs.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

LOGIN_USER=${LOGIN_USER:-demo}
LOGIN_PASSWORD=${LOGIN_PASSWORD:-secret}

created=$(post /api/v1/sessions "$(jq -n --arg url "$SITE/login" '{url: $url, openPage: true, emulation: {viewport: {width: 1024, height: 640}}}')")
session=$(jq -r .session.id <<<"$created")
page=$(jq -r .page.id <<<"$created")
trap 'delete "/api/v1/sessions/$session" >/dev/null 2>&1 || true' EXIT
pagePath=/api/v1/sessions/$session/pages/$page

post "$pagePath/recording/start" '{"frameRate": 15, "maxWidth": 1024, "maxHeight": 640}' >/dev/null

status=0
post "$pagePath/actions" "$(jq -n --arg user "$LOGIN_USER" --arg password "$LOGIN_PASSWORD" '{steps: [
  {type: "sleep", ms: 600},
  {type: "type", selector: "#username", text: $user, delayMs: 60},
  {type: "type", selector: "#password", text: $password, delayMs: 60},
  {type: "sleep", ms: 400},
  {type: "click", selector: "#login", waitForNavigation: true},
  {type: "assert", expression: "location.pathname === \"/account\"", message: "the login did not reach the account page"},
  {type: "scrollToBottom"},
  {type: "sleep", ms: 800}
]}')" >/dev/null || status=$?

# Stopping returns the video. Do it even when a step failed, because that is the
# recording of the failure, which is the one you want to look at.
video=$(post "$pagePath/recording/stop?encoding=json" '{}')
file=$OUT/flow.$(jq -r .extension <<<"$video")
jq -r .data <<<"$video" | base64 --decode >"$file"

if [ "$status" -ne 0 ]; then
  echo "a step failed; the recording of it is in $file" >&2
  exit 1
fi
echo "wrote $file ($(wc -c <"$file" | tr -d ' ') bytes)"
