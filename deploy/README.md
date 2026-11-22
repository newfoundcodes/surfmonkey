# Deployment examples

Working starting points for running [Surfmonkey](https://github.com/newfoundcodes/surfmonkey) on a cloud platform, written as code. Each directory is self-contained: copy it, change the few settings it asks for, and run the tool it belongs to. The reasoning behind the choices, and what each platform does to a browser service, is in the guide [Cloud platforms and infrastructure as code](https://newfoundcodes.github.io/surfmonkey/deployment/cloud-platforms/).

| Directory | Creates | Needs |
| --- | --- | --- |
| [`terraform/aws-ec2`](terraform/aws-ec2) | One EC2 instance on Ubuntu 24.04 that installs the release package at first boot, a security group that admits only the CIDR blocks you list, and an optional Session Manager role | Terraform 1.5 or later, AWS credentials |
| [`terraform/gcp-cloud-run`](terraform/gcp-cloud-run) | A Cloud Run service (second generation) for the project's image, the API key in Secret Manager, a service account, and optionally an Artifact Registry remote repository for ghcr.io | Terraform 1.5 or later, Google Cloud credentials |
| [`pulumi/aws-ec2`](pulumi/aws-ec2) | The same as `terraform/aws-ec2`, in TypeScript | Pulumi 3, Node.js 20 or later, AWS credentials |
| [`pulumi/gcp-cloud-run`](pulumi/gcp-cloud-run) | The same as `terraform/gcp-cloud-run`, in TypeScript | Pulumi 3, Node.js 20 or later, Google Cloud credentials |
| [`packer/aws`](packer/aws) | An Amazon Machine Image (amd64 or arm64) with Surfmonkey installed and tested, whose instances each make their own API key on first boot | Packer 1.9 or later, AWS credentials |
| [`fly`](fly) | A `fly.toml` for the project's image | `flyctl` |
| [`railway`](railway) | A `railway.json` and a Dockerfile, and the steps to publish a template | A Railway account |

Kubernetes has its own, better tested home: the [Helm chart](../charts/surfmonkey), and plain manifests in the [Kubernetes guide](https://newfoundcodes.github.io/surfmonkey/deployment/kubernetes/).

## What to know before you apply one

- **They are checked, not deployed.** On every change CI runs `terraform fmt` and `terraform validate`, `packer validate`, the Pulumi programs' type check and tests, a parse of `fly.toml` and a schema check of `railway.json`, and Go tests that compare the examples with the server's own configuration model and API description. That shows the files are well formed and agree with the server. It does not show that your account's quotas, policies and organization constraints accept them, so read the plan (`terraform plan`, `pulumi preview`) before you apply.
- **The API key is the server's own protection, not the only one.** The AWS examples take a list of allowed CIDR blocks with no default, so the API is never open to the internet by omission. The Cloud Run examples keep the service private to IAM unless you set `allow_unauthenticated` (`allowUnauthenticated`). Whatever you choose, a key that the tool generates for you is kept in its state (Terraform state, Pulumi state as a secret) and, on EC2, in the instance's user data: protect those, or pass a key you keep in a secret manager.
- **No example puts TLS in front of the server.** Cloud Run and Fly.io terminate TLS for you. The EC2 examples listen on plain HTTP: use a private network, or put a load balancer or a reverse proxy in front (see [reverse proxy](https://newfoundcodes.github.io/surfmonkey/deployment/reverse-proxy/)).
- **Sessions and jobs belong to the instance that created them.** A platform that adds instances splits them, and one that stops or replaces an instance ends them: the examples attach no volume, so the disk of Cloud Run, Fly.io and Railway does not outlive the instance. The Fly.io example runs one Machine and never stops it. The Cloud Run example keeps one instance running, may add two more under load, and turns on session affinity, which is best effort: set `max_instances` (`maxInstances`) to 1 when clients keep sessions or jobs across requests. Read [scaling](https://newfoundcodes.github.io/surfmonkey/deployment/scaling/) before you raise the limits.
- **The browser sandbox depends on the platform.** The image keeps its sandbox fallback on, so the server starts where the platform does not let Chromium create its sandbox. `GET /api/v1/system/info` reports (`browser.sandbox`, `browser.sandboxFallback`) which one you got; the [hardening guide](https://newfoundcodes.github.io/surfmonkey/deployment/hardening/) says what each means.

## Releases and versions

The examples that install or run a release take its version without the `v` prefix (`1.2.3`). The `.deb` comes from the GitHub release (`surfmonkey_<version>-1_<amd64|arm64>.deb`), whose `SHA256SUMS` is signed with Sigstore; the Terraform and Pulumi examples take that checksum (`package_sha256`) and refuse a download that does not match. The image is `ghcr.io/newfoundcodes/surfmonkey:<version>`. See [Verifying releases](https://newfoundcodes.github.io/surfmonkey/deployment/verifying-releases/) to check the signatures yourself.

The `1.0.0` that appears in the examples stands for the release you run; set your own.
