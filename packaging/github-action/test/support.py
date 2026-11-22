"""Helpers shared by the tests: a GitHub that serves releases, the files a runner would give the
action, and a Surfmonkey server that answers from a script."""

from __future__ import annotations

import contextlib
import hashlib
import http.server
import io
import json
import os
import sys
import tarfile
import tempfile
import threading
from pathlib import Path
from typing import Dict, Iterator, List, Optional, Tuple

sys.path.insert(0, str(Path(__file__).resolve().parent.parent))
import surfmonkey_action as action  # noqa: E402  (the module under test)


# ---------------------------------------------------------------------------
# What a runner provides
# ---------------------------------------------------------------------------


class Runner:
    """The files GITHUB_OUTPUT, GITHUB_ENV, GITHUB_PATH and GITHUB_STEP_SUMMARY point at, and the INPUT_* variables."""

    def __init__(self, root: Path) -> None:
        self.root = root
        self.files = {name: root / name for name in ("output", "env", "path", "summary")}
        for path in self.files.values():
            path.write_text("")
        self.saved: Dict[str, Optional[str]] = {}

    def set(self, **values: str) -> None:
        for key, value in values.items():
            self.saved.setdefault(key, os.environ.get(key))
            os.environ[key] = value

    def inputs(self, **values: str) -> None:
        self.set(**{"INPUT_" + k.upper(): v for k, v in values.items()})

    def clear_inputs(self) -> None:
        for key in [k for k in os.environ if k.startswith("INPUT_")]:
            self.saved.setdefault(key, os.environ.get(key))
            del os.environ[key]

    def restore(self) -> None:
        for key, value in self.saved.items():
            if value is None:
                os.environ.pop(key, None)
            else:
                os.environ[key] = value
        self.saved.clear()

    @staticmethod
    def parse(path: Path) -> Dict[str, str]:
        """name=value lines and name<<DELIMITER blocks, as GitHub reads them."""
        result: Dict[str, str] = {}
        lines = path.read_text().splitlines()
        index = 0
        while index < len(lines):
            line = lines[index]
            if "<<" in line and "=" not in line.split("<<")[0]:
                name, delimiter = line.split("<<", 1)
                block = []
                index += 1
                while lines[index] != delimiter:
                    block.append(lines[index])
                    index += 1
                result[name] = "\n".join(block)
            elif "=" in line:
                name, value = line.split("=", 1)
                result[name] = value
            index += 1
        return result

    def outputs(self) -> Dict[str, str]:
        return self.parse(self.files["output"])

    def exported(self) -> Dict[str, str]:
        return self.parse(self.files["env"])


@contextlib.contextmanager
def runner() -> Iterator[Runner]:
    with tempfile.TemporaryDirectory(prefix="surfmonkey-action-test-") as directory:
        root = Path(directory)
        state = Runner(root)
        state.set(
            GITHUB_OUTPUT=str(state.files["output"]),
            GITHUB_ENV=str(state.files["env"]),
            GITHUB_PATH=str(state.files["path"]),
            GITHUB_STEP_SUMMARY=str(state.files["summary"]),
            RUNNER_TEMP=str(root / "temp"),
            RUNNER_TOOL_CACHE=str(root / "toolcache"),
            RUNNER_OS="Linux",
            RUNNER_ARCH="X64",
        )
        state.clear_inputs()
        for name in ("SURFMONKEY_URL", "SURFMONKEY_API_KEY"):
            state.saved.setdefault(name, os.environ.get(name))
            os.environ.pop(name, None)
        try:
            yield state
        finally:
            state.restore()


@contextlib.contextmanager
def working_directory(path: Path) -> Iterator[None]:
    before = os.getcwd()
    os.chdir(path)
    try:
        yield
    finally:
        os.chdir(before)


# ---------------------------------------------------------------------------
# A GitHub that serves releases
# ---------------------------------------------------------------------------


def make_archive(files: Dict[str, bytes], modes: Optional[Dict[str, int]] = None) -> bytes:
    buffer = io.BytesIO()
    with tarfile.open(fileobj=buffer, mode="w:gz") as tar:
        for name, content in files.items():
            info = tarfile.TarInfo(name)
            info.size = len(content)
            info.mode = (modes or {}).get(name, 0o755 if name == "surfmonkey" else 0o644)
            tar.addfile(info, io.BytesIO(content))
    return buffer.getvalue()


def checksums(assets: Dict[str, bytes]) -> bytes:
    return "".join(f"{hashlib.sha256(data).hexdigest()}  {name}\n" for name, data in sorted(assets.items())).encode()


