#!/usr/bin/env bash
# Commits files into a git repository and pushes: how the Homebrew tap and the
# Scoop bucket are updated with the manifests of a release.
#
#   push.sh --repo URL --message TEXT --file SOURCE:PATH-IN-REPO [--file ...]
#           [--branch main] [--name NAME] [--email EMAIL]
#
# PUSH_TOKEN, when set, is the token used to authenticate over HTTPS (a GitHub
# token with write access to the repository); it is sent as a header and never
# put in a URL, a file or the output. Nothing is committed when the files are
# what the repository already has. The files are the only thing changed.
set -euo pipefail

repo=
message=
branch=main
name="github-actions[bot]"
email="41898282+github-actions[bot]@users.noreply.github.com"
files=()
while [ $# -gt 0 ]; do
  case "$1" in
    --repo) repo="$2"; shift 2 ;;
    --message) message="$2"; shift 2 ;;
    --branch) branch="$2"; shift 2 ;;
    --name) name="$2"; shift 2 ;;
    --email) email="$2"; shift 2 ;;
    --file) files+=("$2"); shift 2 ;;
    -h | --help) sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "error: unknown argument $1" >&2; exit 1 ;;
  esac
done
if [ -z "$repo" ] || [ -z "$message" ] || [ ${#files[@]} -eq 0 ]; then
  echo "error: --repo, --message and at least one --file are required" >&2
  exit 1
fi

auth=()
if [ -n "${PUSH_TOKEN:-}" ]; then
  header="$(printf 'x-access-token:%s' "$PUSH_TOKEN" | base64 -w0)"
  # Keep the header out of the log of GitHub Actions.
  [ -z "${GITHUB_ACTIONS:-}" ] || echo "::add-mask::$header"
  auth=(-c "http.extraheader=Authorization: Basic $header")
fi
git() { command git ${auth[@]+"${auth[@]}"} "$@"; }

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
if git clone --quiet --branch "$branch" "$repo" "$work/repo" 2>/dev/null; then
  :
else
  # An empty repository has no branch to clone yet.
  git init --quiet --initial-branch "$branch" "$work/repo"
  git -C "$work/repo" remote add origin "$repo"
fi

for pair in "${files[@]}"; do
  src="${pair%%:*}"
  dest="${pair#*:}"
  [ -f "$src" ] || { echo "error: $src is not a file" >&2; exit 1; }
  case "$dest" in
    "" | /* | *..*) echo "error: '$dest' is not a path inside the repository" >&2; exit 1 ;;
  esac
  mkdir -p "$work/repo/$(dirname "$dest")"
  cp "$src" "$work/repo/$dest"
  command git -C "$work/repo" add -- "$dest"
done

if command git -C "$work/repo" diff --cached --quiet; then
  echo "unchanged: $repo already has these files"
  exit 0
fi
command git -C "$work/repo" -c "user.name=$name" -c "user.email=$email" commit --quiet -m "$message"
git -c push.negotiate=false -C "$work/repo" push --quiet origin "HEAD:refs/heads/$branch"
echo "pushed to $repo ($branch): $message"
