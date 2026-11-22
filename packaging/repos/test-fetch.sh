#!/usr/bin/env bash
# Tests fetch-releases.sh with stand-ins for gh and cosign: a directory of
# fake releases, and a "signature" that is valid only for the SHA256SUMS it was
# made for and the workflow identity it was made by. What it shows is that the
# script asks the right questions and refuses on the wrong answers; that the
# real cosign answers them correctly is Sigstore's business.
#
#   packaging/repos/test-fetch.sh
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
fail() { echo "FAIL: $*" >&2; exit 1; }
ok() { echo "ok: $*"; }

stubs="$work/stubs"
releases="$work/releases"
mkdir -p "$stubs" "$releases"

# gh release list ... / gh release download TAG --dir D --pattern P ...
cat >"$stubs/gh" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
[ "$1 $2" = "release list" ] || [ "$1 $2" = "release download" ] || { echo "gh: unexpected $*" >&2; exit 2; }
if [ "$2" = list ]; then
  # tag<TAB>pre-release<TAB>draft; the flags are honoured.
  while IFS=$'\t' read -r tag pre draft; do
    [ "$pre" = no ] || [[ " $* " != *" --exclude-pre-releases "* ]] || continue
    [ "$draft" = no ] || [[ " $* " != *" --exclude-drafts "* ]] || continue
    echo "$tag"
  done <"$FAKE_RELEASES/list.tsv"
  exit 0
fi
tag="$3"; shift 3
dir=; patterns=()
while [ $# -gt 0 ]; do
  case "$1" in
    --repo) shift 2 ;;
    --dir) dir="$2"; shift 2 ;;
    --pattern) patterns+=("$2"); shift 2 ;;
    *) echo "gh: unexpected $1" >&2; exit 2 ;;
  esac
done
[ -d "$FAKE_RELEASES/$tag" ] || { echo "release not found" >&2; exit 1; }
n=0
for f in "$FAKE_RELEASES/$tag"/*; do
  for p in "${patterns[@]}"; do
    # shellcheck disable=SC2254
    case "$(basename "$f")" in $p) cp "$f" "$dir/"; n=$((n + 1)); break ;; esac
  done
done
[ $n -gt 0 ] || { echo "no assets match the file pattern" >&2; exit 1; }
EOF

# cosign verify-blob --bundle B --certificate-identity I --certificate-oidc-issuer S BLOB
# The bundle holds "identity digest"; it verifies a blob of that digest, for that identity.
cat >"$stubs/cosign" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
[ "$1" = verify-blob ] || { echo "cosign: unexpected $*" >&2; exit 2; }
shift
bundle= id= issuer= blob=
while [ $# -gt 0 ]; do
  case "$1" in
    --bundle) bundle="$2"; shift 2 ;;
    --certificate-identity) id="$2"; shift 2 ;;
    --certificate-oidc-issuer) issuer="$2"; shift 2 ;;
    *) blob="$1"; shift ;;
  esac
done
[ "$issuer" = https://token.actions.githubusercontent.com ] || { echo "wrong issuer $issuer" >&2; exit 1; }
read -r want_id want_digest <"$bundle"
[ "$id" = "$want_id" ] || { echo "certificate identity mismatch: $id" >&2; exit 1; }
[ "$(sha256sum <"$blob" | cut -d' ' -f1)" = "$want_digest" ] || { echo "signature does not match the blob" >&2; exit 1; }
EOF
chmod +x "$stubs/gh" "$stubs/cosign"

repo=example/surfmonkey
sha() { sha256sum <"$1" | cut -d' ' -f1; }

# release TAG [options]: a release with an amd64 and an arm64 package of each kind.
release() {
  local tag="$1" v="${1#v}" dir="$releases/$1"
  mkdir -p "$dir"
  for f in "surfmonkey_${v}-1_amd64.deb" "surfmonkey_${v}-1_arm64.deb" "surfmonkey-${v}-1.x86_64.rpm" "surfmonkey-${v}-1.aarch64.rpm"; do
    echo "package $f" >"$dir/$f"
  done
  echo "an archive" >"$dir/surfmonkey-${v}-linux-amd64.tar.gz"
  (cd "$dir" && sha256sum -- * >SHA256SUMS)
  echo "https://github.com/$repo/.github/workflows/release.yml@refs/tags/$tag $(sha "$dir/SHA256SUMS")" >"$dir/SHA256SUMS.sigstore.json"
}
for t in v1.0.0 v1.1.0 v1.2.0 v1.3.0 v1.5.0 v1.10.0 v2.0.0-rc.1; do release "$t"; done
# v1.5.0 has a stable version but was marked as a pre-release; v1.9.0 is a draft.
printf 'v1.3.0\tno\tno\nv1.10.0\tno\tno\nv1.5.0\tyes\tno\nv1.2.0\tno\tno\nv1.1.0\tno\tno\nv1.0.0\tno\tno\nv2.0.0-rc.1\tyes\tno\nv1.9.0\tno\tyes\n' >"$releases/list.tsv"

run() { FAKE_RELEASES="$releases" PATH="$stubs:$PATH" "$here/fetch-releases.sh" --repo "$repo" "$@"; }
versions() { sed -E 's#.*/(v[0-9.]+)/.*#\1#' "$1" | sort -uV | tr '\n' ' '; }

