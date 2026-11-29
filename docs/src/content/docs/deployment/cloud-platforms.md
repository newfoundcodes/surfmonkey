---
title: Cloud platforms and infrastructure as code
description: Running Surfmonkey on AWS, Google Cloud Run, Fly.io and Railway. The Terraform, Pulumi and Packer examples in the repository, what each platform changes for a browser service, how the API key and the state are kept, and what is checked about the examples and what is not.
sidebar:
  order: 4.7
keywords: [aws, ec2, ami, packer, terraform, pulumi, cloud run, google cloud, fly.io, railway, infrastructure as code, serverless, cloud-init, secret manager, iac]
---

The [`deploy/`](https://github.com/newfoundcodes/surfmonkey/tree/main/deploy) directory of the repository holds working starting points for the platforms people ask about, written as code you copy and change: Terraform and Pulumi for **one EC2 instance** and for **Cloud Run**, a Packer template for an **Amazon Machine Image**, a `fly.toml` for **Fly.io**, and a `railway.json` and a recipe for a **Railway** template. Kubernetes has the [Helm chart](/deployment/helm/); every other host is covered by the [package](/deployment/package-managers/) and [Docker](/deployment/docker/) guides.

## The short version

- **One server you control: EC2.** [`terraform/aws-ec2`](https://github.com/newfoundcodes/surfmonkey/tree/main/deploy/terraform/aws-ec2) or [`pulumi/aws-ec2`](https://github.com/newfoundcodes/surfmonkey/tree/main/deploy/pulumi/aws-ec2) create an Ubuntu 24.04 instance that installs the release package at first boot, behind a security group that admits only the CIDR blocks you list. [`packer/aws`](https://github.com/newfoundcodes/surfmonkey/tree/main/deploy/packer/aws) builds an AMI with the package already installed, whose instances each make an API key of their own.
- **Requests that do not need to remember anything: Cloud Run.** [`terraform/gcp-cloud-run`](https://github.com/newfoundcodes/surfmonkey/tree/main/deploy/terraform/gcp-cloud-run) or [`pulumi/gcp-cloud-run`](https://github.com/newfoundcodes/surfmonkey/tree/main/deploy/pulumi/gcp-cloud-run) run the container image as a second-generation Cloud Run service, one request per browser slot, with the key in Secret Manager.
- **The shortest path to a URL: Fly.io or Railway.** [`fly`](https://github.com/newfoundcodes/surfmonkey/tree/main/deploy/fly) and [`railway`](https://github.com/newfoundcodes/surfmonkey/tree/main/deploy/railway) run the same image with the settings a platform needs.
- **They are checked, not deployed.** CI validates, plans and previews them against nothing and compares them with the server; it has never applied one to an account. Read the plan before you apply, and see [what is checked](#what-is-checked-and-what-is-not).

## Choosing

| Aspect | EC2 | Cloud Run | Fly.io | Railway |
| --- | --- | --- | --- | --- |
| **Runs** | the `.deb`, as a systemd service | the container image | the container image | the container image |
| **TLS** | none: put a load balancer or [reverse proxy](/deployment/reverse-proxy/) in front | Google's, on by default | Fly's, on by default | Railway's, on a generated domain |
| **Who can call it** | the CIDR blocks you list | IAM, unless you open it | anyone, unless you restrict it | anyone with the URL |
| **Browser memory** | the instance's RAM, with the host's own `/dev/shm` | the instance's memory, which holds its whole file system too | the Machine's memory | the service's memory |
| **Sessions and jobs** | on the instance, which you keep | on the instance, which Cloud Run may replace or add to | on the Machine | on the service |
| **You look after** | the OS, the sizing, the upgrades | the image tag and the limits | the image tag and the size | the image tag |

If callers keep [sessions](/guides/sessions/) or [jobs](/guides/jobs/) between requests, a host that stays up and that you size yourself (EC2, or a single Fly.io Machine or Railway service) is the simpler fit. For one-shot calls (a screenshot, a PDF, a page's text) Cloud Run's per-request scaling suits, with the cold start of an instance that scales to zero as the price.

## What a platform changes for a browser service

These are the same on every platform, and the examples set what they can.

- **Memory is the limit, more than CPU.** Chromium wants about 1.5 GiB and a core per browser slot. Every example takes a slot count (`slots`), sets `security.maxConcurrentRequests` to it, and sizes the machine to match; raise the memory before the count. On Cloud Run the instance's file system is memory too, so Chromium's buffers and downloads count against it.
- **`/dev/shm`.** Chromium renders through shared memory, and a small `/dev/shm` crashes tabs. EC2 has the host's own. Cloud Run allows no volume under `/dev`, and on Fly.io and Railway the platform decides the size, so the Cloud Run and Fly.io examples set `browser.args` to `--disable-dev-shm-usage` (Chromium then keeps its buffers in `/tmp`) and turn off the guard that watches `/dev/shm` (`limits.guards.minFreeShmBytes: 0`), which would have nothing to watch. The Railway recipe lists the same two settings for a service whose `/dev/shm` turns out too small.
- **The sandbox.** The `.deb` on Ubuntu 24.04 installs an AppArmor profile that lets the browser create its sandbox, and its configuration refuses to start without one: if an instance does not answer, `journalctl -u surfmonkey` says why. The container image keeps `browser.sandboxFallback: true`, so it starts whether or not the platform lets Chromium create its sandbox. It reports which one happened in `GET /api/v1/system/info` (`browser.sandbox` and `browser.sandboxFallback`), and the [hardening guide](/deployment/hardening/#5-browser-sandboxing) says what to do when it is off. Check it on every platform: none of these examples was run on a real one to learn the answer.
- **Shutdown.** Platforms send SIGTERM and kill the process after a grace period: 10 seconds on Cloud Run, `kill_timeout` on Fly.io. The server's default shutdown timeout is 20 seconds, so the Cloud Run example sets `server.shutdownTimeout` to 8 seconds and the Fly.io example gives the app 30.
- **Sessions and jobs belong to the instance that created them.** Sessions are bound to the browser process that holds them and, with the default queue, jobs and their results to the instance's own queue. An instance that is replaced or stopped ends them (none of the examples attaches a volume, so the disk of Cloud Run, Fly.io and Railway does not outlive the instance, while an EC2 instance keeps its disk, so its job queue and, once you turn them on, its session snapshots survive a restart), and a second instance splits them. The examples start with one instance and say how many more is safe; [Scaling](/deployment/scaling/) explains session routing and the shared job queue.
- **The browser can be told to fetch anything.** The URL policy blocks private networks, link-local addresses (the cloud metadata service among them) and `localhost` by default, which is the first defence. The EC2 examples add two: an instance that answers only IMDSv2 with a hop limit of one, so a page the browser renders cannot reach the instance's credentials, and a security group you can narrow further. [Hardening](/deployment/hardening/) has the rest.
- **The API key is the server's own protection, not the only one.** The AWS examples have no default for the CIDR blocks that may reach the API, and the Cloud Run examples keep the service private to IAM until you say otherwise.

## AWS

### One instance (Terraform or Pulumi)

Both versions create the same stack and write the same user data, which installs `surfmonkey_<version>-1_<arch>.deb` from the GitHub release (optionally refusing a download whose SHA-256 differs from the one you give, taken from the release's [signed `SHA256SUMS`](/deployment/verifying-releases/)), gives the service its settings in a drop-in that no package owns, and starts it.

```sh
cd deploy/terraform/aws-ec2
cp terraform.tfvars.example terraform.tfvars   # allowed_cidrs and surfmonkey_version
terraform init && terraform apply
```

```sh
cd deploy/pulumi/aws-ec2
npm ci
pulumi stack init dev
pulumi config set --path 'allowedCidrs[0]' 203.0.113.0/24
pulumi config set surfmonkeyVersion 1.0.0
pulumi up
```

The instance has an encrypted root volume, no SSH key and no port 22: with `enable_ssm` it gets the Session Manager policy, and `aws ssm start-session` opens a shell. The API answers a minute or two after the instance starts, on plain HTTP; the output `url` is its address and `api_key` its key.

### The AMI

[`packer/aws`](https://github.com/newfoundcodes/surfmonkey/tree/main/deploy/packer/aws) builds an image of Ubuntu 24.04 with the package installed and **smoke-tested**: the build starts the service, waits for `/readyz`, takes a screenshot of a page and reads `/api/v1/system/info`, and fails if any of that does not work. Run it once per architecture:

```sh
cd deploy/packer/aws
packer init .
packer build -var surfmonkey_version=1.0.0 -var architecture=amd64 .
packer build -var surfmonkey_version=1.0.0 -var architecture=arm64 .
```

An instance launched from the image makes its API key on first boot, once per instance (a cloud-init per-instance script), and writes it to `/etc/surfmonkey/instance.env`, readable by root only: `sudo cat /etc/surfmonkey/instance.env`. Two instances from one image never share a key. User data that sets the key (the Terraform and Pulumi examples do, through `ami_id` / `amiId`) loads later and wins.

The workflow `.github/workflows/ami.yml` builds and publishes the image for each stable release when the repository is set up for it. It verifies the release's `SHA256SUMS` signature with cosign, takes the checksum of the package of each architecture from it, and passes it to Packer, so the image holds the package the release signed. It needs an IAM role that GitHub's OIDC provider can assume, named in the repository variable `AMI_ROLE_ARN`; `AMI_REGION`, `AMI_COPY_REGIONS` and `AMI_PUBLIC` (`true` shares the images with every AWS account) are optional. Without `AMI_ROLE_ARN` it only validates the template.

## Google Cloud Run

[`terraform/gcp-cloud-run`](https://github.com/newfoundcodes/surfmonkey/tree/main/deploy/terraform/gcp-cloud-run) and [`pulumi/gcp-cloud-run`](https://github.com/newfoundcodes/surfmonkey/tree/main/deploy/pulumi/gcp-cloud-run) create:

- a Cloud Run service on the **second-generation execution environment**, with the CPU kept between requests, startup CPU boost, **one request per browser slot** (`maxInstanceRequestConcurrency` and `security.maxConcurrentRequests` are both `slots`), best-effort session affinity, a startup probe on `/readyz` and a liveness probe on `/livez`;
- the API key in Secret Manager, read by a service account that has access to that one secret;
- optionally an Artifact Registry remote repository for `ghcr.io`, so that a ghcr.io outage does not stop new instances from starting. Cloud Run can run the public image from ghcr.io directly, and that is the default.

```sh
cd deploy/terraform/gcp-cloud-run
terraform init
terraform apply -var project_id=my-project -var surfmonkey_version=1.0.0
```

The service is **private to IAM** by default. A caller needs `roles/run.invoker` and sends two credentials: Cloud Run reads the `Authorization` header for the Google identity token, so Surfmonkey's key goes in `X-API-Key`. Set `allow_unauthenticated` (`allowUnauthenticated`) to let anyone call it, and the key becomes the only protection.

Three details are Cloud Run's, and the examples set them: `--disable-dev-shm-usage` and the guard at zero (no volume under `/dev`), a shutdown timeout of 8 seconds (the kill comes 10 seconds after SIGTERM), and a request timeout of 330 seconds, which has to outlast `limits.maxOperationTimeout` (5 minutes by default). Keep `max_instances` at 1 when clients keep sessions or jobs across requests.

## Fly.io

[`fly/fly.toml`](https://github.com/newfoundcodes/surfmonkey/tree/main/deploy/fly) runs the image with HTTPS forced, a health check on `/readyz`, SIGTERM and a 30-second `kill_timeout`, concurrency limits that follow the browser slots, and one Machine that is never stopped:

```sh
cd deploy/fly
fly launch --no-deploy --copy-config --name my-surfmonkey --region ams
fly secrets set SURFMONKEY_SECURITY_API_KEYS="$(openssl rand -hex 24)"
fly deploy
```

The app is public as soon as it is deployed, so set the key first.

## Railway

[`railway`](https://github.com/newfoundcodes/surfmonkey/tree/main/deploy/railway) has two ways in. The shortest runs the image with no repository files at all: add a service from `ghcr.io/newfoundcodes/surfmonkey:<version>`, set `SURFMONKEY_SECURITY_API_KEYS`, `PORT=9876` (Railway routes traffic and checks health at the port in `PORT`) and the health check path `/readyz`, and generate a domain. The other points a service at the `deploy/railway` directory of a repository, where `railway.json` and a small Dockerfile say the same. The directory's README has the steps to publish a template, which Railway keeps in its own service and not in a repository.

## The API key and the state

Every example needs a key, and each keeps it where its tool keeps secrets, which is not nowhere:

- **Terraform** generates a 40-character key unless you pass `api_key`, and keeps it in **the state**; `terraform output -raw api_key` prints it. On EC2 it is also in the instance's **user data**, readable by anyone allowed to describe the instance. Protect the state, and pass a key from your secret manager when that is not enough.
- **Pulumi** keeps the key as a **secret** in the stack's state, encrypted by the stack's secrets provider; `pulumi stack output apiKey --show-secrets` prints it. The user data of the EC2 example holds it too.
- **Cloud Run** keeps it in **Secret Manager** and gives the service a reference, so it is not in the service definition (it is in the Terraform or Pulumi state, which wrote it).
- **The AMI** makes one per instance and keeps it only on that instance.

For more than one caller, give each [its own named key](/api/authentication/#named-keys) with scopes, and keep the first one for operators.

## What is checked, and what is not

On every change, CI (`.github/workflows/deploy.yml`):

- runs `terraform fmt` and `terraform validate` on **Terraform 1.5** (the oldest the examples claim) and on the latest, then **plans each example against nothing**, with credentials that are not real, for the inputs they accept and the ones they must refuse;
- runs `packer fmt` and `packer validate` for both architectures, and `shellcheck` on the scripts;
- type-checks the Pulumi programs, runs their tests against Pulumi's mock engine, and runs `pulumi preview` with the real engine and provider and a state backend in a temporary directory;
- runs Go tests that compare the examples with the server itself: every `SURFMONKEY_*` name must be a setting the server reads, every value must load and validate with the server's own configuration loader, the health checks must be endpoints the API description lists without a key, the ports and timeouts must agree with the server's defaults and with the platform's grace period, the Terraform and Pulumi versions of an example must agree on their defaults and on every property that protects the deployment, and the first-boot script of the AMI must give each run a different key that the server accepts;
- parses `fly.toml` with a TOML parser and validates `railway.json` against Railway's JSON Schema;
- renders the user data with Terraform and with Pulumi and checks the two are the same file.

That shows the files are well formed, that they agree with each other and with the server, and that the tools accept them. It does **not** show that an account's quotas, policies and organization constraints accept them, that an image boots and answers, that a platform lets Chromium create its sandbox, or what the platform bills. Nobody has applied these examples to a real AWS, Google Cloud, Fly.io or Railway account as part of the repository's tests. Treat them as a reviewed starting point: read the plan, apply to an account you can throw away first, and check `GET /api/v1/system/info` once the service is up.
