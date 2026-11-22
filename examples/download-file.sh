#!/usr/bin/env bash
# title: Download a file a page offers
# group: Sessions and logins
# summary: Click a download link in a session, wait for the transfer to finish and keep the file.
# endpoints: POST /api/v1/sessions, POST …/pages/{pageId}/actions, GET …/downloads, GET …/downloads/{guid}/file
#
# A download is something the *page* does, so it needs a session: the browser saves the
# file next to the session and you fetch it from there. Clicking is enough to start it; the
# transfer runs on its own, so the script asks until the state is `completed`. When the
# link sits behind a login, log in first in the same session, or open it with a stored
# login (see the "reuse a login" recipe). The file is deleted with the session.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

URL=${URL:-$SITE/downloads}
LINK_SELECTOR=${LINK_SELECTOR:-#csv}

created=$(post /api/v1/sessions "$(jq -n --arg url "$URL" '{url: $url, openPage: true, acceptDownloads: true}')")
session=$(jq -r .session.id <<<"$created")
page=$(jq -r .page.id <<<"$created")
trap 'delete "/api/v1/sessions/$session" >/dev/null 2>&1 || true' EXIT
pagePath=/api/v1/sessions/$session/pages/$page

post "$pagePath/actions" "$(jq -n --arg link "$LINK_SELECTOR" '{steps: [{type: "click", selector: $link}]}')" >/dev/null

guid=
for _ in $(seq 1 50); do
  guid=$(get "$pagePath/downloads" | jq -r '[.downloads[] | select(.state == "completed")][0].guid // empty')
  [ -n "$guid" ] && break
  sleep 0.2
done
if [ -z "$guid" ]; then
  echo "no download completed within 10 s" >&2
  exit 1
fi

name=$(get "$pagePath/downloads/$guid" | jq -r .suggestedFilename)
get "$pagePath/downloads/$guid/file" >"$OUT/$name"
echo "wrote $OUT/$name ($(wc -c <"$OUT/$name" | tr -d ' ') bytes)"
head -3 "$OUT/$name"
