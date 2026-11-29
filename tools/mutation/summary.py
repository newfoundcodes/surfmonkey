#!/usr/bin/env python3
"""Holds the result of a mutation run to what the repository accepts of it.

    summary.py [--targets tools/mutation/targets.json] [--results tools/mutation/out] [--only a,b] [--markdown FILE]

gremlins changes the code of a package one operator at a time and runs the tests against each change; a change that
no test notices is a mutant that survived. Most of those are a test that is missing, and a few are not a difference
at all (`c < ' '` where the space is in the list above it already). This script reads what gremlins wrote for each
target (`<results>/<target>.json`) and fails when

  * a mutant survived and is not on the list of the target in targets.json. The entry names the file, the kind of
    change and the line of code as it is written, so a change to the line puts the mutant in front of a reviewer
    again, and it carries the reason that the mutant is no difference;
  * the efficacy (killed / (killed + survived)) or the mutator coverage (the share of the mutants that a test
    reaches at all) is under the floor of the target. A test that is deleted lowers the second and not the first.

An entry of the list that no mutant matches any more is reported, and does not fail the run: the test that kills it
has been written, or the code has gone, and the entry can be removed.

The exit status is 0 when every target holds, 1 when one does not, 2 when something to read is missing.
"""
import argparse
import json
import os
import sys

KILLED, LIVED, NOT_COVERED, TIMED_OUT, NOT_VIABLE = "KILLED", "LIVED", "NOT COVERED", "TIMED OUT", "NOT VIABLE"


def percent(part, whole):
    return 100.0 if whole == 0 else 100.0 * part / whole


def mutants(result):
    """Every mutant of a gremlins result as (file, mutant)."""
    for f in result.get("files") or []:
        for m in f.get("mutations") or []:
            yield f["file_name"], m


def counts(result):
    """The numbers of a run.

    A mutant that makes the tests run for ever, and that the timeout stops, is a mutant that the tests did not let
    pass: it counts as killed. gremlins leaves it out of both percentages, and then a package whose mutants are
    stopped by a timeout that is a multiple of a fast run gets other numbers on a slow machine.
    """
    n = {KILLED: 0, LIVED: 0, NOT_COVERED: 0, TIMED_OUT: 0, NOT_VIABLE: 0}
    for _, m in mutants(result):
        n[m["status"]] = n.get(m["status"], 0) + 1
    caught = n[KILLED] + n[TIMED_OUT]
    return {
        "killed": n[KILLED],
        "lived": n[LIVED],
        "not_covered": n[NOT_COVERED],
        "timed_out": n[TIMED_OUT],
        "not_viable": n[NOT_VIABLE],
        "efficacy": percent(caught, caught + n[LIVED]),
        "coverage": percent(caught + n[LIVED], caught + n[LIVED] + n[NOT_COVERED]),
    }


def code_at(directory, file_name, line):
    """The line of code of a mutant, as it is written and without the indentation."""
    try:
        with open(os.path.join(directory, file_name), encoding="utf-8") as f:
            lines = f.read().split("\n")
    except OSError:
        return ""
    return lines[line - 1].strip() if 0 < line <= len(lines) else ""


def survivors(result, directory):
    out = []
    for file_name, m in mutants(result):
        if m["status"] == LIVED:
            out.append({"file": file_name, "line": m["line"], "column": m["column"], "type": m["type"],
                        "code": code_at(directory, file_name, m["line"])})
    return sorted(out, key=lambda s: (s["file"], s["line"], s["column"], s["type"]))


def review(found, accepted):
    """Splits the survivors into those that nobody has looked at and the entries that match no survivor."""
    left = [dict(a, count=a.get("count", 1)) for a in accepted]
    unreviewed = []
    for s in found:
        for a in left:
            if a["count"] > 0 and (a["file"], a["type"], a["code"]) == (s["file"], s["type"], s["code"]):
                a["count"] -= 1
                break
        else:
            unreviewed.append(s)
    stale = [a for a in left if a["count"] > 0]
    return unreviewed, stale


