"""One check command for this checkout: what changed, formatted, tested, checked and proven, one screen.

  check.py [--hold N]                          every file that differs from where the branch left develop
  check.py [--hold N] <path>[::<selector>]...  the paths named, as .claude/scripts/unit-path.sh resolves them
  check.py --prove-red ...                     either, and where the old code does not compile with a changed Go
                                               test, each changed statement broken on its own instead
  check.py [--hold N] --full                   the full gate, to its end unless --hold is given
  check.py --here ...                          any of these on this machine, however loaded it is
  check.py supervise <folder>                  the detached half, started by run.py

change.py  what changed, and digests of the checkout   plan.py    which tests, checks and proofs that brings
embeds.py  what pfm packages go:embed, and who imports them
keep.py    verdicts that still stand                   run.py     hold, join, start and stop
supervise.py  the detached half                          gate.py    the full gate, followed: which steps run,
              stop, stand; tree.py what a step stands on, blind.py what it cannot see, proof.py its Go packages
machine.py this machine or GitHub's runners: no path named and this one overloaded, the tests go there
answer.py  the one screen                              fence.py   the fence half: jobs side by side, with
gotest.py  go test and the proof, breaks.py the proof by broken statements, base.py the reds on the base,
checks.py  the static checks, shell.py processes and places, reds.py a gate's red tests,
testlog.sh, catalogue.sh, plugin.sh what they start.

Exit 0 green or nothing changed, 1 red, 2 usage or what changed could not be told, 3 still running after
the hold (110 s): the same command joins it. Python 3.9 on the host."""

from __future__ import annotations

import os
import re
import subprocess
import sys
import time

import change
import plan
import run
import shell
import supervise
from answer import Answer
from machine import away, pick

USAGE = "usage: test.sh [--hold N] [--here] [--prove-red] [<path>[::<selector>]...] | test.sh [--hold N] [--here] --full"
HOLD_S = 110
RESOLVE = r'''
ROOT=$1; USAGE=$2; shift 2
usage() { echo "$USAGE" >&2; exit 2; }
source "$ROOT/.claude/scripts/unit-path.sh" || exit 2
unit_paths test any "$@"
printf '%s\0' "${UNIT_PATHS[@]+"${UNIT_PATHS[@]}"}" / "${UNIT_DROPPED[@]+"${UNIT_DROPPED[@]}"}"
'''


def refuse(*lines):
    print("\n".join([*lines, USAGE]), file=sys.stderr)
    sys.exit(2)


def arguments(words):
    """(hold seconds or None, full, prove, here, paths)"""
    hold, full, prove, here, paths = None, False, False, False, []
    while words:
        word = words.pop(0)
        if word == "--hold":
            if not words or not re.fullmatch(r"[1-9]\d*", words[0]):
                refuse("--hold takes a whole number of seconds")
            hold = int(words.pop(0))
        elif word == "--full":
            full = True
        elif word == "--prove-red":
            prove = True
        elif word == "--here":
            here = True
        elif not word or word.startswith("-") or re.search(r"[*?\[]", word.partition("::")[0]) or \
                ("::" in word and not word.partition("::")[2]):
            refuse()
        else:
            paths.append(word)
    if full and (paths or prove):
        refuse()
    return hold if hold or full else HOLD_S, full, prove, here, paths


def resolved(paths):
    """(files with their selectors, deleted) of the named paths."""
    done = subprocess.run(["bash", "-uc", RESOLVE, "test.sh", shell.ROOT, USAGE, *paths], stdout=subprocess.PIPE, check=False)
    if done.returncode:
        sys.exit(2)
    names = os.fsdecode(done.stdout).split("\0")[:-1]
    middle = names.index("/")
    return [name for name in names[:middle] if name], [name for name in names[middle + 1:] if name]


def plugins(what, made):
    """One job for each plugin with a changed file: its own Makefile's check, else its test target."""
    changed = dict(what.plugins)
    for path in made.files + made.deleted:
        folder = "/".join(path.split("/")[:2])
        if path.startswith("plugins/") and os.path.isfile(os.path.join(shell.ROOT, folder, "Makefile")):
            changed.setdefault(folder, []).append(path)
            made.uncovered = [name for name in made.uncovered if name != path]
    for folder in changed:
        targets = re.findall(r"^(check|test):", made.text(f"{folder}/Makefile"), re.M)
        if targets:
            target = "check" if "check" in targets else "test"
            made.jobs.append({"id": len(made.jobs), "kind": "plugin", "label": f"{folder} (make {target})",
                              "folder": folder, "target": target})
        else:
            made.uncovered += [f"{folder} (no Makefile check or test target)"]


