"""The detached half of a check: asks for the kept verdicts, gives the rest to the fence, writes the
formatters' result into the checkout and tells every job's end as an event. Nobody asking for IDLE_S ends it.
BROKEN STATE: a fence that dies before its `done` event, a green one with a non-zero exit and a job
without a verdict are each a red row naming it, never a pass."""

from __future__ import annotations

import json
import os
import re
import shutil
import signal
import stat
import subprocess
import sys
import tempfile
import threading
import time
import zlib
from base64 import b64decode, b64encode
from collections import deque
from hashlib import sha256

import change
import gate
import keep
import shell
from run import Run, asked_digest, locked

IDLE_S = float(os.environ.get("PFM_CHECK_IDLE_S") or 900)  # nobody asks this long: the run ends
ARGUMENT_MAX = 120_000  # one argument of an exec is limited to 128 KB


class Supervisor:
    def __init__(self, folder):
        self.run = Run(*os.path.split(folder))
        self.row = self.run.read()
        self.root, self.began = shell.ROOT, time.monotonic()
        self.jobs = {job["id"]: job for job in self.row["jobs"]}
        self.children, self.drifted, self.broke = [], False, False
        self.bad, self.beside, self.judged = {}, [], ""  # the checks beside a gate, and the tree they judged
        self.gated = any(job["kind"] == "gate" for job in self.jobs.values())
        self.guard = threading.Lock()
        self.kept = keep.Kept(self.root, os.path.join(self.run.state, "kept"))
        self.green, self.settled = {}, ""  # settled: the tree a followed gate's verdict is about
        self.stamps, self.rewrote = {}, []  # an ungated run's files as it began: an edit taken back shows

    def emit(self, event):
        with self.guard, open(self.run.path("events.jsonl"), "a", encoding="utf-8") as out:
            out.write(json.dumps(event) + "\n")

    def finished(self, event):
        """A job's event: remembered when green, told without what it read."""
        good = event.get("word") in ("PASS", "DONE")
        self.bad[event["id"]] = not good and event.get("word") != "NOT-DONE"
        if good and "kept" not in event:
            self.green[event["id"]] = (self.jobs[event["id"]], event)
        else:
            self.green.pop(event["id"], None)
        self.emit({name: value for name, value in event.items() if name != "read"})

    @property
    def red(self):
        return self.broke or any(self.bad.values())

    def digest(self):
        """What a caller of this check compares: the full gate's tree, else what the command line asks about."""
        return change.identity(self.root) if self.row["full"] else asked_digest(self.root, self.row["files"])

    def stamped(self, paths=None):
        """{path: change time} of the tracked and untracked files, the ones named or all."""
        if paths is None:
            paths = change.names(change.git(self.root, "ls-files", "-z", "--cached", "--others", "--exclude-standard"))
        found = {}
        for path in paths:
            try:
                row = os.lstat(os.path.join(self.root, path))
            except FileNotFoundError:
                continue
            if not stat.S_ISDIR(row.st_mode):  # a gitlink's folder moves with what a plugin's own run writes
                found[path] = row.st_ctime_ns
        return found

    def checks(self):
        """The static checks beside the full gate, on the tree as it is now."""
        if self.beside:
            self.kept.look()
            with locked(self.run.lock):
                row = self.run.read()
                self.run.write({**row, "accept": [*row["accept"], self.digest()]})
            left = []
            for job in self.beside:
                event = self.kept.find(job)
                if event:
                    self.finished(event)
                else:
                    left.append(job)
            if left:
                self.fence(left)
        self.judged = change.identity(self.root)

    def loose(self, name, what, **more):
        self.broke = True
        self.emit({"loose": name, "what": what, **more})

    def work(self):
        os.makedirs(os.path.dirname(self.row["log"]), exist_ok=True)
        with open(self.row["log"], "w", encoding="utf-8", errors="replace") as self.log:
            left = []
            # The gate keeps its own verdicts; the breaks stand on what this run's proofs say.
            apart = {"gate"} | ({"proof", "breaks"} if any(job["kind"] == "breaks" for job in self.jobs.values()) else set())
            if self.gated:  # its checks are the gate thread's, again after an edit
                self.beside = [job for job in self.jobs.values() if job["kind"] == "check"]
                os.makedirs(os.path.join(self.root, gate.FOLLOW), exist_ok=True)  # before the looks, which would see it made
                self.kept.look()
            else:
                self.stamps = self.stamped()
            for job in [job for job in self.jobs.values() if job not in self.beside]:
                event = self.kept.find(job) if job["kind"] not in apart else None
                if event:
                    self.finished(event)
                else:
                    left.append(job)
            if self.row["why"] and left:
                self.emit({"news": self.row["why"]})
            calls = [(self.plugin, job) for job in left if job["kind"] == "plugin"]
            calls += [(lambda what: gate.follow(self, what), job) for job in left if job["kind"] == "gate"]
            fenced = [job for job in left if job["kind"] not in ("plugin", "gate", "github")]
            away = [(lambda job: self.github(job, fenced), job) for job in left if job["kind"] == "github"]
            calls += away or ([(self.fence, fenced)] if fenced else [])
            threads = [threading.Thread(target=self.attempt, args=call, daemon=True) for call in calls]
            for thread in threads:
                thread.start()
            while any(thread.is_alive() for thread in threads):
                time.sleep(0.05)
                if self.asked_since() > IDLE_S:
                    self.log.write(f"nobody asked for {IDLE_S:g} s: stopped\n")
                    return  # `end` is never written: the next caller starts afresh
        if self.gated:
            stale = not self.settled and not self.broke
            self.accept([self.settled or change.identity(self.root)] if not stale else [])
        else:
            stale = self.digest() not in self.run.read()["accept"] or self.stamped() != self.stamps
        if self.green and not stale and not self.drifted and change.everything(self.root) == self.kept.everything:
            for job, event in self.green.values():
                if job["kind"] == "plugin" and any(path.startswith(job["folder"] + "/") for path in self.rewrote):
                    continue  # it ran beside the formatters, on the bytes before them
                self.kept.store(job, {name: value for name, value in event.items() if name != "id"})
            self.kept.prune()
        self.emit({"end": "FAIL" if self.red else "PASS", "stale": stale, "seconds": round(time.monotonic() - self.began, 1)})

    def asked_since(self):
        return time.time() - os.stat(self.run.path("asked")).st_mtime

    def accept(self, digests):
        with locked(self.run.lock):
            self.run.write({**self.run.read(), "accept": digests})

    def attempt(self, call, what):
        try:
            call(what)
        except Exception as error:  # a thread's death must be a red row, not a quiet end
            self.loose("check", f"scripts/check broke: {type(error).__name__}: {error}")

    def dev(self, net, *args, more=None):
        """One dev.sh call in the supervisor's life, as `lines` gives it."""
        env = {**os.environ, "PFM_FENCE_WATCH_PIDS": str(os.getpid()), **({"PFM_FENCE_NET": net} if net else {}), **(more or {})}
        return self.lines([os.path.join(self.root, ".claude/scripts/dev.sh"), "iso", *args], env)

    def lines(self, argv, env=None):
        """A child in the supervisor's life: its lines as they come, and its exit code last."""
        child = subprocess.Popen(argv, cwd=self.root, env=env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                                 stderr=subprocess.STDOUT, encoding="utf-8", errors="replace")
        self.children.append(child)
        for line in child.stdout:
            if not line.startswith("EVENT "):
                self.log.write(line)
                self.log.flush()
            yield line
        yield child.wait()

    def fence(self, jobs, again=()):
        """The jobs in one fence run, its reds then on the base; `again`: reds of another run, on the base alone."""
        asked = {"jobs": jobs, "again": list(again), "base": self.row.get("base", "")}
        payload = b64encode(zlib.compress(json.dumps(asked).encode())).decode()
        if len(payload) > ARGUMENT_MAX:
            return self.loose("fence", f"{len(jobs)} jobs do not fit one fence call: name fewer paths, or run --full")
        done, code, missed = False, 1, {job["id"] for job in jobs}
        said = deque(maxlen=40)
        for line in self.dev("private", "run", f"python3 -B scripts/check/fence.py {payload}"):
            if isinstance(line, int):
                code = line
            elif line.startswith("EVENT "):
                event = json.loads(line[len("EVENT "):])
                if "format" in event:
                    self.apply(event["format"])
                elif "loose" in event:
                    self.loose(event["loose"], event["what"])
                    missed = set()
                elif "done" in event:
                    done = True
                elif "base" in event:
                    self.emit(event)
                else:
                    missed.discard(event["id"])
                    self.finished(event)
            else:
                said.append(line.rstrip("\n"))
        if not done:
            self.dead("dev.sh iso run", code, said)
        elif code and not self.red:
            self.loose("fence", f"dev.sh iso run exited {code} after its PASS verdict — see the log")
        elif missed:
            self.loose("fence", f"no verdict came for {', '.join(self.jobs[number]['label'] for number in sorted(missed))}")

    def dead(self, what, code, said=()):
        if not shutil.which("docker"):
            why = "docker not found"
        elif subprocess.run(["docker", "info"], capture_output=True, check=False).returncode:
            why = "the docker daemon is not reachable — start Docker, then rerun"
        else:
            why = f"{what} exited {code} before a verdict — see the log"
        self.loose("fence", why, code=code or 1, rows=shell.errors(said))

    def apply(self, rows):
        """Write the formatters' result into the checkout, a file edited since left alone."""
        if not rows:
            return
        with locked(self.run.lock):
            row = self.run.read()
            if self.digest() not in row["accept"] or \
                    change.everything(self.root) != self.kept.everything:
                self.drifted = True
                self.emit({"rewrote": [], "left": sorted(rows)})
                return
            for path, new in rows.items():
                rewrite(os.path.join(self.root, path), new)
            self.rewrote += rows
            self.stamps.update({path: at for path, at in self.stamped(rows).items() if path in self.stamps})
            row["accept"].append(self.digest())
            self.run.write(row)
            self.kept.look()
        self.emit({"rewrote": sorted(rows), "left": []})

    def plugin(self, job):
        out, code = "", 1
        for line in self.dev("shared", "run", f"bash scripts/check/plugin.sh {job['folder']} {job['target']}"):
            if isinstance(line, int):
                code = line
            else:
                out += line
        gap = re.search(r"^NOT RUN: (.*)", out, re.M)
        event = {"id": job["id"], "word": "FAIL" if code else "PASS", "note": gap[1] if gap else ""}
        self.finished({**event, **({"found": shell.places(out, job["folder"] + "/", job["folder"])} if code else {})})

    def github(self, job, first):
        """The tests on GitHub's runners, over the checkout as the checks here before them left it."""
        if first:
            self.fence(first)
        flags = [*(["--ci-gate"] if job["gate"] else []), *(word for folder in job["plugins"] for word in ("--ci-plugin", folder))]
        said, code, found = [], 1, []
        for line in self.lines(["bash", os.path.join(self.root, "infra/fence/journey/ci-run.sh"), *flags]):
            if isinstance(line, int):
                code = line
                continue
            said.append(line)
            if line.startswith("journey-ci: run https://"):
                self.emit({"news": line.split()[2]})
        if not code:
            return self.finished({"id": job["id"], "word": "PASS"})
        for part in re.split(r"^(?=journey-ci: )", "".join(said), flags=re.M):
            head, _, rest = part.partition("\n")
            what = head.removeprefix("journey-ci: ")
            if what.startswith("REFUSED "):
                found.append({"at": "", "what": what, "fix": "mend that, or run the tests on this machine: --here"})
            elif " failed; its failed-step log" in what:
                folder = re.match(r"plugins/\S+(?= )", what)  # a plugin's log names its files from its own root
                where = (folder[0] + "/", folder[0]) if folder else ()
                found += [{"at": "", "what": what.removesuffix(" ends:")}, *(shell.places(rest, *where) if rest.strip() else [])]
            elif what.startswith("FAIL "):
                found.append({"at": "", "what": what})
        self.finished({"id": job["id"], "word": "FAIL", "code": code, "found": found or shell.tail("".join(said))})

    def end_children(self):
        for child in self.children:
            if child.poll() is None:
                child.terminate()
        for child in self.children:
            child.wait()


def rewrite(path, new):
    with open(path, "rb") as source:
        if sha256(source.read()).hexdigest() != new["was"]:
            raise OSError(f"{path} changed while it was formatted")
    with tempfile.NamedTemporaryFile(dir=os.path.dirname(path), prefix=".check-", delete=False) as out:
        out.write(b64decode(new["now"]))
    shutil.copymode(path, out.name)
    os.replace(out.name, path)


def supervise(folder):
    supervisor = Supervisor(folder)
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(143))
    try:
        supervisor.work()
    finally:
        supervisor.end_children()
    return 0
