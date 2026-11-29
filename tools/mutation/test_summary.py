"""Tests of summary.py, which need neither gremlins nor Go.

    python3 -I -m unittest discover -s tools/mutation -p 'test_*.py'
"""
import contextlib
import importlib.util
import io
import json
import os
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("summary", os.path.join(HERE, "summary.py"))
summary = importlib.util.module_from_spec(spec)
spec.loader.exec_module(summary)

SOURCE = """package p

func Limit(n int) bool {
	if n <= 0 {
		return false
	}
	return n < 10
}
"""


def mutant(status, line, column=5, kind="CONDITIONALS_BOUNDARY"):
    return {"type": kind, "status": status, "line": line, "column": column}


def result(*mutations, file_name="p.go"):
    return {"go_module": "example.com/m", "files": [{"file_name": file_name, "mutations": list(mutations)}]}


class Tree:
    """A module with one package and a place for the results of gremlins."""

    def __init__(self, test, targets, results):
        self.dir = tempfile.TemporaryDirectory()
        test.addCleanup(self.dir.cleanup)
        self.root = self.dir.name
        os.makedirs(os.path.join(self.root, "internal", "p"))
        os.makedirs(os.path.join(self.root, "out"))
        with open(os.path.join(self.root, "internal", "p", "p.go"), "w") as f:
            f.write(SOURCE)
        with open(os.path.join(self.root, "targets.json"), "w") as f:
            json.dump({"targets": targets}, f)
        for name, res in results.items():
            with open(os.path.join(self.root, "out", name + ".json"), "w") as f:
                json.dump(res, f)

    def run(self, *extra):
        out, err = io.StringIO(), io.StringIO()
        args = ["--targets", os.path.join(self.root, "targets.json"), "--results", os.path.join(self.root, "out"), "--root", self.root, *extra]
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            code = summary.main(args)
        return code, out.getvalue(), err.getvalue()


def target(**extra):
    return {"package": "./internal/p", **extra}


class CountsTest(unittest.TestCase):
    def test_a_mutant_stopped_by_the_timeout_is_caught(self):
        # Killed 175, lived 6, not covered 17, timed out 1: gremlins says 96.69 % and 91.41 % and leaves the timeout
        # out; with it, 176 of 182 are caught and 182 of 199 are reached.
        res = result(*[mutant("KILLED", 4)] * 175, *[mutant("LIVED", 4)] * 6, *[mutant("NOT COVERED", 4)] * 17, mutant("TIMED OUT", 4))
        n = summary.counts(res)
        self.assertEqual((n["killed"], n["lived"], n["not_covered"], n["timed_out"]), (175, 6, 17, 1))
        self.assertAlmostEqual(n["efficacy"], 100 * 176 / 182, places=6)
        self.assertAlmostEqual(n["coverage"], 100 * 182 / 199, places=6)

    def test_the_same_package_has_the_same_numbers_whether_the_timeout_stops_a_mutant_or_a_test_fails_it(self):
        fast = result(*[mutant("KILLED", 4)] * 27, *[mutant("TIMED OUT", 4)] * 6)
        slow = result(*[mutant("KILLED", 4)] * 33)
        for key in ("efficacy", "coverage"):
            self.assertEqual(summary.counts(fast)[key], summary.counts(slow)[key])

    def test_a_run_without_mutants_is_complete(self):
        n = summary.counts({"files": []})
        self.assertEqual((n["efficacy"], n["coverage"]), (100.0, 100.0))
        self.assertEqual(summary.counts({})["killed"], 0)

    def test_a_status_that_is_not_known_is_not_counted_as_anything(self):
        n = summary.counts(result(mutant("SKIPPED", 4), mutant("KILLED", 4)))
        self.assertEqual((n["killed"], n["lived"], n["efficacy"]), (1, 0, 100.0))


class CodeTest(unittest.TestCase):
    def test_the_line_is_read_without_its_indentation(self):
        with tempfile.TemporaryDirectory() as d:
            with open(os.path.join(d, "p.go"), "w") as f:
                f.write(SOURCE)
            self.assertEqual(summary.code_at(d, "p.go", 4), "if n <= 0 {")
            self.assertEqual(summary.code_at(d, "p.go", 1), "package p")
            self.assertEqual(summary.code_at(d, "p.go", 0), "")
            self.assertEqual(summary.code_at(d, "p.go", 99), "")
            self.assertEqual(summary.code_at(d, "gone.go", 4), "")


