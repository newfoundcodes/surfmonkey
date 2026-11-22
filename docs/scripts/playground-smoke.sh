#!/usr/bin/env bash
# Uses the playground of the built documentation in a real browser.
#
#   playground-smoke.sh SURFMONKEY_BINARY [DIST_DIR]
#
# The built site (DIST_DIR, default docs/dist) is served on one port and a Surfmonkey
# server that allows that origin on another. The same server then opens the site in its
# browser and drives the panels, so every call the panels make is a real cross-origin
# request with a real preflight. The checks are `assert` steps that run in the page:
# a screenshot sent from the panel comes back and is shown, the device picker and the
# step builder write the request, the ids of a session carry over to the page of
# another operation, an event stream can be read and stopped, and a server that is not
# running and one that does not allow the page are told apart.
#
# The binary needs a browser it can find (SURFMONKEY_BROWSER_PATH, or Chrome in its
# usual place). Nothing leaves the machine.
set -euo pipefail

if [ "$#" -lt 1 ]; then
  sed -n '2,16p' "$0" | sed 's/^# \{0,1\}//' >&2
  exit 2
fi
here=$(cd "$(dirname "$0")" && pwd)
bin=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
dist=$(cd "${2:-$here/../dist}" && pwd)
[ -f "$dist/api/endpoints/capture/index.html" ] || {
  echo "$dist has no built documentation (run npm run build in docs/)" >&2
  exit 1
}

work=$(mktemp -d)
pids=()
cleanup() {
  for pid in "${pids[@]:-}"; do kill "$pid" 2>/dev/null || true; done
  rm -rf "$work"
}
trap cleanup EXIT

free_port() { python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }
wait_for() { # url
  for _ in $(seq 1 60); do
    curl -sf "$1" >/dev/null 2>&1 && return 0
    sleep 0.5
  done
  return 1
}

docs_port=$(free_port)
api_port=$(free_port)
bare_port=$(free_port)
dead_port=$(free_port)
DOCS="http://127.0.0.1:${docs_port}"
API="http://127.0.0.1:${api_port}"
BARE="http://127.0.0.1:${bare_port}"
DEAD="http://127.0.0.1:${dead_port}"

python3 -m http.server "$docs_port" --bind 127.0.0.1 --directory "$dist" >"$work/docs.log" 2>&1 &
pids+=("$!")
# The development profile lets the browser open a page on localhost. This server allows
# the origin of the documentation; the second one (BARE) does not, to see the difference.
"$bin" serve --profile development --server.host 127.0.0.1 --server.port "$api_port" \
  --server.cors.enabled true --server.cors.allowed-origins "$DOCS" \
  --logging.level warn >"$work/api.log" 2>&1 &
pids+=("$!")
"$bin" serve --profile development --server.host 127.0.0.1 --server.port "$bare_port" \
  --logging.level warn >"$work/bare.log" 2>&1 &
pids+=("$!")
wait_for "$DOCS/api/endpoints/capture/" || {
  echo "the documentation did not come up:" >&2
  cat "$work/docs.log" >&2
  exit 1
}
for url in "$API" "$BARE"; do
  wait_for "$url/health" || {
    echo "$url did not come up:" >&2
    tail -20 "$work/api.log" "$work/bare.log" >&2
    exit 1
  }
done

failures=0

# drive NAME: runs the steps on stdin in the browser of the server; a failed step prints what it said.
drive() {
  local name=$1 request report code
  request=$(sed -e "s|__API__|$API|g" -e "s|__DOCS__|$DOCS|g" -e "s|__BARE__|$BARE|g" -e "s|__DEAD__|$DEAD|g")
  report="$work/$name.json"
  code=$(curl -s -m 240 -o "$report" -w '%{http_code}' -X POST "$API/api/v1/automate" \
    -H 'Content-Type: application/json' --data-binary "$request" || true)
  if [ "$code" = 200 ]; then
    echo "ok    $name"
  else
    echo "FAIL  $name (HTTP $code)"
    jq -r '(.steps // [])[] | select(.ok == false) | "      step \(.index) \(.type): \(.error.detail // .error.code // "failed")"' "$report" 2>/dev/null | head -8
    jq -r 'select(.detail != null) | "      \(.title): \(.detail)"' "$report" 2>/dev/null | head -3
    failures=$((failures + 1))
  fi
}

