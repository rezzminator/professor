"""One check of a checkout, outliving the call that started it. A caller starts a detached supervisor
(supervise.py) or joins the one that runs, holds for its answer up to a limit, and comes back for it with
the same command.

State, /tmp/{project}/test/{worktree}-{digest}/: `kept/`, `lock` (held to decide and to write files), and
per command line a folder: run.json (what runs, and the change digests it answers for), events.jsonl,
alive (locked for the supervisor's life), asked (touched while a caller waits), answer.txt.
BROKEN STATE: a supervisor gone without its `end` event is a red row with its last words, never a pass."""

from __future__ import annotations

import fcntl
import json
import os
import signal
import subprocess
import sys
import time
from contextlib import contextmanager, suppress

import change
import shell

STOP_S = 30


def project_scratch(root):
    return os.path.join("/tmp", os.path.basename(change.main_checkout(root)).lstrip("."), "test")


def state_folder(scratch, root):
    """One checkout's state under the repository's scratch."""
    return os.path.join(scratch, f"{os.path.basename(root)}-{change.sha(root)[:8]}")


def held_out(hold, began):
    """Whether a caller's hold is over. PFM_CHECK_HOLD_UNTIL (a test's seam) ends it when that file is there."""
    until = os.environ.get("PFM_CHECK_HOLD_UNTIL")
    return hold is not None and (os.path.exists(until) if until else time.monotonic() - began >= hold)


@contextmanager
def locked(path):
    with open(path, "w", encoding="utf-8") as handle:
        fcntl.flock(handle, fcntl.LOCK_EX)
        yield


def asked_digest(root, files):
    """Equal while nothing a command line asks about moved; a commit of the same bytes leaves it equal."""
    try:
        branch = change.Change(root).digest()
    except change.CouldNotTell:  # no develop: named paths and the gate still run, on the whole checkout's digest
        branch = change.everything(root)
    return change.sha(branch, *(change.digest(os.path.join(root, path.partition("::")[0])) for path in files))


class Run:
    """One command line's check in its folder, as the caller and the supervisor both see it."""

    def __init__(self, state, name):
        self.state, self.folder = state, os.path.join(state, name)
        self.lock = os.path.join(state, "lock")
        os.makedirs(self.folder, exist_ok=True)

    def path(self, name):
        return os.path.join(self.folder, name)

    def read(self):
        try:
            with open(self.path("run.json"), encoding="utf-8") as source:
                return json.load(source)
        except (OSError, ValueError):
            return {}  # never started here: the caller starts it

    def write(self, row):
        with open(self.path("run.json.new"), "w", encoding="utf-8") as out:
            json.dump(row, out)
        os.replace(self.path("run.json.new"), self.path("run.json"))

    def events(self):
        try:
            with open(self.path("events.jsonl"), encoding="utf-8") as source:
                return [json.loads(line) for line in source if line.endswith("\n")]
        except FileNotFoundError:
            return []

    def live(self):
        with open(self.path("alive"), "a", encoding="utf-8") as handle:
            try:
                fcntl.flock(handle, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError:
                return True
        return False

    def ended(self):
        return next((event for event in self.events() if "end" in event), None)

    def asked(self):
        with open(self.path("asked"), "a", encoding="utf-8"):
            os.utime(self.path("asked"))

    def start(self, row):
        """A new supervisor; it inherits the `alive` lock, so it is seen alive from the first moment."""
        for name in ("events.jsonl", "delivered"):
            with suppress(FileNotFoundError):
                os.unlink(self.path(name))
        self.asked()
        with open(self.path("alive"), "a", encoding="utf-8") as alive, \
                open(self.path("supervisor.log"), "w", encoding="utf-8") as said:
            fcntl.flock(alive, fcntl.LOCK_EX)
            self.write(row)
            command = [sys.executable, "-B", os.path.join(shell.ROOT, "scripts/check/check.py"), "supervise", self.folder]
            started = subprocess.Popen(command, cwd=shell.ROOT, stdin=subprocess.DEVNULL, stdout=said, stderr=said,
                                       start_new_session=True, pass_fds=[alive.fileno()])
        self.write({**row, "pid": started.pid})

    def stop(self):
        """End the running supervisor and its fence run."""
        pid = self.read().get("pid")
        for word in (signal.SIGTERM, signal.SIGKILL):
            with suppress(ProcessLookupError):
                os.killpg(pid, word)
            until = time.monotonic() + STOP_S
            while self.live() and time.monotonic() < until:
                time.sleep(0.05)
            if not self.live():
                return


def attend(run, digest, plan, hold, began):
    """Join, deliver or start this command line's check and wait for its end: (events, end or None, note).
    A row that `follows`: the supervisor itself brings its check to the tree as it is, so a change never stops it here."""
    note = ""
    while True:
        with locked(run.lock):
            now, live, accept = digest(), run.live(), run.read().get("accept", [])
            if live and now not in accept and not run.read().get("follows"):
                run.stop()
                live, note = False, "files changed since the running check began: it was stopped and a new one started"
            ended = run.ended()  # a stale end nobody was given is no answer: a new run, never joined again and again
            if not live and (now not in accept or not ended or ended["stale"] or os.path.exists(run.path("delivered"))):
                if ended and ended["stale"] and not os.path.exists(run.path("delivered")):
                    note = note or "files changed while the check ran: it was started again"
                run.start({**plan(), "accept": [now]})
            else:
                note = note or "joined the running check"
        while run.live() and not held_out(hold, began):
            run.asked()
            time.sleep(0.05)
        events, end = run.events(), run.ended()
        if end is None and not run.live():
            with open(run.path("supervisor.log"), encoding="utf-8", errors="replace") as said:
                why = shell.tail(said.read())[0]["what"]
            end = {"end": "FAIL", "stale": False, "seconds": 0}
            events += [{"loose": "check", "what": f"the check died before its end: {why}"}, end]
        if end is None or not end["stale"] and not (
                run.read().get("follows") and digest() not in run.read().get("accept", [])):
            break
        note = "files changed while the check ran: it was started again"
        if held_out(hold, began):
            end = None
            break
    if end is not None:
        with open(run.path("delivered"), "w", encoding="utf-8"):
            pass
    return events, end, note
