#!/usr/bin/env bash
# Tests the repository builders end to end, with throwaway keys and the real
# clients: the repositories are built from small stand-in packages and served
# over HTTP on localhost, then apt, rpm and dnf are pointed at them to check that what
# the builders produce is what clients accept, and that they refuse what has
# been tampered with, signed with another key, or not signed.
#
#   packaging/repos/test.sh            # needs nfpm, dpkg-deb, apt-ftparchive, apt-get,
#                                      # rpmsign, rpmkeys, createrepo_c, gpg
#   REQUIRE_DNF=1 packaging/repos/test.sh   # fail instead of skipping without dnf
#   ONLY=apt packaging/repos/test.sh        # or yum, or publish
#   REQUIRE_S3=1 packaging/repos/test.sh    # fail instead of skipping the upload test
#                                           # (it needs aws and moto_server: pip install awscli 'moto[server]')
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source-path=SCRIPTDIR source=common.sh
. "$here/common.sh"
# shellcheck source-path=SCRIPTDIR source=clients.sh
. "$here/clients.sh"
need nfpm dpkg-deb apt-ftparchive apt-get apt-cache rpmsign rpmkeys createrepo_c gpg sha256sum python3 curl
only="${ONLY:-all}"

work="$(mktemp -d /tmp/repos-test.XXXXXX)"
http_pid=
moto_pid=
cleanup() {
  [ -z "$http_pid" ] || kill "$http_pid" 2>/dev/null || true
  [ -z "$moto_pid" ] || kill "$moto_pid" 2>/dev/null || true
  GNUPGHOME="$work/gnupg" gpgconf --kill all >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT
step() { printf '\n== %s\n' "$*"; }
pass() { printf '   ok: %s\n' "$*"; }
fail() { printf '   FAIL: %s\n' "$*" >&2; exit 1; }

# expect_failure DESCRIPTION PATTERN COMMAND...: the command must fail, and say why.
expect_failure() {
  local what="$1" pattern="$2" log="$work/expect.log"
  shift 2
  if "$@" >"$log" 2>&1; then
    cat "$log" >&2
    fail "$what: accepted"
  fi
  if [ -n "${VERBOSE:-}" ]; then sed 's/^/      | /' "$log"; fi
  if ! grep -Eqi "$pattern" "$log"; then
    cat "$log" >&2
    fail "$what: failed, but not with /$pattern/"
  fi
  pass "$what: refused ($(grep -Eim1 "$pattern" "$log" | sed "s#/tmp/repos-test[^ ]*#...#g" | cut -c1-100))"
}

# --- keys -------------------------------------------------------------------
export GNUPGHOME="$work/gnupg"
mkdir -m 700 "$GNUPGHOME"
genkey() { # name passphrase
  gpg --batch --quiet --pinentry-mode loopback --passphrase "$2" \
    --quick-generate-key "$1 <$1@example.invalid>" rsa3072 sign never >/dev/null 2>&1
  gpg --batch --list-secret-keys --with-colons "$1@example.invalid" | awk -F: '/^fpr:/ { print $10; exit }'
}
step "throwaway keys"
KEY_PLAIN="$(genkey plain '')"
KEY_PASS="$(genkey protected 'correct horse battery staple')"
KEY_OTHER="$(genkey other '')"
pass "generated three RSA 3072 keys"

# --- a web server for the repositories ---------------------------------------
step "serving $work on localhost"
port="$(python3 -I -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
python3 -I -m http.server "$port" --bind 127.0.0.1 --directory "$work" >"$work/http.log" 2>&1 &
http_pid=$!
for _ in $(seq 50); do
  curl -fs "http://127.0.0.1:$port/" >/dev/null 2>&1 && break
  sleep 0.1
done
curl -fs "http://127.0.0.1:$port/" >/dev/null || fail "the web server did not start"
base="http://127.0.0.1:$port"
pass "$base"

# --- stand-in packages ------------------------------------------------------
# Built with nfpm, which packs the real packages too, so the repositories carry
# the same kind of .deb and .rpm as a release.
step "stand-in packages"
pkgs="$work/pkgs"
mkdir -p "$pkgs"
# mkpkg VERSION ARCH PACKAGER DESTINATION-DIR
mkpkg() {
  printf '#!/bin/sh\necho surfmonkey %s\n' "$1" >"$work/surfmonkey"
  chmod 755 "$work/surfmonkey"
  cat >"$work/nfpm.yaml" <<NFPM
name: surfmonkey
arch: $2
platform: linux
version: $1
release: 1
maintainer: Test <test@example.invalid>
description: stand-in package for the repository tests
license: MIT
contents:
  - src: $work/surfmonkey
    dst: /usr/bin/surfmonkey
NFPM
  nfpm package --config "$work/nfpm.yaml" --packager "$3" --target "$4/" >/dev/null
}
for v in 1.0.0 1.1.0; do
  for arch in amd64 arm64; do
    mkpkg "$v" "$arch" deb "$pkgs"
    mkpkg "$v" "$arch" rpm "$pkgs"
  done
done
debs=("$pkgs"/*.deb)
rpms=("$pkgs"/*.rpm)
[ "${#debs[@]}" -eq 4 ] && [ "${#rpms[@]}" -eq 4 ] || fail "expected 4 .deb and 4 .rpm, found ${#debs[@]} and ${#rpms[@]}"
pass "built ${#debs[@]} .deb and ${#rpms[@]} .rpm: ${debs[*]##*/} ${rpms[*]##*/}"

# ============================================================================
# APT
# ============================================================================
test_apt() {
  local key="$1" label="$2" out="$work/repo-$2"
  step "APT repository, $label key"
  GPG_KEY_ID="$key" GPG_PASSPHRASE="${3:-}" "$here/build-apt.sh" --out "$out" --base-url "$base/repo-$2" "${debs[@]}" >/dev/null
  [ -s "$out/apt/dists/stable/InRelease" ] && [ -s "$out/apt/dists/stable/Release.gpg" ] || fail "InRelease or Release.gpg missing"
  grep -q "^URIs: $base/repo-$label/apt\$" "$out/apt/surfmonkey.sources" || fail "sources file has the wrong URI"
  pass "built and signed"

  local arch c
  for arch in amd64 arm64; do
    c="$work/apt-$label-$arch"
    apt_setup "$c" "$out/apt/surfmonkey.sources" "$out/surfmonkey-archive-keyring.asc"
    apt_client "$c" "$arch" apt-get update >"$work/apt.log" 2>&1 || { cat "$work/apt.log" >&2; fail "apt-get update ($arch)"; }
    if grep -E '^(W|E):' "$work/apt.log" >&2; then fail "apt-get update ($arch) warned"; fi
    policy="$(apt_client "$c" "$arch" apt-cache policy surfmonkey)"
    grep -q 'Candidate: 1.1.0-1' <<<"$policy" || fail "candidate is not 1.1.0-1 ($arch)"
    mkdir -p "$work/dl-$label-$arch"
    (cd "$work/dl-$label-$arch" && apt_client "$c" "$arch" apt-get download surfmonkey surfmonkey=1.0.0-1 >/dev/null 2>"$work/apt.log") || { cat "$work/apt.log" >&2; fail "apt-get download ($arch)"; }
    for v in 1.0.0 1.1.0; do
      f="surfmonkey_$v-1_$arch.deb"
      [ "$(sha256sum <"$work/dl-$label-$arch/$f" | cut -d' ' -f1)" = "$(sha256sum <"$pkgs/$f" | cut -d' ' -f1)" ] || fail "$f differs from the package that went in"
    done
    pass "$arch: update is clean, 1.1.0-1 is the candidate, both versions download intact"
  done
  grep -q "GET /repo-$label/apt/dists/stable/main/binary-amd64/by-hash/SHA512/" "$work/http.log" || fail "apt did not fetch the indexes by their hash"
  pass "apt fetched the indexes by hash (Acquire-By-Hash)"
}

test_apt_refusals() {
  local good="$work/repo-plain" arch=amd64 c bad
  step "APT refuses what it should"
  # A fresh copy of the repository for every kind of damage.
  damage() { # NAME COMMAND-IN-REPO...
    bad="$work/bad-$1"
    rm -rf "$bad"
    cp -a "$good" "$bad"
    sed -i "s#$base/repo-plain#$base/${bad##*/}#" "$bad/apt/surfmonkey.sources"
    shift
    (cd "$bad/apt" && "$@")
  }
  apt_update() { c="$work/apt-$1"; apt_setup "$c" "$bad/apt/surfmonkey.sources" "$bad/surfmonkey-archive-keyring.asc"; apt_client "$c" "$arch" apt-get update; }

  # Every variant of the index and its copies by hash, because apt takes whichever it prefers.
  # shellcheck disable=SC2016 # the inner shell expands $f
  damage packages-tampered sh -c 'for f in dists/stable/main/binary-amd64/Packages* dists/stable/main/binary-amd64/by-hash/*/*; do printf "x" >> "$f"; done'
  expect_failure "a modified Packages index" 'hash sum mismatch|size mismatch|unexpected size' apt_update packages-tampered

  damage unsigned rm dists/stable/InRelease dists/stable/Release.gpg
  expect_failure "an unsigned repository" 'not signed|no longer has a Release|Release.* is not' apt_update unsigned

  damage foreign-signature sh -c "gpg --batch --yes --pinentry-mode loopback --local-user '$KEY_OTHER' --clearsign --output dists/stable/InRelease dists/stable/Release && rm dists/stable/Release.gpg"
  expect_failure "a repository signed with another key" 'NO_PUBKEY|not signed|signatures couldn|BADSIG' apt_update foreign-signature

  damage release-tampered sh -c "sed -i 's/^Suite: stable/Suite: evil/' dists/stable/InRelease"
  expect_failure "a modified InRelease" 'BADSIG|not signed|signatures couldn|invalid' apt_update release-tampered

  # shellcheck disable=SC2016 # the inner shell expands $f
  damage deb-tampered sh -c 'for f in pool/main/s/surfmonkey/*_amd64.deb; do printf "x" >> "$f"; done'
  c="$work/apt-deb-tampered"
  apt_setup "$c" "$bad/apt/surfmonkey.sources" "$bad/surfmonkey-archive-keyring.asc"
  apt_client "$c" "$arch" apt-get update >/dev/null 2>&1 || fail "the index of a repository with a modified package should still verify"
  mkdir -p "$work/dl-bad" && cd "$work/dl-bad" || exit 1
  expect_failure "a modified .deb" 'hash sum mismatch|size mismatch|unexpected size|checksum' apt_client "$c" "$arch" apt-get download surfmonkey
  cd "$here"
}

# ============================================================================
# YUM / DNF
# ============================================================================
test_yum() {
  local key="$1" label="$2" out="$work/repo-$2"
  step "YUM repository, $label key"
  GPG_KEY_ID="$key" GPG_PASSPHRASE="${3:-}" "$here/build-yum.sh" --out "$out" --base-url "$base/repo-$2" "${rpms[@]}" >/dev/null
  [ -s "$out/rpm/repodata/repomd.xml.asc" ] || fail "repomd.xml.asc missing"
  # The packages the repository serves carry the signature; the ones that went in do not.
  local db="$work/rpmdb-$label"
  mkdir -p "$db"
  if rpmkeys --dbpath "$db" --checksig "$out"/rpm/packages/*.rpm >"$work/rpm.log" 2>&1; then
    fail "rpmkeys accepted signed packages without the key"
  fi
  grep -qi 'NOKEY\|key' "$work/rpm.log" || fail "rpmkeys did not report the missing key"
  rpmkeys --dbpath "$db" --import "$out/surfmonkey-archive-keyring.asc"
  rpmkeys --dbpath "$db" --checksig "$out"/rpm/packages/*.rpm >"$work/rpm.log" 2>&1 || { cat "$work/rpm.log" >&2; fail "rpmkeys --checksig"; }
  [ "$(grep -c 'signatures OK' "$work/rpm.log")" -eq "${#rpms[@]}" ] || { cat "$work/rpm.log" >&2; fail "not every package is signed"; }
  unsigned="$(rpmkeys --dbpath "$db" --checksig "${rpms[0]}" 2>&1 || true)"
  if grep -q 'signatures OK' <<<"$unsigned"; then fail "the input package should be unsigned"; fi
  pass "the packages are signed with the repository key, and the input files were left unsigned"

  if [ ${#dnf_bin[@]} -eq 0 ]; then
    [ -z "${REQUIRE_DNF:-}" ] || fail "dnf is required (REQUIRE_DNF is set) and is not usable here"
    echo "   SKIPPED: dnf is not usable here; the repository was checked with rpmkeys only"
    return
  fi
  local c
  c="$work/dnf-$label"
  dnf_setup "$c" "$out/rpm/surfmonkey.repo"
  dnf_client "$c" makecache >"$work/dnf.log" 2>&1 || { cat "$work/dnf.log" >&2; fail "dnf makecache"; }
  dnf_client "$c" repoquery --available surfmonkey 2>"$work/dnf.log" | sort >"$work/dnf.out" || { cat "$work/dnf.log" >&2; fail "dnf repoquery"; }
  for v in 1.0.0 1.1.0; do
    grep -q "surfmonkey-0:$v-1.x86_64" "$work/dnf.out" || { cat "$work/dnf.out" >&2; fail "dnf does not see $v"; }
  done
  dnf_client "$c" install surfmonkey >"$work/dnf.log" 2>&1 || { cat "$work/dnf.log" >&2; fail "dnf install"; }
  [ "$("$c/root/usr/bin/surfmonkey")" = "surfmonkey 1.1.0" ] || fail "the installed package is not 1.1.0"
  pass "dnf verified the metadata and the package signature, and installed 1.1.0"
}

test_yum_refusals() {
  local good="$work/repo-plain" bad c
  step "DNF refuses what it should"
  [ ${#dnf_bin[@]} -gt 0 ] || { echo "   SKIPPED: dnf is not usable here"; return; }
  damage() { # NAME COMMAND-IN-REPO...
    bad="$work/bad-yum-$1"
    rm -rf "$bad"
    cp -a "$good" "$bad"
    sed -i "s#$base/repo-plain#$base/${bad##*/}#" "$bad/rpm/surfmonkey.repo"
    shift
    (cd "$bad/rpm" && "$@")
  }
  try() { c="$work/dnf-$1"; dnf_setup "$c" "$bad/rpm/surfmonkey.repo"; shift; dnf_client "$c" "$@"; }
  local sign_metadata="gpg --batch --yes --pinentry-mode loopback --armor --detach-sign --output repodata/repomd.xml.asc"

  damage metadata-tampered sh -c 'printf " " >> repodata/repomd.xml'
  expect_failure "a modified repomd.xml" 'Bad GPG signature' try metadata-tampered makecache

  damage unsigned-metadata rm repodata/repomd.xml.asc
  expect_failure "unsigned metadata" 'GPG signature is not available' try unsigned-metadata makecache

  damage foreign-metadata sh -c "$sign_metadata --local-user '$KEY_OTHER' repodata/repomd.xml"
  expect_failure "metadata signed with another key" 'GPG signature verification error' try foreign-metadata makecache

  # The metadata is genuine, the package it lists is not: modified after the
  # metadata was made, or never signed.
  # shellcheck disable=SC2016 # the inner shell expands $f
  damage package-tampered sh -c 'for f in packages/*.x86_64.rpm; do printf "x" >> "$f"; done'
  expect_failure "a modified .rpm" 'checksum|mismatch|size|corrupt|not match|integrity|Cannot download' try package-tampered install surfmonkey

  mkdir -p "$work/unsigned"
  mkpkg 2.0.0 amd64 rpm "$work/unsigned"
  damage unsigned-package sh -c "cp '$work'/unsigned/*.rpm packages/ && createrepo_c --quiet --update --general-compress-type gz . && $sign_metadata --local-user '$KEY_PLAIN' repodata/repomd.xml"
  expect_failure "an unsigned .rpm in signed metadata" 'is not signed|GPG check FAILED' try unsigned-package install surfmonkey
}

