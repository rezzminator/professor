"""Which tests, checks and proofs a set of files brings: the one path-to-test map. A `job` is one row
{kind: test|check|proof, label, …} the fence half runs whole.

  pfm/**/*_test.go           go test of its package, `-run` the ::selector byte for byte, else the file's
                             Test and Fuzz funcs (none: the whole package). pfm/e2e/ takes the e2e tag; a file
                             whose //go:build line names jail unnegated the jail tag; any other none
  pfm/**/*.go                its whole package: untagged, then its jail files' funcs under the jail tag
                             (darwin-only ones left out); a deleted one too, while the package stands
  pfm/** but *.go a package  that package whole and, unless its test files alone embed it, each package importing it
    go:embeds (embeds.py)     directly, by its build or its tests; a new or deleted file too
  pfm/journey/*.go           go vet under its tag for Linux and macOS: the suite runs on its own machine only
  any pfm file but *.md      every sweep: a test reading the whole module (it imports testjail/sourcesweep,
                             or SWEEPS names it)
  *.test.mjs                 node --test; x.mjs brings x.test.mjs, except a staged omp fixture runs in its Go jail
  *_test.py                  python3 -m unittest, or run whole when it imports no unittest; x.py brings x_test.py
  *_test.sh, scripts/test-*  itself; a script its same-named test, SCRIPT_TESTS where the name differs; a
                             sourced helper (SOURCED) every tracked test naming it
Any other file is uncovered: checks alone. A Go package is one run a tier, however many files name it."""

from __future__ import annotations

import os
import re
import subprocess

import change
import embeds

# Whole-module tests that walk it without the sourcesweep helper: deps' own reads "..", "..".
SWEEPS = ("pfm/internal/deps/guard_test.go",)
OMP_INSTALLER = "pfm/internal/installer"
OMP_PROFESSOR = "plugins/professor/plugins/professor/omp"
OMP_HANDOFF = "plugins/handoff-compaction/plugins/handoff-compaction"
OMP_NEWCHAT_SOURCES = (
    f"{OMP_INSTALLER}/testdata/omp-newchat.test.mjs",
    f"{OMP_INSTALLER}/testdata/ts-resolve.mjs",
    f"{OMP_PROFESSOR}/newchat.ts",
    f"{OMP_PROFESSOR}/reload.ts",
    f"{OMP_PROFESSOR}/ui.ts",
)
SCRIPT_TESTS = {
    ".claude/scripts/test.sh": ("scripts/test-test.sh", "scripts/test-gate.sh"),
    "infra/fence/gate-blind.tsv": ("scripts/test-gate.sh",),
    ".claude/scripts/dev.sh": ("scripts/test-dev-report.sh .claude/scripts/dev.sh",
                               "infra/fence/tests/iso-housekeeping_test.sh"),
    ".claude/scripts/format-md.sh": ("scripts/test-format-md.sh .claude/scripts/format-md.sh",),
    ".claude/scripts/worktree.conf": ("scripts/test-worktree-local.sh",),
    "templates/project/scripts/format-md.sh": ("scripts/test-format-md.sh templates/project/scripts/format-md.sh",),
    "templates/project/scripts/worktree.conf": ("scripts/test-worktree.sh",),
    "templates/global/scripts/worktree.sh": ("scripts/test-worktree.sh", "scripts/test-worktree-local.sh"),
    "templates/global/scripts/housekeeping.sh": ("scripts/test-housekeeping.sh",),
    "templates/project/scripts/alloc-ports.sh": ("scripts/test-alloc-ports.sh",),
    "infra/fence/local-env.sh": ("infra/fence/tests/fence-env_test.sh", "infra/fence/tests/iso-housekeeping_test.sh"),
    "infra/fence/mkdir-lock.sh": ("infra/fence/tests/mkdir-lock_test.sh", "infra/fence/tests/shared_test.sh",
                                  "infra/fence/tests/gate-history_test.sh"),
}
# A test that takes the script under test as its argument runs once for each.
TAKES_SCRIPT = {
    "scripts/test-format-md.sh": ("templates/project/scripts/format-md.sh", ".claude/scripts/format-md.sh"),
    "scripts/test-dev-report.sh": (".claude/scripts/dev.sh",),
}
# The static checks no gate step runs: --full runs them beside the gate.
BESIDE_GATE = ("rumdl", "codex-markers")
WAIT_DOOR = "scripts/shtest-wait.sh"
SOURCED = ("scripts/shtest.sh", WAIT_DOOR, "scripts/stub-root.sh", "scripts/worktree-verbs.sh")
FUNC = re.compile(r"^func ((?:Test|Fuzz)[A-Za-z0-9_]*)\(", re.M)
UNITTEST = re.compile(r"^\s*(from\s+|import\s+([\w.]+(\s+as\s+\w+)?\s*,\s*)*)unittest([\s.,]|$)", re.M)


