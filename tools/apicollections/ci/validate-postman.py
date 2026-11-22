#!/usr/bin/env python3
"""Check a Postman collection against Postman's published schema for v2.1.0.

usage: validate-postman.py COLLECTION.json [SCHEMA.json]

The schema is fetched from schema.postman.com unless a local copy is given.
Needs the jsonschema package (pip install jsonschema). The schema is JSON
Schema draft 4, which is why this is not an ajv call.
"""
import json
import sys
import urllib.request

import jsonschema

SCHEMA_URL = "https://schema.postman.com/json/collection/v2.1.0/collection.json"
# The server of the schema answers 403 to the default agent of urllib.
USER_AGENT = "surfmonkey-collections-check (+https://surfmonkey.newfoundcodes.com)"


def main() -> int:
    if len(sys.argv) not in (2, 3):
        print(__doc__, file=sys.stderr)
        return 2
    with open(sys.argv[1], encoding="utf-8") as f:
        collection = json.load(f)
    if len(sys.argv) == 3:
        with open(sys.argv[2], encoding="utf-8") as f:
            schema = json.load(f)
    else:
        request = urllib.request.Request(SCHEMA_URL, headers={"User-Agent": USER_AGENT})
        with urllib.request.urlopen(request, timeout=60) as r:  # noqa: S310 (a fixed https URL)
            schema = json.load(r)

    validator = jsonschema.Draft4Validator(schema)
    errors = sorted(validator.iter_errors(collection), key=lambda e: [str(p) for p in e.absolute_path])
    for e in errors[:10]:
        where = "/".join(str(p) for p in list(e.absolute_path)[:8]) or "(root)"
        print(f"{where}: {e.message[:300]}", file=sys.stderr)
    if errors:
        print(f"{sys.argv[1]}: {len(errors)} errors against the Postman collection schema", file=sys.stderr)
        return 1

    requests = sum(len(folder.get("item", [])) for folder in collection["item"])
    print(f"{sys.argv[1]}: valid Postman Collection v2.1.0, {len(collection['item'])} folders, {requests} requests")
    return 0


if __name__ == "__main__":
    sys.exit(main())
