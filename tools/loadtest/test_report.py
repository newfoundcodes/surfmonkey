"""Tests of report.py, which need no server and no k6.

    python3 -I -m unittest discover -s tools/loadtest -p 'test_*.py'
"""
import datetime
import importlib.util
import json
import os
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("report", os.path.join(HERE, "report.py"))
report = importlib.util.module_from_spec(spec)
spec.loader.exec_module(report)


def trend(med, p95, p99):
    return {"avg": med, "min": 1, "med": med, "p(90)": p95 - 1, "p(95)": p95, "p(99)": p99, "max": p99 + 5}


def summary(flat=True):
    metrics = {}

    def put(name, values):
        metrics[name] = values if flat else {"type": "x", "contains": "y", "values": values}

    for name, count, rate, med, p95, p99, failed in [
        ("health", 7500, 499.6, 2, 5, 9, 0),
        ("screenshot", 120, 4.0, 980, 1400, 1900, 0),
        ("pdf", 90, 3.0, 1300, 1900, 2500, 0.01),
        ("content", 150, 5.0, 790, 1100, 1500, 0),
        ("session", 40, 1.3, 2900, 4100, 5200, 0),
        ("mixed", 200, 6.6, 1200, 2000, 2600, 0),
    ]:
        put(f"iterations{{scenario:{name}}}", {"count": count, "rate": rate})
        put(f"http_req_duration{{scenario:{name}}}", trend(med, p95, p99))
        put(f"http_req_failed{{scenario:{name}}}", {"value": failed, "passes": 0, "fails": 0})
        put(f"checks{{scenario:{name}}}", {"passes": count * 2, "fails": 0, "value": 1})
    put("session_flow_ms", trend(2900, 4100, 5200))
    return {"metrics": metrics}


INFO = {"version": {"version": "1.4.0", "commit": "0123456789abcdef"}, "browser": {"product": "HeadlessChrome/153.0.7390.0", "source": "system", "instances": 2}}


class Report(unittest.TestCase):
    def test_both_shapes_of_the_summary_read_alike(self):
        self.assertEqual(report.scenario(summary(True), "screenshot"), report.scenario(summary(False), "screenshot"))
        row = report.scenario(summary(), "pdf")
        self.assertEqual((row["iterations"], row["perSecond"], row["p50"], row["p95"], row["p99"], row["failedRequests"]), (90, 3.0, 1300, 1900, 2500, 0.01))

    def test_throughput_is_over_the_time_of_the_scenario_not_of_the_whole_test(self):
        # k6 exports a rate over the whole run, in which the scenarios follow one another; whatever it says is ignored.
        s = summary()
        s["metrics"]["iterations{scenario:pdf}"]["rate"] = 0.4
        self.assertEqual(report.scenario(s, "pdf", 30)["perSecond"], 3.0)
        self.assertEqual(report.scenario(s, "pdf", 5)["perSecond"], 18.0)
        # the health check runs for 15 seconds at most, and for a shorter run as long as the others
        self.assertEqual(report.scenario(s, "health", 30)["perSecond"], 500.0)
        self.assertEqual(report.scenario(s, "health", 5)["perSecond"], 1500.0)

    def test_a_flow_is_timed_as_a_whole(self):
        row = report.scenario(summary(), "session")
        self.assertEqual((row["p50"], row["p95"]), (2900, 4100))

    def test_a_scenario_that_did_not_run_has_no_row(self):
        s = summary()
        del s["metrics"]["iterations{scenario:pdf}"]
        self.assertIsNone(report.scenario(s, "pdf"))
        self.assertNotIn("pdf", report.build(s, INFO, "baseline", 4, "k6 v1.4.0")["scenarios"])

    def test_the_table_says_what_each_row_is_and_how_it_was_measured(self):
        text = report.markdown(report.build(summary(), INFO, "baseline", 4, "k6 v1.4.0"))
        self.assertEqual(text.splitlines()[0], "### v1.4.0")
        self.assertTrue(text.splitlines()[2].startswith("Chrome/153.0.7390.0 (system), linux/"), text.splitlines()[2])
        self.assertTrue(text.splitlines()[2].endswith("; measured on " + datetime.date.today().isoformat() + "."), text.splitlines()[2])
        self.assertIn("| `GET /health`, offered at 500 requests/s | 500/s | 2 ms | 5 ms | 9 ms | 0.0 % |", text)
        self.assertIn("| `POST /api/v1/screenshot`, JPEG of the fixture article, 4 callers | 4.0/s | 980 ms | 1.4 s".replace("1.4 s", "1400 ms"), text)
        self.assertIn("20 % content, 8 callers | 6.7/s", text)  # the mixed run has twice the callers
        self.assertIn("| 1.0 % |", text)  # failed requests are shown
        self.assertIn("Measured with k6 v1.4.0", text)
        self.assertNotIn("mean nothing", text)

    def test_the_note_gives_the_length_that_was_run(self):
        self.assertIn("for 5 seconds after a warm-up", report.markdown(report.build(summary(), INFO, "smoke", 4, "k6", 5)))
        self.assertIn("for 30 seconds after a warm-up", report.markdown(report.build(summary(), INFO, "baseline", 4, "k6")))

    def test_a_smoke_run_says_that_it_means_nothing(self):
        self.assertIn("mean nothing", report.markdown(report.build(summary(), INFO, "smoke", 4, "k6")))

    def test_long_latencies_are_in_seconds(self):
        self.assertEqual(report.ms(999.6), "1000 ms")
        self.assertEqual(report.ms(12500), "12.5 s")


