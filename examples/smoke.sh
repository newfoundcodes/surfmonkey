#!/usr/bin/env bash
# Runs every recipe of the cookbook against a real server and checks what each one
# produced: the kind and size of the files, the fields of the JSON, the exit status of the
# recipes that are meant to fail a build.
#
#   smoke.sh SURFMONKEY_BINARY [RECIPE...]
#
# The binary needs a browser it can find (SURFMONKEY_BROWSER_PATH, or Chrome in its usual
# place). The recipes work on the fixture site in examples/fixture, a throwaway local
# server, so nothing leaves the machine. Name recipes to run only those. A recipe without
# a check_<name> function below is an error, so a new recipe cannot be added untested.
set -euo pipefail

if [ "$#" -lt 1 ]; then
  sed -n '2,11p' "$0" | sed 's/^# \{0,1\}//' >&2
  exit 2
fi
here=$(cd "$(dirname "$0")" && pwd)
bin=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
shift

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

site_port=$(free_port)
api_port=$(free_port)
export SITE="http://127.0.0.1:${site_port}"
export SURFMONKEY_URL="http://127.0.0.1:${api_port}"
unset SURFMONKEY_API_KEY

python3 "$here/fixture/server.py" --port "$site_port" >"$work/fixture.log" 2>&1 &
pids+=("$!")
# The development profile lets the browser open a page on localhost.
"$bin" serve --profile development --server.host 127.0.0.1 --server.port "$api_port" \
  --logging.level warn >"$work/server.log" 2>&1 &
pids+=("$!")
if ! wait_for "$SITE/health"; then
  echo "the fixture site did not come up:" >&2
  cat "$work/fixture.log" >&2
  exit 1
fi
if ! wait_for "$SURFMONKEY_URL/health"; then
  echo "the server did not come up:" >&2
  tail -20 "$work/server.log" >&2
  exit 1
fi

mkdir "$work/logs" "$work/out"
failures=()
current=
log=/dev/null
OUT=

# --- helpers -------------------------------------------------------------------------

hex() { head -c "$2" "$1" | od -An -tx1 | tr -d ' \n'; }
is_png() { [ "$(hex "$1" 4)" = 89504e47 ]; }
is_jpeg() { [ "$(hex "$1" 3)" = ffd8ff ]; }
is_webm() { [ "$(hex "$1" 4)" = 1a45dfa3 ]; }
is_mp4() { [ "$(head -c 8 "$1" | tail -c 4)" = ftyp ]; }
# A video is named after what is inside it: MP4 from recent Chrome, WebM from older builds.
is_named_video() { case $1 in *.mp4) is_mp4 "$1" ;; *.webm) is_webm "$1" ;; *) false ;; esac; }
video_file() { find "$OUT" -maxdepth 1 -name 'flow.*' | head -1; }
is_pdf() { [ "$(head -c 5 "$1")" = '%PDF-' ]; }
png_size() { python3 -I -c 'import struct, sys; print(*struct.unpack(">II", open(sys.argv[1], "rb").read(24)[16:24]))' "$1"; }
size_is() { [ "$(png_size "$1")" = "$2 $3" ]; }
width_is() { [ "$(png_size "$1" | cut -d' ' -f1)" = "$2" ]; }
bigger_than() { [ "$(wc -c <"$1" | tr -d ' ')" -gt "$2" ]; }
pdf_info() { curl -sf -X POST "$SURFMONKEY_URL/api/v1/pdf/info" -H 'Content-Type: application/pdf' --data-binary @"$1"; }
pdf_says() { pdf_info "$1" | jq -e "$2" >/dev/null; } # file, jq expression that must be true
json_says() { jq -e "$2" "$1" >/dev/null; }           # file, jq expression that must be true
log_has() { grep -q -- "$1" "$log"; }
log_lacks() { ! grep -q -- "$1" "$log"; }
exit_status() { # expected status, command...: the command must exit with exactly that status
  local want=$1 got=0
  shift
  "$@" || got=$?
  [ "$got" -eq "$want" ]
}

run() { # NAME [VAR=value ...]: run a recipe and keep what it printed in $log
  local name=$1
  shift
  env "$@" bash "$here/$name.sh" >"$log" 2>&1
}

check() { # what, command...
  local what=$1
  shift
  if "$@" >/dev/null 2>&1; then
    printf '  ok    %s\n' "$what"
  else
    printf '  FAIL  %s\n' "$what"
    tail -n 15 "$log" | sed 's/^/        | /'
    failures+=("$current: $what")
  fi
}

# --- one check per recipe --------------------------------------------------------------

