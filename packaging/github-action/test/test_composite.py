"""action.yml run as a whole: the steps in order, with the environment, outputs and conditions of a runner.

test/composite.py plays the runner (the real one only exists on GitHub, where .github/workflows/github-action.yml
runs the same action for real). Needs PyYAML, and for the last test a binary: see test_e2e.py.
"""

from __future__ import annotations

import json
import os
import signal
import tempfile
import textwrap
import unittest
from pathlib import Path

try:
    import composite
except ImportError:  # no PyYAML
    composite = None

from support import action, runner

BINARY = os.environ.get("SURFMONKEY_E2E_BINARY", "")

# Enough of a Surfmonkey for the action: `version` and a /health that answers on --server.port.
FAKE = textwrap.dedent(
    """\
    #!/usr/bin/env python3
    import http.server, json, sys
    args = sys.argv[1:]
    if args[:1] == ["version"]:
        print("surfmonkey 1.2.3 (fake)"); sys.exit(0)
    port = int(args[args.index("--server.port") + 1])
    print("fake server log line", flush=True)
    class H(http.server.BaseHTTPRequestHandler):
        def log_message(self, *a): pass
        def do_GET(self):
            body = json.dumps({"status": "ok", "version": "1.2.3", "browser": {"product": "HeadlessChrome/1", "source": "bundled", "sandbox": False}}).encode()
            self.send_response(200); self.send_header("Content-Length", str(len(body))); self.end_headers(); self.wfile.write(body)
    http.server.HTTPServer(("127.0.0.1", port), H).serve_forever()
    """
)


@unittest.skipIf(composite is None, "PyYAML is not installed")
class Composite(unittest.TestCase):
    def setUp(self) -> None:
        self.pids = []
        self.directory = tempfile.TemporaryDirectory()
        # The action resolves the binary that it is given, and on macOS the temporary directory is a link.
        self.root = Path(self.directory.name).resolve()
        self.fake = self.root / "bin" / "surfmonkey"
        self.fake.parent.mkdir()
        self.fake.write_text(FAKE)
        self.fake.chmod(0o755)
        self.work = self.root / "work"
        self.work.mkdir()
        self.env = {key: value for key, value in os.environ.items() if not key.startswith(("INPUT_", "SURFMONKEY_"))}
        self.env["RUNNER_TEMP"] = str(self.root / "temp")
        (self.root / "temp").mkdir()

    def tearDown(self) -> None:
        for pid in self.pids:
            try:
                os.kill(pid, signal.SIGTERM)
                os.waitpid(pid, 0)
            except (OSError, ChildProcessError):
                pass
        self.directory.cleanup()

    def act(self, **inputs):
        result = composite.run_action({k.replace("_", "-"): v for k, v in inputs.items()}, self.work, base_env=self.env)
        pid = result.steps.get("start", {}).get("pid")
        if pid:
            self.pids.append(int(pid))
        return result

    def test_install_start_and_the_outputs_that_connect_them(self) -> None:
        result = self.act(binary=str(self.fake), port="0")
        self.assertFalse(result.failed, result.text())
        self.assertEqual(
            result.outcomes,
            {
                "Check the runner": "skipped",
                "Install Surfmonkey": "success",
                "Start the server": "success",
                "Run none": "skipped",
                "Upload the results": "skipped",
                "Show the server log": "skipped",
            },
        )
        self.assertEqual(result.steps["install"]["binary"], str(self.fake))
        url = result.steps["start"]["url"]
        self.assertEqual(action.fetch_json(url + "/health")["status"], "ok")
        self.assertEqual(result.env["SURFMONKEY_URL"], url)
        self.assertIn(str(self.fake.parent), result.path)

    def test_windows_is_stopped_at_the_first_step_with_a_way_out(self) -> None:
        result = composite.run_action({"binary": str(self.fake)}, self.work, base_env=self.env, runner_os="Windows")
        self.assertTrue(result.failed)
        self.assertEqual(result.outcomes["Check the runner"], "failure")
        self.assertEqual(result.outcomes["Install Surfmonkey"], "skipped")
        self.assertIn("install the MSI", result.text())

    def test_a_task_that_fails_fails_the_action_and_shows_the_servers_log(self) -> None:
        result = self.act(binary=str(self.fake), port="0", task="screenshot", pages="home=http://localhost:3000/")
        self.assertTrue(result.failed)
        self.assertEqual(result.outcomes["Run screenshot"], "failure")
        self.assertEqual(result.outcomes["Upload the results"], "skipped", "the upload is a step of another action, which is not run here")
        self.assertEqual(result.outcomes["Show the server log"], "success")
        self.assertIn("Surfmonkey server log", result.text())
        self.assertIn("fake server log line", result.text())
        self.assertEqual(result.steps["task"]["failed"], "1")

    def test_a_task_without_pages_stops_before_calling_the_server(self) -> None:
        result = self.act(binary=str(self.fake), port="0", task="pdf")
        self.assertEqual(result.outcomes["Run pdf"], "failure")
        self.assertIn("pages is empty", result.text())

    def test_the_key_reaches_the_server_and_the_task_but_not_the_log(self) -> None:
        result = self.act(binary=str(self.fake), port="0", api_key="k-very-secret")
        self.assertEqual(result.env["SURFMONKEY_API_KEY"], "k-very-secret")
        self.assertIn("::add-mask::k-very-secret", result.text())
        self.assertNotIn("k-very-secret", result.text().replace("::add-mask::k-very-secret", ""))


@unittest.skipIf(composite is None or not BINARY, "needs PyYAML and SURFMONKEY_E2E_BINARY")
class CompositeWithTheRealBinary(unittest.TestCase):
    def test_a_visual_regression_through_every_step_of_action_yml(self) -> None:
        from test_e2e import Site

        site = Site()
        directory = tempfile.TemporaryDirectory()
        pids = []
        try:
            work = Path(directory.name)
            env = {key: value for key, value in os.environ.items() if not key.startswith(("INPUT_", "SURFMONKEY_"))}
            common = {
                "binary": BINARY,
                "port": "0",
                "args": os.environ.get("SURFMONKEY_E2E_ARGS", ""),
                "task": "visual-regression",
                "pages": f"home={site.url}",
                "options": json.dumps({"viewport": {"width": 400, "height": 300}}),
                "startup-timeout": "180",
            }
            first = composite.run_action({**common, "update-baselines": "true"}, work, base_env=env)
            pids.append(int(first.steps["start"]["pid"]))
            self.assertFalse(first.failed, first.text())
            self.assertTrue((work / ".surfmonkey" / "baselines" / "home.png").is_file())

            second = composite.run_action(common, work, base_env=env)
            pids.append(int(second.steps["start"]["pid"]))
            self.assertFalse(second.failed, second.text())
            self.assertEqual(second.steps["task"]["failed"], "0")
            self.assertTrue(Path(second.steps["task"]["report"]).is_file())
            self.assertIn("1 of 1 pages are fine", second.summary)

            site.heading = "Something else entirely, in a longer line"
            third = composite.run_action(common, work, base_env=env)
            pids.append(int(third.steps["start"]["pid"]))
            self.assertTrue(third.failed)
            self.assertEqual(third.steps["task"]["failed"], "1")
            self.assertEqual(third.outcomes["Show the server log"], "success")
            self.assertTrue((work / "surfmonkey-output" / "home.diff.png").is_file())
        finally:
            for pid in pids:
                try:
                    os.kill(pid, signal.SIGTERM)
                    os.waitpid(pid, 0)
                except (OSError, ChildProcessError):
                    pass
            site.close()
            directory.cleanup()


if __name__ == "__main__":
    unittest.main()
