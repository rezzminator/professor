"""The fence half: runs one request's jobs side by side and prints each as it ends, for the log the old
column-0 `TEST`/`CHECK` lines over the runner's indented output, for run.py one `EVENT {json}` line.
BROKEN STATE: a job that raises is a red event naming the exception; a config, an image or a module
cache that cannot serve is a red CHECK line; no `EVENT {"done"…}` line means the run died."""

from __future__ import annotations

import base64
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import threading
import time
import zlib
from concurrent.futures import ThreadPoolExecutor

import base as base_
import breaks
import checks
import gotest
import shell

PROFILES_KEPT = 20
KNOBS = ("PFM_FENCE_TEST_COUNT", "PFM_FENCE_AFFECTED_TIMEOUT")
# Longest first, so nothing long starts last; the proof only informs, so it waits.
ORDER = {"arch": 0, "typecheck": 1, "lint-new": 2, "go": 3, "proof": 9}
TALLY = {"test": [0, 0], "check": [0, 0]}  # kind: run, red
ENDED = []  # (job, event) of every finished job
OUT = threading.Lock()


def say(job, event):
    """One finished job: its output, its column-0 lines, its event."""
    ENDED.append((job, event))
    word, label, lines = event["word"], job["label"], [f"  | {line}" for line in event.pop("out", "").splitlines()]
    if job["kind"] == "proof":
        lines += [f"PROOF {label} {name}: {end}" for name, end in event["rows"].items()]
    elif job["kind"] == "breaks":
        lines.append(f"BREAKS {len(event.get('breaks', ()))} statements")
    elif job["kind"] == "check":
        lines.append(f"CHECK {word} {label}" + (f" ({event['note']})" if event.get("note") else ""))
    elif word == "UNLISTED-SKIP":
        lines += [f"TEST UNLISTED-SKIP {row['what'].split()[0]} in {label}" for row in event["found"]]
    else:
        lines.append(f"TEST {word} {label}" + (f" (exit {event['code']})" if word == "FAIL" else ""))
    with OUT:
        if job["kind"] in TALLY:
            TALLY[job["kind"]][0] += 1
            TALLY[job["kind"]][1] += word != "PASS"
        elif word == "FAIL":  # a proof or the breaks that died
            TALLY["check"][1] += 1
        print("\n".join([*lines, "EVENT " + json.dumps({"id": job["id"], **event})]), flush=True)


def loose(name, what):
    """A red of the run itself, belonging to no job."""
    with OUT:
        TALLY["check"] = [TALLY["check"][0] + 1, TALLY["check"][1] + 1]
        print(f"CHECK FAIL {name} ({what})\nEVENT " + json.dumps({"loose": name, "what": what}), flush=True)


def config():
    """The fence config's defaults and validation into this process's environment, or why not."""
    script = ". infra/fence/shared.sh && fence_config_values && exec env -0"
    done = subprocess.run(["bash", "-c", script], cwd=shell.ROOT, capture_output=True, check=False)
    if done.returncode:
        why = done.stderr.decode(errors="replace").strip()
        return f"fence_config_values in infra/fence/shared.sh refused the fence config or could not load: {why}; nothing ran"
    pairs = (row.partition("=") for row in done.stdout.decode(errors="surrogateescape").split("\0"))
    os.environ.update({name: value for name, _, value in pairs if name.startswith("PFM_FENCE_")})
    for knob in KNOBS:
        if not os.environ.get(knob):
            return f"{knob} has no default: fence_config_schema in infra/fence/shared.sh lacks it; nothing ran"
    return ""


def modules():
    """Why the module cache cannot serve the checks, or nothing."""
    code, out, _ = shell.run(["go", "-C", "pfm", "mod", "download"], {**os.environ, "GOPROXY": "off"})
    if not code:
        return ""
    print("\n".join(f"  | {line}" for line in out.splitlines()), flush=True)
    if "module lookup disabled by GOPROXY=off" in out:
        return "Go modules the fence's module cache lacks: the run's start downloads them, see the log"
    return "go mod download failed offline, see the log"


