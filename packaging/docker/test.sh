#!/usr/bin/env bash
# test.sh: checks of the container image helpers that need no Docker daemon.
#
#   - browser-version.sh reads the pinned Chromium version and refuses
#     anything that is not one;
#   - smoke-test.sh is run against a stub `docker` and a fake API server, to
#     cover how it starts the image, what it accepts and how it fails;
#   - the four Dockerfiles keep the properties the rest of the project relies
#     on, and the system-browser configuration is valid.
#
# It does not build or run an image: those need Docker (see the docker
# workflow, which does both for every variant on pull requests).
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$here/../.." && pwd)"
work="$(mktemp -d)"
srv=""
trap '[[ -z "$srv" ]] || kill "$srv" 2>/dev/null || true; rm -rf "$work"' EXIT

passed=0
failed=0
ok() { passed=$((passed + 1)); echo "ok   $*"; }
bad() { failed=$((failed + 1)); echo "FAIL $*"; }
# check DESCRIPTION CMD...: passes when CMD succeeds.
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then ok "$what"; else bad "$what"; fi
}
# contains DESCRIPTION TEXT NEEDLE: passes when TEXT contains NEEDLE (a fixed
# string).
contains() {
  if grep -q -F -e "$3" <<<"$2"; then ok "$1"; else bad "$1 (no '${3}' in: ${2})"; fi
}
# expect_fail DESCRIPTION PATTERN CMD...: passes when CMD fails and its
# combined output matches PATTERN.
expect_fail() {
  local what="$1" pattern="$2" out
  shift 2
  if out="$("$@" 2>&1)"; then
    bad "$what (succeeded)"
  elif grep -q -e "$pattern" <<<"$out"; then
    ok "$what"
  else
    bad "$what (output did not match '${pattern}': ${out})"
  fi
}

# --- browser-version.sh --------------------------------------------------------
bv="$here/browser-version.sh"
lock="$root/internal/bundled/browsers.lock.json"

want="$(jq -r .version "$lock")"
out="$("$bv" "$lock")"
contains "browser-version reads the pinned version (${want})" "$out" "version=${want}"
major="${want%%.*}"
contains "browser-version derives the minor (${major}.0)" "$out" "minor=${major}.0"
contains "browser-version derives the major (${major})" "$out" "major=${major}"

printf '{"version":"159.0.9999.1"}' >"$work/other.json"
contains "browser-version follows the file it is given" "$("$bv" "$work/other.json")" "minor=159.0"

printf '{"name":"chrome-headless-shell"}' >"$work/none.json"
expect_fail "browser-version rejects a lock file without a version" 'no "version" field' "$bv" "$work/none.json"
printf '{"version":"v158"}' >"$work/bad.json"
expect_fail "browser-version rejects a malformed version" 'not a Chromium version' "$bv" "$work/bad.json"
printf '{"version":"158.0.8127"}' >"$work/short.json"
expect_fail "browser-version rejects a three part version" 'not a Chromium version' "$bv" "$work/short.json"
expect_fail "browser-version names a missing file" 'not found' "$bv" "$work/missing.json"

# --- smoke-test.sh -------------------------------------------------------------
cat >"$work/fake-api.py" <<'PYEOF'
# fake-api.py PORT HEALTH_STATUS SCREENSHOT_STATUS png|html
import http.server, sys

port, health, shot_status, kind = int(sys.argv[1]), int(sys.argv[2]), int(sys.argv[3]), sys.argv[4]


class Handler(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        self.send_response(health)
        self.end_headers()
        self.wfile.write(b"{}")

    def do_POST(self):
        self.rfile.read(int(self.headers.get("content-length", 0)))
        body = b"\x89PNG\r\n\x1a\n" + b"x" * 100 if kind == "png" else b"<html>not an image</html>"
        self.send_response(shot_status)
        self.end_headers()
        self.wfile.write(body)


http.server.ThreadingHTTPServer(("127.0.0.1", port), Handler).serve_forever()
PYEOF

mkdir -p "$work/bin"
cat >"$work/bin/docker" <<'SHEOF'
#!/usr/bin/env bash
echo "docker $*" >>"$DOCKER_LOG"
case "$1" in
  run) echo "stub-container-id" ;;
  inspect) echo "${STUB_RUNNING:-true}" ;;
  logs) echo "stub container log line" ;;
  exec) echo "[ OK ] stub doctor"; exit "${STUB_DOCTOR_EXIT:-0}" ;;
esac
SHEOF
chmod +x "$work/bin/docker"

port="$(python3 -I -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
serve() { # HEALTH_STATUS SCREENSHOT_STATUS png|html
  python3 -I "$work/fake-api.py" "$port" "$@" &
  srv=$!
  for _ in $(seq 1 50); do
    (exec 3<>"/dev/tcp/127.0.0.1/${port}") 2>/dev/null && return 0
    sleep 0.1
  done
  echo "fake API did not start" >&2
  return 1
}
unserve() {
  kill "$srv" 2>/dev/null || true
  wait "$srv" 2>/dev/null || true
  srv=""
}
smoke() { # IMAGE; the stub docker is first on PATH
  : >"$work/docker.log"
  PATH="$work/bin:$PATH" DOCKER_LOG="$work/docker.log" SMOKE_PORT="$port" SMOKE_WAIT=2 "$here/smoke-test.sh" "$@"
}

