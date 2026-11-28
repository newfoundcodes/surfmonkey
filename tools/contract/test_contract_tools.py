"""Tests of the scripts of the contract run, which need no server.

    python3 -I -m unittest discover -s tools/contract -p 'test_*.py'
"""
import argparse
import importlib.util
import json
import os
import re
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))


def load(name):
    spec = importlib.util.spec_from_file_location(name, os.path.join(HERE, name + ".py"))
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def doc():
    problem = {"application/problem+json": {"schema": {"type": "object"}}}
    return {
        "paths": {
            "/a": {"get": {"operationId": "a", "responses": {"200": {"content": {"application/json": {}}}, "401": {"content": problem}, "500": {"content": problem}}}},
            "/b/{id}": {
                "post": {
                    "operationId": "b",
                    "requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/Req"}}}},
                    "x-surfmonkey-browser-slot": True,
                    "responses": {"200": {}, "404": {"content": problem}, "500": {"content": problem}},
                }
            },
            "/open": {"get": {"operationId": "open", "security": [{}], "responses": {"200": {"content": {"text/plain; version=0.0.4": {}}}}}},
        },
        "components": {
            "schemas": {
                "Base": {"type": "object", "properties": {"url": {"type": "string"}}},
                "Req": {"allOf": [{"$ref": "#/components/schemas/Base"}], "type": "object", "properties": {"timeout": {"type": "integer"}}},
            },
            "responses": {},
        },
    }