check_screenshot() {
  check "the recipe succeeds" run screenshot
  check "writes a PNG" is_png "$OUT/screenshot.png"
  check "is twice the 1280 px viewport wide (deviceScaleFactor 2)" width_is "$OUT/screenshot.png" 2560
}

check_mobile_dark_screenshot() {
  check "the recipe succeeds" run mobile-dark-screenshot
  check "writes a JPEG" is_jpeg "$OUT/phone-dark.jpg"
  check "is as wide as an iPhone 14 Pro screen (393 px at 3x)" bash -c "file '$OUT/phone-dark.jpg' | grep -q 1179x"
}

check_pdf() {
  check "the recipe succeeds" run pdf
  check "writes a PDF" is_pdf "$OUT/article.pdf"
  check "titled after the page" pdf_says "$OUT/article.pdf" '.pages >= 1 and .title == "How headless browsers render pages"'
}

check_invoice_pdf() {
  check "the recipe succeeds" run invoice-pdf
  check "writes a one-page PDF" pdf_says "$OUT/invoice.pdf" '.pages == 1'
  check "carries the invoice number in its title" pdf_says "$OUT/invoice.pdf" '.title == "Invoice 2026-0042" and .author == "Example Ltd"'
}

check_og_image() {
  check "the recipe succeeds" run og-image
  check "writes a 1200x630 PNG" size_is "$OUT/og-image.png" 1200 630
}

check_merge_pdfs() {
  check "the recipe succeeds" run merge-pdfs
  check "writes a PDF" is_pdf "$OUT/report.pdf"
  check "joins the three documents under one title" pdf_says "$OUT/report.pdf" '.pages >= 3 and .title == "Quarterly report"'
}

check_login_and_capture() {
  check "the recipe succeeds" run login-and-capture
  check "writes a PNG of the account page" is_png "$OUT/account.png"
  check "reads the three orders" json_says "$OUT/orders.json" 'length == 3 and .[0].id == "A-1001" and (.[0].total | test("^[0-9.]+$"))'
  check "fails with a clear message on a wrong password" exit_status 1 run login-and-capture LOGIN_PASSWORD=wrong
  check "and says what went wrong" log_has "did not reach the account page"
}

check_reuse_login() {
  check "the first run logs in" run reuse-login
  check "and says so" log_has "logging in"
  check "saves the cookies" json_says "$OUT/state.json" '.cookies | length >= 1'
  check "opens the account page" is_png "$OUT/account-reused.png"
  check "the second run starts from the saved login" run reuse-login
  check "without logging in again" log_lacks "yet: logging in"
}

check_infinite_scroll() {
  check "the recipe succeeds" run infinite-scroll
  check "scrolls until all 50 posts have loaded" json_says "$OUT/posts.json" 'length == 50 and .[0].title != "" and .[49].body != ""'
}

check_extract_products() {
  check "the recipe succeeds" run extract-products
  check "reads the 12 products" json_says "$OUT/products.json" 'length == 12'
  check "with a SKU, an absolute link and a numeric price" json_says "$OUT/products.json" '.[0].sku == "SKU-001" and (.[0].url | startswith("http")) and .[0].price == "9.99"'
  check "and the stock of each" json_says "$OUT/products.json" 'map(.stock) | (index("In stock") != null) and (index("Sold out") != null)'
}

check_page_to_text() {
  check "the recipe succeeds" run page-to-text
  check "writes Markdown with the title first" bash -c "head -1 '$OUT/page.md' | grep -qx '# How headless browsers render pages'"
  check "includes the article" grep -q "A browser turns a URL into pixels" "$OUT/page.md"
  check "without the navigation around it" bash -c "! grep -q Fixture '$OUT/page.md'"
}

check_fill_form() {
  check "the recipe succeeds" run fill-form
  check "the site received every field" bash -c "grep -q 'plan: pro' '$OUT/form-received.txt' && grep -q 'topic: support' '$OUT/form-received.txt' && grep -q 'newsletter: yes' '$OUT/form-received.txt'"
  check "writes a PNG of the thank-you page" is_png "$OUT/form-submitted.png"
}

check_visual_regression() {
  check "the first run takes a baseline" run visual-regression
  check "and saves it" is_png "$OUT/baseline.png"
  check "the same page matches it" run visual-regression
  check "and says so" log_has "matches the baseline"
  check "a changed page exits with 1" exit_status 1 run visual-regression URL="$SITE/visual?v=2"
  check "and says by how much" log_has "differs from the baseline"
  check "and leaves a picture of the difference" is_png "$OUT/diff.png"
  check "UPDATE_BASELINE=1 accepts the change" run visual-regression URL="$SITE/visual?v=2" UPDATE_BASELINE=1
  check "which then matches" run visual-regression URL="$SITE/visual?v=2"
}

