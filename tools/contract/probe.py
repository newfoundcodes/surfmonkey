#!/usr/bin/env python3
"""Probes of the contract run: the answers that Schemathesis does not ask for.

Schemathesis writes requests that fit the document. Some of the statuses the document lists cannot come from
such a request: they need a missing key, a key that may do less, a body over the limit, a client over its
rate, a browser that cannot reach the page or a server out of slots. Each mode below makes one of them
happen on every operation that documents it and records the answer like the other phases do, in the file
named by --observed, so that reachability.py sees it.

    probe.py MODE --doc docs/public/openapi.json --url http://127.0.0.1:19876 --observed FILE [keys]

Modes: auth, input, missing, upstream, closed, unhealthy, script, idempotency, happy, sweep, stream and admin (against the main
server; admin last, it restarts the browser and drains), body-limit, rate-limit, slots, busy and switched-off (each against a
server started for it, see run.sh).

A probe also holds what it got to the document: the status has to be documented for the operation, the
content type has to be one the document lists for that status and a JSON body has to fit the schema that the
document gives it, or the probe fails.
"""
import argparse
import base64
import http.client
import itertools
import json
import os
import re
import signal
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from concurrent.futures import ThreadPoolExecutor

try:  # installed with Schemathesis, which holds the answers of its own requests to the same schemas
    import jsonschema_rs
except ImportError:  # pragma: no cover
    jsonschema_rs = None

METHODS = ("get", "post", "put", "patch", "delete")

# What a path parameter is replaced with when the operation should not find anything.
UNKNOWN = {"sessionId": "ses_000000000000", "pageId": "pg_000000000000", "jobId": "job_000000000000"}

# The requests that fit their schema and still ask for nothing: a list that has to name something, an entry to go to.
# An operation checks its body before it looks for the page, so these are what gets a request as far as the page.
BODIES = {
    "goToHistoryEntry": {"entryId": 1},
    "domHide": {"selectors": ["body"]},
    "runActions": {"steps": [{"type": "back"}]},
    "grantPermissions": {"permissions": ["geolocation"]},
    "setCookies": {"cookies": [{"name": "a", "value": "b", "url": "https://example.com/"}]},
    "addInitScript": {"source": "1"},
    "pageCdp": {"method": "Browser.getVersion"},
    "sessionCdp": {"method": "Browser.getVersion"},
    "domExtract": {"root": "label", "fields": [{"name": "text", "selector": "input", "attribute": "name"}]},
    "selectOption": {"selector": "#topic", "values": ["support"]},
    "upload": {"selector": "#f", "files": [{"name": "a.txt", "contentBase64": "YQ=="}]},
    "setStorage": {"items": {"k": "v"}},
    "setStorageState": {"cookies": [{"name": "a", "value": "b", "domain": ".example.com", "path": "/", "expires": -1, "httpOnly": False, "secure": True, "sameSite": "Lax"}], "origins": []},
    "pageEvaluate": {"expression": "1"},
    "domRect": {"selector": "body"},
}


SITE = "https://example.com"
_SESSION = "/api/v1/sessions/{sessionId}"
_PAGE = _SESSION + "/pages/{pageId}"

# The names that the sweep looks up before it asks, for the operations that take one in their path (the session and the
# page come from the probe).
SWEEP_IDS = ("requestId", "jobId", "name")

# The sweep, in the order it asks: one request that works for each operation that has to be asked something real before
# it answers 200, with the body and the query of that request. The page is the form of the fixture site, and what is
# on it is what the requests name. An operation without a path parameter and without a required query parameter needs
# nothing written down: the sweep asks every one of those that is not here.
SWEEP = [
    # What the server prints of a URL, with no session of the caller's.
    ("GET /api/v1/pdf", None, {"url": SITE + "/"}),
    ("GET /api/v1/content", None, {"url": SITE + "/"}),
    ("GET /api/v1/text", None, {"url": SITE + "/"}),
    ("GET /api/v1/metadata", None, {"url": SITE + "/"}),
    # What the session holds.
    ("GET " + _SESSION + "/cookies", None, None),
    ("DELETE " + _SESSION + "/cookies", None, None),
    ("GET " + _SESSION + "/storage-state", None, None),
    ("PUT " + _SESSION + "/storage-state", BODIES["setStorageState"], None),
    # The request that loaded the page, before anything makes the page let go of its body.
    ("GET " + _PAGE + "/network/requests/{requestId}", None, None),
    ("GET " + _PAGE + "/network/requests/{requestId}/body", None, None),
    # What the page is and what is on it.
    ("GET " + _PAGE + "/title", None, None),
    ("GET " + _PAGE + "/info", None, None),
    ("GET " + _PAGE + "/frames", None, None),
    ("GET " + _PAGE + "/content", None, None),
    ("GET " + _PAGE + "/dom/metadata", None, None),
    ("GET " + _PAGE + "/dom/forms", None, None),
    ("GET " + _PAGE + "/dom/structured-data", None, None),
    ("GET " + _PAGE + "/dom/seo", None, None),
    ("GET " + _PAGE + "/dom/headings", None, None),
    ("GET " + _PAGE + "/dom/fonts", None, None),
    ("POST " + _PAGE + "/dom/query", {"selector": "input"}, None),
    ("POST " + _PAGE + "/dom/find", {"text": "Send"}, None),
    ("POST " + _PAGE + "/dom/style", {"css": "body { margin: 0 }"}, None),
    ("POST " + _PAGE + "/wait", {"selector": "#send", "state": "visible", "timeout": 5000}, None),
    # What can be done to the form.
    ("POST " + _PAGE + "/fill", {"selector": "#name", "value": "Contract"}, None),
    ("POST " + _PAGE + "/focus", {"selector": "#name"}, None),
    ("POST " + _PAGE + "/press", {"selector": "#name", "key": "Tab"}, None),
    ("POST " + _PAGE + "/hover", {"selector": "#send"}, None),
    ("POST " + _PAGE + "/scroll-into-view", {"selector": "#send"}, None),
    ("POST " + _PAGE + "/uncheck", {"selector": "#newsletter"}, None),
    ("POST " + _PAGE + "/scroll", {"y": 50}, None),
    ("POST " + _PAGE + "/drag", {"fromX": 10, "fromY": 10, "toX": 40, "toY": 40}, None),
    ("POST " + _PAGE + "/tap", {"x": 10, "y": 10}, None),
    ("POST " + _PAGE + "/mouse", {"type": "move", "x": 10, "y": 10}, None),
    ("POST " + _PAGE + "/keyboard", {"type": "press", "key": "Shift"}, None),
    ("GET " + _PAGE + "/clipboard", None, None),
    # A page that opens another waits for it.
    ("POST " + _PAGE + "/evaluate", {"expression": "window.open('" + SITE + "/') !== null"}, None),
    ("POST " + _PAGE + "/popups/wait", {"timeout": 5000}, None),
    # How the page is shown and how it asks.
    ("POST " + _PAGE + "/emulation", {"colorScheme": "light"}, None),
    ("PUT " + _PAGE + "/user-agent", {"userAgent": "contract"}, None),
    ("PUT " + _PAGE + "/headers", {"headers": {"X-Contract": "1"}}, None),
    ("PUT " + _PAGE + "/media", {"colorScheme": "light"}, None),
    ("PUT " + _PAGE + "/javascript", {"enabled": True}, None),
    ("PUT " + _PAGE + "/credentials", {"username": "u", "password": "p"}, None),
    ("PUT " + _PAGE + "/network/cache", {"enabled": True}, None),
    ("GET " + _PAGE + "/network/cache-storage", None, None),
    ("POST " + _PAGE + "/network/cache/clear", None, None),
    ("GET " + _PAGE + "/service-workers", None, None),
    ("POST " + _PAGE + "/service-workers/update", None, None),
    ("GET " + _PAGE + "/cookies", None, None),
    # What the page costs, and what it is turned into.
    ("GET " + _PAGE + "/performance", None, None),
    ("GET " + _PAGE + "/heap", None, None),
    ("POST " + _PAGE + "/heap-snapshot", {}, None),
    ("POST " + _PAGE + "/tracing", {"durationMs": 200}, None),
    ("POST " + _PAGE + "/coverage/start", {}, None),
    ("POST " + _PAGE + "/coverage/stop", None, None),
    ("GET " + _PAGE + "/screenshot", None, None),
    ("POST " + _PAGE + "/screenshot", {}, None),
    ("GET " + _PAGE + "/pdf", None, None),
    ("POST " + _PAGE + "/pdf", {}, None),
    # The ways that the page goes on: they come after what holds the page as it is.
    ("POST " + _PAGE + "/stop", None, None),
    ("POST " + _PAGE + "/bring-to-front", None, None),
    ("POST " + _PAGE + "/reload", {}, None),
    # A job that has run: what it made, how its webhook went, and then its end.
    ("GET /api/v1/jobs/{jobId}/result", None, None),
    ("GET /api/v1/jobs/{jobId}/callbacks", None, None),
    ("DELETE /api/v1/jobs/{jobId}", None, None),
    # What an operator asks of the server.
    ("GET /api/v1/admin/keys/{name}", None, None),
    ("POST /api/v1/admin/sessions/reap", None, None),
    ("POST /api/v1/admin/jobs/purge", None, None),
    ("POST /api/v1/admin/gc", None, None),
    ("POST /api/v1/admin/resources/sample", None, None),
    ("POST /api/v1/admin/sessions/snapshot", None, None),
    ("DELETE /api/v1/admin/breaker", None, None),
    ("DELETE /api/v1/admin/cache", None, None),
]

