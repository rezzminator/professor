"""Kept verdicts: a green one stands while everything it read is unchanged. A unit-tier Go run names
what it read (its packages' files and every path its binary opened); every other job may read the whole
checkout, so its verdict stands only while `change.everything` does. A red one is never kept."""

from __future__ import annotations

import json
import os
import time
from contextlib import suppress

import change
import shell

# What decides how a verdict is reached, whatever the job: this command, the fence and its image's
# inputs, the tool pins and configs.
RULES = ("scripts/check", ".claude/scripts/test.sh", ".claude/scripts/unit-path.sh", ".claude/scripts/dev.sh",
         "infra/fence", "scripts/platform.sh", "pfm/scripts/known-skips.tsv", "pfm/.golangci.yml", "pfm/Makefile",
         "pfm/go.mod", "pfm/go.sum")
# The environment a fenced run reads; a session's other variables would give every chat its own keys.
KNOBS = ("PFM_FENCE_", "PFM_GATE_", "PFM_TEST_PROFILE", "PFM_GOPROXY", "PFM_NPM_REGISTRY", "PFM_APT_MIRROR",
         "PFM_EXTRA_CA_", "LEAK_TERMS", "TESTFLAGS", "GOFLAGS", "GOPROXY", "DOCKER_DEFAULT_PLATFORM", "STEPS_", "STEPPROF_")
OWN_RUN = ("PFM_FENCE_WATCH_PIDS", "PFM_FENCE_RUN_ID")  # they name the caller, not what it asks
MAX_AGE_S = 7 * 24 * 3600


def rules(root):
    rows = [change.digest(os.path.join(change.main_checkout(root), "infra/fence/.env"))]
    rows += [f"{name}={value}" for name, value in sorted(os.environ.items())
             if name.startswith(KNOBS) and name not in OWN_RUN]
    for path in RULES:
        full = os.path.join(root, path)
        if not os.path.isdir(full):
            rows += [path, change.digest(full)]
        for folder, folders, files in os.walk(full):
            folders[:] = sorted(name for name in folders if name not in change.UNREAD | {"tests"})
            for name in sorted(set(files) - {".env"}):  # the main checkout's, counted above for every worktree
                rows += [os.path.relpath(os.path.join(folder, name), root), change.digest(os.path.join(folder, name))]
    return change.sha(*rows)


def write(whole, row):
    """`row` as JSON at `whole`, replaced at once; a write that fails raises and leaves no part file."""
    part = f"{whole}.{os.getpid()}"
    try:
        with open(part, "w", encoding="utf-8") as out:
            json.dump(row, out)
        os.replace(part, whole)
    finally:
        with suppress(FileNotFoundError):
            os.unlink(part)


class Kept:
    """The kept verdicts of one checkout, one file per job."""

    def __init__(self, root, folder):
        self.root, self.folder = root, folder
        os.makedirs(folder, exist_ok=True)
        self.look()

    def look(self):
        """Read the checkout as it is now."""
        self.everything, self.rules, self.seen = change.everything(self.root), rules(self.root), {}

    def path(self, job):
        what = {name: value for name, value in job.items() if name != "id"}
        return os.path.join(self.folder, change.sha(json.dumps(what, sort_keys=True)) + ".json")

    def now(self, path):
        if path not in self.seen:
            self.seen[path] = change.digest(os.path.join(self.root, path))
        return self.seen[path]

    def find(self, job):
        """The job's kept event, or None."""
        try:
            with open(self.path(job), encoding="utf-8") as source:
                row = json.load(source)
            if row["rules"] != self.rules:
                return None
            read = row["read"]
            if row["everything"] != self.everything and (
                    read is None or any(self.now(path) != was for path, was in read.items())):
                return None
            return {**row["event"], "id": job["id"], "kept": row["at"]}
        except (OSError, ValueError, KeyError, TypeError, AttributeError):
            return None  # nothing kept, or a file that tells nothing: the job runs

    def store(self, job, event):
        read = event.get("read")
        row = {"at": time.strftime("%H:%M"), "rules": self.rules, "everything": self.everything,
               "read": None if read is None else {path: self.now(path) for path in read},
               "event": {name: value for name, value in event.items() if name != "read"}}
        try:
            write(self.path(job), row)
        except (OSError, TypeError, ValueError) as error:
            shell.note(f"a verdict was not kept: {error}")

    def prune(self):
        for name in os.listdir(self.folder):
            path = os.path.join(self.folder, name)
            try:
                if time.time() - os.stat(path).st_mtime > MAX_AGE_S:
                    os.unlink(path)
            except FileNotFoundError:
                continue  # another run of this checkout pruned it
