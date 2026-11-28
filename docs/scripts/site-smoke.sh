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
#   language    the switch changes an English page into its Spanish one and back, the Spanish page and its shortcuts are in
#               Spanish and its links stay under /es/, and a page that is not translated yet says so, in English, with the
#               English page as its canonical address
#   glossary    a term of the glossary is linked once on a page, with an underline that is not the colour alone, and the link
#               lands on its entry, which is marked while it is the target of the address
#
# The binary needs a browser it can find (SURFMONKEY_BROWSER_PATH, or Chrome in its usual place). Nothing leaves the machine.
set -euo pipefail

if [ "$#" -lt 1 ]; then
  sed -n '2,20p' "$0" | sed 's/^# \{0,1\}//' >&2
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

# A page that starts a navigation is not polled while it goes: the wait for a function runs in the page, and a navigation that
# interrupts it ends the step with an error of the browser ("Inspected target navigated or closed"), after which the page is taken
# for closed. So after a key or a click that changes page, a wait for the address (the server follows it, and does not run in the page)
# and for the load comes first, or, when the address is not known beforehand, a short sleep.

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
    {"type": "sleep", "ms": 1000},
    {"type": "wait", "function": "location.pathname !== JSON.parse(sessionStorage.getItem('smoke')).here", "timeout": 20000},
    {"type": "assert", "message": "] did not go to the next page", "expression": "location.pathname === JSON.parse(sessionStorage.getItem('smoke')).next"},
    {"type": "wait", "function": "window.__smShortcuts === true", "timeout": 15000},
    {"type": "press", "key": "["},
    {"type": "sleep", "ms": 1000},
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

# The language. The switch of the header (the sidebar has another for a narrow screen) is a select that is invisible on top of its button, so a person's choice is made by setting its value
# and telling the page, which is what the browser does when the menu closes. A page that is not translated is served under the
# language in English (Starlight's fallback), and says in the language of the person that it is not translated.
drive language <<'EOF'
{
  "url": "__DOCS__/getting-started/quick-start/",
  "viewport": {"width": 1280, "height": 900},
  "steps": [
    {"type": "wait", "function": "window.__smShortcuts === true && document.querySelector('.sm-header-end starlight-lang-select select') !== null", "timeout": 15000},
    {"type": "assert", "message": "the English page is not in English, or its switch does not offer English and Spanish with English chosen",
     "expression": "document.documentElement.lang === 'en' && [...document.querySelectorAll('.sm-header-end starlight-lang-select option')].map((o) => o.textContent.trim()).join() === 'English,Español' && document.querySelector('.sm-header-end starlight-lang-select option:checked').textContent.trim() === 'English'"},
    {"type": "assert", "message": "the English page lists a Spanish page that does not exist as an alternate, or none for the one that does",
     "expression": "[...document.querySelectorAll('link[rel=alternate][hreflang]')].map((l) => l.hreflang).sort().join() === 'en,es,x-default'"},
    {"type": "evaluate", "expression": "(() => { const s = document.querySelector('.sm-header-end starlight-lang-select select'); s.value = [...s.options].find((o) => o.textContent.trim() === 'Español').value; s.dispatchEvent(new Event('change', { bubbles: true })); return true; })()"},
    {"type": "wait", "url": "__DOCS__/es/getting-started/quick-start/", "timeout": 20000},
    {"type": "wait", "loadState": "load", "timeout": 20000},
    {"type": "wait", "function": "location.pathname === '/es/getting-started/quick-start/' && window.__smShortcuts === true", "timeout": 20000},
    {"type": "assert", "message": "the Spanish page is not in Spanish: its language, its title, its switch or the words of its menu",
     "expression": "document.documentElement.lang === 'es' && document.querySelector('h1').textContent.trim() === 'Inicio rápido' && document.querySelector('.sm-header-end starlight-lang-select option:checked').textContent.trim() === 'Español' && [...document.querySelectorAll('.sm-header-nav a')].map((a) => a.textContent.trim()).join() === 'Documentación,Referencia de la API,Despliegue,Registro de cambios'"},
    {"type": "assert", "message": "a link to a page, in the menu, at the foot of the page or in the sidebar, leaves the Spanish pages (a file such as openapi.json has one address)",
     "expression": "[...document.querySelectorAll('.sm-header-nav a, .pagination-links a, .sidebar-content a[href]')].filter((a) => new URL(a.href).origin === location.origin && !/\\.[a-z0-9]+$/.test(new URL(a.href).pathname)).every((a) => new URL(a.href).pathname.startsWith('/es/'))"},
    {"type": "press", "key": "?"},
    {"type": "assert", "message": "the list of shortcuts is not in Spanish", "expression": "document.getElementById('sm-shortcuts').open && document.getElementById('sm-shortcuts-title').textContent === 'Atajos de teclado'"},
    {"type": "press", "key": "Escape"},
    {"type": "press", "key": "t"},
    {"type": "assert", "message": "the theme is not announced in Spanish", "expression": "document.getElementById('sm-announcer').textContent === 'Tema claro'"},
    {"type": "press", "key": "t"},

    {"type": "navigate", "url": "__DOCS__/es/guides/screenshots/"},
    {"type": "wait", "function": "window.__smShortcuts === true", "timeout": 15000},
    {"type": "assert", "message": "a page that is not translated does not say so in Spanish, or its text is not marked as English",
     "expression": "document.body.innerText.includes('Esta página aún no está disponible en tu idioma.') && document.querySelector('main').lang === 'en' && document.documentElement.lang === 'es'"},
    {"type": "assert", "message": "a page that is not translated is not the English page for a search engine: its canonical address, its alternates",
     "expression": "new URL(document.querySelector('link[rel=canonical]').href).pathname === '/guides/screenshots/' && document.querySelectorAll('link[rel=alternate][hreflang]').length === 0 && new URL(document.querySelector('link[rel=alternate][type=\"text/markdown\"]').href).pathname === '/guides/screenshots.md'"},
    {"type": "assert", "message": "the switch of a page that is not translated does not offer the English page",
     "expression": "[...document.querySelectorAll('.sm-header-end starlight-lang-select option')].find((o) => o.textContent.trim() === 'English').value.endsWith('/guides/screenshots/')"},
    {"type": "evaluate", "expression": "(() => { const s = document.querySelector('.sm-header-end starlight-lang-select select'); s.value = [...s.options].find((o) => o.textContent.trim() === 'English').value; s.dispatchEvent(new Event('change', { bubbles: true })); return true; })()"},
    {"type": "wait", "url": "__DOCS__/guides/screenshots/", "timeout": 20000},
    {"type": "wait", "loadState": "load", "timeout": 20000},
    {"type": "wait", "function": "location.pathname === '/guides/screenshots/' && window.__smShortcuts === true", "timeout": 20000},
    {"type": "assert", "message": "the English page after the switch is not in English", "expression": "document.documentElement.lang === 'en' && document.querySelector('h1').textContent.trim() === 'Screenshots'"}
  ]
}
EOF

