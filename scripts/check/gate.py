"""The full gate, followed: the steps whose kept verdict stands are left out, the others run in one
`dev.sh iso gate` that says each step's start and end (infra/fence/steps.sh, steps_say). The answer is about
the tree as it is at the end: a step that saw files change, or whose files changed since, runs again.

Kept, green only, in kept/gate.json of the main checkout's state, one store for every worktree: the last KEEP
keys (tree.py) a step was green under, and pfm.unit-proof's per Go package (proof.py). Nothing is kept from a
run whose egress was not proven or whose red no step names. A store that cannot be read keeps nothing, and says so.

BROKEN STATE: a step past its limit is stopped and named, `never ended`; a gate silent with no step running
is ended and named so; a gate that ends without its closing line is red."""

from __future__ import annotations

import collections
import contextlib
import json
import os
import re
import shutil
import threading
import time

import blind
import change
import keep
import proof
import reds
import run
import shell
import tree

HANG_S = float(os.environ.get("PFM_CHECK_HANG_S") or 1500)  # a step's least limit; three times its last run when longer
WATCH_S, STOP_S = 1.0, 60.0
ASKED_S = 10  # asked for so recently: somebody waits
ROUNDS = 5
PASSED, FAILED = "all steps passed.", re.compile(r"\d+ step\(s\) failed or could not run\.$")
SUITES = ("pfm/scripts", "infra/fence/tests")  # each file of theirs is a step of its own
FOLLOW = "tmp/gate-follow"
KEEP, FORMAT = 6, 2


class Store:
    """gate.json: `green` {step: [{key, at, when}]} and `proof` {package: [{read, rules, when}]}, newest last,
    `names` {register: {all, when}} of every step, `seconds` of each."""

    def __init__(self, folder):
        self.path, self.lock = os.path.join(folder, "gate.json"), f"{folder}.lock"  # the lock: beside what is pruned
        os.makedirs(folder, exist_ok=True)
        self.row, self.said = self.load()

    def load(self):
        """(the store, why it could not be read)"""
        empty = {"format": FORMAT, "green": {}, "proof": {}, "names": {}, "seconds": {}}
        self.unread = False  # there, and not readable now: a save must not replace it
        try:
            with open(self.path, encoding="utf-8") as source:
                row = json.load(source)
            if row.get("format") != FORMAT or not all(isinstance(row.get(name), dict) for name in empty if name != "format"):
                raise ValueError(f"not format {FORMAT}")
            rows = [(wanted, old) for part, wanted in (("green", {"key", "at", "when"}), ("proof", {"read", "rules", "when"}))
                    for kept in row[part].values() for old in kept]
            rows += [({"all", "when"}, old) for old in row["names"].values()]
            if not all(isinstance(old, dict) and wanted <= old.keys() for wanted, old in rows):
                raise ValueError("a row lacks a field")
        except FileNotFoundError:
            return empty, ""
        except (OSError, ValueError, AttributeError, TypeError) as error:
            self.unread = isinstance(error, OSError)
            return empty, f"the kept gate verdicts at {self.path} cannot be read, so none is kept: {error}"
        return row, ""

    def save(self, green, proofs, names, seconds):
        """Merge one run into what is on disk now: `green` {step: (key, row, or None for a red)}."""
        with run.locked(self.lock):
            row, said = self.load()
            if self.unread:
                shell.note(f"nothing of this run is kept: {said}")
                return
            for step, (key, kept) in green.items():
                others = [old for old in row["green"].get(step, []) if old["key"] != key]
                row["green"][step] = others + ([kept] if kept else [])
            for package, kept in proofs.items():
                others = [old for old in row["proof"].get(package, [])
                          if (old["read"], old["rules"]) != (kept["read"], kept["rules"])]
                row["proof"][package] = others + [kept]
            row["names"].update(names)
            row["seconds"].update(seconds)
            since = time.time() - keep.MAX_AGE_S
            for part in ("green", "proof"):
                fresh = {name: [old for old in rows if old["when"] > since][-KEEP:] for name, rows in row[part].items()}
                row[part] = {name: rows for name, rows in fresh.items() if rows}
            row["names"] = dict(sorted(row["names"].items(), key=lambda item: item[1]["when"])[-KEEP:])
            try:
                keep.write(self.path, row)
            except OSError as error:
                shell.note(f"nothing of this run is kept: {self.path}: {error}")
                return
            self.row = row

    def standing(self, now):
        """{step: when it was judged} of the green verdicts that stand on the tree as it is."""
        return {step: row["at"] for step, rows in self.row["green"].items() for row in rows
                if time.time() - row["when"] < keep.MAX_AGE_S and row["key"] == now.key(step)}

    def names(self, now):
        """Every step of the gate, as last listed with the same registrations; else none."""
        return self.row["names"].get(register(now), {}).get("all", [])


def register(now):
    return change.sha(now.rules, *(name for folder in SUITES for name in sorted(os.listdir(os.path.join(now.root, folder)))))


