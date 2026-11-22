#!/usr/bin/env bash
# Sends a few requests of the Postman and Bruno collections to a real server and
# checks that they work as the collections claim: the requests are built right,
# and the identifiers that Create a session returns reach the requests after it.
#
#   smoke.sh COLLECTIONS_DIR SURFMONKEY_BINARY
#
# COLLECTIONS_DIR is the output of tools/apicollections with the Bruno
# directory (not -zip-only). newman and bru have to be on the PATH (npm install
# -g newman@6 @usebruno/cli@4), and the binary needs a browser it can find
# (SURFMONKEY_BROWSER_PATH, or Chrome in its usual place). The page the session
# opens is served from a throwaway local server, so nothing leaves the machine.
set -euo pipefail

if [ "$#" -ne 2 ]; then
  sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//' >&2
  exit 2
fi
collections=$(cd "$1" && pwd)
bin=$(cd "$(dirname "$2")" && pwd)/$(basename "$2")

work=$(mktemp -d)
pids=()
cleanup() {
  for pid in "${pids[@]:-}"; do kill "$pid" 2>/dev/null || true; done
  rm -rf "$work"
}
trap cleanup EXIT

free_port() { python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }
page_port=$(free_port)
api_port=$(free_port)
base="http://127.0.0.1:${api_port}"
page="http://127.0.0.1:${page_port}/"

mkdir "$work/site"
echo '<!doctype html><title>Collections smoke test</title><h1>Hello</h1>' >"$work/site/index.html"
python3 -m http.server "$page_port" --bind 127.0.0.1 --directory "$work/site" >"$work/page.log" 2>&1 &
pids+=("$!")

# The development profile lets the browser open a page on localhost.
"$bin" serve --profile development --server.host 127.0.0.1 --server.port "$api_port" \
  --logging.level warn >"$work/server.log" 2>&1 &
pids+=("$!")
for _ in $(seq 1 60); do
  curl -sf "$base/health" >/dev/null 2>&1 && break
  sleep 0.5
done
if ! curl -sf "$base/health" >/dev/null; then
  echo "the server did not come up:" >&2
  tail -20 "$work/server.log" >&2
  exit 1
fi

# Both collections open https://example.com in Create a session; open the local page instead.
sed "s#https://example.com#${page}#g" "$collections/surfmonkey.postman_collection.json" >"$work/collection.json"
cp -r "$collections/surfmonkey-bruno" "$work/bruno"
grep -rl 'https://example.com' "$work/bruno" | xargs sed -i "s#https://example.com#${page}#g"

echo "== Postman, with newman"
newman run "$work/collection.json" \
  --environment "$collections/surfmonkey.postman_environment.json" --env-var "baseUrl=$base" \
  --folder "Health check" --folder "Create a session" --folder "Get a session" \
  --folder "Keep a session alive" --folder "List pages" --folder "Get a page" \
  --reporters cli,json --reporter-json-export "$work/newman.json"

echo "== Bruno, with bru"
(cd "$work/bruno" && bru run system/health.bru sessions/createSession.bru sessions/getSession.bru \
  sessions/touchSession.bru pages/listPages.bru pages/getPage.bru \
  --env Local --env-var "baseUrl=$base" --reporter-json "$work/bruno.json")

python3 - "$work/newman.json" "$work/bruno.json" <<'PY'
import json
import re
import sys

newman = [(e["item"]["name"], e["response"]["code"], "/".join(e["request"]["url"]["path"]))
          for e in json.load(open(sys.argv[1]))["run"]["executions"]]
bruno = [(r["name"], r["response"]["status"], r["request"]["url"].split("/", 3)[3])
         for r in json.load(open(sys.argv[2]))[0]["results"]]

for tool, runs in (("newman", newman), ("bru", bruno)):
    if len(runs) != 6:
        sys.exit(f"{tool}: {len(runs)} requests ran, 6 were expected: {runs}")
    for name, status, path in runs:
        if status not in (200, 201):
            sys.exit(f"{tool}: {name} answered {status}")
    # The requests after Create a session carry its identifiers.
    for name, _, path in runs[2:]:
        if not re.search(r"sessions/ses_[0-9a-f]+", path):
            sys.exit(f"{tool}: {name} did not get the session id: {path}")
    if not re.search(r"pages/pg_[0-9a-f]+$", runs[-1][2]):
        sys.exit(f"{tool}: Get a page did not get the page id: {runs[-1][2]}")
print("the identifiers of Create a session reached the requests after it, in both collections")
PY
