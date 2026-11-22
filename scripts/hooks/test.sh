#!/usr/bin/env bash
# Tests the git hooks (scripts/hooks) in repositories on disk: the commit subjects they accept and
# refuse, what the pre-commit hook finds in staged files (gofmt, go vet, conflict markers, shell
# scripts), what the pre-push hook refuses and when it runs make, and the install script. The
# checks that need a tool run when the tool is installed (shellcheck, pre-commit); go and git are
# needed. Nothing leaves the machine.
# shellcheck disable=SC2016 # the scripts that the tests write have dollar signs of their own
set -euo pipefail

here="$(cd "$(dirname "$0")/../.." && pwd)"
work="$(mktemp -d "${TMPDIR:-/tmp}/surfmonkey-hooks.XXXXXX")"
trap 'rm -rf "$work"' EXIT
failures=0
out="$work/out.log"

ok() { echo "ok    $1"; }
bad() {
  echo "FAIL  $1"
  if [ -s "$out" ]; then sed 's/^/        /' "$out"; fi
  failures=$((failures + 1))
}
# passes DESCRIPTION COMMAND...: the command must succeed. fails DESCRIPTION [--says TEXT]
# COMMAND...: it must fail and, with --says, its output must contain TEXT.
passes() {
  local what=$1
  shift
  if "$@" >"$out" 2>&1; then ok "$what"; else bad "$what"; fi
}
fails() {
  local what=$1 text=""
  shift
  if [ "${1:-}" = "--says" ]; then
    text=$2
    shift 2
  fi
  if "$@" >"$out" 2>&1; then
    bad "$what (it went through)"
  elif [ -n "$text" ] && ! grep -Fq -- "$text" "$out"; then
    bad "$what (it did not say \"$text\")"
  else
    ok "$what"
  fi
}

# A repository with the hooks of this checkout as its git hooks, and one commit.
new_repo() {
  local dir=$1
  git init -q -b main "$dir"
  git -C "$dir" config user.name "Hook Test"
  git -C "$dir" config user.email "hooks@example.test"
  git -C "$dir" config commit.gpgsign false
  git -C "$dir" config core.hooksPath "$here/scripts/hooks"
  printf 'module example.test/hooks\n\ngo 1.22\n' >"$dir/go.mod"
  ln -s "$here/scripts" "$dir/scripts"
  git -C "$dir" add go.mod
  git -C "$dir" commit -q -m "chore: start the repository"
}

# ---------------------------------------------------------------------------------------------
echo "== commit messages"
new_repo "$work/messages"
cd "$work/messages"
good_subjects=(
  "feat: add tap input endpoint"
  "fix(api): honour timeout when waiting for navigation"
  "ci!: drop the nightly workflow"
  "docs: describe interception rules"
  "fixup! feat: add tap input endpoint"
  "Merge branch 'main' into topic"
)
for s in "${good_subjects[@]}"; do
  passes "accepts: $s" git commit -q --allow-empty -m "$s"
done
fails "refuses a subject without a type" --says "Conventional Commits" git commit -q --allow-empty -m "Add tap input"
fails "refuses an unknown type" --says "Conventional Commits" git commit -q --allow-empty -m "feature: add tap input"
fails "refuses a capital after the type" --says "Conventional Commits" git commit -q --allow-empty -m "feat: Add tap input"
fails "refuses a missing space after the colon" --says "Conventional Commits" git commit -q --allow-empty -m "feat:add tap input"
fails "refuses a trailing period" --says "ends with a period" git commit -q --allow-empty -m "feat: add tap input."
long="feat: $(printf 'a%.0s' $(seq 1 100))"
fails "refuses a subject over 100 characters" --says "100 at most" git commit -q --allow-empty -m "$long"
fails "refuses a body" --says "one line" git commit -q --allow-empty -m "feat: add tap input" -m "It adds an endpoint."
fails "refuses a trailer" --says "one line" git commit -q --allow-empty -m "feat: add tap input" -m "Co-authored-by: Somebody <somebody@example.test>"
fails "refuses an empty message" --says "empty" git commit -q --allow-empty --allow-empty-message -m ""
passes "--no-verify skips the check" git commit -q --allow-empty --no-verify -m "Whatever I like"
# The message file as an editor leaves it: the comments of the template are not the subject.
printf '\n# Please enter the commit message for your changes.\nfeat: add tap input\n# On branch main\n' >"$work/message"
passes "ignores the comments of the editor's template" scripts/hooks/hooks.sh commit-msg "$work/message"

