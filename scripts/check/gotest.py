"""Go tests in the fence: one package run and its verdict, what a unit run read, and the proof of new
tests on the base's production code. BROKEN STATE: a run that exits 0 without a `--- PASS` is
NO-TEST-RAN, a skip pfm/scripts/known-skips.tsv does not list UNLISTED-SKIP, both red."""

from __future__ import annotations

import json
import math
import os
import re
import tempfile
import threading

import shell

BLOCK = re.compile(r"^\s*=== (?:RUN|CONT|NAME|PAUSE)\s*(\S*)")
CLOSE = re.compile(r"^\s*--- (PASS|FAIL|SKIP): (\S+)(?: \(([\d.]+)s\))?")
SAID = re.compile(r"^\s+(\S+\.go):(\d+): ?(.*)")
BROKEN = re.compile(r"^(?:vet: )?(\S+\.go):(\d+)(?::\d+)?: (.*)")
FRAME = re.compile(r"^\s+(/\S+\.go):(\d+)")
NOTHING_RAN = re.compile(r"\[no tests to run\]|\[no test files\]")
NOT_BUILT = re.compile(r"\[(build|setup) failed\]|no non-test Go files")
# A run's own scratch starts empty and dies with it; the image's files change only with its key, a module
# in the cache with go.sum. Neither is an input a verdict can go stale on.
NO_INPUT = ("/tmp/", "/root/", "/pfm-disk/", "/pfm-timing/", "/dev/", "/var/tmp/", "/usr/", "/etc/", "/bin/", "/lib",
            "/opt/", "/cache/gomod/")
SHARD_S = 25
NOT_COMPILED = "does not compile on the old code: no proof"


def compile_errors(text):
    """Compiler and vet lines, each under its `# package` header, as findings."""
    found, inside = [], False
    for line in text.splitlines():
        match = BROKEN.match(line)
        inside = line.startswith("# ") or (inside and bool(match or line.startswith("\t")))
        if match and (inside or line.startswith("vet: ")):
            found.append({"at": f"pfm/{os.path.normpath(match[1])}:{match[2]}", "what": match[3], "group": "compile"})
    return found


class Output:
    """A `go test -v` output read back: each test's verdict and seconds, and what its failures said."""

    def __init__(self, text, folder):
        self.verdicts, self.seconds, self.crashed = {}, {}, ""
        self.broken = compile_errors(text)
        said, now, last, crash, crashes = {}, "", None, None, []
        for line in text.splitlines():
            if BLOCK.match(line):
                now, last, crash = BLOCK.match(line)[1] or now, None, None  # no panic says it: a next run's output
            elif CLOSE.match(line):
                word, name, took = CLOSE.match(line).groups()
                self.verdicts[name], self.seconds[name], last = word, float(took or 0), None
            elif crash is not None:
                if not crash["at"] and FRAME.match(line) and FRAME.match(line)[1].startswith(shell.ROOT + "/"):
                    path, number = FRAME.match(line).groups()
                    crash["at"] = f"{path[len(shell.ROOT) + 1:]}:{number}"
            elif re.match(r"(panic|fatal error): ", line):
                self.crashed = now.split("/")[0]
                crash = {"at": "", "what": f"{now}: {line}"}
                crashes.append(crash)
            elif SAID.match(line):
                name, number, text_ = SAID.match(line).groups()
                last = {"at": f"{folder}/{name}:{number}", "what": text_.strip()}
                said.setdefault(now, []).append(last)
            elif last is not None and line.startswith("        ") and line.strip():
                last["what"] += f" | {line.strip()}"
        self.failures = crashes
        failed = [name for name, word in self.verdicts.items() if word == "FAIL"]
        for name in failed:
            for row in said.get(name, ()):
                self.failures.append({"at": row["at"], "what": f"{name}: {row['what']}"})
            if not said.get(name) and not any(other.startswith(f"{name}/") for other in failed):
                self.failures.append({"at": f"{folder}/", "what": f"{name} failed and said nothing"})


