#!/usr/bin/env python3
"""The logic of the Surfmonkey GitHub Action.

action.yml runs this file three times, each time with the inputs of the action in
INPUT_* environment variables (never pasted into a script, so a value cannot become
code):

  install  Download a release of Surfmonkey, check it against the release's SHA256SUMS
           (and, when asked, its build provenance) and put the binary on the PATH. The
           release binaries carry their own Chromium, so nothing else is installed.
  start    Start `surfmonkey serve` in the background with the embedded browser, wait
           until /health answers and export SURFMONKEY_URL for the steps that follow.
  run      Run a task against that server: screenshot or pdf of a list of pages, or a
           visual-regression check of them against baselines kept in the repository.

Only the standard library is used, so the action needs nothing but python3, which every
GitHub-hosted Linux and macOS runner has.
"""

from __future__ import annotations

import argparse
import base64
import hashlib
import json
import os
import platform
import posixpath
import re
import shlex
import shutil
import socket
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid
from dataclasses import dataclass
from pathlib import Path
from typing import Dict, List, Optional, Tuple

DEFAULT_SERVER = "https://github.com"
DEFAULT_REPOSITORY = "newfoundcodes/surfmonkey"
USER_AGENT = "surfmonkey-action"

# What the release workflow publishes: surfmonkey-<version>-<os>-<arch>.tar.gz for the
# platforms whose archives carry the embedded browser (Windows ships a zip and the BSDs
# a slim binary; the action does not run there).
PLATFORMS = {
    ("Linux", "X64"): "linux-amd64",
    ("Linux", "ARM64"): "linux-arm64",
    ("macOS", "X64"): "darwin-amd64",
    ("macOS", "ARM64"): "darwin-arm64",
}

TASKS = ("none", "screenshot", "pdf", "visual-regression")
IMAGE_TYPES = {"image/png": "png", "image/jpeg": "jpg", "image/webp": "webp"}


class ActionError(Exception):
    """A failure with a message that tells the user what to change."""


# ---------------------------------------------------------------------------
# The runner: inputs, outputs, annotations
# ---------------------------------------------------------------------------


def inp(name: str, default: str = "") -> str:
    """The value of an input, as action.yml hands it over in INPUT_<NAME>."""
    value = os.environ.get("INPUT_" + name.upper().replace("-", "_"))
    return default if value is None or value.strip() == "" else value.strip()


def escape_command(text: str) -> str:
    return text.replace("%", "%25").replace("\r", "%0D").replace("\n", "%0A")


def log(message: str = "") -> None:
    print(message, flush=True)


def warning(message: str) -> None:
    print("::warning::" + escape_command(message), flush=True)


def _append(variable: str, text: str) -> None:
    path = os.environ.get(variable)
    if not path:
        # Run by hand: show what a runner would have recorded.
        print(f"[{variable}] {text.rstrip()}", file=sys.stderr)
        return
    with open(path, "a", encoding="utf-8") as handle:
        handle.write(text)


def _assignment(name: str, value: object) -> str:
    text = str(value)
    if "\n" in text or "\r" in text:
        delimiter = "ghadelimiter_" + uuid.uuid4().hex
        return f"{name}<<{delimiter}\n{text}\n{delimiter}\n"
    return f"{name}={text}\n"


def set_output(name: str, value: object) -> None:
    _append("GITHUB_OUTPUT", _assignment(name, value))


def export_env(name: str, value: object) -> None:
    _append("GITHUB_ENV", _assignment(name, value))


def add_path(directory: Path) -> None:
    _append("GITHUB_PATH", f"{directory}\n")


def add_summary(markdown: str) -> None:
    path = os.environ.get("GITHUB_STEP_SUMMARY")
    if path:
        with open(path, "a", encoding="utf-8") as handle:
            handle.write(markdown + "\n")


def temp_root() -> Path:
    base = os.environ.get("RUNNER_TEMP") or tempfile.gettempdir()
    root = Path(base) / "surfmonkey-action"
    root.mkdir(parents=True, exist_ok=True)
    return root


