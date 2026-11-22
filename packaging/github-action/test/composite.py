"""Runs the steps of action.yml the way a runner does, so that the wiring between them is tested too.

A runner is not available here, so this is a small stand-in: it reads action.yml, evaluates the few
expressions the file uses (inputs.*, steps.<id>.outputs.*, github.action_path, runner.os, always(),
failure()), gives every step its own GITHUB_OUTPUT file, carries GITHUB_ENV and GITHUB_PATH from one
step to the next and runs each `run:` step with bash. Steps that `uses:` another action are skipped
(there is only the artifact upload). It does not know the rest of the expression language, and fails
when action.yml uses something it does not.
"""

from __future__ import annotations

import os
import re
import subprocess
import tempfile
from pathlib import Path
from typing import Dict, List

import yaml

ACTION_DIR = Path(__file__).resolve().parent.parent


class Result:
    def __init__(self) -> None:
        self.steps: Dict[str, Dict[str, str]] = {}  # id -> outputs
        self.outcomes: Dict[str, str] = {}  # step name -> success, failure, skipped
        self.output: List[str] = []  # what the steps printed
        self.env: Dict[str, str] = {}  # what the steps exported with GITHUB_ENV
        self.path: List[str] = []
        self.failed = False

    def text(self) -> str:
        return "".join(self.output)


def parse_file_commands(path: Path) -> Dict[str, str]:
    values: Dict[str, str] = {}
    lines = path.read_text().splitlines() if path.exists() else []
    index = 0
    while index < len(lines):
        line = lines[index]
        head = line.split("=", 1)[0]
        if "<<" in line and "<<" in head:
            name, delimiter = line.split("<<", 1)
            block = []
            index += 1
            while lines[index] != delimiter:
                block.append(lines[index])
                index += 1
            values[name] = "\n".join(block)
        elif "=" in line:
            name, value = line.split("=", 1)
            values[name] = value
        index += 1
    return values


def run_action(inputs: Dict[str, str], workdir: Path, base_env: Dict[str, str] = None, runner_os: str = "Linux") -> Result:
    spec = yaml.safe_load((ACTION_DIR / "action.yml").read_text())
    values = {name: str(meta.get("default", "")) for name, meta in spec["inputs"].items()}
    values["token"] = "ghs_test_token"  # default: ${{ github.token }}
    unknown = set(inputs) - set(values)
    if unknown:
        raise AssertionError(f"action.yml has no input {sorted(unknown)}")
    values.update(inputs)

    result = Result()
    env = dict(os.environ if base_env is None else base_env)
    for name in [k for k in env if k.startswith("INPUT_")]:
        del env[name]
    scratch = Path(tempfile.mkdtemp(prefix="composite-", dir=os.environ.get("RUNNER_TEMP")))
    env_file = scratch / "env"
    path_file = scratch / "path"
    summary_file = scratch / "summary"
    for file in (env_file, path_file, summary_file):
        file.write_text("")
    env.update(RUNNER_TEMP=str(scratch), RUNNER_OS=runner_os, GITHUB_ENV=str(env_file), GITHUB_PATH=str(path_file), GITHUB_STEP_SUMMARY=str(summary_file))
    env.setdefault("RUNNER_TOOL_CACHE", str(scratch / "toolcache"))
    env.setdefault("RUNNER_ARCH", "X64")

    def expression(text: str):
        text = text.strip()
        known = re.sub(r"\b(github\.action_path|github\.token|runner\.os)\b", "", text)
        if re.search(r"\b(github|secrets|vars|env|matrix|needs|job|runner)\.", known):
            raise AssertionError(f"the simulator does not know this expression: {text}")
        text = re.sub(r"\binputs\.([a-z-]+)", lambda m: repr(values[m.group(1)]), text)
        text = re.sub(r"\bsteps\.([a-z]+)\.outputs\.([a-z-]+)", lambda m: repr(result.steps.get(m.group(1), {}).get(m.group(2), "")), text)
        text = text.replace("github.action_path", repr(str(ACTION_DIR))).replace("github.token", repr(values["token"]))
        text = text.replace("runner.os", repr(runner_os)).replace("always()", "True").replace("failure()", repr(result.failed))
        text = text.replace("&&", " and ").replace("||", " or ")
        return eval(text, {"__builtins__": {}}, {})  # noqa: S307 - the expressions are the ones in action.yml

    def substitute(text: str) -> str:
        return re.sub(r"\$\{\{(.*?)\}\}", lambda m: str(expression(m.group(1))), text)

    for index, step in enumerate(spec["runs"]["steps"]):
        name = substitute(step.get("name", f"step {index}"))
        condition = step.get("if")
        if condition is not None:
            condition = str(condition).strip()
            if condition.startswith("${{") and condition.endswith("}}"):
                condition = condition[3:-2]
            wanted = bool(expression(condition))
        else:
            wanted = not result.failed  # success() is the default
        if not wanted:
            result.outcomes[name] = "skipped"
            continue
        if "uses" in step:
            result.outcomes[name] = "skipped"  # another action; not run here
            continue

        output_file = scratch / f"output-{index}"
        output_file.write_text("")
        step_env = dict(env)
        step_env["GITHUB_OUTPUT"] = str(output_file)
        for key, value in (step.get("env") or {}).items():
            step_env[key] = substitute(str(value))
        script = scratch / f"step-{index}.sh"
        script.write_text(substitute(step["run"]))
        shell = step.get("shell", "bash")
        assert shell == "bash", f"{name}: a composite step has to name its shell"
        proc = subprocess.run(["bash", "-e", str(script)], cwd=workdir, env=step_env, capture_output=True, text=True, timeout=600)
        result.output.append(proc.stdout + proc.stderr)
        outputs = parse_file_commands(output_file)
        if step.get("id"):
            result.steps[step["id"]] = outputs
        env.update(parse_file_commands(env_file))
        result.env = parse_file_commands(env_file)
        result.path = [line for line in path_file.read_text().splitlines() if line]
        if proc.returncode != 0:
            result.outcomes[name] = "failure"
            result.failed = True
        else:
            result.outcomes[name] = "success"
    result.summary = summary_file.read_text()
    return result
