"""Which machine runs the tests: this one, or GitHub's runners while this one is overloaded. GitHub gets the
checkout as it is on disk (infra/fence/journey/ci-run.sh), which is slower than a machine with room to spare
and faster than one without. PFM_CHECK_LOAD (a test's seam) stands for the machine's load."""

from __future__ import annotations

import os
import shutil
import subprocess

LIMIT = 3  # processes a core that run or wait to, over the last minute: above it the machine is overloaded
# The checks a change gets here first: the ones the gate on GitHub leaves out, and the one that mends files.
FIRST = ("rumdl", "codex-markers", "fmt")


def pick():
    """(whether GitHub runs the tests, why; no word where there is nothing to tell)"""
    load, cores = float(os.environ.get("PFM_CHECK_LOAD") or os.getloadavg()[0]), os.cpu_count() or 1
    if load <= LIMIT * cores:
        return False, ""
    busy = f"this machine is overloaded (load {load:.0f} on {cores} cores)"
    if not shutil.which("gh"):
        return False, f"{busy}, yet the tests run here: gh is not installed"
    if subprocess.run(["gh", "auth", "status"], capture_output=True, check=False).returncode:
        return False, f"{busy}, yet the tests run here: gh is not logged in (gh auth login)"
    return True, f"{busy}, so the tests run on GitHub; --here runs them here"


def away(root, jobs, full):
    """(the jobs when GitHub runs the tests, what that leaves out), or None when no test of them can go there:
    pfm's tests as the whole gate, a plugin's check where its own check.yml runs it."""
    gate = full or any(job["kind"] not in ("check", "plugin") for job in jobs)
    go = [job["folder"] for job in jobs if job["kind"] == "plugin" and job["target"] == "check" and
          os.path.isfile(os.path.join(root, job["folder"], ".github/workflows/check.yml"))]
    if not gate and not go:
        return None
    stay = [job for job in jobs if job["kind"] == "check" and (not gate or job["label"] in FIRST) or
            job["kind"] == "plugin" and job["folder"] not in go]
    label = f"GitHub ({', '.join([*(['the full gate'] if gate else []), *go])})"
    notes = ["new tests not tried on the old code"] if any(job["kind"] == "proof" for job in jobs) else []
    stay.append({"kind": "github", "label": label, "gate": gate, "plugins": go})
    return [{**job, "id": number} for number, job in enumerate(stay)], notes