class FakeGitHub:
    """/<repo>/releases/latest redirects to the newest tag; /<repo>/releases/download/<tag>/<asset> serves files."""

    def __init__(self, repository: str = "newfoundcodes/surfmonkey") -> None:
        self.repository = repository
        self.latest: Optional[str] = None
        self.assets: Dict[Tuple[str, str], bytes] = {}
        self.requests: List[str] = []
        outer = self

        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_args) -> None:
                pass

            def respond(self, head_only: bool) -> None:
                outer.requests.append(f"{self.command} {self.path}")
                prefix = f"/{outer.repository}/releases/"
                if self.path == prefix + "latest":
                    self.send_response(302)
                    location = prefix + (f"tag/v{outer.latest}" if outer.latest else "")
                    self.send_header("Location", location.rstrip("/") if outer.latest else prefix.rstrip("/"))
                    self.send_header("Content-Length", "0")
                    self.end_headers()
                    return
                if self.path.startswith(prefix + "download/"):
                    tag, _, name = self.path[len(prefix + "download/"):].partition("/")
                    data = outer.assets.get((tag, name))
                    if data is not None:
                        self.send_response(200)
                        self.send_header("Content-Type", "application/octet-stream")
                        self.send_header("Content-Length", str(len(data)))
                        self.end_headers()
                        if not head_only:
                            self.wfile.write(data)
                        return
                self.send_response(404)
                self.send_header("Content-Length", "0")
                self.end_headers()

            def do_GET(self) -> None:
                self.respond(False)

            def do_HEAD(self) -> None:
                self.respond(True)

        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.url = f"http://127.0.0.1:{self.server.server_address[1]}"
        self.thread = threading.Thread(target=self.server.serve_forever, kwargs={"poll_interval": 0.02}, daemon=True)

    def publish(self, version: str, slug: str, files: Dict[str, bytes], latest: bool = True) -> bytes:
        name = action.archive_name(version, slug)
        archive = make_archive(files)
        tag = f"v{version}"
        self.assets[(tag, name)] = archive
        self.assets[(tag, "SHA256SUMS")] = checksums({name: archive})
        if latest:
            self.latest = version
        return archive

    def downloads(self) -> int:
        return sum(1 for request in self.requests if "/download/" in request)

    def __enter__(self) -> "FakeGitHub":
        self.thread.start()
        return self

    def __exit__(self, *_exc) -> None:
        self.server.shutdown()
        self.server.server_close()


# ---------------------------------------------------------------------------
# A Surfmonkey server that answers from a script
# ---------------------------------------------------------------------------

PNG = b"\x89PNG\r\n\x1a\n" + b"fake image data"


class FakeSurfmonkey:
    """Answers the operations the action calls. `responses` maps a path to (status, headers, body) or a callable."""

    def __init__(self) -> None:
        self.requests: List[Tuple[str, dict, Dict[str, str]]] = []
        self.responses: Dict[str, object] = {}
        outer = self

        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_args) -> None:
                pass

            def do_GET(self) -> None:
                if self.path == "/health":
                    body = json.dumps({"status": "ok", "version": "9.9.9", "browser": {"product": "HeadlessChrome/1", "source": "bundled", "sandbox": False}}).encode()
                    self.send_response(200)
                    self.send_header("Content-Type", "application/json")
                    self.send_header("Content-Length", str(len(body)))
                    self.end_headers()
                    self.wfile.write(body)
                else:
                    self.send_response(404)
                    self.send_header("Content-Length", "0")
                    self.end_headers()

            def do_POST(self) -> None:
                length = int(self.headers.get("Content-Length", "0"))
                body = json.loads(self.rfile.read(length) or b"{}")
                outer.requests.append((self.path, body, {k.lower(): v for k, v in self.headers.items()}))
                response = outer.responses.get(self.path)
                if callable(response):
                    response = response(body)
                status, headers, payload = response or (404, {"Content-Type": "application/problem+json"}, b'{"title":"Not Found","detail":"no such operation","code":"not_found"}')
                self.send_response(status)
                for key, value in headers.items():
                    self.send_header(key, value)
                self.send_header("Content-Length", str(len(payload)))
                self.end_headers()
                self.wfile.write(payload)

        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.url = f"http://127.0.0.1:{self.server.server_address[1]}"
        self.thread = threading.Thread(target=self.server.serve_forever, kwargs={"poll_interval": 0.02}, daemon=True)

    def __enter__(self) -> "FakeSurfmonkey":
        self.thread.start()
        return self

    def __exit__(self, *_exc) -> None:
        self.server.shutdown()
        self.server.server_close()


def json_response(value: dict, status: int = 200) -> Tuple[int, Dict[str, str], bytes]:
    return status, {"Content-Type": "application/json"}, json.dumps(value).encode()
