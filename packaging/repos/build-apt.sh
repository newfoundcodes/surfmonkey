#!/usr/bin/env bash
# Builds a signed APT repository from .deb files.
#
#   build-apt.sh --out DIR [--key KEYID] [--base-url URL] [--suite stable]
#                [--component main] DEB...
#
# DIR/apt holds the repository (dists/, pool/): serve DIR over HTTPS, with the
# files of dists/<suite>/ that are signed (InRelease, Release, Release.gpg)
# uploaded last. The public key is written to DIR/surfmonkey-archive-keyring.asc
# (and .gpg). --base-url is where DIR is served; with it a ready-to-install
# apt/surfmonkey.sources is written. The key defaults to $GPG_KEY_ID, its
# passphrase to $GPG_PASSPHRASE. The repository is rebuilt from scratch from
# the .deb files it is given, so pass every version that should stay installable.
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=common.sh
. "$(dirname "${BASH_SOURCE[0]}")/common.sh"

out=
key="${GPG_KEY_ID:-}"
base_url=
suite=stable
component=main
while [ $# -gt 0 ]; do
  case "$1" in
    --out) out="$2"; shift 2 ;;
    --key) key="$2"; shift 2 ;;
    --base-url) base_url="${2%/}"; shift 2 ;;
    --suite) suite="$2"; shift 2 ;;
    --component) component="$2"; shift 2 ;;
    -h | --help) sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    --) shift; break ;;
    -*) die "unknown option $1" ;;
    *) break ;;
  esac
done
[ -n "$out" ] || die "--out is required"
[ $# -gt 0 ] || die "no .deb files given"
need apt-ftparchive dpkg-deb gpg gzip xz sha256sum sha512sum
prepare_signing "$key"

root="$out/apt"
rm -rf "$root"
mkdir -p "$root"
declare -A arches=()
for deb in "$@"; do
  [ -f "$deb" ] || die "$deb does not exist"
  pkg="$(dpkg-deb -f "$deb" Package)"
  arch="$(dpkg-deb -f "$deb" Architecture)"
  [ -n "$pkg" ] && [ -n "$arch" ] || die "$deb is not a Debian package"
  # The pool layout of Debian: pool/<component>/<first letter or lib+letter>/<package>/.
  prefix="${pkg:0:1}"
  case "$pkg" in lib?*) prefix="${pkg:0:4}" ;; esac
  mkdir -p "$root/pool/$component/$prefix/$pkg"
  cp "$deb" "$root/pool/$component/$prefix/$pkg/"
  [ "$arch" = all ] || arches["$arch"]=1
done
[ ${#arches[@]} -gt 0 ] || die "no architecture-specific package among the arguments"

cd "$root"
dist="dists/$suite"
for arch in "${!arches[@]}"; do
  d="$dist/$component/binary-$arch"
  mkdir -p "$d"
  apt-ftparchive --arch "$arch" packages "pool/$component" >"$d/Packages"
  gzip -9nk "$d/Packages"
  xz -9k "$d/Packages"
  # Also under their checksums (Acquire-By-Hash): while a new repository is being
  # uploaded, a client that has fetched the old Release still finds the indexes
  # it lists. apt asks for the strongest checksum the Release has, SHA512.
  mkdir -p "$d/by-hash/SHA256" "$d/by-hash/SHA512"
  for f in "$d"/Packages*; do
    sum="$(sha256sum "$f")"
    cp "$f" "$d/by-hash/SHA256/${sum%% *}"
    sum="$(sha512sum "$f")"
    cp "$f" "$d/by-hash/SHA512/${sum%% *}"
  done
done
archs="$(printf '%s\n' "${!arches[@]}" | sort | tr '\n' ' ')"
apt-ftparchive \
  -o "APT::FTPArchive::Release::Origin=Surfmonkey" \
  -o "APT::FTPArchive::Release::Label=Surfmonkey" \
  -o "APT::FTPArchive::Release::Suite=$suite" \
  -o "APT::FTPArchive::Release::Codename=$suite" \
  -o "APT::FTPArchive::Release::Architectures=${archs% }" \
  -o "APT::FTPArchive::Release::Components=$component" \
  -o "APT::FTPArchive::Release::Description=Surfmonkey - headless Chromium as an HTTP API" \
  -o "APT::FTPArchive::Release::Acquire-By-Hash=yes" \
  release "$dist" >"$dist/Release.new"
mv "$dist/Release.new" "$dist/Release"
# InRelease (clear-signed, what apt reads first) and Release.gpg (detached, for
# older clients).
"${GPG[@]}" --clearsign --output "$dist/InRelease" "$dist/Release"
"${GPG[@]}" --armor --detach-sign --output "$dist/Release.gpg" "$dist/Release"
cd - >/dev/null

export_public_key "$out"
if [ -n "$base_url" ]; then
  cat >"$root/surfmonkey.sources" <<SOURCES
Types: deb
URIs: $base_url/apt
Suites: $suite
Components: $component
Signed-By: /etc/apt/keyrings/surfmonkey.asc
SOURCES
fi
echo "APT repository: $root ($suite/$component: ${archs% }; $# package files)"
