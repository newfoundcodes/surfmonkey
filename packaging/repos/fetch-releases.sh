#!/usr/bin/env bash
# Downloads the packages of the newest stable releases and checks them against
# the signed SHA256SUMS of their release, before anything is signed with the
# key of the repositories.
#
#   fetch-releases.sh --repo OWNER/REPO --version X.Y.Z --out DIR [--keep 5]
#
# The releases are the --keep newest stable ones and --version. For each:
#   1. its .deb and .rpm files, SHA256SUMS and SHA256SUMS.sigstore.json are
#      downloaded (gh release download; GH_TOKEN authenticates it);
#   2. cosign verifies the Sigstore signature of SHA256SUMS: it has to have
#      been made by the release workflow of that very tag;
#   3. every package has to be listed in SHA256SUMS and hash to what it says.
# DIR/debs.txt and DIR/rpms.txt list the packages that passed, one path per
# line. A release made before packages were published, or before the checksums
# were signed, is skipped with a warning, but --version has to be complete. A
# signature or a hash that does not verify is always an error.
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=common.sh
. "$(dirname "${BASH_SOURCE[0]}")/common.sh"

repo=
version=
out=
keep=5
while [ $# -gt 0 ]; do
  case "$1" in
    --repo) repo="$2"; shift 2 ;;
    --version) version="$2"; shift 2 ;;
    --out) out="$2"; shift 2 ;;
    --keep) keep="$2"; shift 2 ;;
    -h | --help) sed -n '2,19p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) die "unknown argument $1" ;;
  esac
done
[ -n "$repo" ] && [ -n "$version" ] && [ -n "$out" ] || die "--repo, --version and --out are required"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "version '$version' is not a stable release, X.Y.Z (no leading v)"
[[ "$keep" =~ ^[1-9][0-9]*$ ]] || die "--keep '$keep' is not a positive number"
need gh cosign sha256sum awk sort

issuer=https://token.actions.githubusercontent.com
mkdir -p "$out"
rm -f "$out/debs.txt" "$out/rpms.txt"
: >"$out/debs.txt"
: >"$out/rpms.txt"

# Stable releases, newest first. The one being published is always among them,
# even when the list has not caught up with it, or is older than the others.
all="$(gh release list --repo "$repo" --exclude-drafts --exclude-pre-releases --limit 200 --json tagName --jq '.[].tagName')"
tags="$({ grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' <<<"$all" || true; } | sort -rV | awk -v n="$keep" 'NR <= n')"
if ! grep -qxF "v$version" <<<"$tags"; then
  tags="${tags:+$tags$'\n'}v$version"
fi

skip() { # TAG REASON: skips an older release, but not the one being published
  if [ "$1" = "v$version" ]; then die "$1 cannot be published: $2"; fi
  echo "::warning::skipping $1: $2" >&2
}

# The loop reads on descriptor 3, so that nothing it runs can swallow its input.
while read -r tag <&3; do
  [ -n "$tag" ] || continue
  dir="$out/$tag"
  rm -rf "$dir"
  mkdir -p "$dir"
  if ! gh release download "$tag" --repo "$repo" --dir "$dir" \
    --pattern '*.deb' --pattern '*.rpm' --pattern SHA256SUMS --pattern SHA256SUMS.sigstore.json 2>"$dir/.gh.err"; then
    skip "$tag" "its assets cannot be downloaded: $(tr '\n' ' ' <"$dir/.gh.err")"
    continue
  fi
  rm -f "$dir/.gh.err"
  debs=()
  rpms=()
  for f in "$dir"/*.deb; do [ ! -f "$f" ] || debs+=("$f"); done
  for f in "$dir"/*.rpm; do [ ! -f "$f" ] || rpms+=("$f"); done
  if [ ! -f "$dir/SHA256SUMS" ] || [ ! -f "$dir/SHA256SUMS.sigstore.json" ]; then
    skip "$tag" "it has no signed SHA256SUMS"
    continue
  fi
  if [ ${#debs[@]} -eq 0 ] || [ ${#rpms[@]} -eq 0 ]; then
    skip "$tag" "it has no .deb or no .rpm"
    continue
  fi

  cosign verify-blob --bundle "$dir/SHA256SUMS.sigstore.json" \
    --certificate-identity "https://github.com/$repo/.github/workflows/release.yml@refs/tags/$tag" \
    --certificate-oidc-issuer "$issuer" "$dir/SHA256SUMS" >/dev/null 2>"$dir/.cosign.err" ||
    die "$tag: the signature of SHA256SUMS does not verify ($(tr '\n' ' ' <"$dir/.cosign.err"))"
  rm -f "$dir/.cosign.err"

  for f in "${debs[@]}" "${rpms[@]}"; do
    name="$(basename "$f")"
    line="$(awk -v n="$name" '$2 == n || $2 == "*" n { print; found = 1 } END { exit !found }' "$dir/SHA256SUMS")" ||
      die "$tag: $name is not listed in the signed SHA256SUMS"
    (cd "$dir" && printf '%s\n' "$line" | sha256sum --check --status) ||
      die "$tag: $name does not match the signed SHA256SUMS"
  done
  printf '%s\n' "${debs[@]}" >>"$out/debs.txt"
  printf '%s\n' "${rpms[@]}" >>"$out/rpms.txt"
  echo "verified $tag: ${#debs[@]} .deb, ${#rpms[@]} .rpm"
done 3<<<"$tags"

# What is being published has to be among what was verified.
grep -qF "/v$version/" "$out/debs.txt" || die "v$version has no verified packages"
