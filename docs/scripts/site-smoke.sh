#!/usr/bin/env bash
# Uses the built documentation in a real browser: what the pages do for the person who reads them.
#
#   site-smoke.sh SURFMONKEY_BINARY [DIST_DIR [DOCSFEEDBACK_BINARY]]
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
#   feedback    only for a site that was built for a collector on this machine (DOCS_FEEDBACK_URL=http://127.0.0.1:PORT) and
#               with the binary of tools/docsfeedback as the third argument, which the script starts on that port: the buttons
#               and the search send what they should, in the language of the page, a tab that is left for a moment does not
#               close the box of a comment, a "no" is sent when the page is left, a browser that says Global Privacy Control sees
#               no buttons and sends nothing, and what the collector kept is what the readers did and no more
#   versions    only for a site that was put together with its versions (tools/docsversions: a versions.json and the folder of a
#               release, from a build with DOCS_VERSIONS=1 and one with DOCS_VERSION=v1): the list of the header offers the
#               development documentation and the releases, a choice goes to the same page there, or to the first page of the
#               version in the language of the reader when the page is not there, the pages of a release are not indexed,
#               /latest/ goes to the newest release with the page and the place in it, the menu of a phone has the list too,
#               and a site that cannot say which versions it has shows none
#
# The binary needs a browser it can find (SURFMONKEY_BROWSER_PATH, or Chrome in its usual place). Nothing leaves the machine: a
# site that was built for a collector somewhere else is driven by a browser that says Global Privacy Control, so what the checks
# type into its search is not sent.
set -euo pipefail

if [ "$#" -lt 1 ]; then
  sed -n '2,31p' "$0" | sed 's/^# \{0,1\}//' >&2
  exit 2
fi
here=$(cd "$(dirname "$0")" && pwd)
bin=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
dist=$(cd "${2:-$here/../dist}" && pwd)
[ -f "$dist/guides/screenshots/index.html" ] || {
  echo "$dist has no built documentation (run npm run build in docs/)" >&2
  exit 1
}
collector=''
if [ -n "${3:-}" ]; then collector=$(cd "$(dirname "$3")" && pwd)/$(basename "$3"); fi
# The collector that the site was built for, if it was (DOCS_FEEDBACK_URL): its address is in the markup of every page.
endpoint=$(sed -n 's/.*data-endpoint="\([^"]*\)".*/\1/p' "$dist/guides/screenshots/index.html" | head -n 1)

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

# A browser that says Global Privacy Control is shown no feedback buttons and sends nothing to a collector, so a site that was built
# for one (and not for one on this machine) does not hear what the checks type into its search. The checks of the feedback
# themselves are the ones that take the signal off (privacy_signal='') for a while.
privacy_signal="Object.defineProperty(Navigator.prototype, 'globalPrivacyControl', {get: () => true, configurable: true});"

# Set while a section of checks does not apply: drive then reads its steps and sends nothing.
skipping=''
# The newest release of a site that has releases (versions.json, from tools/docsversions); empty for one that has none.
latest=''