# ---------------------------------------------------------------------------
# install
# ---------------------------------------------------------------------------

_RELEASE_VERSION = re.compile(r"^v?(\d+\.\d+\.\d+(?:-[0-9A-Za-z][0-9A-Za-z.-]*)?)$")
_REPOSITORY = re.compile(r"^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$")


def platform_slug(runner_os: str = "", runner_arch: str = "") -> str:
    """linux-amd64, darwin-arm64 ... for the runner (RUNNER_OS / RUNNER_ARCH), or for this machine."""
    runner_os = runner_os or os.environ.get("RUNNER_OS", "")
    runner_arch = runner_arch or os.environ.get("RUNNER_ARCH", "")
    if not runner_os:
        runner_os = {"Linux": "Linux", "Darwin": "macOS", "Windows": "Windows"}.get(platform.system(), platform.system())
    if not runner_arch:
        machine = platform.machine().lower()
        runner_arch = "ARM64" if machine in ("arm64", "aarch64") else "X64" if machine in ("x86_64", "amd64") else machine
    slug = PLATFORMS.get((runner_os, runner_arch))
    if slug is None:
        raise ActionError(
            f"There is no Surfmonkey release with an embedded browser for {runner_os} {runner_arch}. "
            "The action runs on Linux and macOS runners (x64 and arm64); on other systems install a package "
            "from the release page and start the server yourself."
        )
    return slug


def normalize_version(text: str) -> Optional[str]:
    """'1.2.0' and 'v1.2.0' give '1.2.0'; 'latest' (or nothing) gives None."""
    text = (text or "").strip()
    if text in ("", "latest"):
        return None
    match = _RELEASE_VERSION.match(text)
    if not match:
        raise ActionError(f"'{text}' is not a version of Surfmonkey: use latest or a version such as 1.2.0 or v1.2.0.")
    return match.group(1)


def archive_name(version: str, slug: str) -> str:
    return f"surfmonkey-{version}-{slug}.tar.gz"


def parse_checksums(text: str) -> Dict[str, str]:
    """The lines of a SHA256SUMS file: '<64 hex digits>  <file name>' (a '*' marks binary mode)."""
    sums: Dict[str, str] = {}
    for line in text.splitlines():
        match = re.match(r"^([0-9a-fA-F]{64})\s+\*?(.+?)\s*$", line)
        if match:
            name = match.group(2)
            sums[name[2:] if name.startswith("./") else name] = match.group(1).lower()
    return sums


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with open(path, "rb") as handle:
        for block in iter(lambda: handle.read(1 << 20), b""):
            digest.update(block)
    return digest.hexdigest()


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):  # noqa: D401 - urllib hook
        return None


def resolve_latest(server: str, repository: str, timeout: float = 30) -> str:
    """The version of the newest stable release, read from where GitHub redirects /releases/latest to."""
    url = f"{server}/{repository}/releases/latest"
    opener = urllib.request.build_opener(_NoRedirect)
    request = urllib.request.Request(url, method="HEAD", headers={"User-Agent": USER_AGENT})
    location = ""
    try:
        opener.open(request, timeout=timeout)
    except urllib.error.HTTPError as error:
        if error.code in (301, 302, 303, 307, 308):
            location = error.headers.get("Location", "")
        else:
            raise ActionError(f"Could not look up the latest release of {repository}: {url} answered {error.code}.")
    except urllib.error.URLError as error:
        raise ActionError(f"Could not reach {url}: {error.reason}.")
    match = re.search(r"/releases/tag/([^/?#]+)", location)
    if not match:
        raise ActionError(f"{repository} has no published release to install; set version to a release that exists.")
    version = normalize_version(urllib.parse.unquote(match.group(1)))
    if version is None:
        raise ActionError(f"The latest release of {repository} is called '{match.group(1)}', which is not a version.")
    return version