# The panel of one operation: p 'screenshot' gives the selector prefix.
drive screenshot <<'EOF'
{
  "url": "__DOCS__/api/endpoints/capture/",
  "viewport": {"width": 1280, "height": 1000},
  "steps": [
    {"type": "evaluate", "expression": "window.op = (id) => document.querySelector('[data-operation=\"' + id + '\"]'); true"},
    {"type": "click", "selector": "[data-operation='screenshot'] .sm-tryit-toggle"},
    {"type": "wait", "selector": "[data-operation='screenshot'] .sm-pg"},
    {"type": "fill", "selector": "[data-operation='screenshot'] .sm-pg-settings input[type=text]", "value": "__API__"},
    {"type": "click", "selector": "[data-operation='screenshot'] .sm-pg-settings >> text=Test connection"},
    {"type": "wait", "selector": "[data-operation='screenshot'] .sm-pg-status.is-ok"},
    {"type": "fill", "selector": "[data-operation='screenshot'] textarea.sm-pg-json", "value": "{\"url\": \"__DOCS__/\", \"viewport\": {\"width\": 640, \"height\": 400}, \"format\": \"png\"}"},
    {"type": "click", "selector": "[data-operation='screenshot'] .sm-pg-btn-primary"},
    {"type": "wait", "selector": "[data-operation='screenshot'] img.sm-pg-media", "timeout": 60000},
    {"type": "assert", "message": "the screenshot was not shown as a 200 image/png 640 pixels wide",
     "expression": "(() => { const out = op('screenshot').querySelector('.sm-pg-output'); const img = out.querySelector('img'); return img.complete && img.naturalWidth === 640 && /200 OK/.test(out.innerText) && /image\\/png/.test(out.innerText); })()"},
    {"type": "fill", "selector": "[data-operation='screenshot'] .sm-pg-settings input[type=password]", "value": "sm_secret_value"},
    {"type": "click", "selector": "[data-operation='screenshot'] .sm-pg-actions >> text=Copy as curl"},
    {"type": "assert", "message": "the curl command carries the key or lacks the call",
     "expression": "(() => { const c = op('screenshot').querySelector('.sm-pg-curl').textContent; return c.includes('curl -X POST') && c.includes('/api/v1/screenshot') && c.includes('$SURFMONKEY_API_KEY') && !c.includes('sm_secret_value') && c.endsWith('-o response.png'); })()"}
  ]
}
EOF

drive builders <<'EOF'
{
  "url": "__DOCS__/api/endpoints/automate/",
  "viewport": {"width": 1280, "height": 1000},
  "steps": [
    {"type": "evaluate", "expression": "window.op = (id) => document.querySelector('[data-operation=\"' + id + '\"]'); window.body = () => JSON.parse(op('automate').querySelector('textarea.sm-pg-json').value); true"},
    {"type": "click", "selector": "[data-operation='automate'] .sm-tryit-toggle"},
    {"type": "wait", "selector": "[data-operation='automate'] .sm-pg"},
    {"type": "fill", "selector": "[data-operation='automate'] .sm-pg-builder input[list]", "value": "Pixel 7"},
    {"type": "click", "selector": "[data-operation='automate'] .sm-pg-builder >> text=Add step"},
    {"type": "wait", "selector": "[data-operation='automate'] .sm-pg-step"},
    {"type": "assert", "message": "the device and the step are not in the body",
     "expression": "body().device === 'Pixel 7' && body().actions.length === 1 && body().actions[0].type === 'click' && body().actions[0].selector === 'button[type=submit]'"},
    {"type": "fill", "selector": "[data-operation='automate'] .sm-pg-step input[type=text]", "value": "#go"},
    {"type": "assert", "message": "editing a field of the step did not change the body", "expression": "body().actions[0].selector === '#go'"},
    {"type": "click", "selector": "[data-operation='automate'] [aria-label='Remove step 1']"},
    {"type": "assert", "message": "removing the last step left the field behind", "expression": "!('actions' in body())"},
    {"type": "fill", "selector": "[data-operation='automate'] textarea.sm-pg-json", "value": "{\"url\": "},
    {"type": "sleep", "ms": 500},
    {"type": "assert", "message": "invalid JSON was not reported or the builders stayed enabled",
     "expression": "op('automate').querySelector('.sm-pg-error').textContent.length > 0 && op('automate').querySelector('.sm-pg-builders').classList.contains('is-disabled')"},
    {"type": "click", "selector": "[data-operation='automate'] .sm-pg-btn-primary"},
    {"type": "assert", "message": "a body that is not JSON was sent",
     "expression": "/not valid JSON/.test(op('automate').querySelector('.sm-pg-output').innerText)"}
  ]
}
EOF