class Packages:
    """The module's packages, listed once a run: who imports a package, and what each test binary is built of."""

    def __init__(self):
        self.lock, self.rows, self.read = threading.Lock(), {}, {}

    def list(self, *flags):
        with self.lock:
            if flags not in self.rows:
                self.rows[flags] = shell.run(["go", "-C", "pfm", "list", *flags, "./..."], split=True)
        return self.rows[flags]

    def parsed(self, *flags):
        """The `-json` listing's rows, read once a run, or None when go cannot say."""
        code, out, _ = self.list(*flags)
        if code or not out.strip():
            return None
        with self.lock:
            if flags not in self.read:
                self.read[flags] = listed(out)
        return self.read[flags]

    def importers(self, module, folders):
        """(folders plus every package whose build or tests reach one, error)"""
        shape = '{{.ImportPath}}{{"\\t"}}{{join .Imports " "}}{{"\\t"}}{{join .TestImports " "}} {{join .XTestImports " "}}'
        code, out, err = self.list("-tags", "jail", "-e", "-f", shape)
        if code or not module:
            return [], f"{out}{err}" if module else "pfm/go.mod names no module path"
        named = {module + folder[len("pfm"):] for folder in folders}
        rows = [(path, set(own.split()), set(" ".join(tests).split()))
                for path, own, *tests in (line.split("\t") for line in out.splitlines() if "\t" in line)
                if path.startswith(module)]
        reached = set(named)
        while True:  # an importer's importer compiles against the change too; a test's imports reach no further
            grown = {path for path, own, _ in rows if path not in reached and own & reached}
            if not grown:
                break
            reached |= grown
        reached |= {path for path, _, tests in rows if tests & reached}
        return [*folders, *("pfm" + path[len(module):] for path, _, _ in rows if path in reached - named)], ""

    def built_of(self, package):
        """Every repository path the package's test binary is built of, or None when go cannot say."""
        rows = self.parsed("-e", "-test", "-deps",
                           "-json=ImportPath,Dir,Deps,EmbedFiles,TestEmbedFiles,XTestEmbedFiles")
        return None if rows is None else sources(rows, package, shell.ROOT, shell.ROOT)

    def compiled(self, package):
        """The checkout's Go files, tests aside, in the package's test binary, or None when go cannot say."""
        rows = self.parsed("-e", "-test", "-deps", "-json=ImportPath,Dir,Deps,GoFiles") or {}
        if f"{package}.test" not in rows:
            return None
        found = set()
        for name in {package, *(dep.split(" ")[0] for dep in rows[f"{package}.test"].get("Deps") or ())}:
            row = rows.get(name) or {}
            if row.get("Dir", "").startswith(shell.ROOT + "/"):
                found.update(os.path.relpath(os.path.join(row["Dir"], file), shell.ROOT) for file in row.get("GoFiles") or ())
        return found


def listed(out):
    """`go list -json`'s rows by import path, a test variant under its package's."""
    rows, reader, at = {}, json.JSONDecoder(), 0
    while at < len(out.rstrip()):
        row, at = reader.raw_decode(out, at + len(out[at:]) - len(out[at:].lstrip()))
        rows.setdefault(row["ImportPath"].split(" ")[0], row)
    return rows


def sources(rows, package, home, root):
    """Every path of the checkout the package's test binary is built of, or None when go did not list it;
    `home` is the checkout as go saw it, `root` as this process does."""
    if f"{package}.test" not in rows:
        return None
    paths = set()
    for name in {package, *(dep.split(" ")[0] for dep in rows[f"{package}.test"].get("Deps") or ())}:
        row = rows.get(name) or {}
        if not row.get("Dir", "").startswith(home + "/"):
            continue
        folder = row["Dir"][len(home) + 1:]
        paths.update([folder, *(f"{folder}/{entry.name}" for entry in os.scandir(os.path.join(root, folder)) if entry.is_file())])
        for kind in ("EmbedFiles", "TestEmbedFiles", "XTestEmbedFiles"):
            for embedded in row.get(kind) or ():
                path = f"{folder}/{embedded}"
                while path != folder:
                    paths.add(path)
                    path = os.path.dirname(path)
    return paths