def download(url: str, destination: Path, attempts: int = 3, timeout: float = 120) -> None:
    """Fetches a file, trying again when the network or the server hiccups; a 404 is final."""
    last = ""
    for attempt in range(1, attempts + 1):
        try:
            request = urllib.request.Request(url, headers={"User-Agent": USER_AGENT})
            with urllib.request.urlopen(request, timeout=timeout) as response, open(destination, "wb") as handle:
                shutil.copyfileobj(response, handle, 1 << 20)
            return
        except urllib.error.HTTPError as error:
            if error.code == 404:
                raise ActionError(f"{url} does not exist. Check that the release has this asset for your platform.")
            last = f"HTTP {error.code}"
        except (urllib.error.URLError, TimeoutError, ConnectionError) as error:
            last = str(getattr(error, "reason", error))
        if attempt < attempts:
            time.sleep(attempt * 2)
    raise ActionError(f"Could not download {url} after {attempts} attempts ({last}).")


def extract_binary(archive: Path, destination: Path) -> Path:
    """Writes the `surfmonkey` executable of the archive into destination; nothing else is extracted."""
    destination.mkdir(parents=True, exist_ok=True)
    target = destination / "surfmonkey"
    with tarfile.open(archive, "r:gz") as tar:
        member = None
        for candidate in tar.getmembers():
            if candidate.isfile() and posixpath.normpath(candidate.name) == "surfmonkey":
                member = candidate
                break
        if member is None:
            raise ActionError(f"{archive.name} does not contain a surfmonkey executable.")
        source = tar.extractfile(member)
        if source is None:
            raise ActionError(f"{archive.name}: the surfmonkey entry cannot be read.")
        partial = destination / ".surfmonkey.partial"
        with source, open(partial, "wb") as handle:
            shutil.copyfileobj(source, handle, 1 << 20)
    partial.chmod(0o755)
    os.replace(partial, target)
    return target


def verify_attestation(archive: Path, repository: str, token: str) -> None:
    gh = shutil.which("gh")
    if gh is None:
        raise ActionError("verify-attestation needs the GitHub CLI (gh) on the runner; GitHub-hosted runners have it.")
    environment = dict(os.environ)
    if token:
        environment["GH_TOKEN"] = token
    result = subprocess.run(
        [gh, "attestation", "verify", str(archive), "--repo", repository],
        env=environment,
        capture_output=True,
        text=True,
        timeout=180,
    )
    if result.returncode != 0:
        raise ActionError("The build provenance of the downloaded archive did not verify:\n" + (result.stderr or result.stdout).strip())
    log("The build provenance of the archive was verified with gh attestation verify.")


def binary_version(binary: Path) -> str:
    """Runs `surfmonkey version`, which also proves that the file runs on this machine."""
    try:
        result = subprocess.run([str(binary), "version"], capture_output=True, text=True, timeout=60)
    except (OSError, subprocess.SubprocessError) as error:
        raise ActionError(f"{binary} does not run on this machine: {error}")
    if result.returncode != 0:
        raise ActionError(f"{binary} version failed:\n{(result.stderr or result.stdout).strip()}")
    return result.stdout.strip()