class Reachability(unittest.TestCase):
    def run_it(self, observed, exceptions, extra=()):
        with tempfile.TemporaryDirectory() as d:
            paths = {}
            for name, content in (("openapi.json", doc()), ("exceptions.json", exceptions)):
                paths[name] = os.path.join(d, name)
                with open(paths[name], "w") as f:
                    json.dump(content, f)
            obs = os.path.join(d, "observed")
            os.mkdir(obs)
            with open(os.path.join(obs, "run.jsonl"), "w") as f:
                for op, status in observed:
                    f.write(json.dumps({"operation": op, "status": status}) + "\n")
            more = os.path.join(d, "extra")
            os.mkdir(more)
            with open(os.path.join(more, "night.jsonl"), "w") as f:
                for op, status in extra:
                    f.write(json.dumps({"operation": op, "status": status}) + "\n")
            return subprocess.run(
                [sys.executable, "-I", os.path.join(HERE, "reachability.py"), "--doc", paths["openapi.json"], "--observed", obs, "--also-observed", more, "--exceptions", paths["exceptions.json"]],
                capture_output=True,
                text=True,
            )

    SEEN = [("GET /a", 200), ("GET /a", 401), ("POST /b/{id}", 200), ("POST /b/{id}", 404), ("GET /open", 200)]
    RULE_500 = {"rules": [{"status": ["500"], "reason": "the catch-all error"}], "operations": []}

    def test_everything_seen_or_explained_passes(self):
        r = self.run_it(self.SEEN, self.RULE_500)
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertIn("the document and the run agree", r.stdout)

    def test_an_unseen_status_without_a_reason_fails(self):
        r = self.run_it(self.SEEN, {"rules": [], "operations": []})
        self.assertEqual(r.returncode, 1)
        self.assertIn("500  GET /a", r.stdout)
        self.assertIn("500  POST /b/{id}", r.stdout)

    def test_a_reason_for_one_operation_covers_only_that_operation(self):
        r = self.run_it(self.SEEN, {"rules": [], "operations": [{"operation": "GET /a", "status": "500", "reason": "never"}]})
        self.assertEqual(r.returncode, 1)
        self.assertNotIn("500  GET /a", r.stdout)
        self.assertIn("500  POST /b/{id}", r.stdout)

    def test_rules_match_on_what_the_operation_is(self):
        only_slot = {"rules": [{"status": ["500"], "heavy": True, "reason": "slot"}, {"status": ["500"], "heavy": False, "reason": "no slot"}], "operations": []}
        self.assertEqual(self.run_it(self.SEEN, only_slot).returncode, 0)
        by_path = {"rules": [{"status": ["500"], "path": "^/b/", "reason": "b"}], "operations": []}
        r = self.run_it(self.SEEN, by_path)
        self.assertEqual(r.returncode, 1)
        self.assertIn("500  GET /a", r.stdout)

    def test_an_entry_that_covers_nothing_is_stale(self):
        stale = {"rules": self.RULE_500["rules"], "operations": [{"operation": "GET /a", "status": "401", "reason": "was never sent"}]}
        r = self.run_it(self.SEEN, stale)
        self.assertEqual(r.returncode, 1)
        self.assertIn("cover nothing now", r.stdout)

    def test_a_status_the_document_does_not_list_fails(self):
        r = self.run_it(self.SEEN + [("GET /a", 418)], self.RULE_500)
        self.assertEqual(r.returncode, 1)
        self.assertIn("418  GET /a", r.stdout)

    def test_an_operation_the_document_does_not_have_fails(self):
        r = self.run_it(self.SEEN + [("GET /nowhere", 200)], self.RULE_500)
        self.assertEqual(r.returncode, 1)
        self.assertIn("GET /nowhere", r.stdout)

    def test_what_a_night_sees_does_not_count_as_reached(self):
        # The night reached 500 for GET /a, which the pull request run did not: the reason on file still
        # covers the pair, so the night does not fail because its seed was luckier.
        r = self.run_it(self.SEEN, self.RULE_500, extra=[("GET /a", 500)])
        self.assertEqual(r.returncode, 0, r.stdout)

    def test_what_a_night_sees_is_held_to_the_document(self):
        r = self.run_it(self.SEEN, self.RULE_500, extra=[("GET /a", 418)])
        self.assertEqual(r.returncode, 1)
        self.assertIn("418  GET /a", r.stdout)

    def test_an_entry_can_name_several_operations(self):
        both = {"rules": [], "operations": [{"operation": ["GET /a", "POST /b/{id}"], "status": "500", "reason": "the catch-all error"}]}
        self.assertEqual(self.run_it(self.SEEN, both).returncode, 0)

    def test_an_operation_in_a_list_that_has_been_reached_is_taken_out(self):
        both = {"rules": [], "operations": [{"operation": ["GET /a", "POST /b/{id}"], "status": "500", "reason": "the catch-all error"}]}
        r = self.run_it(self.SEEN + [("GET /a", 500)], both)
        self.assertEqual(r.returncode, 1)
        self.assertIn("take them out of its list", r.stdout)
        self.assertIn("GET /a", r.stdout.split("take them out of its list")[1])
        self.assertNotIn("POST /b/{id}", r.stdout.split("take them out of its list")[1])

    def test_an_operation_in_a_list_that_is_not_in_the_document_is_reported(self):
        both = {"rules": [{"status": ["500"], "reason": "r"}], "operations": [{"operation": ["GET /gone"], "status": "401", "reason": "was there"}]}
        r = self.run_it(self.SEEN, both)
        self.assertEqual(r.returncode, 1)
        self.assertIn("GET /gone", r.stdout)

    def test_an_entry_needs_a_reason(self):
        r = self.run_it(self.SEEN, {"rules": [{"status": ["500"]}], "operations": []})
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("has no reason", r.stderr)


