#!/usr/bin/env python3
"""Validates the Scoop and winget manifests that tools/pkgmanifests rendered
against the schemas their package managers publish.

    validate.py RENDERED-DIR VERSION [--schemas DIR]

The schemas are downloaded from the repositories of Scoop and of winget-cli,
and kept in --schemas (default: a temporary directory) so that a second run is
offline. Needs jsonschema and PyYAML (pip install jsonschema pyyaml).
"""
import argparse
import json
import sys
import tempfile
import time
import urllib.request
from pathlib import Path

import jsonschema
import yaml

WINGET_SCHEMA_VERSION = "1.10.0"  # ManifestVersion of packaging/winget
WINGET_URL = (
    "https://raw.githubusercontent.com/microsoft/winget-cli/master/schemas/JSON/manifests/"
    f"v{WINGET_SCHEMA_VERSION}/manifest.{{kind}}.{WINGET_SCHEMA_VERSION}.json"
)
SCOOP_URL = "https://raw.githubusercontent.com/ScoopInstaller/Scoop/master/schema.json"
PACKAGE = "NewFoundCodes.Surfmonkey"
WINGET_FILES = (  # file name suffix, schema kind, ManifestType
    ("", "version", "version"),
    (".installer", "installer", "installer"),
    (".locale.en-US", "defaultLocale", "defaultLocale"),
)


class Loader(yaml.SafeLoader):
    """YAML 1.1 turns 2026-11-22 into a date; winget reads it as the string."""


Loader.yaml_implicit_resolvers = {
    key: [(tag, regexp) for tag, regexp in resolvers if tag != "tag:yaml.org,2002:timestamp"]
    for key, resolvers in yaml.SafeLoader.yaml_implicit_resolvers.items()
}


def download(url: str, waits: tuple = (5, 15, 30, 60)) -> bytes:
    """What is at url. The server of the schemas now and then answers 503, so a failure that can pass is tried again."""
    for wait in (*waits, None):
        try:
            with urllib.request.urlopen(url, timeout=60) as response:  # noqa: S310 (fixed https URLs)
                return response.read()
        except OSError as error:  # which the errors of urllib are, and a timeout and a dropped connection
            status = getattr(error, "code", None)
            if wait is None or (status is not None and status < 500 and status != 429):
                raise  # out of tries, or an answer that asking again will not change
            print(f"{url}: {error}; trying again in {wait} s", file=sys.stderr)
            time.sleep(wait)


def schema(cache: Path, name: str, url: str) -> dict:
    path = cache / name
    if not path.exists():
        path.write_bytes(download(url))
    return json.loads(path.read_text(encoding="utf-8"))


def check(name: str, document: object, spec: dict) -> bool:
    validator_class = jsonschema.validators.validator_for(spec)
    validator_class.check_schema(spec)
    errors = sorted(validator_class(spec).iter_errors(document), key=lambda e: list(e.path))
    print(f"{name}: {'ok' if not errors else f'{len(errors)} error(s)'}")
    for error in errors[:10]:
        print(f"  {'/'.join(map(str, error.path)) or '(document)'}: {error.message[:200]}")
    return not errors


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("rendered", type=Path)
    parser.add_argument("version")
    parser.add_argument("--schemas", type=Path, help="directory to keep the downloaded schemas in")
    args = parser.parse_args()
    cache = args.schemas or Path(tempfile.mkdtemp(prefix="pkgmanifests-schemas-"))
    cache.mkdir(parents=True, exist_ok=True)

    ok = True
    scoop = json.loads((args.rendered / "scoop" / "surfmonkey.json").read_text(encoding="utf-8"))
    ok &= check("scoop surfmonkey.json", scoop, schema(cache, "scoop.json", SCOOP_URL))

    winget = args.rendered / "winget" / "manifests" / "n" / "NewFoundCodes" / "Surfmonkey" / args.version
    for suffix, kind, manifest_type in WINGET_FILES:
        path = winget / f"{PACKAGE}{suffix}.yaml"
        if not path.exists():
            print(f"{path} does not exist: was version {args.version} rendered?")
            return 1
        document = yaml.load(path.read_text(encoding="utf-8"), Loader=Loader)  # noqa: S506 (a safe loader)
        spec = schema(cache, f"winget.{kind}.json", WINGET_URL.format(kind=kind))
        ok &= check(f"winget {path.name}", document, spec)
        for field, want in (
            ("ManifestType", manifest_type),
            ("ManifestVersion", WINGET_SCHEMA_VERSION),
            ("PackageIdentifier", PACKAGE),
            ("PackageVersion", args.version),
        ):
            if document.get(field) != want:
                print(f"  {path.name}: {field} is {document.get(field)!r}, expected {want!r}")
                ok = False
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
