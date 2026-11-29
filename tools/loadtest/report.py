#!/usr/bin/env python3
"""Turns what k6 measured into the baseline of a release.

    report.py --summary summary.json --info info.json --profile baseline --callers 4 --seconds 30 --k6 "k6 v1.4.0" \
              --json baseline.json --markdown baseline.md [--update-docs FILE]

summary.json is the export of `k6 run --summary-export` of scenarios.js, info.json is the answer of
GET /api/v1/system/info after the run. The report has one row per scenario (throughput, latency at the median,
the 95th and the 99th percentile, and the share of requests that failed) and the machine they were measured on,
because a number without its machine is not one.

--update-docs puts the table in the page that publishes it, between the markers

    <!-- baselines:start -->
    <!-- baselines:end -->

newest release first. A release that is in the page already is replaced, so that a rerun does not add a row.
"""
import argparse
import datetime
import json
import os
import platform
import re
import sys

START = "<!-- baselines:start -->"
END = "<!-- baselines:end -->"
KEEP = 6  # releases kept in the page; the older ones stay in the assets of their release

# (scenario, what the row says, what an iteration is)
SCENARIOS = [
    ("health", "`GET /health`, offered at 500 requests/s", "request"),
    ("screenshot", "`POST /api/v1/screenshot`, JPEG of the fixture article", "screenshot"),
    ("pdf", "`POST /api/v1/pdf`, A4 of the fixture article", "PDF"),
    ("content", "`POST /api/v1/content`, HTML of the fixture product list", "page"),
    ("session", "A session flow: create the session, open a page, evaluate, delete the session", "flow"),
    ("mixed", "Mixed: 60 % screenshots, 20 % PDFs, 20 % content", "request"),
]


def values(summary, name):
    """The numbers of a metric. k6 writes them flat in the legacy export and under "values" in the other one."""
    entry = summary.get("metrics", {}).get(name)
    if entry is None:
        return None
    return entry.get("values", entry)


def duration(name, seconds):
    """How long a scenario ran, as scenarios.js sets it: the health check at most 15 seconds, the rest `seconds`."""
    return min(seconds, 15) if name == "health" else seconds


def scenario(summary, name, seconds=30):
    """What one scenario did, or None when it did not run.

    Throughput is the iterations of the scenario over the time it ran: the rate that k6 exports for a counter is over
    the time of the whole test, in which the scenarios run one after the other, so it is far too low."""
    done = values(summary, f"iterations{{scenario:{name}}}")
    if not done or not done.get("count"):
        return None
    if name == "session":
        latency = values(summary, "session_flow_ms") or {}
    else:
        latency = values(summary, f"http_req_duration{{scenario:{name}}}") or {}
    failed = values(summary, f"http_req_failed{{scenario:{name}}}") or {}
    checks = values(summary, f"checks{{scenario:{name}}}") or {}
    return {
        "iterations": int(done["count"]),
        "perSecond": round(int(done["count"]) / duration(name, seconds), 2),
        "p50": round(latency.get("med", latency.get("p(50)", 0.0)), 1),
        "p95": round(latency.get("p(95)", 0.0), 1),
        "p99": round(latency.get("p(99)", 0.0), 1),
        "max": round(latency.get("max", 0.0), 1),
        # k6 calls the share of failed requests "value" (or "rate" in some versions)
        "failedRequests": round(failed.get("value", failed.get("rate", 0.0)), 4),
        "failedChecks": int(checks.get("fails", 0)),
    }


def memory_mib():
    try:
        with open("/proc/meminfo", encoding="utf-8") as f:
            for line in f:
                if line.startswith("MemTotal:"):
                    return round(int(line.split()[1]) / 1024)
    except OSError:
        pass
    return None


def machine(info):
    info = info or {}
    browser = info.get("browser", {}) or {}
    build = info.get("version", {}) or {}
    return {
        "os": f"{platform.system().lower()}/{platform.machine().replace('x86_64', 'amd64').replace('aarch64', 'arm64')}",
        "cpus": os.cpu_count(),
        "memoryMiB": memory_mib(),
        "browser": browser.get("product", ""),
        "browserSource": browser.get("source", ""),
        "poolSize": browser.get("instances"),
        "version": build.get("version", ""),
        "commit": (build.get("commit") or "")[:12],
    }


def build(summary, info, profile, callers, k6, seconds=30):
    scenarios = {}
    for name, _, _ in SCENARIOS:
        row = scenario(summary, name, seconds)
        if row:
            scenarios[name] = row
    return {
        "date": datetime.date.today().isoformat(),
        "profile": profile,
        "callers": callers,
        "seconds": seconds,
        "tool": k6,
        "machine": machine(info),
        "scenarios": scenarios,
    }


def rate(per_second):
    return f"{per_second:.1f}/s" if per_second < 100 else f"{per_second:.0f}/s"


