"""The answer in one screen: the verdict first, then what is red with its place, expected, actual and fix,
then the proof, the gaps, and the log path last. Never past LINES: the longest groups shrink, and the
command that prints the whole answer is named."""

from __future__ import annotations

import time

LINES, WIDTH, CHARS = 40, 400, 8900
PROOF = {
    "FAIL": "fails on the old code (good)",
    "PASS": "passes on the old code too: it proves nothing about this change",
    "SKIP": "skipped on the old code: no proof",
}


def join(names, most=12):
    names = list(names)
    return ", ".join(names[:most]) + (f" and {len(names) - most} more" if len(names) > most else "")


def count(number, what):
    return f"{number} {what}{'' if number == 1 else 's'}"


def clip(line):
    return line if len(line) <= WIDTH else f"{line[:WIDTH - 1]}…"


def gate(events):
    """How far the full gate's present run is: its steps, those left out as kept, running {step: began} and ended."""
    now = {"steps": [], "round": [], "running": {}, "ended": {}, "red": 0}
    for event in events:
        if "round" in event:
            now = {"steps": [], "round": event["round"], "running": {}, "ended": {}, "red": 0}
        elif "steps" in event and "id" not in event:
            now["steps"] = event["steps"]
        elif "began" in event:
            now["running"][event["step"]] = event["began"]
        elif "ended" in event:
            now["running"].pop(event["step"], None)
            now["ended"][event["step"]] = event["ended"]
            now["red"] += event["red"]
    return now