test_verify() {
  step "verify.sh, the check the release workflow runs on the published repository"
  local fpr="$KEY_PLAIN"
  "$here/verify.sh" --base-url "$base/repo-plain" --version 1.1.0 --fingerprint "$fpr" ${REQUIRE_DNF:+--require-dnf} >"$work/verify.log" 2>&1 || { cat "$work/verify.log" >&2; fail "verify.sh on a good repository"; }
  pass "a good repository"
  expect_failure "a repository whose key is not the expected one" 'expected' "$here/verify.sh" --base-url "$base/repo-plain" --version 1.1.0 --fingerprint "$KEY_OTHER"
  expect_failure "a version that was never published" 'not offered' "$here/verify.sh" --base-url "$base/repo-plain" --version 9.9.9 --fingerprint "$fpr"
  expect_failure "a repository that is not there" 'cannot download' "$here/verify.sh" --base-url "$base/nowhere" --version 1.1.0
}

# Newer AWS CLIs add a CRC checksum to every upload unless told otherwise, and
# S3-compatible services such as Backblaze B2 and older MinIO reject it. The
# publisher asks for checksums only where S3 requires them, and leaves the
# choice to a caller that made one.
test_publish_environment() {
  step "publish-s3.sh, the environment it gives the AWS CLI"
  local stub="$work/stub" repo="$work/stub-repo" log="$work/stub.log"
  mkdir -p "$stub" "$repo/apt/dists/stable" "$repo/rpm/repodata"
  : >"$repo/apt/dists/stable/InRelease"
  : >"$repo/rpm/repodata/repomd.xml"
  echo key >"$repo/surfmonkey-archive-keyring.asc"
  cat >"$stub/aws" <<'EOF'
#!/bin/sh
echo "$AWS_REQUEST_CHECKSUM_CALCULATION $AWS_RESPONSE_CHECKSUM_VALIDATION" >>"$STUB_LOG"
EOF
  chmod +x "$stub/aws"
  : >"$log"
  env -u AWS_REQUEST_CHECKSUM_CALCULATION -u AWS_RESPONSE_CHECKSUM_VALIDATION \
    STUB_LOG="$log" PATH="$stub:$PATH" "$here/publish-s3.sh" --dir "$repo" --bucket b >/dev/null
  [ -s "$log" ] || fail "the stub aws was not called"
  [ "$(sort -u "$log")" = "when_required when_required" ] || fail "by default the AWS CLI should compute checksums only when required: $(sort -u "$log")"
  : >"$log"
  STUB_LOG="$log" PATH="$stub:$PATH" AWS_REQUEST_CHECKSUM_CALCULATION=when_supported AWS_RESPONSE_CHECKSUM_VALIDATION=when_supported \
    "$here/publish-s3.sh" --dir "$repo" --bucket b >/dev/null
  [ "$(sort -u "$log")" = "when_supported when_supported" ] || fail "a choice made by the caller was overridden: $(sort -u "$log")"
  pass "checksums only when required, unless the caller chose otherwise"
}