# drive NAME: runs the steps on stdin in the browser of the server; a failed step prints what it said.
drive() {
  local name=$1 request report code
  if [ -n "$skipping" ]; then
    cat >/dev/null
    return 0
  fi
  request=$(sed -e "s|__API__|$API|g" -e "s|__DOCS__|$DOCS|g" -e "s|__API_FEEDBACK__|$endpoint|g" -e "s|__LATEST__|$latest|g" |
    jq -c --arg script "$privacy_signal" '. + {injectScripts: ((.injectScripts // []) + (if $script == "" then [] else [$script] end))}')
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

# The button of a heading: it goes to the heading, puts the address on the clipboard and says so. Where the browser says
# that it has a pointer that can hover, the button shows only under it, so the heading is hovered first, as a reader does.
drive copy-link <<'EOF'
{
  "url": "__DOCS__/guides/screenshots/",
  "viewport": {"width": 1280, "height": 900},
  "steps": [
    {"type": "wait", "function": "window.__smShortcuts === true && document.querySelector('.sl-heading-wrapper .sl-anchor-link') !== null", "timeout": 15000},
    {"type": "evaluate", "expression": "window.copied = null; navigator.clipboard.writeText = (text) => { window.copied = text; return Promise.resolve(); }; window.anchor = document.querySelectorAll('.sl-markdown-content .sl-heading-wrapper .sl-anchor-link')[1]; window.id = anchor.getAttribute('href').slice(1); anchor.setAttribute('data-smoke', ''); anchor.closest('.sl-heading-wrapper').setAttribute('data-smoke-heading', ''); true"},
    {"type": "assert", "message": "the link of a heading has no title", "expression": "anchor.title === 'Copy link to heading'"},
    {"type": "hover", "selector": "[data-smoke-heading]"},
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

# The versions of the documentation, for a site that was put together with them: the development documentation is the root of the site,
# a release is a folder (/v1/) and /latest/ goes to the newest one. The list of the header (the menu has another for a phone) is read
# from versions.json when the page is read. A choice is a select that is set and told to the page, as for the language. The page of the
# other version is looked for before the reader is sent there: a page that it does not have sends the reader to its first page, which
# is made to happen here by a browser that is told that every page is missing (the pages of both builds are the same).
if [ -f "$dist/versions.json" ]; then latest=$(jq -r '.latest // empty' "$dist/versions.json"); fi
if [ -z "$latest" ] || [ ! -f "$dist/$latest/guides/pdf/index.html" ]; then
  echo "skip  versions (the site was not put together with a release: tools/docsversions assemble)"
  skipping=1
fi

drive versions-switch <<'EOF'
{
  "url": "__DOCS__/guides/pdf/",
  "viewport": {"width": 1280, "height": 900},
  "steps": [
    {"type": "wait", "function": "document.querySelector('.sm-versions-header') && !document.querySelector('.sm-versions-header').hidden", "timeout": 15000},
    {"type": "assert", "message": "the list does not start with the development documentation, or does not mark the newest release",
     "expression": "(() => { const o = [...document.querySelectorAll('#sm-versions-header option')]; return o[0].value === 'next' && o[0].textContent === 'Development' && o[0].selected && o.some((x) => x.value === '__LATEST__' && x.textContent === '__LATEST__ (latest)'); })()"},
    {"type": "assert", "message": "the list has no name, or the development documentation is not indexed",
     "expression": "document.querySelector('label[for=sm-versions-header]').textContent === 'Version' && document.querySelector('meta[name=robots]').content.startsWith('index')"},
    {"type": "evaluate", "expression": "const s = document.querySelector('#sm-versions-header'); s.value = '__LATEST__'; s.dispatchEvent(new Event('change', {bubbles: true})); true"},
    {"type": "wait", "url": "__DOCS__/__LATEST__/guides/pdf/", "timeout": 15000},
    {"type": "wait", "loadState": "load", "timeout": 15000},
    {"type": "assert", "message": "the page of a release is indexed, or links to somewhere that is not its own version",
     "expression": "document.querySelector('meta[name=robots]').content === 'noindex, follow' && [...document.querySelectorAll('.sm-header-nav a')].every((a) => a.getAttribute('href').startsWith('/__LATEST__/'))"},
    {"type": "wait", "function": "document.querySelector('.sm-versions-header') && !document.querySelector('.sm-versions-header').hidden", "timeout": 15000},
    {"type": "assert", "message": "the list of a release does not say that the reader is in it", "expression": "document.querySelector('#sm-versions-header').value === '__LATEST__'"},
    {"type": "evaluate", "expression": "const s = document.querySelector('#sm-versions-header'); s.value = 'next'; s.dispatchEvent(new Event('change', {bubbles: true})); true"},
    {"type": "wait", "url": "__DOCS__/guides/pdf/", "timeout": 15000},
    {"type": "wait", "loadState": "load", "timeout": 15000},
    {"type": "assert", "message": "the reader did not come back to the development documentation", "expression": "location.pathname === '/guides/pdf/' && document.querySelector('meta[name=robots]').content.startsWith('index')"}
  ]
}
EOF

drive versions-missing-page <<'EOF'
{
  "url": "__DOCS__/es/guides/pdf/",
  "viewport": {"width": 1280, "height": 900},
  "injectScripts": ["const asked = window.fetch.bind(window); window.fetch = (url, options) => (options && options.method === 'HEAD' ? Promise.resolve(new Response(null, {status: 404})) : asked(url, options));"],
  "steps": [
    {"type": "wait", "function": "document.querySelector('.sm-versions-header') && !document.querySelector('.sm-versions-header').hidden", "timeout": 15000},
    {"type": "evaluate", "expression": "const s = document.querySelector('#sm-versions-header'); s.value = '__LATEST__'; s.dispatchEvent(new Event('change', {bubbles: true})); true"},
    {"type": "wait", "url": "__DOCS__/__LATEST__/es/", "timeout": 15000},
    {"type": "wait", "loadState": "load", "timeout": 15000},
    {"type": "assert", "message": "a page that the version does not have did not send the reader to the first page of the version, in Spanish", "expression": "location.pathname === '/__LATEST__/es/' && document.documentElement.lang === 'es'"}
  ]
}
EOF

# The page that the stub of /latest/ is for another page, and the place in it is kept. The browser is sent to the stub by the page
# (the stub redirects while it loads, and a navigation that is interrupted by another has no load event to wait for).
drive versions-latest <<'EOF'
{
  "url": "__DOCS__/versions.json",
  "viewport": {"width": 1280, "height": 900},
  "steps": [
    {"type": "evaluate", "expression": "setTimeout(() => location.assign('/latest/guides/pdf/#options'), 0); true"},
    {"type": "wait", "url": "__DOCS__/__LATEST__/guides/pdf/#options", "timeout": 15000},
    {"type": "wait", "loadState": "load", "timeout": 15000},
    {"type": "assert", "message": "/latest/ did not go to the page of the newest release, with the place in it", "expression": "location.pathname === '/__LATEST__/guides/pdf/' && location.hash === '#options'"},
    {"type": "evaluate", "expression": "setTimeout(() => location.assign('/latest/'), 0); true"},
    {"type": "wait", "url": "__DOCS__/__LATEST__/", "timeout": 15000},
    {"type": "wait", "loadState": "load", "timeout": 15000},
    {"type": "assert", "message": "/latest/ did not go to the first page of the newest release", "expression": "location.pathname === '/__LATEST__/'"}
  ]
}
EOF

# On a phone the list is in the menu, below the sections, and not in the header.
drive versions-menu <<'EOF'
{
  "url": "__DOCS__/guides/pdf/",
  "viewport": {"width": 400, "height": 800},
  "steps": [
    {"type": "wait", "function": "document.querySelector('.sm-versions-menu') && !document.querySelector('.sm-versions-menu').hidden", "timeout": 15000},
    {"type": "assert", "message": "the list of the header is shown on a phone", "expression": "document.querySelector('.sm-versions-header').offsetParent === null"},
    {"type": "click", "selector": "button.sl-menu-button"},
    {"type": "wait", "function": "document.getElementById('starlight__sidebar').matches(':popover-open') && document.querySelector('.sm-versions-menu').getBoundingClientRect().height > 0", "timeout": 10000},
    {"type": "assert", "message": "the list of the menu has no label, or says that the reader is elsewhere", "expression": "document.querySelector('label[for=sm-versions-menu]').getBoundingClientRect().width > 20 && document.querySelector('#sm-versions-menu').value === 'next'"},
    {"type": "evaluate", "expression": "const s = document.querySelector('#sm-versions-menu'); s.value = '__LATEST__'; s.dispatchEvent(new Event('change', {bubbles: true})); true"},
    {"type": "wait", "url": "__DOCS__/__LATEST__/guides/pdf/", "timeout": 15000},
    {"type": "wait", "loadState": "load", "timeout": 15000},
    {"type": "assert", "message": "a choice in the menu did not go to the page of the version", "expression": "location.pathname === '/__LATEST__/guides/pdf/'"}
  ]
}
EOF

# A site that cannot say which versions it has shows no list: a manifest that is not there, and one with the development documentation
# alone (the site before its first release). The page is given the answer that the site would, and waits for it to be asked.
drive versions-none <<'EOF'
{
  "url": "__DOCS__/guides/pdf/",
  "viewport": {"width": 1280, "height": 900},
  "injectScripts": ["const asked = window.fetch.bind(window); window.__manifests = []; window.fetch = (url, options) => { if (!String(url).endsWith('/versions.json')) return asked(url, options); window.__manifests.push(url); return Promise.resolve(window.__manifests.length === 1 ? new Response('not found', {status: 404}) : new Response(JSON.stringify({schema: 1, versions: [{id: 'next', kind: 'development', path: '/'}]}), {status: 200})); };"],
  "steps": [
    {"type": "wait", "function": "window.__manifests.length === 1", "timeout": 15000},
    {"type": "sleep", "ms": 500},
    {"type": "assert", "message": "the list is shown for a site that has no versions.json", "expression": "document.querySelector('.sm-versions-header').hidden && document.querySelector('.sm-versions-menu').hidden"}
  ]
}
EOF
drive versions-before-the-first-release <<'EOF'
{
  "url": "__DOCS__/guides/pdf/",
  "viewport": {"width": 1280, "height": 900},
  "injectScripts": ["const asked = window.fetch.bind(window); window.__manifests = []; window.fetch = (url, options) => { if (!String(url).endsWith('/versions.json')) return asked(url, options); window.__manifests.push(url); return Promise.resolve(new Response(JSON.stringify({schema: 1, versions: [{id: 'next', kind: 'development', path: '/'}]}), {status: 200})); };"],
  "steps": [
    {"type": "wait", "function": "window.__manifests.length === 1", "timeout": 15000},
    {"type": "sleep", "ms": 500},
    {"type": "assert", "message": "the list is shown for a site that has no release", "expression": "document.querySelector('.sm-versions-header').hidden && document.querySelector('.sm-versions-menu').hidden"}
  ]
}
EOF
skipping=''

# The feedback buttons and the statistics of the search, for a site that was built for a collector on this machine: the collector
# (tools/docsfeedback) is started on the port that the site was built for, the buttons and the search are used in the browser, and
# what the collector kept is read at the end with its own report. These checks send, so they take the privacy signal off; the one
# that tries it puts it back. Every request is written down by the page itself (window.__sent), so that what was sent is checked
# as well as what was kept: the collector would drop what it should not have been sent, which is not a reason for a page to send it.
feedback=''
case "$endpoint" in
  '') echo "skip  feedback (the site was not built for a collector: DOCS_FEEDBACK_URL)" ;;
  http://127.0.0.1:[0-9]*)
    if [ -z "$collector" ]; then
      echo "skip  feedback (the binary of tools/docsfeedback was not given)"
    else
      feedback=${endpoint##*:}
    fi
    ;;
  *) echo "skip  feedback (the site was built for $endpoint, which is not on this machine)" ;;
esac
if [ -n "$feedback" ]; then
  "$collector" serve -addr "127.0.0.1:$feedback" -db "$work/feedback.db" -origin "$DOCS" -rate 600 >"$work/feedback.log" 2>&1 &
  collector_pid=$!
  pids+=("$collector_pid")
  { wait_for "$endpoint/healthz" && kill -0 "$collector_pid" 2>/dev/null; } || {
    echo "the collector did not come up on port $feedback:" >&2
    cat "$work/feedback.log" >&2
    exit 1
  }
  privacy_signal=''
else
  skipping=1
fi

# A "yes" is sent at once, with the path of the page, the answer and the language, and nothing else; the focus goes to the thanks.
drive feedback-yes <<'EOF'
{
  "url": "__DOCS__/guides/pdf/",
  "viewport": {"width": 1280, "height": 900},
  "injectScripts": ["window.__sent = []; const nativeFetch = window.fetch; window.fetch = function (input, init) { if (String(input).includes('/v1/')) window.__sent.push(String(input) + ' ' + String((init && init.body) || '')); return nativeFetch.apply(this, arguments); };"],
  "steps": [
    {"type": "wait", "function": "(() => { const box = document.querySelector('[data-sm-feedback]'); return box !== null && !box.hidden; })()", "timeout": 15000},
    {"type": "assert", "message": "the foot of the page does not ask in English whether it helped, with a Yes, a No and a link to what is kept",
     "expression": "document.getElementById('sm-feedback-question').textContent === 'Was this page helpful?' && [...document.querySelectorAll('[data-vote]')].map((b) => b.textContent.trim()).join() === 'Yes,No' && new URL(document.querySelector('.sm-feedback-privacy').href).pathname === '/project/privacy/'"},
    {"type": "click", "selector": "[data-vote=yes]"},
    {"type": "wait", "function": "document.querySelector('.sm-feedback-status').textContent === 'Thank you. Your answer was sent.'", "timeout": 10000},
    {"type": "assert", "message": "after the answer its buttons can still be used, or the focus is not on the thanks, where a reader of the screen is told",
     "expression": "[...document.querySelectorAll('[data-vote]')].every((b) => b.disabled) && document.activeElement === document.querySelector('.sm-feedback-status')"},
    {"type": "assert", "message": "the answer was not sent once, as the page, the answer and the language of the page and nothing else",
     "expression": "window.__sent.length === 1 && window.__sent[0] === '__API_FEEDBACK__/v1/feedback {\"page\":\"/guides/pdf/\",\"helpful\":true,\"lang\":\"en\"}'"}
  ]
}
EOF

# A "no" opens a box that holds it: nothing is sent while a person writes, and a tab that is left for a moment does not close the
# box (the page is not left), so what is written is sent with Send, with the comment, in the language of the page.
drive feedback-no-es <<'EOF'
{
  "url": "__DOCS__/es/getting-started/quick-start/",
  "viewport": {"width": 1280, "height": 900},
  "injectScripts": ["window.__sent = []; const nativeFetch = window.fetch; window.fetch = function (input, init) { if (String(input).includes('/v1/')) window.__sent.push(String(input) + ' ' + String((init && init.body) || '')); return nativeFetch.apply(this, arguments); };"],
  "steps": [
    {"type": "wait", "function": "(() => { const box = document.querySelector('[data-sm-feedback]'); return box !== null && !box.hidden; })()", "timeout": 15000},
    {"type": "assert", "message": "the Spanish page does not ask in Spanish, or its link to what is kept does not stay under /es/",
     "expression": "document.getElementById('sm-feedback-question').textContent === '¿Te ha servido esta página?' && [...document.querySelectorAll('[data-vote]')].map((b) => b.textContent.trim()).join() === 'Sí,No' && new URL(document.querySelector('.sm-feedback-privacy').href).pathname === '/es/project/privacy/'"},
    {"type": "click", "selector": "[data-vote=no]"},
    {"type": "wait", "function": "!document.querySelector('.sm-feedback-comment').hidden", "timeout": 5000},
    {"type": "assert", "message": "the box of the comment did not take the cursor, or something was sent before the person said anything",
     "expression": "document.activeElement === document.getElementById('sm-feedback-text') && window.__sent.length === 0 && [...document.querySelectorAll('[data-vote]')].every((b) => b.disabled)"},
    {"type": "type", "text": "Falta el ejemplo de margenes"},
    {"type": "evaluate", "expression": "Object.defineProperty(document, 'visibilityState', {configurable: true, get: () => 'hidden'}); document.dispatchEvent(new Event('visibilitychange')); delete document.visibilityState; true"},
    {"type": "assert", "message": "a tab that was left for a moment sent the answer, or closed the box, or lost what was written",
     "expression": "window.__sent.length === 0 && !document.querySelector('.sm-feedback-comment').hidden && document.getElementById('sm-feedback-text').value === 'Falta el ejemplo de margenes'"},
    {"type": "click", "selector": ".sm-feedback-comment button[type=submit]"},
    {"type": "wait", "function": "document.querySelector('.sm-feedback-status').textContent === 'Gracias. Tu respuesta se ha enviado.'", "timeout": 10000},
    {"type": "assert", "message": "the answer was not sent once, with its comment and the language of the page, or the box stayed open",
     "expression": "window.__sent.length === 1 && window.__sent[0] === '__API_FEEDBACK__/v1/feedback {\"page\":\"/es/getting-started/quick-start/\",\"helpful\":false,\"lang\":\"es\",\"comment\":\"Falta el ejemplo de margenes\"}' && document.querySelector('.sm-feedback-comment').hidden"}
  ]
}
EOF

# A "no" that is not answered further is a vote all the same: it goes with the page that is left, without the words that were half written.
drive feedback-leave <<'EOF'
{
  "url": "__DOCS__/guides/screenshots/",
  "viewport": {"width": 1280, "height": 900},
  "steps": [
    {"type": "wait", "function": "(() => { const box = document.querySelector('[data-sm-feedback]'); return box !== null && !box.hidden; })()", "timeout": 15000},
    {"type": "click", "selector": "[data-vote=no]"},
    {"type": "wait", "function": "!document.querySelector('.sm-feedback-comment').hidden", "timeout": 5000},
    {"type": "type", "text": "half typed words that are never sent"},
    {"type": "navigate", "url": "__DOCS__/guides/waiting/"},
    {"type": "sleep", "ms": 1500}
  ]
}
EOF

# The search: what was asked and how many results it showed are sent once the person has stopped typing and the results have settled,
# the same words are not sent twice, and words that look private (an address of e-mail) are not sent at all. The words that find
# nothing are put into the field at once: typed a letter at a time, the search box can end up showing the results of a shorter word
# under a message about the whole word (it does not drop a search that a newer one has replaced), which the reader would see too and
# the statistics would take as it was shown, but which is not a thing to assert on.
# They are in letters that no page uses: a word that the index does not have is searched for by its start, so most made-up
# words in Latin letters find something.
drive feedback-search <<'EOF'
{
  "url": "__DOCS__/guides/pdf/",
  "viewport": {"width": 1280, "height": 900},
  "injectScripts": ["window.__sent = []; const nativeFetch = window.fetch; window.fetch = function (input, init) { if (String(input).includes('/v1/')) window.__sent.push(String(input) + ' ' + String((init && init.body) || '')); return nativeFetch.apply(this, arguments); };"],
  "steps": [
    {"type": "wait", "function": "(() => { const box = document.querySelector('[data-sm-feedback]'); return box !== null && !box.hidden; })()", "timeout": 15000},
    {"type": "press", "key": "/"},
    {"type": "wait", "function": "document.querySelector('site-search dialog').open && document.activeElement && document.activeElement.matches('.pagefind-ui__search-input')", "timeout": 15000},
    {"type": "type", "text": "pdf margins"},
    {"type": "wait", "function": "window.__sent.length === 1", "timeout": 15000},
    {"type": "evaluate", "expression": "const f = document.activeElement; f.value = 'жщцюъ'; f.dispatchEvent(new Event('input', {bubbles: true})); true"},
    {"type": "wait", "function": "window.__sent.length === 2", "timeout": 15000},
    {"type": "evaluate", "expression": "const f = document.activeElement; f.value = 'someone@example.com'; f.dispatchEvent(new Event('input', {bubbles: true})); true"},
    {"type": "sleep", "ms": 3500},
    {"type": "evaluate", "expression": "const f = document.activeElement; f.value = 'pdf margins'; f.dispatchEvent(new Event('input', {bubbles: true})); true"},
    {"type": "sleep", "ms": 3500},
    {"type": "assert", "message": "the searches that were sent are not the two that were made, once each, with what they showed and the language of the page (an address of e-mail and a repeat are not sent)",
     "expression": "(() => { const sent = window.__sent.map((x) => ({url: x.slice(0, x.indexOf(' ')), body: JSON.parse(x.slice(x.indexOf(' ') + 1))})); return sent.length === 2 && sent.every((x) => x.url === '__API_FEEDBACK__/v1/search' && x.body.lang === 'en') && sent[0].body.query === 'pdf margins' && sent[0].body.results > 0 && sent[1].body.query === 'жщцюъ' && sent[1].body.results === 0; })()"}
  ]
}
EOF

# A browser that says Global Privacy Control is shown no buttons, and its search sends nothing.
privacy_signal="Object.defineProperty(Navigator.prototype, 'globalPrivacyControl', {get: () => true, configurable: true});"
drive feedback-refused <<'EOF'
{
  "url": "__DOCS__/guides/pdf/",
  "viewport": {"width": 1280, "height": 900},
  "injectScripts": ["window.__sent = []; const nativeFetch = window.fetch; window.fetch = function (input, init) { if (String(input).includes('/v1/')) window.__sent.push(String(input) + ' ' + String((init && init.body) || '')); return nativeFetch.apply(this, arguments); };"],
  "steps": [
    {"type": "wait", "function": "window.__smShortcuts === true && document.querySelector('site-search button[data-open-modal]:not([disabled])') !== null", "timeout": 15000},
    {"type": "sleep", "ms": 1500},
    {"type": "assert", "message": "a browser that says Global Privacy Control was shown the feedback buttons",
     "expression": "navigator.globalPrivacyControl === true && document.querySelector('[data-sm-feedback]').hidden === true && document.querySelector('[data-sm-feedback]').getClientRects().length === 0"},
    {"type": "press", "key": "/"},
    {"type": "wait", "function": "document.querySelector('site-search dialog').open && document.activeElement && document.activeElement.matches('.pagefind-ui__search-input')", "timeout": 15000},
    {"type": "type", "text": "browser pool"},
    {"type": "wait", "function": "document.querySelectorAll('.pagefind-ui__result:not(.pagefind-ui__loading)').length > 0", "timeout": 15000},
    {"type": "sleep", "ms": 3500},
    {"type": "assert", "message": "a browser that says Global Privacy Control sent a search to the collector", "expression": "window.__sent.length === 0"}
  ]
}
EOF
skipping=''

# What the collector kept is what the readers did, and no more: the answers, the one comment that was sent (not the words that were
# half written), the two searches (not the address of e-mail, not the repeat, not what a browser that refused typed).
if [ -n "$feedback" ]; then
  report=$("$collector" report -db "$work/feedback.db" -days 1 -min-votes 1 -json)
  kept() { # description, and a jq filter of the report that has to be true
    if printf '%s' "$report" | jq -e "$2" >/dev/null 2>&1; then
      echo "ok    $1"
    else
      echo "FAIL  $1"
      printf '%s' "$report" | jq -c '{votes, helpful, pages, comments, searches, noResults}' 2>/dev/null | head -c 1500 | sed 's/^/      /'
      echo
      failures=$((failures + 1))
    fi
  }
  kept feedback-kept-votes '.votes == 3 and .helpful == 1 and ([.pages[] | select(.page == "/guides/pdf/" and .yes == 1 and .no == 0)] | length) == 1 and ([.pages[] | select(.page == "/es/getting-started/quick-start/" and .no == 1)] | length) == 1 and ([.pages[] | select(.page == "/guides/screenshots/" and .no == 1)] | length) == 1'
  kept feedback-kept-comment '(.comments | length) == 1 and .comments[0].page == "/es/getting-started/quick-start/" and .comments[0].lang == "es" and .comments[0].text == "Falta el ejemplo de margenes"'
  kept feedback-kept-searches '([.searches[].query] | sort) == ["pdf margins", "жщцюъ"] and ([.noResults[].query] == ["жщцюъ"]) and ([.searches[] | select(.query == "pdf margins")][0].count == 1)'
fi

if [ "$failures" -ne 0 ]; then
  echo "$failures check(s) failed" >&2
  exit 1
fi
echo "the documentation works in a browser"
