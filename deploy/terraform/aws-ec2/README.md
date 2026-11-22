# Surfmonkey on one EC2 instance (Terraform)

One instance that runs Surfmonkey from its release package, behind a security group that admits only the CIDR blocks you list. By default it starts from Canonical's current Ubuntu 24.04 image and installs the `.deb` from the GitHub release at first boot; with `ami_id` it starts from the [Surfmonkey AMI](../../packer/aws) instead and installs nothing.

## Use it

```sh
cp terraform.tfvars.example terraform.tfvars   # set allowed_cidrs and surfmonkey_version
terraform init
terraform plan
terraform apply
```

The API answers a minute or two after the instance starts, while cloud-init installs the package:

```sh
export SURFMONKEY_URL=$(terraform output -raw url)
export SURFMONKEY_API_KEY=$(terraform output -raw api_key)
curl -fsS "$SURFMONKEY_URL/readyz"
curl -fsS -H "Authorization: Bearer $SURFMONKEY_API_KEY" "$SURFMONKEY_URL/api/v1/system/info"
```

The `surfmonkey` command line reads the same two variables, so `surfmonkey sessions list` works from any machine that has it.

`terraform output instance_id` is the instance. With `enable_ssm` on (the default), `aws ssm start-session --target <id>` opens a shell: there is no SSH key and no port 22.

## What it creates

- An instance of `instance_type` (default `t3.large`, 8 GiB: about six browser slots) with an encrypted gp3 root volume, **IMDSv2 required and a hop limit of 1**, so a page that the browser renders cannot reach the instance's credentials through the metadata service.
- A security group with one ingress rule per entry of `allowed_cidrs` (TCP on `port`, 9876 by default) and all traffic out, which the browser needs to fetch pages and the instance needs to fetch the package. Narrow the egress with the URL policy and a proxy when the pages are not yours: see the [hardening guide](https://newfoundcodes.github.io/surfmonkey/deployment/hardening/).
- With `enable_ssm`, a role with the `AmazonSSMManagedInstanceCore` policy and its instance profile.
- A 40-character API key from the random provider, unless you give `api_key`.

User data writes two files, then installs the package unless `surfmonkey` is already there (the AMI case):

- `/etc/surfmonkey/cloud.env` (mode 0600) with the settings below, and
- `/etc/systemd/system/surfmonkey.service.d/10-cloud.conf`, a drop-in that loads it. The package's own unit and `/etc/surfmonkey/config.yaml` stay as the package ships them, so upgrades never ask about a changed file.

| Setting | Value |
| --- | --- |
| `SURFMONKEY_SERVER_HOST` | `0.0.0.0` (the packaged configuration listens on 127.0.0.1 only) |
| `SURFMONKEY_SERVER_PORT` | `port` |
| `SURFMONKEY_SECURITY_API_KEYS` | the key |
| `SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS` | `slots` (default 6) |
| `SURFMONKEY_LOGGING_FORMAT` | `json`, for the journal |

`extra_environment` adds more `SURFMONKEY_*` settings, or overrides these; `surfmonkey config env` lists every name.

## Inputs worth knowing

| Variable | Default | |
| --- | --- | --- |
| `allowed_cidrs` | none | Required, and on purpose without a default |
| `surfmonkey_version` | `""` | Release to install (`1.2.3`, no `v`); needed unless `ami_id` is set |
| `package_sha256` | `""` | The `.deb`'s SHA-256 from the release's signed `SHA256SUMS`; the instance refuses a download that differs |
| `ami_id` | `""` | The AMI that `deploy/packer/aws` builds |
| `architecture` | `amd64` | `arm64` for Graviton (`t4g`, `m7g`) instance types: set `instance_type` too |
| `slots` | `6` | Browser slots; roughly one core and 1.5 GiB each |
| `api_key` | generated | Sensitive |
| `vpc_id`, `subnet_id`, `associate_public_ip` | default VPC, public | Give both IDs when you set one; turn the public address off behind a load balancer or a VPN |
| `tags` | `{}` | Added to the `Application` and `ManagedBy` tags that every resource gets |

## Things to know

- **The key is in the state and in the user data.** `terraform output -raw api_key` shows it, and anyone who can read the instance's user data (`ec2:DescribeInstanceAttribute`) can too. Protect the state, and pass your own `api_key` from a secret manager if that is not enough. Changing the key replaces the instance (`user_data_replace_on_change`).
- **The URL has no TLS.** Use a private network, or a load balancer or reverse proxy in front.
- The lock file is not committed: one made on a single platform fails `terraform init` on the others.
- To upgrade, change `surfmonkey_version` and apply: the instance is replaced (with `ami_id`, build a new image and change that). For in-place upgrades use the package repositories, as the [upgrade guide](https://newfoundcodes.github.io/surfmonkey/deployment/upgrading/) describes.
