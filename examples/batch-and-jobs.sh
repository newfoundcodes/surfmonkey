#!/usr/bin/env bash
# title: Render many pages at once, or in the background
# group: Scale
# summary: Screenshot a list of pages in one request, then queue a PDF as a job and collect it when it is done.
# endpoints: POST /api/v1/batch, POST /api/v1/jobs, GET /api/v1/jobs/{jobId}, GET /api/v1/jobs/{jobId}/result
#
# `batch` runs up to 25 operations of any one-shot kind in parallel and returns one
# result for each, in order; one page failing does not fail the rest. Images come back as
# base64 in the result. A **job** is for work that should not hold a connection open: you
# get an id at once (202), the server renders it on a worker, and you poll, or pass
# `callbackUrl` and be called when it is done. Send an `Idempotency-Key` so a retried
# submission cannot queue the same document twice.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"

PAGE_PATHS=${PAGE_PATHS:-"/ /products /article /feed"}
mkdir -p "$OUT/batch"

operations=$(for path in $PAGE_PATHS; do
  id=$(printf '%s' "${path#/}" | tr '/' '-')
  jq -n --arg id "${id:-home}" --arg url "$SITE$path" '{id: $id, type: "screenshot", request: {url: $url, viewport: {width: 1024, height: 640}}}'
done | jq -s .)

result=$(post /api/v1/batch "$(jq -n --argjson operations "$operations" '{operations: $operations, concurrency: 4}')")
jq -r '.results[] | select(.ok) | [.id, .result.data] | @tsv' <<<"$result" | while IFS=$'\t' read -r id data; do
  printf '%s' "$data" | base64 --decode >"$OUT/batch/$id.png"
done
jq -r '"batch: \(.succeeded) ok, \(.failed) failed in \(.durationMs) ms"' <<<"$result"
jq -r '.results[] | select(.ok | not) | "  failed: \(.id): \(.error.code)"' <<<"$result"
ls "$OUT/batch"

# The same kind of work as a background job.
job=$(api POST /api/v1/jobs "$(jq -n --arg url "$SITE/article" '{type: "pdf", request: {url: $url, format: "A4", printBackground: true}}')" application/json)
id=$(jq -r .id <<<"$job")
echo "queued job $id"

status=queued
for _ in $(seq 1 100); do
  status=$(get "/api/v1/jobs/$id" | jq -r .status)
  case "$status" in succeeded | failed | canceled) break ;; esac
  sleep 0.2
done
if [ "$status" != succeeded ]; then
  echo "job $id ended as $status" >&2
  get "/api/v1/jobs/$id" | jq .error >&2
  exit 1
fi

get "/api/v1/jobs/$id/result" >"$OUT/job.pdf"
echo "job $id succeeded: wrote $OUT/job.pdf ($(wc -c <"$OUT/job.pdf" | tr -d ' ') bytes)"