def main(words):
    began = time.monotonic()
    if words[:1] == ["supervise"]:
        return supervise.supervise(words[1])
    hold, full, prove, here, paths = arguments(list(words))
    files, deleted = resolved(paths) if paths else ([], [])
    try:
        what = change.Change(shell.ROOT)
    except change.CouldNotTell as error:
        if not paths and not full:
            print(f"COULD NOT TELL what changed, so nothing ran: {error}")
            return 2
        what = None
    if full:
        about, name = "the full gate", "full"
    elif paths:
        about, name = plan_count(len(files) + len(deleted), "named"), change.sha(*files, "/", *deleted)[:12]
    else:
        files, deleted = what.files, what.deleted
        everything = len(files) + len(deleted) + sum(map(len, what.plugins.values()))
        about, name = f"{plan_count(everything, 'changed')} against {what.ref} ({what.base[:12]})", "change"
        if not everything and not what.unknown:
            print(f"NOTHING CHANGED against {what.ref} ({what.base[:12]}): no test and no check ran")
            return 0
    name += ("-prove-red" if prove else "") + ("-here" if here else "")  # never joins a run on GitHub
    scratch = run.project_scratch(shell.ROOT)
    state = run.state_folder(scratch, shell.ROOT)
    os.makedirs(state, exist_ok=True)
    asked = [] if full or not paths else files

    def planned():
        github, why = (False, "") if here or paths or prove else pick()
        row = {"files": asked, "about": about, "uncovered": [], "notes": [], "base": what.base if what else "",
               "full": full, "follows": full and not github, "why": why,
               "log": os.path.join(scratch, f"{time.strftime('%Y%m%dT%H%M%SZ', time.gmtime())}-{os.getpid()}.log")}
        if full:
            jobs, notes = [{"id": 0, "kind": "gate", "label": "full gate"}], []
            if what:  # the static checks of the branch's files that no gate step runs
                made = plan.Plan(shell.ROOT, what.files, what.deleted, what)
                beside = [job for job in made.jobs if job["kind"] == "check" and job["label"] in plan.BESIDE_GATE]
                jobs += [{**job, "id": number} for number, job in enumerate(beside, 1)]
            else:
                notes = [f"{', '.join(plan.BESIDE_GATE)} not run: no develop to tell the changed files from"]
            if github:
                jobs, _ = away(shell.ROOT, jobs[1:], full)
            return {**row, "jobs": jobs, "notes": notes}
        made = plan.Plan(shell.ROOT, files, deleted, what, prove)
        if not paths:
            plugins(what, made)
            made.uncovered += what.unknown
        sent = away(shell.ROOT, made.jobs, full) if github else None
        jobs, less = sent or (made.jobs, [])
        return {**row, "jobs": jobs, "uncovered": made.uncovered, "notes": [*made.notes, *less],
                "why": "" if github and not sent else why}

    def digest():
        return change.identity(shell.ROOT) if full else run.asked_digest(shell.ROOT, asked)

    try:
        check = run.Run(state, name)
        events, end, note = run.attend(check, digest, planned, hold, began)
    except plan.Usage as error:
        refuse(f"test.sh: {error}")
    except change.CouldNotTell as error:
        print(f"COULD NOT TELL the state of the checkout, so nothing ran: {error}")
        return 2
    screen, whole = Answer(check.read(), events, end, note, time.monotonic() - began).lines(check.path("answer.txt"))
    with open(check.path("answer.txt"), "w", encoding="utf-8") as out:
        out.write("\n".join(whole) + "\n")
    print("\n".join(screen))
    if end is None:
        return 3
    if full:  # the gate's own exit code, as a release reads it
        return max((abs(event["code"]) for event in events if "code" in event), default=1) if end["end"] != "PASS" else 0
    return 0 if end["end"] == "PASS" else 1


def plan_count(number, word):
    return f"{number} {word} file{'' if number == 1 else 's'}"


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