class Answer:
    def __init__(self, row, events, end, note, seconds):
        self.row, self.end, self.note, self.seconds = row, end, note, seconds
        self.jobs = {job["id"]: job for job in row["jobs"]}
        self.events = list({event["id"]: event for event in events if "id" in event}.values())  # a rerun's verdict wins
        self.said = [event["news"] for event in events if "news" in event]
        self.gate = gate(events)
        self.loose = [event for event in events if "loose" in event]
        self.base = {event["base"]: event for event in events if "base" in event}
        self.wrote = [path for event in events for path in event.get("rewrote", ())]
        self.left = [path for event in events for path in event.get("left", ())]
        self.red = [event for event in self.events if event["word"] not in ("PASS", "DONE", "NOT-DONE")]

    def first(self):
        """The verdict with its counts, or what is done of a check still running."""
        told = {event["id"] for event in self.events}
        tests = [event for event in self.events if self.jobs[event["id"]]["kind"] == "test"]
        checks = sum(self.jobs[event["id"]]["kind"] in ("check", "plugin", "gate") for event in self.events)
        reds = len(self.loose) + sum(event.get("reds", 1) for event in self.red)
        ran = f"{count(sum(event.get('ran', 0) for event in tests), 'test')} in {count(len(tests), 'run')}"
        away = any(job["kind"] == "github" for job in self.jobs.values())
        words = [ran if tests else "the tests on GitHub" if away else "no test", count(checks, "check")]
        ends = [f"{self.seconds:.1f} s", self.row["about"]]
        if any(job["kind"] == "gate" for job in self.jobs.values()):
            words = [f"{kept} of {steps} gate steps kept"
                     for kept, steps in (event["steps"] for event in self.events if "steps" in event) if steps]
        if self.end is None:
            waits = [job["label"] for number, job in self.jobs.items() if number not in told]
            if self.gate["steps"]:
                reds, words = self.gate["red"], [f"{len(self.gate['ended'])} of {len(self.gate['steps'])} gate steps done, "
                                                 f"{len(self.gate['round'])} kept"]
                waits = [f"{step} {time.time() - began:.0f} s" for step, began in self.gate["running"].items()]
            return [f"RUNNING after {self.seconds:.0f} s, {f'{reds} red so far' if reds else 'no red so far'} · " +
                    " · ".join([*words, ends[1]]), f"still running: {join(waits) or 'the end of its fence run'}",
                    "type the same command again to go on waiting for it"]
        if self.end["end"] == "PASS":
            return [" · ".join(["VERDICT PASS", *words, *ends])]
        return [" · ".join([f"VERDICT FAIL {reds} red", *words, *ends])]

    def news(self):
        """What the run did besides checking, on one line."""
        parts = [*([self.note] if self.note else []), *self.said]
        if self.wrote:
            parts.append(f"formatted in place: {join(self.wrote)}")
        again = [step for event in self.events for step in event.get("again", ())]
        if again:
            parts.append(f"files changed while the gate ran, so these ran again: {join(again)}")
        kept = {}
        for event in self.events:
            if "kept" in event:
                kept.setdefault(event["kept"], []).append(self.jobs[event["id"]]["label"])
        for at, labels in sorted(kept.items()):
            parts.append(f"kept from {at}: " + ("everything" if len(labels) == len(self.jobs) else join(labels, 6)))
        return [" · ".join(parts)] if parts else []

    def reds(self):
        """[title, rows] of each red, compile errors of every package together and once."""
        groups, broken = [], {}
        for event in self.loose:
            groups.append([f"CHECK FAIL {event['loose']}",
                           [f"  {event['what']}", *(clip(f"  {row}") for row in event.get("rows", ()))]])
        if self.left:
            groups.append(["not formatted, files changed meanwhile", [f"  {path}" for path in self.left]])
        for event in self.red:
            job, rows = self.jobs[event["id"]], self.on_base(event["id"])
            for at in self.base:  # a gate's reds, step by step
                rows += self.on_base(at) if str(at).startswith(f"{event['id']}/") else []
            for row in event.get("found", ()):
                if row.get("group") == "compile":
                    broken.setdefault((row["at"], row["what"].split(" (typecheck)")[0].removeprefix("undefined: ")), row)
                    continue
                rows.append(clip(f"  {row['at']}  {row['what']}" if row["at"] else f"  {row['what']}"))
                if row.get("fix"):
                    rows.append(clip(f"    fix: {row['fix']}"))
            name = "CHECK" if job["kind"] in ("check", "plugin", "gate") else "TEST"
            groups.append([f"{name} {event['word']} {job['label']}" + ("" if rows else ": does not compile"), rows])
        if broken:
            rows = [clip(f"  {row['at']}  {row['what']}") for _, row in sorted(broken.items())]
            silent = [group for group in groups if not group[1]]
            groups = [["does not compile: " + join(group[0].split(" ", 2)[2].partition(":")[0] for group in silent), rows],
                      *(group for group in groups if group[1])]
        return groups

    def on_base(self, number):
        """How each red test of a job stands on the base, first of its rows."""
        event, ends = self.base.get(number), {}
        if event is None:
            return []
        for name, end in event["rows"].items():
            ends.setdefault(end, []).append(name)
        return [clip(f"  {end} ({event['commit']}): {join(names)}") for end, names in ends.items()]

    def broken(self):
        """--prove-red: every broken statement with the tests that went red, the unnoticed ones first."""
        rows = [row for event in self.events for row in event.get("breaks", ())]
        if not rows:
            return []
        silent = [row for row in rows if not row["red"] and not row["not"]]
        left, seen = [row for row in rows if row["not"]], [row for row in rows if row["red"]]
        said = [f"  {row['at']}  {row['what']}: NO TEST NOTICED" for row in silent]
        said += [f"  {row['at']}  {row['what']}: not tried, {row['not']}" for row in left]
        said += [f"  {row['at']}  {row['what']}: red {join(row['red'])}" for row in seen]
        title = f"--prove-red: {count(len(rows), 'changed statement')} broken one at a time: {len(seen)} noticed, " \
                f"{len(silent)} noticed by no test, {len(left)} not tried"
        return [[title, list(map(clip, said))]]

    def room(self):
        near = {path: left for event in self.events for path, left in event.get("room", {}).items()}
        return [clip("room under the line ceiling: " + ", ".join(f"{path} {left} left" if left >= 0 else f"{path} {-left} over"
                                                                 for path, left in sorted(near.items(), key=lambda row: row[1])))] if near else []

    def proof(self, wide):
        ends = {}
        for event in self.events:
            for name, end in event.get("rows", {}).items():
                ends.setdefault(PROOF.get(end, end), []).append(name)
        if wide:
            return [f"proof: {name} {end}" for end, names in ends.items() for name in names]
        return ["proof: " + "; ".join(f"{join(names)}: {end}" for end, names in ends.items())] if ends else []

    def gaps(self):
        parts = [f"no test covers {join(self.row['uncovered'])}"] if self.row["uncovered"] else []
        parts += self.row["notes"]
        parts += [f"{self.jobs[event['id']]['label']}: {event['note']}" for event in self.events if event.get("note")]
        return [clip("not covered: " + "; ".join(parts))] if parts else []

    def lines(self, whole=""):
        """(the screen, the whole answer); `whole` is the file the whole answer is written to."""
        groups = self.reds()
        wide = bool(groups)
        groups += self.broken()
        if wide:
            groups.append(["", self.proof(True)])
        head = [clip(line) for line in [*self.first(), *self.news()]]
        foot = [clip(line) for line in [*([] if wide else self.proof(False)), *self.gaps(), *self.room(), f"log: {self.row['log']}"]]

        def drawn(parts):
            return [*head, *(line for title, rows in parts for line in ([title] if title else []) + rows), *foot]

        def over(lines, spare=0):
            return len(lines) + spare > LINES or sum(map(len, lines)) + len(lines) + spare * 200 > CHARS

        everything = drawn(groups)
        if not over(everything):
            return everything, everything
        cut, left = [[title, list(rows)] for title, rows in groups], 0
        while over(drawn(cut), 1) and any(len(rows) > 1 for _, rows in cut):
            max(cut, key=lambda group: len(group[1]))[1].pop()
            left += 1
        while over(drawn(cut), 1) and cut:
            left += 1 + len(cut.pop()[1])
        shown = drawn(cut)
        return [*shown[:-1], f"+{count(left, 'more line')}: cat {whole}", shown[-1]], everything
