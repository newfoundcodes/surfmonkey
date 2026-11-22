#!/usr/bin/env bash
# Builds a signed YUM/DNF repository from .rpm files.
#
#   build-yum.sh --out DIR [--key KEYID] [--base-url URL] RPM...
#
# DIR/rpm holds the repository (packages/ and repodata/): serve DIR over HTTPS,
# with repodata/repomd.xml and repomd.xml.asc uploaded last. The packages are
# signed (copies; the files given are not touched), and so is the metadata, so
# clients can verify both (gpgcheck=1, repo_gpgcheck=1). The public key is
# written to DIR/surfmonkey-archive-keyring.asc, and as rpm/RPM-GPG-KEY-surfmonkey.
# --base-url is where DIR is served; with it a ready-to-install
# rpm/surfmonkey.repo is written. The key defaults to $GPG_KEY_ID, its passphrase
# to $GPG_PASSPHRASE. The repository is rebuilt from scratch from the .rpm files
# it is given, so pass every version that should stay installable.
set -euo pipefail
# shellcheck source-path=SCRIPTDIR source=common.sh
. "$(dirname "${BASH_SOURCE[0]}")/common.sh"

out=
key="${GPG_KEY_ID:-}"
base_url=
while [ $# -gt 0 ]; do
  case "$1" in
    --out) out="$2"; shift 2 ;;
    --key) key="$2"; shift 2 ;;
    --base-url) base_url="${2%/}"; shift 2 ;;
    -h | --help) sed -n '2,16p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    --) shift; break ;;
    -*) die "unknown option $1" ;;
    *) break ;;
  esac
done
[ -n "$out" ] || die "--out is required"
[ $# -gt 0 ] || die "no .rpm files given"
need rpmsign createrepo_c gpg
prepare_signing "$key"

root="$out/rpm"
rm -rf "$root"
mkdir -p "$root/packages"
for rpm in "$@"; do
  [ -f "$rpm" ] || die "$rpm does not exist"
  cp "$rpm" "$root/packages/"
done

# Sign the copies. SHA-256 digests are what RHEL 9 and later accept.
defs=(--define "_gpg_name $KEY" --define "_gpg_digest_algo sha256")
if [ -n "$PASSFILE" ]; then
  defs+=(--define "_gpg_sign_cmd_extra_args --batch --pinentry-mode loopback --passphrase-file $PASSFILE")
else
  defs+=(--define "_gpg_sign_cmd_extra_args --batch")
fi
# rpmsign warns that there is no terminal to ask for a passphrase on; there
# is none to ask.
rpmsign "${defs[@]}" --addsign "$root"/packages/*.rpm 2>&1 | { grep -v 'Could not set GPG_TTY' || true; }

createrepo_c --quiet --general-compress-type gz "$root"
"${GPG[@]}" --armor --detach-sign --output "$root/repodata/repomd.xml.asc" "$root/repodata/repomd.xml"

export_public_key "$out"
cp "$out/surfmonkey-archive-keyring.asc" "$root/RPM-GPG-KEY-surfmonkey"
if [ -n "$base_url" ]; then
  cat >"$root/surfmonkey.repo" <<REPO
[surfmonkey]
name=Surfmonkey
baseurl=$base_url/rpm/
enabled=1
gpgcheck=1
repo_gpgcheck=1
gpgkey=$base_url/rpm/RPM-GPG-KEY-surfmonkey
REPO
fi
echo "YUM repository: $root ($# package files)"