def install() -> int:
    provided = inp("binary")
    if provided:
        binary = Path(provided).expanduser().resolve()
        if not binary.is_file():
            raise ActionError(f"binary: {provided} is not a file.")
        log(f"Using {binary} instead of a release.")
        text = binary_version(binary)
        log(text)
        add_path(binary.parent)
        set_output("path", binary.parent)
        set_output("binary", binary)
        set_output("version", "")
        return 0

    server = inp("server-url", DEFAULT_SERVER).rstrip("/")
    repository = inp("repository", DEFAULT_REPOSITORY)
    if not _REPOSITORY.match(repository):
        raise ActionError(f"repository: '{repository}' is not owner/name.")
    slug = platform_slug()
    version = normalize_version(inp("version", "latest"))
    if version is None:
        version = resolve_latest(server, repository)
        log(f"The latest release is {version}.")

    root = Path(os.environ.get("RUNNER_TOOL_CACHE") or temp_root()) / "surfmonkey" / version / slug
    cached = root / "surfmonkey"
    if cached.is_file():
        log(f"Surfmonkey {version} is already installed in {root}.")
    else:
        name = archive_name(version, slug)
        base = f"{server}/{repository}/releases/download/v{version}"
        work = Path(tempfile.mkdtemp(prefix="surfmonkey-download-", dir=temp_root()))
        try:
            log(f"Downloading {name} from {base} ...")
            archive = work / name
            sums = work / "SHA256SUMS"
            download(f"{base}/SHA256SUMS", sums)
            download(f"{base}/{name}", archive)
            expected = parse_checksums(sums.read_text(encoding="utf-8")).get(name)
            if expected is None:
                raise ActionError(f"SHA256SUMS of release v{version} does not list {name}.")
            actual = sha256_file(archive)
            if actual != expected:
                raise ActionError(f"The checksum of {name} is {actual}, but SHA256SUMS says {expected}. The download was not installed.")
            log(f"The SHA-256 of {name} matches SHA256SUMS.")
            if inp("verify-attestation", "false").lower() == "true":
                verify_attestation(archive, repository, inp("token"))
            extract_binary(archive, root)
        finally:
            shutil.rmtree(work, ignore_errors=True)

    log(binary_version(cached))
    add_path(root)
    set_output("path", root)
    set_output("binary", cached)
    set_output("version", version)
    return 0


# ---------------------------------------------------------------------------
# start
# ---------------------------------------------------------------------------


def free_port(host: str) -> int:
    with socket.socket() as probe:
        probe.bind((host, 0))
        return probe.getsockname()[1]


def parse_port(text: str) -> int:
    try:
        port = int(text)
    except ValueError:
        raise ActionError(f"port: '{text}' is not a number.")
    if not 0 <= port <= 65535:
        raise ActionError(f"port: {port} is not a port.")
    return port


def server_command(binary: Path, host: str, port: int, config: str, extra: str) -> List[str]:
    """The development profile lets the browser open the app under test on localhost and needs no key;
    the server only listens on the runner itself. Whatever the user passes comes last and wins."""
    command = [str(binary), "serve", "--profile", "development", "--server.host", host, "--server.port", str(port), "--browser.source", "bundled"]
    if config:
        command += ["--config", config]
    if extra:
        command += shlex.split(extra)
    return command


def tail(path: Path, lines: int = 60) -> str:
    try:
        content = path.read_text(encoding="utf-8", errors="replace").splitlines()
    except OSError:
        return ""
    return "\n".join(content[-lines:])


def fetch_json(url: str, timeout: float = 3) -> Optional[dict]:
    try:
        request = urllib.request.Request(url, headers={"User-Agent": USER_AGENT})
        with urllib.request.urlopen(request, timeout=timeout) as response:
            if response.status != 200:
                return None
            return json.loads(response.read().decode("utf-8"))
    except (urllib.error.URLError, TimeoutError, ConnectionError, ValueError, OSError):
        return None


def wait_healthy(process: subprocess.Popen, url: str, log_path: Path, timeout: float) -> dict:
    """Waits for /health. The first start unpacks the embedded browser, which takes a few seconds."""
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        code = process.poll()
        if code is not None:
            raise ActionError(f"The server exited with status {code} before it answered. Its log:\n{tail(log_path)}")
        health = fetch_json(url + "/health")
        if health is not None:
            return health
        time.sleep(0.4)
    process.terminate()
    raise ActionError(f"The server did not answer at {url}/health within {int(timeout)} seconds. Its log:\n{tail(log_path)}")