check_record_flow() {
  if [ "$(curl -sf "$SURFMONKEY_URL/api/v1/capabilities" | jq -r '.browser.recording')" != true ]; then
    echo "  skip  this browser cannot record"
    return
  fi
  check "the recipe succeeds" run record-flow
  check "writes a video named after its container" is_named_video "$(video_file)"
  check "with some frames in it" bigger_than "$(video_file)" 5000
  rm -f "$OUT"/flow.*
  check "a failed step still keeps the recording, and exits 1" exit_status 1 run record-flow LOGIN_PASSWORD=wrong
  check "of the failure" is_named_video "$(video_file)"
}

check_monitor_changes() {
  curl -sf "$SITE/changing/reset" >/dev/null
  check "the first run only records the value" run monitor-changes
  check "and exits 0" log_has "now '\$100.00'"
  check "a second run sees no change" run monitor-changes
  check "and says so" log_has "no change"
  curl -sf "$SITE/changing/bump" >/dev/null
  check "after the price moves the run exits 1" exit_status 1 run monitor-changes
  check "reports both values" log_has "'\$100.00' -> '\$105.00'"
  check "and keeps a picture of the element" is_png "$OUT/monitor-changed.png"
  check "then reports it only once" run monitor-changes
}

check_block_trackers() {
  check "the recipe succeeds" run block-trackers
  check "loads all 5 requests when nothing is blocked" log_has "5 requests loaded,  0 blocked"
  check "blocks the 4 tracker requests when asked" log_has "1 requests loaded,  4 blocked"
  check "writes a PNG" is_png "$OUT/no-trackers.png"
}

check_har_and_audit() {
  check "the recipe succeeds within the default budgets" run har-and-audit
  check "saves a HAR with the 5 requests of the page" json_says "$OUT/page.har" '.log.version == "1.2" and (.log.entries | length) == 5'
  check "lists the slowest requests" log_has "slowest requests"
  check "fails the build when the request budget is exceeded" exit_status 1 run har-and-audit MAX_REQUESTS=2
  check "and names the budget" log_has "FAIL  requests: 5 requests (budget 2)"
  check "and when the weight budget is exceeded" exit_status 1 run har-and-audit MAX_KB=1
}

check_wait_for_spa() {
  check "the recipe succeeds" run wait-for-spa
  check "finds nothing before the page has drawn itself" log_has "without waiting: 0 items"
  check "finds the three items once it has" json_says "$OUT/spa-items.json" 'map(.text) == ["alpha", "beta", "gamma"]'
}

check_download_file() {
  check "the recipe succeeds" run download-file
  check "keeps the file under the name the site suggested" bash -c "head -1 '$OUT/report.csv' | grep -qx 'id,name,total'"
}

check_batch_and_jobs() {
  check "the recipe succeeds" run batch-and-jobs
  check "writes one PNG per page" bash -c "for n in home products article feed; do head -c 4 '$OUT/batch/'\$n.png | od -An -tx1 | grep -q '89 50 4e 47' || exit 1; done"
  check "reports no failures" log_has "4 ok, 0 failed"
  check "collects the PDF of the job" is_pdf "$OUT/job.pdf"
}

# --- driver --------------------------------------------------------------------------------

if [ "$#" -gt 0 ]; then
  recipes=("$@")
else
  recipes=()
  for script in "$here"/*.sh; do
    name=$(basename "$script" .sh)
    case $name in lib | smoke) continue ;; esac
    recipes+=("$name")
  done
fi

for name in "${recipes[@]}"; do
  current=$name
  fn=check_${name//-/_}
  if ! declare -F "$fn" >/dev/null; then
    echo "== $name"
    echo "  FAIL  smoke.sh has no $fn"
    failures+=("$name: no check")
    continue
  fi
  echo "== $name"
  export OUT="$work/out/$name"
  mkdir -p "$OUT"
  log="$work/logs/$name.log"
  : >"$log"
  "$fn"
  check "is listed in examples/README.md" grep -qF "[\`$name.sh\`]" "$here/README.md"
done

echo
if [ "${#failures[@]}" -gt 0 ]; then
  echo "${#failures[@]} check(s) failed:" >&2
  printf '  %s\n' "${failures[@]}" >&2
  exit 1
fi
echo "all ${#recipes[@]} recipes passed"
