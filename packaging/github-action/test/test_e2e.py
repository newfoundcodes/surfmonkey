"""End to end, with the real Surfmonkey binary and a real browser.

The binary is wrapped in a release archive and served by a stand-in for GitHub, and then the action is run
the way a workflow runs it: install, start, and the tasks against a small web page that the test changes.

    SURFMONKEY_E2E_BINARY=/path/to/surfmonkey python3 -m unittest discover -s test

A release binary has its browser inside it. A binary built from source does not: also set
SURFMONKEY_E2E_ARGS="--browser.source system" and have Chrome installed (SURFMONKEY_BROWSER_PATH points at one).
Without SURFMONKEY_E2E_BINARY these tests are skipped.
"""

from __future__ import annotations

import hashlib
import http.server
import json
import os
import struct
import tarfile
import tempfile
import threading
import unittest
from pathlib import Path

from support import FakeGitHub, action, runner, working_directory

BINARY = os.environ.get("SURFMONKEY_E2E_BINARY", "")

PAGE = """<!doctype html><html><head><meta charset="utf-8"><title>Fixture</title>
<style>body {{ margin: 0; font: 20px sans-serif; background: {background}; color: #123; }} h1 {{ margin: 24px; }} .box {{ margin: 24px; width: 160px; height: 90px; background: #2a6; }}</style>
</head><body><h1>{heading}</h1><div class="box"></div></body></html>"""


class Site:
    """The page under test, which the tests change."""

    def __init__(self) -> None:
        self.heading = "Hello"
        self.background = "#fff"
        outer = self

        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_args) -> None:
                pass

            def do_GET(self) -> None:
                body = PAGE.format(heading=outer.heading, background=outer.background).encode()
                self.send_response(200)
                self.send_header("Content-Type", "text/html; charset=utf-8")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.url = f"http://127.0.0.1:{self.server.server_address[1]}/"
        threading.Thread(target=self.server.serve_forever, kwargs={"poll_interval": 0.05}, daemon=True).start()

    def close(self) -> None:
        self.server.shutdown()
        self.server.server_close()


def release_archive(binary: Path, destination: Path) -> bytes:
    """A tar.gz like the release workflow's, with just the binary in it."""
    with tarfile.open(destination, "w:gz", compresslevel=1) as tar:
        tar.add(binary, arcname="surfmonkey")
    return destination.read_bytes()


def png_width(path: Path) -> int:
    data = path.read_bytes()
    assert data[:8] == b"\x89PNG\r\n\x1a\n", f"{path} is not a PNG"
    return struct.unpack(">I", data[16:20])[0]


