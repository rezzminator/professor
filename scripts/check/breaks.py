"""--prove-red, where the base's code does not compile with a changed test: each statement of the changed lines
is broken on its own in a copy (breaks/main.go) and the changed tests say whether they notice. A break that
does not compile, or that no test's binary holds, is counted as not tried, never as noticed.
BROKEN STATE: a breaker that cannot run is a `not done` line with its words, never a silent pass."""

from __future__ import annotations

import json
import os
import subprocess
from concurrent.futures import ThreadPoolExecutor

import gotest
import shell

MOST = 80


def listed(files, scratch):
    """Every statement of the changed lines, each with its broken copy."""
    tool, out = os.path.join(scratch, "breaks"), os.path.join(scratch, "broken")
    os.makedirs(out)
    code, said, _ = shell.run(["go", "-C", "pfm", "build", "-o", tool, os.path.join(shell.ROOT, "scripts/check/breaks/main.go")])
    if code:
        raise OSError(f"scripts/check/breaks does not build: {shell.tail(said)[0]['what']}")
    asked = json.dumps([{"path": os.path.join(shell.ROOT, row["path"]), "lines": row["lines"]} for row in files])
    done = subprocess.run([tool, out], input=asked, capture_output=True, text=True, check=False)
    if done.returncode:
        raise OSError(done.stderr.strip())
    return [json.loads(line) for line in done.stdout.splitlines()]


def ask(row, tests, scratch, number):
    """Which of the tests go red with this one statement broken: (names, why it was not tried)."""
    path = os.path.join(scratch, f"broken-{number}.json")
    with open(path, "w", encoding="utf-8") as out:
        json.dump({"Replace": {row["path"]: row["file"]}}, out)
    env = {**os.environ, "GOFLAGS": f"{os.environ.get('GOFLAGS', '')} -overlay={path}".strip()}
    red, ran, why = [], False, "it does not compile"
    for test in tests:
        tags = ["-tags", test["tags"]] if test["tags"] else []
        code, out, _ = shell.run(["go", "-C", "pfm", "test", "-v", "-count=1", "-timeout", "1m", *tags,
                                  "." + test["folder"][len("pfm"):] + "/", "-run", f"^({'|'.join(test['funcs'])})$"], env)
        said = gotest.Output(out, test["folder"])
        if gotest.NOT_BUILT.search(out) or said.broken:
            continue
        names = [name for name in test["funcs"] if said.verdicts.get(name) == "FAIL" or name == said.crashed]
        if code and not names:
            why = f"the tests gave no verdict: {shell.tail(out)[0]['what']}"
            continue
        ran, red = True, red + names
    return red, "" if ran else why


def prove(job, unproven, packages, scratch):
    if not unproven:
        return {"word": "DONE", "out": "", "note": "", "breaks": []}
    try:
        rows = listed(job["files"], scratch)
    except (OSError, ValueError) as error:
        return {"word": "NOT-DONE", "out": str(error), "note": f"--prove-red not done: {error}", "breaks": []}
    compiled = [packages.compiled(test["package"]) for test in unproven]

    def one(numbered):
        number, row = numbered
        at = f"{os.path.relpath(row['path'], shell.ROOT)}:{row['line']}"
        if "file" not in row:
            return {"at": at, "what": row["what"], "red": [], "not": "no break is known for it"}
        if number >= MOST:
            return {"at": at, "what": row["what"], "red": [], "not": f"past the first {MOST} statements"}
        asked = [test for test, files in zip(unproven, compiled) if files is None or os.path.relpath(row["path"], shell.ROOT) in files]
        if not asked:
            return {"at": at, "what": row["what"], "red": [], "not": "no changed test's binary holds it"}
        red, why = ask(row, asked, scratch, number)
        return {"at": at, "what": row["what"], "red": red, "not": why}

    with ThreadPoolExecutor(shell.slots()) as pool:
        ends = list(pool.map(one, enumerate(rows)))
    out = "\n".join(f"{end['at']} {end['what']}: {', '.join(end['red']) or end['not'] or 'no test noticed'}" for end in ends)
    return {"word": "DONE", "out": out, "note": "" if ends else "--prove-red found no changed statement", "breaks": ends}