class Docs(unittest.TestCase):
    def page(self, inside=""):
        f = tempfile.NamedTemporaryFile("w", suffix=".md", delete=False, encoding="utf-8")
        f.write(f"before\n\n{report.START}\n{inside}\n{report.END}\n\nafter\n")
        f.close()
        self.addCleanup(os.unlink, f.name)
        return f.name

    def section(self, version, date="2026-11-26"):
        r = report.build(summary(), dict(INFO, version={"version": version}), "baseline", 4, "k6 v1.4.0")
        r["date"] = date
        return report.markdown(r)

    def read(self, path):
        with open(path, encoding="utf-8") as f:
            return f.read()

    def versions(self, text):
        return [line for line in text.splitlines() if line.startswith("### ")]

    def test_the_newest_release_goes_first_and_the_text_around_stays(self):
        path = self.page()
        for v in ("1.4.0", "1.5.0"):
            report.update_docs(path, self.section(v))
        text = self.read(path)
        self.assertEqual(self.versions(text), ["### v1.5.0", "### v1.4.0"])
        self.assertTrue(text.startswith("before\n\n" + report.START) and text.endswith(report.END + "\n\nafter\n"))

    def test_what_is_not_a_release_is_called_unreleased(self):
        for version in ("0.0.0-20261126115119-8d603291fc92+dirty", "0.0.0-20261126115119-8d603291fc92", "0.0.0-dev", "", "main", "v1.4"):
            self.assertEqual(report.release_name(version), "Unreleased", version)
        for version, name in (("1.4.0", "v1.4.0"), ("v1.4.0", "v1.4.0"), ("1.4.0-rc.1", "v1.4.0-rc.1"), ("v10.20.30", "v10.20.30")):
            self.assertEqual(report.release_name(version), name, version)

    def test_a_release_replaces_the_numbers_of_the_build_before_it(self):
        path = self.page()
        report.update_docs(path, self.section("0.0.0-20261126115119-8d603291fc92+dirty"))
        report.update_docs(path, self.section("0.0.0-20261127000000-aaaaaaaaaaaa"))
        self.assertEqual(self.versions(self.read(path)), ["### Unreleased"])  # the newer build, not both
        report.update_docs(path, self.section("1.0.0"))
        self.assertEqual(self.versions(self.read(path)), ["### v1.0.0"])

    def test_a_release_that_is_in_the_page_is_replaced_not_added(self):
        path = self.page()
        report.update_docs(path, self.section("1.4.0", "2026-01-01"))
        report.update_docs(path, self.section("1.4.0", "2026-02-02"))
        text = self.read(path)
        self.assertEqual(self.versions(text), ["### v1.4.0"])
        self.assertIn("2026-02-02", text)
        self.assertNotIn("2026-01-01", text)

    def test_only_the_latest_releases_are_kept(self):
        path = self.page()
        for i in range(report.KEEP + 3):
            report.update_docs(path, self.section(f"1.{i}.0"))
        self.assertEqual(len(self.versions(self.read(path))), report.KEEP)
        self.assertEqual(self.versions(self.read(path))[0], f"### v1.{report.KEEP + 2}.0")

    def test_a_page_without_the_markers_is_an_error(self):
        f = tempfile.NamedTemporaryFile("w", suffix=".md", delete=False)
        f.write("nothing here")
        f.close()
        self.addCleanup(os.unlink, f.name)
        with self.assertRaises(SystemExit):
            report.update_docs(f.name, self.section("1.0.0"))

    def test_the_command_line_writes_both_files_and_refuses_to_publish_a_smoke_run(self):
        with tempfile.TemporaryDirectory() as d:
            paths = {k: os.path.join(d, k) for k in ("summary.json", "info.json", "out.json", "out.md")}
            def write(name, data):
                with open(paths[name], "w", encoding="utf-8") as f:
                    json.dump(data, f)

            def read(name):
                with open(paths[name], encoding="utf-8") as f:
                    return f.read()

            write("summary.json", summary())
            write("info.json", INFO)
            args = ["--summary", paths["summary.json"], "--info", paths["info.json"], "--json", paths["out.json"], "--markdown", paths["out.md"]]
            self.assertEqual(report.main(args), 0)
            self.assertEqual(json.loads(read("out.json"))["machine"]["version"], "1.4.0")
            self.assertIn("| Scenario |", read("out.md"))
            self.assertEqual(report.main(args + ["--profile", "smoke", "--update-docs", self.page()]), 1)
            write("summary.json", {"metrics": {}})
            self.assertEqual(report.main(args), 1)


if __name__ == "__main__":
    unittest.main()