test_publish() {
  step "publish-s3.sh, to a mock S3 server"
  local moto="${MOTO_SERVER:-moto_server}"
  if ! command -v "$moto" >/dev/null 2>&1 || ! command -v aws >/dev/null 2>&1; then
    [ -z "${REQUIRE_S3:-}" ] || fail "aws and moto_server are required (REQUIRE_S3 is set)"
    echo "   SKIPPED: aws and moto_server are needed (pip install awscli 'moto[server]')"
    return
  fi
  export AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test AWS_DEFAULT_REGION=us-east-1
  local mport ep
  mport="$(python3 -I -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
  "$moto" -H 127.0.0.1 -p "$mport" >"$work/moto.log" 2>&1 &
  moto_pid=$!
  ep="http://127.0.0.1:$mport"
  for _ in $(seq 100); do
    curl -fs "$ep/moto-api/" >/dev/null 2>&1 && break
    sleep 0.1
  done
  s3api() { aws --endpoint-url "$ep" "$@"; }
  s3api s3 mb s3://repo >/dev/null
  # Readable by anyone, as a public bucket is.
  s3api s3api put-bucket-policy --bucket repo --policy '{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":"*","Action":"s3:GetObject","Resource":"arn:aws:s3:::repo/*"}]}'
  local url="$ep/repo/pub" out="$work/repo-s3"
  build() { # DEBS... -- RPMS...: both repositories, from the packages given
    local d=() r=() into=d
    for f in "$@"; do
      if [ "$f" = -- ]; then into=r; continue; fi
      if [ $into = d ]; then d+=("$f"); else r+=("$f"); fi
    done
    GPG_KEY_ID="$KEY_PLAIN" "$here/build-apt.sh" --out "$out" --base-url "$url" "${d[@]}" >/dev/null
    GPG_KEY_ID="$KEY_PLAIN" "$here/build-yum.sh" --out "$out" --base-url "$url" "${r[@]}" >/dev/null
  }
  puts() { awk -v from="$1" 'NR > from && $6 == "\"PUT" { print $7 }' "$work/moto.log"; }

  build "${debs[@]}" -- "${rpms[@]}"
  "$here/publish-s3.sh" --dir "$out" --bucket repo --prefix pub --endpoint "$ep" >"$work/publish.log" 2>&1 || { cat "$work/publish.log" >&2; fail "publish-s3.sh"; }
  pass "published"

  # The signed entry points go last, and not before.
  local order want
  order="$(puts 0 | sed 's#^/repo/pub/##' | grep -v '?' || true)"
  want="$(printf '%s\n' apt/dists/stable/Release apt/dists/stable/Release.gpg apt/dists/stable/InRelease rpm/repodata/repomd.xml.asc rpm/repodata/repomd.xml)"
  [ "$(tail -n 5 <<<"$order")" = "$want" ] || { echo "$order" | tail -n 8 >&2; fail "the entry points were not uploaded last, in order"; }
  [ "$(grep -cE '(InRelease|Release|Release.gpg|repomd.xml|repomd.xml.asc)$' <<<"$order")" -eq 5 ] || fail "an entry point was uploaded more than once"
  pass "the signed entry points were uploaded last"

  # Cache headers: what is named by its content is immutable, the rest is revalidated.
  cache() { s3api s3api head-object --bucket repo --key "pub/$1" --query CacheControl --output text; }
  local immutable='public, max-age=31536000, immutable' revalidate=no-cache key
  for key in apt/pool/main/s/surfmonkey/surfmonkey_1.1.0-1_amd64.deb rpm/packages/surfmonkey-1.1.0-1.x86_64.rpm; do
    [ "$(cache "$key")" = "$immutable" ] || fail "$key: Cache-Control is '$(cache "$key")'"
  done
  key="$(cd "$out" && find rpm/repodata -name '*primary.xml*' | head -n 1)"
  [ "$(cache "$key")" = "$immutable" ] || fail "$key: Cache-Control is '$(cache "$key")'"
  key="$(cd "$out" && find apt/dists -path '*by-hash/SHA512/*' | head -n 1)"
  [ "$(cache "$key")" = "$immutable" ] || fail "$key: Cache-Control is '$(cache "$key")'"
  for key in apt/dists/stable/InRelease apt/dists/stable/main/binary-amd64/Packages.xz rpm/repodata/repomd.xml surfmonkey-archive-keyring.asc apt/surfmonkey.sources rpm/surfmonkey.repo; do
    [ "$(cache "$key")" = "$revalidate" ] || fail "$key: Cache-Control is '$(cache "$key")'"
  done
  pass "Cache-Control: immutable for packages and files named by checksum, no-cache for the rest"

  # What users run, against what was uploaded.
  "$here/verify.sh" --base-url "$url" --version 1.1.0 --fingerprint "$KEY_PLAIN" ${REQUIRE_DNF:+--require-dnf} >"$work/verify.log" 2>&1 || { cat "$work/verify.log" >&2; fail "verify.sh against the bucket"; }
  pass "apt and dnf install 1.1.0 from the bucket"

  # A second upload of the same repository uploads no package again.
  local before uploaded listing
  before="$(wc -l <"$work/moto.log")"
  "$here/publish-s3.sh" --dir "$out" --bucket repo --prefix pub --endpoint "$ep" >/dev/null 2>&1 || fail "publishing again"
  uploaded="$(puts "$before")"
  if grep -q '\.deb$' <<<"$uploaded"; then fail "a .deb was uploaded again"; fi
  pass "a package that is already there is not uploaded again"

  # Dropping versions from the repository removes them from the bucket only with --prune.
  local newest_debs=() newest_rpms=()
  for f in "${debs[@]}"; do [[ "$f" == *1.1.0* ]] && newest_debs+=("$f"); done
  for f in "${rpms[@]}"; do [[ "$f" == *1.1.0* ]] && newest_rpms+=("$f"); done
  build "${newest_debs[@]}" -- "${newest_rpms[@]}"
  "$here/publish-s3.sh" --dir "$out" --bucket repo --prefix pub --endpoint "$ep" >/dev/null 2>&1 || fail "publishing 1.1.0 only"
  listing="$(s3api s3 ls --recursive s3://repo/pub/)"
  grep -q 'surfmonkey_1.0.0-1_amd64.deb' <<<"$listing" || fail "1.0.0 was removed without --prune"
  "$here/publish-s3.sh" --dir "$out" --bucket repo --prefix pub --endpoint "$ep" --prune >/dev/null 2>&1 || fail "publishing with --prune"
  listing="$(s3api s3 ls --recursive s3://repo/pub/)"
  if grep -q '1\.0\.0-1' <<<"$listing"; then fail "1.0.0 was not removed by --prune"; fi
  grep -q 'by-hash' <<<"$listing" || fail "--prune removed the files named by checksum"
  pass "versions that were dropped stay until --prune, which keeps the files named by checksum"
  "$here/verify.sh" --base-url "$url" --version 1.1.0 --fingerprint "$KEY_PLAIN" ${REQUIRE_DNF:+--require-dnf} >"$work/verify.log" 2>&1 || { cat "$work/verify.log" >&2; fail "verify.sh after pruning"; }
  expect_failure "a version that was pruned" 'not offered' "$here/verify.sh" --base-url "$url" --version 1.0.0

  # --dry-run changes nothing.
  "$here/publish-s3.sh" --dir "$out" --bucket repo --prefix dry --endpoint "$ep" --dry-run >/dev/null 2>&1 || fail "--dry-run"
  [ -z "$(s3api s3 ls s3://repo/dry/ 2>/dev/null)" ] || fail "--dry-run uploaded something"
  pass "--dry-run uploads nothing"
}

# --- run --------------------------------------------------------------------
if [ "$only" = all ] || [ "$only" = apt ]; then
  test_apt "$KEY_PLAIN" plain
  test_apt "$KEY_PASS" protected 'correct horse battery staple'
  test_apt_refusals
fi
if [ "$only" = all ] || [ "$only" = yum ]; then
  test_yum "$KEY_PLAIN" plain
  test_yum "$KEY_PASS" protected 'correct horse battery staple'
  test_yum_refusals
fi
if [ "$only" = all ]; then
  test_verify
fi
if [ "$only" = all ] || [ "$only" = publish ]; then
  test_publish_environment
  test_publish
fi
step "done"
echo "all repository checks passed"
