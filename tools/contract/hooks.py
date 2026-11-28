"""Hooks of the contract run.

observed records what every operation answered. The run is told where to write by CONTRACT_OBSERVED. One
line is added for every response, so that a second program can tell which of the documented statuses were
really reached.

before_call steers what the requests ask for. Almost every operation that drives a browser takes a URL, and
a generated one never names a host the server may open, so the answer would be a refusal every time and
the success the document describes would never be held to its schema. Two requests in three have the fields
that name a page or an element set to what the fixture site has; the third keeps what was generated.
"""
import json
import os
import threading
import zlib

import schemathesis

_lock = threading.Lock()
_path = os.environ.get("CONTRACT_OBSERVED")


@schemathesis.check
def observed(ctx, response, case):
    """Not a check: remembers the operation and the status of each response."""
    if _path:
        row = json.dumps({"operation": case.operation.label, "status": response.status_code})
        with _lock, open(_path, "a", encoding="utf-8") as f:
            f.write(row + "\n")


# The fixture site, mapped to example.com by the server of the run, has this.
FIXED = {"url": "https://example.com/", "selector": "h1", "waitForSelector": "h1", "html": "<h1>Contract</h1>"}
# What a request waits for is kept short, so that a page that never answers does not take the budget.
CAPS = {"timeout": 5000, "waitForTimeout": 1000}


def steer(value):
    if isinstance(value, dict):
        for key, item in list(value.items()):
            if key in FIXED and isinstance(item, str):
                value[key] = FIXED[key]
            elif key in CAPS and isinstance(item, int) and not isinstance(item, bool) and item > CAPS[key]:
                value[key] = CAPS[key]
            else:
                steer(item)
    elif isinstance(value, list):
        for item in value:
            steer(item)


@schemathesis.hook
def before_call(ctx, case, **kwargs):
    body = case.body
    if isinstance(body, (dict, list)):
        # The same generated request is steered the same way on every run of a seed.
        if zlib.crc32(json.dumps(body, sort_keys=True, default=str).encode()) % 3:
            steer(body)
