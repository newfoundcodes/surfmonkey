#!/usr/bin/env bash
# Uploads the repositories built by build-apt.sh and build-yum.sh to an
# S3-compatible bucket: Amazon S3, Cloudflare R2, Backblaze B2, Google Cloud
# Storage (interoperability mode), MinIO, and the like.
#
#   publish-s3.sh --dir DIR --bucket BUCKET [--prefix PREFIX] [--endpoint URL]
#                 [--prune] [--dry-run]
#
# DIR is the --out directory the builders were given. The bucket is served to
# users over HTTPS, at the --base-url the builders were given. Credentials are
# the usual AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY (AWS_DEFAULT_REGION
# too; Cloudflare R2 wants auto).
#
# The upload is ordered so that clients are never pointed at what is not there
# yet: packages and the files named by checksum first, the indexes next, and
# the signed entry points (InRelease, Release, Release.gpg, repomd.xml and its
# signature) last. --prune then deletes the packages and metadata that the new
# repository no longer lists; files that clients may still be reading by hash
# are kept.
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=common.sh
. "$(dirname "${BASH_SOURCE[0]}")/common.sh"

dir=
bucket=
prefix=
endpoint=
prune=
dry=()
while [ $# -gt 0 ]; do
  case "$1" in
    --dir) dir="${2%/}"; shift 2 ;;
    --bucket) bucket="$2"; shift 2 ;;
    --prefix) prefix="${2#/}"; prefix="${prefix%/}"; shift 2 ;;
    --endpoint) endpoint="$2"; shift 2 ;;
    --prune) prune=1; shift ;;
    --dry-run) dry=(--dryrun); shift ;;
    -h | --help) sed -n '2,20p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) die "unknown argument $1" ;;
  esac
done
[ -n "$dir" ] && [ -n "$bucket" ] || die "--dir and --bucket are required"
[ -s "$dir/surfmonkey-archive-keyring.asc" ] || die "$dir does not hold a repository (no surfmonkey-archive-keyring.asc)"
need aws
# Since early 2025 the AWS CLI adds a CRC checksum to every upload, which
# several S3-compatible services (Backblaze B2, older MinIO releases) reject.
# Ask for checksums only where S3 requires them, unless the caller chose.
export AWS_REQUEST_CHECKSUM_CALCULATION="${AWS_REQUEST_CHECKSUM_CALCULATION:-when_required}"
export AWS_RESPONSE_CHECKSUM_VALIDATION="${AWS_RESPONSE_CHECKSUM_VALIDATION:-when_required}"
dest="s3://$bucket${prefix:+/$prefix}"
s3() { aws ${endpoint:+--endpoint-url "$endpoint"} s3 "$@" ${dry[@]+"${dry[@]}"}; }

# Files whose names change with their content never change: clients and
# caches may keep them forever. Everything else is revalidated.
immutable='public, max-age=31536000, immutable'
revalidate='no-cache'

# The entry points: signed, and replaced in place.
entry_apt=()
for f in "$dir"/apt/dists/*/Release "$dir"/apt/dists/*/Release.gpg "$dir"/apt/dists/*/InRelease; do
  [ -f "$f" ] && entry_apt+=("${f#"$dir"/}")
done
entry_rpm=()
for f in "$dir"/rpm/repodata/repomd.xml.asc "$dir"/rpm/repodata/repomd.xml; do
  [ -f "$f" ] && entry_rpm+=("${f#"$dir"/}")
done
entries=("${entry_apt[@]}" "${entry_rpm[@]}")
[ ${#entries[@]} -gt 0 ] || die "$dir has no signed entry points (InRelease, repomd.xml)"
excludes=()
for e in "${entries[@]}"; do excludes+=(--exclude "$e"); done

echo "== packages and files named by checksum"
if [ -d "$dir/apt/pool" ]; then
  # A package of a given name never changes.
  s3 sync "$dir/apt/pool" "$dest/apt/pool" --size-only --cache-control "$immutable"
  s3 sync "$dir/apt/dists" "$dest/apt/dists" --exclude '*' --include '*/by-hash/*' --size-only --cache-control "$immutable"
fi
if [ -d "$dir/rpm/packages" ]; then
  # The signature differs from run to run: compare more than the size.
  s3 sync "$dir/rpm/packages" "$dest/rpm/packages" --cache-control "$immutable"
  s3 sync "$dir/rpm/repodata" "$dest/rpm/repodata" --size-only --cache-control "$immutable" --exclude 'repomd.xml*'
fi

echo "== indexes, keys and client configuration"
s3 sync "$dir" "$dest" --cache-control "$revalidate" \
  --exclude 'apt/pool/*' --exclude 'apt/dists/*/by-hash/*' --exclude 'rpm/packages/*' --exclude 'rpm/repodata/*' \
  "${excludes[@]}"

echo "== signed entry points"
for e in "${entries[@]}"; do
  s3 cp "$dir/$e" "$dest/$e" --cache-control "$revalidate"
done

if [ -n "$prune" ]; then
  echo "== removing what the repository no longer lists"
  [ ! -d "$dir/apt/pool" ] || s3 sync "$dir/apt/pool" "$dest/apt/pool" --delete --size-only
  if [ -d "$dir/rpm/packages" ]; then
    s3 sync "$dir/rpm/packages" "$dest/rpm/packages" --delete --size-only
    s3 sync "$dir/rpm/repodata" "$dest/rpm/repodata" --delete --size-only
  fi
fi
echo "published to $dest"
