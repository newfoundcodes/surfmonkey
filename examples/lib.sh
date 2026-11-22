# shellcheck shell=bash
# What the recipes share: where the server is, how to call it, where the output goes.
#
#   SURFMONKEY_URL      the server, default http://localhost:9876
#   SURFMONKEY_API_KEY  sent as X-API-Key when it is set
#   SITE                the site the recipes work on; by default the fixture site
#                       (python3 examples/fixture/server.py), which has a login, a feed
#                       that loads as you scroll, a form and the other things they need
#   OUT                 the directory the recipes write to, default ./out
#
# Needs curl and jq. The server has to be allowed to open the site: for the fixture on
# localhost that means `surfmonkey serve --profile development`.

SURFMONKEY_URL=${SURFMONKEY_URL:-http://localhost:9876}
SURFMONKEY_URL=${SURFMONKEY_URL%/}
SITE=${SITE:-http://127.0.0.1:8099}
SITE=${SITE%/}
OUT=${OUT:-out}
# shellcheck disable=SC2034 # for the recipes that source this file
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
mkdir -p "$OUT"

for tool in curl jq; do
  command -v "$tool" >/dev/null 2>&1 || {
    echo "$(basename "$0"): $tool is required" >&2
    exit 1
  }
done

# api METHOD PATH [BODY [CONTENT-TYPE]]
# Calls the API and writes the body of the response to standard output, which is
# a file when the response is an image, a PDF or a video. The body is JSON unless
# a content type says otherwise, and @file sends a file. A status of 400 or more
# says what went wrong on standard error and fails the script.
api() {
  local method=$1 path=$2 body=${3:-} type=${4:-application/json} response status
  response=$(mktemp)
  local args=(-sS -X "$method" -o "$response" -w '%{http_code}')
  if [ -n "${SURFMONKEY_API_KEY:-}" ]; then
    args+=(-H "X-API-Key: $SURFMONKEY_API_KEY")
  fi
  if [ -z "$body" ]; then
    status=$(curl "${args[@]}" "$SURFMONKEY_URL$path") || status=000
  elif [ "${body:0:1}" = @ ]; then
    status=$(curl "${args[@]}" -H "Content-Type: $type" --data-binary "$body" "$SURFMONKEY_URL$path") || status=000
  else
    # Through standard input, because a body can be bigger than a command line
    # allows: a baseline image in base64 easily is.
    status=$(printf '%s' "$body" | curl "${args[@]}" -H "Content-Type: $type" --data-binary @- "$SURFMONKEY_URL$path") || status=000
  fi
  if [ "$status" = 000 ]; then
    echo "$method $path: no answer from $SURFMONKEY_URL" >&2
    rm -f "$response"
    return 1
  fi
  if [ "$status" -ge 400 ]; then
    echo "$method $path: HTTP $status" >&2
    explain_error "$response" >&2
    rm -f "$response"
    return 1
  fi
  cat "$response"
  rm -f "$response"
}

# explain_error FILE
# Says what an error response means: the steps that failed when it is a report of
# steps (a failed step fails the whole request, and the report says which), the
# detail of the problem document otherwise, and the body as it came when it is
# neither.
explain_error() {
  local message
  message=$(jq -r '
    if (.steps? | type) == "array" then
      .steps[] | select(.ok == false and (.skipped | not))
      | "  step \(.index) (\(.type)) failed: \(.error.detail // .error.code // "no reason given")"
    elif (.detail? | type) == "string" then
      "  \(.code // "error"): \(.detail)"
    else empty end' "$1" 2>/dev/null) || message=
  if [ -n "$message" ]; then
    echo "$message"
  else
    cat "$1"
    echo
  fi
}

post() { api POST "$1" "$2" "${3:-application/json}"; }
get() { api GET "$1"; }
delete() { api DELETE "$1"; }