class Probe(unittest.TestCase):
    def probe(self):
        mod = load("probe")
        with tempfile.NamedTemporaryFile("w", suffix=".json", delete=False) as f:
            json.dump(doc(), f)
        self.addCleanup(os.unlink, f.name)
        out = tempfile.NamedTemporaryFile("w", suffix=".jsonl", delete=False)
        out.close()
        self.addCleanup(os.unlink, out.name)
        probe = mod.Probe(argparse.Namespace(doc=f.name, url="http://127.0.0.1:1", observed=out.name, mode="auth", key="k", admin_key="a", capture_key="c", sessions_key="s", body_limit=1024))
        self.addCleanup(probe.out.close)
        return mod, probe

    def test_the_scope_of_an_operation_follows_the_server(self):
        mod = load("probe")
        mk = lambda path, op: mod.Op("get", path, op)
        self.assertEqual(mk("/api/v1/screenshot", {}).scope(), "capture")
        self.assertEqual(mk("/api/v1/sessions/{sessionId}", {}).scope(), "sessions")
        self.assertEqual(mk("/api/v1/sessions/{sessionId}/cdp", {}).scope(), "cdp")
        self.assertEqual(mk("/api/v1/admin/keys", {"security": [{"adminKey": []}]}).scope(), "admin")
        self.assertIsNone(mk("/health", {"security": [{}]}).scope())
        self.assertIsNone(mk("/api/v1/reference/devices", {}).scope())

    def test_request_properties_are_followed_through_references_and_allof(self):
        _, p = self.probe()
        op = next(o for o in p.ops if o.label == "POST /b/{id}")
        self.assertEqual(sorted(p.body_properties(op)), ["timeout", "url"])

    def test_a_status_or_content_type_the_document_lacks_is_reported(self):
        _, p = self.probe()
        a = next(o for o in p.ops if o.label == "GET /a")
        self.assertIsNone(p.documented(a, 401, "application/problem+json; charset=utf-8"))
        self.assertIn("is not documented", p.documented(a, 403, "application/problem+json"))
        self.assertIn("content type text/html", p.documented(a, 401, "text/html"))

    def test_media_types_are_compared_without_their_parameters(self):
        _, p = self.probe()
        o = next(o for o in p.ops if o.label == "GET /open")
        self.assertIsNone(p.documented(o, 200, "text/plain; version=0.0.4; charset=utf-8"))

    def test_a_request_for_a_closed_page_fits_its_schema_and_asks_for_something(self):
        mod, p = self.probe()
        p.doc["components"] = {"schemas": {"Named": {"type": "object", "required": ["name", "n", "flag", "tags"], "properties": {
            "name": {"type": "string"}, "n": {"type": "integer", "minimum": 3}, "flag": {"type": "boolean"}, "tags": {"type": "array", "items": {"type": "string"}},
            "kind": {"type": "string", "enum": ["b", "c"]}, "other": {"type": "string"}}}}}
        named = {"requestBody": {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/Named"}}}},
                 "parameters": [{"name": "mode", "in": "query", "required": True, "schema": {"type": "string", "enum": ["sse", "mjpeg"]}},
                                {"name": "skipped", "in": "query", "schema": {"type": "string"}}]}
        body, query = p.valid_request(mod.Op("post", "/x", dict(named, operationId="somethingElse")))
        self.assertEqual(body, {"name": "x", "n": 3, "flag": False, "tags": []})  # what the schema requires, and no more
        self.assertEqual(query, {"mode": "sse"})  # the first value of the enum, and only what is required
        # An example of the document wins over what is sampled.
        named["requestBody"]["content"]["application/json"]["example"] = {"name": "given"}
        self.assertEqual(p.valid_request(mod.Op("post", "/x", dict(named, operationId="somethingElse")))[0], {"name": "given"})
        # A list that has to name something is not satisfied by an empty one: those requests are written out.
        for operation_id in ("goToHistoryEntry", "domHide", "runActions", "grantPermissions", "setCookies", "addInitScript"):
            body, _ = p.valid_request(mod.Op("post", "/x", dict(named, operationId=operation_id)))
            self.assertEqual(body, mod.BODIES[operation_id])
            self.assertTrue(body and all(v for v in body.values()), operation_id)

    def test_a_body_is_held_to_the_schema_of_its_answer(self):
        mod, pr = self.probe()
        if mod.jsonschema_rs is None:
            self.skipTest("jsonschema_rs comes with Schemathesis")
        pr.doc["components"]["schemas"]["Thing"] = {"type": "object", "properties": {"id": {"type": "string"}}, "required": ["id"]}
        pr.doc["paths"]["/a"]["get"]["responses"]["200"] = {"content": {"application/json": {"schema": {"$ref": "#/components/schemas/Thing"}}}}
        o = next(o for o in pr.ops if o.label == "GET /a")
        self.assertIsNone(pr.fits_schema(o, 200, "application/json", b'{"id": "x"}'))
        self.assertIn("does not fit its schema", pr.fits_schema(o, 200, "application/json", b'{"id": 5}'))
        self.assertIn("does not fit its schema", pr.fits_schema(o, 200, "application/json", b"{}"))
        self.assertIn("not JSON", pr.fits_schema(o, 200, "application/json", b"{"))
        self.assertIsNone(pr.fits_schema(o, 200, "image/png", b"\x89PNG"), "only JSON is held to a schema")
        self.assertIsNone(pr.fits_schema(o, 200, "application/json", b"x" * (1 << 20)), "a body that was read in part is not held to anything")

    def real_probe(self):
        mod = load("probe")
        out = tempfile.NamedTemporaryFile("w", suffix=".jsonl", delete=False)
        out.close()
        self.addCleanup(os.unlink, out.name)
        document = os.path.join(HERE, "..", "..", "docs", "public", "openapi.json")
        probe = mod.Probe(argparse.Namespace(doc=document, url="http://127.0.0.1:1", observed=out.name, mode="sweep", key="k", admin_key="a", capture_key="c", sessions_key="s", body_limit=1024))
        self.addCleanup(probe.out.close)
        return mod, probe

    def test_the_sweep_asks_for_operations_that_the_document_has(self):
        mod, p = self.real_probe()
        labels = [label for label, _, _ in mod.SWEEP]
        self.assertEqual(len(labels), len(set(labels)), "an operation is asked twice")
        for label in labels:
            self.assertIn(label, p.by_label, "the sweep asks for an operation that the document does not have (renamed or gone?)")
            o = p.by_label[label]
            self.assertTrue(any(s.startswith("2") for s in o.op["responses"]), label)
            names = re.findall(r"\{(\w+)\}", o.path)
            for name in names:
                self.assertIn(name, ("sessionId", "pageId") + mod.SWEEP_IDS, f"{label} names {name}, which the sweep does not look up")

    def test_a_request_of_the_sweep_has_what_its_operation_requires(self):
        mod, p = self.real_probe()
        for label, body, query in mod.SWEEP:
            o = p.by_label[label]
            content = o.op.get("requestBody", {}).get("content", {}).get("application/json")
            if content:
                required = p.resolve(content["schema"]).get("required", [])
                self.assertTrue(set(required) <= set(body or {}), f"{label} lacks {sorted(set(required) - set(body or {}))}")
            elif body:
                self.fail(f"{label} sends a body to an operation that takes none")
            for prm in o.op.get("parameters", []):
                if prm.get("in") == "query" and prm.get("required"):
                    self.assertIn(prm["name"], query or {}, f"{label} lacks the query parameter {prm['name']}")

    def test_what_the_sweep_has_refused_is_a_status_that_the_document_lists(self):
        mod, p = self.real_probe()
        for label, body, named, status in mod.REFUSED:
            o = p.by_label[label]
            self.assertIn(str(status), o.op["responses"], label)
            for name in re.findall(r"\{(\w+)\}", o.path):
                self.assertIn(name, ("sessionId", "pageId") + tuple(named), f"{label} needs {name}")

    def test_the_sweep_leaves_what_ends_a_session_or_a_page_to_other_probes(self):
        mod, _ = self.real_probe()
        for label, _, _ in mod.SWEEP:
            self.assertNotIn(label, ("DELETE " + mod._SESSION, "DELETE " + mod._PAGE, "POST /api/v1/admin/drain", "POST /api/v1/admin/browser/restart", "POST /api/v1/admin/reload"))
            self.assertFalse(label.endswith("/pages/{pageId}") and label.startswith("DELETE"), label)

    def test_the_browsers_of_a_server_are_the_processes_it_lists(self):
        mod = load("probe")
        info = json.dumps({"instances": [{"id": 0, "pid": 4242}, {"id": 1}, {"id": 2, "pid": 4343}]}).encode()
        self.assertEqual(mod.browser_pids(info), [4242, 4343])
        for nothing in (b"{}", b'{"instances": null}', b"not json", b"[]", b""):
            self.assertEqual(mod.browser_pids(nothing), [], nothing)


if __name__ == "__main__":
    unittest.main()
