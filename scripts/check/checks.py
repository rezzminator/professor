"""The static checks in the fence, one function a check: each returns the event's word, output and
findings `{at, what, fix}`. The two formatters rewrite first: their result is laid over the read-only
checkout for this run and handed to the host, so a formatting is never a red."""

from __future__ import annotations

import base64
import hashlib
import os
import re
import shutil
from concurrent.futures import ThreadPoolExecutor
import subprocess

import gotest
import shell

LINT = re.compile(r"^([^\s:]+):(\d+)(?::\d+)?: (.*)")
ROOM = 25  # a changed file with no more lines left under its ceiling is named
RUMDL_FIX = "rumdl cannot fix this one: edit the line"


def command(argv, fix=None):
    def check(_job):
        code, out, _ = shell.run(argv)
        if not code:
            return {"word": "PASS", "out": out}
        return {"word": "FAIL", "out": out, "found": [{**row, **({"fix": fix} if fix else {})} for row in shell.places(out)]}
    return check


def catalogue(name):
    return command(["bash", "scripts/check/catalogue.sh", name])


def lint_new(job):
    files = {path[len("pfm/"):] for path in job["files"]}
    folders = sorted({"./" + os.path.dirname(path) for path in files})
    code, out, _ = shell.run(["make", "-C", "pfm", "--no-print-directory", "lint-new", f"LINT_PKGS={' '.join(folders)}"])
    found, others = [], 0
    for line in out.splitlines():
        match = LINT.match(line)
        if not match:
            continue
        path = os.path.normpath(match[1].replace(f"{shell.ROOT}/pfm/", "").removeprefix("pfm/"))
        broken = re.search(r"\(typecheck\)\s*$", match[3])
        if broken or path in files:
            found.append({"at": f"pfm/{path}:{match[2]}", "what": match[3], **({"group": "compile"} if broken else {})})
        else:
            others += 1
    if not code or (others and not found):
        note = f"burn-down, not your red: {others} finding(s), none on a file you named" if code else ""
        return {"word": "PASS", "out": out, "note": note}
    if not found:
        found = [{"at": "", "what": f"lint-new exited {code} with no finding line — a tool or config error, not a lint verdict"},
                 *shell.tail(out)]
    return {"word": "FAIL", "out": out, "found": found}


def typecheck(job, packages):
    folders = sorted({os.path.dirname(path) for path in job["files"]})
    note = {}
    if folders:
        module = ""
        with open("pfm/go.mod", encoding="utf-8") as source:
            module = (re.search(r"^module\s+(\S+)", source.read(), re.M) or ["", ""])[1]
        named = len(folders)
        folders, error = packages.importers(module, folders)
        if len(folders) > named:
            note = {"note": "importers vetted; their tests run only under --full"}
        if error:
            what = "go list (the importers of the named packages) failed — no package was vetted"
            return {"word": "FAIL", "out": f"{what}:\n{error}", "found": [{"at": "", "what": what}, *shell.tail(error)]}
    names = ["." + folder[len("pfm"):] for folder in folders] or ["./..."]
    runs = [shell.start(["go", "-C", "pfm", "vet", *tags, *names]) for tags in ([], ["-tags", "jail"])]
    done = [shell.finish(run) for run in runs]
    out = "".join(text for _, text, _ in done)
    if not any(code for code, _, _ in done):
        return {"word": "PASS", "out": out, **note}
    found = gotest.every_compile_error(folders)
    found += [row for row in gotest.compile_errors(out) if not any(row["at"] == other["at"] for other in found)]
    return {"word": "FAIL", "out": out, "found": found or shell.tail(out)}


def arch(job):
    code, out, _ = shell.run(["make", "-C", "pfm", "--no-print-directory", "arch"], {**os.environ, "CEIL_ROOM": str(ROOM)})
    room = {f"pfm/{path}": int(left) for path, left in re.findall(r"^ROOM (\S+) (-?\d+)$", out, re.M)}
    room = {"room": {path: left for path, left in room.items() if path in job["files"]}}
    if not code:
        return {"word": "PASS", "out": out, **room}
    found, sites, under = [], [], 0  # under: the site rows standing after the last red row
    for line in out.splitlines():
        row = re.match(r"CHECK (\S+)\s+(PASS|FAIL|ERROR)\s+(.*)", line)
        if row and row[2] != "PASS":
            named = re.search(r"[\w.-]+/[\w./-]+", row[3])
            found.append({"at": f"pfm/{named[0]}" if named else "", "what": f"{row[1]} {row[3].strip()}"})
            found += [{"at": f"pfm/{at}", "what": f"{row[1]}: {what}"} for at, what in sites]
            under, sites = len(sites), []
        elif line.startswith("FIX "):
            if found:
                found[-1 - under]["fix"] = line[len("FIX "):]
            sites = []
        elif row:
            sites = []
        elif re.match(r"\S+:\d+:? ", line):
            at, _, what = line.partition(" ")
            sites.append((at.rstrip(":"), what))
    return {"word": "FAIL", "out": out, "found": found or shell.tail(out), **room}


def leak(job):
    code, out, _ = shell.run(["bash", "scripts/leak-check.sh", "--files", *job["files"]])
    note = "structural-only" if "PRIVATE COVERAGE SKIPPED" in out else ""
    return {"word": "FAIL" if code else "PASS", "out": out, "note": note, **({"found": shell.places(out)} if code else {})}