@unittest.skipUnless(BINARY, "set SURFMONKEY_E2E_BINARY to run the end-to-end tests")
class EndToEnd(unittest.TestCase):
    state = None
    github = None
    site = None
    work = None
    cwd = None
    pid = 0
    url = ""

    @classmethod
    def setUpClass(cls) -> None:
        cls.runner_cm = runner()
        cls.state = cls.runner_cm.__enter__()
        for name in ("RUNNER_OS", "RUNNER_ARCH"):
            os.environ.pop(name, None)  # this machine, whatever it is
        slug = action.platform_slug()
        cls.work = Path(tempfile.mkdtemp(dir=cls.state.root))
        archive = release_archive(Path(BINARY), cls.work / "release.tar.gz")
        cls.github = FakeGitHub().__enter__()
        name = action.archive_name("9.9.9", slug)
        cls.github.assets[("v9.9.9", name)] = archive
        cls.github.assets[("v9.9.9", "SHA256SUMS")] = f"{hashlib.sha256(archive).hexdigest()}  {name}\n".encode()
        cls.github.latest = "9.9.9"
        cls.site = Site()
        cls.cwd = working_directory(cls.work)
        cls.cwd.__enter__()

        cls.state.inputs(server_url=cls.github.url, port="0", args=os.environ.get("SURFMONKEY_E2E_ARGS", ""), startup_timeout="180")
        assert action.install() == 0
        cls.state.inputs(binary_path=cls.state.outputs()["binary"])
        assert action.start() == 0
        outputs = cls.state.outputs()
        cls.pid = int(outputs["pid"])
        cls.url = outputs["url"]
        os.environ["SURFMONKEY_URL"] = cls.url

    @classmethod
    def tearDownClass(cls) -> None:
        if cls.pid:
            try:
                os.kill(cls.pid, 15)
                os.waitpid(cls.pid, 0)
            except (OSError, ChildProcessError):
                pass
        if cls.site:
            cls.site.close()
        if cls.cwd:
            cls.cwd.__exit__(None, None, None)
        if cls.github:
            cls.github.__exit__(None, None, None)
        cls.runner_cm.__exit__(None, None, None)

    def run_task(self, **inputs) -> dict:
        """Runs the task and returns its report, whether or not it failed."""
        self.state.clear_inputs()
        defaults = {"pages": f"home={self.site.url}", "options": json.dumps({"viewport": {"width": 400, "height": 300}})}
        self.state.inputs(**{**defaults, **inputs})
        try:
            action.run()
        except action.ActionError:
            pass
        return json.loads((self.work / "surfmonkey-output" / "report.json").read_text())

    def test_00_the_release_was_installed_and_the_server_runs_its_embedded_browser(self) -> None:
        out = self.state.outputs()
        self.assertEqual(out["version"], "9.9.9")
        self.assertEqual(self.github.downloads(), 2)
        health = action.fetch_json(self.url + "/health")
        self.assertEqual(health["status"], "ok")
        if "--browser.source" not in os.environ.get("SURFMONKEY_E2E_ARGS", ""):
            self.assertEqual(health["browser"]["source"], "bundled")
        self.assertEqual(self.state.exported()["SURFMONKEY_URL"], self.url)

    def test_10_a_screenshot_of_a_page(self) -> None:
        report = self.run_task(task="screenshot")
        self.assertEqual(report["failed"], 0)
        self.assertEqual(png_width(self.work / "surfmonkey-output" / "home.png"), 400)

    def test_20_a_pdf_of_a_page(self) -> None:
        report = self.run_task(task="pdf", options="{}")
        self.assertEqual(report["failed"], 0)
        data = (self.work / "surfmonkey-output" / "home.pdf").read_bytes()
        self.assertTrue(data.startswith(b"%PDF-"))
        self.assertGreater(len(data), 1000)

    def test_30_visual_regression_from_a_missing_baseline_to_a_changed_page_and_back(self) -> None:
        baselines = self.work / "baselines"
        common = {"task": "visual-regression", "baseline_dir": str(baselines)}

        report = self.run_task(**common)
        self.assertEqual([p["status"] for p in report["pages"]], ["missing"], "no baseline yet")

        report = self.run_task(update_baselines="true", **common)
        self.assertEqual([p["status"] for p in report["pages"]], ["created"])
        self.assertEqual(png_width(baselines / "home.png"), 400)

        report = self.run_task(**common)
        self.assertEqual([p["status"] for p in report["pages"]], ["passed"])
        self.assertEqual(report["pages"][0]["diffPixels"], 0)

        self.site.heading = "Hello, world"
        self.site.background = "#eef"
        report = self.run_task(**common)
        page = report["pages"][0]
        self.assertEqual(page["status"], "changed")
        self.assertGreater(page["diffPercent"], 0.5)
        self.assertEqual(png_width(self.work / "surfmonkey-output" / "home.diff.png"), 400)
        self.assertEqual(self.state.outputs()["failed"], "1")

        report = self.run_task(max_diff_percent="100", **common)
        self.assertEqual([p["status"] for p in report["pages"]], ["passed"], "allowed by max-diff-percent")

        self.site.heading, self.site.background = "Hello", "#fff"
        report = self.run_task(**common)
        self.assertEqual([p["status"] for p in report["pages"]], ["passed"], "back to the baseline")

    def test_40_a_page_the_server_may_not_open_fails_with_the_servers_reason(self) -> None:
        self.state.clear_inputs()
        self.state.inputs(task="screenshot", pages="nope=file:///etc/passwd")
        with self.assertRaises(action.ActionError):
            action.run()  # not an http(s) URL: refused before anything is sent
        report = self.run_task(task="screenshot", pages="blocked=http://169.254.169.254/latest/meta-data/", options="{}")
        self.assertEqual(report["pages"][0]["status"], "error")
        self.assertTrue(report["pages"][0]["detail"], "the server's reason is in the report")


if __name__ == "__main__":
    unittest.main()