def profile():
    """The run directory every Go test process profiles into, outliving the call; the newest 20 kept."""
    base = os.environ.get("PFM_TEST_TIMING_DIR")
    if not base:
        print("PROFILE NOT KEPT (PFM_TEST_TIMING_DIR unset: a red Go test's bundle stays in this call's /tmp)", flush=True)
        return
    runs = os.path.join(base, "test-sh")
    name = f"{time.strftime('%Y%m%dT%H%M%SZ', time.gmtime())}-{os.getpid()}"
    try:
        os.makedirs(os.path.join(runs, name))
    except OSError as error:
        print(f"PROFILE NOT KEPT ({error}: a red Go test's bundle stays in this call's /tmp)", flush=True)
        return
    for old in sorted(os.listdir(runs), reverse=True)[PROFILES_KEPT:]:
        shutil.rmtree(os.path.join(runs, old), ignore_errors=True)
    os.environ["PFM_TEST_ARTIFACT_DIR"] = os.path.join(runs, name)
    print(f"PROFILE {os.environ.get('PFM_TEST_TIMING_HOST') or base}/test-sh/{name}", flush=True)


def journey_vet():
    """The journey suite compiled under its tag for Linux and macOS; it never runs in the fence."""
    vet = ["go", "-C", "pfm", "vet", "-tags", "journey", "./journey/..."]
    code, out, _ = shell.run(vet)
    if code:
        return code, out
    code, more, _ = shell.run(vet, {**os.environ, "GOOS": "darwin"})
    return code, out + more


def other(job):
    """A runner that is not go test: its verdict, and the proof that a test ran at all."""
    if job["run"] == "journey-vet":
        code, out = journey_vet()
        found = gotest.compile_errors(out)
    else:
        env = {**os.environ, **({"PYTHONPATH": job["pythonpath"]} if job.get("pythonpath") else {})}
        code, out, _ = shell.run(job["argv"], env)
        found = []
    event = {"out": out, "ran": 1}
    nothing = {**event, "word": "NO-TEST-RAN", "found": [{"at": job["label"], "what": "no test ran"}]}
    if code:
        if job["run"] == "unittest" and code == 5 and re.search(r"^NO TESTS RAN$", out, re.M):
            return nothing
        return {**event, "word": "FAIL", "code": code, "found": found or shell.places(out, job["label"].split(" ")[0])}
    ran = {"tap": r"^# pass ([1-9]\d*)", "unittest": r"^Ran ([1-9]\d*) tests?", "script": r"^ok "}.get(job["run"])
    if ran:
        match = re.search(ran, out, re.M)
        own = job["run"] == "tap" and f"ok 1 - {job['label'].partition('::')[0]}" in out.splitlines()
        if not match or own:
            return nothing
        event["ran"] = int(match[1]) if match.groups() else len(re.findall(ran, out, re.M))
    skipped = {"tap": r"^# (skipped|todo) [1-9]", "unittest": r"skipped=[1-9]"}.get(job["run"])
    if skipped and re.search(skipped, out, re.M):
        return {**event, "word": "SKIPPED", "found": [{"at": job["label"], "what": "a test in it was skipped or is todo"}]}
    return {**event, "word": "PASS"}


def one(job, packages, scratch):
    began = time.monotonic()
    try:
        if job["kind"] == "proof":
            event = gotest.prove(job, scratch)
        elif job["kind"] == "breaks":
            event = breaks.prove(job, unproven(), packages, scratch)
        elif job["kind"] == "test":
            event = gotest.test(job, packages, scratch) if job["run"] == "go" else other(job)
        elif job["label"] == "typecheck":
            event = checks.typecheck(job, packages)
        else:
            event = checks.CHECKS[job["label"]](job)
    except Exception as error:  # whatever a job dies of is its verdict, not the end of the others
        what = f"scripts/check broke on it: {type(error).__name__}: {error}"
        event = {"word": "FAIL", "code": 1, "out": what, "found": [{"at": "", "what": what}], "rows": {}}
    say(job, {**event, "seconds": round(time.monotonic() - began, 1)})