# What the server refuses with a status of its own, and what it is asked: LABEL, body, the ids that the request names (the
# session and the page are the sweep's own), and the status that the document lists for the refusal.
REFUSED = [
    # The keys of security.keys belong to the configuration (the server of the run has two, tools/contract/server.yaml), so an
    # operator cannot create over them, change, rotate or revoke them through the API.
    ("POST /api/v1/admin/keys", {"name": "capture-only"}, {}, 409),
    ("PATCH /api/v1/admin/keys/{name}", {"disabled": True}, {"name": "capture-only"}, 409),
    ("POST /api/v1/admin/keys/{name}/rotate", None, {"name": "capture-only"}, 409),
    ("DELETE /api/v1/admin/keys/{name}", None, {"name": "capture-only"}, 409),
    # A storage area that is not one.
    ("GET " + _PAGE + "/storage/{area}/{key}", None, {"area": "bogus", "key": "k"}, 400),
    ("DELETE " + _PAGE + "/storage/{area}/{key}", None, {"area": "bogus", "key": "k"}, 400),
    # More popups than the page has opened do not come.
    ("POST " + _PAGE + "/popups/wait", {"after": 1000, "timeout": 300}, {}, 504),
]

# What an operation needs, on top of a page and a session, to get as far as looking the session up (mode_sweep).
IN_SESSION = {
    "POST /api/v1/automate": {"steps": [{"type": "back"}]},
    "POST /api/v1/evaluate": {"expression": "1"},
}


class Op:
    def __init__(self, method, path, op):
        self.method = method.upper()
        self.path = path
        self.op = op
        self.label = f"{self.method} {path}"
        self.public = op.get("security") == [{}]
        self.admin = op.get("security") == [{"adminKey": []}]
        self.heavy = bool(op.get("x-surfmonkey-browser-slot"))
        self.streams = "text/event-stream" in json.dumps(op.get("responses", {})) or path.endswith(("/ws", "/events", "/screencast"))

    def scope(self):
        """The scope of key the server asks for, as internal/api/auth.go scopeFor decides it."""
        op_id = self.op.get("operationId", "")
        if self.admin:
            return "admin"
        if op_id in ("pageCdp", "sessionCdp") or self.path.endswith("/cdp"):
            return "cdp"
        if self.public or op_id in ("quota", "capabilities", "systemInfo", "errorCodes", "createToken") or self.path.startswith("/api/v1/reference/"):
            return None
        if self.path.startswith("/api/v1/sessions"):
            return "sessions"
        return "capture"