# A term of the glossary: its first use on a page is a link, once, that a person can tell from the text without the colour,
# and it goes to the entry of the glossary, which is marked while it is the target of the address. The entry that was clicked
# is kept in the session storage, since the page that reads it is another page. A link that wraps onto two lines has a box
# whose middle is not on the link, where a click lands on other text, so the check clicks one that stays on a line.
drive glossary <<'EOF'
{
  "url": "__DOCS__/guides/waiting/",
  "viewport": {"width": 1280, "height": 900},
  "steps": [
    {"type": "wait", "function": "document.querySelector('.sl-markdown-content a.sm-term') !== null", "timeout": 15000},
    {"type": "assert", "message": "a term is linked more than once on the page, or a link to the glossary does not go to an entry",
     "expression": "(() => { const hashes = [...document.querySelectorAll('.sl-markdown-content a.sm-term')].map((a) => new URL(a.href).hash); return hashes.length > 0 && new Set(hashes).size === hashes.length && hashes.every((h) => /^#[a-z0-9-]+$/.test(h)); })()"},
    {"type": "assert", "message": "a link to the glossary is not told from the text around it by more than its colour",
     "expression": "(() => { const style = getComputedStyle(document.querySelector('.sl-markdown-content a.sm-term')); return style.textDecorationLine === 'underline' && style.textDecorationStyle === 'dotted'; })()"},
    {"type": "evaluate", "expression": "(() => { const link = [...document.querySelectorAll('.sl-markdown-content a.sm-term')].find((a) => a.getClientRects().length === 1); link.setAttribute('data-smoke', ''); sessionStorage.setItem('smoke', new URL(link.href).hash.slice(1)); return true; })()"},
    {"type": "click", "selector": "[data-smoke]"},
    {"type": "wait", "url": "__DOCS__/reference/glossary/*", "timeout": 20000},
    {"type": "wait", "loadState": "load", "timeout": 20000},
    {"type": "wait", "function": "location.pathname === '/reference/glossary/'", "timeout": 20000},
    {"type": "assert", "message": "the link did not land on its entry of the glossary",
     "expression": "(() => { const id = sessionStorage.getItem('smoke'); const entry = document.getElementById(id); return location.hash === '#' + id && entry !== null && entry.classList.contains('sm-glossary-entry') && entry.querySelector('strong') !== null; })()"},
    {"type": "assert", "message": "the entry that the address names is not marked as the target",
     "expression": "(() => { const entry = document.getElementById(sessionStorage.getItem('smoke')); return entry.matches(':target') && getComputedStyle(entry).backgroundColor !== 'rgba(0, 0, 0, 0)'; })()"},
    {"type": "assert", "message": "the glossary page links its own terms, which would send a reader round in circles",
     "expression": "document.querySelectorAll('.sl-markdown-content a.sm-term').length === 0"}
  ]
}
EOF

if [ "$failures" -ne 0 ]; then
  echo "$failures check(s) failed" >&2
  exit 1
fi
echo "the documentation works in a browser"
