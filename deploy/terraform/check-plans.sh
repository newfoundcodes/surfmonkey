#!/usr/bin/env bash
# Plans a Terraform example against nothing: no account and no credentials that
# work, so `terraform plan` evaluates every variable, validation and template
# but cannot read or change anything. It checks that the accepted inputs plan
# the resources they should, and that each refused input is refused for the
# reason it is meant to be.
#
#   check-plans.sh aws-ec2
#   check-plans.sh gcp-cloud-run
#
# Needs terraform on the path, and the network for `terraform init` to fetch the
# providers (set TF_PLUGIN_CACHE_DIR to keep them between runs).
#
# The rule that the AWS example has either a version or an image is a
# precondition of the instance, which is only evaluated after AWS answers the
# lookup of Canonical's image, so it is not tested here.
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
example=${1:?usage: check-plans.sh aws-ec2|gcp-cloud-run}
[ -d "$here/$example" ] || { echo "no example $example" >&2; exit 2; }

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
find "$here/$example" -maxdepth 1 -type f \( -name '*.tf' -o -name '*.tftpl' \) -exec cp {} "$work/" \;
cd "$work"

case "$example" in
aws-ec2)
  # Credentials that are not real, and a provider that does not try them.
  export AWS_ACCESS_KEY_ID=ci AWS_SECRET_ACCESS_KEY=ci AWS_EC2_METADATA_DISABLED=true AWS_REGION=us-east-1
  cat >override.tf <<'TF'
provider "aws" {
  skip_credentials_validation = true
  skip_requesting_account_id  = true
  skip_metadata_api_check     = true
  skip_region_validation      = true
}
TF
  # An image of the account's own, so that the lookup of Canonical's is skipped.
  base=(-var 'allowed_cidrs=["203.0.113.0/24"]' -var surfmonkey_version=1.0.0 -var ami_id=ami-0123456789abcdef0)
  ;;
gcp-cloud-run)
  export GOOGLE_OAUTH_ACCESS_TOKEN=ci
  base=(-var project_id=ci -var surfmonkey_version=1.0.0)
  ;;
*)
  echo "no checks for $example" >&2
  exit 2
  ;;
esac

terraform init -backend=false -input=false -no-color >/dev/null

failed=0

plan() { terraform plan -input=false -no-color -refresh=false "${base[@]}" "$@" 2>&1; }

# The message of an error, on one line: Terraform wraps it and draws a bar.
flat() { tr '\n' ' ' | sed 's/│//g' | tr -s ' '; }

# expect_plan LABEL COUNT [terraform arguments]: the plan adds COUNT resources.
expect_plan() {
  local label=$1 count=$2 out
  shift 2
  if out=$(plan "$@") && grep -q "^Plan: $count to add, 0 to change, 0 to destroy\." <<<"$out"; then
    echo "ok: $label plans $count resources"
  else
    echo "FAILED: $label did not plan $count resources" >&2
    echo "$out" >&2
    failed=1
  fi
}

# expect_refusal MESSAGE LABEL [terraform arguments]: the plan fails, and the
# error says MESSAGE.
expect_refusal() {
  local want=$1 label=$2 out
  shift 2
  if out=$(plan "$@"); then
    echo "FAILED: $label was accepted" >&2
    failed=1
  elif grep -qF -- "$want" < <(flat <<<"$out"); then
    echo "ok: refuses $label"
  else
    echo "FAILED: $label was refused, but not for \"$want\"" >&2
    echo "$out" >&2
    failed=1
  fi
}

case "$example" in
aws-ec2)
  expect_plan "the defaults" 8
  expect_plan "a checksum, arm64 and a Graviton type" 8 -var "package_sha256=$(printf 'a%.0s' $(seq 64))" -var architecture=arm64 -var instance_type=t4g.large
  expect_plan "no Session Manager" 5 -var enable_ssm=false
  expect_plan "a second CIDR block" 9 -var 'allowed_cidrs=["203.0.113.0/24","198.51.100.7/32"]'
  expect_plan "more settings" 8 -var 'extra_environment={SURFMONKEY_SESSIONS_MAX="32"}'
  expect_plan "your own key" 8 -var api_key=my-own-key

  expect_refusal "at least one valid CIDR block" "no CIDR block" -var 'allowed_cidrs=[]'
  expect_refusal "at least one valid CIDR block" "a CIDR block that is not one" -var 'allowed_cidrs=["everyone"]'
  expect_refusal "without a v prefix" "a v prefix" -var surfmonkey_version=v1.0.0
  expect_refusal "64 lowercase hexadecimal digits" "a bad checksum" -var package_sha256=xyz
  expect_refusal "amd64 or arm64" "an unknown architecture" -var architecture=x86
  expect_refusal "whole number of at least 1" "no slots" -var slots=0
  expect_refusal "starts with SURFMONKEY_" "a setting that is not Surfmonkey's" -var 'extra_environment={PATH="/"}'
  expect_refusal "no line break, double quote or backslash" "a value with a line break" -var 'extra_environment={SURFMONKEY_SESSIONS_MAX="a\nb"}'
  ;;
gcp-cloud-run)
  expect_plan "the defaults" 9
  expect_plan "an image of your own, without a version" 9 -var surfmonkey_version= -var image=us-docker.pkg.dev/ci/images/surfmonkey:custom
  expect_plan "the ghcr.io remote repository and a public service" 11 -var proxy_ghcr_in_artifact_registry=true -var allow_unauthenticated=true
  expect_plan "no API enablement" 6 -var enable_apis=false
  expect_plan "more settings and labels" 9 -var 'extra_environment={SURFMONKEY_SESSIONS_MAX="16"}' -var 'labels={team="qa"}'

  expect_refusal "without a v prefix" "a v prefix" -var surfmonkey_version=v1.0.0
  expect_refusal "Set surfmonkey_version" "neither a version nor an image" -var surfmonkey_version=
  expect_refusal "whole number of at least 1" "no slots" -var slots=0
  expect_refusal "min_instances cannot be more than max_instances" "a minimum above the maximum" -var min_instances=5 -var max_instances=2
  expect_refusal "min_instances is a whole number of at least 0" "a negative minimum" -var min_instances=-1
  expect_refusal "max_instances is a whole number of at least 1" "no instances at all" -var min_instances=0 -var max_instances=0
  expect_refusal "request_timeout_seconds is a whole number from 1 to 3600" "a request timeout above an hour" -var request_timeout_seconds=7200
  expect_refusal "starts with SURFMONKEY_" "a setting that is not Surfmonkey's" -var 'extra_environment={PATH="/"}'
  expect_refusal "are set by this example" "a second API key" -var 'extra_environment={SURFMONKEY_SECURITY_API_KEYS="x"}'
  expect_refusal "are set by this example" "another port" -var 'extra_environment={SURFMONKEY_SERVER_PORT="8080"}'
  ;;
esac

exit $failed