def start() -> int:
    binary_text = inp("binary-path") or shutil.which("surfmonkey") or ""
    if not binary_text:
        raise ActionError("The surfmonkey executable was not found: the install step has to run before the start step.")
    binary = Path(binary_text)
    if not binary.is_file():
        raise ActionError(f"{binary} is not a file.")
    host = inp("host", "127.0.0.1")
    port = parse_port(inp("port", "9876"))
    if port == 0:
        port = free_port(host)
    timeout = parse_float("startup-timeout", inp("startup-timeout", "120"), 1, 1800)
    api_key = inp("api-key")

    log_path = temp_root() / "server.log"
    environment = dict(os.environ)
    if api_key:
        environment["SURFMONKEY_SECURITY_API_KEYS"] = api_key
        print("::add-mask::" + escape_command(api_key), flush=True)
    command = server_command(binary, host, port, inp("config"), inp("args"))
    log("Starting: " + " ".join(shlex.quote(part) for part in command))
    # The server must not hold the step's pipes: the runner waits for them to close.
    with open(log_path, "wb") as logfile:
        process = subprocess.Popen(
            command,
            stdin=subprocess.DEVNULL,
            stdout=logfile,
            stderr=subprocess.STDOUT,
            env=environment,
            start_new_session=True,
        )
    url = f"http://{host}:{port}"
    health = wait_healthy(process, url, log_path, timeout)

    browser = health.get("browser") or {}
    log(f"Surfmonkey {health.get('version', '?')} answers at {url}.")
    log(f"Browser: {browser.get('product', '?')} ({browser.get('source', '?')}), sandbox {'on' if browser.get('sandbox') else 'off'}.")
    if browser.get("source") != "bundled":
        warning(f"The server runs the {browser.get('source', 'unknown')} browser, not the one embedded in the release; check the args input.")

    set_output("url", url)
    set_output("port", port)
    set_output("pid", process.pid)
    set_output("log", log_path)
    export_env("SURFMONKEY_URL", url)
    export_env("SURFMONKEY_PID", process.pid)
    export_env("SURFMONKEY_LOG", log_path)
    if api_key:
        export_env("SURFMONKEY_API_KEY", api_key)
    return 0


# ---------------------------------------------------------------------------
# run: the pages and the requests
# ---------------------------------------------------------------------------

_NAME = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$")


class Page:
    def __init__(self, name: str, url: str) -> None:
        self.name = name
        self.url = url


def slugify(url: str) -> str:
    """example.com/pricing/ becomes example-com-pricing."""
    parsed = urllib.parse.urlparse(url)
    text = (parsed.netloc + parsed.path).lower()
    slug = re.sub(r"[^a-z0-9]+", "-", text).strip("-")
    return (slug or "page")[:80].strip("-") or "page"


def parse_pages(text: str) -> List[Page]:
    """One page per line: a URL, or name=URL to choose the file name. Blank lines and # comments are skipped."""
    pages: List[Page] = []
    used: Dict[str, int] = {}
    for number, raw in enumerate(text.splitlines(), 1):
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        name = ""
        url = line
        head, separator, rest = line.partition("=")
        if separator and _NAME.match(head.strip()) and re.match(r"^https?://", rest.strip()):
            name, url = head.strip(), rest.strip()
        if not re.match(r"^https?://\S+$", url):
            raise ActionError(f"pages, line {number}: '{line}' is not an http(s) URL (or name=URL).")
        if not name:
            name = slugify(url)
        count = used.get(name, 0) + 1
        used[name] = count
        if count > 1:
            name = f"{name}-{count}"
        pages.append(Page(name, url))
    return pages


def parse_options(text: str) -> dict:
    if not text:
        return {}
    try:
        value = json.loads(text)
    except ValueError as error:
        raise ActionError(f"options is not valid JSON: {error}")
    if not isinstance(value, dict):
        raise ActionError("options has to be a JSON object, for example {\"fullPage\": true}.")
    return value


