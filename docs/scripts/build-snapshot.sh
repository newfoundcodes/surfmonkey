#!/usr/bin/env bash
# Builds the documentation of a release the way that release builds it: from the commit of its tag, with the `make docs` that the tag
# has, for the address that the version has on the site (/v1/).
#
#   build-snapshot.sh ID COMMIT OUT_DIR
#
# ID is the id of the version (v1, v2, …) and COMMIT the commit of the newest stable release of that major version; they are what
# `docsversions plan` writes (tools/docsversions). OUT_DIR is where the built site is put; it does not exist yet or is empty.
# docs.yml runs it for each planned version, from a checkout that has the whole history and the tags. The commit is checked out as a
# worktree in a folder of its own, which is removed when the script ends, so the checkout that it runs in is not touched.
#
# The build is given what the build of the root of the site is given: SITE_URL and DOCS_FEEDBACK_URL pass through, SITE_BASE (the base
# of the whole site: empty at the root of a domain) becomes the base of the version, DOCS_VERSION says which version it is, and the
# social cards and the handbook have to be made. It is not given the checks that the release gate ran on that commit when the release
# was made (the accessibility of every page, the Lighthouse budgets).
set -euo pipefail

if [ "$#" -ne 3 ]; then
  sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//' >&2
  exit 2
fi
id=$1
commit=$2
out=$3

die() {
  echo "build-snapshot: $*" >&2
  exit 1
}
[[ $id =~ ^v[0-9]+$ ]] || {
  echo "build-snapshot: $id is not the id of a version (v1, v2, …)" >&2
  exit 2
}
[[ $commit =~ ^[0-9a-f]{7,64}$ ]] || {
  echo "build-snapshot: $commit is not a commit" >&2
  exit 2
}
if [ -e "$out" ] && [ -n "$(ls -A "$out")" ]; then
  echo "build-snapshot: $out is not empty" >&2
  exit 2
fi

repo=$(git rev-parse --show-toplevel) || die "run it in a checkout of the repository"
git -C "$repo" cat-file -e "$commit^{commit}" 2>/dev/null ||
  die "the checkout has no commit $commit: it needs the whole history and the tags (fetch-depth: 0)"

work=$(mktemp -d)
cleanup() {
  git -C "$repo" worktree remove --force "$work/src" >/dev/null 2>&1 || true
  rm -rf "$work"
  git -C "$repo" worktree prune
}
trap cleanup EXIT

git -C "$repo" worktree add --detach --quiet "$work/src" "$commit"

base=${SITE_BASE:-}
export DOCS_VERSION=$id
export SITE_BASE="${base%/}/$id"
export DOCS_OG_REQUIRE=1
export DOCS_HANDBOOK_REQUIRE=1
unset DOCS_VERSIONS

echo "build-snapshot: $id at $commit, served under $SITE_BASE/"
make -C "$work/src" docs

built="$work/src/docs/dist"
[ -f "$built/index.html" ] || die "the build of $id left no site in docs/dist"
# A tag that does not know DOCS_VERSION and SITE_BASE builds a site for the root, whose links would leave the folder of the version.
grep -q "href=\"$SITE_BASE/" "$built/index.html" ||
  die "the build of $id is not for $SITE_BASE/: its pages do not link there (does the tag read DOCS_VERSION and SITE_BASE?)"

mkdir -p "$out"
cp -a "$built/." "$out/"
echo "build-snapshot: $id is in $out"
