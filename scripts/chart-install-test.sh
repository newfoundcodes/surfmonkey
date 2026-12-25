#!/usr/bin/env bash
# Installs the Helm chart into the cluster kubectl points at, once for every
# values file in charts/surfmonkey/ci, and checks what a template cannot:
#
#   * the pods become ready under the chart's security context (read-only root
#     file system, no capabilities, the runtime's default seccomp profile);
#   * `helm test` reaches the service from inside the cluster;
#   * a request through the service renders a page (a PNG comes back);
#   * `helm upgrade` keeps the keys the chart generated.
#
# The images are not pulled: build them and load them into the cluster first,
# which is what .github/workflows/chart.yml does with kind:
#
#   docker build -t surfmonkey:ci .
#   docker build -f Dockerfile.distroless -t surfmonkey:ci-distroless .
#   kind load docker-image surfmonkey:ci surfmonkey:ci-distroless
#   scripts/chart-install-test.sh
#
# Settings (environment):
#   CHART              chart directory                      (charts/surfmonkey)
#   IMAGE_REPOSITORY   image the pods run                   (surfmonkey)
#   IMAGE_TAG          its tag; the distroless set appends -distroless (ci)
#   IMAGE_PULL_POLICY  Never for images loaded into the node (Never)
#   TIMEOUT            how long to wait for a release       (5m)
#   WAIT               false only creates the objects: no pods are waited for,
#                      tested or rendered through (for an API server without nodes)
#   KEEP               true leaves the last release in place for inspection
set -euo pipefail

chart="${CHART:-charts/surfmonkey}"
repository="${IMAGE_REPOSITORY:-surfmonkey}"
tag="${IMAGE_TAG:-ci}"
pull_policy="${IMAGE_PULL_POLICY:-Never}"
timeout="${TIMEOUT:-5m}"
wait_for_pods="${WAIT:-true}"
keep="${KEEP:-false}"
release="sm"
service="${release}-surfmonkey"
secret="${release}-surfmonkey-keys"
local_port="${LOCAL_PORT:-18976}"

log() { printf '\n==> %s\n' "$*"; }
fail() { printf '\nFAILED: %s\n' "$*" >&2; exit 1; }

namespace=""
port_forward_pid=""

# On any failure show what a person debugging the run would ask for first.
dump() {
  [ -n "$namespace" ] || return 0
  printf '\n----- state of namespace %s -----\n' "$namespace" >&2
  kubectl --namespace "$namespace" get all,pvc,hpa,pdb,ingress,networkpolicy -o wide >&2 || true
  kubectl --namespace "$namespace" describe pods >&2 || true
  kubectl --namespace "$namespace" logs --all-containers --prefix --tail=200 \
    --selector "app.kubernetes.io/instance=${release}" >&2 || true
  kubectl --namespace "$namespace" get events --sort-by=.lastTimestamp >&2 || true
}

cleanup() {
  status=$?
  if [ -n "$port_forward_pid" ]; then kill "$port_forward_pid" 2>/dev/null || true; fi
  if [ "$status" -ne 0 ]; then dump; fi
  if [ "$keep" != true ] && [ -n "$namespace" ]; then
    helm --namespace "$namespace" uninstall "$release" >/dev/null 2>&1 || true
    kubectl delete namespace "$namespace" --wait=false >/dev/null 2>&1 || true
  fi
  exit "$status"
}
trap cleanup EXIT

helm_flags() {
  printf '%s\n' \
    --namespace "$namespace" \
    -f "$1" \
    --set "image.repository=${repository}" \
    --set-string "image.tag=${tag}" \
    --set "image.pullPolicy=${pull_policy}"
}

install() {
  values="$1"
  mapfile -t flags < <(helm_flags "$values")
  extra=()
  if [ "$wait_for_pods" = true ]; then extra+=(--wait --timeout "$timeout"); fi
  helm upgrade --install "$release" "$chart" "${flags[@]}" "${extra[@]}" "${@:2}"
}

# render asks the service for a screenshot and checks the PNG signature.
render() {
  key=""
  if kubectl --namespace "$namespace" get secret "$secret" >/dev/null 2>&1; then
    key="$(kubectl --namespace "$namespace" get secret "$secret" -o jsonpath='{.data.api-keys}' | base64 -d | head -n1)"
  fi
  kubectl --namespace "$namespace" port-forward "service/${service}" "${local_port}:80" >/dev/null 2>&1 &
  port_forward_pid=$!
  for _ in $(seq 1 30); do
    if curl -sf "http://127.0.0.1:${local_port}/health" >/dev/null 2>&1; then break; fi
    sleep 1
  done
  auth=()
  if [ -n "$key" ]; then auth=(-H "Authorization: Bearer ${key}"); fi
  out="$(mktemp)"
  curl -sS --max-time 120 -X POST "http://127.0.0.1:${local_port}/api/v1/screenshot" \
    "${auth[@]}" -H 'Content-Type: application/json' -d '{"url":"https://example.com"}' -o "$out" \
    || fail "the screenshot request did not complete"
  signature="$(head -c 8 "$out" | od -An -tx1 | tr -d ' \n')"
  if [ "$signature" != "89504e470d0a1a0a" ]; then
    head -c 400 "$out" >&2
    fail "the service answered, but not with a PNG (signature ${signature})"
  fi
  printf 'rendered a %s byte PNG through the service\n' "$(wc -c <"$out")"
  rm -f "$out"
  kill "$port_forward_pid" 2>/dev/null || true
  port_forward_pid=""
}

for values in "$chart"/ci/*-values.yaml; do
  name="$(basename "$values" -values.yaml)"
  namespace="surfmonkey-ci-${name}"
  log "install with ${name}"
  kubectl create namespace "$namespace" --dry-run=client -o yaml | kubectl apply -f -
  # The cluster enforces the profile the chart is built for.
  kubectl label namespace "$namespace" --overwrite \
    pod-security.kubernetes.io/enforce=restricted \
    pod-security.kubernetes.io/warn=restricted >/dev/null

  install "$values"

  if [ "$wait_for_pods" = true ]; then
    log "helm test (${name})"
    # No --logs: the chart removes the test pod when it succeeds, and helm then fails to read what is gone. A pod that
    # failed stays, and the state of the namespace that is printed on a failure has its logs.
    helm --namespace "$namespace" test "$release" --timeout "$timeout"
    log "render a page (${name})"
    render
  fi

  # Keys the chart generated must survive an upgrade; explicit ones are in the file.
  if kubectl --namespace "$namespace" get secret "$secret" >/dev/null 2>&1 && ! grep -q 'apiKeys' "$values"; then
    log "upgrade keeps the generated keys (${name})"
    before="$(kubectl --namespace "$namespace" get secret "$secret" -o jsonpath='{.data}')"
    install "$values" --set slots=2
    after="$(kubectl --namespace "$namespace" get secret "$secret" -o jsonpath='{.data}')"
    [ "$before" = "$after" ] || fail "helm upgrade replaced the generated keys"
    echo "the keys are unchanged"
  fi

  if [ "$keep" = true ]; then
    log "kept ${namespace}"
    break
  fi
  helm --namespace "$namespace" uninstall "$release" >/dev/null
  kubectl delete namespace "$namespace" --wait=false >/dev/null
  namespace=""
done

log "every values file installed"