def opened(log, folder):
    """The repository paths a test binary opened, or None when it read one outside that no rule covers. Go
    records no path a child process opens; the unit net (pfm/internal/testjail) refuses a unit test any child."""
    paths, here = set(), os.path.join(shell.ROOT, folder)  # where go test starts the binary
    with open(log, encoding="utf-8", errors="replace") as source:
        for line in source:
            word, _, name = line.rstrip("\n").partition(" ")
            path = os.path.normpath(os.path.join(here, name))
            if word == "chdir":
                here = path
            elif word in ("open", "stat"):
                if path == shell.ROOT or path.startswith(shell.ROOT + "/"):
                    paths.add(os.path.relpath(path, shell.ROOT))
                elif not f"{path}/".startswith(NO_INPUT) and path != "/":
                    return None
    return paths


def flags(name="AFFECTED"):
    made = [f"-count={os.environ['PFM_FENCE_TEST_COUNT']}", "-timeout", os.environ[f"PFM_FENCE_{name}_TIMEOUT"]]
    for flag, knob in (("-p", "PFM_FENCE_AFFECTED_P"), ("-parallel", "PFM_FENCE_AFFECTED_PARALLEL")):
        made += [flag, os.environ[knob]] if os.environ.get(knob) else []
    return made


def shards(job, scratch):
    """The job's selectors, split over processes where test-shard.sh's table says the package's tests stand
    alone and the last run's seconds say it pays."""
    with open("pfm/scripts/test-shard.sh", encoding="utf-8") as source:
        apart = re.findall(r"^\s+PREFIX \+ '([^']+)'", source.read(), re.M)
    names = re.fullmatch(r"\^\((.*)\)\$", job["pick"] or "")
    times = os.path.join(os.environ.get("PFM_TEST_TIMING_DIR") or scratch, "check-seconds.json")
    try:
        with open(times, encoding="utf-8") as source:
            seconds = json.load(source)
    except (OSError, ValueError):
        seconds = {}  # no record yet: every test counts the same
    if not names or job["folder"][len("pfm/"):] not in apart:
        return [job["pick"]], times, seconds
    took = {name: seconds.get(f"{job['folder']} {name}", 1.0) for name in names[1].split("|")}
    count = min(shell.slots(), len(took), max(1, math.ceil(sum(took.values()) / SHARD_S)))
    piles = [[0.0, []] for _ in range(count)]
    for name in sorted(took, key=took.get, reverse=True):
        pile = min(piles, key=lambda row: row[0])
        pile[0] += took[name]
        pile[1].append(name)
    return [f"^({'|'.join(names)})$" for _, names in piles], times, seconds


def test(job, packages, scratch):
    """One package run; the event's fields."""
    picks, times, seconds = shards(job, scratch)
    unit = not job["tags"]
    # one testlog a process: go truncates the file it is given
    logs = [os.path.join(scratch, f"testlog-{job['id']}-{number}") for number in range(len(picks))]
    runs = []
    for pick, log in zip(picks, logs):
        command = ["go", "-C", "pfm", "test", "-v", *flags()]
        command += ["-exec", f"{shell.ROOT}/scripts/check/testlog.sh"] if unit else ["-tags", job["tags"]]
        command += ["." + job["folder"][len("pfm"):] + "/", *(["-run", pick] if pick is not None else [])]
        runs.append(shell.start(command, {**os.environ, "PFM_CHECK_TESTLOG": log}))
    done = [shell.finish(run) for run in runs]
    text, code = "\n".join(out for _, out, _ in done), max((abs(code) for code, _, _ in done), default=1)
    said = Output(text, job["folder"])
    if len(picks) > 1 or said.verdicts:
        remember(times, seconds, {f"{job['folder']} {name}": took for name, took in said.seconds.items() if "/" not in name})
    event = {"out": text, "ran": sum("/" not in name for name in said.verdicts)}
    if code:
        found = said.broken or said.failures or shell.tail(text, job["folder"] + "/")
        names = [name for name, word in said.verdicts.items() if word == "FAIL" and "/" not in name]
        names += [said.crashed] if said.crashed and said.crashed not in names else []
        return {**event, "word": "FAIL", "code": code, "found": found, "names": names}
    loose = unlisted(job["package"], [name for name, word in said.verdicts.items() if word == "SKIP"])
    if loose:
        return {**event, "word": "UNLISTED-SKIP", "found": [
            {"at": f"{job['folder']}/", "what": f"{name} skipped, and pfm/scripts/known-skips.tsv does not list it"}
            for name in loose]}
    if NOTHING_RAN.search(text) or "PASS" not in said.verdicts.values():
        return {**event, "word": "NO-TEST-RAN", "found": [{"at": job["label"], "what": "no test ran"}]}
    built = packages.built_of(job["package"]) if unit else None
    read = [opened(log, job["folder"]) for log in logs if os.path.exists(log)] if built is not None else []
    if len(read) != len(logs) or None in read:
        return {**event, "word": "PASS", "read": None}
    return {**event, "word": "PASS", "read": sorted(built.union(*read))}