def check(name, target, result, root):
    """What is wrong with a target (a list of sentences) and the numbers of the table."""
    n = counts(result)
    package = os.path.normpath(target["package"])
    found = survivors(result, os.path.join(root, package))
    unreviewed, stale = review(found, target.get("accepted") or [])
    problems = []
    for s in unreviewed:
        problems.append("%s: a mutant survived at %s/%s:%d:%d (%s): `%s`" % (name, package, s["file"], s["line"], s["column"], s["type"], s["code"]))
    if n["efficacy"] < target.get("efficacy", 0):
        problems.append("%s: efficacy %.2f%% is under the floor of %s%%" % (name, n["efficacy"], target["efficacy"]))
    if n["coverage"] < target.get("coverage", 0):
        problems.append("%s: mutator coverage %.2f%% is under the floor of %s%%" % (name, n["coverage"], target["coverage"]))
    return {"name": name, "counts": n, "accepted": len(found) - len(unreviewed), "unreviewed": unreviewed, "stale": stale, "problems": problems}


def table(rows, targets):
    out = ["| Target | Killed | Survived | Of them accepted | Not covered | Stopped by the timeout | Efficacy | Mutator coverage |",
           "| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |"]
    for r in rows:
        n, t = r["counts"], targets[r["name"]]
        out.append("| %s | %d | %d | %d | %d | %d | %.2f%% (floor %s%%) | %.2f%% (floor %s%%) |" % (
            r["name"], n["killed"], n["lived"], r["accepted"], n["not_covered"], n["timed_out"],
            n["efficacy"], t.get("efficacy", 0), n["coverage"], t.get("coverage", 0)))
    return "\n".join(out)


def report(rows, targets):
    lines = ["### Mutation testing", "", table(rows, targets), ""]
    for r in rows:
        lines += ["- " + p for p in r["problems"]]
        for a in r["stale"]:
            lines.append("- %s: nothing survives of the accepted %s in `%s`: `%s`; the entry can go." % (r["name"], a["type"], a["file"], a["code"]))
    if any(r["problems"] for r in rows):
        lines += ["", "A mutant that survives is a change to the code that no test notices: write the test that does, or, when the "
                      "change makes no difference, add it to `accepted` in `tools/mutation/targets.json` with the reason."]
    return "\n".join(lines).rstrip() + "\n"


def main(argv=None):
    here = os.path.dirname(os.path.abspath(__file__))
    root = os.path.abspath(os.path.join(here, "..", ".."))
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--targets", default=os.path.join(here, "targets.json"))
    ap.add_argument("--results", default=os.path.join(here, "out"))
    ap.add_argument("--root", default=root, help="the root of the module, where the packages of the targets are")
    ap.add_argument("--only", default="", help="the targets to hold, separated by commas (default: all)")
    ap.add_argument("--markdown", help="write the report here as well")
    args = ap.parse_args(argv)

    with open(args.targets, encoding="utf-8") as f:
        targets = json.load(f)["targets"]
    names = [n for n in args.only.split(",") if n] or sorted(targets)
    unknown = [n for n in names if n not in targets]
    if unknown:
        print("summary: no such target: %s" % ", ".join(unknown), file=sys.stderr)
        return 2

    rows, missing = [], []
    for name in names:
        path = os.path.join(args.results, name + ".json")
        try:
            with open(path, encoding="utf-8") as f:
                result = json.load(f)
        except (OSError, ValueError) as e:
            missing.append("%s: no result to read at %s (%s)" % (name, path, e))
            continue
        rows.append(check(name, targets[name], result, args.root))

    text = report(rows, targets) if rows else ""
    sys.stdout.write(text)
    if args.markdown and text:
        with open(args.markdown, "w", encoding="utf-8") as f:
            f.write(text)
    problems = [p for r in rows for p in r["problems"]]
    for p in missing + problems:
        print("summary: " + p, file=sys.stderr)
    if missing:
        return 2
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main())