class Client:
    """The few calls the tasks make."""

    def __init__(self, base: str, key: str = "", timeout: float = 120) -> None:
        self.base = base.rstrip("/")
        self.key = key
        self.timeout = timeout

    def post(self, path: str, body: dict) -> Tuple[int, Dict[str, str], bytes]:
        headers = {"Content-Type": "application/json", "User-Agent": USER_AGENT}
        if self.key:
            headers["Authorization"] = "Bearer " + self.key
        request = urllib.request.Request(self.base + path, data=json.dumps(body).encode("utf-8"), headers=headers, method="POST")
        try:
            with urllib.request.urlopen(request, timeout=self.timeout) as response:
                return response.status, {k.lower(): v for k, v in response.headers.items()}, response.read()
        except urllib.error.HTTPError as error:
            return error.code, {k.lower(): v for k, v in error.headers.items()}, error.read()
        except (urllib.error.URLError, TimeoutError, ConnectionError) as error:
            raise ActionError(f"Could not reach the server at {self.base}: {getattr(error, 'reason', error)}. Is the start step before this one?")


def problem_text(status: int, body: bytes) -> str:
    """A server error as one line: its title, detail and code."""
    try:
        problem = json.loads(body.decode("utf-8"))
        parts = [str(problem.get(key)) for key in ("title", "detail") if problem.get(key)]
        code = problem.get("code")
        return ": ".join(parts) + (f" ({code})" if code else "") if parts else f"HTTP {status}"
    except (ValueError, AttributeError):
        return f"HTTP {status}"


def safe_file(directory: Path, name: str, extension: str) -> Path:
    directory.mkdir(parents=True, exist_ok=True)
    return directory / f"{name}.{extension}"


def decode_image(text: str) -> bytes:
    return base64.b64decode(text)


# ---------------------------------------------------------------------------
# run: the tasks
# ---------------------------------------------------------------------------


@dataclass
class Settings:
    """What the user chose for the run."""

    output: Path
    baselines: Path
    update: bool
    threshold: float
    max_diff: float
    fail_on_missing: bool


def capture_task(client: Client, task: str, pages: List[Page], options: dict, settings: Settings) -> List[dict]:
    """screenshot and pdf: one file per page."""
    endpoint = "/api/v1/screenshot" if task == "screenshot" else "/api/v1/pdf"
    results = []
    for page in pages:
        entry = {"name": page.name, "url": page.url, "status": "error", "file": None, "detail": ""}
        status, headers, body = client.post(endpoint, {**options, "url": page.url})
        if status != 200:
            entry["detail"] = problem_text(status, body)
        else:
            kind = headers.get("content-type", "").split(";")[0].strip()
            if task == "pdf":
                extension, valid = "pdf", body.startswith(b"%PDF-")
            else:
                extension, valid = IMAGE_TYPES.get(kind, "bin"), kind in IMAGE_TYPES
            if not valid or not body:
                entry["detail"] = f"The server answered with {kind or 'no content type'} and {len(body)} bytes, not a {task}."
            else:
                path = safe_file(settings.output, page.name, extension)
                path.write_bytes(body)
                entry.update(status="passed", file=str(path), bytes=len(body))
            origin = headers.get("x-surfmonkey-status", "")
            if origin.isdigit() and int(origin) >= 400:
                entry["httpStatus"] = int(origin)
                warning(f"{page.url} answered {origin}; the {task} shows that response.")
        results.append(entry)
        log(f"{'ok  ' if entry['status'] == 'passed' else 'FAIL'} {page.name}: {entry['file'] or entry['detail']}")
    return results


def update_baseline(client: Client, page: Page, capture: dict, settings: Settings) -> dict:
    """Writes the baseline of a page from a fresh capture, and a copy into the output folder for the artifact."""
    baseline = settings.baselines / f"{page.name}.png"
    entry = {"name": page.name, "url": page.url, "status": "error", "baseline": str(baseline), "detail": ""}
    status, _headers, body = client.post("/api/v1/screenshot", {**capture, "url": page.url})
    if status != 200 or not body.startswith(b"\x89PNG"):
        entry["detail"] = problem_text(status, body) if status != 200 else "The server did not answer with a PNG."
        return entry
    existed = baseline.is_file()
    settings.baselines.mkdir(parents=True, exist_ok=True)
    baseline.write_bytes(body)
    copy = safe_file(settings.output / "updated-baselines", page.name, "png")
    copy.write_bytes(body)
    entry.update(status="updated" if existed else "created", file=str(copy))
    return entry


