#!/usr/bin/env bash
# The load test of the server: k6 against a real server with a real browser, on this machine.
#
#   tools/loadtest/run.sh [baseline|smoke]
#
#   baseline  30 seconds per scenario, 4 callers per browser operation: about four minutes. The numbers of the
#             Performance tuning page come from this.
#   smoke     5 seconds per scenario, to see that the harness works: about a minute. The numbers mean nothing.
#
# Nothing leaves the machine. The server runs with tools/loadtest/server.yaml, its browser has no proxy, and the
# page host (example.com) is mapped to the fixture site of examples/fixture. The server is the default install of
# the build under test: no tuning, so that what is measured is what a reader gets first.
#
# The result is written to the output directory:
#   summary.json   what k6 measured
#   info.json      what the server says about itself after the run (version, browser, pool, CPU time of the browser)
#   baseline.json  the numbers of the run with the machine they were measured on, for the page and for comparison
#   baseline.md    the same as the table of the Performance tuning page
#
# Environment: K6 (the program, default k6), SURFMONKEY (a built server; built from source into the output directory
# when unset), SURFMONKEY_BROWSER_PATH (the Chromium to use), LOADTEST_OUT (default tools/loadtest/out),
# LOADTEST_PORT and LOADTEST_FIXTURE_PORT, CONCURRENCY (callers per browser operation, default 4).
set -uo pipefail

profile=${1:-baseline}
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
here=$root/tools/loadtest
out=${LOADTEST_OUT:-$here/out}
k6=${K6:-k6}
port=${LOADTEST_PORT:-19877}
fixture_port=${LOADTEST_FIXTURE_PORT:-18444}
callers=${CONCURRENCY:-4}

case $profile in
baseline) seconds=30 ;;
smoke) seconds=5 ;;
*)
  echo "usage: run.sh [baseline|smoke]" >&2
  exit 2
  ;;
esac

command -v "$k6" >/dev/null || { echo "loadtest: $k6 is not installed (https://grafana.com/docs/k6/latest/set-up/install-k6/)" >&2; exit 2; }
command -v python3 >/dev/null || { echo "loadtest: python3 is needed" >&2; exit 2; }

rm -rf "$out"
mkdir -p "$out"

bin=${SURFMONKEY:-}
if [ -z "$bin" ]; then
  bin=$out/surfmonkey
  (cd "$root" && go build -o "$bin" ./cmd/surfmonkey) || { echo "loadtest: the server did not build" >&2; exit 2; }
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
curl -sk -o /dev/null "https://127.0.0.1:$fixture_port/" || { echo "loadtest: the fixture site did not start" >&2; exit 2; }

# No proxy of this machine reaches the server or its browser (server.yaml).
env -u HTTPS_PROXY -u https_proxy -u HTTP_PROXY -u http_proxy -u ALL_PROXY -u all_proxy \
  SURFMONKEY_SERVER_PORT="$port" SURFMONKEY_LOGGING_LEVEL=warn \
  SURFMONKEY_BROWSER_HOST_RULES="MAP example.com 127.0.0.1:$fixture_port" \
  SURFMONKEY_DATA_DIR="$out/data" \
  "$bin" serve --config "$here/server.yaml" >"$out/server.log" 2>&1 &
server_pid=$!
for _ in $(seq 1 60); do
  curl -sf -o /dev/null "http://127.0.0.1:$port/health" && break
  kill -0 "$server_pid" 2>/dev/null || break
  sleep 1
done
curl -sf -o /dev/null "http://127.0.0.1:$port/health" || { echo "loadtest: the server did not come up; see $out/server.log" >&2; exit 2; }

echo "load test: profile $profile, $seconds s per scenario, $callers callers per browser operation"
BASE_URL="http://127.0.0.1:$port" API_KEY=loadtest-key LOAD_SECONDS="$seconds" CONCURRENCY="$callers" \
  "$k6" run --quiet --summary-export "$out/summary.json" "$here/scenarios.js" 2>&1 | tee "$out/k6.txt"
k6_rc=${PIPESTATUS[0]}

curl -sf -H "X-API-Key: loadtest-key" "http://127.0.0.1:$port/api/v1/system/info" >"$out/info.json" || echo "{}" >"$out/info.json"

python3 -I "$here/report.py" --summary "$out/summary.json" --info "$out/info.json" --profile "$profile" --callers "$callers" --seconds "$seconds" \
  --k6 "$("$k6" version | head -n 1)" --json "$out/baseline.json" --markdown "$out/baseline.md" || { echo "loadtest: the report could not be made" >&2; exit 1; }
echo
cat "$out/baseline.md"

if [ "$k6_rc" -ne 0 ]; then
  echo "loadtest: k6 failed a threshold (exit $k6_rc): the server answered with errors or slower than it should" >&2
  exit 1
fi
