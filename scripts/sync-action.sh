#!/usr/bin/env bash
# Publishes packaging/github-action as the root of the action's own repository,
# newfoundcodes/surfmonkey-action, so that workflows can say
#
#   uses: newfoundcodes/surfmonkey-action@v1
#
# Usage: scripts/sync-action.sh TARGET [--source DIR] [--license FILE] [--dry-run]
#
#   TARGET   the repository to publish to: a URL (with the credentials it needs in it)
#            or the path of a repository on disk
#   --source the action to publish (default packaging/github-action)
#   --license the licence to publish with it (default LICENSE of this repository)
#   --dry-run  do everything except pushing, and say what would be pushed
#
# The folder's VERSION (for example 1.2.0) is the version of the action, which is not
# the version of Surfmonkey: the action installs the newest Surfmonkey release unless a
# workflow asks for another. When the folder differs from what the target holds, VERSION
# has to be new: the script commits the folder, tags the commit v1.2.0 and moves the tag
# of the major version, v1, to it, which is the tag workflows use. A folder that is the
# same as the target's content only gets the tags it is missing. SYNC_USER_NAME and
# SYNC_USER_EMAIL name the author of the commit; SYNC_BRANCH the branch of an empty target.
set -euo pipefail

here="$(cd "$(dirname "$0")/.." && pwd)"
source_dir="$here/packaging/github-action"
license="$here/LICENSE"
target=""
dry_run=0
while [ "$#" -gt 0 ]; do
  case "$1" in
    --source) source_dir="$2"; shift 2 ;;
    --license) license="$2"; shift 2 ;;
    --dry-run) dry_run=1; shift ;;
    -h|--help) sed -n '2,24p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    -*) echo "unknown option $1" >&2; exit 2 ;;
    *) if [ -n "$target" ]; then echo "only one target" >&2; exit 2; fi; target="$1"; shift ;;
  esac
done
[ -n "$target" ] || { echo "usage: $0 TARGET [--source DIR] [--license FILE] [--dry-run]" >&2; exit 2; }
[ -f "$source_dir/action.yml" ] || { echo "$source_dir has no action.yml" >&2; exit 1; }
[ -f "$license" ] || { echo "$license does not exist" >&2; exit 1; }

version="$(tr -d '[:space:]' <"$source_dir/VERSION")"
if ! [[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "$source_dir/VERSION has to hold a version such as 1.2.0, not '$version'" >&2
  exit 1
fi
major="${version%%.*}"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
clone="$work/target"
git clone --quiet "$target" "$clone" 2>"$work/clone.log" || { cat "$work/clone.log" >&2; exit 1; }
git_in() { git -C "$clone" -c user.name="${SYNC_USER_NAME:-github-actions[bot]}" -c user.email="${SYNC_USER_EMAIL:-41898282+github-actions[bot]@users.noreply.github.com}" "$@"; }

if git_in rev-parse -q --verify HEAD >/dev/null; then
  branch="$(git_in symbolic-ref --short HEAD)"
else
  # An empty repository, or one whose HEAD names a branch that does not exist (a new
  # repository's default branch can be called differently than the one we publish to).
  branch="${SYNC_BRANCH:-main}"
  if git_in rev-parse -q --verify "refs/remotes/origin/$branch" >/dev/null; then
    git_in checkout -q -B "$branch" "origin/$branch"
  else
    git_in checkout -q -B "$branch"
  fi
fi

# The target holds exactly the folder, plus the licence.
find "$clone" -mindepth 1 -maxdepth 1 ! -name .git -exec rm -rf {} +
tar -C "$source_dir" --exclude='__pycache__' --exclude='*.pyc' -cf - . | tar -C "$clone" -xf -
cp "$license" "$clone/LICENSE"
git_in add -A

tag_exists() { git_in rev-parse -q --verify "refs/tags/$1" >/dev/null; }
changed=1
if git_in rev-parse -q --verify HEAD >/dev/null && git_in diff --cached --quiet; then changed=0; fi

if [ "$changed" = 1 ]; then
  if tag_exists "v$version"; then
    echo "The action differs from what $target holds, but v$version is already published." >&2
    echo "Raise packaging/github-action/VERSION (and say what changed in its README)." >&2
    exit 1
  fi
  git_in commit -q -m "chore: release v$version"
  echo "Committed v$version to $branch."
else
  echo "The action in $target is already the one in $source_dir."
fi

pushes=()
if ! tag_exists "v$version"; then
  git_in tag -a "v$version" -m "v$version"
  pushes+=("refs/tags/v$version")
fi
# v1 follows the newest 1.x.y, but never moves to an older version or to another major's commit.
newest="$(git_in tag --list "v$major.*" | sed 's/^v//' | sort -t. -k1,1n -k2,2n -k3,3n | tail -n 1)"
if [ "$newest" = "$version" ]; then
  git_in tag -f "v$major" "v$version^{commit}" >/dev/null
  pushes+=("+refs/tags/v$major")
else
  echo "v$major stays where it is: $newest is newer than $version."
fi

if [ "$changed" = 1 ]; then pushes+=("HEAD:refs/heads/$branch"); fi
if [ "${#pushes[@]}" -eq 0 ]; then
  echo "Nothing to push."
  exit 0
fi
if [ "$dry_run" = 1 ]; then
  echo "Dry run, would push: ${pushes[*]}"
  exit 0
fi
git_in push --quiet origin "${pushes[@]}"
echo "Pushed: ${pushes[*]}"
