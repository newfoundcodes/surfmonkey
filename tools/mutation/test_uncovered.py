"""Tests of uncovered.py, which need neither gremlins nor Go.

    python3 -I -m unittest discover -s tools/mutation -p 'test_*.py'
"""
import importlib.util
import io
import os
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("uncovered", os.path.join(HERE, "uncovered.py"))
uncovered = importlib.util.module_from_spec(spec)
spec.loader.exec_module(uncovered)

SOURCE = """package p

func Kind(n int) string {
	switch {
	case n == 1:
		return "one"
	case n >= 5 && n < 9:
		return "some"
	}
	i := 0
	i++
	return string(rune(n + i - -1))
}
"""


class MutateTest(unittest.TestCase):
    def test_each_kind_changes_the_operator_at_the_column(self):
        for line, column, kind, want, what in [
            ("\tcase n == 1:", 9, "CONDITIONALS_NEGATION", "\tcase n != 1:", "== -> !="),
            ("\tcase n >= 5 && n < 9:", 9, "CONDITIONALS_NEGATION", "\tcase n < 5 && n < 9:", ">= -> <"),
            ("\tcase n >= 5 && n < 9:", 9, "CONDITIONALS_BOUNDARY", "\tcase n > 5 && n < 9:", ">= -> >"),
            ("\tcase n >= 5 && n < 9:", 19, "CONDITIONALS_BOUNDARY", "\tcase n >= 5 && n <= 9:", "< -> <="),
            ("\tcase n >= 5 && n < 9:", 19, "CONDITIONALS_NEGATION", "\tcase n >= 5 && n >= 9:", "< -> >="),
            ("\treturn a + b", 11, "ARITHMETIC_BASE", "\treturn a - b", "+ -> -"),
            ("\treturn a / b", 11, "ARITHMETIC_BASE", "\treturn a * b", "/ -> *"),
            ("\ti++", 3, "INCREMENT_DECREMENT", "\ti--", "++ -> --"),
            ("\tstarPx, starSx := -1, -1", 24, "INVERT_NEGATIVES", "\tstarPx, starSx := -1, 1", "- -> (removed)"),
        ]:
            self.assertEqual(uncovered.mutate(line, column, kind), (want, what), (line, column, kind))

    def test_a_column_that_is_not_an_operator_of_the_kind_is_not_changed(self):
        self.assertIsNone(uncovered.mutate("\tcase n == 1:", 7, "CONDITIONALS_NEGATION"))  # the n
        self.assertIsNone(uncovered.mutate("\tcase n == 1:", 9, "ARITHMETIC_BASE"))  # an operator of another kind
        self.assertIsNone(uncovered.mutate("\tcase n == 1:", 9, "SOMETHING_ELSE"))
        self.assertIsNone(uncovered.mutate("\tcase n == 1:", 0, "CONDITIONALS_NEGATION"))
        self.assertIsNone(uncovered.mutate("x", 99, "CONDITIONALS_NEGATION"))

    def test_the_column_counts_bytes_the_way_go_does(self):
        line = '\ts := "é" + x'  # é is two bytes, so the plus is at byte 12 and at character 11
        self.assertEqual(uncovered.mutate(line, 12, "ARITHMETIC_BASE")[0], '\ts := "é" - x')
        self.assertIsNone(uncovered.mutate(line, 11, "ARITHMETIC_BASE"))


class RunTest(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.TemporaryDirectory()
        self.addCleanup(self.dir.cleanup)
        os.makedirs(os.path.join(self.dir.name, "internal", "p"))
        self.path = os.path.join(self.dir.name, "internal", "p", "p.go")
        with open(self.path, "w") as f:
            f.write(SOURCE)
        self.targets = {"p": {"package": "./internal/p", "only": "p.go", "tests": "^TestKind"}}
        self.result = {"files": [{"file_name": "p.go", "mutations": [
            {"type": "CONDITIONALS_NEGATION", "status": "NOT COVERED", "line": 5, "column": 9},
            {"type": "CONDITIONALS_BOUNDARY", "status": "NOT COVERED", "line": 7, "column": 9},
            {"type": "CONDITIONALS_BOUNDARY", "status": "KILLED", "line": 7, "column": 19},
            {"type": "ARITHMETIC_BASE", "status": "NOT COVERED", "line": 5, "column": 2},
        ]}, {"file_name": "other.go", "mutations": [
            {"type": "CONDITIONALS_NEGATION", "status": "NOT COVERED", "line": 1, "column": 1},
        ]}]}

    def read(self):
        with open(self.path) as f:
            return f.read()

    def run_with(self, runner):
        out = io.StringIO()
        lived = uncovered.run(self.targets, "p", self.result, self.dir.name, runner=runner, out=out)
        return lived, out.getvalue()

    def test_a_change_that_the_tests_notice_is_killed_and_the_file_is_as_it_was(self):
        seen = []

        def runner(root, package, tests):
            seen.append((package, tests, self.read()))
            return 1

        lived, out = self.run_with(runner)
        self.assertEqual(lived, 0)
        self.assertEqual(self.read(), SOURCE)
        self.assertEqual([(p, t) for p, t, _ in seen], [("./internal/p", "^TestKind")] * 2)
        self.assertIn("case n != 1:", seen[0][2])
        self.assertIn("case n > 5 && n < 9:", seen[1][2])
        self.assertEqual(out.count("KILLED"), 2)
        self.assertIn("SKIPPED", out)  # the arithmetic change of line 5 has no operator at its column
        self.assertNotIn("other.go", out)  # only the file of the target

    def test_a_change_that_the_tests_do_not_notice_lives_and_is_counted(self):
        lived, out = self.run_with(lambda root, package, tests: 0 if "n > 5" in self.read() else 1)
        self.assertEqual(lived, 1)
        self.assertIn("LIVED internal/p/p.go:7:9 CONDITIONALS_BOUNDARY (>= -> >)", out)
        self.assertEqual(self.read(), SOURCE)

    def test_the_file_is_put_back_when_the_run_is_interrupted(self):
        def runner(root, package, tests):
            raise KeyboardInterrupt

        with self.assertRaises(KeyboardInterrupt):
            self.run_with(runner)
        self.assertEqual(self.read(), SOURCE)

    def test_only_what_was_not_covered_is_tried(self):
        self.assertEqual(sorted(uncovered.uncovered(self.result, "p.go")), [
            ("p.go", 5, 2, "ARITHMETIC_BASE"), ("p.go", 5, 9, "CONDITIONALS_NEGATION"), ("p.go", 7, 9, "CONDITIONALS_BOUNDARY")])
        self.assertEqual(len(list(uncovered.uncovered(self.result))), 4)


if __name__ == "__main__":
    unittest.main()
