#!/usr/bin/env bash
# Installs the git hooks of this checkout, or removes them.
#
#   scripts/hooks/install.sh           install
#   scripts/hooks/install.sh --remove  uninstall
#
# With the pre-commit framework (https://pre-commit.com) installed, the hooks of
# .pre-commit-config.yaml are installed into .git/hooks. Without it, git is pointed at the hooks
# in scripts/hooks (core.hooksPath), which run the same code. SURFMONKEY_HOOKS_WITH=git or
# pre-commit chooses the way instead of looking. A core.hooksPath that somebody else set is left
# alone. `make setup-hooks` runs this.
set -euo pipefail

if ! root="$(git rev-parse --show-toplevel 2>/dev/null)"; then
  echo "hooks: this is not a git checkout (a source archive, say), so there is nothing to install"
  exit 0
fi
cd "$root"

ours="scripts/hooks"
current="$(git config --local --get core.hooksPath || true)"
hook_types=(--hook-type pre-commit --hook-type commit-msg --hook-type pre-push)

mode="${SURFMONKEY_HOOKS_WITH:-auto}"
case "$mode" in
  auto)
    if command -v pre-commit >/dev/null 2>&1; then mode=pre-commit; else mode=git; fi
    ;;
  git | pre-commit) ;;
  *)
    echo "hooks: SURFMONKEY_HOOKS_WITH is auto, git or pre-commit, not $mode" >&2
    exit 2
    ;;
esac

if [ "${1:-}" = "--remove" ]; then
  if [ "$current" = "$ours" ]; then
    git config --local --unset core.hooksPath
    echo "hooks: git no longer uses $ours"
  fi
  if command -v pre-commit >/dev/null 2>&1; then
    pre-commit uninstall "${hook_types[@]}" >/dev/null 2>&1 || true
  fi
  echo "hooks: removed"
  exit 0
fi

if [ -n "$current" ] && [ "$current" != "$ours" ]; then
  echo "hooks: core.hooksPath is $current, which is not ours, so the hooks were not installed."
  echo "       Call scripts/hooks/hooks.sh from your own hooks (pre-commit, commit-msg FILE, pre-push),"
  echo "       or git config --unset core.hooksPath and run this again."
  exit 0
fi

if [ "$mode" = pre-commit ]; then
  if ! command -v pre-commit >/dev/null 2>&1; then
    echo "hooks: pre-commit is not installed (pip install pre-commit, brew install pre-commit)" >&2
    exit 1
  fi
  # The framework refuses to install while core.hooksPath is set, even to our own folder.
  if [ "$current" = "$ours" ]; then git config --local --unset core.hooksPath; fi
  pre-commit install "${hook_types[@]}"
  echo "hooks: installed with the pre-commit framework (pre-commit, commit-msg and pre-push)"
else
  git config --local core.hooksPath "$ours"
  echo "hooks: git now runs the hooks in $ours (pre-commit, commit-msg and pre-push); the pre-commit framework is not needed"
fi
echo "       They run what CI runs. A commit or push goes through anyway with --no-verify."
