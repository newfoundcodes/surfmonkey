# Surfmonkey on Cloud Run (Terraform)

A Cloud Run service that runs the project's container image, with its API key in Secret Manager. Cloud Run terminates TLS, scales the service and restarts an instance whose probes fail.

## Use it

```sh
terraform init
terraform plan  -var project_id=my-project -var surfmonkey_version=1.0.0
terraform apply -var project_id=my-project -var surfmonkey_version=1.0.0
```

Your credentials need to be able to enable APIs, create a service account and a secret, and deploy to Cloud Run in that project. Set `enable_apis = false` when those APIs are managed elsewhere.

The service is **private to IAM by default**. To call it, give a principal `roles/run.invoker` and send both credentials: Cloud Run reads the `Authorization` header for the Google identity token, so Surfmonkey's own key goes in `X-API-Key`:

```sh
URL=$(terraform output -raw url)
KEY=$(terraform output -raw api_key)
curl -fsS -H "Authorization: Bearer $(gcloud auth print-identity-token)" -H "X-API-Key: $KEY" \
  "$URL/api/v1/system/info"
```

With `allow_unauthenticated = true` anyone on the internet can reach the service and the API key is the only protection; send it as `Authorization: Bearer <key>` or `X-API-Key`.

The key is also in Secret Manager: `gcloud secrets versions access latest --secret $(terraform output -raw api_key_secret)`.

## What it creates

- `google_cloud_run_v2_service` on the **second-generation execution environment**, which runs a full Linux kernel (Chromium needs it), with `cpu_idle = false` (CPU stays allocated between requests: the browser pool, session timers and job callbacks work in the background) and startup CPU boost.
- **One request per browser slot.** `max_instance_request_concurrency` and `security.maxConcurrentRequests` are both `slots` (default 4), so Cloud Run sends an instance only as many requests as it has browser slots. The machine is `cpu` 2 and `memory` 4Gi by default: roughly one core and 1.5 GiB per slot.
- **Probes:** a startup probe on `/readyz` (an instance that cannot start a browser never gets traffic) and a liveness probe on `/livez` (restarts a process that has hung).
- **Session affinity**, best effort, which sends a client that keeps its cookies back to the instance that holds its session.
- The API key in Secret Manager (a 40-character key from the random provider unless you give `api_key`), read by a dedicated service account that has the secret accessor role on that one secret.
- With `proxy_ghcr_in_artifact_registry`, an Artifact Registry remote repository for `https://ghcr.io`, and the service runs the image through it. Cloud Run can run a public image from ghcr.io directly (that is the default); the remote repository keeps a copy, so a ghcr.io outage does not stop new instances.

The settings it passes beyond the image's own configuration:

| Setting | Value | Why |
| --- | --- | --- |
| `SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS` | `slots` | One request per browser slot |
| `SURFMONKEY_BROWSER_ARGS` | `--disable-dev-shm-usage` | Cloud Run allows no volume under `/dev`, so `/dev/shm` stays as the platform made it; Chromium keeps its buffers in `/tmp` instead |
| `SURFMONKEY_LIMITS_GUARDS_MIN_FREE_SHM_BYTES` | `0` | The guard that watches `/dev/shm` has nothing to watch with that flag |
| `SURFMONKEY_SERVER_SHUTDOWN_TIMEOUT` | `8s` | Cloud Run kills an instance 10 seconds after SIGTERM; the server's default of 20 seconds would be cut off |

`extra_environment` adds more `SURFMONKEY_*` settings or overrides these. It refuses the three names the example owns (`SURFMONKEY_SECURITY_API_KEYS`, `SURFMONKEY_SERVER_HOST`, `SURFMONKEY_SERVER_PORT`).

## Things to know

- **Memory is the limit.** Cloud Run keeps the instance's file system in memory, so Chromium's buffers, downloads and the job database count against `memory`. Give it room, and lower `slots` before you raise a screenshot's size limits.
- **Sessions and jobs belong to the instance that created them.** The service starts with `min_instances = 1` and may scale to `max_instances = 3`; an instance that is replaced or scaled in ends its sessions and loses its jobs (its disk is memory), and affinity is only a hint. When clients keep sessions or jobs across requests, set `max_instances = 1`. With `min_instances = 0` a request after an idle spell waits for a cold start.
- **`request_timeout_seconds`** (default 330) has to be longer than `limits.maxOperationTimeout` (5 minutes by default), or Cloud Run cuts a long operation off before the server does.
- **The sandbox depends on the platform.** The image keeps its sandbox fallback on, so the server starts whether or not the platform lets Chromium create its sandbox. `GET /api/v1/system/info` shows `browser.sandbox` and `browser.sandboxFallback`: check which one you got, and read the [hardening guide](https://newfoundcodes.github.io/surfmonkey/deployment/hardening/) if the sandbox is off.
- **The key is in the state.** `terraform output -raw api_key` shows it. Protect the state, or pass your own `api_key`.
- **`deletion_protection` is off**, so that an experiment can be cleaned up with `terraform destroy`. Turn it on for anything you keep.
- The lock file is not committed: one made on a single platform fails `terraform init` on the others.