def compare_page(client: Client, page: Page, capture: dict, settings: Settings) -> dict:
    """Compares a fresh capture of the page with its baseline."""
    baseline = settings.baselines / f"{page.name}.png"
    entry = {"name": page.name, "url": page.url, "status": "error", "baseline": str(baseline), "detail": ""}
    if not baseline.is_file():
        entry["status"] = "missing" if settings.fail_on_missing else "skipped"
        entry["detail"] = "There is no baseline for this page. Run with update-baselines: true and commit the result."
        return entry
    request = {
        "beforeImage": base64.b64encode(baseline.read_bytes()).decode("ascii"),
        "after": {**capture, "url": page.url},
        "threshold": settings.threshold,
        "ignoreAntialiasing": True,
        "includeDiffImage": True,
        "includeImages": True,
    }
    status, _headers, body = client.post("/api/v1/compare", request)
    if status != 200:
        entry["detail"] = problem_text(status, body)
        return entry
    report = json.loads(body.decode("utf-8"))
    percent = float(report.get("diffPercent", 0))
    pixels = int(report.get("diffPixels", 0))
    mismatch = bool(report.get("sizeMismatch"))
    entry.update(diffPercent=percent, diffPixels=pixels, sizeMismatch=mismatch, httpStatus=(report.get("after") or {}).get("status"))
    if report.get("afterImage"):
        actual = safe_file(settings.output, page.name, "png")
        actual.write_bytes(decode_image(report["afterImage"]))
        entry["file"] = str(actual)
    if (pixels or mismatch) and report.get("diffImage"):
        diff = safe_file(settings.output, page.name + ".diff", "png")
        diff.write_bytes(decode_image(report["diffImage"]))
        entry["diff"] = str(diff)
    changed = mismatch or percent > settings.max_diff
    entry["status"] = "changed" if changed else "passed"
    if changed:
        entry["detail"] = "The page is a different size than its baseline." if mismatch else f"{percent:.2f}% of the pixels differ (allowed: {settings.max_diff:g}%)."
    if isinstance(entry["httpStatus"], int) and entry["httpStatus"] >= 400:
        warning(f"{page.url} answered {entry['httpStatus']}; the comparison is of that response.")
    return entry


def regression_task(client: Client, pages: List[Page], options: dict, settings: Settings) -> List[dict]:
    """Captures each page and compares it with its baseline; with update, writes the baselines instead."""
    capture = {**options, "format": "png"}
    results = []
    for page in pages:
        entry = update_baseline(client, page, capture, settings) if settings.update else compare_page(client, page, capture, settings)
        results.append(entry)
        if entry["status"] in ("passed", "changed") and "diffPercent" in entry:
            log(f"{'ok  ' if entry['status'] == 'passed' else 'FAIL'} {page.name}: {entry['diffPercent']:.2f}% different ({entry['diffPixels']} px)")
        else:
            log(f"{'ok  ' if entry['status'] in ('created', 'updated') else 'skip' if entry['status'] == 'skipped' else 'FAIL'} {page.name}: {entry['status']}{' - ' + entry['detail'] if entry['detail'] else ''}")
    return results


FAILING = {"error", "changed", "missing"}