class Usage(Exception):
    """An argument no test can take."""


def go_funcs(text):
    return [name for name in FUNC.findall(text) if name != "TestMain"]


def go_bodies(text):
    """Each Test and Fuzz func with its source, up to its closing brace in column 0."""
    found = re.finditer(r"^func ((?:Test|Fuzz)[A-Za-z0-9_]*)\((?:[^\n]*\{[^\n]*\}$|.*?^})", text, re.M | re.S)
    return {match[1]: match[0] for match in found if match[1] != "TestMain"}


def build_line(text):
    found = re.search(r"^//go:build .*", text, re.M)
    return found[0] if found else ""


def tier(text):
    return "jail" if re.search(r"(^|[^!\w])jail(\W|$)", build_line(text)) else ""


class Plan:
    def __init__(self, root, files, deleted=(), what=None, prove=False):
        """`files` are repository-relative, each `path` or `path::selector`; `what` the branch's Change."""
        self.root, self.jobs, self.uncovered, self.notes, self.go = root, [], [], [], {}
        self.embeds = None  # read on the first pfm file that is not Go
        self.files = [name.split("::", 1)[0] for name in files]
        self.files = list(dict.fromkeys(self.files))
        self.deleted, self.change = list(deleted), what
        module = re.search(r"^module\s+(\S+)", self.text("pfm/go.mod"), re.M)
        self.module = module[1] if module else ""
        for name in files:
            path, colons, selector = name.partition("::")
            before = len(self.jobs), sum(len(row["from"]) for row in self.go.values())
            self.derive(path, selector if colons else None)
            if before == (len(self.jobs), sum(len(row["from"]) for row in self.go.values())):
                if path not in self.uncovered and not any(path in job.get("of", ()) for job in self.jobs):
                    self.uncovered.append(path)
        for path in self.deleted:
            self.embedded(path)
            folder = os.path.dirname(path)
            if path.startswith("pfm/") and path.endswith(".go") and not path.endswith("_test.go") and \
                    any(name.endswith(".go") for name in self.listing(folder)):
                self.whole_package(folder, path)
        if any(path.startswith("pfm/") and not path.endswith(".md") for path in self.files + self.deleted):
            self.sweeps()
        self.go_jobs()
        self.proofs()
        if prove:
            self.breaks()
        self.checks()
        for number, job in enumerate(self.jobs):
            job["id"] = number

    # ── reading the checkout ──
    def text(self, path):
        try:
            with open(os.path.join(self.root, path), encoding="utf-8", errors="replace") as source:
                return source.read()
        except (FileNotFoundError, NotADirectoryError):
            return ""

    def exists(self, path):
        return os.path.isfile(os.path.join(self.root, path))

    def listing(self, folder):
        full = os.path.join(self.root, folder)
        return sorted(os.listdir(full)) if os.path.isdir(full) else []

    def grep(self, *args):
        """Tracked files `git grep -l` names; no match is an empty list."""
        done = subprocess.run(["git", "-C", self.root, "grep", "-l", *args], capture_output=True, text=True, check=False)
        if done.returncode > 1:
            raise change.CouldNotTell(f"git grep: {done.stderr.strip()}")
        return done.stdout.splitlines()

    # ── one file ──
    def job(self, path, **row):
        """One test job, once; `of` names the files that brought it."""
        for job in self.jobs:
            if {**job, "of": 0} == {"kind": "test", **row, "of": 0}:
                job["of"].append(path)
                return job
        self.jobs.append({"kind": "test", **row, "of": [path]})
        return self.jobs[-1]

    def derive(self, path, selector):
        base = os.path.basename(path)
        stem, _, kind = base.rpartition(".")
        folder = os.path.dirname(path)
        self.embedded(path)
        if path.startswith("pfm/journey/") and path.count("/") == 2 and kind == "go":
            self.no_selector(path, selector, "the journey suite takes no selector (it is only vetted)", "::")
            self.journey(path)
        elif path.startswith("pfm/") and path.endswith("_test.go"):
            self.go_test_file(path, selector)
        elif path.startswith("pfm/") and kind == "go":
            self.no_selector(path, selector, "a non-test Go file (its whole package runs) takes no selector")
            self.whole_package(folder, path)
        elif path in OMP_NEWCHAT_SOURCES or (
            kind == "ts" and path.startswith((f"{OMP_HANDOFF}/omp/", f"{OMP_HANDOFF}/core/"))
        ):
            self.no_selector(path, selector, "the staged omp fixture runs whole in its Go jail")
            self.package(OMP_INSTALLER, "jail", path)["funcs"].append("TestOMPHandoffCarriesTheWorkOver")
        elif path.endswith(".test.mjs"):
            self.node(path, path, selector)
        elif path.endswith("_test.py"):
            self.python(path, path, selector)
        elif re.fullmatch(r"scripts/test-[^/]*\.py", path):
            self.no_selector(path, selector, "a scripts/test-*.py takes no selector")
            self.job(path, label=path, run="unittest", argv=["python3", path])
        elif path.endswith("_test.sh") or re.fullmatch(r"scripts/test-[^/]*\.sh", path):
            self.no_selector(path, selector, "a shell test takes no selector")
            self.shell(path, path)
        else:
            if selector is not None:
                raise Usage(f"{path}::{selector}: only a test file takes a selector")
            self.source_file(path, folder, stem, kind)

    def journey(self, path):
        self.job(path, label="pfm/journey/", run="journey-vet", argv=[])

    def embedded(self, path):
        """The tests of each package a changed embedded file can break: vet says nothing about data."""
        if not path.startswith("pfm/") or path.endswith(".go"):
            return
        self.embeds = self.embeds or embeds.Embeds(self.root, self.module)
        for folder in self.embeds.selects(path):
            if folder == "pfm/journey":
                self.journey(path)
            else:
                self.whole_package(folder, path)

    @staticmethod
    def no_selector(path, selector, why, joined=None):
        if selector is not None:
            raise Usage(f"{path}{joined + selector if joined else ''}: {why}")

    def source_file(self, path, folder, stem, kind):
        if path in SCRIPT_TESTS:
            for test in SCRIPT_TESTS[path]:
                test, _, script = test.partition(" ")
                if self.exists(test):
                    self.shell(path, test, script)
        elif path in SOURCED:
            self.sourced(path)
        elif path.startswith("pfm/scripts/") and kind == "sh":
            self.shell_if_there(path, f"{path[:-3]}_test.sh")
        elif re.fullmatch(r"(\.claude/)?scripts/[^/]*\.(sh|py)", path):
            self.shell_if_there(path, f"scripts/test-{stem}.sh")
            if self.exists(f"scripts/test-{stem}.py"):
                self.job(path, label=f"scripts/test-{stem}.py", run="unittest", argv=["python3", f"scripts/test-{stem}.py"])
        elif path.startswith("scripts/check/"):
            self.shell_if_there(path, "scripts/test-test.sh")
            self.shell_if_there(path, "scripts/test-gate.sh")
        elif re.fullmatch(r"infra/fence/[^/]*\.sh", path):
            self.shell_if_there(path, f"infra/fence/tests/{stem}_test.sh")
        elif kind == "mjs" and self.exists(f"{path[:-4]}.test.mjs"):
            self.node(path, f"{path[:-4]}.test.mjs", None)
        elif kind == "py" and self.exists(f"{path[:-3]}_test.py"):
            self.python(path, f"{path[:-3]}_test.py", None)

    def shell_if_there(self, path, test):
        if self.exists(test):
            self.shell(path, test)

    def shell(self, path, test, script=""):
        for under in TAKES_SCRIPT.get(test, ("",)):
            if not script or script == under:
                self.job(path, label=f"{test} {under}".strip(), run="shell", argv=["bash", test] + ([under] if under else []))

    def node(self, path, test, selector):
        pattern = [] if selector is None else [f"--test-name-pattern={selector}"]
        self.job(path, label=test if selector is None else f"{test}::{selector}", run="tap",
                 argv=["node", "--test", "--test-reporter=tap", *pattern, test])

    def python(self, path, test, selector):
        if not UNITTEST.search(self.text(test)):
            self.no_selector(path, selector,
                             "a script-style Python test (no unittest import; it runs whole) takes no selector")
            self.job(path, label=test, run="script", argv=["python3", test])
            return
        pick = [] if selector is None else ["-k", selector]
        folder = os.path.dirname(test) or "."
        # unittest imports a/b/c_test.py as a.b.c_test: a module b/a.py on the path would stand in for the folder a
        first = test.split("/")[0]
        hides = any(self.exists(f"{folder}/{name}") for name in (f"{first}.py", f"{first}/__init__.py"))
        self.job(path, label=test if selector is None else f"{test}::{selector}", run="unittest",
                 argv=["python3", "-m", "unittest", test, *pick], **({} if hides else {"pythonpath": folder}))

    def sourced(self, path):
        """Every tracked shell test naming the helper; for the wait door also through a file sourcing it."""
        loaders = []
        if path == WAIT_DOOR:
            loaders = [name for name in self.grep("-E", "--", r"^[[:space:]]*(source|\.)[[:space:]].*shtest-wait\.sh", "*.sh")
                       if not re.search(r"_test\.sh$|^scripts/test-", name) and name != path]
        for test in change.names(change.git(self.root, "ls-files", "-z", "--", "*_test.sh", "scripts/test-*.sh")):
            text = self.text(test)
            near = [os.path.relpath(name, os.path.dirname(test) or ".") for name in loaders]
            if test != path and any(name in text for name in [path, *loaders, *near]):
                self.shell(path, test)

    # ── Go packages ──
    def package(self, folder, tags, path):
        row = self.go.setdefault((folder, tags), {"whole": False, "funcs": [], "from": []})
        row["from"].append(path)
        return row

    def go_test_file(self, path, selector):
        folder, text = os.path.dirname(path), self.text(path)
        tags = "e2e" if f"{folder}/".startswith("pfm/e2e/") else tier(text)
        if selector is not None:
            self.go_job(f"{path}::{selector}", folder, tags, selector, [path])
        elif go_funcs(text):
            self.package(folder, tags, path)["funcs"] += go_funcs(text)
        else:
            self.whole_package(folder, path)

    def whole_package(self, folder, path):
        if f"{folder}/".startswith("pfm/e2e/"):
            self.package(folder, "e2e", path)["whole"] = True
            return
        unit, jail = False, []
        for name in self.listing(folder):
            if name.endswith("_test.go"):
                text = self.text(f"{folder}/{name}")
                if tier(text) != "jail":
                    unit = True
                elif not name.endswith("_darwin_test.go") and "darwin" not in build_line(text):
                    jail += go_funcs(text)
        if unit or not jail:
            self.package(folder, "", path)["whole"] = True
        if jail:
            row = self.package(folder, "jail", path)
            row["funcs"], row["whole"] = jail, True

    def sweeps(self):
        found = self.grep("-F", 'testjail/sourcesweep"', "--", "pfm/*_test.go")
        for path in [*found, *(name for name in SWEEPS if self.exists(name))]:
            if not path.startswith("pfm/internal/testjail/sourcesweep/") and path not in self.files:
                self.go_test_file(path, None)

    def go_jobs(self):
        for (folder, tags), row in self.go.items():
            files = list(dict.fromkeys(row["from"]))
            if row["whole"]:
                label = f"{folder}/" + (" (jail)" if tags == "jail" else "")
            else:
                label = files[0] if len(files) == 1 else f"{folder}/ ({', '.join(map(os.path.basename, files))})"
            pick = None if row["whole"] and tags != "jail" else f"^({'|'.join(dict.fromkeys(row['funcs']))})$"
            self.go_job(label, folder, tags, pick, files)

    def go_job(self, label, folder, tags, pick, files):
        if not self.module:
            raise Usage("pfm/go.mod names no module")
        job = self.job(files[0], label=label, run="go", folder=folder, tags=tags, pick=pick,
                       package=self.module + folder[len("pfm"):])
        job["of"] = list(dict.fromkeys([*job["of"], *files]))

    # ── proof ──
    def proofs(self):
        tests = [path for path in self.files if re.search(r"_test\.(go|sh|py)$|\.test\.mjs$|^scripts/test-", path)]
        if tests and self.change is None:
            self.notes.append("proof not done: no develop to compare with")
        if self.change is None:
            return
        tests = [path for path in tests if path in self.change.files]
        other = [path for path in tests if not path.endswith("_test.go")]
        if other:
            self.notes.append(f"proof is done for Go alone, not for {', '.join(other)}")
        apart = [path for path in tests if re.match(r"pfm/(e2e|journey)/[^/]*_test\.go$", path)]
        if apart:
            self.notes.append(f"proof not done for e2e and journey tests: {', '.join(apart)}")
        groups = {}
        for path in tests:
            if path.endswith("_test.go") and path.startswith("pfm/") and path not in apart:
                groups.setdefault((os.path.dirname(path), tier(self.text(path))), []).append(path)
        moved = [path for path in self.change.files + self.change.deleted if path.startswith("pfm/")
                 and not path.endswith(("_test.go", ".md")) and "/testdata/" not in path]
        known = set(change.names(change.git(self.root, "ls-tree", "-r", "-z", "--name-only", self.change.base, "--", "pfm")))
        for (folder, tags), files in sorted(groups.items()):
            was, funcs = {}, []
            for path in self.change.files + self.change.deleted:
                if path.endswith("_test.go") and os.path.dirname(path) == folder and path in known:
                    was.update(go_bodies(change.git(self.root, "show", f"{self.change.base}:{path}").decode(errors="replace")))
            for path in files:
                funcs += [name for name, body in go_bodies(self.text(path)).items() if was.get(name) != body]
            if funcs and not moved:
                self.notes.append(f"proof not done: no production file under pfm/ changed ({', '.join(funcs)})")
            elif funcs:
                self.jobs.append({"kind": "proof", "label": f"{folder}/", "folder": folder, "tags": tags, "funcs": funcs,
                                  "module": self.module,
                                  "base": self.change.base, "was": [path for path in moved if path in known],
                                  "new": [path for path in moved if path not in known]})

    def breaks(self):
        """The changed lines of the changed production code, for the proofs the base's code cannot give (breaks.py)."""
        if not any(job["kind"] == "proof" for job in self.jobs):
            self.notes.append("--prove-red: no new or changed Go test to prove")
            return
        rows = []
        for path in self.change.files:
            if not re.match(r"pfm/.*(?<!_test)\.go$", path) or "/testdata/" in path:
                continue
            said = change.git(self.root, "diff", "-U0", "--no-color", "--no-ext-diff", self.change.base, "--", path).decode(errors="replace")
            lines = [[int(at), int(at) + int(count or 1) - 1] for at, count in
                     re.findall(r"^@@ -\S+ \+(\d+)(?:,(\d+))? @@", said, re.M) if count != "0"]
            lines = lines or ([] if said else [[1, 1 << 30]])  # an untracked file is new whole
            rows += [{"path": path, "lines": lines}] if lines else []
        self.jobs.append({"kind": "breaks", "label": "each changed statement broken", "files": rows})

    # ── checks ──
    def checks(self):
        both = self.files + self.deleted
        go = [path for path in self.files if path.startswith("pfm/") and path.endswith(".go")]
        gone = any(path.startswith("pfm/") and path.endswith(".go") for path in self.deleted)
        docs = [path for path in self.files if path.endswith(".md")]
        if any(path.startswith("pfm/") for path in both):
            self.check("fmt", go)
            self.check("typecheck", [] if gone else go, always=True)
            self.check("lint-new", go)
            self.check("arch", go, always=True)
        self.check("rumdl", docs)
        self.check("leak", self.files)
        if any(path.endswith((".sh", ".py", ".mjs", ".js")) for path in self.files):
            self.check("shtest-clock", [], always=True)
        if any(not path.startswith("pfm/") for path in both):
            for name in ("clone", "placeholders", "scratch-paths", "output-styles", "descriptions", "codex-markers"):
                self.check(name, [], always=True)

    def check(self, name, files, always=False):
        if files or always:
            self.jobs.append({"kind": "check", "label": name, "files": files})
