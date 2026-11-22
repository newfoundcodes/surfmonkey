#!/usr/bin/env bash
# Tests push.sh against local bare repositories.
#
#   packaging/manifests/test-push.sh
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
fail() { echo "FAIL: $*" >&2; exit 1; }
ok() { echo "ok: $*"; }
push() { "$here/push.sh" --repo "file://$work/bare.git" "$@"; }
head_of() { git -C "$work/check" -c "safe.directory=*" "$@"; }
fetch() { rm -rf "$work/check" && git clone --quiet "file://$work/bare.git" "$work/check"; }

git init --quiet --bare --initial-branch=main "$work/bare.git"
printf 'class Surfmonkey < Formula\n  version "1.0.0"\nend\n' >"$work/formula-1.0.0.rb"
sed 's/1.0.0/1.1.0/' "$work/formula-1.0.0.rb" >"$work/formula-1.1.0.rb"

# An empty repository: the first push creates the branch.
out="$(push --message "surfmonkey 1.0.0" --file "$work/formula-1.0.0.rb:Formula/surfmonkey.rb")"
grep -q '^pushed' <<<"$out" || fail "first push: $out"
fetch
[ "$(cat "$work/check/Formula/surfmonkey.rb")" = "$(cat "$work/formula-1.0.0.rb")" ] || fail "the file in the repository differs"
[ "$(head_of log --format=%s)" = "surfmonkey 1.0.0" ] || fail "commit message"
[ "$(head_of log -1 --format='%an <%ae>')" = "github-actions[bot] <41898282+github-actions[bot]@users.noreply.github.com>" ] || fail "default author"
ok "the first push creates the branch with the file, the message and the bot as author"

# The same files again: nothing to commit.
out="$(push --message "surfmonkey 1.0.0 again" --file "$work/formula-1.0.0.rb:Formula/surfmonkey.rb")"
grep -q '^unchanged' <<<"$out" || fail "second push: $out"
fetch
[ "$(head_of rev-list --count HEAD)" = 1 ] || fail "an empty commit was made"
ok "unchanged files make no commit"

# A new version, another author, and a file that was in the repository stays.
printf '# tap\n' >"$work/README.md"
push --message "add the readme" --file "$work/README.md:README.md" >/dev/null
out="$(push --message "surfmonkey 1.1.0" --name "Release Bot" --email "bot@example.invalid" --file "$work/formula-1.1.0.rb:Formula/surfmonkey.rb")"
grep -q '^pushed' <<<"$out" || fail "update: $out"
fetch
[ "$(head_of rev-list --count HEAD)" = 3 ] || fail "expected 3 commits"
[ "$(head_of log -1 --format='%an <%ae>')" = "Release Bot <bot@example.invalid>" ] || fail "author"
grep -q 'version "1.1.0"' "$work/check/Formula/surfmonkey.rb" || fail "the formula was not updated"
[ -f "$work/check/README.md" ] || fail "an existing file was removed"
ok "an update is one commit by the author given, and leaves the other files alone"

# Several files, in subdirectories, in one commit.
printf '{}\n' >"$work/surfmonkey.json"
push --message "two files" --file "$work/surfmonkey.json:bucket/surfmonkey.json" --file "$work/README.md:docs/README.md" >/dev/null
fetch
[ -f "$work/check/bucket/surfmonkey.json" ] && [ -f "$work/check/docs/README.md" ] || fail "files missing"
[ "$(head_of rev-list --count HEAD)" = 4 ] || fail "two files should be one commit"
ok "several files make one commit"

# Paths that leave the repository, and files that do not exist.
for dest in "../outside" "/etc/passwd" "a/../../b"; do
  if err="$(push --message "x" --file "$work/README.md:$dest" 2>&1 >/dev/null)"; then fail "'$dest' was accepted"; fi
  grep -q 'is not a path inside the repository' <<<"$err" || fail "'$dest' was refused, but not by the path check: $err"
done
if push --message "x" --file "$work/missing:README.md" >/dev/null 2>&1; then fail "a missing file was accepted"; fi
if "$here/push.sh" --repo "file://$work/bare.git" --message x >/dev/null 2>&1; then fail "no --file was accepted"; fi
ok "paths outside the repository, missing files and missing arguments are refused"

# The token is masked in the log of GitHub Actions and never printed.
out="$(GITHUB_ACTIONS=true PUSH_TOKEN=s3cret-token push --message "masked" --file "$work/formula-1.0.0.rb:Formula/other.rb" 2>&1)"
expected="$(printf 'x-access-token:%s' s3cret-token | base64 -w0)"
grep -q "^::add-mask::$expected\$" <<<"$out" || fail "the header was not masked: $out"
if grep -q 's3cret-token' <<<"$out"; then fail "the token was printed"; fi
ok "the token is masked and not printed"

echo "all push checks passed"