def ms(v):
    return f"{v:.0f} ms" if v < 10000 else f"{v / 1000:.1f} s"


def release_name(version):
    """`v1.2.3` for a release, `Unreleased` for what is not one: a build from a checkout (the pseudo-version that go
    gives it, a dirty tree, 0.0.0-dev) or one that does not say. A commit is not named, since a hash does not
    outlive a rewrite of the history."""
    v = (version or "").lstrip("v")
    if re.fullmatch(r"\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?", v) and not re.search(r"\d{14}|-dev$", v):
        return f"v{v}"
    return "Unreleased"


def heading(report):
    return f"### {release_name(report['machine']['version'])}"


def machine_line(report):
    """What the numbers were measured on: a number without its machine is not one."""
    m = report["machine"]
    browser = m["browser"].replace("HeadlessChrome", "Chrome") or "browser unknown"
    if m["browserSource"]:
        browser += f" ({m['browserSource']})"
    cpus = f"{m['cpus']} vCPU" if m["cpus"] else ""
    mem = f"{m['memoryMiB'] / 1024:.1f} GiB" if m["memoryMiB"] else ""
    parts = [browser, m["os"], ", ".join(x for x in (cpus, mem) if x)]
    return ", ".join(p for p in parts if p) + f"; measured on {report['date']}."


def markdown(report):
    rows = ["| Scenario | Throughput | p50 | p95 | p99 | Failed |", "| --- | --- | --- | --- | --- | --- |"]
    for name, label, _ in SCENARIOS:
        row = report["scenarios"].get(name)
        if not row:
            continue
        callers = report["callers"] * 2 if name == "mixed" else report["callers"]
        who = "" if name == "health" else f", {callers} callers"
        rows.append(f"| {label}{who} | {rate(row['perSecond'])} | {ms(row['p50'])} | {ms(row['p95'])} | {ms(row['p99'])} | {row['failedRequests'] * 100:.1f} % |")
    note = (
        f"Measured with {report['tool']}: {report['profile']} profile, each scenario on its own for {report['seconds']} seconds after a warm-up, "
        f"the server a default install (pool of {report['machine']['poolSize']}), k6 on the same machine. "
        "Throughput counts what a row names (a flow for the session row), latency is of the request (of the flow for the session row)."
    )
    if report["profile"] != "baseline":
        note = f"**A {report['profile']} run: the numbers mean nothing.** " + note
    return heading(report) + "\n\n" + machine_line(report) + "\n\n" + "\n".join(rows) + "\n\n" + note + "\n"


def update_docs(path, section):
    with open(path, encoding="utf-8") as f:
        text = f.read()
    if START not in text or END not in text:
        raise SystemExit(f"report: {path} has no {START} ... {END} block")
    head, rest = text.split(START, 1)
    body, tail = rest.split(END, 1)
    sections = [s.strip("\n") for s in re.split(r"(?m)^(?=### )", body) if s.strip()]
    version = section.splitlines()[0]
    # The same release is not listed twice, and what goes in is what the newest one says. A release replaces the
    # numbers of the build before it that were not one.
    sections = [s for s in sections if s.splitlines()[0] != version]
    if version != "### Unreleased":
        sections = [s for s in sections if s.splitlines()[0] != "### Unreleased"]
    sections.insert(0, section.strip("\n"))
    sections = sections[:KEEP]
    new = START + "\n\n" + "\n\n".join(sections) + "\n\n" + END
    with open(path, "w", encoding="utf-8") as f:
        f.write(head + new + tail)


def main(argv=None):
    ap = argparse.ArgumentParser()
    ap.add_argument("--summary", required=True)
    ap.add_argument("--info", required=True)
    ap.add_argument("--profile", default="baseline")
    ap.add_argument("--callers", type=int, default=4)
    ap.add_argument("--seconds", type=int, default=30, help="the length of each scenario")
    ap.add_argument("--k6", default="k6")
    ap.add_argument("--json")
    ap.add_argument("--markdown")
    ap.add_argument("--update-docs")
    args = ap.parse_args(argv)

    with open(args.summary, encoding="utf-8") as f:
        summary = json.load(f)
    with open(args.info, encoding="utf-8") as f:
        info = json.load(f)
    report = build(summary, info, args.profile, args.callers, args.k6, args.seconds)
    if not report["scenarios"]:
        print("report: the summary has none of the scenarios of scenarios.js", file=sys.stderr)
        return 1
    text = markdown(report)
    if args.json:
        with open(args.json, "w", encoding="utf-8") as f:
            json.dump(report, f, indent=2)
            f.write("\n")
    if args.markdown:
        with open(args.markdown, "w", encoding="utf-8") as f:
            f.write(text)
    if args.update_docs:
        if args.profile != "baseline":
            print("report: a smoke run is not published", file=sys.stderr)
            return 1
        update_docs(args.update_docs, text)
    return 0


if __name__ == "__main__":
    sys.exit(main())
