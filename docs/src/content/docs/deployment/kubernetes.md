---
title: Kubernetes
description: A production-grade Deployment with probes, resources, security context, configuration, secrets, a Service, horizontal autoscaling and notes on sessions and node sizing, and the official Helm chart that packages it.
sidebar:
  order: 4
keywords: [kubernetes, deployment, helm, probes, hpa, security context]
---

Surfmonkey fits Kubernetes well: stateless pods, readiness that reflects browser health, horizontal scaling by CPU or custom metrics. The manifests below are a complete starting point; the [Helm chart](/deployment/helm/) is the same thing with the choices turned into values, and the quickest way to install it.

## Manifests

```yaml title="surfmonkey.yaml"
apiVersion: v1
kind: Namespace
metadata: { name: surfmonkey }
---
apiVersion: v1
kind: Secret
metadata: { name: surfmonkey-keys, namespace: surfmonkey }
type: Opaque
stringData:
  api-keys: "REPLACE_WITH_RANDOM_KEY"            # one key per line for several
  admin-keys: "REPLACE_WITH_RANDOM_ADMIN_KEY"
  token-secret: "REPLACE_WITH_16_PLUS_RANDOM_CHARACTERS"   # security.tokens.secret, shared by every replica
---
apiVersion: v1
kind: ConfigMap
metadata: { name: surfmonkey-config, namespace: surfmonkey }
data:
  config.yaml: |
    server:
      host: 0.0.0.0
      port: 9876
      requestTimeout: 90s
      trustedProxies: ["10.0.0.0/8"]
      drainDelay: 10s                # readiness fails for 10 s before the listener closes
      sessionHandoff: 20s            # open sessions may finish for 20 s more
      affinity: { cookie: surfmonkey_node }
    browser:
      bundleDir: /opt/surfmonkey/browser   # where the image unpacked the browser (see Notes)
      poolSize: 1
      recycleAfterPages: 500
      args: ["--disable-dev-shm-usage"]
    sessions: { max: 24, defaultTtl: 5m }
    security:
      maxConcurrentRequests: 6
      queueTimeout: 20s
      disableRawCdp: true
      rateLimit: { enabled: true, requestsPerSecond: 20, burst: 40, perApiKey: true }
    logging: { format: json }
---
apiVersion: apps/v1
kind: Deployment
metadata: { name: surfmonkey, namespace: surfmonkey, labels: { app: surfmonkey } }
spec:
  replicas: 2
  selector: { matchLabels: { app: surfmonkey } }
  strategy: { rollingUpdate: { maxUnavailable: 0, maxSurge: 1 } }
  template:
    metadata:
      labels: { app: surfmonkey }
      annotations:
        prometheus.io/scrape: "true"
        prometheus.io/port: "9876"
        prometheus.io/path: "/metrics"
    spec:
      terminationGracePeriodSeconds: 60   # > drainDelay + sessionHandoff + shutdownTimeout
      securityContext:
        runAsNonRoot: true
        runAsUser: 10001
        runAsGroup: 10001
        fsGroup: 10001
        seccompProfile: { type: Localhost, localhostProfile: surfmonkey/seccomp.json }   # packaging/docker/seccomp.json, installed under /var/lib/kubelet/seccomp/ on the nodes; Unconfined also works
      containers:
        - name: surfmonkey
          image: ghcr.io/newfoundcodes/surfmonkey:1.0.0
          ports: [{ name: http, containerPort: 9876 }]
          env:
            # Secrets as mounted files (the _FILE convention), so they never
            # sit in the pod spec or in `kubectl describe` output.
            - name: SURFMONKEY_SECURITY_API_KEYS_FILE
              value: /run/secrets/surfmonkey/api-keys
            - name: SURFMONKEY_SECURITY_ADMIN_KEYS_FILE
              value: /run/secrets/surfmonkey/admin-keys
            - name: SURFMONKEY_SECURITY_TOKENS_SECRET_FILE
              value: /run/secrets/surfmonkey/token-secret
            - name: SURFMONKEY_SERVER_PUBLIC_URL
              value: https://render.example.com
          volumeMounts:
            - { name: config, mountPath: /etc/surfmonkey, readOnly: true }
            - { name: secrets, mountPath: /run/secrets/surfmonkey, readOnly: true }
            - { name: shm, mountPath: /dev/shm }
            - { name: state, mountPath: /var/lib/surfmonkey }
            - { name: tmp, mountPath: /tmp }
          resources:
            requests: { cpu: "1", memory: 1.5Gi }
            limits: { cpu: "3", memory: 3Gi }
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities: { drop: [ALL] }
          startupProbe:
            httpGet: { path: /readyz, port: http }
            periodSeconds: 5
            failureThreshold: 24
          readinessProbe:
            httpGet: { path: /readyz, port: http }
            periodSeconds: 5
            failureThreshold: 2
          livenessProbe:
            httpGet: { path: /livez, port: http }
            periodSeconds: 20
            failureThreshold: 3
          # No preStop sleep needed: server.drainDelay fails /readyz first and keeps
          # serving while the endpoint controller catches up.
      volumes:
        - name: config
          configMap: { name: surfmonkey-config }
        - name: secrets
          secret: { secretName: surfmonkey-keys, defaultMode: 0400 }
        - name: shm
          emptyDir: { medium: Memory, sizeLimit: 1Gi }
        - name: state
          emptyDir: { sizeLimit: 2Gi }
        - name: tmp
          emptyDir: {}
---
apiVersion: v1
kind: Service
metadata: { name: surfmonkey, namespace: surfmonkey }
spec:
  selector: { app: surfmonkey }
  ports: [{ name: http, port: 80, targetPort: http }]
---
apiVersion: policy/v1
kind: PodDisruptionBudget
metadata: { name: surfmonkey, namespace: surfmonkey }
spec:
  minAvailable: 1
  selector: { matchLabels: { app: surfmonkey } }
---
apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
metadata: { name: surfmonkey, namespace: surfmonkey }
spec:
  scaleTargetRef: { apiVersion: apps/v1, kind: Deployment, name: surfmonkey }
  minReplicas: 2
  maxReplicas: 10
  metrics:
    - type: Resource
      resource: { name: cpu, target: { type: Utilization, averageUtilization: 65 } }
```

