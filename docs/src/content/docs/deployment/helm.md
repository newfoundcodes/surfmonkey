---
title: Helm chart
description: Installing Surfmonkey on Kubernetes with the official Helm chart. Values for the image, browser slots, API keys, resources, the sandbox and Pod Security, autoscaling on busy browser slots, network policy, upgrades and verifying the chart.
sidebar:
  order: 4.5
keywords: [helm, chart, kubernetes, values, autoscaling, hpa, prometheus adapter, keda, pod security, seccomp, networkpolicy, servicemonitor, oci, ghcr, keys, slots]
---

The chart in [`charts/surfmonkey`](https://github.com/newfoundcodes/surfmonkey/tree/main/charts/surfmonkey) is the [Kubernetes manifests](/deployment/kubernetes/) with the choices turned into values. Its defaults give a working, authenticated service that passes the Pod Security Standards *restricted* profile: two replicas, generated API keys, a read-only root file system, no capabilities and the runtime's default seccomp profile.

## Install

The chart is published to GitHub's container registry as an OCI artifact (Helm 3.8 or later), with the same version number as the release it deploys:

```sh
helm install surfmonkey oci://ghcr.io/newfoundcodes/charts/surfmonkey \
  --version 1.0.0 --namespace surfmonkey --create-namespace
helm test surfmonkey --namespace surfmonkey
```

`helm test` starts a short-lived pod that asks the Service for `/health` from inside the cluster, so a pass shows the pods are ready, the Service selects them and the network path works. The notes `helm install` prints show how to reach the API and read the generated key:

```sh
kubectl -n surfmonkey port-forward service/surfmonkey 9876:80 &
KEY=$(kubectl -n surfmonkey get secret surfmonkey-keys -o jsonpath='{.data.api-keys}' | base64 -d)
curl -s -X POST localhost:9876/api/v1/screenshot -H "Authorization: Bearer $KEY" \
  -H 'Content-Type: application/json' -d '{"url":"https://example.com"}' -o shot.png
```

The same package is attached to every [GitHub release](https://github.com/newfoundcodes/surfmonkey/releases) as `surfmonkey-<version>.tgz`; it is covered by the signed `SHA256SUMS`, and the pushed artifact is signed and attested ([verifying the chart](#verifying-the-chart)). From a checkout, `helm install surfmonkey ./charts/surfmonkey` works too.

Write the values you change in a file and keep it in version control; `helm show values` prints every key with its comments:

```sh
helm show values oci://ghcr.io/newfoundcodes/charts/surfmonkey --version 1.0.0 > values.yaml
helm upgrade --install surfmonkey oci://ghcr.io/newfoundcodes/charts/surfmonkey \
  --version 1.0.0 -n surfmonkey -f my-values.yaml
```

## What it creates

| Object | When |
| --- | --- |
| `Deployment` | always; rolling updates with `maxUnavailable: 0` so a new pod is ready before an old one drains; checksums of the configuration and the keys roll the pods when they change |
| `ConfigMap` | always; the server's `config.yaml`, built from `config`, `slots`, `publicUrl` and `sandbox` |
| `Secret` | unless `keys.existingSecret` is set; the API keys, admin keys and token secret |
| `Service` | always; `ClusterIP` on port 80 by default |
| `ServiceAccount` | `serviceAccount.create` (default); the pod never mounts its token |
| `PodDisruptionBudget` | `podDisruptionBudget.enabled` (default); one pod may be unavailable |
| `HorizontalPodAutoscaler` | `autoscaling.enabled` |
| `Ingress` | `ingress.enabled` |
| `PersistentVolumeClaim` | `persistence.enabled` without an `existingClaim` |
| `NetworkPolicy` | `networkPolicy.enabled` |
| `ServiceMonitor` | `serviceMonitor.enabled` (needs the Prometheus Operator's CRD) |
| test `Pod` | `helm test`; `tests.enabled` (default) |

The image's own `config.yaml` is replaced by the chart's, so the chart's `config` carries the image's browser settings (`browser.bundleDir: /opt/surfmonkey/browser` and the rest). Both image variants unpack the browser there at build time; the pods download and unpack nothing at start.

## The values you will change

| Value | Default | What it does |
| --- | --- | --- |
| `slots` | `6` | Browser operations a pod runs at once (`security.maxConcurrentRequests`). The rest wait up to `config.security.queueTimeout` and then get `503`. Size it with the resources below: about one core per three slots and 150–400 MB per open page. |
| `replicaCount` | `2` | Pods; ignored while `autoscaling.enabled`. |
| `image.repository`, `image.tag` | `ghcr.io/newfoundcodes/surfmonkey`, the chart's `appVersion` | A mirror in your own registry goes in `image.repository`. Tags are strings: quote one that looks like a number (`--set-string image.tag=1.0`). |
| `image.variant` | `""` | `distroless` selects the `-distroless` tag and user 65532 instead of the Debian image's 10001. |
| `image.digest` | `""` | Pins the image by `sha256:…`, replacing the tag. |
| `publicUrl` | `""` | `server.publicUrl`: the base URL in the links the API returns. |
| `keys.*` | generated | [API keys and secrets](#api-keys). |
| `resources` | 1 CPU / 1.5 GiB requested, 3 CPU / 3 GiB limit | For `slots: 6`. |
| `shm.sizeLimit`, `state.sizeLimit` | `1Gi`, `2Gi` | The memory-backed `/dev/shm` Chromium needs and the `/var/lib/surfmonkey` scratch volume. Keep them above `limits.guards.minFreeShmBytes` and `minFreeDiskBytes`; a tripped [guard](/operations/guards-and-breaker/) fails readiness. |
| `config` | the settings of the [manifest](/deployment/kubernetes/) | Merged over the defaults: maps merge, lists are replaced, `null` removes a default. Any [configuration key](/configuration/overview/). |
| `sandbox.mode`, `podSecurity.seccomp.type` | `fallback`, `RuntimeDefault` | [Browser sandbox and Pod Security](#the-sandbox-and-pod-security). |
| `ingress.*`, `service.*` | off, `ClusterIP:80` | [Ingress and sessions](#ingress-and-sessions). |
| `autoscaling.*` | off | [Autoscaling](#autoscaling). |
| `networkPolicy.*` | off | [Network policy](#network-policy). |
| `persistence.*` | off | [State that survives a restart](#state-that-survives-a-restart). |

Unknown keys are rejected, so a typo fails at `helm install` rather than being ignored: `values.schema.json` lists every value, and for `config` it embeds the server's own [configuration schema](/configuration/overview/), so `--set config.sesions.max=3` fails with `additional properties 'sesions' not allowed`, a port above 65535 or a duration like `fast` fails with the key's path, and so on. The chart also refuses combinations that cannot work, with the reason: `sandbox.mode=required` under the default seccomp profile, a `ReadWriteOnce` volume with several replicas, an autoscaler without a metric, a slot target above the pod's slots, and a key set both through its own value and under `config` with another value (`slots` and `config.security.maxConcurrentRequests`, `publicUrl`, the sandbox flags).

## API keys

Three secrets protect the service, mounted as files and read through the `_FILE` convention, so they never appear in the pod spec or in `kubectl describe`:

| Entry | Setting | Purpose |
| --- | --- | --- |
| `api-keys` | `security.apiKeys` | Keys that may call the API; one per line. |
| `admin-keys` | `security.adminKeys` | Keys for the admin endpoints and the remote `surfmonkey` admin commands. |
| `token-secret` | `security.tokens.secret` | Signs short-lived tokens; every replica needs the same one (16 characters or more). |

There are three ways to supply them:

- **Generated** (the default). The chart creates random keys at install time and keeps them across upgrades: it looks the Secret up and reuses what is there. Read them with the command in the notes. The Secret is deleted with the release, so a reinstall issues new keys.
- **In the values**: `keys.apiKeys: [...]`, `keys.adminKeys: [...]`, `keys.tokenSecret: ...`. Changing one rolls the pods. Anything left empty is still generated.
- **A Secret you manage** (an External Secrets Operator, Sealed Secrets or Vault injector resource): `keys.existingSecret: name`, with `keys.secretKeys` naming its entries; set an entry's name to `""` to leave that secret unconfigured. The chart creates nothing, and a change to the Secret reaches the pods with `kubectl rollout restart deployment/<release>-surfmonkey`.

:::caution[Generated keys and GitOps]
Argo CD, Flux and other tools that render the chart with `helm template` cannot look the Secret up, so they would generate new keys on every sync. Use explicit values or `keys.existingSecret` there. With `keys.generate: false` and nothing set the service accepts anonymous requests; the notes warn about it, and a [network policy](#network-policy) should then restrict who can connect.
:::

## Configuration

`config` is the server's `config.yaml`. The chart writes three things into it from their own values, which is why setting the same key again under `config` is refused: `slots` → `security.maxConcurrentRequests`, `publicUrl` → `server.publicUrl`, and `sandbox.mode` → `browser.noSandbox` and `browser.sandboxFallback`.

```yaml
slots: 8
publicUrl: https://render.example.com
config:
  server:
    trustedProxies: ["10.0.0.0/8"]      # the ingress controller's addresses
  browser:
    poolSize: 2
  security:
    urlPolicy:
      allowedHosts: ["*.example.com"]
  jobs:
    queue:
      backend: redis
      redis:
        addr: redis.data.svc:6379
```

Pods roll when the configuration or explicit keys change (`rolloutOnConfigChange`). Turn it off to apply URL policy, limit, guard and log level changes with `POST /api/v1/admin/reload` on each pod instead, once the kubelet has refreshed the mounted ConfigMap; see [Reloading the configuration](/operations/reload/#containers-and-kubernetes).

## The sandbox and Pod Security

The pod meets the *restricted* Pod Security Standard: non-root user (10001, or 65532 for distroless), no privilege escalation, all capabilities dropped, a read-only root file system, the runtime's default seccomp profile, no host namespaces and no host paths. Chromium's own sandbox is built from user namespaces, which the runtimes' default seccomp profile blocks. Three modes decide what happens then:

| `sandbox.mode` | With `seccomp.type` | Result |
| --- | --- | --- |
| `fallback` (default) | `RuntimeDefault` | Works everywhere and satisfies *restricted*. The browser starts with its sandbox when the pod may create user namespaces and without it otherwise; the fallback is logged and `GET /api/v1/system/info` and `surfmonkey doctor` report `sandbox: false`. |
| `required` | `Localhost` (or `Unconfined`) | The sandbox must work or the browser does not start. `Localhost` uses [`packaging/docker/seccomp.json`](https://github.com/newfoundcodes/surfmonkey/blob/main/packaging/docker/seccomp.json) installed on every node under `/var/lib/kubelet/seccomp/surfmonkey/seccomp.json` (the [security-profiles-operator](https://github.com/kubernetes-sigs/security-profiles-operator) or a DaemonSet puts it there); the sandbox stays on and the pod keeps a syscall filter. `Unconfined` removes the filter and is refused by the *baseline* and *restricted* standards. `required` with `RuntimeDefault` is refused when the chart renders. |
| `disabled` | any | Always `--no-sandbox`, relying on the pod's isolation. Add a `runtimeClassName` (gVisor, Kata Containers) when pages are untrusted. |

For untrusted pages, combine `image.variant: distroless`, `runtimeClassName`, `sandbox.mode: required` with a `Localhost` profile where the nodes allow it, and the [network policy](#network-policy). The [hardening checklist](/deployment/hardening/) covers the rest.

## Ingress and sessions

Sessions live in one pod, which names itself in the `Surfmonkey-Node` header and in the `surfmonkey_node` cookie (`config.server.affinity.cookie`). Route a session's requests to the same pod: with ingress-nginx,

```yaml
ingress:
  enabled: true
  className: nginx
  annotations:
    nginx.ingress.kubernetes.io/affinity: cookie
    nginx.ingress.kubernetes.io/session-cookie-name: surfmonkey_node
    nginx.ingress.kubernetes.io/proxy-read-timeout: "330"     # above limits.maxOperationTimeout
    nginx.ingress.kubernetes.io/proxy-send-timeout: "330"
    nginx.ingress.kubernetes.io/proxy-buffering: "off"        # the SSE event streams
  hosts:
    - host: render.example.com
      paths: [{ path: / }]
  tls:
    - secretName: render-tls
      hosts: [render.example.com]
```

or run [`surfmonkey proxy`](/deployment/scaling/#surfmonkey-proxy) in front. One-shot requests (screenshots, PDFs, text) balance freely and need none of it. `service.sessionAffinity: ClientIP` is the Service-level equivalent for clients that reach it directly.

## Autoscaling

`autoscaling.enabled: true` creates a HorizontalPodAutoscaler (and the Deployment stops setting `replicas`, so an upgrade never resets the scale). It scales on CPU with only the metrics server installed:

```yaml
autoscaling:
  enabled: true
  minReplicas: 2
  maxReplicas: 10
  cpu: { targetUtilization: 65 }
```

CPU lags: a pod can be saturated with queued requests while its CPU still looks fine. The gauge `surfmonkey_browser_slots_in_use` (next to `surfmonkey_browser_slots_capacity`) is the direct signal. Add it as a per-pod metric:

```yaml
slots: 6
autoscaling:
  enabled: true
  slots:
    enabled: true
    targetAverage: 4        # scale up when pods average 4 busy slots of 6
```

The HPA reads it from the custom metrics API, which needs an adapter that serves Prometheus series as per-pod metrics, and Prometheus has to scrape the pods (`serviceMonitor.enabled`, or the `prometheus.io/*` annotations the chart sets). With the [prometheus-adapter](https://github.com/kubernetes-sigs/prometheus-adapter) chart, one rule does it:

```yaml
rules:
  custom:
    - seriesQuery: 'surfmonkey_browser_slots_in_use{namespace!="",pod!=""}'
      resources:
        overrides:
          namespace: { resource: namespace }
          pod: { resource: pod }
      name: { matches: "^(.*)$", as: "${1}" }
      metricsQuery: 'sum(<<.Series>>{<<.LabelMatchers>>}) by (<<.GroupBy>>)'
```

Without an adapter the HPA reports `unable to get metric surfmonkey_browser_slots_in_use` and does not scale (a CPU metric next to it keeps working). With [KEDA](https://keda.sh) leave `autoscaling.enabled` off and point a `ScaledObject` at the Deployment, using a Prometheus trigger such as `sum(surfmonkey_browser_slots_in_use{namespace="surfmonkey"})` with `threshold: "4"`. `autoscaling.metrics` takes any further metric specs verbatim, for example a per-pod metric on `surfmonkey_browser_slot_queue_length`, the requests waiting for a slot.

Scale-down is slow by default (one pod a minute after a five minute window) because open sessions live in one pod; a pod that is stopped drains for `server.drainDelay` and `server.sessionHandoff` first (`terminationGracePeriodSeconds: 60` covers the defaults).

## Network policy

With `networkPolicy.enabled: true` the pods accept traffic on the server port from `ingressFrom` (every source when empty; the `helm test` pod is added when it is set) and may send:

- DNS to the cluster's `kube-dns` pods;
- anything to the internet *except* the private ranges (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`), `100.64.0.0/10` and the link-local range `169.254.0.0/16`, which holds the cloud metadata endpoint `169.254.169.254`.

Egress is where a server-side request forgery would land, so this backs up the server's own [URL policy](/configuration/security/) from outside the process. Everything else needs a rule in `networkPolicy.extraEgress`: Redis or an S3-compatible store inside the cluster, or NodeLocal DNSCache, whose address is in the blocked link-local range:

```yaml
networkPolicy:
  enabled: true
  ingressFrom:
    - namespaceSelector:
        matchLabels: { kubernetes.io/metadata.name: ingress-nginx }
  extraEgress:
    - to: [{ ipBlock: { cidr: 169.254.20.10/32 } }]
      ports: [{ port: 53, protocol: UDP }, { port: 53, protocol: TCP }]
```

The network plugin has to enforce NetworkPolicy. Pages that must reach internal sites need those destinations removed from `egress.blockedCIDRs` or allowed through `extraEgress`.

## State that survives a restart

`/var/lib/surfmonkey` holds the job database, session snapshots and downloads. By default it is an `emptyDir` (`state.sizeLimit`), lost when a pod is replaced. `persistence.enabled: true` mounts a PersistentVolumeClaim instead (`persistence.existingClaim` uses one you made). A `ReadWriteOnce` volume can serve only one pod, so the chart requires `replicaCount: 1` and no autoscaler with it, or `accessModes: [ReadWriteMany]`. Several pods that must share jobs use `config.jobs.queue.backend: redis` and keep their volumes per pod.

## Upgrading, rolling back, removing

```sh
helm upgrade surfmonkey oci://ghcr.io/newfoundcodes/charts/surfmonkey \
  --version 1.1.0 -n surfmonkey -f my-values.yaml
helm rollback surfmonkey 1 -n surfmonkey
helm uninstall surfmonkey -n surfmonkey
```

An upgrade replaces the pods one at a time: a new pod has to be ready before an old one gets `SIGTERM`, drains and leaves, so requests are not dropped. Generated keys are kept; rollback restores the manifests of the revision it returns to, including that revision's Secret. `helm uninstall` removes the Secret with everything else (a `PersistentVolumeClaim` too, unless it is yours). Before moving to a new chart version, compare `helm show values` of both and read the [changelog](https://github.com/newfoundcodes/surfmonkey/blob/main/CHANGELOG.md).

## Verifying the chart

The chart is signed and attested the way the [container images](/deployment/verifying-releases/) are:

```sh
cosign verify ghcr.io/newfoundcodes/charts/surfmonkey:1.0.0 \
  --certificate-identity-regexp '^https://github.com/newfoundcodes/surfmonkey/.github/workflows/chart.yml@' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
gh attestation verify oci://ghcr.io/newfoundcodes/charts/surfmonkey:1.0.0 --repo newfoundcodes/surfmonkey
```

`surfmonkey-<version>.tgz` on the release page is the same package; it is listed in the signed `SHA256SUMS` and has its own build provenance.

## Other values

| Value | What it does |
| --- | --- |
| `nameOverride`, `fullnameOverride` | Resource names. |
| `imagePullSecrets`, `image.pullPolicy` | Pulling from a private registry or mirror. |
| `rolloutOnConfigChange` | Roll the pods when `config` or explicit keys change (default on). |
| `podSecurity.runAsUser`, `runAsGroup`, `fsGroup`, `readOnlyRootFilesystem` | Override the image's user (10001 or 65532). The user is never root. |
| `runtimeClassName`, `priorityClassName` | Extra isolation (gVisor, Kata Containers) and scheduling priority. |
| `terminationGracePeriodSeconds` | Has to exceed `server.drainDelay` + `server.sessionHandoff` + `server.shutdownTimeout` (60 s covers the defaults). |
| `probes.startup`, `probes.readiness`, `probes.liveness` | Paths, periods, timeouts and thresholds. `/readyz` needs a healthy browser and no tripped guard; `/livez` only checks the process, so a browser relaunch never restarts the pod. |
| `podDisruptionBudget` | `maxUnavailable: 1` by default; `minAvailable` replaces it. |
| `metrics.scrapeAnnotations`, `serviceMonitor` | `prometheus.io/*` pod annotations; a Prometheus Operator `ServiceMonitor` (the CRD has to exist). |
| `tests` | The `helm test` pod (`enabled`, `timeout`). |
| `serviceAccount`, `podAnnotations`, `podLabels` | Metadata, for example a workload identity annotation. |
| `nodeSelector`, `tolerations`, `affinity`, `topologySpreadConstraints` | Placement. Replicas spread over nodes by default (soft). |
| `extraEnv`, `extraEnvFrom`, `extraVolumes`, `extraVolumeMounts` | Anything else the pod needs, such as a CA bundle for an intercepting proxy. |

## Tested how

Every change to the chart runs, under Helm 3 and Helm 4:

- `helm lint --strict` for the default values and each set in `charts/surfmonkey/ci` and `charts/testdata`;
- Go tests that render the chart and check the manifests: the pods against the *restricted* profile, the schema's rejections, image variants, sandbox modes, keys, autoscaling, persistence, the network policy, `helm package` contents and the notes. Each rendered `config.yaml` is loaded by the server's own configuration loader with the pod's environment, so a setting the server would reject fails there and not in a crash loop;
- [kubeconform](https://github.com/yannh/kubeconform) against the Kubernetes schemas for 1.25 and 1.33 (and the ServiceMonitor CRD);
- on kind, with the images built from the same commit: install with every CI values set, `helm test`, a screenshot through the Service, and an upgrade that must keep the generated keys (`make chart-install-test` runs the same script against any cluster).

`make chart-lint` and `make chart-test` run the first three locally with `helm` installed (`HELM_BIN` selects a binary). `values.schema.json` is generated: edit `tools/chartschema/values.schema.tmpl.json` and run `make chart-schema`; `make schema` regenerates it together with the configuration schema it embeds, and a test fails when the committed file is stale.
