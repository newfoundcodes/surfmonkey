#!/usr/bin/env python3
"""Runs the tests against the mutants that gremlins reports as not covered, by hand.

    uncovered.py TARGET [--targets tools/mutation/targets.json] [--results tools/mutation/out] [--root .]

gremlins only tests a mutant on a line that its coverage profile says a test ran, and the profile of Go starts the
block of a `case` after the colon: a mutant in the condition of a `case` is reported as not covered however many
tests run it. This script makes each of those changes in the file itself, runs the tests of the target and puts the
file back, and says which of the changes the tests notice. A change that they do not notice is a survivor like any
other: write the test, or, when it makes no difference, add it to `accepted` in targets.json.

The file has to have no uncommitted change, and it is written back as it was also when the run is interrupted. The
tests run the way run.sh runs them. The exit status is 1 when a change was not noticed.
"""
import argparse
import json
import os
import subprocess
import sys

# What gremlins changes, by kind: the text at the column of the mutant, and what it is changed to.
CHANGES = {
    "ARITHMETIC_BASE": {"+": "-", "-": "+", "*": "/", "/": "*", "%": "*"},
    "CONDITIONALS_BOUNDARY": {">=": ">", "<=": "<", ">": ">=", "<": "<="},
    "CONDITIONALS_NEGATION": {"==": "!=", "!=": "==", ">=": "<", "<=": ">", ">": "<=", "<": ">="},
    "INCREMENT_DECREMENT": {"++": "--", "--": "++"},
    "INVERT_NEGATIVES": {"-": ""},
}


def mutate(line, column, kind):
    """The line as the mutant writes it and what was changed, or None when the line has no such operator at the column."""
    changes = CHANGES.get(kind)
    if changes is None or column < 1:
        return None
    data = line.encode("utf-8")
    at = column - 1
    for op in sorted(changes, key=len, reverse=True):
        if data[at:at + len(op)] == op.encode():
            changed = data[:at] + changes[op].encode() + data[at + len(op):]
            return changed.decode("utf-8"), "%s -> %s" % (op, changes[op] or "(removed)")
    return None


def uncovered(result, only=None):
    """(file, line, column, kind) of every mutant that was not covered."""
    for f in result.get("files") or []:
        if only and f["file_name"] != only:
            continue
        for m in f.get("mutations") or []:
            if m["status"] == "NOT COVERED":
                yield f["file_name"], m["line"], m["column"], m["type"]


def go_test(root, package, tests):
    env = dict(os.environ, SURFMONKEY_SKIP_BROWSER_TESTS="1")
    env.pop("SURFMONKEY_BROWSER_PATH", None)
    if tests:
        env["GOFLAGS"] = (env.get("GOFLAGS", "") + " -run=" + tests).strip()
    return subprocess.run(["go", "test", "-count=1", "-timeout", "5m", package], cwd=root, env=env,
                          stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True).returncode


def run(targets, name, result, root, runner=go_test, out=sys.stdout):
    """Tries every uncovered mutant of a target; returns how many were not noticed."""
    target = targets[name]
    package, only, tests = target["package"], target.get("only"), target.get("tests")
    lived = 0
    for file_name, line, column, kind in sorted(uncovered(result, only)):
        path = os.path.join(root, package, file_name)
        with open(path, encoding="utf-8") as f:
            original = f.read()
        lines = original.split("\n")
        changed = mutate(lines[line - 1], column, kind)
        where = "%s/%s:%d:%d %s" % (os.path.normpath(package), file_name, line, column, kind)
        if changed is None:
            print("SKIPPED %s: no such operator at that column" % where, file=out)
            continue
        lines[line - 1] = changed[0]
        try:
            with open(path, "w", encoding="utf-8") as f:
                f.write("\n".join(lines))
            code = runner(root, package, tests)
        finally:
            with open(path, "w", encoding="utf-8") as f:
                f.write(original)
        status = "KILLED" if code != 0 else "LIVED"
        lived += status == "LIVED"
        print("%s %s (%s): %s" % (status, where, changed[1], lines[line - 1].strip()), file=out)
    return lived


def clean(root, package, files):
    """Whether the files have no change that is not committed."""
    for file_name in files:
        out = subprocess.run(["git", "status", "--porcelain", "--", os.path.join(package, file_name)], cwd=root,
                             stdout=subprocess.PIPE, text=True).stdout
        if out.strip():
            return False
    return True


def main(argv=None):
    here = os.path.dirname(os.path.abspath(__file__))
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("target")
    ap.add_argument("--targets", default=os.path.join(here, "targets.json"))
    ap.add_argument("--results", default=os.path.join(here, "out"))
    ap.add_argument("--root", default=os.path.abspath(os.path.join(here, "..", "..")))
    args = ap.parse_args(argv)
    with open(args.targets, encoding="utf-8") as f:
        targets = json.load(f)["targets"]
    if args.target not in targets:
        print("uncovered: no such target: %s" % args.target, file=sys.stderr)
        return 2
    try:
        with open(os.path.join(args.results, args.target + ".json"), encoding="utf-8") as f:
            result = json.load(f)
    except (OSError, ValueError) as e:
        print("uncovered: no result of %s to read: %s" % (args.target, e), file=sys.stderr)
        return 2
    files = sorted({fn for fn, *_ in uncovered(result, targets[args.target].get("only"))})
    if not clean(args.root, targets[args.target]["package"], files):
        print("uncovered: a file of the target has changes that are not committed, and is written over and back here", file=sys.stderr)
        return 2
    lived = run(targets, args.target, result, args.root)
    print("%s: %d of the changes that gremlins could not see were not noticed by the tests" % (args.target, lived))
    return 1 if lived else 0


if __name__ == "__main__":
    sys.exit(main())
