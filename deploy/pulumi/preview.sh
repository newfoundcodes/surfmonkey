#!/usr/bin/env bash
# Runs `pulumi preview` on a Pulumi example with the real Pulumi engine and the
# real provider, against nothing: a state backend in a temporary directory and
# credentials that are not real. The tests of each example (npm test) run the
# program against a mock engine, which does not know the provider's schema;
# this is the check that the provider accepts what the program creates.
#
#   preview.sh aws-ec2
#   preview.sh gcp-cloud-run
#
# Needs pulumi on the path, the example's dependencies (npm ci in its
# directory), and the network, for Pulumi to download the providers (set
# PULUMI_HOME to keep them between runs). Nothing is created or changed.
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
example=${1:?usage: preview.sh aws-ec2|gcp-cloud-run}
[ -d "$here/$example/node_modules" ] || { echo "run npm ci in $here/$example first" >&2; exit 2; }
cd "$here/$example"

state=$(mktemp -d)
cleanup() {
  pulumi stack rm --yes --force ci >/dev/null 2>&1 || true
  rm -rf "$state" Pulumi.ci.yaml
}
trap cleanup EXIT

export PULUMI_BACKEND_URL="file://$state"
export PULUMI_CONFIG_PASSPHRASE=ci
export PULUMI_SKIP_UPDATE_CHECK=true
export CI=true

pulumi stack init ci >/dev/null

case "$example" in
aws-ec2)
  # Credentials that are not real, and a provider that does not try them.
  export AWS_ACCESS_KEY_ID=ci AWS_SECRET_ACCESS_KEY=ci AWS_EC2_METADATA_DISABLED=true
  for key in skipCredentialsValidation skipRequestingAccountId skipMetadataApiCheck skipRegionValidation; do
    pulumi config set "aws:$key" true
  done
  pulumi config set --path 'allowedCidrs[0]' 203.0.113.0/24
  pulumi config set surfmonkeyVersion 1.0.0
  # An image of the account's own, so that the lookup of Canonical's is skipped.
  pulumi config set amiId ami-0123456789abcdef0
  # The role, the profile and its policy, the security group and its two kinds
  # of rule, the generated key, the instance, and the stack itself.
  want=9
  # What the program refuses, and says so.
  refuse=(surfmonkeyVersion v1.0.0 "without a v prefix")
  ;;
gcp-cloud-run)
  export GOOGLE_OAUTH_ACCESS_TOKEN=ci
  pulumi config set projectId ci
  pulumi config set surfmonkeyVersion 1.0.0
  pulumi config set proxyGhcrInArtifactRegistry true
  pulumi config set allowUnauthenticated true
  # Three APIs, the key and its secret, version and access, the service
  # account, the Artifact Registry repository, the service and its public
  # invoker, and the stack itself.
  want=12
  refuse=(slots 0 "slots is a whole number of at least 1")
  ;;
*)
  echo "no checks for $example" >&2
  exit 2
  ;;
esac

out=$(pulumi preview --non-interactive 2>&1) || {
  echo "pulumi preview failed:" >&2
  echo "$out" >&2
  exit 1
}
if ! grep -Eq "^ *\+ $want to create$" <<<"$out"; then
  echo "expected $want resources to create:" >&2
  echo "$out" >&2
  exit 1
fi
echo "ok: pulumi preview creates $want resources"

# The program refuses what it should, through the real engine.
pulumi config set "${refuse[0]}" "${refuse[1]}"
if out=$(pulumi preview --non-interactive 2>&1); then
  echo "pulumi preview accepted ${refuse[0]}=${refuse[1]}" >&2
  exit 1
fi
if ! grep -qF -- "${refuse[2]}" <<<"$out"; then
  echo "pulumi preview refused ${refuse[0]}=${refuse[1]}, but not for \"${refuse[2]}\":" >&2
  echo "$out" >&2
  exit 1
fi
echo "ok: pulumi preview refuses ${refuse[0]}=${refuse[1]}"
