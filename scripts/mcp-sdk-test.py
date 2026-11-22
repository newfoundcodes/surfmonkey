#!/usr/bin/env python3
"""Drive `surfmonkey mcp` with the official MCP Python SDK.

The Go tests of internal/mcp and cmd/surfmonkey speak the protocol by hand. This
is the other half: an independent implementation of the client, which has to be
able to connect in both families of protocol revisions, list the tools and call
every one of them against a real browser. It runs three sessions:

  * the stateless revision (2026-07-28, found with server/discover) against a
    private server in the process of `surfmonkey mcp`;
  * a revision that starts with initialize (2025-11-25) against the same;
  * the stateless revision through `surfmonkey mcp --url`, which forwards the
    calls to a `surfmonkey serve` that this script starts.

    pip install "mcp==2.3.0"
    python3 scripts/mcp-sdk-test.py path/to/surfmonkey

The browser is the one of the environment: the embedded one, or an installed one
(SURFMONKEY_BROWSER_PATH), and SURFMONKEY_BROWSER_NO_SANDBOX=true where Chromium
cannot start its sandbox, as it cannot for root. `make mcp-test` builds the binary
and runs this.

Exit status: 0 when every check passed, 1 when one failed, 2 when the SDK is not
installed.
"""
import asyncio
import base64
import os
import socket
import struct
import subprocess
import sys
import threading
import time
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

try:
    from mcp import Client, StdioServerParameters
except ImportError:
    print('the official MCP SDK is not installed: pip install "mcp==2.3.0"', file=sys.stderr)
    sys.exit(2)

if len(sys.argv) != 2:
    print(__doc__, file=sys.stderr)
    sys.exit(2)
BIN = sys.argv[1]

PAGE = b"""<html><head><title>SDK Fixture</title></head><body><h1>Seen by the SDK</h1>
<ul><li class="r"><a href="/1">One</a></li><li class="r"><a href="/2">Two</a></li></ul></body></html>"""


class Site(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        self.send_response(200)
        self.send_header("Content-Type", "text/html")
        self.send_header("Content-Length", str(len(PAGE)))
        self.end_headers()
        self.wfile.write(PAGE)


site = ThreadingHTTPServer(("127.0.0.1", 0), Site)
threading.Thread(target=site.serve_forever, daemon=True).start()
SITE = f"http://127.0.0.1:{site.server_port}/"

failures = []


def check(cond, what, extra=""):
    print(("  ok   " if cond else "  FAIL ") + what + ("" if cond else f"  -> {extra}"))
    if not cond:
        failures.append(what)


def free_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


async def session(label, args, mode, protocol):
    """One client: connect, list the tools, call each of them, and call what must fail."""
    print(f"== {label}")
    params = StdioServerParameters(command=BIN, args=args)
    async with Client(params, mode=mode, read_timeout_seconds=120) as client:
        check(client.protocol_version == protocol, f"negotiated {protocol}", client.protocol_version)
        check(client.server_info.name == "surfmonkey", "server info", client.server_info)
        check(bool(client.instructions) and "untrusted" in client.instructions, "instructions are delivered", client.instructions)
        check(client.server_capabilities.tools is not None, "the tools capability is declared")

        tools = await client.list_tools()
        names = [t.name for t in tools.tools]
        check(names == ["screenshot", "page_text", "extract", "automate"], "the four tools are listed", names)
        for t in tools.tools:
            check(
                t.input_schema.get("type") == "object" and t.annotations is not None and t.annotations.open_world_hint is True,
                f"{t.name}: schema and annotations parse",
                (t.input_schema.get("type"), t.annotations),
            )
        by_name = {t.name: t for t in tools.tools}
        check(by_name["screenshot"].annotations.read_only_hint is True, "screenshot is read-only")
        check(by_name["automate"].annotations.read_only_hint is False, "automate is not read-only")

        r = await client.call_tool("page_text", {"url": SITE})
        check(not r.is_error and "Seen by the SDK" in r.content[1].text, "page_text", r)

        r = await client.call_tool("screenshot", {"url": SITE, "viewport": {"width": 400, "height": 300}})
        image = next((c for c in r.content if c.type == "image"), None)
        check(image is not None and image.mime_type == "image/png", "screenshot returns an image", r.content)
        if image:
            png = base64.b64decode(image.data)
            check(struct.unpack(">II", png[16:24]) == (400, 300), "the image is 400x300")

        r = await client.call_tool(
            "extract",
            {"url": SITE, "root": "li.r", "fields": [{"name": "t", "selector": "a"}, {"name": "h", "selector": "a", "attribute": "href"}]},
        )
        check(not r.is_error and '"count":2' in r.content[1].text and '"One"' in r.content[1].text, "extract", r.content)

        r = await client.call_tool("automate", {"url": SITE, "steps": [{"type": "text", "selector": "h1"}], "finalScreenshot": True})
        images = [c for c in r.content if c.type == "image"]
        check(not r.is_error and "The script ran: 1 steps" in r.content[0].text and len(images) == 1, "automate with a final screenshot", r.content)

        r = await client.call_tool("automate", {"url": SITE, "steps": [{"type": "click", "selector": "#nothing", "timeout": 500}]})
        check(r.is_error and "The script stopped at step 0" in r.content[0].text, "a failed step is an error result", r.content)

        r = await client.call_tool("page_text", {"url": "http://169.254.169.254/"})
        check(r.is_error and "url_denied" in r.content[0].text, "a refused address is an error result", r.content)

        try:
            await client.call_tool("nonexistent", {})
            check(False, "an unknown tool is a protocol error")
        except Exception as e:  # the SDK raises its own error type
            check("32602" in repr(e) or "nknown tool" in str(e), "an unknown tool is a protocol error", repr(e))


def wait_until_ready(url, server):
    for _ in range(300):
        if server.poll() is not None:
            raise RuntimeError(f"surfmonkey serve exited with {server.returncode}")
        try:
            with urllib.request.urlopen(url + "/readyz", timeout=2):
                return
        except Exception:
            time.sleep(0.2)
    raise RuntimeError("surfmonkey serve did not become ready")


async def main():
    private = ["mcp", "--profile", "development", "--logging.level", "warn"]
    for label, mode, protocol in (
        ("stateless revision, private server", "auto", "2026-07-28"),
        ("initialize revision, private server", "legacy", "2025-11-25"),
    ):
        try:
            await session(label, private, mode, protocol)
        except Exception as e:
            import traceback

            traceback.print_exc()
            check(False, f"{label}: the session ran without an exception", repr(e))

    port = free_port()
    base = f"http://127.0.0.1:{port}"
    server = subprocess.Popen(
        [BIN, "serve", "--profile", "development", "--server.host", "127.0.0.1", "--server.port", str(port), "--logging.level", "warn"],
        stdout=subprocess.DEVNULL,
    )
    try:
        wait_until_ready(base, server)
        await session("stateless revision, bridge to a server", ["mcp", "--url", base, "--logging.level", "warn"], "auto", "2026-07-28")
    except Exception as e:
        import traceback

        traceback.print_exc()
        check(False, "bridge session ran without an exception", repr(e))
    finally:
        server.terminate()
        try:
            server.wait(timeout=30)
        except subprocess.TimeoutExpired:
            server.kill()

    print()
    print("failures: %d" % len(failures))
    for f in failures:
        print(" -", f)
    return 1 if failures else 0


sys.exit(asyncio.run(main()))