def summary_markdown(task: str, results: List[dict]) -> str:
    title = {"screenshot": "Screenshots", "pdf": "PDFs", "visual-regression": "Visual regression"}[task]
    icons = {"passed": "✅", "created": "🆕", "updated": "🔄", "skipped": "⏭️", "changed": "❌", "missing": "❌", "error": "❌"}
    rows = ["| Page | Result | Details |", "| --- | --- | --- |"]
    for entry in results:
        details = entry.get("detail", "")
        if entry["status"] == "passed" and "diffPercent" in entry:
            details = f"{entry['diffPercent']:.2f}% different"
        elif entry["status"] == "passed" and entry.get("file"):
            details = f"`{Path(entry['file']).name}`"
        if entry.get("diff"):
            details += f" `{Path(entry['diff']).name}`"
        details = details.replace("|", "\\|")
        rows.append(f"| [{entry['name']}]({entry['url']}) | {icons.get(entry['status'], '')} {entry['status']} | {details} |")
    failed = sum(1 for entry in results if entry["status"] in FAILING)
    lines = [f"## Surfmonkey: {title}", "", f"{len(results) - failed} of {len(results)} pages are fine."]
    if task == "visual-regression" and any(e["status"] == "missing" for e in results):
        lines += ["", "Pages without a baseline: run the workflow again with `update-baselines: true`, then commit the files from the `updated-baselines` folder of the artifact (or of `baseline-dir`)."]
    return "\n".join(lines + ["", *rows, ""])


def parse_float(name: str, text: str, low: float, high: float) -> float:
    try:
        value = float(text)
    except ValueError:
        raise ActionError(f"{name}: '{text}' is not a number.")
    if not low <= value <= high:
        raise ActionError(f"{name}: {value:g} is not between {low:g} and {high:g}.")
    return value


def run() -> int:
    task = inp("task", "none")
    if task not in TASKS:
        raise ActionError(f"task: '{task}' is not one of {', '.join(TASKS)}.")
    if task == "none":
        return 0
    url = os.environ.get("SURFMONKEY_URL", "")
    if not url:
        raise ActionError("SURFMONKEY_URL is not set: the server was not started by an earlier step.")
    pages = parse_pages(inp("pages"))
    if not pages:
        raise ActionError("pages is empty: list the URLs to capture, one per line.")
    options = parse_options(inp("options"))
    settings = Settings(
        output=Path(inp("output-dir", "surfmonkey-output")),
        baselines=Path(inp("baseline-dir", ".surfmonkey/baselines")),
        update=inp("update-baselines", "false").lower() == "true",
        threshold=parse_float("threshold", inp("threshold", "0.1"), 0, 1),
        max_diff=parse_float("max-diff-percent", inp("max-diff-percent", "0"), 0, 100),
        fail_on_missing=inp("fail-on-missing-baseline", "true").lower() == "true",
    )
    timeout = parse_float("timeout", inp("timeout", "120"), 1, 3600)
    output = settings.output
    output.mkdir(parents=True, exist_ok=True)
    client = Client(url, os.environ.get("SURFMONKEY_API_KEY", ""), timeout)
    if task == "visual-regression":
        results = regression_task(client, pages, options, settings)
    else:
        results = capture_task(client, task, pages, options, settings)

    failed = sum(1 for entry in results if entry["status"] in FAILING)
    report = output / "report.json"
    report.write_text(json.dumps({"task": task, "failed": failed, "pages": results}, indent=2) + "\n", encoding="utf-8")
    markdown = summary_markdown(task, results)
    (output / "report.md").write_text(markdown, encoding="utf-8")
    add_summary(markdown)
    set_output("report", report.resolve())
    set_output("failed", failed)
    set_output("output-dir", output.resolve())
    if failed:
        raise ActionError(f"{failed} of {len(results)} pages failed; see the report in {output}.")
    return 0


# ---------------------------------------------------------------------------


def main(argv: Optional[List[str]] = None) -> int:
    parser = argparse.ArgumentParser(description="The Surfmonkey GitHub Action")
    parser.add_argument("command", choices=("install", "start", "run"))
    args = parser.parse_args(argv)
    try:
        return {"install": install, "start": start, "run": run}[args.command]()
    except ActionError as error:
        print("::error::" + escape_command(str(error)), flush=True)
        return 1


if __name__ == "__main__":
    sys.exit(main())
