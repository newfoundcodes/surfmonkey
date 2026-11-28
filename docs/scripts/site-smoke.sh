#!/usr/bin/env bash
# Uses the built documentation in a real browser: what the pages do for the person who reads them.
#
#   site-smoke.sh SURFMONKEY_BINARY [DIST_DIR]
#
# The built site (DIST_DIR, default docs/dist) is served on one port and a Surfmonkey server drives it, in its own browser, with
# steps that press keys, click and assert what is on the page. It is the same way the playground is checked
# (playground-smoke.sh); the two share nothing but the idea. What is checked here:
#
#   shortcuts   / opens the search and puts the cursor in it, [ and ] go to the previous and the next page, t switches the theme
#               and ? lists the shortcuts; none of them is taken while a field has the keys, and the link of a heading is copied
#
# The binary needs a browser it can find (SURFMONKEY_BROWSER_PATH, or Chrome in its usual place). Nothing leaves the machine.
set -euo pipefail

if [ "$#" -lt 1 ]; then
  sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//' >&2
  exit 2
fi
here=$(cd "$(dirname "$0")" && pwd)
bin=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
dist=$(cd "${2:-$here/../dist}" && pwd)
[ -f "$dist/guides/screenshots/index.html" ] || {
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
DOCS="http://127.0.0.1:${docs_port}"
API="http://127.0.0.1:${api_port}"

python3 -m http.server "$docs_port" --bind 127.0.0.1 --directory "$dist" >"$work/docs.log" 2>&1 &
pids+=("$!")
# The development profile lets the browser open a page on localhost.
"$bin" serve --profile development --server.host 127.0.0.1 --server.port "$api_port" \
  --logging.level warn >"$work/api.log" 2>&1 &
pids+=("$!")
wait_for "$DOCS/guides/screenshots/" || {
  echo "the documentation did not come up:" >&2
  cat "$work/docs.log" >&2
  exit 1
}
wait_for "$API/health" || {
  echo "$API did not come up:" >&2
  tail -20 "$work/api.log" >&2
  exit 1
}

failures=0

# drive NAME: runs the steps on stdin in the browser of the server; a failed step prints what it said.
drive() {
  local name=$1 request report code
  request=$(sed -e "s|__API__|$API|g" -e "s|__DOCS__|$DOCS|g")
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

# The keys. The first page has a page after it and one before it, and the theme is dark until a person says otherwise.
# The press step sends the character of a key as an event of its own, after the key has gone down. When the search has already
# put the cursor in its field, the slash that opened it is typed into it as well, which a person's key press does not do (a key
# whose key-down is cancelled makes no character), so what is typed afterwards is checked at the end of the field.
drive shortcuts <<'EOF'
{
  "url": "__DOCS__/guides/screenshots/",
  "viewport": {"width": 1280, "height": 900},
  "steps": [
    {"type": "wait", "function": "window.__smShortcuts === true && document.querySelector('site-search button[data-open-modal]:not([disabled])') !== null", "timeout": 15000},
    {"type": "evaluate", "expression": "window.here = location.pathname; window.next = document.querySelector('.pagination-links a[rel=next]').getAttribute('href'); window.prev = document.querySelector('.pagination-links a[rel=prev]').getAttribute('href'); sessionStorage.setItem('smoke', JSON.stringify({here, next, prev})); true"},

    {"type": "press", "key": "/"},
    {"type": "wait", "function": "document.querySelector('site-search dialog').open && document.activeElement && document.activeElement.tagName === 'INPUT' && document.activeElement.closest('site-search') !== null", "timeout": 15000},
    {"type": "type", "text": "t[]/?"},
    {"type": "assert", "message": "keys typed in the search were taken as shortcuts",
     "expression": "location.pathname === here && document.documentElement.dataset.theme === 'dark' && document.activeElement.value.endsWith('t[]/?') && !document.getElementById('sm-shortcuts').open"},
    {"type": "press", "key": "Escape"},
    {"type": "assert", "message": "Escape did not close the search", "expression": "!document.querySelector('site-search dialog').open"},

    {"type": "press", "key": "t"},
    {"type": "assert", "message": "t did not switch to the light theme and keep it",
     "expression": "document.documentElement.dataset.theme === 'light' && localStorage.getItem('starlight-theme') === 'light' && document.querySelector('starlight-theme-select select').value === 'light' && document.getElementById('sm-announcer').textContent === 'Light theme'"},
    {"type": "press", "key": "t"},
    {"type": "assert", "message": "t did not switch back to the dark theme",
     "expression": "document.documentElement.dataset.theme === 'dark' && localStorage.getItem('starlight-theme') === 'dark'"},

    {"type": "press", "key": "?"},
    {"type": "assert", "message": "? did not list the shortcuts",
     "expression": "(() => { const d = document.getElementById('sm-shortcuts'); return d.open && d.querySelectorAll('kbd').length === 5; })()"},
    {"type": "press", "key": "t"},
    {"type": "assert", "message": "a shortcut was taken while the list was open", "expression": "document.documentElement.dataset.theme === 'dark'"},
    {"type": "press", "key": "Escape"},
    {"type": "assert", "message": "Escape did not close the list", "expression": "!document.getElementById('sm-shortcuts').open"},

    {"type": "press", "key": "Control+t"},
    {"type": "assert", "message": "Ctrl+t was taken from the browser", "expression": "document.documentElement.dataset.theme === 'dark'"},

    {"type": "press", "key": "]"},
    {"type": "wait", "function": "location.pathname !== JSON.parse(sessionStorage.getItem('smoke')).here", "timeout": 20000},
    {"type": "assert", "message": "] did not go to the next page", "expression": "location.pathname === JSON.parse(sessionStorage.getItem('smoke')).next"},
    {"type": "wait", "function": "window.__smShortcuts === true", "timeout": 15000},
    {"type": "press", "key": "["},
    {"type": "wait", "function": "location.pathname === JSON.parse(sessionStorage.getItem('smoke')).here", "timeout": 20000},
    {"type": "assert", "message": "[ did not go back", "expression": "location.pathname === JSON.parse(sessionStorage.getItem('smoke')).here"}
  ]
}
EOF

# The button of a heading: it goes to the heading, puts the address on the clipboard and says so.
drive copy-link <<'EOF'
{
  "url": "__DOCS__/guides/screenshots/",
  "viewport": {"width": 1280, "height": 900},
  "steps": [
    {"type": "wait", "function": "window.__smShortcuts === true && document.querySelector('.sl-heading-wrapper .sl-anchor-link') !== null", "timeout": 15000},
    {"type": "evaluate", "expression": "window.copied = null; navigator.clipboard.writeText = (text) => { window.copied = text; return Promise.resolve(); }; window.anchor = document.querySelectorAll('.sl-markdown-content .sl-heading-wrapper .sl-anchor-link')[1]; window.id = anchor.getAttribute('href').slice(1); anchor.setAttribute('data-smoke', ''); true"},
    {"type": "assert", "message": "the link of a heading has no title", "expression": "anchor.title === 'Copy link to heading'"},
    {"type": "click", "selector": "[data-smoke]"},
    {"type": "wait", "function": "window.copied !== null", "timeout": 10000},
    {"type": "assert", "message": "the address of the heading was not copied, or the page did not go to it",
     "expression": "copied === location.origin + location.pathname + '#' + id && location.hash === '#' + id"},
    {"type": "assert", "message": "nothing said that the link was copied",
     "expression": "anchor.dataset.feedback === 'Link copied' && document.getElementById('sm-announcer').textContent === 'Link copied'"},
    {"type": "sleep", "ms": 2000},
    {"type": "assert", "message": "the word stayed", "expression": "!('feedback' in anchor.dataset)"}
  ]
}
EOF

if [ "$failures" -ne 0 ]; then
  echo "$failures check(s) failed" >&2
  exit 1
fi
echo "the documentation works in a browser"