drive session-and-stream <<'EOF'
{
  "url": "__DOCS__/api/endpoints/sessions/",
  "viewport": {"width": 1280, "height": 1000},
  "steps": [
    {"type": "evaluate", "expression": "window.op = (id) => document.querySelector('[data-operation=\"' + id + '\"]'); true"},
    {"type": "click", "selector": "[data-operation='createSession'] .sm-tryit-toggle"},
    {"type": "wait", "selector": "[data-operation='createSession'] .sm-pg"},
    {"type": "fill", "selector": "[data-operation='createSession'] .sm-pg-settings input[type=text]", "value": "__API__"},
    {"type": "fill", "selector": "[data-operation='createSession'] textarea.sm-pg-json", "value": "{\"url\": \"__DOCS__/\", \"openPage\": true, \"ttl\": 120000}"},
    {"type": "click", "selector": "[data-operation='createSession'] .sm-pg-btn-primary"},
    {"type": "wait", "selector": "[data-operation='createSession'] .sm-pg-output .sm-pg-note", "timeout": 60000},
    {"type": "assert", "message": "the session was not created or its ids were not remembered",
     "expression": "/201 Created/.test(op('createSession').querySelector('.sm-pg-output').innerText) && /sessionId and pageId/.test(op('createSession').querySelector('.sm-pg-output').innerText)"},

    {"type": "navigate", "url": "__DOCS__/api/endpoints/navigation/"},
    {"type": "evaluate", "expression": "window.op = (id) => document.querySelector('[data-operation=\"' + id + '\"]'); true"},
    {"type": "click", "selector": "[data-operation='navigate'] .sm-tryit-toggle"},
    {"type": "wait", "selector": "[data-operation='navigate'] .sm-pg"},
    {"type": "assert", "message": "the ids of the session were not offered on the page of another operation",
     "expression": "(() => { const ids = [...op('navigate').querySelectorAll('.sm-pg-section:not(.sm-pg-settings) .sm-pg-grid input')].map((i) => i.value); return ids.length === 2 && ids.every((v) => /^(ses|pg)_/.test(v)); })()"},
    {"type": "fill", "selector": "[data-operation='navigate'] textarea.sm-pg-json", "value": "{\"url\": \"__DOCS__/api/endpoints/events/\"}"},
    {"type": "click", "selector": "[data-operation='navigate'] .sm-pg-btn-primary"},
    {"type": "wait", "selector": "[data-operation='navigate'] .sm-pg-summary", "timeout": 60000},
    {"type": "assert", "message": "the navigation on the remembered page failed", "expression": "/200 OK/.test(op('navigate').querySelector('.sm-pg-output').innerText)"},

    {"type": "navigate", "url": "__DOCS__/api/endpoints/events/"},
    {"type": "evaluate", "expression": "window.op = (id) => document.querySelector('[data-operation=\"' + id + '\"]'); true"},
    {"type": "click", "selector": "[data-operation='pageEvents'] .sm-tryit-toggle"},
    {"type": "wait", "selector": "[data-operation='pageEvents'] .sm-pg"},
    {"type": "click", "selector": "[data-operation='pageEvents'] .sm-pg-btn-primary"},
    {"type": "wait", "selector": "[data-operation='pageEvents'] .sm-pg-stream"},
    {"type": "evaluate", "expression": "(async () => { const ids = JSON.parse(sessionStorage.getItem('surfmonkey.playground.ids')); const r = await fetch('__API__/api/v1/sessions/' + ids.sessionId + '/pages/' + ids.pageId + '/navigate', {method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify({url: '__DOCS__/?again=1'})}); return r.status; })()"},
    {"type": "wait", "function": "/event: navigation/.test(document.querySelector(\"[data-operation='pageEvents'] .sm-pg-stream\").textContent)", "timeout": 20000},
    {"type": "click", "selector": "[data-operation='pageEvents'] .sm-pg-actions >> text=Stop"},
    {"type": "sleep", "ms": 400},
    {"type": "assert", "message": "the stream was not stopped or the panel was not ready again",
     "expression": "(() => { const o = op('pageEvents'); return /Stopped/.test(o.querySelector('.sm-pg-output').innerText) && !o.querySelector('.sm-pg-btn-primary').disabled; })()"}
  ]
}
EOF

drive diagnosis <<'EOF'
{
  "url": "__DOCS__/api/endpoints/capture/",
  "viewport": {"width": 1280, "height": 1000},
  "steps": [
    {"type": "evaluate", "expression": "window.op = (id) => document.querySelector('[data-operation=\"' + id + '\"]'); true"},
    {"type": "click", "selector": "[data-operation='screenshot'] .sm-tryit-toggle"},
    {"type": "wait", "selector": "[data-operation='screenshot'] .sm-pg"},
    {"type": "fill", "selector": "[data-operation='screenshot'] textarea.sm-pg-json", "value": "{\"url\": \"__DOCS__/\"}"},
    {"type": "fill", "selector": "[data-operation='screenshot'] .sm-pg-settings input[type=text]", "value": "__DEAD__"},
    {"type": "click", "selector": "[data-operation='screenshot'] .sm-pg-btn-primary"},
    {"type": "wait", "selector": "[data-operation='screenshot'] .sm-pg-output .sm-pg-callout", "timeout": 30000},
    {"type": "assert", "message": "a server that is not running was not reported as unreachable",
     "expression": "/did not reach the server/.test(op('screenshot').querySelector('.sm-pg-output').innerText)"},
    {"type": "fill", "selector": "[data-operation='screenshot'] .sm-pg-settings input[type=text]", "value": "__BARE__"},
    {"type": "click", "selector": "[data-operation='screenshot'] .sm-pg-btn-primary"},
    {"type": "wait", "selector": "[data-operation='screenshot'] .sm-pg-output .sm-pg-command", "timeout": 30000},
    {"type": "assert", "message": "a server that does not allow the page was not told apart or the command is missing",
     "expression": "(() => { const t = op('screenshot').querySelector('.sm-pg-output').innerText; return /kept the answer/.test(t) && t.includes('--server.cors.allowed-origins __DOCS__'); })()"}
  ]
}
EOF

if [ "$failures" -gt 0 ]; then
  echo "$failures scenario(s) failed" >&2
  exit 1
fi
echo "the playground works in the browser"