class ReviewTest(unittest.TestCase):
    def found(self, *lines):
        return [{"file": "p.go", "line": ln, "column": 5, "type": "CONDITIONALS_BOUNDARY", "code": code} for ln, code in lines]

    def entry(self, code, **extra):
        return {"file": "p.go", "type": "CONDITIONALS_BOUNDARY", "code": code, "reason": "no difference", **extra}

    def test_an_entry_accepts_the_mutant_of_its_line_and_its_kind(self):
        unreviewed, stale = summary.review(self.found((4, "if n <= 0 {")), [self.entry("if n <= 0 {")])
        self.assertEqual((unreviewed, stale), ([], []))

    def test_the_line_number_does_not_matter_and_the_code_does(self):
        # The code moved down two lines: still the same mutant.
        self.assertEqual(summary.review(self.found((6, "if n <= 0 {")), [self.entry("if n <= 0 {")]), ([], []))
        # The code was changed: the mutant is in front of a reviewer again, and the old entry is stale.
        unreviewed, stale = summary.review(self.found((4, "if n <= 1 {")), [self.entry("if n <= 0 {")])
        self.assertEqual(len(unreviewed), 1)
        self.assertEqual(len(stale), 1)

    def test_the_kind_and_the_file_matter(self):
        found = self.found((4, "if n <= 0 {"))
        self.assertEqual(len(summary.review(found, [self.entry("if n <= 0 {", type="ARITHMETIC_BASE")])[0]), 1)
        self.assertEqual(len(summary.review(found, [self.entry("if n <= 0 {", file="q.go")])[0]), 1)

    def test_an_entry_accepts_as_many_mutants_as_its_count(self):
        found = self.found((4, "x := a - b"), (4, "x := a - b"), (4, "x := a - b"))
        unreviewed, stale = summary.review(found, [self.entry("x := a - b", count=2)])
        self.assertEqual((len(unreviewed), stale), (1, []))
        unreviewed, stale = summary.review(found[:1], [self.entry("x := a - b", count=2)])
        self.assertEqual((unreviewed, len(stale)), ([], 1))

    def test_an_entry_is_one_mutant_by_default(self):
        unreviewed, _ = summary.review(self.found((4, "a"), (5, "a")), [self.entry("a")])
        self.assertEqual(len(unreviewed), 1)

    def test_the_entries_are_not_changed(self):
        entries = [self.entry("a")]
        summary.review(self.found((4, "a")), entries)
        self.assertNotIn("count", entries[0])


class CheckTest(unittest.TestCase):
    def check(self, tree, tgt, res):
        return summary.check("p", tgt, res, tree.root)

    def test_a_target_that_holds_has_no_problems(self):
        tree = Tree(self, {}, {})
        res = result(mutant("KILLED", 4), mutant("KILLED", 7), mutant("LIVED", 4))
        r = self.check(tree, target(efficacy=60, coverage=100, accepted=[{"file": "p.go", "type": "CONDITIONALS_BOUNDARY", "code": "if n <= 0 {", "reason": "r"}]), res)
        self.assertEqual(r["problems"], [])
        self.assertEqual(r["accepted"], 1)

    def test_a_survivor_that_nobody_reviewed_is_a_problem_with_the_line(self):
        tree = Tree(self, {}, {})
        r = self.check(tree, target(), result(mutant("LIVED", 7, 11)))
        self.assertEqual(len(r["problems"]), 1)
        self.assertIn("internal/p/p.go:7:11", r["problems"][0])
        self.assertIn("return n < 10", r["problems"][0])

    def test_the_floors_hold_the_efficacy_and_the_coverage(self):
        tree = Tree(self, {}, {})
        res = result(mutant("KILLED", 4), mutant("LIVED", 4), mutant("NOT COVERED", 7), mutant("NOT COVERED", 7))
        accepted = [{"file": "p.go", "type": "CONDITIONALS_BOUNDARY", "code": "if n <= 0 {", "reason": "r"}]
        self.assertEqual(self.check(tree, target(accepted=accepted, efficacy=50, coverage=50), res)["problems"], [])
        efficacy = self.check(tree, target(accepted=accepted, efficacy=51), res)["problems"]
        self.assertEqual(len(efficacy), 1)
        self.assertIn("efficacy 50.00%", efficacy[0])
        coverage = self.check(tree, target(accepted=accepted, coverage=51), res)["problems"]
        self.assertEqual(len(coverage), 1)
        self.assertIn("mutator coverage 50.00%", coverage[0])

    def test_a_floor_that_is_not_set_is_no_floor(self):
        tree = Tree(self, {}, {})
        self.assertEqual(self.check(tree, target(), result(mutant("NOT COVERED", 4)))["problems"], [])


