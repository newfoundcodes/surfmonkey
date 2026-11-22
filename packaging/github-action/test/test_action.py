"""Unit tests of the action's logic: what it installs, how it starts a server and what it does with the answers.

Run them with `python3 -m unittest discover -s test` from the folder of the action. Nothing here needs a
browser or a network: GitHub and Surfmonkey are small servers on localhost (support.py); test_e2e.py runs the
same flows with the real binary.
"""

from __future__ import annotations

import base64
import json
import os
import re
import stat
import subprocess
import sys
import tempfile
import textwrap
import unittest
from pathlib import Path

from support import PNG, FakeGitHub, FakeSurfmonkey, action, json_response, make_archive, runner, working_directory

FAKE_BINARY = b"#!/bin/sh\necho 'surfmonkey 1.2.3 (fake)'\n"


class Versions(unittest.TestCase):
    def test_a_version_is_read_with_or_without_the_v(self) -> None:
        self.assertEqual(action.normalize_version("1.2.3"), "1.2.3")
        self.assertEqual(action.normalize_version("v1.2.3"), "1.2.3")
        self.assertEqual(action.normalize_version("v1.2.3-rc.1"), "1.2.3-rc.1")

    def test_latest_and_nothing_mean_the_newest(self) -> None:
        self.assertIsNone(action.normalize_version("latest"))
        self.assertIsNone(action.normalize_version(""))

    def test_anything_else_is_refused(self) -> None:
        for text in ("1.2", "main", "1.2.3/../x", "v1.2.3 ; rm -rf /", "../1.2.3"):
            with self.assertRaises(action.ActionError, msg=text):
                action.normalize_version(text)

    def test_the_archive_is_named_like_the_release_workflow_names_it(self) -> None:
        self.assertEqual(action.archive_name("1.2.3", "linux-amd64"), "surfmonkey-1.2.3-linux-amd64.tar.gz")


class Platforms(unittest.TestCase):
    def test_the_runner_decides(self) -> None:
        self.assertEqual(action.platform_slug("Linux", "X64"), "linux-amd64")
        self.assertEqual(action.platform_slug("Linux", "ARM64"), "linux-arm64")
        self.assertEqual(action.platform_slug("macOS", "X64"), "darwin-amd64")
        self.assertEqual(action.platform_slug("macOS", "ARM64"), "darwin-arm64")

    def test_windows_and_32_bit_runners_are_refused_with_a_way_out(self) -> None:
        for os_name, arch in (("Windows", "X64"), ("Linux", "X86"), ("Linux", "ARM")):
            with self.assertRaises(action.ActionError) as caught:
                action.platform_slug(os_name, arch)
            self.assertIn("install a package", str(caught.exception))


class Checksums(unittest.TestCase):
    def test_the_formats_sha256sum_writes(self) -> None:
        digest = "a" * 64
        other = "b" * 64
        text = f"{digest}  surfmonkey-1.2.3-linux-amd64.tar.gz\n{other} *./surfmonkey-1.2.3-darwin-arm64.tar.gz\nnot a line\n"
        self.assertEqual(
            action.parse_checksums(text),
            {"surfmonkey-1.2.3-linux-amd64.tar.gz": digest, "surfmonkey-1.2.3-darwin-arm64.tar.gz": other},
        )


