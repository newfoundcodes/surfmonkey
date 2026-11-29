#!/usr/bin/env bash
# docs:verify-examples: the curl examples of the docs, run against a real server.
#
#   tools/docsverify/run.sh [verify-examples.mjs arguments, such as --only guides/sessions.md or --list]
#
# The server listens where the docs say it does (localhost:9876), so the examples run as they are written, and
# the sites they name (example.com and its subdomains) are the fixture site of examples/fixture. Nothing
# leaves the machine. docs/scripts/verify-examples.json says what is not run and why.
#
# Environment: SURFMONKEY (a built server; built from source into the output directory when unset),
# SURFMONKEY_BROWSER_PATH (the Chromium to use), DOCSVERIFY_OUT (default tools/docsverify/out), DOCSVERIFY_PORT
# (default 9876) and DOCSVERIFY_FIXTURE_PORT (default 18445).
set -uo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
here=$root/tools/docsverify
out=${DOCSVERIFY_OUT:-$here/out}
port=${DOCSVERIFY_PORT:-9876}
fixture_port=${DOCSVERIFY_FIXTURE_PORT:-18445}

command -v node >/dev/null || { echo "docsverify: node is needed" >&2; exit 2; }
command -v jq >/dev/null || { echo "docsverify: jq is needed (the examples use it)" >&2; exit 2; }

rm -rf "$out"
mkdir -p "$out"

bin=${SURFMONKEY:-}
if [ -z "$bin" ]; then
  bin=$out/surfmonkey
  (cd "$root" && go build -o "$bin" ./cmd/surfmonkey) || { echo "docsverify: the server did not build" >&2; exit 2; }
fi

server_pid="" fixture_pid=""
cleanup() {
  [ -n "$server_pid" ] && kill "$server_pid" 2>/dev/null
  [ -n "$fixture_pid" ] && kill "$fixture_pid" 2>/dev/null
  wait 2>/dev/null
}
trap cleanup EXIT

python3 "$root/examples/fixture/server.py" --tls --port "$fixture_port" >"$out/fixture.log" 2>&1 &
fixture_pid=$!
for _ in $(seq 1 30); do
  curl -sk -o /dev/null "https://127.0.0.1:$fixture_port/" && break
  sleep 1
done
curl -sk -o /dev/null "https://127.0.0.1:$fixture_port/" || { echo "docsverify: the fixture site did not start" >&2; exit 2; }

# No proxy of this machine reaches the server or its browser (server.yaml).
env -u HTTPS_PROXY -u https_proxy -u HTTP_PROXY -u http_proxy -u ALL_PROXY -u all_proxy \
  SURFMONKEY_SERVER_PORT="$port" SURFMONKEY_LOGGING_LEVEL=warn \
  SURFMONKEY_BROWSER_HOST_RULES="MAP example.com 127.0.0.1:$fixture_port, MAP *.example.com 127.0.0.1:$fixture_port, MAP example.org 127.0.0.1:$fixture_port, MAP *.example.org 127.0.0.1:$fixture_port" \
  SURFMONKEY_DATA_DIR="$out/data" XDG_STATE_HOME="$out/state" \
  "$bin" serve --config "$here/server.yaml" >"$out/server.log" 2>&1 &
server_pid=$!
for _ in $(seq 1 60); do
  curl -sf -o /dev/null "http://localhost:$port/health" && break
  kill -0 "$server_pid" 2>/dev/null || break
  sleep 1
done
curl -sf -o /dev/null "http://localhost:$port/health" || { echo "docsverify: the server did not come up; see $out/server.log" >&2; exit 2; }

# The first request goes through everything that starts late, and an example is only given a few seconds (server.yaml).
curl -sf -o /dev/null --max-time 120 -X POST "http://localhost:$port/api/v1/text" \
  -H 'Content-Type: application/json' -d '{"url":"https://example.com/"}' \
  || { echo "docsverify: the first page did not load; see $out/server.log" >&2; exit 2; }

cd "$root/docs" && BASE="http://localhost:$port" node scripts/verify-examples.mjs "$@"