# ---------------------------------------------------------------------------------------------
echo "== what is staged"
new_repo "$work/staged"
cd "$work/staged"
printf 'package a\n\nfunc F() int { return 1 }\n' >a.go
git add a.go
passes "a formatted Go file is committed" git commit -q -m "feat: add a package"

printf 'package a\n\nfunc  G( ) int {return 2}\n' >a.go
git add a.go
fails "a file that is not gofmt'ed is refused" --says "not gofmt'ed" git commit -q -m "feat: change the package"
git reset -q --hard HEAD

printf 'package a\n\nimport "fmt"\n\nfunc G() { fmt.Printf("%%d", "text") }\n' >a.go
git add a.go
fails "a file that go vet refuses is refused" --says "go vet" git commit -q -m "feat: change the package"
git reset -q --hard HEAD

printf 'one\n<<<<<<< HEAD\ntwo\n=======\nthree\n>>>>>>> topic\n' >notes.txt
git add notes.txt
fails "a leftover conflict marker is refused" --says "conflict markers" git commit -q -m "docs: add notes"
git reset -q --hard HEAD

printf '# Notes\n\nA line break at the end of this line  \nand the next one.\n' >notes.md
git add notes.md
passes "a Markdown hard line break is not a whitespace error" git commit -q -m "docs: add notes"

printf 'package a\n\nfunc H() int { return 3 }\n' >b.go
git add b.go
passes "a second formatted file is committed" git commit -q -m "feat: add another file"

if command -v shellcheck >/dev/null 2>&1; then
  printf '#!/usr/bin/env bash\necho $1\n' >bad.sh
  git add bad.sh
  fails "a shell script that shellcheck refuses is refused" --says "shellcheck" git commit -q -m "build: add a script"
  git reset -q --hard HEAD
  printf '#!/usr/bin/env bash\necho "$1"\n' >good.sh
  git add good.sh
  passes "a clean shell script is committed" git commit -q -m "build: add a script"
else
  echo "skip  shellcheck is not installed"
fi

# A tool that is missing is a note and not a failure: run the hook with a PATH that has git, go
# and the basics but none of the optional linters.
printf '#!/usr/bin/env bash\necho "$1"\n' >other.sh
git add other.sh
mkdir -p "$work/bin"
for tool in git go gofmt bash grep sed dirname mkdir cat env rm ls; do
  if path="$(command -v "$tool")"; then ln -sf "$path" "$work/bin/$tool"; fi
done
if PATH="$work/bin" scripts/hooks/hooks.sh pre-commit >"$out" 2>&1; then
  if grep -q "is not installed, so" "$out"; then ok "a missing linter is a note, not a failure"; else bad "the missing linters were not mentioned"; fi
else
  bad "a missing linter failed the hook"
fi
git reset -q --hard HEAD

# ---------------------------------------------------------------------------------------------
echo "== before a push"
new_repo "$work/pusher"
cd "$work/pusher"
git init -q --bare -b main "$work/remote.git"
git remote add origin "$work/remote.git"
cat >Makefile <<'EOF'
lint:
	@touch lint-ran
broken:
	@echo "the target is broken"; exit 1
EOF
printf 'package a\n\nfunc F() int { return 1 }\n' >a.go
git add Makefile a.go
passes "the set-up commit goes through the hooks" git commit -q -m "build: add a makefile and a package"
export SURFMONKEY_PREPUSH_TARGETS="lint"

passes "a push of good commits goes through" git push -q origin main
passes "make lint ran for the push that changed Go code" test -f lint-ran
rm -f lint-ran

printf '# More notes\n' >>notes.md
git add notes.md
passes "a documentation commit goes through the hooks" git commit -q -m "docs: add notes"
passes "a documentation-only push goes through" git push -q origin main
fails "make did not run for a documentation-only push" test -f lint-ran

git commit -q --allow-empty --no-verify -m "Bad subject"
fails "a commit with a bad subject stops the push" --says "Conventional Commits" git push -q origin main
git reset -q --soft HEAD~1

git commit -q --allow-empty --no-verify -m "fixup! docs: add notes"
fails "a fixup commit stops the push" --says "still a fixup" git push -q origin main
git reset -q --soft HEAD~1

