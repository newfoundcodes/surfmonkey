#!/usr/bin/env bash
# Checks a published repository the way a user's machine does: with apt and
# dnf, from the URL, trusting only the key the repository publishes.
#
#   verify.sh --base-url URL --version X.Y.Z [--fingerprint FPR] [--require-dnf]
#
# --base-url is where the output of build-apt.sh and build-yum.sh is served.
# --fingerprint pins the key: the check fails when the repository publishes
# another one. The apt part needs apt-get; the dnf part needs dnf and is
# skipped without it, unless --require-dnf is given. Both download the
# packages of the version, so a signature or a checksum that does not match
# fails the check.
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=common.sh
. "$(dirname "${BASH_SOURCE[0]}")/common.sh"
# shellcheck source-path=SCRIPTDIR source=clients.sh
. "$(dirname "${BASH_SOURCE[0]}")/clients.sh"

base=
version=
fingerprint=
require_dnf=
while [ $# -gt 0 ]; do
  case "$1" in
    --base-url) base="${2%/}"; shift 2 ;;
    --version) version="$2"; shift 2 ;;
    --fingerprint) fingerprint="$(tr -d ' ' <<<"$2")"; shift 2 ;;
    --require-dnf) require_dnf=1; shift ;;
    -h | --help) sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) die "unknown argument $1" ;;
  esac
done
[ -n "$base" ] && [ -n "$version" ] || die "--base-url and --version are required"
need curl gpg apt-get apt-cache dpkg-deb
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
fetch() { curl -fsSL --retry 3 --retry-delay 2 -o "$2" "$1" || die "cannot download $1"; }

echo "== key"
fetch "$base/surfmonkey-archive-keyring.asc" "$work/key.asc"
fpr="$(gpg --show-keys --with-colons "$work/key.asc" | awk -F: '/^fpr:/ { print $10; exit }')"
[ -n "$fpr" ] || die "$base/surfmonkey-archive-keyring.asc is not a public key"
if [ -n "$fingerprint" ] && [ "${fpr^^}" != "${fingerprint^^}" ]; then
  die "the repository publishes the key $fpr, expected $fingerprint"
fi
echo "   $fpr"

echo "== apt"
fetch "$base/apt/surfmonkey.sources" "$work/surfmonkey.sources"
for arch in amd64 arm64; do
  c="$work/apt-$arch"
  apt_setup "$c" "$work/surfmonkey.sources" "$work/key.asc"
  apt_client "$c" "$arch" apt-get update >"$work/apt.log" 2>&1 || { cat "$work/apt.log" >&2; die "apt-get update ($arch)"; }
  if grep -E '^(W|E):' "$work/apt.log" >&2; then die "apt-get update ($arch) warned"; fi
  policy="$(apt_client "$c" "$arch" apt-cache policy surfmonkey)"
  grep -qF " $version-1 " <<<"$policy" || { echo "$policy" >&2; die "$arch: surfmonkey $version-1 is not offered"; }
  mkdir -p "$work/dl-$arch"
  (cd "$work/dl-$arch" && apt_client "$c" "$arch" apt-get download "surfmonkey=$version-1" >/dev/null 2>"$work/apt.log") || { cat "$work/apt.log" >&2; die "$arch: apt-get download"; }
  deb="$(echo "$work/dl-$arch/"*.deb)"
  got="$(dpkg-deb -f "$deb" Version)/$(dpkg-deb -f "$deb" Architecture)"
  [ "$got" = "$version-1/$arch" ] || die "$arch: downloaded a package of $got"
  echo "   $arch: surfmonkey $version-1 is offered, and downloaded with a verified checksum"
done

echo "== dnf"
if [ ${#dnf_bin[@]} -eq 0 ]; then
  [ -z "$require_dnf" ] || die "dnf is required and is not usable here"
  echo "   skipped: dnf is not usable here"
else
  fetch "$base/rpm/surfmonkey.repo" "$work/surfmonkey.repo"
  c="$work/dnf"
  dnf_setup "$c" "$work/surfmonkey.repo"
  dnf_client "$c" install "surfmonkey-$version" >"$work/dnf.log" 2>&1 || { cat "$work/dnf.log" >&2; die "dnf install surfmonkey-$version"; }
  [ -x "$c/root/usr/bin/surfmonkey" ] || die "dnf installed no surfmonkey"
  echo "   surfmonkey-$version: metadata and package signatures verified, and installed"
fi
echo "repository verified: $base"
