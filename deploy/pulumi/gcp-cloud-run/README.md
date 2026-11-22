# Surfmonkey on Cloud Run (Pulumi)

The same stack as [`terraform/gcp-cloud-run`](../../terraform/gcp-cloud-run), in TypeScript: a Cloud Run service that runs the project's container image, with its API key in Secret Manager. Read that README for what the service, its probes, its concurrency and its settings are and why; this one covers how to run the Pulumi version and what differs.

## Use it

```sh
npm ci
pulumi stack init dev
pulumi config set projectId my-project
pulumi config set surfmonkeyVersion 1.0.0
pulumi up
```

Pulumi needs Google Cloud credentials (Application Default Credentials, or `GOOGLE_*` variables) and a backend (Pulumi Cloud, or `pulumi login file://~/.pulumi-state` for a local one). Your credentials need to be able to enable APIs, create a service account and a secret, and deploy to Cloud Run in that project.

The service is **private to IAM by default**: give a principal `roles/run.invoker`, then send the Google identity token in `Authorization` and Surfmonkey's key in `X-API-Key`:

```sh
URL=$(pulumi stack output url)
KEY=$(pulumi stack output apiKey --show-secrets)
curl -fsS -H "Authorization: Bearer $(gcloud auth print-identity-token)" -H "X-API-Key: $KEY" \
  "$URL/api/v1/system/info"
```

## Configuration

| Key | Default | |
| --- | --- | --- |
| `projectId` | none | Required |
| `region` | `us-central1` | |
| `surfmonkeyVersion` | `""` | Image tag to run (`1.2.3`, no `v`); needed unless `image` is set |
| `image` | `""` | A complete image reference: another build, or a copy in your own Artifact Registry |
| `proxyGhcrInArtifactRegistry` | `false` | Pull through an Artifact Registry remote repository for ghcr.io |
| `allowUnauthenticated` | `false` | Let anyone on the internet call the service; the API key is then the only protection |
| `cpu`, `memory` | `2`, `4Gi` | Per instance |
| `slots` | `4` | Browser slots, and requests Cloud Run sends an instance at once |
| `minInstances`, `maxInstances` | `1`, `3` | Set `maxInstances` to 1 when clients keep sessions or jobs across requests |
| `requestTimeoutSeconds` | `330` | Longer than `limits.maxOperationTimeout` (5 minutes by default) |
| `apiKey` | generated | Set it with `pulumi config set --secret apiKey` |
| `extraEnvironment` | `{}` | More `SURFMONKEY_*` settings, as an object |
| `enableApis`, `deletionProtection`, `labels`, `name` | `true`, `false`, `{}`, `surfmonkey` | |

The program refuses what the Terraform variables refuse: a version with a `v` prefix, neither a version nor an image, fewer than one slot, a minimum above the maximum, a request timeout beyond an hour, a setting that is not `SURFMONKEY_*`, and the three settings the example owns (`SURFMONKEY_SECURITY_API_KEYS`, `SURFMONKEY_SERVER_HOST`, `SURFMONKEY_SERVER_PORT`).

## What differs from the Terraform example

- **Project and region** are this stack's own `projectId` and `region`, and every resource names its project, so the provider's global project is not needed (`Pulumi.yaml` turns its warning off). `gcp:project` and `gcp:region` are not read.
- **The key** is a Pulumi secret, encrypted in the stack's state. `pulumi stack output apiKey --show-secrets` prints it, and `gcloud secrets versions access latest --secret <apiKeySecret>` reads it from Secret Manager.
- **No preconditions at plan time.** The checks run when the program starts, so `pulumi preview` shows them.

## Tests

`npm test` runs the program against Pulumi's mock engine: it creates every resource in memory, with no cloud account and no Pulumi CLI, and checks the service, its probes and concurrency, the secret and its access, and the refusals. `npm run typecheck` runs the compiler. Neither deploys anything: `pulumi preview` shows what an apply would do.