# 1. The newest stable releases, in version order (1.10.0 is newer than 1.3.0), not the pre-release or the draft.
out="$work/out1"
run --version 1.10.0 --keep 2 --out "$out" >/dev/null 2>&1 || fail "keep 2"
[ "$(versions "$out/debs.txt")" = "v1.3.0 v1.10.0 " ] || fail "kept $(versions "$out/debs.txt")"
[ "$(versions "$out/rpms.txt")" = "v1.3.0 v1.10.0 " ] || fail "kept $(versions "$out/rpms.txt")"
[ "$(wc -l <"$out/debs.txt")" = 4 ] && [ "$(wc -l <"$out/rpms.txt")" = 4 ] || fail "expected both architectures of two releases"
ok "the newest stable releases are kept, in version order, without pre-releases and drafts"

# 2. The release being published is included even when it is not among the newest.
out="$work/out2"
run --version 1.0.0 --keep 2 --out "$out" >/dev/null 2>&1 || fail "an old version"
[ "$(versions "$out/debs.txt")" = "v1.0.0 v1.3.0 v1.10.0 " ] || fail "kept $(versions "$out/debs.txt")"
ok "the version being published is always included"

# 3. The default keeps five.
out="$work/out3"
run --version 1.10.0 --out "$out" >/dev/null 2>&1 || fail "default keep"
[ "$(versions "$out/debs.txt")" = "v1.0.0 v1.1.0 v1.2.0 v1.3.0 v1.10.0 " ] || fail "kept $(versions "$out/debs.txt")"
ok "five releases are kept by default"

# Every file listed exists and is what was released.
while read -r f; do [ -f "$f" ] || fail "$f is listed but missing"; done <"$out/debs.txt"
cmp -s "$(head -n1 "$out/rpms.txt")" "$releases/$(basename "$(dirname "$(head -n1 "$out/rpms.txt")")")/$(basename "$(head -n1 "$out/rpms.txt")")" || fail "a downloaded package differs"

expect_failure() { # WHAT PATTERN ARGS...
  local what="$1" pattern="$2" log="$work/failure.log"
  shift 2
  if run "$@" >"$log" 2>&1; then fail "$what: was accepted"; fi
  grep -q -- "$pattern" "$log" || { cat "$log" >&2; fail "$what: refused, but not with '$pattern'"; }
  ok "$what: refused"
}

