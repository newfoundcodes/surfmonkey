#!/usr/bin/env python3
"""The second half of the contract: every status the document lists for an operation can happen.

Schemathesis holds each response to its declared schema. It does not notice a status that is listed and
never sent, which is how a document ends up describing errors the server stopped producing, or never
produced. This program compares what the document lists with what the run saw (the lines that hooks.py and
probe.py wrote) and fails when

  * a listed status was never seen and no entry of the exceptions file says why it cannot be seen,
  * an entry of the exceptions file covers nothing that is unseen now (it went stale: delete it), or
  * a status was seen that the document does not list for the operation.

    reachability.py --doc docs/public/openapi.json --observed DIR --exceptions tools/contract/exceptions.json

The exceptions file has two lists. "rules" cover a kind of operation and status ("public": true, "status":
["500"]), "operations" the operations that it names ("operation" is one label such as "GET /health" or a list of
them) with a status. Every entry carries the reason. A rule can match on
status, public, admin, heavy, method, path (a regular expression), parameters (the operation has a path
parameter) and body (the operation takes a JSON body).

The file lists what is not reached, so it can only get shorter: a new operation or a new status has to be
reached by the run, or be written down here with its reason.
"""
import argparse
import collections
import glob
import json
import os
import re
import sys

METHODS = ("get", "post", "put", "patch", "delete")


def load_operations(doc):
    ops = {}
    for path, item in doc["paths"].items():
        for method, op in item.items():
            if method not in METHODS:
                continue
            label = f"{method.upper()} {path}"
            ops[label] = {
                "label": label,
                "method": method.upper(),
                "path": path,
                "statuses": [s for s in op["responses"] if s.isdigit()],
                "public": op.get("security") == [{}],
                "admin": op.get("security") == [{"adminKey": []}],
                "heavy": bool(op.get("x-surfmonkey-browser-slot")),
                "parameters": "{" in path,
                "body": "requestBody" in op,
            }
    return ops


def load_observed(paths):
    seen = collections.defaultdict(set)
    files = []
    for p in paths:
        files += sorted(glob.glob(os.path.join(p, "*.jsonl"))) if os.path.isdir(p) else [p]
    for f in files:
        with open(f, encoding="utf-8") as fh:
            for line in fh:
                line = line.strip()
                if line:
                    row = json.loads(line)
                    seen[row["operation"]].add(str(row["status"]))
    return seen, files


