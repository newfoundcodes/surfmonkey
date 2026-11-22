#!/usr/bin/env bash
# smoke-test.sh IMAGE: start an image the way the docs run it (the seccomp
# profile from this directory, the API port published), wait for /health, take
# a screenshot of inline HTML and check that it is a PNG. `surfmonkey doctor`
# from inside the container is printed for the log; it does not decide the
# result. Stops at the first problem and always removes the container.
#
# SMOKE_PORT (default 9876) is the host port; SMOKE_WAIT (default 60) is how
# many seconds the container gets to become healthy.
set -euo pipefail

image="${1:?usage: smoke-test.sh IMAGE}"
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
port="${SMOKE_PORT:-9876}"
wait_seconds="${SMOKE_WAIT:-60}"
name="surfmonkey-smoke-$$"
shot="$(mktemp)"

cleanup() {
  docker rm -f "$name" >/dev/null 2>&1 || true
  rm -f "$shot"
}
trap cleanup EXIT

fail() {
  echo "smoke-test: $*" >&2
  echo "--- container log (last 40 lines)" >&2
  docker logs "$name" 2>&1 | tail -40 >&2 || true
  exit 1
}

docker run -d --name "$name" -p "127.0.0.1:${port}:9876" \
  --security-opt "seccomp=${here}/seccomp.json" "$image" >/dev/null

healthy=""
for _ in $(seq 1 "$wait_seconds"); do
  if curl -sf "http://127.0.0.1:${port}/health" >/dev/null; then
    healthy=1
    break
  fi
  # A container that has already stopped will never become healthy.
  if [[ "$(docker inspect -f '{{.State.Running}}' "$name" 2>/dev/null || echo false)" != "true" ]]; then
    fail "${image} exited before it became healthy"
  fi
  sleep 1
done
[[ -n "$healthy" ]] || fail "${image} was not healthy after ${wait_seconds}s"

code="$(curl -s -o "$shot" -w '%{http_code}' -X POST "http://127.0.0.1:${port}/api/v1/screenshot" \
  -H 'content-type: application/json' -d '{"html":"<h1>smoke test</h1>"}')"
if [[ "$code" != "200" ]]; then
  echo "screenshot answered HTTP ${code}: $(head -c 400 "$shot")" >&2
  fail "${image} could not take a screenshot"
fi
magic="$(head -c 8 "$shot" | od -An -tx1 | tr -d ' \n')"
[[ "$magic" == "89504e470d0a1a0a" ]] || fail "the screenshot from ${image} is not a PNG"

echo "--- surfmonkey doctor inside ${image}"
docker exec "$name" /usr/local/bin/surfmonkey doctor || echo "(doctor reported a problem; see above)"
echo "smoke-test: ${image} ok ($(wc -c <"$shot" | tr -d ' ') byte PNG)"