class MainTest(unittest.TestCase):
    def test_a_run_that_holds_exits_0_and_says_so_in_a_table(self):
        tree = Tree(self, {"p": target(efficacy=90, coverage=90)}, {"p": result(mutant("KILLED", 4), mutant("KILLED", 7))})
        code, out, err = tree.run()
        self.assertEqual((code, err), (0, ""))
        self.assertIn("### Mutation testing", out)
        self.assertIn("| p | 2 | 0 | 0 | 0 | 0 | 100.00% (floor 90%) | 100.00% (floor 90%) |", out)
        self.assertNotIn("\n- ", out)

    def test_a_survivor_fails_the_run_and_is_named_in_the_report(self):
        tree = Tree(self, {"p": target()}, {"p": result(mutant("KILLED", 4), mutant("LIVED", 7, 11))})
        code, out, err = tree.run()
        self.assertEqual(code, 1)
        self.assertIn("internal/p/p.go:7:11", out)
        self.assertIn("return n < 10", out)
        self.assertIn("accepted", out)  # the way out is in the report
        self.assertIn("a mutant survived", err)

    def test_an_accepted_survivor_does_not_fail_the_run(self):
        accepted = [{"file": "p.go", "type": "CONDITIONALS_BOUNDARY", "code": "return n < 10", "reason": "r"}]
        tree = Tree(self, {"p": target(accepted=accepted)}, {"p": result(mutant("KILLED", 4), mutant("LIVED", 7))})
        code, out, _ = tree.run()
        self.assertEqual(code, 0)
        self.assertIn("| p | 1 | 1 | 1 | 0 | 0 |", out)

    def test_an_entry_that_matches_nothing_is_reported_and_does_not_fail(self):
        accepted = [{"file": "p.go", "type": "CONDITIONALS_BOUNDARY", "code": "return n < 10", "reason": "r"}]
        tree = Tree(self, {"p": target(accepted=accepted)}, {"p": result(mutant("KILLED", 7))})
        code, out, err = tree.run()
        self.assertEqual((code, err), (0, ""))
        self.assertIn("the entry can go", out)

    def test_a_target_without_a_result_is_an_error_and_not_a_pass(self):
        tree = Tree(self, {"p": target(), "q": target()}, {"p": result(mutant("KILLED", 4))})
        code, _, err = tree.run()
        self.assertEqual(code, 2)
        self.assertIn("q: no result to read", err)

    def test_a_result_that_is_not_json_is_an_error(self):
        tree = Tree(self, {"p": target()}, {})
        with open(os.path.join(tree.root, "out", "p.json"), "w") as f:
            f.write("not json")
        self.assertEqual(tree.run()[0], 2)

    def test_only_holds_the_targets_that_it_names(self):
        tree = Tree(self, {"p": target(), "q": target()}, {"p": result(mutant("KILLED", 4))})
        code, out, _ = tree.run("--only", "p")
        self.assertEqual(code, 0)
        self.assertIn("| p |", out)
        self.assertNotIn("| q |", out)
        self.assertEqual(tree.run("--only", "nope")[0], 2)

    def test_the_report_is_written_where_it_is_asked_for(self):
        tree = Tree(self, {"p": target()}, {"p": result(mutant("KILLED", 4))})
        path = os.path.join(tree.root, "report.md")
        _, out, _ = tree.run("--markdown", path)
        with open(path) as f:
            self.assertEqual(f.read(), out)

    def test_the_targets_of_the_repository_are_well_formed(self):
        with open(os.path.join(HERE, "targets.json")) as f:
            targets = json.load(f)["targets"]
        self.assertTrue(targets)
        root = os.path.abspath(os.path.join(HERE, "..", ".."))
        for name, t in targets.items():
            self.assertTrue(os.path.isdir(os.path.join(root, t["package"])), name)
            self.assertTrue(0 <= t.get("efficacy", 0) <= 100 and 0 <= t.get("coverage", 0) <= 100, name)
            for a in t.get("accepted", []):
                self.assertTrue(a.get("reason", "").strip(), "%s: an accepted mutant needs its reason: %s" % (name, a))
                self.assertTrue(os.path.isfile(os.path.join(root, t["package"], a["file"])), "%s: %s" % (name, a["file"]))
                with open(os.path.join(root, t["package"], a["file"]), encoding="utf-8") as f:
                    lines = [ln.strip() for ln in f.read().split("\n")]
                self.assertIn(a["code"], lines, "%s: the line of an accepted mutant is not in %s any more: %s" % (name, a["file"], a["code"]))
            if "only" in t:
                self.assertTrue(os.path.isfile(os.path.join(root, t["package"], t["only"])), name)


if __name__ == "__main__":
    unittest.main()
