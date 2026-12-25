#!/usr/bin/env bash
# The contract test of the HTTP API: the OpenAPI document against a real server with a real browser.
#
#   tools/contract/run.sh [pr|nightly]
#
# Schemathesis writes requests from docs/public/openapi.json and holds every response to its declared
# status, content type and schema. probe.py makes the answers happen that such requests cannot (a missing
# key, a body over the limit, a client over its rate, a server out of slots, a page that cannot be reached or
# one that closed on its own, a browser that died, a page that stays busy, a breaker that is off, a persistence that is off),
# and reachability.py fails when a status the document lists was never sent and nothing on file says why.
#
# Nothing leaves the machine. The server runs with tools/contract/server.yaml, its browser has no proxy,
# and the host names the run uses (example.com and the like) are mapped to the fixture site of
# examples/fixture. The keys are constants of this environment.
#
#   pr       a fixed seed and a short budget: the same requests every time, about thirty minutes
#   nightly  what pr does, then new requests for a long time: a new seed each night, a long stateful and
#            fuzzing phase and the coverage phase, which is how new defects turn up.
#
# What the stateful and the fuzzing phases see is held to the document but does not count towards the statuses
# reached: they run for a time, so how much they get done depends on the machine, and a status that only
# they reached would make the run pass on one and fail on another. The examples and the probes are what counts.
#
# Environment: SCHEMATHESIS (the program, default schemathesis), CONTRACT_PYTHON (the interpreter of the probes,
# default python3; it has to import jsonschema_rs, which comes with Schemathesis, since the probes hold every body
# that they get to the schema of its answer), SURFMONKEY (a built server; built from source into the output
# directory when unset), SURFMONKEY_BROWSER_PATH (the Chromium to use), CONTRACT_OUT (the output directory,
# default tools/contract/out), CONTRACT_SEED (to replay a night), CONTRACT_PORT and CONTRACT_FIXTURE_PORT.
set -uo pipefail

profile=${1:-pr}
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
here=$root/tools/contract
out=${CONTRACT_OUT:-$here/out}
doc=$root/docs/public/openapi.json
schemathesis=${SCHEMATHESIS:-schemathesis}
python=${CONTRACT_PYTHON:-python3}
port=${CONTRACT_PORT:-19876}
fixture_port=${CONTRACT_FIXTURE_PORT:-18443}
base=http://127.0.0.1:$port

seed=1
extra_seed=${CONTRACT_SEED:-$(date +%s)}
case $profile in
pr)
  extra=0
  ;;
nightly)
  extra=1
  ;;
*)
  echo "usage: run.sh [pr|nightly]" >&2
  exit 2
  ;;
esac

command -v "$schemathesis" >/dev/null || { echo "contract: $schemathesis is not installed (pip install schemathesis==4.34.2)" >&2; exit 2; }
command -v python3 >/dev/null || { echo "contract: python3 is needed" >&2; exit 2; }
"$python" -I -c 'import jsonschema_rs' 2>/dev/null || { echo "contract: $python cannot import jsonschema_rs, which the probes check bodies with (it comes with schemathesis: set CONTRACT_PYTHON to the interpreter that installed it)" >&2; exit 2; }

rm -rf "$out"
mkdir -p "$out/observed" "$out/observed-extra"

bin=${SURFMONKEY:-}
if [ -z "$bin" ]; then
  bin=$out/surfmonkey
  (cd "$root" && go build -o "$bin" ./cmd/surfmonkey) || { echo "contract: the server did not build" >&2; exit 2; }
fi

server_pid="" fixture_pid="" server_name="" server_dead=0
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
curl -sk -o /dev/null "https://127.0.0.1:$fixture_port/" || { echo "contract: the fixture site did not start" >&2; exit 2; }

# start_server NAME [KEY=VALUE]...: the server of the run, with the settings of the variant added.
start_server() {
  local name=$1
  shift
  server_name=$name server_dead=0
  # No proxy of this machine reaches the server (the webhooks it sends) or its browser (server.yaml).
  local rules="MAP down.example.com 127.0.0.1:1, MAP *.down.example.com 127.0.0.1:1, MAP example.com 127.0.0.1:$fixture_port, MAP *.example.com 127.0.0.1:$fixture_port, MAP example.org 127.0.0.1:$fixture_port, MAP *.example.org 127.0.0.1:$fixture_port"
  env -u HTTPS_PROXY -u https_proxy -u HTTP_PROXY -u http_proxy -u ALL_PROXY -u all_proxy \
    SURFMONKEY_SERVER_PORT="$port" SURFMONKEY_LOGGING_LEVEL=warn SURFMONKEY_BROWSER_HOST_RULES="$rules" \
    SURFMONKEY_DATA_DIR="$out/data-$name" "$@" \
    "$bin" serve --config "$here/server.yaml" >"$out/server-$name.log" 2>&1 &
  server_pid=$!
  for _ in $(seq 1 60); do
    curl -sf -o /dev/null "$base/health" && return 0
    kill -0 "$server_pid" 2>/dev/null || break
    sleep 1
  done
  echo "contract: the server ($name) did not come up; see $out/server-$name.log" >&2
  exit 2
}

