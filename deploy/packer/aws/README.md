# The Surfmonkey AMI (Packer)

Builds an Amazon Machine Image of Ubuntu 24.04 with Surfmonkey installed from its release package, for amd64 and arm64 (Graviton). Launch it with the [Terraform](../../terraform/aws-ec2) or [Pulumi](../../pulumi/aws-ec2) example (`ami_id` / `amiId`), or by hand.

## Build it

```sh
cd deploy/packer/aws
packer init .
packer build -var surfmonkey_version=1.0.0 -var architecture=amd64 .
packer build -var surfmonkey_version=1.0.0 -var architecture=arm64 .
```

Run it once per architecture. `manifest.json` lists the image ID of each build. Your credentials need the permissions Packer's [Amazon EBS builder](https://developer.hashicorp.com/packer/integrations/hashicorp/amazon/latest/components/builder/ebs) documents.

| Variable | Default | |
| --- | --- | --- |
| `surfmonkey_version` | none | Release to install (`1.2.3`, no `v`) |
| `package_sha256` | `""` | The `.deb`'s SHA-256 from the release's signed `SHA256SUMS`. Empty reads `SHA256SUMS` from the same release, which only catches a damaged download: pass the checksum you verified (see [Verifying releases](https://newfoundcodes.github.io/surfmonkey/deployment/verifying-releases/)) to catch a replaced one |
| `architecture` | `amd64` | `amd64` or `arm64` |
| `region`, `ami_regions` | `us-east-1`, none | Where it is built, and the regions it is copied to |
| `public` | `false` | Share the image and its snapshot with every account. Only for an image that holds nothing of yours |
| `instance_type`, `subnet_id` | `t3.large` or `t4g.large`, default VPC | The build machine |
| `name_prefix` | `surfmonkey` | Image names are `<prefix>-<version>-ubuntu-24.04-<arch>-<timestamp>` |

## What is in the image

- Canonical's newest Ubuntu 24.04 server image of that architecture, the release `.deb` (checksum verified), and the service **enabled**, with the packaged configuration: listening on 127.0.0.1, until the instance gives it a key and a listener address.
- **IMDSv2 only** (`imds_support = v2.0`, tokens required, a hop limit of 1), so a page that the browser renders cannot reach the instance's credentials through the metadata service.
- A 30 GiB gp3 root volume. Launching an instance can make it larger.
- The build **smoke-tests the package**: it starts the service, waits for `/readyz`, takes a screenshot of `https://example.com` and fetches `/api/v1/system/info`, and fails the build when any of that does not work. The build machine needs outbound internet access.
- The machine is cleaned before the image is taken: cloud-init state and logs, SSH host keys and authorized keys, the service's data directory, the package caches.

## First boot

`cloud-init` runs `/var/lib/cloud/scripts/per-instance/10-surfmonkey-key` once for every instance that launches from the image, so **two instances from one AMI never share an API key**, and a reboot or a stop and start keeps the key. The script writes 256 random bits as hexadecimal digits to `/etc/surfmonkey/instance.env` (mode 0600, root only), together with `SURFMONKEY_SERVER_HOST=0.0.0.0`, and restarts the service. The service reads that file through the drop-in `05-instance.conf`.

```sh
sudo cat /etc/surfmonkey/instance.env      # over Session Manager, for instance
```

Settings that user data puts in `/etc/surfmonkey/cloud.env` (the Terraform and Pulumi examples do) load later, through `10-cloud.conf`, and win when both set a name. So with those examples the key they were given is the one that counts, and the first-boot key stays unused.

## Things to know

- **No TLS, no firewall.** The image listens on every interface once it has started; put it in a security group that admits only the callers you want, as the Terraform and Pulumi examples do.
- **A public image is public.** It carries the release package and nothing else; check any change you make to `provision.sh` before you set `public`.
- **Upgrades:** build a new image, or use the package repositories on a running instance ([upgrade guide](https://newfoundcodes.github.io/surfmonkey/deployment/upgrading/)).
- CI validates the template (`packer validate`, `packer fmt`, `shellcheck`) and a Go test runs the first-boot script against a temporary directory; only a build in your account shows that the image boots and answers. The workflow `.github/workflows/ami.yml` builds and publishes the image for a release when the repository variables it lists are set.
