#!/usr/bin/env python3
"""Checks the platform configurations of the deployment examples with the
parsers and schemas that the platforms publish, which the Go tests in this
directory do not use:

  fly/fly.toml          parses as TOML (a real parser) and has the tables Fly.io reads
  railway/railway.json  validates against Railway's JSON Schema

Needs Python 3.11 or later and the jsonschema package. The schema is fetched
from the address in railway.json's $schema, or read from --railway-schema.

    python3 -I deploy/check-platform-configs.py [--railway-schema FILE]
"""
import argparse
import json
import sys
import tomllib
import urllib.request
from pathlib import Path

import jsonschema

here = Path(__file__).resolve().parent


def check_fly() -> list[str]:
    errors = []
    with open(here / "fly" / "fly.toml", "rb") as f:
        fly = tomllib.load(f)
    for key in ("app", "primary_region", "kill_signal", "kill_timeout"):
        if key not in fly:
            errors.append(f"fly.toml has no top-level {key}")
    if not isinstance(fly.get("kill_timeout"), int):
        errors.append("fly.toml: kill_timeout is a whole number of seconds")
    if "image" not in fly.get("build", {}):
        errors.append("fly.toml: [build] has no image")
    service = fly.get("http_service", {})
    for key in ("internal_port", "auto_stop_machines", "min_machines_running"):
        if key not in service:
            errors.append(f"fly.toml: [http_service] has no {key}")
    if not service.get("checks"):
        errors.append("fly.toml: [http_service] has no health check")
    if not fly.get("vm"):
        errors.append("fly.toml has no [[vm]] section")
    return errors


def check_railway(schema_file: str | None) -> list[str]:
    document = json.loads((here / "railway" / "railway.json").read_text())
    if schema_file:
        schema = json.loads(Path(schema_file).read_text())
    else:
        # Railway's site refuses the default user agent of urllib.
        request = urllib.request.Request(document["$schema"], headers={"User-Agent": "surfmonkey-deploy-checks"})
        with urllib.request.urlopen(request, timeout=60) as response:
            schema = json.load(response)
    validator = jsonschema.validators.validator_for(schema)(schema)
    return [f"railway.json: {'/'.join(map(str, e.absolute_path)) or '(root)'}: {e.message}" for e in validator.iter_errors(document)]


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--railway-schema", help="a local copy of Railway's JSON Schema")
    args = parser.parse_args()
    errors = check_fly() + check_railway(args.railway_schema)
    for e in errors:
        print(f"error: {e}", file=sys.stderr)
    if not errors:
        print("ok: fly.toml parses and railway.json matches Railway's schema")
    return 1 if errors else 0


if __name__ == "__main__":
    sys.exit(main())
