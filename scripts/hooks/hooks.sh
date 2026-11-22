#!/usr/bin/env bash
# The checks that run before a commit and before a push, so that what CI would reject is found
# on the contributor's machine first. There is one implementation and two ways in: the files
# pre-commit, commit-msg and pre-push next to this one are git hooks (git config core.hooksPath
# scripts/hooks), and .pre-commit-config.yaml runs the same code under the pre-commit framework.
# scripts/hooks/install.sh picks one of the two; `make setup` calls it.
#
#   hooks.sh pre-commit              what is staged: gofmt, go vet, golangci-lint, shellcheck,
#                                    actionlint and markdownlint, and whitespace errors and
#                                    leftover conflict markers
#   hooks.sh commit-msg FILE         the message in FILE: one line in Conventional Commits form
#   hooks.sh pre-push                the subjects of the commits about to be pushed and, when they
#                                    change Go code or the generated documents, make lint and the
#                                    freshness checks of the generated files
#
# A tool that is not installed is skipped with a note, never failed on: `make setup` installs
# golangci-lint, and the note names how to get the others. `git commit --no-verify` and
# `git push --no-verify` skip the hooks. SURFMONKEY_PREPUSH_TARGETS names the make targets that
# the pre-push hook runs (empty: none).
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

# The checks of .github/workflows/commitlint.yml, and the rules of CONTRIBUTING.md that go with them.
subject_pattern='^(feat|fix|docs|style|refactor|perf|test|build|ci|chore|revert|lint)(\([a-z0-9/_-]+\))?!?: [a-z].+'
default_targets="lint cli-docs-check schema-check openapi-check"

say() { printf '%s\n' "$*" >&2; }
have() { command -v "$1" >/dev/null 2>&1; }
# quietly runs a command and shows what it printed only when it fails: a linter that reports
# "0 issues." has nothing to tell the person who commits.
quietly() {
  local output
  if output=$("$@" 2>&1); then return 0; fi
  printf '%s\n' "$output" >&2
  return 1
}
skipped=()
skip() { skipped+=("$1 is not installed, so $2 was not checked ($3)"); }

# subject_problem prints what is wrong with a commit subject and fails, or succeeds quietly.
subject_problem() {
  local subject=$1
  if ! printf '%s\n' "$subject" | grep -Eq "$subject_pattern"; then
    echo "does not follow Conventional Commits, type: summary in lower case, with the type one of feat, fix, docs, style, refactor, perf, test, build, ci, chore, revert, lint"
    return 1
  fi
  if [ "${#subject}" -gt 100 ]; then
    echo "is ${#subject} characters long, 100 at most"
    return 1
  fi
  case "$subject" in
    *.)
      echo "ends with a period"
      return 1
      ;;
  esac
  return 0
}

# ---------------------------------------------------------------------------------------------
# commit-msg

commit_msg() {
  local file=${1:-}
  if [ -z "$file" ] || [ ! -f "$file" ]; then
    say "commit-msg: the file with the message is missing"
    return 2
  fi
  local line subject="" extra=""
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in '#'*) continue ;; esac # the comments of the editor's template
    if [ -z "${line//[[:space:]]/}" ]; then continue; fi
    if [ -z "$subject" ]; then
      subject=$line
    else
      extra=$line
      break
    fi
  done <"$file"

  case "$subject" in
    # Made by git, and by --autosquash: the push hook refuses what is still a fixup.
    "Merge "* | "fixup! "* | "squash! "* | "amend! "*) return 0 ;;
  esac
  if [ -z "$subject" ]; then
    say "commit-msg: the message is empty"
    return 1
  fi
  local why
  if ! why=$(subject_problem "$subject"); then
    say "commit-msg: the subject \"$subject\" $why."
    say "            Examples: feat: add tap input endpoint, fix: honour timeout when waiting, docs: describe interception rules (CONTRIBUTING.md)."
    return 1
  fi
  if [ -n "$extra" ]; then
    say "commit-msg: a commit message is one line (CONTRIBUTING.md); \"$extra\" and what follows belong in the pull request."
    return 1
  fi
}

# ---------------------------------------------------------------------------------------------
# pre-commit

