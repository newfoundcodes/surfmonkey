# Surfmonkey Helm chart

[Surfmonkey](https://github.com/newfoundcodes/surfmonkey) is headless Chromium as an HTTP API: screenshots, PDFs, text extraction, scraping and browser sessions behind a REST API, with the browser embedded in the image. This chart deploys it.

The defaults give a working, authenticated service that passes the Pod Security Standards *restricted* profile: two replicas, generated API keys, a read-only root file system, no capabilities and the runtime's default seccomp profile.

## Install

Helm 3.8 or later, Kubernetes 1.25 or later:

```sh
helm install surfmonkey oci://ghcr.io/newfoundcodes/charts/surfmonkey \
  --version 1.0.0 --namespace surfmonkey --create-namespace
helm test surfmonkey --namespace surfmonkey
```

`helm install` prints how to reach the API and how to read the generated key. `helm show values oci://ghcr.io/newfoundcodes/charts/surfmonkey --version 1.0.0` prints every value with its comments.

## Main values

| Value | Default | |
| --- | --- | --- |
| `slots` | `6` | Browser operations per pod at once (`security.maxConcurrentRequests`); size `resources` with it |
| `replicaCount` | `2` | Pods (ignored with `autoscaling.enabled`) |
| `image.repository` / `tag` / `variant` / `digest` | `ghcr.io/newfoundcodes/surfmonkey` / `appVersion` / `""` / `""` | `variant: distroless` selects the `-distroless` image |
| `keys.*` | generated | `apiKeys`, `adminKeys`, `tokenSecret`, or `existingSecret` |
| `publicUrl` | `""` | `server.publicUrl` |
| `config` | see `values.yaml` | The server's `config.yaml`, merged over the defaults; checked against the configuration schema |
| `sandbox.mode`, `podSecurity.seccomp.type` | `fallback`, `RuntimeDefault` | The browser sandbox under Pod Security; `required` needs a `Localhost` profile |
| `resources`, `shm`, `state` | 1-3 CPU, 1.5-3 GiB, 1 GiB `/dev/shm` | |
| `autoscaling.*` | off | CPU, and `surfmonkey_browser_slots_in_use` with a custom metrics adapter |
| `ingress.*`, `service.*` | off, `ClusterIP:80` | |
| `networkPolicy.*`, `serviceMonitor.*` | off | Egress that denies private ranges and the metadata endpoint; Prometheus Operator |
| `persistence.*` | off | A PersistentVolumeClaim for `/var/lib/surfmonkey` (one replica) |

Unknown values and wrong types are rejected by `values.schema.json`; so are unknown keys under `config`.

The full documentation, with the sandbox modes, autoscaling, network policy, upgrades and how to verify the chart's signature, is at <https://newfoundcodes.github.io/surfmonkey/deployment/helm/>.

## Development

```sh
make chart-lint            # helm lint --strict with every values set
make chart-test            # render tests: Pod Security, schema, keys, autoscaling, notes, package
make chart-schema          # regenerate values.schema.json (edit tools/chartschema/values.schema.tmpl.json)
make chart-install-test    # install every ci/*-values.yaml into the cluster kubectl points at
```

`ci/` holds the value sets that are installed on kind in CI; `../testdata/` holds the ones that are only rendered (they need CRDs or several nodes).