printf 'package a\n\nfunc J() int { return 4 }\n' >c.go
git add c.go
passes "a Go commit goes through the hooks" git commit -q -m "feat: add a third file"
SURFMONKEY_PREPUSH_TARGETS="broken" fails "a failing make target stops the push" --says "the target is broken" git push -q origin main
SURFMONKEY_PREPUSH_TARGETS="" passes "with no targets make is not run" git push -q origin main
fails "make did not run without targets" test -f lint-ran

git commit -q --allow-empty --no-verify -m "Bad subject again"
passes "--no-verify skips the push checks" git push -q --no-verify origin main
git push -q --no-verify origin main:to-delete
passes "a deletion is not checked" git push -q origin :to-delete

git checkout -q -b topic main~1
git commit -q --allow-empty --no-verify -m "Bad subject on a new branch"
fails "a new branch is checked against what the remote has" --says "Bad subject on a new branch" git push -q origin topic
git checkout -q main

# ---------------------------------------------------------------------------------------------
echo "== install"
new_repo "$work/installed"
cd "$work/installed"
git config --local --unset core.hooksPath
SURFMONKEY_HOOKS_WITH=git passes "installs the hooks as git hooks" scripts/hooks/install.sh
passes "core.hooksPath points at scripts/hooks" test "$(git config --local --get core.hooksPath)" = "scripts/hooks"
fails "the installed hooks refuse a bad subject" --says "Conventional Commits" git commit -q --allow-empty -m "bad subject"
SURFMONKEY_HOOKS_WITH=git passes "installing twice is fine" scripts/hooks/install.sh
passes "removes the hooks" scripts/hooks/install.sh --remove
passes "core.hooksPath is gone" test -z "$(git config --local --get core.hooksPath || true)"
git config --local core.hooksPath "/somebody/elses/hooks"
SURFMONKEY_HOOKS_WITH=git passes "leaves another core.hooksPath alone" scripts/hooks/install.sh
passes "the other core.hooksPath is untouched" test "$(git config --local --get core.hooksPath)" = "/somebody/elses/hooks"
git config --local --unset core.hooksPath
SURFMONKEY_HOOKS_WITH=elsewhere fails "an unknown way is refused" --says "auto, git or pre-commit" scripts/hooks/install.sh

# ---------------------------------------------------------------------------------------------
if command -v pre-commit >/dev/null 2>&1; then
  echo "== the pre-commit framework"
  new_repo "$work/framework"
  cd "$work/framework"
  git config --local --unset core.hooksPath
  cp "$here/.pre-commit-config.yaml" .
  git add .pre-commit-config.yaml
  git commit -q --no-verify -m "build: add the hooks"
  SURFMONKEY_HOOKS_WITH=pre-commit passes "installs the three hooks" scripts/hooks/install.sh
  for hook in pre-commit commit-msg pre-push; do
    passes "$hook is installed in .git/hooks" test -x ".git/hooks/$hook"
  done
  fails "the framework runs the subject check" --says "Conventional Commits" git commit -q --allow-empty -m "bad subject"
  passes "the framework lets a good commit through" git commit -q --allow-empty -m "feat: add a thing"
  printf 'package a\n\nfunc  G( ) int {return 2}\n' >a.go
  git add a.go
  fails "the framework runs the staged-file checks" --says "not gofmt'ed" git commit -q -m "feat: add a package"
  git reset -q --hard HEAD
  git init -q --bare -b main "$work/framework-remote.git"
  git remote add origin "$work/framework-remote.git"
  export SURFMONKEY_PREPUSH_TARGETS=""
  git commit -q --allow-empty --no-verify -m "Bad subject"
  fails "the framework checks a first push, which starts with a root commit" --says "Conventional Commits" git push -q origin main
  git reset -q --soft HEAD~1
  passes "the framework lets a first push of good commits through" git push -q origin main
  git commit -q --allow-empty --no-verify -m "Bad subject"
  fails "the framework checks the commits that a push adds" --says "Conventional Commits" git push -q origin main
  passes "removes what it installed" scripts/hooks/install.sh --remove
  fails "the hooks are gone from .git/hooks" test -e .git/hooks/commit-msg
else
  echo "skip  the pre-commit framework is not installed (pip install pre-commit)"
fi

echo
if [ "$failures" -gt 0 ]; then
  echo "$failures check(s) failed"
  exit 1
fi
echo "all checks passed"
