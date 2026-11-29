#!/usr/bin/env bash
# Mutation testing of the code where a mistake is a hole and a test is cheap: the URL policy, the rate limiter, the
# quota counters and the decoder of query parameters.
#
#   tools/mutation/run.sh [target ...]
#
# gremlins changes the code one operator at a time (== to !=, < to <=, + to -) and runs the tests of the package
# against each change. A change that no test notices is a mutant that survived: a case that no test states. The
# targets are in tools/mutation/targets.json (all of them when none is named), and each is a package, optionally
# one file of it and the tests that go with that file: the decoder is one file of a package of fifty, and the
# tests of the rest of the package are not what it is held to.
#
# What a run has to show is in the same file and is held by summary.py: no survivor that has not been looked at,
# and the efficacy and the mutator coverage of each target over their floors. Nothing needs a browser or a network,
# and the tests of a target run with the browser tests off, so that what is measured is the tests of the package.
#
# The result is written to the output directory, a JSON file and the log of gremlins for each target, and the
# report of summary.py as report.md.
#
# Environment: GREMLINS (the program, default gremlins; v0.6.0 is what the floors were measured with),
# MUTATION_OUT (default tools/mutation/out). A run takes about ten minutes for all the targets on two CPUs.
set -uo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
here=$root/tools/mutation
out=${MUTATION_OUT:-$here/out}
gremlins=${GREMLINS:-gremlins}
targets_file=$here/targets.json

for tool in jq python3 go "$gremlins"; do
  command -v "$tool" >/dev/null || { echo "mutation: $tool is not installed (gremlins: go install github.com/go-gremlins/gremlins/cmd/gremlins@v0.6.0)" >&2; exit 2; }
done

if [ $# -gt 0 ]; then
  names=("$@")
else
  names=()
  while IFS= read -r name; do names+=("$name"); done < <(jq -r '.targets | keys[]' "$targets_file")
fi
for name in "${names[@]}"; do
  jq -e --arg t "$name" '.targets[$t]' "$targets_file" >/dev/null || { echo "mutation: no such target: $name (see $targets_file)" >&2; exit 2; }
done

rm -rf "$out"
mkdir -p "$out/state"
cd "$root" || exit 2

failed=0
for name in "${names[@]}"; do
  package=$(jq -r --arg t "$name" '.targets[$t].package' "$targets_file")
  only=$(jq -r --arg t "$name" '.targets[$t].only // empty' "$targets_file")
  tests=$(jq -r --arg t "$name" '.targets[$t].tests // empty' "$targets_file")

  args=(unleash -o "$out/$name.json")
  if [ -n "$only" ]; then
    # Every other file of the package is left alone: gremlins takes a list of what to skip, not of what to mutate.
    others=
    for file in "$root/$package"/*.go; do
      file=${file##*/}
      case $file in *_test.go | "$only") continue ;; esac
      others+="${others:+|}${file//./\\.}"
    done
    [ -n "$others" ] && args+=(-E "^($others)\$")
  fi

  echo "mutation: $name ($package${only:+, $only})"
  # The browser tests are off, the keys of the machine are not looked at, and the tests that go with the target are
  # the only ones that run: the timeout of a mutant is a multiple of the time that they take.
  (
    unset SURFMONKEY_BROWSER_PATH
    export SURFMONKEY_SKIP_BROWSER_TESTS=1 XDG_STATE_HOME="$out/state"
    [ -n "$tests" ] && export GOFLAGS="${GOFLAGS:+$GOFLAGS }-run=$tests"
    "$gremlins" "${args[@]}" "$package"
  ) >"$out/$name.log" 2>&1
  status=$?
  tail -n 6 "$out/$name.log"
  if [ ! -s "$out/$name.json" ]; then
    echo "mutation: $name: gremlins wrote no result (exit $status), see $out/$name.log" >&2
    failed=1
  fi
done

# Every target of this run has a result or the run has failed already; the summary holds the results to the targets file.
only_list=$(IFS=,; echo "${names[*]}")
python3 -I "$here/summary.py" --targets "$targets_file" --results "$out" --only "$only_list" --markdown "$out/report.md"
summary=$?
if [ "$failed" -ne 0 ]; then exit 2; fi
exit "$summary"
