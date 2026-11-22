#!/usr/bin/env bash
# Renders the user data of the Terraform example and of the Pulumi example with
# the same inputs, with and without a checksum, and checks that it is the same
# file apart from the comment at the top.
#
# Needs terraform and node on the path, and the Pulumi example's dependencies
# (npm ci in deploy/pulumi/aws-ec2).
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

cp "$here/terraform/aws-ec2/cloud-init.yaml.tftpl" "$work/"
cat >"$work/main.tf" <<'TF'
variable "sha" {
  type    = string
  default = ""
}

output "rendered" {
  value = templatefile("${path.module}/cloud-init.yaml.tftpl", {
    environment = {
      SURFMONKEY_SERVER_HOST       = "0.0.0.0"
      SURFMONKEY_SERVER_PORT       = "9876"
      SURFMONKEY_SECURITY_API_KEYS = "k3y"
      SURFMONKEY_LOGGING_FORMAT    = "json"
    }
    package_url    = "https://example.test/surfmonkey_1.0.0-1_amd64.deb"
    package_sha256 = var.sha
  })
}
TF

status=0
for sha in "" "$(printf 'a%.0s' $(seq 64))"; do
  label=${sha:+with a checksum}
  label=${label:-without a checksum}

  (cd "$work" && terraform init -input=false -no-color >/dev/null &&
    terraform apply -auto-approve -input=false -no-color -var "sha=$sha" >/dev/null &&
    terraform output -raw rendered >terraform.yaml)

  (cd "$here/pulumi/aws-ec2" && npx ts-node -e '
    const { cloudInit } = require("./cloud-init");
    process.stdout.write(cloudInit({
      environment: {
        SURFMONKEY_SERVER_HOST: "0.0.0.0",
        SURFMONKEY_SERVER_PORT: "9876",
        SURFMONKEY_SECURITY_API_KEYS: "k3y",
        SURFMONKEY_LOGGING_FORMAT: "json",
      },
      packageUrl: "https://example.test/surfmonkey_1.0.0-1_amd64.deb",
      packageSha256: process.argv[1] ?? "",
    }));' "$sha" >"$work/pulumi.yaml")

  # Terraform's template starts with a comment that says where it comes from.
  if diff <(grep -v '^# ' "$work/terraform.yaml") "$work/pulumi.yaml"; then
    echo "ok: the same cloud-config $label"
  else
    echo "the Terraform template and the Pulumi function render different cloud-config $label" >&2
    status=1
  fi
done
exit $status