class Probe:
    def __init__(self, args):
        self.args = args
        with open(args.doc, encoding="utf-8") as f:
            self.doc = json.load(f)
        self.ops = [Op(m, p, o) for p, item in self.doc["paths"].items() for m, o in item.items() if m in METHODS]
        self.by_label = {o.label: o for o in self.ops}
        self.lock = threading.Lock()
        self.out = open(args.observed, "a", encoding="utf-8")
        self.problems = []
        self.ids = {}

    # --- the document ---

    def resolve(self, schema):
        """Follows $ref and merges allOf, so that the properties of a request type can be listed."""
        if not isinstance(schema, dict):
            return {}
        if "$ref" in schema:
            name = schema["$ref"].rsplit("/", 1)[1]
            return self.resolve(self.doc["components"]["schemas"][name])
        merged = {k: v for k, v in schema.items() if k != "allOf"}
        props = dict(merged.get("properties", {}))
        for part in schema.get("allOf", []):
            props.update(self.resolve(part).get("properties", {}))
        merged["properties"] = props
        return merged

    def body_properties(self, o):
        body = o.op.get("requestBody", {}).get("content", {}).get("application/json")
        return self.resolve(body["schema"]).get("properties", {}) if body else {}

    def has_body(self, o):
        return "requestBody" in o.op

    def validators(self):
        if not hasattr(self, "_validators"):
            self._validators = {}
        return self._validators

    def fits_schema(self, o, status, ctype, payload):
        """The problem with the body of an answer that does not fit its schema, or None."""
        media = ctype.split(";")[0].strip().lower()
        if jsonschema_rs is None or not payload or not (media == "application/json" or media.endswith("+json")):
            return None
        if len(payload) >= 1 << 20:  # read in part: not a document that can be held to anything
            return None
        resp = o.op["responses"].get(str(status), {})
        if "$ref" in resp:
            resp = self.doc["components"]["responses"][resp["$ref"].rsplit("/", 1)[1]]
        schema = ((resp.get("content") or {}).get(media) or {}).get("schema")
        if not schema:
            return None
        key = json.dumps(schema, sort_keys=True)
        validator = self.validators().get(key)
        if validator is None:
            # The references of the schema point into the components of the document: they travel with it.
            validator = self.validators()[key] = jsonschema_rs.validator_for({**schema, "components": self.doc["components"]})
        try:
            instance = json.loads(payload)
        except ValueError as e:
            return f"the body of the {status} answer is not JSON: {e}"
        for err in validator.iter_errors(instance):
            where = "/".join(str(p) for p in err.instance_path) or "the body"
            return f"the body of the {status} answer does not fit its schema: {err.message} (at {where})"
        return None

    def documented(self, o, status, ctype):
        responses = o.op["responses"]
        resp = responses.get(str(status))
        if resp is None:
            return f"status {status} is not documented"
        if "$ref" in resp:
            resp = self.doc["components"]["responses"][resp["$ref"].rsplit("/", 1)[1]]
        content = resp.get("content")
        if not content:
            return None
        media = ctype.split(";")[0].strip().lower()
        listed = {m.split(";")[0].strip().lower() for m in content}
        if media and media not in listed and "*/*" not in listed:
            return f"content type {media} is not documented for {status} (documented: {', '.join(content)})"
        return None

    # --- requests ---

    def url_of(self, o, ids=None):
        ids = ids or {}

        def sub(m):
            name = m.group(1)
            return ids.get(name) or UNKNOWN.get(name, "unknown")

        return self.args.url.rstrip("/") + re.sub(r"\{(\w+)\}", sub, o.path)

    def send(self, o, key, body=None, ids=None, query=None, timeout=60, raw=None, record=True, quiet=False, headers=None):
        url = self.url_of(o, ids)
        if query:
            url += "?" + urllib.parse.urlencode(query)
        data = raw
        headers = dict(headers or {})
        if key:
            headers["X-API-Key"] = key
        if data is None and body is not None:
            data = json.dumps(body).encode()
        if data is not None or o.method in ("POST", "PUT", "PATCH"):
            headers.setdefault("Content-Type", "application/json")
            if data is None:
                data = b"{}"
        req = urllib.request.Request(url, data=data, method=o.method, headers=headers)
        status, ctype, payload = 0, "", b""
        try:
            with urllib.request.urlopen(req, timeout=timeout) as r:
                status, ctype, payload = r.status, r.headers.get("Content-Type", ""), r.read(1 << 20)
        except urllib.error.HTTPError as e:
            status, ctype, payload = e.code, e.headers.get("Content-Type", ""), e.read(1 << 20)
        except Exception as e:  # a connection that was cut or a timeout: nothing was observed
            if not quiet:
                self.note(o, f"no answer: {e}")
            return 0, "", b""
        if record:
            self.record(o, status, ctype, payload)
        return status, ctype, payload

    def record(self, o, status, ctype, payload=b""):
        problem = self.documented(o, status, ctype) or self.fits_schema(o, status, ctype, payload)
        if problem:
            self.note(o, problem)
        with self.lock:
            self.out.write(json.dumps({"operation": o.label, "status": status, "probe": self.args.mode}) + "\n")
            self.out.flush()

    def note(self, o, text):
        with self.lock:
            self.problems.append(f"{o.label}: {text}")

    def each(self, fn, ops, workers=4):
        with ThreadPoolExecutor(max_workers=workers) as pool:
            list(pool.map(fn, ops))

    def usable(self, o):
        """Operations that return at once: the streams and the sockets stay open until the client leaves."""
        return not o.streams

    def key_for(self, o):
        return self.args.admin_key if o.admin else self.args.key

    # --- a session and a page for the probes that need operations to find something ---

    def post_json(self, path, body):
        req = urllib.request.Request(
            self.args.url.rstrip("/") + path,
            data=json.dumps(body).encode(),
            headers={"X-API-Key": self.args.key, "Content-Type": "application/json"},
            method="POST",
        )
        with urllib.request.urlopen(req, timeout=60) as r:
            return json.load(r)

    def create_session(self):
        return self.post_json("/api/v1/sessions", {})["session"]["id"]

    def create_page(self):
        ses = self.create_session()
        page = self.post_json(f"/api/v1/sessions/{ses}/pages", {})["page"]["id"]
        self.ids = {"sessionId": ses, "pageId": page}

    # --- modes ---

    def mode_auth(self):
        a = self.args

        def one(o):
            if not o.public:
                self.send(o, None)  # no key: 401
                self.send(o, "contract-wrong-key")  # a key nobody has: 401
            if o.admin:
                self.send(o, a.key)  # a key without the admin scope: 403
                return
            narrower = {"capture": a.sessions_key, "sessions": a.capture_key, "cdp": a.capture_key}.get(o.scope())
            if narrower:
                self.send(o, narrower)  # a key without the scope of the operation: 403

        # A key that is refused never reaches a stream, so the streams are asked as well.
        self.each(one, self.ops)

    def mode_missing(self):
        """What is asked of a session, a page, a job or a host that is not there is a 404 (an empty body, which some
        operations refuse before they look, and a request that fits the operation, which they do not)."""

        def one(o):
            if "{" in o.path:
                self.send(o, self.key_for(o), body={})
                body, query = self.valid_request(o)
                self.send(o, self.key_for(o), body=body, query=query)

        self.each(one, [o for o in self.ops if self.usable(o)])

    def mode_input(self):
        self.create_page()

        def one(o):
            if o.public:
                return
            key = self.key_for(o)
            if self.has_body(o):
                self.send(o, key, raw=b"{", ids=self.ids)  # JSON that stops: 400
                if "415" in o.op.get("responses", {}):
                    self.send(o, key, raw=b"<a/>", ids=self.ids, headers={"Content-Type": "application/xml"})  # not JSON: 415
                return
            if any(prm.get("in") == "query" and prm.get("required") for prm in o.op.get("parameters", [])):
                self.send(o, key, ids=self.ids)  # what the operation cannot do without, left out: 400
            for prm in o.op.get("parameters", []):
                if prm["in"] != "query":
                    continue
                schema = prm.get("schema", {})
                if schema.get("type") in ("integer", "number", "boolean") or "enum" in schema:
                    self.send(o, key, ids=self.ids, query={prm["name"]: "contract-not-a-value"})
                    return

        self.each(one, [o for o in self.ops if self.usable(o)])

    def send_when_a_slot_is_free(self, o, key, **kw):
        """Sends a request again while every browser slot is taken. What these probes ask for comes from a
        page that was loaded, and the pages of the request before may still be on their way out."""
        status, ctype, payload = 0, "", b""
        for _ in range(40):
            status, ctype, payload = self.send(o, key, record=False, **kw)
            if status != 503:
                break
            time.sleep(0.5)
        if status:
            self.record(o, status, ctype, payload)
        return status

    def mode_upstream(self):
        """A page that cannot be reached (502) and one that takes longer than the request allows (504), on every
        operation that loads a URL."""
        self.create_page()
        hosts = itertools.count(1)

        # Most requests carry the URL at the top; these name the page somewhere else.
        shapes = {
            "POST /api/v1/compare": lambda url, extra: {"before": {"url": url}, "after": {"url": url}, **extra},
            "POST /api/v1/pdf/merge": lambda url, extra: {"documents": [{"url": url}], **extra},
            "POST /api/v1/automate": lambda url, extra: {"url": url, "steps": [{"type": "screenshot"}], **extra},
            # The page is printed as it is; the template of the header is what the server fetches.
            "POST /api/v1/sessions/{sessionId}/pages/{pageId}/pdf": lambda url, extra: {"headerTemplateUrl": url, **extra},
        }

        def one(o):
            if not o.heavy:
                return
            props = self.body_properties(o) if self.has_body(o) else {}
            query = {p["name"] for p in o.op.get("parameters", []) if p.get("in") == "query"}
            key = self.key_for(o)
            make = shapes.get(o.label)
            # A host of its own for every request: one that keeps failing is shut out by the circuit breaker, and
            # what the next operation would be told is a 503.
            n = next(hosts)
            down = f"https://d{n}.down.example.com/"
            slow = f"https://s{n}.example.com/slow?seconds=20"
            if make is None and "url" in props:
                base = self.valid_request(o)[0] or {}  # what the operation asks for besides the page
                make = lambda url, extra: {**base, "url": url, **extra}
            has_timeout = "timeout" in props or "timeout" in query or o.label in ("POST /api/v1/compare", "POST /api/v1/automate")
            if make is not None:
                self.send_when_a_slot_is_free(o, key, body=make(down, {}), ids=self.ids)  # nothing listens there: 502
                # The page takes longer: 504, after the timeout of the request or, when it has none, the budget of the server.
                self.send_when_a_slot_is_free(o, key, body=make(slow, {"timeout": 1500} if has_timeout else {}), ids=self.ids)
            elif "url" in query and o.method == "GET":
                self.send_when_a_slot_is_free(o, key, query={"url": down}, ids=self.ids)
                self.send_when_a_slot_is_free(o, key, query={"url": slow, **({"timeout": 1500} if "timeout" in query else {})}, ids=self.ids)

        self.each(one, [o for o in self.ops if self.usable(o)], workers=1)

        # A page that failed to load is still the page of the session, and reloading it fails the same way.
        by_label = {o.label: o for o in self.ops}
        navigate = by_label["POST /api/v1/sessions/{sessionId}/pages/{pageId}/navigate"]
        self.send_when_a_slot_is_free(navigate, self.args.key, body={"url": f"https://d{next(hosts)}.down.example.com/"}, ids=self.ids)
        self.send_when_a_slot_is_free(by_label["POST /api/v1/sessions/{sessionId}/pages/{pageId}/reload"], self.args.key, body={}, ids=self.ids)

    # --- requests that are valid, so that what answers is the state of the page and not the shape of the request ---

    def sample(self, schema, depth=0):
        """A value that fits the schema: its example, its first enum value or the plainest value of its type, and
        for an object the properties that it requires."""
        s = self.resolve(schema)
        for key in ("example", "default"):
            if key in s:
                return s[key]
        if s.get("enum"):
            return s["enum"][0]
        kind = s.get("type")
        if isinstance(kind, list):
            kind = next((k for k in kind if k != "null"), None)
        if kind == "object" or (kind is None and s.get("properties")):
            props = s.get("properties", {})
            return {name: self.sample(props[name], depth + 1) for name in s.get("required", []) if name in props and depth < 6}
        if kind == "array":
            return []
        if kind in ("integer", "number"):
            return s.get("minimum", 1)
        if kind == "boolean":
            return False
        return "x"

    def valid_request(self, o):
        """The body and the query of a request that asks for something the document allows."""
        body = None
        content = o.op.get("requestBody", {}).get("content", {}).get("application/json")
        if content:
            body = content["example"] if "example" in content else self.sample(content["schema"])
        body = BODIES.get(o.op.get("operationId"), body)
        query = {}
        for prm in o.op.get("parameters", []):
            if prm.get("in") == "query" and prm.get("required"):
                query[prm["name"]] = self.sample(prm.get("schema", {}))
        return body, query

    def minimal_body(self, o):
        """The fields a request has to have and nothing else: the example of the document asks for more (a wait for an
        element, say) than a probe that wants one thing to happen."""
        content = o.op.get("requestBody", {}).get("content", {}).get("application/json")
        body = BODIES.get(o.op.get("operationId"))
        if body is None and content:
            schema = self.resolve(content["schema"])
            body = {name: self.sample(schema["properties"][name], 1) for name in schema.get("required", []) if name in schema["properties"]}
        return body or {}

    def mode_closed(self):
        """A page that is gone and still in its session answers 409 to everything that is asked of a page. A popup
        that closes itself is such a page: the browser ends it, and the session keeps what it knows of it."""
        api = self.args.url.rstrip("/") + "/api/v1"
        hdr = {"X-API-Key": self.args.key, "Content-Type": "application/json"}

        def call(method, path, body=None):
            req = urllib.request.Request(api + path, data=json.dumps(body).encode() if body is not None else None, headers=hdr, method=method)
            with urllib.request.urlopen(req, timeout=60) as r:
                return json.load(r)

        ses = call("POST", "/sessions", {})["session"]["id"]
        opener = call("POST", f"/sessions/{ses}/pages", {"url": "https://example.com/"})["page"]["id"]
        call("POST", f"/sessions/{ses}/pages/{opener}/evaluate", {"expression": "window.open('https://example.com/') !== null"})
        popup = None
        for _ in range(20):
            popup = next((p["id"] for p in call("GET", f"/sessions/{ses}/pages")["pages"] if p["id"] != opener), None)
            if popup:
                break
            time.sleep(0.25)
        if not popup:
            self.problems.append("closed: the page did not open a popup")
            return
        call("POST", f"/sessions/{ses}/pages/{popup}/evaluate", {"expression": "window.close(); 1"})
        for _ in range(40):  # the browser ends the page a moment after the script asks
            try:
                urllib.request.urlopen(urllib.request.Request(f"{api}/sessions/{ses}/pages/{popup}/title", headers=hdr), timeout=15)
            except urllib.error.HTTPError as e:
                if e.code == 409:
                    break
            time.sleep(0.25)
        else:
            self.problems.append("closed: the popup did not end")
            return
        ids = {"sessionId": ses, "pageId": popup}

        def one(o):
            body, query = self.valid_request(o)
            self.send(o, self.key_for(o), body=body, ids=ids, query=query)

        asked = [o for o in self.ops if "{pageId}" in o.path and not o.admin]
        # Deleting the page takes it out of its session, and everything after that would be a 404: it goes last.
        last = [o for o in asked if o.method == "DELETE" and o.path.endswith("/pages/{pageId}")]
        self.each(one, [o for o in asked if self.usable(o) and o not in last])
        for o in asked:
            if o.streams:
                self.peek(o, ids)
        self.each(one, last)

    def peek(self, o, ids, query=None):
        """The status of a stream or a socket. It answers as soon as its headers are out and then stays open, so a
        client that wants the status reads the head of the response and leaves."""
        base = urllib.parse.urlparse(self.args.url)
        conn = http.client.HTTPConnection(base.hostname, base.port, timeout=15)
        headers = {"X-API-Key": self.key_for(o)}
        if o.path.endswith("/ws"):
            headers.update({"Connection": "Upgrade", "Upgrade": "websocket", "Sec-WebSocket-Version": "13", "Sec-WebSocket-Key": "dGhlIHNhbXBsZSBub25jZQ=="})
        try:
            target = self.url_of(o, ids)[len(self.args.url.rstrip("/")):]
            if query:
                target += "?" + urllib.parse.urlencode(query)
            conn.request(o.method, target, headers=headers)
            resp = conn.getresponse()
            self.record(o, resp.status, resp.getheader("Content-Type", ""))
        except Exception as e:
            self.note(o, f"no answer: {e}")
        finally:
            conn.close()

    def mode_unhealthy(self):
        """A server whose browser has died answers 503 on /health and /healthz until it has a new one, which takes
        a second or two. The probe stops the processes that the server lists in /api/v1/system/info (so it only
        works against a server on this machine) and asks both until they answer well again. A session that was
        open when the browser died is gone with it, and everything that is asked of it answers for that."""
        by_label = {o.label: o for o in self.ops}
        self.create_page()
        pageless = self.create_session()  # what a session without a page asks the browser for, it opens a page for
        status, _, payload = self.send(by_label["GET /api/v1/system/info"], self.args.admin_key, record=False)
        pids = browser_pids(payload) if status == 200 else []
        if not pids:
            self.problems.append("unhealthy: the server lists no browser process to stop")
            return
        for pid in pids:
            os.kill(pid, signal.SIGKILL)
        health = [by_label["GET /health"], by_label["GET /healthz"]]
        refused, well = set(), 0
        deadline = time.time() + 60
        while time.time() < deadline and not (len(refused) == len(health) and well >= 3):
            answers = [(o, self.send(o, None)[0]) for o in health]
            for o, status in answers:
                if status == 503:
                    refused.add(o.label)
            # Well again: both answer 200, after both have said that they were not.
            well = well + 1 if len(refused) == len(health) and all(st == 200 for _, st in answers) else 0
            time.sleep(0.05)
        for o in health:
            if o.label not in refused:
                self.note(o, "did not answer 503 while the browser was gone")
        if well < 3:
            self.problems.append("unhealthy: the server did not get a browser again within a minute")
            return

        dead = dict(self.ids, area="local")

        def one(o):
            body, query = self.valid_request(o)
            self.send(o, self.key_for(o), body=body, ids=dead, query=query, timeout=60)

        asked = [o for o in self.ops if "{sessionId}" in o.path and not o.admin and self.usable(o)]
        ends = [o for o in asked if o.method == "DELETE" and (o.path.endswith("/pages/{pageId}") or o.path.endswith("/sessions/{sessionId}"))]
        self.each(one, [o for o in asked if o not in ends], workers=4)

        # A session that has no page opens one to ask the browser for its cookies, and there is no browser to open
        # it in: the operations that do that without a page of their own answer 503 and not 409.
        def without_a_page(o):
            body, query = self.valid_request(o)
            self.send(o, self.key_for(o), body=body, ids={"sessionId": pageless}, query=query, timeout=60)

        self.each(without_a_page, [o for o in asked if "{pageId}" not in o.path and "503" in o.op.get("responses", {}) and "409" in o.op["responses"]], workers=4)
        self.each(one, ends, workers=1)

    def go(self, label, body=None, query=None, want=(200, 201), **ids):
        """One step of a tour: a request that has to work. Returns what the answer said, so that the next step
        can name what the answer made."""
        o = self.by_label[label]
        status, _, payload = self.send(o, self.key_for(o), body=body, query=query, ids={**self.ids, **ids}, timeout=90)
        if status not in want:
            self.note(o, f"the tour expected {'/'.join(str(w) for w in want)} and got {status}: {payload[:160]!r}")
        try:
            return json.loads(payload)
        except ValueError:
            return {}

    def download(self):
        """Has the page of the session start a download. Returns its guid, or None when the page started none."""
        self.go("POST " + _PAGE + "/navigate", {"url": SITE + "/downloads"})
        self.go("POST " + _PAGE + "/click", {"selector": "#generate"})
        downloads = []
        for _ in range(20):
            downloads = self.go("GET " + _PAGE + "/downloads").get("downloads") or []
            if downloads and downloads[0].get("state") in ("completed", "complete"):
                break
            time.sleep(0.5)
        if not downloads:
            self.problems.append("the page did not start a download")
            return None
        return downloads[0].get("guid") or downloads[0].get("id") or "none"

    def mode_happy(self):
        """The answers of requests that work, on the operations that need something to be there first: an element to
        click, a rule to remove, a download to fetch. Schemathesis writes requests from the schemas and cannot
        know what the fixture site has. The probe walks through it, makes each of those things exist and asks,
        and holds the answers to their schemas like every other answer."""
        self.create_page()
        site = "https://example.com"
        P = "/api/v1/sessions/{sessionId}/pages/{pageId}"
        S = "/api/v1/sessions/{sessionId}"
        go = self.go

        # A form: what is on it can be clicked, left, emptied, ticked and chosen.
        go("POST " + P + "/navigate", {"url": site + "/form"})
        go("POST " + P + "/click", {"selector": "#message"})
        go("POST " + P + "/blur", {"selector": "#message"})
        go("POST " + P + "/clear", {"selector": "#name"})
        go("POST " + P + "/check", {"selector": "#newsletter"})
        go("POST " + P + "/select", {"selector": "#topic", "values": ["support"]})
        go("POST " + P + "/dom/rect", {"selector": "#send"})
        go("POST " + P + "/dom/extract", {"root": "label", "fields": [{"name": "text", "selector": "input", "attribute": "name"}]})
        go("POST " + P + "/dom/hide", {"selectors": ["header"]})
        go("POST " + P + "/actions", {"steps": [{"type": "evaluate", "expression": "1"}]})
        go("PUT " + P + "/content", {"html": "<input type=file id=f>"})
        go("POST " + P + "/upload", {"selector": "#f", "files": [{"name": "a.txt", "contentBase64": "YQ=="}]})

        # Storage, a cache that the page made, and what is cleared in the end.
        go("PUT " + P + "/storage/{area}", {"items": {"k": "v"}}, area="local")
        go("GET " + P + "/storage/{area}", area="local")
        go("GET " + P + "/storage/{area}/{key}", area="local", key="k")
        go("DELETE " + P + "/storage/{area}/{key}", area="local", key="k")
        go("DELETE " + P + "/storage/{area}", area="local")
        for method, body in (("GET", None), ("PUT", {"items": {"k": "v"}}), ("DELETE", None)):  # a storage area that does not exist
            go(method + " " + P + "/storage/{area}", body, area="bogus", want=(400,))
        go("POST " + P + "/navigate", {"url": site + "/"})
        go("POST " + P + "/evaluate", {"expression": "caches.open('contract').then((c) => c.put('/contract', new Response('x'))).then(() => 1)"})
        go("GET " + P + "/network/cache-storage/{cacheName}", cacheName="contract")
        go("DELETE " + P + "/network/cache-storage/{cacheName}", cacheName="contract")
        go("DELETE " + P + "/network/cache-storage")
        go("DELETE " + P + "/service-workers")
        go("DELETE " + P + "/emulation")
        go("DELETE " + P + "/permissions")
        go("PUT " + P + "/cookies", {"cookies": [{"name": "a", "value": "b", "url": site + "/"}]})
        go("DELETE " + P + "/cookies")

        # Scripts and rules of the page: each is made, and then taken away.
        script = go("POST " + P + "/scripts", {"source": "1"}).get("id", "none")
        go("DELETE " + P + "/scripts/{scriptId}", scriptId=script)
        rules = go("POST " + P + "/network/intercept", {"rules": [{"action": "block", "urlPattern": "*://*.googletagmanager.com/*"}]}).get("rules") or [{}]
        go("DELETE " + P + "/network/intercept/{ruleId}", ruleId=rules[0].get("id", "none"))
        go("POST " + P + "/network/intercept", {"rules": [{"action": "block", "urlPattern": "*://*.googletagmanager.com/*"}]})
        go("DELETE " + P + "/network/intercept")

        # The protocol, a trace and a recording. A browser that cannot record says so with a 501.
        go("POST " + P + "/cdp", {"method": "Browser.getVersion"})
        go("POST " + S + "/cdp", {"method": "Browser.getVersion"})
        go("POST " + P + "/tracing/start", {})
        go("POST " + P + "/tracing/stop", {})
        go("POST " + P + "/recording", {"durationMs": 500}, want=(200, 501))
        go("POST " + P + "/recording/start", {}, want=(200, 501))
        go("POST " + P + "/recording/stop", {}, want=(200, 400, 409, 501))

        # A download that the page started.
        guid = self.download()
        if guid:
            go("GET " + P + "/downloads/{guid}", guid=guid)
            go("GET " + P + "/downloads/{guid}/file", guid=guid, want=(200, 409))
            go("DELETE " + P + "/downloads/{guid}", guid=guid)

        # The way through the history.
        go("POST " + P + "/navigate", {"url": site + "/products"})
        go("POST " + P + "/back", {})
        go("POST " + P + "/forward", {})
        entries = go("GET " + P + "/history").get("entries") or [{}]
        go("POST " + P + "/history/goto", {"entryId": entries[0].get("id", 0)})
        go("POST " + P + "/history/goto", {"entryId": 987654321}, want=(404,))  # an entry the page never had
        go("POST " + P + "/navigate", {"url": site + "/"})
        go("POST " + P + "/evaluate", {"expression": "setTimeout(() => { location.href = '/article' }, 300); 1"})
        go("POST " + P + "/wait-for-navigation", {"timeout": 5000})
        go("POST " + P + "/navigate", {"url": site + "/form"})
        go("POST " + P + "/submit", {"selector": "#contact"})

        # A socket is asked for with a plain request.
        go("GET " + S + "/ws", want=(400,))

        # The operations that take a page of their own.
        go("POST /api/v1/extract", {"url": site + "/products", "root": ".card", "fields": [{"name": "title", "selector": "a"}]})
        go("POST /api/v1/automate", {"url": site + "/", "steps": [{"type": "evaluate", "expression": "1"}]})
        pdf = self.send(self.by_label["GET /api/v1/pdf"], self.args.key, query={"url": site + "/"}, record=False, timeout=90)[2]
        go("POST /api/v1/pdf/info", {"pdfBase64": base64.b64encode(pdf).decode()})

    def mode_sweep(self):
        """Every operation that has to be asked something real before it answers 200, asked with a request that works.
        Schemathesis writes requests from the schemas, and what it names is nothing the server has (an element, a
        request, a job), so most of what it gets is the 404 and the 400. The examples of the document name pages the
        fixture site does not have. This probe makes the things exist (a form on the page, a request in its log, a
        popup, a job that has run, a key by its name) and asks each operation once, so that the answer that the
        document lists first is seen to happen, held to its schema like every other answer."""
        self.create_page()
        go = self.go
        go("POST " + _PAGE + "/navigate", {"url": SITE + "/form"})
        log = go("GET " + _PAGE + "/network/requests").get("requests") or []
        document = next((r for r in log if r.get("resourceType") == "Document"), log[0] if log else {})
        ids = {"requestId": document.get("requestId", "none")}
        ids["jobId"] = go("POST /api/v1/jobs", {"type": "text", "request": {"url": SITE + "/"}}, want=(202,)).get("id", "none")
        for _ in range(60):  # there is a result to fetch once the job has run
            if go("GET /api/v1/jobs/{jobId}", **ids).get("status") in ("succeeded", "failed", "canceled"):
                break
            time.sleep(0.5)
        else:
            self.problems.append("sweep: the job did not finish")
        keys = go("GET /api/v1/admin/keys").get("keys") or []
        ids["name"] = next((k["name"] for k in keys if k.get("name")), "none")
        for label, body, query in SWEEP:
            go(label, body, query, **ids)
        for label, body, named, status in REFUSED:
            go(label, body, want=(status,), **named)
        # An operation that can run in a session that the server holds answers 404 when that session is not there. Every one
        # is asked: left to the generated requests, whether a run ever names a session to one of them is luck.
        for o in self.ops:
            fields = self.body_properties(o)
            if o.method == "POST" and "{" not in o.path and "404" in o.op["responses"] and "sessionId" in fields:
                page = {"url": SITE + "/form"} if "url" in fields else {}
                go(o.label, {**page, "sessionId": UNKNOWN["sessionId"], **IN_SESSION.get(o.label, {})}, want=(404,))
        # A job that is still to run has no result to give, and is canceled instead of deleted.
        queued = go("POST /api/v1/jobs", {"type": "text", "request": {"url": SITE + "/"}, "delayMs": 600000}, want=(202,)).get("id", "none")
        go("GET /api/v1/jobs/{jobId}/result", want=(409,), jobId=queued)
        go("DELETE /api/v1/jobs/{jobId}", jobId=queued)
        # A page that was never opened on anything has no origin to hold a clipboard for.
        blank = go("POST " + _SESSION + "/pages", {}).get("page", {}).get("id", "none")
        go("GET " + _PAGE + "/clipboard", pageId=blank, want=(422,))
        go("PUT " + _PAGE + "/clipboard", {"text": "x"}, pageId=blank, want=(422,))
        # What needs no id and no query asks for nothing that is written down.
        swept = {label for label, _, _ in SWEEP}
        for o in self.ops:
            required = [prm for prm in o.op.get("parameters", []) if prm.get("in") == "query" and prm.get("required")]
            if o.method == "GET" and "{" not in o.path and self.usable(o) and not required and o.label not in swept:
                go(o.label)

    def mode_script(self):
        """A script of the caller's that throws is a 422, on every operation that takes one: the scripts that wait
        for something, the expression to evaluate and the steps of a sequence."""
        self.create_page()
        hosts = itertools.count(1000)
        boom = "(() => { throw new Error('contract') })()"
        page = "https://example.com/"
        api = self.args.url.rstrip("/") + "/api/v1"
        req = urllib.request.Request(f"{api}/sessions/{self.ids['sessionId']}/pages/{self.ids['pageId']}/navigate", data=json.dumps({"url": page}).encode(), method="POST", headers={"X-API-Key": self.args.key, "Content-Type": "application/json"})
        urllib.request.urlopen(req, timeout=60).read()  # a script that waits needs a page to wait on
        shapes = {  # the operations that name their pages somewhere else than a url at the top
            "POST /api/v1/compare": lambda extra: {"before": {"url": page}, "after": {"url": page}, **extra},
        }

        def one(o):
            props = self.body_properties(o) if self.has_body(o) else {}
            if "steps" in props and props["steps"].get("type") == "array":
                extra = {"steps": [{"type": "evaluate", "expression": boom}]}
            elif "waitForFunction" in props:
                extra = {"waitForFunction": boom}
            elif "expression" in props:
                extra = {"expression": boom}
            elif "function" in props:
                extra = {"function": boom}
            else:
                return
            base = self.minimal_body(o)
            body = shapes[o.label](extra) if o.label in shapes else {**base, **({"url": page} if "url" in props else {}), **extra}
            self.send_when_a_slot_is_free(o, self.key_for(o), body=body, ids=self.ids)
            if "steps" in props and props["steps"].get("type") == "array":
                # A sequence answers with the status of the step that failed: an element that is not there, a
                # wait that runs out, a way forward that does not exist, a page that cannot be loaded.
                n = next(hosts)
                for step in (
                    {"type": "click", "selector": "#no-such-element-here", "timeout": 500},
                    {"type": "wait", "selector": "#no-such-element-here", "state": "visible", "timeout": 300},
                    {"type": "forward"},
                    {"type": "navigate", "url": f"https://d{n}.down.example.com/"},
                ):
                    self.send_when_a_slot_is_free(o, self.key_for(o), body={**body, "steps": [step]}, ids=self.ids)

        # One at a time: what is asked of a page waits for the turn of the page, and these ask it for scripts that wait.
        self.each(one, [o for o in self.ops if o.heavy and self.usable(o)], workers=1)

    def mode_idempotency(self):
        """An Idempotency-Key that comes back with another request is a 422, and one that comes back while the first
        request is still running is a 409. Only the operations that create something take a key."""
        self.create_page()
        slow = {"url": "https://slow.example.com/slow?seconds=3"}
        for o in [o for o in self.ops if o.op.get("x-surfmonkey-idempotent")]:
            key = self.key_for(o)
            body = dict(self.valid_request(o)[0] or {})
            if o.path.endswith("/pages"):
                body = slow  # the first request takes a while: the second one finds it running
            reuse = f"contract-reuse-{abs(hash(o.label))}"
            self.send(o, key, body=body, ids=self.ids, headers={"Idempotency-Key": reuse})
            self.send(o, key, body={**body, "contractOther": True}, ids=self.ids, headers={"Idempotency-Key": reuse})  # another request: 422
            for attempt in range(8):  # the same request twice at once: the later one finds the first running
                running = f"contract-running-{abs(hash(o.label))}-{attempt}"
                statuses = []

                def ask(_):
                    statuses.append(self.send(o, key, body=body, ids=self.ids, headers={"Idempotency-Key": running})[0])

                threads = [threading.Thread(target=ask, args=(i,)) for i in range(4)]
                for t in threads:
                    t.start()
                    time.sleep(0.02)
                for t in threads:
                    t.join()
                if 409 in statuses:
                    break

    def mode_busy(self):
        """A page that stays busy for longer than a request waits for it answers 504 to what is asked of it
        meanwhile: everything that is asked of a page takes its turn. The probe keeps a page busy with a wait that
        cannot end and asks every operation of the session and its pages in the meantime. It needs a server whose
        request timeout is short (run.sh starts one), or each request would wait a quarter of a minute."""
        self.create_page()
        by_label = {o.label: o for o in self.ops}
        # One script that runs for a minute and a half: the page is the script's until it ends. (A wait for an
        # element lets go of the page between its polls, which is how other requests slip in.)
        hold = by_label["POST /api/v1/sessions/{sessionId}/pages/{pageId}/evaluate"]
        hold_body = {"expression": "new Promise((done) => setTimeout(() => done(1), 90000))", "timeout": 100000}
        stop = threading.Event()
        ids = dict(self.ids, area="local")  # a storage area that exists, so that the request reaches the page

        def holder():
            while not stop.is_set():
                self.send(hold, self.args.key, body=hold_body, ids=self.ids, timeout=110)

        thread = threading.Thread(target=holder, daemon=True)
        thread.start()
        time.sleep(1)

        def one(o):
            body, query = self.valid_request(o)
            for _ in range(4):  # a request that comes between two scripts is served: it asks again
                # What does not bound its wait for the page ends when the client does: that is not an answer.
                status = self.send(o, self.key_for(o), body=body, ids=ids, query=query, timeout=10, quiet=True)[0]
                if status in (0, 504):
                    break

        asked = [o for o in self.ops if "{sessionId}" in o.path and not o.admin and self.usable(o)]
        # What ends the session or the page ends the wait, too: it goes last.
        last = [o for o in asked if o.method == "DELETE" and (o.path.endswith("/pages/{pageId}") or o.path.endswith("/sessions/{sessionId}"))]
        self.each(one, [o for o in asked if o not in last], workers=6)
        self.each(one, last, workers=1)
        stop.set()

    def mode_switched_off(self):
        """Two things can be switched off: the circuit breaker (limits.breaker.enabled), and what is asked of one host
        of it is then a 404, and the persistence of sessions, which the snapshot of them needs (409)."""
        by_label = {o.label: o for o in self.ops}
        for o in self.ops:
            if "/admin/breaker" in o.path:
                self.send(o, self.args.admin_key, body={} if o.method == "POST" else None, ids={"host": "example.com"})
        self.send(by_label["POST /api/v1/admin/sessions/snapshot"], self.args.admin_key, body={})

    def mode_stream(self):
        self.create_page()

        def one(o):
            for ids in (self.ids, {}):  # a page that is there, and one that is not
                self.peek(o, ids)
            if o.path.endswith("/screencast"):
                self.peek(o, self.ids, {"format": "bogus"})  # a format that there is no frame in

        self.each(one, [o for o in self.ops if o.streams], workers=2)

    def mode_admin(self):
        """What changes the server for everything after it: the drain, the browser restart, the reload and the
        end of every session. It is the last thing the main server is asked."""
        key = self.args.admin_key
        by_label = {o.label: o for o in self.ops}
        for label, body in (
            ("POST /api/v1/admin/keys", {"name": "contract-probe"}),
            ("PATCH /api/v1/admin/keys/{name}", {"disabled": True}),
            ("DELETE /api/v1/admin/keys/{name}", None),
            ("POST /api/v1/admin/breaker/{host}/trip", {}),  # the host is exempt (tools/contract/server.yaml): 409
            ("DELETE /api/v1/admin/drain", None),  # nothing is draining: 409
            ("POST /api/v1/admin/drain", {}),
            ("GET /api/v1/admin/drain", None),
            ("GET /readyz", None),  # a server that drains is not ready: 503
            ("GET /health", None),
            ("GET /healthz", None),
            ("DELETE /api/v1/admin/drain", None),
            ("POST /api/v1/admin/browser/restart", None),
            ("POST /api/v1/admin/reload", None),
            ("GET /api/v1/admin/sessions", None),
            ("DELETE /api/v1/admin/sessions", None),
        ):
            self.send(by_label[label], key, body=body, ids={"host": "exempt.example.com", "name": "contract-probe"})

    def mode_body_limit(self):
        self.create_page()
        big = {"padding": "a" * (self.args.body_limit * 4)}

        def one(o):
            if self.has_body(o) and self.usable(o):
                self.send(o, self.key_for(o), body=big, ids=self.ids)  # over the limit: 413

        self.each(one, self.ops)
        # This server hands out no download larger than a byte (limits.maxDownloadBytes): 413.
        guid = self.download()
        if guid:
            self.go("GET " + _PAGE + "/downloads/{guid}/file", want=(413,), guid=guid)

    def mode_rate_limit(self):
        def one(o):
            if self.usable(o):
                for _ in range(2):
                    self.send(o, self.key_for(o), body={} if self.has_body(o) else None)  # the second finds no token: 429
            elif not o.public:
                for _ in range(2):
                    self.peek(o, {})  # a stream is counted like any request

        # One after the other: the point is that the bucket is empty by the time the next one comes.
        for o in self.ops:
            one(o)

    def mode_slots(self):
        self.create_page()
        holder = threading.Thread(
            target=lambda: urllib.request.urlopen(
                urllib.request.Request(
                    self.args.url.rstrip("/") + "/api/v1/screenshot",
                    data=json.dumps({"url": "https://slow.example.com/slow?seconds=25", "timeout": 30000}).encode(),
                    headers={"X-API-Key": self.args.key, "Content-Type": "application/json"},
                    method="POST",
                ),
                timeout=40,
            ).read(),
            daemon=True,
        )
        holder.start()
        time.sleep(3)  # the one slot is taken now

        def one(o):
            if o.heavy and self.usable(o):
                self.send(o, self.key_for(o), body={"url": "https://example.com/"} if self.has_body(o) else None, ids=self.ids)  # no slot in time: 503

        self.each(one, self.ops, workers=24)

    def run(self):
        getattr(self, "mode_" + self.args.mode.replace("-", "_"))()
        self.out.close()
        for p in self.problems:
            print("probe:", p, file=sys.stderr)
        return 1 if self.problems else 0


def browser_pids(payload):
    """The process ids of the browsers in the answer of GET /api/v1/system/info."""
    try:
        return [i["pid"] for i in json.loads(payload).get("instances") or [] if i.get("pid")]
    except (ValueError, AttributeError, TypeError):
        return []


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("mode", choices=["auth", "input", "missing", "upstream", "closed", "unhealthy", "script", "idempotency", "happy", "sweep", "stream", "admin", "body-limit", "rate-limit", "slots", "busy", "switched-off"])
    ap.add_argument("--doc", required=True)
    ap.add_argument("--url", required=True)
    ap.add_argument("--observed", required=True)
    ap.add_argument("--key", default="contract-user-key")
    ap.add_argument("--admin-key", default="contract-admin-key")
    ap.add_argument("--capture-key", default="contract-capture-only-key")
    ap.add_argument("--sessions-key", default="contract-sessions-only-key")
    ap.add_argument("--body-limit", type=int, default=1024, help="the maxBodyBytes of the server the body-limit mode talks to")
    sys.exit(Probe(ap.parse_args()).run())


if __name__ == "__main__":
    main()
