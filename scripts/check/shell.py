"""Processes in the fence: start, finish, their output, and the places a non-Go tool's output names."""

from __future__ import annotations

import os
import re
import subprocess
import sys

ROOT = os.path.realpath(os.path.join(os.path.dirname(__file__), "..", ".."))
PLACE = re.compile(r"^\s*(?:(?:FAIL|LEAK|ERROR|UNFIXED)\s+)?([\w.@+-][\w./@+-]*\.\w+):(\d+)(?::\d+)?:?\s+(.*)")
FRAME = re.compile(r'^\s*File "([^"]+)", line (\d+)')


def start(argv, env=None):
    return subprocess.Popen(argv, cwd=ROOT, env=env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                            stderr=subprocess.STDOUT, text=True, encoding="utf-8", errors="replace")


def finish(process):
    out, _ = process.communicate()
    return process.returncode, out, ""


def run(argv, env=None, split=False):
    """(exit code, output, stderr): one stream unless `split`; a tool that is not there is exit 127."""
    try:
        if not split:
            return finish(start(argv, env))
        done = subprocess.run(argv, cwd=ROOT, env=env, stdin=subprocess.DEVNULL, capture_output=True, text=True, check=False)
        return done.returncode, done.stdout, done.stderr
    except FileNotFoundError as error:
        return 127, f"{error}\n", ""


def git(*args):
    """Git over the mounted checkout: the fence hands its Git directory in the environment."""
    command = ["git", "-c", "safe.directory=*"]
    if os.environ.get("PFM_DEV_REPO_GIT_DIR"):
        command += [f"--git-dir={os.environ['PFM_DEV_REPO_GIT_DIR']}", f"--work-tree={ROOT}"]
    done = subprocess.run([*command, *args], cwd=ROOT, capture_output=True, check=False)
    return done.returncode, done.stdout, done.stderr.decode(errors="replace")


def slots():
    """How many jobs run at once: the fence's CPUs, a Go job keeping two or three busy."""
    cpus = int(float(os.environ.get("PFM_FENCE_CPUS") or 0)) or os.cpu_count() or 4
    return max(3, cpus * 2 // 5)


def note(text):
    print(f"check: {text}", file=sys.stderr, flush=True)


def tail(text, at="", lines=4):
    """The last words of an output that names no place."""
    last = [line.strip() for line in text.splitlines() if line.strip()][-lines:]
    return [{"at": at, "what": " | ".join(last) or "failed and printed nothing"}]


def errors(lines, most=4):
    """The lines of a run that ended without a verdict which say why: those naming an error, else its last."""
    said = [line.strip() for line in lines if line.strip()]
    named = [line for line in said if re.search(r"error|FAIL|line \d+:|cannot|not found|No such|refused|invalid", line)]
    return (named or said)[-most:]


def places(text, at="", under=""):
    """What a red tool said: its `{file}:{line}` lines, else its FAIL lines, else its last words."""
    found, lines = [], text.splitlines()
    for number, line in enumerate(lines):
        match = PLACE.match(line)
        if match and os.path.exists(os.path.join(ROOT, under, match[1])):
            found.append({"at": f"{os.path.join(under, match[1])}:{match[2]}", "what": match[3]})
        elif re.match(r"\s*(FAIL|not ok|ERROR)\b", line) and not re.search(r"# TODO|# SKIP", line):
            more, here = [], at
            for after in lines[number + 1:number + 40]:
                frame = FRAME.match(after)
                if frame:
                    here = f"{os.path.relpath(frame[1], ROOT) if frame[1].startswith('/') else frame[1]}:{frame[2]}"
                elif re.match(r"\s*(location|error|expected|actual|message):|\w*(Error|Exception)\b|      \S", after):
                    more.append(after.strip())
                elif re.match(r"\s*(FAIL|PASS|ok|not ok|ERROR)\b", after):
                    break
            found.append({"at": here, "what": " | ".join([line.strip(), *more[:5]])})
    return found or tail(text, at)