```sh
kubectl apply -f surfmonkey.yaml
kubectl -n surfmonkey rollout status deploy/surfmonkey
kubectl -n surfmonkey port-forward svc/surfmonkey 9876:80 &
curl -s localhost:9876/health | jq .
```

## Notes

- **Configuration changes.** The kubelet updates a mounted ConfigMap after a delay and nothing re-reads it by itself. Send `POST /api/v1/admin/reload` to each pod (or `SIGHUP`) to apply the URL policy, limits, guard thresholds, render cache settings, log level, request sampling and keys without a restart; `env` entries change only when the pod is replaced. See [Reloading the configuration](/operations/reload/#containers-and-kubernetes).
- **Probes.** `/livez` only checks the process; `/readyz` requires a healthy browser. Using `/readyz` for liveness would restart pods during a browser relaunch for no reason.
- **Shared memory.** The `/dev/shm` `emptyDir` with `medium: Memory` replaces `--shm-size`; keep `--disable-dev-shm-usage` as a belt-and-braces measure.
- **Sandbox.** The runtime's default seccomp profile blocks the user namespaces Chromium's sandbox is built from. Install [`packaging/docker/seccomp.json`](https://github.com/newfoundcodes/surfmonkey/blob/main/packaging/docker/seccomp.json) on the nodes (for example with the [security-profiles-operator](https://github.com/kubernetes-sigs/security-profiles-operator), or a DaemonSet that writes it under `/var/lib/kubelet/seccomp/surfmonkey/`) and reference it as a `Localhost` profile: the sandbox stays on and the container keeps a syscall filter with all capabilities dropped. `seccompProfile: Unconfined` also lets the sandbox work but removes the filter. If cluster policy forbids both, set `SURFMONKEY_BROWSER_NO_SANDBOX=true` explicitly and rely on the pod security boundary (without it, `browser.sandboxFallback` does the same thing after the first failed launch and reports `sandbox: false`). The `-distroless` image tags fit restricted-profile clusters best: non-root UID 65532, no shell, read-only root filesystem.
- **Browser.** The image carries the browser already unpacked in `/opt/surfmonkey/browser`; pods need no init container, no download and no image rebuild to update Chromium other than moving to the next Surfmonkey tag. Mounting the ConfigMap over `/etc/surfmonkey` replaces the image's `config.yaml`, so the ConfigMap has to carry `browser.bundleDir: /opt/surfmonkey/browser` as above; without it the server unpacks the browser into the user cache directory at every pod start, which fails on a read-only root file system.
- **Read-only root.** The image needs writable `/tmp` and `/var/lib/surfmonkey`; both are provided as `emptyDir`s, so `readOnlyRootFilesystem: true` works.
- **Graceful termination.** On `SIGTERM` the pod fails `/readyz` for `server.drainDelay`, refuses new sessions and jobs with `503 draining`, waits `server.sessionHandoff` for open sessions, then stops with `server.shutdownTimeout` for in-flight requests; `terminationGracePeriodSeconds` must exceed the sum. Queued jobs survive in the job database under `/var/lib/surfmonkey` (mount a persistent volume there if that matters), running jobs are requeued, and sessions come back after the restart when `sessions.persistence` is on. With `jobs.queue.backend: redis` a stopping pod hands its running jobs to the other pods at once.
- **Sessions and scaling.** Sessions live in one pod, which names itself in the `Surfmonkey-Node` header and, with `server.affinity.cookie`, in a cookie. Route session traffic consistently — ingress-nginx: `nginx.ingress.kubernetes.io/affinity: "cookie"` with `session-cookie-name: surfmonkey_node`, or hash the session id in the path — or run [`surfmonkey proxy`](/deployment/scaling/#surfmonkey-proxy) as a small Deployment in front of a headless Service. Keep sessions out of autoscaled deployments or let the HPA scale down slowly; one-shot requests balance freely. Pods in a shared job queue (`jobs.queue.backend: redis`, results in S3) can be scaled independently of the front doors. See [Scaling](/deployment/scaling/).
- **Readiness reasons.** `/readyz` also fails while a [resource guard](/operations/guards-and-breaker/) is tripped (full `/dev/shm`, full state volume, bloated browsers); the response body says why. Size the `shm` and `state` `emptyDir`s above `limits.guards.minFreeShmBytes`/`minFreeDiskBytes` with room to spare.
- **Ingress timeouts.** Set the ingress read/send timeouts above `limits.maxOperationTimeout`; disable response buffering for `/api/v1/sessions/*/pages/*/events` (SSE). Example annotations for ingress-nginx: `nginx.ingress.kubernetes.io/proxy-read-timeout: "330"`, `proxy-send-timeout: "330"`, `proxy-buffering: "off"`.
- **Metrics.** Scrape `/metrics` with the annotations above or a `ServiceMonitor`. Useful HPA custom metrics: `surfmonkey_browser_slots_in_use` or the slot wait histogram, which react before CPU does.
- **Network policy.** Egress from the pods is where SSRF would land; restrict it to the internet (deny cluster CIDRs and the metadata endpoint `169.254.169.254/32`) in addition to the URL policy.
- **Node sizing.** Prefer fewer, larger pods per node (memory bandwidth and `/dev/shm`) over many tiny ones; one pod with `poolSize: 2` and 10 slots usually beats five pods with 2 slots each.

## Helm

The official chart installs all of the above (and a network policy, a ServiceMonitor, an Ingress, persistence and `helm test`) from values:

```sh
helm install surfmonkey oci://ghcr.io/newfoundcodes/charts/surfmonkey \
  --version 1.0.0 --namespace surfmonkey --create-namespace \
  --set slots=8 --set publicUrl=https://render.example.com
```

Keys are generated and kept across upgrades, the pods meet the *restricted* Pod Security profile, and `autoscaling.slots.enabled` scales on `surfmonkey_browser_slots_in_use`. See [Helm chart](/deployment/helm/) for the values, the sandbox modes, autoscaling with an adapter, upgrades and how to verify the chart's signature.