def unproven():
    """The changed tests the base's code does not compile with."""
    rows = [({**job, "package": ""}, [name for name, end in event["rows"].items() if end == gotest.NOT_COMPILED])
            for job, event in ENDED if job["kind"] == "proof"]
    return [{"folder": job["folder"], "tags": job["tags"], "package": job["module"] + job["folder"][len("pfm"):], "funcs": names}
            for job, names in rows if names]


def reds():
    """The red tests of this run, as base.py runs them again."""
    found = []
    for job, event in ENDED:
        if job["kind"] == "test" and event["word"] == "FAIL" and (event.get("names") or job["run"] in ("shell", "script", "unittest", "tap")):
            found.append({**{name: job[name] for name in ("label", "run", "folder", "tags", "argv", "pythonpath") if name in job},
                          "id": job["id"], "names": event.get("names", []), "said": [row["what"] for row in event["found"]]})
    return found


def compare(again, commit, scratch):
    """Each red test on the base, as an event of its own."""
    base = base_.Base(commit, scratch)

    def one_red(red):
        try:
            rows = base.compare(red)
        except Exception as error:  # the reds stand without it
            rows = {red["label"]: f"{base_.UNKNOWN}: {type(error).__name__}: {error}"}
        with OUT:
            for name, end in rows.items():
                print(f"BASE {red['label']} {name}: {end}")
            print("EVENT " + json.dumps({"base": red["id"], "commit": commit[:12], "rows": rows}), flush=True)

    with ThreadPoolExecutor(shell.slots()) as pool:
        list(pool.map(one_red, again))


def main():
    if subprocess.run(["bash", "-c", ". scripts/platform.sh && platform_in_fence"], cwd=shell.ROOT, check=False).returncode:
        shell.note("fence.py runs inside the fence only")
        return 2
    os.chdir(shell.ROOT)
    asked = json.loads(zlib.decompress(base64.b64decode(sys.argv[1])))
    jobs, again, commit = asked["jobs"], asked["again"], asked["base"]
    error = config()
    if error:
        loose("config", error)
        jobs = []
    missing = checks.missing_tools(jobs)
    needs_go = any(job["label"] in ("typecheck", "arch") or job.get("run") == "go" for job in jobs + again)
    stale = modules() if needs_go and "go" not in missing else ""
    if missing:
        loose("image", f"the fence image lacks: {', '.join(missing)} — infra/fence/pfm-dev.Dockerfile installs "
                       "every check's tool; no check ran")
    elif stale:
        loose("install", stale)
    if missing or stale:
        jobs = [job for job in jobs if job["kind"] == "test"]
    with tempfile.TemporaryDirectory(prefix="one-check-") as scratch:
        rows, events = checks.formatted(jobs)
        error = checks.lay_over(rows, scratch)
        if error:
            loose("format", f"a formatted file could not be laid over the checkout: {error}")
            jobs = []
        for job, event in events:
            say(job, {**event, "seconds": 0})
            jobs = [left for left in jobs if left is not job]
        print("EVENT " + json.dumps({"format": rows if not error else {}}), flush=True)
        if any(job.get("run") == "go" for job in jobs):
            profile()
        jobs.sort(key=lambda job: ORDER.get(job["kind"], ORDER.get(job.get("run") or job["label"], 5)))
        packages = gotest.Packages()
        with ThreadPoolExecutor(shell.slots()) as pool:
            for job in jobs:
                if job["kind"] != "breaks":
                    pool.submit(one, job, packages, scratch)
        for job in jobs:
            if job["kind"] == "breaks":  # it breaks what the proofs above could not prove
                one(job, packages, scratch)
        again += reds()
        if commit and again:
            compare(again, commit, scratch)
    tests, red = TALLY["test"]
    print("TESTS NONE (no test file covers the named paths)" if not tests else
          f"TESTS FAIL {red} of {tests}" if red else f"TESTS PASS {tests}")
    print("STATIC FAIL" if TALLY["check"][1] else "STATIC PASS")
    red += TALLY["check"][1]
    print(f"VERDICT {'FAIL' if red else 'PASS'}\nEVENT " + json.dumps({"done": True}), flush=True)
    return 1 if red else 0


if __name__ == "__main__":
    sys.exit(main())