# 4. A release whose checksums were signed by something else, or changed after signing.
cp -r "$releases" "$work/pristine"
echo "tampered" >>"$releases/v1.3.0/SHA256SUMS"
expect_failure "SHA256SUMS changed after it was signed" 'v1.3.0: the signature of SHA256SUMS does not verify' --version 1.3.0 --keep 1 --out "$work/f1"
rm -rf "$releases" && cp -r "$work/pristine" "$releases"

echo "https://github.com/$repo/.github/workflows/release.yml@refs/tags/v1.2.0 $(sha "$releases/v1.3.0/SHA256SUMS")" >"$releases/v1.3.0/SHA256SUMS.sigstore.json"
expect_failure "a signature made for another tag's workflow run" 'certificate identity mismatch' --version 1.3.0 --keep 1 --out "$work/f2"
rm -rf "$releases" && cp -r "$work/pristine" "$releases"

echo "https://github.com/other/surfmonkey/.github/workflows/release.yml@refs/tags/v1.3.0 $(sha "$releases/v1.3.0/SHA256SUMS")" >"$releases/v1.3.0/SHA256SUMS.sigstore.json"
expect_failure "a signature made in another repository" 'certificate identity mismatch' --version 1.3.0 --keep 1 --out "$work/f3"
rm -rf "$releases" && cp -r "$work/pristine" "$releases"

# 5. A package that is not what was signed, and one that was not signed at all.
echo "evil" >"$releases/v1.3.0/surfmonkey_1.3.0-1_amd64.deb"
expect_failure "a package replaced after the release" 'surfmonkey_1.3.0-1_amd64.deb does not match' --version 1.3.0 --keep 1 --out "$work/f4"
rm -rf "$releases" && cp -r "$work/pristine" "$releases"

echo "extra" >"$releases/v1.3.0/surfmonkey-1.3.0-1.ppc64le.rpm"
expect_failure "a package that SHA256SUMS does not list" 'surfmonkey-1.3.0-1.ppc64le.rpm is not listed' --version 1.3.0 --keep 1 --out "$work/f5"
rm -rf "$releases" && cp -r "$work/pristine" "$releases"

# 6. Older releases that predate the signed packages are skipped; the one being published may not be.
rm "$releases/v1.1.0/SHA256SUMS.sigstore.json"
rm "$releases/v1.0.0"/*.rpm
out="$work/out6"
run --version 1.10.0 --keep 5 --out "$out" >"$work/skip.log" 2>&1 || { cat "$work/skip.log" >&2; fail "older releases without signed packages should be skipped"; }
[ "$(versions "$out/debs.txt")" = "v1.2.0 v1.3.0 v1.10.0 " ] || fail "kept $(versions "$out/debs.txt")"
grep -q 'skipping v1.1.0: it has no signed SHA256SUMS' "$work/skip.log" || fail "v1.1.0 was skipped without saying why"
grep -q 'skipping v1.0.0: it has no .deb or no .rpm' "$work/skip.log" || fail "v1.0.0 was skipped without saying why"
ok "older releases without signed packages are skipped, with a warning"
expect_failure "the release being published without a signed SHA256SUMS" 'v1.1.0 cannot be published: it has no signed SHA256SUMS' --version 1.1.0 --keep 1 --out "$work/f6"
expect_failure "a release that does not exist" 'v9.9.9 cannot be published' --version 9.9.9 --out "$work/f7"
rm -rf "$releases" && cp -r "$work/pristine" "$releases"

# 7. Bad arguments.
expect_failure "a pre-release" 'not a stable release' --version 2.0.0-rc.1 --out "$work/f8"
expect_failure "a version with a leading v" 'not a stable release' --version v1.3.0 --out "$work/f9"
expect_failure "--keep 0" 'not a positive number' --version 1.3.0 --keep 0 --out "$work/f10"
if FAKE_RELEASES="$releases" PATH="$stubs:$PATH" "$here/fetch-releases.sh" --version 1.3.0 --out "$work/f11" >/dev/null 2>&1; then fail "ran without --repo"; fi
ok "bad arguments are refused"

echo "all fetch checks passed"
