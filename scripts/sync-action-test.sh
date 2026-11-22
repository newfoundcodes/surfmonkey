#!/usr/bin/env bash
# Tests scripts/sync-action.sh against repositories on disk: the first publication into an
# empty repository, a second run that has nothing to do, a change that forgot to raise
# VERSION, the major tag following the newest release of its major version, and a dry run.
# Needs git and tar; nothing leaves the machine.
set -euo pipefail

here="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
src="$work/action"
remote="$work/remote.git"
mkdir "$src"
tar -C "$here/packaging/github-action" --exclude='__pycache__' --exclude='*.pyc' -cf - . | tar -C "$src" -xf -
git init -q --bare "$remote"
log="$work/sync.log"
failures=0

sync() { "$here/scripts/sync-action.sh" "$remote" --source "$src" --license "$here/LICENSE" "$@" >"$log" 2>&1; }
rev() { git -C "$remote" rev-parse -q --verify "$1^{commit}" 2>/dev/null || echo none; }
commits() { git -C "$remote" rev-list --count "$1" 2>/dev/null || echo 0; }
check() { # description, expected, actual
  if [ "$2" = "$3" ]; then echo "ok    $1"; else echo "FAIL  $1: expected '$2', got '$3'"; failures=$((failures + 1)); fi
}
check_log() { # description, pattern
  if grep -q -- "$2" "$log"; then echo "ok    $1"; else echo "FAIL  $1: '$2' is not in the output:"; sed 's/^/        /' "$log"; failures=$((failures + 1)); fi
}

# 1. The first publication.
sync
check "the first version is published to main" 1 "$(commits main)"
check "the commit says which version it is" "chore: release v1.0.0" "$(git -C "$remote" log -1 --format=%s main)"
check "the version tag is on it" "$(rev main)" "$(rev v1.0.0)"
check "the major tag is on it" "$(rev main)" "$(rev v1)"
check "the licence travels with it" "yes" "$(git -C "$remote" cat-file -e main:LICENSE 2>/dev/null && echo yes || echo no)"
expected="$({ (cd "$src" && find . -type f | sed 's|^\./||'); echo LICENSE; } | sort | tr '\n' ' ')"
actual="$(git -C "$remote" ls-tree -r --name-only main | sort | tr '\n' ' ')"
check "the repository holds the folder and the licence, nothing else" "$expected" "$actual"

# 2. Nothing changed.
sync
check_log "an unchanged folder is recognised" "already the one"
check "no commit is added" 1 "$(commits main)"

# 3. A change without a new version.
echo "A new paragraph." >>"$src/README.md"
if sync; then echo "FAIL  a change without a new version was published"; failures=$((failures + 1)); else echo "ok    a change without a new version is refused"; fi
check_log "the refusal says what to do" "v1.0.0 is already published"
check "nothing was pushed" 1 "$(commits main)"

# 4. A patch release moves v1 and leaves v1.0.0 alone.
first="$(rev v1.0.0)"
echo "1.0.1" >"$src/VERSION"
sync
check "the patch release is a second commit" 2 "$(commits main)"
check "v1.0.1 is on it" "$(rev main)" "$(rev v1.0.1)"
check "v1 moved to it" "$(rev main)" "$(rev v1)"
check "v1.0.0 did not move" "$first" "$(rev v1.0.0)"

# 5. A dry run changes nothing.
echo "1.1.0" >"$src/VERSION"
sync --dry-run
check_log "a dry run says what it would push" "Dry run, would push"
check "no tag was pushed" none "$(rev v1.1.0)"
check "main did not move" 2 "$(commits main)"

# 6. A minor release, then a new major version, which leaves v1 where it was.
sync
check "v1 follows the minor release" "$(rev main)" "$(rev v1)"
minor="$(rev main)"
echo "2.0.0" >"$src/VERSION"
sync
check "v2 is created" "$(rev main)" "$(rev v2)"
check "v1 stays on the last 1.x release" "$minor" "$(rev v1)"

# 7. A tag that went missing is put back without a new commit.
git -C "$remote" tag -d v2.0.0 >/dev/null
sync
check_log "an unchanged folder is recognised again" "already the one"
check "the missing tag is back" "$(rev main)" "$(rev v2.0.0)"
check "and no commit was added" 4 "$(commits main)"

# 8. A version that is not one.
echo "latest" >"$src/VERSION"
if sync; then echo "FAIL  a version that is not one was published"; failures=$((failures + 1)); else echo "ok    a version that is not one is refused"; fi

if [ "$failures" -gt 0 ]; then
  echo "$failures check(s) failed" >&2
  exit 1
fi
echo "sync-action works"