class Round:
    """One run of the gate: what it says, step by step, and the hand that stops a step."""

    def __init__(self, supervisor, now, store, left_out):
        self.supervisor, self.now, self.store, self.left_out = supervisor, now, store, left_out
        self.names, self.running, self.ended, self.mixed = [], {}, {}, set()
        self.stopped, self.hung, self.packages = {}, {}, {}
        self.folder, self.closing, self.sealed, self.code, self.dead = "", "", False, 1, ""
        self.over, self.said = threading.Event(), time.monotonic()
        self.tail, self.seconds = collections.deque(maxlen=40), {}
        self.stops = os.path.join(FOLLOW, str(os.getpid()))

    def run(self):
        self.clear()  # a killed gate of this pid left its stop files
        os.makedirs(os.path.join(self.now.root, self.stops), exist_ok=True)
        skip = [os.environ.get("PFM_GATE_SKIP", ""), *map(re.escape, sorted(self.left_out))]
        kept = proof.standing(self.store.row["proof"], self.now)
        more = {"PFM_GATE_SKIP": "|".join(filter(None, skip)), "PFM_FENCE_GATE_FOLLOW": self.stops,
                "PFM_FENCE_GATE_PROOF_KEPT": " ".join(kept)}
        self.supervisor.emit({"round": sorted(self.left_out), "packages": len(kept)})
        watch = threading.Thread(target=self.watch, daemon=True)
        watch.start()
        try:
            for line in self.supervisor.dev("", "gate", more=more):
                self.said = time.monotonic()
                if isinstance(line, int):
                    self.code = line
                else:
                    self.line(re.sub(r"\x1b\[[0-9;]*m", "", line).rstrip("\n"))
        finally:
            self.over.set()
            watch.join()
            self.clear()

    def line(self, line):
        words = line.split()
        self.tail.append(line)
        if line.startswith("STEP ") and len(words) > 1:
            self.step(words[1], words[2:])
        elif line == PASSED or FAILED.fullmatch(line):
            self.closing = line
        elif line.startswith("EGRESS PASS "):
            self.sealed = True

    def step(self, word, rest):
        if word == "RUN":
            self.folder = rest[0]
        elif word == "LIST":
            self.names = rest
            self.supervisor.emit({"steps": rest})
        elif word == "START":
            self.running[rest[0]] = time.monotonic()
            self.supervisor.emit({"step": rest[0], "began": time.time()})
        elif word == "END":
            name, verdict, seconds = rest
            self.running.pop(name, None)
            if name == proof.STEP:
                self.packages = proof.green(os.path.join(self.folder, "unit-proof"), self.now)
            if self.now.mixed(name, tree.moved(self.now.stamps, tree.stamps(self.now.root))):
                self.mixed.add(name)
            self.ended[name] = verdict
            if verdict == "PASS":
                self.seconds[name] = float(seconds)
            self.supervisor.emit({"step": name, "ended": verdict, "red": verdict != "PASS" and name not in self.stopped})

    # ── the watch ──
    def watch(self):
        seen = self.now.stamps
        while not self.over.wait(WATCH_S):
            try:
                self.hang()
                if self.supervisor.asked_since() < ASKED_S:
                    seen = self.superseded(seen)
            except (change.CouldNotTell, OSError) as error:  # a file moved under the look: the next look tells
                shell.note(f"the gate's watch: {error}")

    def limit(self, name):
        return max(HANG_S, 3 * {**self.store.row["seconds"], **self.seconds}.get(name, 0))

    def hang(self):
        now = time.monotonic()
        for name, began in list(self.running.items()):
            if now - began > self.limit(name) and name not in self.hung:
                self.hung[name] = now - began
                self.stop(name)
            elif name in self.hung and now - began > self.hung[name] + STOP_S:
                self.dead = f"{name} never ended and did not stop: the gate was ended after {now - began:.0f} s"
        if not self.running and now - self.said > HANG_S:
            at = "after its last step" if self.ended else "before its first step"
            self.dead = f"the gate never ended: silent for {now - self.said:.0f} s {at}"
        if self.dead:
            self.supervisor.end_children()

    def superseded(self, seen):
        """Stop what a change since the start has made worthless, while somebody waits for the present tree."""
        now = tree.stamps(self.now.root)
        if now != seen:
            present = tree.Tree(self.now.root)
            for name in self.names:
                if name not in self.ended and name not in self.stopped and present.key(name) != self.now.key(name):
                    self.stopped[name] = "moved"
                    self.stop(name)
        return now

    def stop(self, name):
        with open(os.path.join(self.now.root, self.stops, name), "w", encoding="utf-8"):
            pass

    def clear(self):
        shutil.rmtree(os.path.join(self.now.root, self.stops), ignore_errors=True)

    # ── its verdict ──
    def reds(self):
        return [name for name, verdict in self.ended.items() if verdict != "PASS" and name not in self.stopped]

    def trusted(self):
        """A run whose every fault is a step's own: only then does a green step of it stand."""
        timing = table(self.folder)
        judged = timing is not None and "BUDGET\tERROR" not in timing
        exited = self.closing != PASSED or not self.code  # a passing close and a failing exit is the run's own fault
        return self.sealed and not self.dead and judged and exited and bool(self.closing) and (self.closing == PASSED or
                                                                                    any(v != "PASS" for v in self.ended.values()))

    def keep(self, after):
        if not self.trusted():
            return
        green = {}
        for name, verdict in self.ended.items():
            row = blind.row_of(self.now.rows, name)
            loose = row is None and after.everything != self.now.everything
            loose |= (row is None or row.git == "git") and (after.git, after.reflog) != (self.now.git, self.now.reflog)
            loose |= row is not None and any(state != after.plugins.get(path) for path, state in self.now.plugins.items()
                                             if not row.hides(path))
            if verdict == "PASS" and name not in self.mixed and not loose:
                green[name] = (self.now.key(name),
                               {"key": self.now.key(name), "at": time.strftime("%H:%M"), "when": time.time()})
            elif verdict != "PASS" and name not in self.stopped:
                green[name] = (self.now.key(name), None)
        names = {register(self.now): {"all": sorted({*self.names, *self.left_out}), "when": time.time()}}
        self.store.save(green, self.packages, names, self.seconds)

    def found(self):
        """The red steps in their own words."""
        rows = []
        for name in self.reds():
            log = os.path.join(self.folder, "steps", f"{name}.log")
            if name in self.hung:
                rows.append({"at": os.path.join(self.folder, "steps", f"{name}.hang", "tree.txt"),
                             "what": f"{name} never ended: stopped after {self.hung[name]:.0f} s"})
                continue
            try:
                with open(log, encoding="utf-8", errors="replace") as said:
                    places = shell.places(said.read())
            except OSError:
                places = [{"at": log, "what": self.ended[name]}]
            rows += [{**row, "what": f"{name}: {row['what']}"} for row in places[:8]]
            rows += [{"at": log, "what": f"{name}: {len(places) - 8} more"}] if len(places) > 8 else []
        return rows or [{"at": "", "what": what} for what in [self.closing, *(line for line in shell.errors(self.tail) if line != self.closing)]]