def matches(entry, op, status):
    if "operation" in entry:
        want = entry["operation"] if isinstance(entry["operation"], list) else [entry["operation"]]
        if op["label"] not in want:
            return False
    if "status" in entry:
        want = entry["status"] if isinstance(entry["status"], list) else [entry["status"]]
        if status not in want:
            return False
    for key in ("public", "admin", "heavy", "parameters", "body"):
        if key in entry and entry[key] != op[key]:
            return False
    if "method" in entry:
        want = entry["method"] if isinstance(entry["method"], list) else [entry["method"]]
        if op["method"] not in want:
            return False
    if "path" in entry and not re.search(entry["path"], op["path"]):
        return False
    return True


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--doc", required=True)
    ap.add_argument("--observed", nargs="+", required=True, help="files or directories of .jsonl lines")
    ap.add_argument("--also-observed", nargs="*", default=[], help="more of the same that count only for the statuses the document does not list: a run whose luck differs from night to night cannot decide what is reached")
    ap.add_argument("--exceptions", required=True)
    ap.add_argument("--list", action="store_true", help="print the pairs that nothing explains, as JSON for the exceptions file")
    args = ap.parse_args()

    with open(args.doc, encoding="utf-8") as f:
        ops = load_operations(json.load(f))
    seen, files = load_observed(args.observed)
    extra, extra_files = load_observed([p for p in args.also_observed if os.path.exists(p)])
    with open(args.exceptions, encoding="utf-8") as f:
        exc = json.load(f)
    entries = [("rule", i, e) for i, e in enumerate(exc.get("rules", []))] + [("operation", i, e) for i, e in enumerate(exc.get("operations", []))]
    for kind, i, e in entries:
        if not e.get("reason"):
            sys.exit(f"exceptions: {kind} {i} has no reason")

    documented = [(op["label"], s) for op in ops.values() for s in op["statuses"]]
    unseen = [(label, s) for label, s in documented if s not in seen.get(label, ())]
    every = collections.defaultdict(set)
    for source in (seen, extra):
        for label, ss in source.items():
            every[label] |= ss
    undocumented = sorted((label, s) for label, ss in every.items() for s in ss if label in ops and s not in ops[label]["statuses"])
    unknown_ops = sorted(label for label in every if label not in ops)

    used = collections.Counter()
    explained = collections.defaultdict(list)
    unexplained = []
    for label, s in unseen:
        hit = None
        for kind, i, e in entries:
            if matches(e, ops[label], s):
                used[(kind, i)] += 1
                hit = hit or (kind, i)
        if hit:
            explained[hit].append((label, s))
        else:
            unexplained.append((label, s))
    stale = [(kind, i, e) for kind, i, e in entries if not used[(kind, i)]]
    # An entry that names operations holds each of them to the same rule: one that has been reached since (or that is
    # gone) is taken out of the list, and the entry is not allowed to keep covering it.
    unseen_set = set(unseen)
    stale_names = []
    for kind, i, e in entries:
        if isinstance(e.get("operation"), list):
            for label in e["operation"]:
                if label not in ops or not any(matches(e, ops[label], s) and (label, s) in unseen_set for s in ops[label]["statuses"]):
                    stale_names.append((kind, i, label, e))

    total, reached = len(documented), len(documented) - len(unseen)
    print(f"documented (operation, status) pairs: {total}")
    print(f"reached by the run:                   {reached} ({100 * reached / total:.1f}%)")
    print(f"not reached, with a reason on file:   {len(unseen) - len(unexplained)}")
    print(f"not reached, nothing says why:        {len(unexplained)}")
    print(f"observation files read:               {len(files)} (and {len(extra_files)} of the extra phases)")
    by_status = collections.Counter(s for _, s in documented)
    reached_by_status = collections.Counter(s for label, s in documented if s in seen.get(label, ()))
    print("\nstatus  documented  reached")
    for s in sorted(by_status):
        print(f"{s:>6}  {by_status[s]:>10}  {reached_by_status[s]:>7}")
    print("\nwhat the reasons on file cover:")
    for (kind, i), pairs in sorted(explained.items()):
        e = (exc["rules"] if kind == "rule" else exc["operations"])[i]
        print(f"  {len(pairs):>4}  {e['reason']}")

    failed = False
    if unexplained:
        failed = True
        print(f"\n{len(unexplained)} documented statuses were never seen and have no reason on file:")
        for label, s in unexplained[:200]:
            print(f"  {s}  {label}")
        if len(unexplained) > 200:
            print(f"  ... and {len(unexplained) - 200} more")
        if args.list:
            print(json.dumps([{"operation": label, "status": s, "reason": "TODO"} for label, s in unexplained], indent=2))
    if stale:
        failed = True
        print("\nentries of the exceptions file that cover nothing now (delete them):")
        for kind, i, e in stale:
            print(f"  {kind} {i}: {e['reason']}")
    if stale_names:
        failed = True
        print("\noperations that an entry of the exceptions file names and that need no reason now (take them out of its list):")
        for kind, i, label, e in stale_names:
            print(f"  {label}  ({kind} {i}: {e['reason'][:80]})")
    if undocumented:
        failed = True
        print("\nstatuses the run saw that the document does not list:")
        for label, s in undocumented:
            print(f"  {s}  {label}")
    if unknown_ops:
        failed = True
        print("\noperations the run called that the document does not have:")
        for label in unknown_ops:
            print(f"  {label}")
    if failed:
        sys.exit(1)
    print("\nthe document and the run agree")


if __name__ == "__main__":
    main()