class Extraction(unittest.TestCase):
    def test_only_the_executable_is_written_and_it_runs(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            archive = root / "a.tar.gz"
            archive.write_bytes(make_archive({"surfmonkey": FAKE_BINARY, "LICENSE": b"MIT", "man/surfmonkey.1": b".TH"}))
            binary = action.extract_binary(archive, root / "out")
            self.assertEqual(sorted(p.name for p in (root / "out").iterdir()), ["surfmonkey"])
            self.assertTrue(os.access(binary, os.X_OK))
            self.assertIn("1.2.3", action.binary_version(binary))

    def test_a_name_that_only_ends_like_the_executable_is_not_it(self) -> None:
        self.assertEqual(action.parse_checksums("a" * 64 + "  ...x.tar.gz\n"), {"...x.tar.gz": "a" * 64})

    def test_a_member_that_climbs_out_is_never_written(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            archive = root / "a.tar.gz"
            archive.write_bytes(make_archive({"../surfmonkey": b"evil", "surfmonkey": FAKE_BINARY}))
            action.extract_binary(archive, root / "out" / "bin")
            self.assertFalse((root / "out" / "surfmonkey").exists())
            self.assertEqual((root / "out" / "bin" / "surfmonkey").read_bytes(), FAKE_BINARY)

    def test_an_archive_without_the_executable_is_refused(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            archive = root / "a.tar.gz"
            archive.write_bytes(make_archive({"LICENSE": b"MIT"}))
            with self.assertRaises(action.ActionError):
                action.extract_binary(archive, root / "out")


class Install(unittest.TestCase):
    def setUp(self) -> None:
        self.stack = []

    def tearDown(self) -> None:
        for undo in reversed(self.stack):
            undo()

    def enter(self, manager):
        value = manager.__enter__()
        self.stack.append(lambda: manager.__exit__(None, None, None))
        return value

    def setup_release(self, **extra):
        state = self.enter(runner())
        github = self.enter(FakeGitHub())
        github.publish("1.2.3", "linux-amd64", {"surfmonkey": FAKE_BINARY, "LICENSE": b"MIT"})
        state.inputs(server_url=github.url, **extra)
        return state, github

    def test_the_latest_release_is_downloaded_verified_and_put_on_the_path(self) -> None:
        state, github = self.setup_release()
        self.assertEqual(action.install(), 0)
        out = state.outputs()
        self.assertEqual(out["version"], "1.2.3")
        self.assertTrue(Path(out["binary"]).is_file())
        self.assertIn(out["path"], state.files["path"].read_text())
        self.assertEqual(github.downloads(), 2, "SHA256SUMS and the archive")

    def test_a_version_is_fetched_by_its_tag(self) -> None:
        state, github = self.setup_release(version="v1.2.3")
        action.install()
        self.assertFalse(any("/latest" in r for r in github.requests), "no lookup of the latest release")
        self.assertEqual(state.outputs()["version"], "1.2.3")

    def test_a_second_install_reuses_the_first(self) -> None:
        state, github = self.setup_release(version="1.2.3")
        action.install()
        action.install()
        self.assertEqual(github.downloads(), 2)

    def test_a_download_that_does_not_match_the_sums_is_not_installed(self) -> None:
        state, github = self.setup_release(version="1.2.3")
        name = action.archive_name("1.2.3", "linux-amd64")
        github.assets[("v1.2.3", name)] = make_archive({"surfmonkey": b"#!/bin/sh\necho tampered\n"})
        with self.assertRaises(action.ActionError) as caught:
            action.install()
        self.assertIn("checksum", str(caught.exception))
        self.assertFalse((Path(os.environ["RUNNER_TOOL_CACHE"]) / "surfmonkey").exists())

    def test_an_asset_missing_from_the_sums_is_refused(self) -> None:
        state, github = self.setup_release(version="1.2.3")
        github.assets[("v1.2.3", "SHA256SUMS")] = b"0" * 64 + b"  something-else.tar.gz\n"
        with self.assertRaises(action.ActionError) as caught:
            action.install()
        self.assertIn("does not list", str(caught.exception))

    def test_a_release_that_does_not_exist_says_so(self) -> None:
        state, github = self.setup_release(version="9.9.9")
        with self.assertRaises(action.ActionError) as caught:
            action.install()
        self.assertIn("does not exist", str(caught.exception))

    def test_no_release_at_all_is_explained(self) -> None:
        state = self.enter(runner())
        github = self.enter(FakeGitHub())
        state.inputs(server_url=github.url)
        with self.assertRaises(action.ActionError) as caught:
            action.install()
        self.assertIn("no published release", str(caught.exception))

    def test_a_pre_release_is_not_the_latest_but_can_be_asked_for(self) -> None:
        state = self.enter(runner())
        github = self.enter(FakeGitHub())
        github.publish("1.2.3", "linux-amd64", {"surfmonkey": FAKE_BINARY})
        github.publish("1.3.0-rc.1", "linux-amd64", {"surfmonkey": FAKE_BINARY}, latest=False)
        state.inputs(server_url=github.url)
        action.install()
        self.assertEqual(state.outputs()["version"], "1.2.3")
        state.inputs(version="v1.3.0-rc.1")
        action.install()
        self.assertEqual(state.outputs()["version"], "1.3.0-rc.1")

    def test_a_fork_is_installed_from_its_own_releases(self) -> None:
        state = self.enter(runner())
        github = self.enter(FakeGitHub("someone/surfmonkey"))
        github.publish("1.2.3", "linux-amd64", {"surfmonkey": FAKE_BINARY})
        state.inputs(server_url=github.url, repository="someone/surfmonkey")
        action.install()
        self.assertEqual(state.outputs()["version"], "1.2.3")
        state.inputs(repository="not a repository")
        with self.assertRaises(action.ActionError):
            action.install()

    def test_a_binary_of_your_own_is_used_as_it_is(self) -> None:
        state = self.enter(runner())
        own = state.root / "bin" / "surfmonkey"
        own.parent.mkdir()
        own.write_bytes(FAKE_BINARY)
        own.chmod(0o755)
        state.inputs(binary=str(own))
        action.install()
        self.assertEqual(state.outputs()["binary"], str(own.resolve()))
        self.assertEqual(state.outputs()["version"], "")
        state.inputs(binary=str(state.root / "missing"))
        with self.assertRaises(action.ActionError):
            action.install()

    def test_provenance_is_verified_with_gh_when_asked(self) -> None:
        state, github = self.setup_release(version="1.2.3", verify_attestation="true", token="t0ken")
        bindir = state.root / "fakebin"
        bindir.mkdir()
        record = state.root / "gh-args"
        gh = bindir / "gh"
        gh.write_text(f'#!/bin/sh\necho "$@ GH_TOKEN=$GH_TOKEN" > {record}\nexit ${{GH_EXIT:-0}}\n')
        gh.chmod(0o755)
        state.set(PATH=f"{bindir}{os.pathsep}{os.environ['PATH']}")
        action.install()
        called = record.read_text()
        self.assertIn("attestation verify", called)
        self.assertIn("--repo newfoundcodes/surfmonkey", called)
        self.assertIn("surfmonkey-1.2.3-linux-amd64.tar.gz", called)
        self.assertIn("GH_TOKEN=t0ken", called)

        # A failure of gh stops the install, and nothing is left behind to be reused.
        (Path(os.environ["RUNNER_TOOL_CACHE"]) / "surfmonkey" / "1.2.3" / "linux-amd64" / "surfmonkey").unlink()
        state.set(GH_EXIT="1")
        with self.assertRaises(action.ActionError) as caught:
            action.install()
        self.assertIn("did not verify", str(caught.exception))
        self.assertFalse((Path(os.environ["RUNNER_TOOL_CACHE"]) / "surfmonkey" / "1.2.3" / "linux-amd64" / "surfmonkey").exists())


class Pages(unittest.TestCase):
    def test_urls_names_comments_and_blank_lines(self) -> None:
        pages = action.parse_pages(
            textwrap.dedent(
                """
                # the shop
                https://example.com/
                pricing=https://example.com/pricing?plan=pro

                https://example.com/docs/getting-started/
                """
            )
        )
        self.assertEqual([(p.name, p.url) for p in pages], [
            ("example-com", "https://example.com/"),
            ("pricing", "https://example.com/pricing?plan=pro"),
            ("example-com-docs-getting-started", "https://example.com/docs/getting-started/"),
        ])

    def test_a_query_string_is_not_mistaken_for_a_name(self) -> None:
        (page,) = action.parse_pages("https://example.com/?a=b")
        self.assertEqual(page.url, "https://example.com/?a=b")

    def test_the_same_page_twice_gets_two_files(self) -> None:
        pages = action.parse_pages("https://example.com/\nhttps://example.com/\nhome=https://a.test/\nhome=https://b.test/")
        self.assertEqual([p.name for p in pages], ["example-com", "example-com-2", "home", "home-2"])

    def test_a_line_that_is_not_an_http_url_is_refused(self) -> None:
        for line in ("example.com", "file:///etc/passwd", "../x=https://a.test/", "javascript:alert(1)"):
            with self.assertRaises(action.ActionError, msg=line):
                action.parse_pages(line)

    def test_options_are_a_json_object(self) -> None:
        self.assertEqual(action.parse_options(""), {})
        self.assertEqual(action.parse_options('{"fullPage": true}'), {"fullPage": True})
        for text in ("[1]", "{nope", '"x"'):
            with self.assertRaises(action.ActionError, msg=text):
                action.parse_options(text)


class Start(unittest.TestCase):
    SERVER = textwrap.dedent(
        """\
        #!/usr/bin/env python3
        import http.server, json, sys
        args = sys.argv[1:]
        if "--exit" in args:
            print("boom: cannot start"); sys.exit(3)
        port = int(args[args.index("--server.port") + 1])
        class H(http.server.BaseHTTPRequestHandler):
            def log_message(self, *a): pass
            def do_GET(self):
                body = json.dumps({"status": "ok", "version": "1.2.3", "browser": {"product": "HeadlessChrome/1", "source": "bundled", "sandbox": True}, "args": args}).encode()
                self.send_response(200); self.send_header("Content-Length", str(len(body))); self.end_headers(); self.wfile.write(body)
        http.server.HTTPServer(("127.0.0.1", port), H).serve_forever()
        """
    )

    def fake_server(self, state) -> Path:
        path = state.root / "surfmonkey"
        path.write_text(self.SERVER)
        path.chmod(0o755)
        return path

    def test_the_command_is_the_development_profile_on_the_runner_with_the_embedded_browser(self) -> None:
        command = action.server_command(Path("/x/surfmonkey"), "127.0.0.1", 9876, "", "")
        self.assertEqual(command, ["/x/surfmonkey", "serve", "--profile", "development", "--server.host", "127.0.0.1", "--server.port", "9876", "--browser.source", "bundled"])

    def test_a_config_and_extra_flags_come_after_and_so_win(self) -> None:
        command = action.server_command(Path("s"), "0.0.0.0", 1, "c.yaml", '--browser.source system --browser.path "/opt/my chrome"')
        self.assertEqual(command[-6:], ["--config", "c.yaml", "--browser.source", "system", "--browser.path", "/opt/my chrome"])

    def test_the_server_is_started_waited_for_and_announced(self) -> None:
        with runner() as state:
            binary = self.fake_server(state)
            state.inputs(binary_path=str(binary), port="0", api_key="s3cret-key", args="--extra flag")
            try:
                self.assertEqual(action.start(), 0)
                out = state.outputs()
                env = state.exported()
                self.assertEqual(out["url"], env["SURFMONKEY_URL"])
                self.assertEqual(env["SURFMONKEY_API_KEY"], "s3cret-key")
                self.assertEqual(int(out["pid"]), int(env["SURFMONKEY_PID"]))
                health = action.fetch_json(out["url"] + "/health")
                self.assertIn("--extra", health["args"])
                self.assertIn("development", health["args"])
            finally:
                if "pid" in state.outputs():
                    os.kill(int(state.outputs()["pid"]), 15)
                    os.waitpid(int(state.outputs()["pid"]), 0)

    def test_a_server_that_exits_shows_its_log(self) -> None:
        with runner() as state:
            binary = self.fake_server(state)
            state.inputs(binary_path=str(binary), port="0", args="--exit")
            with self.assertRaises(action.ActionError) as caught:
                action.start()
            self.assertIn("exited with status 3", str(caught.exception))
            self.assertIn("boom: cannot start", str(caught.exception))

    def test_bad_inputs_are_explained(self) -> None:
        with runner() as state:
            state.inputs(binary_path=str(self.fake_server(state)), port="http")
            with self.assertRaises(action.ActionError):
                action.start()
            state.inputs(port="70000")
            with self.assertRaises(action.ActionError):
                action.start()


class Tasks(unittest.TestCase):
    def setUp(self) -> None:
        self.stack = []

    def tearDown(self) -> None:
        for undo in reversed(self.stack):
            undo()

    def enter(self, manager):
        value = manager.__enter__()
        self.stack.append(lambda: manager.__exit__(None, None, None))
        return value

    def prepare(self, **inputs):
        state = self.enter(runner())
        server = self.enter(FakeSurfmonkey())
        workdir = Path(tempfile.mkdtemp(dir=state.root))
        self.enter(working_directory(workdir))
        state.set(SURFMONKEY_URL=server.url)
        state.inputs(**inputs)
        return state, server, workdir

    def test_screenshots_are_written_one_file_per_page(self) -> None:
        state, server, workdir = self.prepare(task="screenshot", pages="home=https://example.com/\nhttps://example.com/pricing", options='{"fullPage": true}')
        server.responses["/api/v1/screenshot"] = (200, {"Content-Type": "image/png", "X-Surfmonkey-Status": "200"}, PNG)
        self.assertEqual(action.run(), 0)
        self.assertEqual(sorted(p.name for p in (workdir / "surfmonkey-output").iterdir()), ["example-com-pricing.png", "home.png", "report.json", "report.md"])
        self.assertEqual((workdir / "surfmonkey-output" / "home.png").read_bytes(), PNG)
        self.assertEqual([body for _path, body, _h in server.requests], [{"fullPage": True, "url": "https://example.com/"}, {"fullPage": True, "url": "https://example.com/pricing"}])
        self.assertEqual(state.outputs()["failed"], "0")
        self.assertIn("2 of 2 pages are fine", state.files["summary"].read_text())

    def test_the_key_is_sent_as_a_bearer_token(self) -> None:
        state, server, _ = self.prepare(task="screenshot", pages="https://example.com/")
        state.set(SURFMONKEY_API_KEY="k-123")
        server.responses["/api/v1/screenshot"] = (200, {"Content-Type": "image/png"}, PNG)
        action.run()
        self.assertEqual(server.requests[0][2]["authorization"], "Bearer k-123")

    def test_the_file_extension_follows_what_the_server_sent(self) -> None:
        state, server, workdir = self.prepare(task="screenshot", pages="https://example.com/", options='{"format": "jpeg"}')
        server.responses["/api/v1/screenshot"] = (200, {"Content-Type": "image/jpeg"}, b"\xff\xd8\xff data")
        action.run()
        self.assertTrue((workdir / "surfmonkey-output" / "example-com.jpg").is_file())

    def test_pdfs_are_checked_for_what_they_claim_to_be(self) -> None:
        state, server, workdir = self.prepare(task="pdf", pages="invoice=https://example.com/invoice", options='{"format": "A4"}')
        server.responses["/api/v1/pdf"] = (200, {"Content-Type": "application/pdf"}, b"%PDF-1.7\n...")
        action.run()
        self.assertTrue((workdir / "surfmonkey-output" / "invoice.pdf").is_file())
        server.responses["/api/v1/pdf"] = (200, {"Content-Type": "text/html"}, b"<html>")
        with self.assertRaises(action.ActionError) as caught:
            action.run()
        self.assertIn("1 of 1 pages failed", str(caught.exception))
        report = json.loads((workdir / "surfmonkey-output" / "report.json").read_text())
        self.assertIn("not a pdf", report["pages"][0]["detail"])

    def test_a_server_error_fails_the_page_with_its_reason_and_the_others_still_run(self) -> None:
        state, server, workdir = self.prepare(task="screenshot", pages="a=https://a.test/\nb=https://b.test/")
        problem = json.dumps({"title": "Forbidden", "detail": "host is not in the allowed list", "code": "url_denied"}).encode()
        server.responses["/api/v1/screenshot"] = lambda body: (403, {"Content-Type": "application/problem+json"}, problem) if "a.test" in body["url"] else (200, {"Content-Type": "image/png"}, PNG)
        with self.assertRaises(action.ActionError):
            action.run()
        report = json.loads((workdir / "surfmonkey-output" / "report.json").read_text())
        self.assertEqual([p["status"] for p in report["pages"]], ["error", "passed"])
        self.assertIn("host is not in the allowed list (url_denied)", report["pages"][0]["detail"])
        self.assertEqual(state.outputs()["failed"], "1")

    def baseline(self, workdir: Path, name: str = "home") -> Path:
        path = workdir / ".surfmonkey" / "baselines" / f"{name}.png"
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(PNG)
        return path

    def compare_with(self, server: FakeSurfmonkey, **report) -> None:
        full = {"width": 10, "height": 10, "totalPixels": 100, "diffPixels": 0, "diffPercent": 0, "match": True, "sizeMismatch": False, "afterImage": base64.b64encode(PNG + b"after").decode(), "after": {"status": 200}, **report}
        server.responses["/api/v1/compare"] = json_response(full)

    def test_a_page_that_matches_its_baseline_passes(self) -> None:
        state, server, workdir = self.prepare(task="visual-regression", pages="home=https://example.com/")
        self.baseline(workdir)
        self.compare_with(server)
        self.assertEqual(action.run(), 0)
        path, body, _ = server.requests[0]
        self.assertEqual(path, "/api/v1/compare")
        self.assertEqual(base64.b64decode(body["beforeImage"]), PNG)
        self.assertEqual(body["after"], {"format": "png", "url": "https://example.com/"})
        self.assertEqual((body["threshold"], body["ignoreAntialiasing"], body["includeDiffImage"]), (0.1, True, True))
        self.assertFalse((workdir / "surfmonkey-output" / "home.diff.png").exists())
        self.assertTrue((workdir / "surfmonkey-output" / "home.png").is_file(), "the capture is kept")

    def test_a_difference_fails_the_run_and_keeps_the_diff_image(self) -> None:
        state, server, workdir = self.prepare(task="visual-regression", pages="home=https://example.com/")
        self.baseline(workdir)
        self.compare_with(server, diffPixels=25, diffPercent=25.0, match=False, diffImage=base64.b64encode(PNG + b"diff").decode())
        with self.assertRaises(action.ActionError):
            action.run()
        report = json.loads((workdir / "surfmonkey-output" / "report.json").read_text())
        self.assertEqual(report["pages"][0]["status"], "changed")
        self.assertIn("25.00% of the pixels differ", report["pages"][0]["detail"])
        self.assertEqual((workdir / "surfmonkey-output" / "home.diff.png").read_bytes(), PNG + b"diff")
        self.assertIn("❌ changed", state.files["summary"].read_text())

    def test_a_difference_within_the_allowance_passes(self) -> None:
        state, server, workdir = self.prepare(task="visual-regression", pages="home=https://example.com/", max_diff_percent="2")
        self.baseline(workdir)
        self.compare_with(server, diffPixels=1, diffPercent=1.0, match=False, diffImage=base64.b64encode(PNG).decode())
        self.assertEqual(action.run(), 0)
        self.assertTrue((workdir / "surfmonkey-output" / "home.diff.png").is_file(), "still shown, for whoever looks")

    def test_a_page_of_another_size_always_fails(self) -> None:
        state, server, workdir = self.prepare(task="visual-regression", pages="home=https://example.com/", max_diff_percent="100")
        self.baseline(workdir)
        self.compare_with(server, sizeMismatch=True, match=False)
        with self.assertRaises(action.ActionError):
            action.run()
        report = json.loads((workdir / "surfmonkey-output" / "report.json").read_text())
        self.assertIn("different size", report["pages"][0]["detail"])

    def test_a_page_without_a_baseline_fails_and_says_what_to_do(self) -> None:
        state, server, workdir = self.prepare(task="visual-regression", pages="home=https://example.com/")
        with self.assertRaises(action.ActionError):
            action.run()
        self.assertEqual(server.requests, [], "nothing is captured for a page that has nothing to be compared with")
        self.assertIn("update-baselines: true", state.files["summary"].read_text())

    def test_a_missing_baseline_can_be_skipped(self) -> None:
        state, server, workdir = self.prepare(task="visual-regression", pages="home=https://example.com/", fail_on_missing_baseline="false")
        self.assertEqual(action.run(), 0)
        report = json.loads((workdir / "surfmonkey-output" / "report.json").read_text())
        self.assertEqual(report["pages"][0]["status"], "skipped")

    def test_updating_writes_the_baselines_and_a_copy_for_the_artifact(self) -> None:
        state, server, workdir = self.prepare(task="visual-regression", pages="home=https://example.com/\npricing=https://example.com/pricing", update_baselines="true", baseline_dir="baselines")
        (workdir / "baselines").mkdir()
        (workdir / "baselines" / "home.png").write_bytes(b"old")
        server.responses["/api/v1/screenshot"] = (200, {"Content-Type": "image/png"}, PNG)
        self.assertEqual(action.run(), 0)
        self.assertEqual((workdir / "baselines" / "home.png").read_bytes(), PNG)
        self.assertEqual((workdir / "baselines" / "pricing.png").read_bytes(), PNG)
        self.assertEqual(sorted(p.name for p in (workdir / "surfmonkey-output" / "updated-baselines").iterdir()), ["home.png", "pricing.png"])
        report = json.loads((workdir / "surfmonkey-output" / "report.json").read_text())
        self.assertEqual([p["status"] for p in report["pages"]], ["updated", "created"])
        self.assertTrue(all(path == "/api/v1/screenshot" for path, _b, _h in server.requests), "no comparison while updating")

    def test_the_inputs_are_checked_before_anything_is_sent(self) -> None:
        state, server, workdir = self.prepare(task="visual-regression", pages="")
        with self.assertRaises(action.ActionError):
            action.run()
        state.inputs(task="video", pages="https://example.com/")
        with self.assertRaises(action.ActionError, msg="task"):
            action.run()
        for key, value in (("threshold", "2"), ("max_diff_percent", "-1"), ("timeout", "soon")):
            state.inputs(task="screenshot", pages="https://example.com/", threshold="0.1", max_diff_percent="0", timeout="120")
            state.inputs(**{key: value})
            with self.assertRaises(action.ActionError, msg=key):
                action.run()
        self.assertEqual(server.requests, [])

    def test_without_a_server_the_failure_says_where_to_look(self) -> None:
        state, server, workdir = self.prepare(task="screenshot", pages="https://example.com/")
        del os.environ["SURFMONKEY_URL"]
        with self.assertRaises(action.ActionError) as caught:
            action.run()
        self.assertIn("server was not started", str(caught.exception))


class ActionMetadata(unittest.TestCase):
    """action.yml and the script have to agree about the inputs; nothing else checks it before a workflow runs."""

    root = Path(__file__).resolve().parent.parent
    text = (root / "action.yml").read_text()
    script = (root / "surfmonkey_action.py").read_text()

    def declared(self) -> set:
        return set(re.findall(r"^  ([a-z][a-z-]*):\n    description:", self.text.split("\noutputs:")[0], re.M))

    def passed(self) -> set:
        return {name.lower().replace("_", "-") for name in re.findall(r"^\s+INPUT_([A-Z_]+):", self.text, re.M)}

    def read(self) -> set:
        return set(re.findall(r'\binp\("([a-z-]+)"', self.script))

    def test_every_input_the_script_reads_is_passed_to_it(self) -> None:
        self.assertEqual(sorted(self.read() - self.passed()), [])

    def test_every_variable_passed_is_read_by_the_script(self) -> None:
        self.assertEqual(sorted(self.passed() - self.read()), [])

    def test_every_variable_passed_is_an_input_or_a_step_output(self) -> None:
        internal = {"binary-path"}
        self.assertEqual(sorted(self.passed() - self.declared() - internal), [])

    def test_every_input_is_used_somewhere(self) -> None:
        used = self.passed() | set(re.findall(r"inputs\.([a-z-]+)", self.text.split("\nruns:")[1]))
        self.assertEqual(sorted(self.declared() - used), [])

    def test_the_defaults_in_action_yml_are_the_ones_the_script_assumes(self) -> None:
        for name, default in (("port", '"9876"'), ("threshold", '"0.1"'), ("max-diff-percent", '"0"'), ("timeout", '"120"'), ("output-dir", "surfmonkey-output"), ("baseline-dir", ".surfmonkey/baselines")):
            block = re.search(rf"^  {name}:\n(?:    .*\n)+", self.text, re.M).group(0)
            self.assertIn(f"default: {default}", block, name)
            self.assertIn(default.strip('"'), self.script, name)

    def test_every_step_output_action_yml_uses_is_written_by_the_step_that_makes_it(self) -> None:
        import ast

        tree = ast.parse(self.script)
        functions = {node.name: ast.get_source_segment(self.script, node) for node in tree.body if isinstance(node, ast.FunctionDef)}
        commands = {"install": "install", "start": "start", "task": "run"}
        references = set(re.findall(r"steps\.([a-z]+)\.outputs\.([a-z-]+)", self.text))
        self.assertTrue(references)
        for step, name in sorted(references):
            self.assertIn(step, commands, f"steps.{step} is not a step of action.yml")
            self.assertIn(f'set_output("{name}"', functions[commands[step]], f"{commands[step]}() never writes the output {name}, which action.yml reads from steps.{step}")

    def test_every_output_of_the_action_comes_from_a_step(self) -> None:
        outputs = re.findall(r"^  ([a-z-]+):\n    description:.*\n    value: \$\{\{ steps\.([a-z]+)\.outputs\.([a-z-]+) \}\}", self.text.split("\noutputs:")[1].split("\nruns:")[0], re.M)
        self.assertGreaterEqual(len(outputs), 7)
        for name, _step, output in outputs:
            self.assertEqual(name, output, "the output keeps the name it has in the step")

    def test_the_readme_names_every_input_and_output(self) -> None:
        readme = (self.root / "README.md").read_text()
        outputs = set(re.findall(r"^  ([a-z-]+):\n    description:.*\n    value:", self.text, re.M))
        for name in sorted(self.declared() | outputs):
            self.assertIn(f"`{name}`", readme, f"README.md does not mention `{name}`")

    def test_the_version_file_is_a_version(self) -> None:
        self.assertRegex((self.root / "VERSION").read_text().strip(), r"^\d+\.\d+\.\d+$")


class Commands(unittest.TestCase):
    def test_an_error_becomes_an_annotation_and_a_failed_step(self) -> None:
        with runner() as state:
            state.inputs(task="nonsense")
            result = subprocess.run([sys.executable, str(Path(action.__file__)), "run"], capture_output=True, text=True, env=dict(os.environ))
            self.assertEqual(result.returncode, 1)
            self.assertTrue(result.stdout.startswith("::error::task: 'nonsense' is not one of"), result.stdout)

    def test_annotations_cannot_be_split_by_the_text_they_carry(self) -> None:
        self.assertEqual(action.escape_command("a\nb%c\r"), "a%0Ab%25c%0D")

    def test_multiline_values_use_a_delimiter_a_runner_understands(self) -> None:
        with runner() as state:
            action.set_output("log", "one\ntwo")
            action.set_output("plain", "x=y")
            self.assertEqual(state.outputs(), {"log": "one\ntwo", "plain": "x=y"})


if __name__ == "__main__":
    unittest.main()