serve 200 200 png
if out="$(smoke surfmonkey:test 2>&1)"; then ok "smoke test passes for a healthy image that takes a PNG screenshot"; else bad "happy path failed: ${out}"; fi
contains "smoke test reports the image it checked" "$out" "smoke-test: surfmonkey:test ok"
contains "image is started with the shipped seccomp profile" "$(cat "$work/docker.log")" "--security-opt seccomp=${here}/seccomp.json"
contains "API port is published on loopback only" "$(cat "$work/docker.log")" "-p 127.0.0.1:${port}:9876"
contains "container is removed after a pass" "$(cat "$work/docker.log")" "docker rm -f surfmonkey-smoke-"
contains "doctor is printed from inside the container" "$(cat "$work/docker.log")" "/usr/local/bin/surfmonkey doctor"
unserve

serve 200 200 png
if STUB_DOCTOR_EXIT=1 smoke surfmonkey:test >"$work/out.txt" 2>&1; then
  ok "a doctor warning does not fail the smoke test"
else
  bad "doctor decided the result: $(cat "$work/out.txt")"
fi
contains "a failing doctor is still reported" "$(cat "$work/out.txt")" "doctor reported a problem"
unserve

serve 503 200 png
expect_fail "smoke test fails when the image never becomes healthy" "was not healthy after 2s" smoke surfmonkey:test
contains "container is removed after a failure" "$(cat "$work/docker.log")" "docker rm -f surfmonkey-smoke-"
expect_fail "smoke test prints the container log on failure" "stub container log line" smoke surfmonkey:test
STUB_RUNNING=false expect_fail "smoke test stops early when the container has exited" "exited before it became healthy" smoke surfmonkey:test
unserve

serve 200 500 png
expect_fail "smoke test fails when the screenshot request fails" "could not take a screenshot" smoke surfmonkey:test
unserve

serve 200 200 html
expect_fail "smoke test fails when the screenshot is not a PNG" "is not a PNG" smoke surfmonkey:test
unserve

expect_fail "smoke test needs an image argument" "usage: smoke-test.sh IMAGE" "$here/smoke-test.sh"

# --- distroless-rootfs.sh ------------------------------------------------------
# It leaves to the base image the libraries of glibc and the GCC runtime, and only those.
skip="$(sed -n "s/^skip='\(.*\)'$/\1/p" "$here/distroless-rootfs.sh")"
for lib in ld-linux-x86-64.so.2 ld-linux-aarch64.so.1 libc.so.6 libm.so.6 libpthread.so.0 libnss_files.so.2 libstdc++.so.6 libgcc_s.so.1; do
  check "distroless leaves ${lib} to the base image" grep -q -E "$skip" <<<"$lib"
done
for lib in libmount.so.1 libcap.so.2 libcrypto.so.3 libmd.so.0 libnss3.so libudev.so.1; do
  if grep -q -E "$skip" <<<"$lib"; then bad "distroless leaves ${lib} out, which the base image does not have"; else ok "distroless copies ${lib}"; fi
done

# --- the Dockerfiles -----------------------------------------------------------
cd "$root"
embedded=(Dockerfile Dockerfile.distroless)
system=(Dockerfile.slim Dockerfile.alpine)

for f in "${embedded[@]}"; do
  check "${f} embeds the browser (-tags bundled)" grep -q -e '-tags bundled' "$f"
done
for f in "${system[@]}"; do
  if grep -q -e '-tags bundled' -e 'tools/bundle' < <(grep -v '^[[:space:]]*#' "$f"); then
    bad "${f} must not embed or fetch a browser"
  else
    ok "${f} builds the binary without a browser"
  fi
  check "${f} uses the shared system-browser configuration" grep -q 'COPY packaging/docker/config.system.yaml /etc/surfmonkey/config.yaml' "$f"
done
for f in "${embedded[@]}" "${system[@]}"; do
  check "${f} runs as an unprivileged user" grep -q -E '^USER (surfmonkey|65532)' "$f"
  check "${f} has a health check" grep -q '^HEALTHCHECK' "$f"
  check "${f} starts under tini" grep -q -E '^ENTRYPOINT \["/(usr/bin|sbin)/tini"' "$f"
  check "${f} publishes the API port" grep -q '^EXPOSE 9876' "$f"
done

# VOLUME must come after the steps that write into /var/lib/surfmonkey, or the
# builder may discard what they wrote.
line_of() { grep -n -E "$1" "$2" | tail -1 | cut -d: -f1; }
for f in Dockerfile Dockerfile.slim Dockerfile.alpine; do
  vol="$(line_of '^VOLUME' "$f")"
  step="$(line_of 'surfmonkey (doctor|browser install --warm)|surfmonkey doctor' "$f")"
  if [[ -n "$vol" && -n "$step" && "$vol" -gt "$step" ]]; then ok "${f} declares its volume after the warm-up step"; else bad "${f}: VOLUME (line ${vol:-none}) must follow the warm-up (line ${step:-none})"; fi
done

for f in "${system[@]}"; do
  check "${f} fails the build when the browser check fails" grep -q 'cat /tmp/doctor.txt; exit 1' "$f"
done

if go run ./cmd/surfmonkey doctor --skip-browser --config packaging/docker/config.system.yaml >"$work/doctor.txt" 2>&1; then
  contains "config.system.yaml is a valid configuration" "$(cat "$work/doctor.txt")" "configuration is valid"
else
  bad "config.system.yaml is rejected: $(cat "$work/doctor.txt")"
fi
check "config.system.yaml names the system browser" grep -q -E '^  source: system' packaging/docker/config.system.yaml

echo
echo "${passed} passed, ${failed} failed"
[[ "$failed" -eq 0 ]]
