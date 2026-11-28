#!/usr/bin/env bash
# docs preview: pages of a built site, rendered by a real Surfmonkey server of this machine.
#
#   tools/docspreview/run.sh SITE_DIR PAGES_JSON OUT_DIR
#
# SITE_DIR is a built site (docs/dist, or what `docspreview unpack` wrote), PAGES_JSON is what `docspreview pages` wrote
# for it, and OUT_DIR is where the screenshots, index.html (a gallery to open) and manifest.json go. The site is served
# on 127.0.0.1 by Python, Surfmonkey listens on 127.0.0.1 too, and server.yaml lets it reach nothing else.
#
# Environment: SURFMONKEY (a built server; built from source when unset), SURFMONKEY_BROWSER_PATH (the Chromium to use),
# DOCSPREVIEW (a built tools/docspreview; run with `go run` when unset), DOCSPREVIEW_PORT (default 9876),
# DOCSPREVIEW_SITE_PORT (default 4321) and DOCSPREVIEW_STRICT (set: a view that cannot be taken fails the run).
set -uo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
here=$root/tools/docspreview
port=${DOCSPREVIEW_PORT:-9876}
site_port=${DOCSPREVIEW_SITE_PORT:-4321}

if [ "$#" -ne 3 ]; then
  echo "usage: tools/docspreview/run.sh SITE_DIR PAGES_JSON OUT_DIR" >&2
  exit 2
fi
site=$(cd "$1" 2>/dev/null && pwd) || { echo "docspreview: $1 is not a folder" >&2; exit 2; }
pages=$(realpath "$2") || exit 2
mkdir -p "$3"
out=$(cd "$3" && pwd)
[ -f "$site/index.html" ] || { echo "docspreview: $site has no index.html: it is not a built site" >&2; exit 2; }
[ -f "$pages" ] || { echo "docspreview: $pages is not a file" >&2; exit 2; }

# docspreview runs one of its commands: the built one, or from source.
docspreview() {
  if [ -n "${DOCSPREVIEW:-}" ]; then
    "$DOCSPREVIEW" "$@"
  else
    (cd "$root" && go run ./tools/docspreview "$@")
  fi
}

# A change that is no page of the site has nothing to render: no server is started for it, and the manifest says so.
if ! grep -q '"/' "$pages"; then
  docspreview shoot -pages "$pages" -out "$out"
  exit $?
fi

work=$(mktemp -d)
bin=${SURFMONKEY:-}
if [ -z "$bin" ]; then
  bin=$work/surfmonkey
  (cd "$root" && go build -o "$bin" ./cmd/surfmonkey) || { rm -rf "$work"; echo "docspreview: the server did not build" >&2; exit 2; }
fi

server_pid="" site_pid=""
cleanup() {
  [ -n "$server_pid" ] && kill "$server_pid" 2>/dev/null
  [ -n "$site_pid" ] && kill "$site_pid" 2>/dev/null
  wait 2>/dev/null
  # What the servers said stays with the screenshots; the rest of the state is only the state of this run.
  for log in server site; do [ -f "$work/$log.log" ] && cp "$work/$log.log" "$out/$log.log"; done
  rm -rf "$work"
}
trap cleanup EXIT

python3 -m http.server "$site_port" --bind 127.0.0.1 --directory "$site" >"$work/site.log" 2>&1 &
site_pid=$!

# No proxy of this machine reaches the server or its browser (server.yaml).
env -u HTTPS_PROXY -u https_proxy -u HTTP_PROXY -u http_proxy -u ALL_PROXY -u all_proxy \
  SURFMONKEY_SERVER_PORT="$port" SURFMONKEY_LOGGING_LEVEL=warn \
  SURFMONKEY_DATA_DIR="$work/data" XDG_STATE_HOME="$work/state" XDG_CONFIG_HOME="$work/config" \
  "$bin" serve --config "$here/server.yaml" >"$work/server.log" 2>&1 &
server_pid=$!

for _ in $(seq 1 60); do
  curl -sf -o /dev/null "http://127.0.0.1:$site_port/" && curl -sf -o /dev/null "http://127.0.0.1:$port/health" && break
  kill -0 "$server_pid" 2>/dev/null || break
  sleep 1
done
curl -sf -o /dev/null "http://127.0.0.1:$site_port/" || { echo "docspreview: the site did not come up" >&2; exit 2; }
curl -sf -o /dev/null "http://127.0.0.1:$port/health" || { echo "docspreview: the server did not come up:" >&2; tail -n 20 "$work/server.log" >&2; exit 2; }

# The first page goes through everything that starts late (the browser, the fonts), and is not one of the pages.
curl -sf -o /dev/null --max-time 120 -X POST "http://127.0.0.1:$port/api/v1/screenshot" \
  -H 'Content-Type: application/json' \
  -d "{\"url\":\"http://127.0.0.1:$site_port/\",\"viewport\":{\"width\":320,\"height\":200},\"format\":\"jpeg\",\"quality\":10}" \
  || { echo "docspreview: the first page did not render:" >&2; tail -n 20 "$work/server.log" >&2; exit 2; }

# DOCSPREVIEW_STRICT=1 fails the run when a view cannot be taken, which is what a test of the preview wants; a pull request is told
# about the page instead.
strict=()
[ -n "${DOCSPREVIEW_STRICT:-}" ] && strict=(-strict)
docspreview shoot -pages "$pages" -site-url "http://127.0.0.1:$site_port" -server "http://127.0.0.1:$port" -out "$out" ${strict[@]+"${strict[@]}"}
