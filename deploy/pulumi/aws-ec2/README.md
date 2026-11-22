# Surfmonkey on one EC2 instance (Pulumi)

The same stack as [`terraform/aws-ec2`](../../terraform/aws-ec2), in TypeScript: one instance that installs the release package at first boot (or starts from the [Surfmonkey AMI](../../packer/aws)), behind a security group that admits only the CIDR blocks you list. Read that README for what the instance, the security group and the user data contain; this one covers what differs.

## Use it

```sh
npm ci
pulumi stack init dev
pulumi config set --path 'allowedCidrs[0]' 203.0.113.0/24
pulumi config set surfmonkeyVersion 1.0.0
pulumi up
```

```sh
export SURFMONKEY_URL=$(pulumi stack output url)
export SURFMONKEY_API_KEY=$(pulumi stack output apiKey --show-secrets)
curl -fsS "$SURFMONKEY_URL/readyz"
curl -fsS -H "Authorization: Bearer $SURFMONKEY_API_KEY" "$SURFMONKEY_URL/api/v1/system/info"
```

The `surfmonkey` command line reads the same two variables, so `surfmonkey sessions list` works from any machine that has it.

Pulumi needs AWS credentials and a backend (Pulumi Cloud, or `pulumi login file://~/.pulumi-state` for a local one). The API answers a minute or two after the instance starts.

## Configuration

| Key | Default | |
| --- | --- | --- |
| `allowedCidrs` | none | Required: a list of CIDR blocks that may reach the API |
| `surfmonkeyVersion` | `""` | Release to install (`1.2.3`, no `v`); needed unless `amiId` is set |
| `packageSha256` | `""` | The `.deb`'s SHA-256 from the release's signed `SHA256SUMS`; the instance refuses a download that differs |
| `amiId` | `""` | The AMI that `deploy/packer/aws` builds; nothing is installed at boot |
| `architecture` | `amd64` | `amd64` or `arm64`; set `instanceType` to match (`t4g.large`) |
| `instanceType`, `rootVolumeGb` | `t3.large`, `30` | |
| `slots` | `6` | Browser slots (`SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS`) |
| `port` | `9876` | |
| `apiKey` | generated | Set it with `pulumi config set --secret apiKey` |
| `extraEnvironment` | `{}` | More `SURFMONKEY_*` settings, as an object |
| `vpcId`, `subnetId`, `associatePublicIp` | default VPC, public | |
| `enableSsm` | `true` | Role for Session Manager; there is no SSH key and no port 22 either way |
| `name` | `surfmonkey` | |

The program refuses what the Terraform variables refuse: no CIDR block, a version with a `v` prefix, a checksum that is not 64 hexadecimal digits, an unknown architecture, no slots, a setting that is not `SURFMONKEY_*`, a value that systemd's environment file would misread, and neither a version nor an image.

## What differs from the Terraform example

- **Tags:** there is no `tags` setting. Pulumi's way is `pulumi config set --path 'aws:defaultTags.tags.team' qa`, which tags every resource that takes tags.
- **Region:** `aws:region` is set to `us-east-1` in `Pulumi.yaml`; change it per stack.
- **The key** is a Pulumi secret: encrypted in the stack's state, and still readable by anyone who can read the instance's user data. `pulumi stack output apiKey --show-secrets` prints it.
- **No preconditions at plan time.** The checks run when the program starts, so `pulumi preview` shows them.

## Tests

`npm test` runs the program against Pulumi's mock engine: it creates every resource in memory, with no cloud account and no Pulumi CLI, and checks the instance, the security group, the user data and the refusals. `npm run typecheck` runs the compiler. Neither deploys anything: `pulumi preview` shows what an apply would do.