pre_commit() {
  local staged=() f
  while IFS= read -r -d '' f; do staged+=("$f"); done < <(git diff --cached -z --name-only --diff-filter=ACMR)
  [ "${#staged[@]}" -gt 0 ] || return 0

  local gofiles=() shfiles=() mdfiles=() workflows=()
  for f in "${staged[@]}"; do
    case "$f" in
      */node_modules/* | node_modules/*) ;;
      *.go) gofiles+=("$f") ;;
      *.sh | scripts/hooks/pre-commit | scripts/hooks/commit-msg | scripts/hooks/pre-push) shfiles+=("$f") ;;
      *.md) mdfiles+=("$f") ;;
      .github/workflows/*.yml | .github/workflows/*.yaml) workflows+=("$f") ;;
    esac
  done

  local failed=0

  # Leftover conflict markers and the whitespace that git itself calls an error. Trailing spaces
  # are allowed: a Markdown line break is two of them, and gofmt and the editor config deal with
  # the rest.
  local problems
  if ! problems=$(git -c core.whitespace=cr-at-eol,-trailing-space diff --cached --check 2>&1); then
    say "pre-commit: whitespace errors or conflict markers in what is staged:"
    printf '%s\n' "$problems" | sed 's/^/  /' >&2
    failed=1
  fi

  if [ "${#gofiles[@]}" -gt 0 ] && have gofmt; then
    local unformatted
    unformatted=$(gofmt -l "${gofiles[@]}")
    if [ -n "$unformatted" ]; then
      say "pre-commit: these files are not gofmt'ed (gofmt -w <file>), and CI fails on them:"
      printf '%s\n' "$unformatted" | sed 's/^/  /' >&2
      failed=1
    fi
  fi

  if [ "${#gofiles[@]}" -gt 0 ]; then
    local pkgs=() dir seen=" "
    for f in "${gofiles[@]}"; do
      dir=$(dirname "$f")
      case "$seen" in *" $dir "*) continue ;; esac
      seen+="$dir "
      pkgs+=("./$dir")
    done
    if have go; then
      if ! quietly go vet "${pkgs[@]}"; then
        say "pre-commit: go vet found problems in ${pkgs[*]}"
        failed=1
      fi
    else
      skip go "go vet" "https://go.dev/dl"
    fi
    if have golangci-lint; then
      if ! quietly golangci-lint run --timeout 5m "${pkgs[@]}"; then
        say "pre-commit: golangci-lint found problems in ${pkgs[*]}"
        failed=1
      fi
    else
      skip golangci-lint "the linters of .golangci.yml" "make setup installs it"
    fi
  fi

  if [ "${#shfiles[@]}" -gt 0 ]; then
    if have shellcheck; then
      if ! quietly shellcheck -x "${shfiles[@]}"; then
        say "pre-commit: shellcheck found problems"
        failed=1
      fi
    else
      skip shellcheck "the shell scripts" "apt install shellcheck, brew install shellcheck"
    fi
  fi

  if [ "${#workflows[@]}" -gt 0 ]; then
    if have actionlint; then
      if ! quietly actionlint "${workflows[@]}"; then
        say "pre-commit: actionlint found problems"
        failed=1
      fi
    else
      skip actionlint "the workflows" "go install github.com/rhysd/actionlint/cmd/actionlint@latest"
    fi
  fi

  if [ "${#mdfiles[@]}" -gt 0 ]; then
    if have markdownlint-cli2; then
      if ! quietly markdownlint-cli2 "${mdfiles[@]}"; then
        say "pre-commit: markdownlint found problems"
        failed=1
      fi
    else
      skip markdownlint-cli2 "the Markdown files" "npm install -g markdownlint-cli2"
    fi
  fi

  local note
  # Guarded because bash before 4.4, which is what macOS ships, treats the expansion of an empty
  # array as an unset variable under set -u.
  if [ "${#skipped[@]}" -gt 0 ]; then
    for note in "${skipped[@]}"; do say "pre-commit: $note"; done
  fi
  if [ "$failed" -ne 0 ]; then
    say "pre-commit: fix what is listed above, or commit with --no-verify and let CI say it."
    return 1
  fi
}

# ---------------------------------------------------------------------------------------------
# pre-push

# range_of prints the revision arguments for the commits that a push of local_sha would add to
# the remote ref that was at remote_sha.
range_of() {
  local local_sha=$1 remote_sha=$2
  if [[ $remote_sha =~ ^0+$ ]] || ! git cat-file -e "$remote_sha^{commit}" 2>/dev/null; then
    printf '%s\n' "$local_sha" "--not" "--remotes"
  else
    printf '%s\n' "$remote_sha..$local_sha"
  fi
}

pre_push() {
  local ranges=() line local_sha remote_sha from to
  if [ -n "${PRE_COMMIT_TO_REF:-}" ]; then
    # The pre-commit framework reads the refs itself and hands them over in the environment.
    to=$PRE_COMMIT_TO_REF
    from=${PRE_COMMIT_FROM_REF:-0000000000000000000000000000000000000000}
    ranges+=("$to $from")
  elif [ -n "${PRE_COMMIT_LOCAL_BRANCH:-}" ]; then
    # It names the branch and no commits when the push starts with a root commit, which is a
    # new repository: everything the remote does not have is new.
    to=$(git rev-parse --verify --quiet "$PRE_COMMIT_LOCAL_BRANCH^{commit}" || true)
    if [ -n "$to" ]; then ranges+=("$to 0000000000000000000000000000000000000000"); fi
  else
    while read -r _ local_sha _ remote_sha; do
      [ -n "${local_sha:-}" ] || continue
      [[ $local_sha =~ ^0+$ ]] && continue # a branch that is being deleted
      ranges+=("$local_sha $remote_sha")
    done
  fi

  [ "${#ranges[@]}" -gt 0 ] || return 0
  local failed=0 changed="" r args commit subject why count=0
  for r in "${ranges[@]}"; do
    read -r local_sha remote_sha <<<"$r"
    args=()
    # No mapfile: it came with bash 4 and macOS ships 3.2.
    while IFS= read -r line; do args+=("$line"); done < <(range_of "$local_sha" "$remote_sha")
    while IFS= read -r commit; do
      [ -n "$commit" ] || continue
      count=$((count + 1))
      subject=$(git log -1 --format=%s "$commit")
      case "$subject" in
        "fixup! "* | "squash! "* | "amend! "*)
          say "pre-push: ${commit:0:9} \"$subject\" is still a fixup: git rebase -i --autosquash first."
          failed=1
          continue
          ;;
        "Merge "*) continue ;;
      esac
      if ! why=$(subject_problem "$subject"); then
        say "pre-push: ${commit:0:9} \"$subject\" $why."
        failed=1
      fi
    done < <(git rev-list "${args[@]}")
    changed+=$'\n'$(git log --name-only --format= "${args[@]}")
  done
  if [ "$failed" -ne 0 ]; then
    say "pre-push: reword the commits above (git rebase -i), the commitlint workflow rejects them."
    return 1
  fi
  [ "$count" -gt 0 ] || return 0

  # What CI would reject in the code or in a generated document. Documentation-only pushes skip it.
  local targets=${SURFMONKEY_PREPUSH_TARGETS-$default_targets}
  if [ -n "$targets" ] && printf '%s\n' "$changed" | grep -Eq '\.go$|^docs/public/|^go\.(mod|sum)$|^Makefile$|^\.golangci\.yml$'; then
    if have make; then
      say "pre-push: make $targets"
      # shellcheck disable=SC2086 # the targets are a list of words
      if ! make $targets >&2; then
        say "pre-push: make $targets failed. Fix it, regenerate with make openapi schema cli-docs, or push with --no-verify and let CI say it."
        return 1
      fi
    else
      skip make "lint and the generated files" "install make"
      say "pre-push: ${skipped[0]}"
    fi
  fi
}

# ---------------------------------------------------------------------------------------------

case "${1:-}" in
  pre-commit) pre_commit ;;
  commit-msg) commit_msg "${2:-}" ;;
  pre-push) pre_push ;;
  *)
    say "usage: hooks.sh pre-commit | commit-msg FILE | pre-push"
    exit 2
    ;;
esac