def table(folder):
    with contextlib.suppress(OSError), open(os.path.join(folder, "gate.tsv"), encoding="utf-8") as source:
        return source.read()
    return None


def follow(supervisor, job):
    """Run what does not stand until one verdict holds for the tree as it is, and hand it to the supervisor."""
    root, again = supervisor.root, []
    main = change.main_checkout(root)
    store = Store(os.path.join(run.state_folder(run.project_scratch(root), main), "kept"))
    if store.said:
        supervisor.emit({"news": store.said})
    now = tree.Tree(root)
    for _ in range(ROUNDS):
        if supervisor.judged != now.everything:  # the checks beside the gate come first: what they format, it reads
            supervisor.checks()
            now = tree.Tree(root)
        standing = store.standing(now)
        names = store.names(now)
        event = {"id": job["id"], "ran": 0, "again": again}
        if names and set(names) <= set(standing):
            supervisor.settled = now.everything
            return supervisor.finished({**event, "word": "PASS", "steps": [len(names), len(names)]})
        one = Round(supervisor, now, store, set(standing))
        one.run()
        after = tree.Tree(root)
        one.keep(after)
        if one.dead:
            return supervisor.loose("gate", one.dead, code=1)
        if not one.closing:
            return supervisor.dead("dev.sh iso gate", one.code, one.tail)
        if supervisor.judged != after.everything:  # an edit no step sees still moves what the checks judged
            supervisor.checks()
            after = tree.Tree(root)
        every = [*one.names, *standing]
        moved = [name for name in every if name in one.mixed or now.differs(name, after)]
        if not moved:
            supervisor.settled = after.everything
            if one.closing == PASSED and one.code:
                return supervisor.loose("fence", f"dev.sh iso gate exited {one.code} after its passing close — see the log",
                                        code=one.code)
            event.update(word="PASS" if one.closing == PASSED else "FAIL", code=one.code or 1,
                         steps=[len(standing), len(every)])
            if one.closing != PASSED:
                event.update(found=one.found(), reds=max(1, len(one.reds())))
            again, apart = reds.of(one.folder, [name for name in one.reds() if name not in one.hung])
            if apart:
                event["note"] = f"not run again on the base: {', '.join(apart)}"
            supervisor.finished(event)
            return supervisor.fence([], [{**red, "id": f"{job['id']}/{red['label']}"} for red in again]) if again else None
        again, now = sorted({*again, *moved}), after
        if supervisor.asked_since() > ASKED_S:
            return None  # nobody waits: what still holds is kept for the next --full
    return supervisor.loose("gate", f"files changed during each of {ROUNDS} runs: no verdict holds for the tree as it is")