def remember(times, seconds, took):
    """The tests' seconds, for the next split; a loss only makes that split less even."""
    seconds.update(took)
    try:
        with tempfile.NamedTemporaryFile("w", dir=os.path.dirname(times), delete=False, encoding="utf-8") as out:
            json.dump(seconds, out)
        os.replace(out.name, times)
    except OSError as error:
        shell.note(f"test seconds not recorded in {times}: {error}")


def unlisted(package, skipped):
    try:
        with open("pfm/scripts/known-skips.tsv", encoding="utf-8") as source:
            listed = {tuple(line.split("\t")[:2]) for line in source}
    except OSError:
        shell.note("pfm/scripts/known-skips.tsv unreadable — every skip counts as unlisted")
        listed = set()
    return [name for name in skipped if not {(package, name), (package, name.split("/")[0])} & listed]


def overlay(job, scratch):
    """go's -overlay file: every production file the branch changed, as the base has it."""
    swap = {f"{shell.ROOT}/{path}": "" for path in job["new"]}
    for number, path in enumerate(job["was"]):
        code, out, err = shell.git("show", f"{job['base']}:{path}")
        if code:
            raise OSError(f"git show {job['base'][:12]}:{path}: {err.strip()}")
        swap[f"{shell.ROOT}/{path}"] = f"{scratch}/base-{job['id']}-{number}"
        with open(swap[f"{shell.ROOT}/{path}"], "wb") as old:
            old.write(out)
    with open(f"{scratch}/overlay-{job['id']}.json", "w", encoding="utf-8") as out:
        json.dump({"Replace": swap}, out)
    return out.name


def prove(job, scratch):
    """Each new or changed test on the base's production code: {name: how it ended there}."""
    try:
        env = {**os.environ, "GOFLAGS": f"{os.environ.get('GOFLAGS', '')} -overlay={overlay(job, scratch)}".strip()}
    except OSError as error:
        return {"word": "NOT-DONE", "out": str(error), "rows": {name: f"not proven: {error}" for name in job["funcs"]}}
    left, rows, text = list(job["funcs"]), {}, ""
    while left:
        command = ["go", "-C", "pfm", "test", "-v", "-count=1", "-timeout", "2m", *(["-tags", job["tags"]] if job["tags"] else []),
                   "." + job["folder"][len("pfm"):] + "/", "-run", f"^({'|'.join(left)})$"]
        _, out, _ = shell.run(command, env)
        text += out
        said = Output(out, job["folder"])
        ends = {name: said.verdicts[name] for name in left if name in said.verdicts}
        if said.crashed in left:
            ends[said.crashed] = "FAIL"
        if not ends:
            why = NOT_COMPILED if NOT_BUILT.search(out) or said.broken else "did not run"
            ends = {name: why for name in left}
        rows.update(ends)
        left = [name for name in left if name not in ends]
    return {"word": "DONE", "out": text, "rows": rows}


def every_compile_error(folders):
    """Every error of every package, where go vet stops at a package's first."""
    found = []
    for tags in ([], ["-tags", "jail"]):
        names = ["." + folder[len("pfm"):] for folder in folders] or ["./..."]
        _, out, _ = shell.run(["go", "-C", "pfm", "test", "-c", "-o", os.devnull, "-gcflags=-e", *tags, *names])
        found += [row for row in compile_errors(out) if row not in found]
    return found