def rumdl(job):
    return command(["rumdl", "check", "--output-format", "concise", *job["files"]], RUMDL_FIX)(job)


def clone(_job):
    code, out, _ = shell.run(["bash", "scripts/clone-check.sh"])
    pairs = re.findall(r"^\s*- (\S+) \[(\d+):.*\n\s*(\S+) \[(\d+):", out, re.M)
    found = [{"at": f"{path}:{line}", "what": f"the same code as {other}:{there}", "fix": "one door for both"}
             for path, line, other, there in pairs]
    return {"word": "FAIL", "out": out, "found": found or shell.places(out) or shell.tail(out)} if code else {"word": "PASS", "out": out}


CHECKS = {
    "lint-new": lint_new, "arch": arch, "leak": leak, "rumdl": rumdl, "clone": clone,
    "placeholders": catalogue("checks_templates_placeholders"),
    "scratch-paths": catalogue("checks_templates_scratch_paths"),
    "output-styles": catalogue("checks_templates_output_styles"),
    "descriptions": command(["bash", "scripts/description-check.sh"]),
    "codex-markers": command(["node", "scripts/check-codex-markers.mjs"]),
    "shtest-clock": command(["bash", "scripts/shtest-clock-check.sh"], "wait through scripts/shtest-wait.sh"),
}


def missing_tools(jobs):
    names = {job["label"] for job in jobs if job["kind"] == "check"}
    wanted = []
    if names & {"fmt", "typecheck", "lint-new", "arch"}:
        wanted += ["go", "make"] + (["golangci-lint"] if names & {"fmt", "lint-new"} else [])
    if "clone" in names:
        wanted += ["node", "python3", "jq", "git"]
    wanted += ["rumdl"] if "rumdl" in names else []
    missing = [tool for tool in wanted if not shutil.which(tool)]
    if "clone" in names and "python3" not in missing and shell.run(["python3", "-c", "import yaml"])[0]:
        missing.append("PyYAML")
    # A resolver that breaks any other way is the clone check's own red.
    if "clone" in names and "CLONES ERROR TOOLCHAIN-MISSING" in shell.run(["bash", "scripts/clone-check.sh", "--resolve"])[1]:
        missing.append("jscpd")
    return missing


# ── the formatters ──
def filtered(argv, data, cwd):
    done = subprocess.run(argv, input=data, cwd=os.path.join(shell.ROOT, cwd), capture_output=True, check=False)
    return done.returncode, done.stdout, done.stderr.decode(errors="replace")


def settle(argv, data, cwd):
    """A formatter's fixed point within three passes, or (None, why)."""
    for _ in range(3):
        code, out, err = filtered(argv, data, cwd)
        if code or (data and not out) or "formatting file" in err:
            return None, err.strip() or f"{argv[0]} exited {code}"
        if out == data:
            return data, ""
        data = out
    return None, "no fixed point in 3 passes: a formatter fight"


def each(files, argv, cwd):
    def one(path):
        with open(path, "rb") as source:
            was = source.read()
        return (path, was, *settle(argv(path), was, cwd))

    with ThreadPoolExecutor(shell.slots()) as pool:
        done = list(pool.map(one, files))
    return {path: (was, now, why) for path, was, now, why in done if now is None or now != was}


def formatted(jobs):
    """Format the named files: {path: {"was": digest, "now": base64}}, the fmt job's event and what could not be."""
    rows, events = {}, []
    for job in jobs:
        if job["label"] == "fmt":
            fresh, found, out = go_files(job["files"])
        elif job["label"] == "rumdl":
            fresh = each(job["files"], lambda path: ["rumdl", "fmt", "--silent", "--stdin", "--stdin-filename", path], ".")
            found, out = [], ""
        else:
            continue
        for path, (was, now, why) in fresh.items():
            if now is None:
                found.append({"at": path, "what": f"not formatted: {why}"})
                continue
            rows[path] = {"was": hashlib.sha256(was).hexdigest(), "now": base64.b64encode(now).decode()}
        if job["label"] == "fmt" or found:
            events.append((job, {"word": "FAIL" if found else "PASS", "out": out, "found": found}))
    return rows, events


def go_files(files):
    code, out, _ = shell.run(["bash", "-c", 'cd pfm && exec golangci-lint fmt --diff "$@"', "_",
                              *(path[len("pfm/"):] for path in files)])
    if code and "diff " not in out:
        return {}, [{"at": "", "what": f"golangci-lint fmt exited {code}: {shell.tail(out)[0]['what']}"}], out
    if not out.strip():
        return {}, [], out
    return each(files, lambda _: ["golangci-lint", "fmt", "--stdin"], "pfm"), [], out


def lay_over(rows, scratch):
    """Bind each formatted file over the checkout, in this run's own mount namespace: what every job reads."""
    for number, (path, row) in enumerate(rows.items()):
        fresh = os.path.join(scratch, f"formatted-{number}")
        shutil.copy(path, fresh)
        with open(fresh, "wb") as out:
            out.write(base64.b64decode(row["now"]))
        code, out, _ = shell.run(["mount", "--bind", fresh, os.path.join(shell.ROOT, path)])
        if code:
            return f"{path}: {out.strip()}"
    return ""