stop_server() {
  kill "$server_pid" 2>/dev/null
  for _ in $(seq 1 30); do
    kill -0 "$server_pid" 2>/dev/null || break
    sleep 1
  done
  kill -9 "$server_pid" 2>/dev/null
  wait "$server_pid" 2>/dev/null
  server_pid=""
}

failures=0
step() { echo; echo "== $*"; }

# A server that dies under the requests of the run is the finding, and what is asked of it afterwards is noise: say so
# once, with the panic, and leave the rest of what was meant for it alone.
after() { # NAME OF THE STEP THAT RAN
  [ "$server_dead" -eq 0 ] || return 0
  kill -0 "$server_pid" 2>/dev/null && return 0
  server_dead=1
  failures=$((failures + 1))
  echo "contract: the server ($server_name) is gone after $1; its log, $out/server-$server_name.log, says:" >&2
  { grep -m1 -B2 -A14 -e '^panic:' -e '^fatal error:' "$out/server-$server_name.log" || tail -n 20 "$out/server-$server_name.log"; } | cut -c1-240 >&2
}

probe() {
  [ "$server_dead" -eq 0 ] || return 0
  step "probe $1"
  "$python" -I "$here/probe.py" "$@" --doc "$doc" --url "$base" --observed "$out/observed/probe-$1.jsonl" || failures=$((failures + 1))
  after "probe $1"
}

phase() { # PHASE SEED MAX_TIME OBSERVED_DIR [more arguments]
  [ "$server_dead" -eq 0 ] || return 0
  local name=$1 phase_seed=$2 limit=$3 dir=$4
  shift 4
  step "schemathesis $name (seed $phase_seed, at most ${limit}s)"
  CONTRACT_API_KEY=contract-user-key CONTRACT_ADMIN_KEY=contract-admin-key CONTRACT_OBSERVED="$dir/schemathesis-$name-$phase_seed.jsonl" \
    PYTHONPATH=$here SCHEMATHESIS_HOOKS=hooks \
    "$schemathesis" --config-file "$here/schemathesis.toml" run "$doc" --url "$base" --phases "$name" --seed "$phase_seed" --max-time "$limit" "$@" \
    >"$out/schemathesis-$name-$phase_seed.txt" 2>&1
  local rc=$?
  tail -n 40 "$out/schemathesis-$name-$phase_seed.txt"
  [ $rc -eq 0 ] || failures=$((failures + 1))
  after "schemathesis $name"
}

echo "contract run: profile $profile, seed $seed, seed of the extra phases $extra_seed"

step "server"
start_server main
probe auth
probe missing
probe input
probe upstream
probe closed
probe script
probe idempotency
probe happy
probe sweep
probe stream
phase examples "$seed" 300 "$out/observed"
phase stateful "$seed" 240 "$out/observed-extra"
phase fuzzing "$seed" 300 "$out/observed-extra" --max-examples 4
if [ "$extra" -eq 1 ]; then
  phase stateful "$extra_seed" 900 "$out/observed-extra"
  phase fuzzing "$extra_seed" 900 "$out/observed-extra" --max-examples 10
  phase coverage "$extra_seed" 900 "$out/observed-extra"
fi
# What kills the browser leaves every session that was open dead, and the phases above would find them.
probe unhealthy
probe admin
stop_server

step "server with a body limit of 1 KiB and a download limit of 1 byte"
start_server body-limit SURFMONKEY_SERVER_MAX_BODY_BYTES=1024 SURFMONKEY_LIMITS_MAX_DOWNLOAD_BYTES=1
probe body-limit --body-limit 1024
stop_server

step "server with a rate limit of one request"
start_server rate-limit SURFMONKEY_SECURITY_RATE_LIMIT_ENABLED=true SURFMONKEY_SECURITY_RATE_LIMIT_REQUESTS_PER_SECOND=0.05 SURFMONKEY_SECURITY_RATE_LIMIT_BURST=1
probe rate-limit
stop_server

step "server with one browser slot"
start_server slots SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS=1 SURFMONKEY_SECURITY_QUEUE_TIMEOUT=1s
probe slots
stop_server

step "server with a short request timeout"
start_server busy SURFMONKEY_SERVER_REQUEST_TIMEOUT=1s
probe busy
stop_server

step "server without the circuit breaker and without persistence"
start_server switched-off SURFMONKEY_LIMITS_BREAKER_ENABLED=false SURFMONKEY_SESSIONS_PERSISTENCE_ENABLED=false
probe switched-off
stop_server

step "reachability of the documented statuses"
python3 -I "$here/reachability.py" --doc "$doc" --observed "$out/observed" --also-observed "$out/observed-extra" --exceptions "$here/exceptions.json" | tee "$out/reachability.txt"
[ "${PIPESTATUS[0]}" -eq 0 ] || failures=$((failures + 1))

echo
if [ "$failures" -gt 0 ]; then
  echo "contract: $failures step(s) failed; the details are in $out (replay a night with CONTRACT_SEED=$extra_seed)"
  exit 1
fi
echo "contract: the server keeps the document"
