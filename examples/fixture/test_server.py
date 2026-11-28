"""Tests of the routes that the contract run and the tests of the documentation use.

    python3 -I -m unittest discover -s examples/fixture -p 'test_*.py'
"""
import http.client
import importlib.util
import os
import shutil
import ssl
import threading
import time
import unittest
from http.server import ThreadingHTTPServer

HERE = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("fixture_server", os.path.join(HERE, "server.py"))
fixture = importlib.util.module_from_spec(spec)
spec.loader.exec_module(fixture)


class Site:
    """The fixture on a port the system picks, in a thread, with or without TLS."""

    def __init__(self, tls=False):
        self.tls = tls
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), fixture.Handler)
        # A client that connects to read a certificate and leaves is not an error worth a traceback.
        self.server.handle_error = lambda *args: None
        if tls:
            self.server.socket = fixture.self_signed_context().wrap_socket(self.server.socket, server_side=True)
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)

    def __enter__(self):
        self.thread.start()
        return self

    def __exit__(self, *exc):
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(5)

    def get(self, path, timeout=10):
        port = self.server.server_address[1]
        if self.tls:
            conn = http.client.HTTPSConnection("127.0.0.1", port, timeout=timeout, context=ssl._create_unverified_context())
        else:
            conn = http.client.HTTPConnection("127.0.0.1", port, timeout=timeout)
        try:
            conn.request("GET", path)
            resp = conn.getresponse()
            return resp.status, resp.read().decode()
        finally:
            conn.close()


class Routes(unittest.TestCase):
    def test_status_answers_with_the_status_asked_for(self):
        with Site() as site:
            for code in (200, 204, 304, 404, 418, 500, 503):
                status, _ = site.get(f"/status/{code}")
                self.assertEqual(status, code)
            self.assertIn("Status 418", site.get("/status/418")[1])
            self.assertEqual(site.get("/status/204")[1], "")

    def test_status_refuses_what_is_not_a_status(self):
        with Site() as site:
            for path in ("/status/99", "/status/600", "/status/abc"):
                self.assertEqual(site.get(path)[0], 404, path)

    def test_slow_holds_the_connection_for_the_seconds_asked_for(self):
        with Site() as site:
            start = time.monotonic()
            status, body = site.get("/slow?seconds=1")
            self.assertEqual(status, 200)
            self.assertGreaterEqual(time.monotonic() - start, 0.9)
            self.assertIn("Slow", body)

    def test_slow_answers_at_once_when_asked_for_no_time_or_a_bad_one(self):
        with Site() as site:
            start = time.monotonic()
            self.assertEqual(site.get("/slow?seconds=0")[0], 200)
            self.assertEqual(site.get("/slow?seconds=-5")[0], 200)
            self.assertLess(time.monotonic() - start, 2)


@unittest.skipUnless(shutil.which("openssl"), "openssl is needed for the certificate")
class Tls(unittest.TestCase):
    def test_the_site_can_be_served_over_https_with_a_certificate_for_the_names_the_tests_use(self):
        with Site(tls=True) as site:
            status, body = site.get("/")
            self.assertEqual(status, 200)
            self.assertIn("Surfmonkey fixture", body)

    def test_the_certificate_names_the_hosts_that_are_mapped_to_it(self):
        with Site(tls=True) as site:
            port = site.server.server_address[1]
            pem = ssl.get_server_certificate(("127.0.0.1", port))
            # ssl cannot print a certificate it did not verify, so ask openssl what the names are.
            import subprocess

            text = subprocess.run(["openssl", "x509", "-noout", "-text"], input=pem, capture_output=True, text=True, check=True).stdout
            for name in ("DNS:example.com", "DNS:*.example.com", "DNS:example.org", "DNS:*.example.org", "IP Address:127.0.0.1"):
                self.assertIn(name, text)


if __name__ == "__main__":
    unittest.main()
