"""A red gate's red tests, in the form base.py runs them again on the base: go test's from the streams the gate
left in its run directory, a self-test suite whole. A red step that is neither is named as not compared."""

from __future__ import annotations

import json
import os
import re

import gotest
import shell

MODULE = "github.com/rezzminator/professor/pfm"
STREAMS = {"pfm.unit": ("unit.json", "jail"), "pfm.e2e": ("e2e.json", "e2e"), "pfm.unit-proof": ("unit-proof/tests.json", "")}
SUITES = {"pfm.self.": "pfm/scripts", "templates.fence.": "infra/fence/tests"}


def failing(path, tags, step):
    """One red a package with a failing test."""
    said = {}
    try:
        with open(path, encoding="utf-8", errors="replace") as source:
            for line in source:
                if '"Action":"output"' in line:
                    event = json.loads(line)
                    said.setdefault(event.get("Package", ""), []).append(event.get("Output", ""))
    except (OSError, ValueError):
        return []  # the step died before its stream was whole: the caller names the step
    found = []
    for package, lines in sorted(said.items()):
        folder = "pfm" + package[len(MODULE):]
        output = gotest.Output("".join(lines), folder)
        names = [name for name, word in output.verdicts.items() if word == "FAIL" and "/" not in name]
        names += [output.crashed] if output.crashed and output.crashed not in names else []
        if names:
            found.append({"label": f"{step} {folder}/", "run": "go", "folder": folder, "tags": tags, "names": names,
                          "said": [row["what"] for row in output.failures]})
    return found


def suite(step):
    """The script a self-test step runs, or none."""
    for start, folder in SUITES.items():
        for name in sorted(os.listdir(os.path.join(shell.ROOT, folder))) if step.startswith(start) else ():
            if name.lower() == f"{step[len(start):]}_test.sh":
                return f"{folder}/{name}"
    named = re.fullmatch(r"templates\.(test|gate|unit-path)-tests", step)
    return f"scripts/test-{named[1]}.sh" if named else ""


def of(folder, steps):
    """(the red tests of these red steps, the steps that have none to run again)"""
    found, apart = [], []
    for step in steps:
        if step in STREAMS:
            name, tags = STREAMS[step]
            rows = failing(os.path.join(folder, name), tags, step)
        elif suite(step):
            try:
                with open(os.path.join(folder, "steps", f"{step}.log"), encoding="utf-8", errors="replace") as log:
                    rows = [{"label": step, "run": "shell", "argv": ["bash", suite(step)], "names": [],
                             "said": [row["what"] for row in shell.places(log.read())]}]
            except OSError:
                rows = []  # it died before it wrote its words: named as not compared
        else:
            rows = []
        found += rows
        apart += [] if rows else [step]
    return found, apart
