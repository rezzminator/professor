"""red-proof BREAKS.json: does the test command go red for each break of a list?

BREAKS.json: {"cwd": "pfm", "test": ["go", "test", ...], "breaks": [{"name", "file", "old", "new"}]}
`cwd` and each `file` count from the root of the checkout, where this runs. It reads go test, node --test and vitest.

One line per break: KILLED {name} by {tests} | SURVIVED {name} | NO BUILD {name} | NOT APPLIED {name}: {why}
Exit 0 every break it could tell of was killed (UNREAD names the others); 1 some break not; 2 wrong use; 3 no answer, the last error line says why.

All of it happens in a copy. The copy's path is the same from run to run, for Go's build cache is keyed by it."""
import ctypes
import fcntl
import json
import os
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import time

BUDGET = 540  # seconds for all runs, below the `seconds` of the contract: a killed tool would leave its copy behind
NODE_FILE = re.compile(r"\.[cm]?[jt]sx?$")


class WrongUse(Exception):
    pass


class NoAnswer(Exception):
    pass


# The list

def inside(path):
    return isinstance(path, str) and path and not os.path.isabs(path) and ".." not in path.split("/")


def breaks_read(path, root):
    try:
        with open(path, encoding="utf-8") as handle:
            plan = json.load(handle)
    except FileNotFoundError:
        raise WrongUse(f"there is no {path}") from None
    except ValueError as error:
        raise WrongUse(f"{path} is no JSON: {error}") from None
    if not isinstance(plan, dict):
        raise WrongUse(f"{path} is no JSON object")
    test, breaks = plan.get("test"), plan.get("breaks")
    if not (isinstance(test, list) and test and all(isinstance(one, str) for one in test) and test[0]):
        raise WrongUse('"test" is no list of texts, the command first')
    if any(root in one for one in test):
        raise WrongUse('"test" names the checkout by its absolute path, so it would not test the copy')
    if not inside(plan.setdefault("cwd", ".")) or not os.path.isdir(plan["cwd"]):
        raise WrongUse('"cwd" is no folder of the checkout')
    if not (isinstance(breaks, list) and breaks):
        raise WrongUse('"breaks" is no list, or an empty one')
    for at, one in enumerate(breaks, 1):
        if not (isinstance(one, dict) and all(isinstance(one.get(key), str) for key in ("name", "file", "old", "new"))):
            raise WrongUse(f'break {at} lacks one of the texts "name", "file", "old", "new"')
        if not one["name"].strip() or not one["name"].isprintable():
            raise WrongUse(f"the name of break {at} is no line of text")
        if not inside(one["file"]):
            raise WrongUse(f"the file of break {at} is no path inside the checkout")
        if not one["old"] or one["old"] == one["new"]:
            raise WrongUse(f"break {at} changes nothing")
    if len({one["name"] for one in breaks}) < len(breaks):
        raise WrongUse("two breaks have one name")
    return plan


# The copy

def files_listed(folder):
    """Every file git tracks or would track under the folder, its submodules' too; paths from the folder."""
    done = subprocess.run(["git", "-c", "core.fsmonitor=false", "ls-files", "-z", "--cached", "--others", "--exclude-standard"],
                          cwd=folder, capture_output=True)
    if done.returncode:
        raise NoAnswer(f"git cannot list the files of {folder}: {os.fsdecode(done.stderr).strip()}")
    for path in sorted(set(os.fsdecode(done.stdout).split("\0")) - {""}):
        full = os.path.join(folder, path)
        if os.path.isdir(full) and not os.path.islink(full):
            if os.path.lexists(os.path.join(full, ".git")):
                yield from (os.path.join(path, one) for one in files_listed(full))
        elif os.path.lexists(full):  # one deleted but still in the index is not in the checkout
            yield path


def tree_copy(root, tree, cwd):
    for path in files_listed(root):
        os.makedirs(os.path.dirname(os.path.join(tree, path)), exist_ok=True)
        shutil.copy2(os.path.join(root, path), os.path.join(tree, path), follow_symlinks=False)
    os.makedirs(os.path.join(tree, cwd), exist_ok=True)
    # Git ignores the installed packages, and node looks for them in the test's folder and each one above it.
    # Copied, never linked: a break or a runner writing one in place must not reach the checkout. Caches stay behind.
    folder = os.path.normpath(cwd)
    while True:
        packages = os.path.join(folder, "node_modules")
        if os.path.isdir(packages) and not os.path.lexists(os.path.join(tree, packages)):
            shutil.copytree(os.path.realpath(packages), os.path.join(tree, packages), symlinks=True,
                            ignore=shutil.ignore_patterns(".vite*", ".cache"))
        if folder in (".", ""):
            return
        folder = os.path.dirname(folder) or "."


def slot_take():
    """(an open lock, the folder it guards): the first one no other run holds; what a killed run left there goes."""
    home = os.path.join(os.path.realpath(tempfile.gettempdir()), f"red-proof-{os.getuid()}")
    os.makedirs(home, mode=0o700, exist_ok=True)
    if os.path.islink(home) or os.stat(home).st_uid != os.getuid():
        raise NoAnswer(f"{home} is not this user's own folder")
    for at in range(100):
        lock = open(os.path.join(home, f"{at}.lock"), "w")
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            lock.close()
            continue
        tree = os.path.join(home, str(at))
        if os.path.lexists(tree):
            shutil.rmtree(tree)
        os.mkdir(tree)
        return lock, tree
    raise NoAnswer(f"100 runs hold every copy in {home}")


# The test command

def strays_end():
    """Kill what left the test's session: on Linux it falls to this process, its reaper."""
    while True:
        mine = []
        for name in filter(str.isdigit, os.listdir("/proc")):
            try:
                with open(f"/proc/{name}/stat", "rb") as handle:
                    parent = int(handle.read().rsplit(b")", 1)[1].split()[1])
            except (FileNotFoundError, ProcessLookupError):
                continue  # it ended meanwhile
            if parent == os.getpid():
                mine.append(int(name))
        if not mine:
            return
        for one in mine:
            os.kill(one, signal.SIGKILL)
            os.waitpid(one, 0)


def run(test, folder, seconds, lock):
    """(exit, output) of the command; exit None when it still ran at the limit.
    Nothing it started stays; without Linux, only what stayed in its session is reached."""
    env = {**os.environ, "PWD": folder, "NO_COLOR": "1"}
    env.pop("FORCE_COLOR", None)
    with tempfile.TemporaryFile() as out:
        try:
            child = subprocess.Popen(test, cwd=folder, env=env, stdin=subprocess.DEVNULL, stdout=out, stderr=out, start_new_session=True,
                                     pass_fds=[lock.fileno()])  # a killed run's test keeps its copy locked
        except OSError as error:
            raise NoAnswer(f"the test command does not start: {error}") from None
        try:
            code = child.wait(max(seconds, 0))
        except subprocess.TimeoutExpired:
            code = None
        finally:
            try:
                os.killpg(child.pid, signal.SIGKILL)
            except OSError:
                pass  # nothing of it is left
            child.wait()
            if sys.platform == "linux":
                strays_end()
        out.seek(0)
        return code, out.read().decode("utf-8", "replace")


def failed_go(text):
    """(did it not build, [what failed]); only lines at the margin are the runner's own, a subtest's are indented."""
    names = re.findall(r"^--- FAIL: (\S+) \(", text, re.M)
    if "panic: test timed out after " in text:
        names += [one.split("/")[0] for one in re.findall(r"^\t+(\S+) \([\dhms.]+\)$", text.split("running tests:")[-1], re.M)]
    names = names or [f"{package}, which ended with no test named" for package in re.findall(r"^FAIL\t(\S+)\t[\d.]+s$", text, re.M)]
    return re.search(r"^FAIL\s+\S+ \[(build|setup) failed\]$", text, re.M), names


def failed_node(text):
    text = text.split("✖ failing tests:")[0]
    names = re.findall(r"^✖ (.+) \([\d.]+ms\)$", text, re.M)
    names += [one for one in re.findall(r"^not ok \d+ - (.+)$", text, re.M) if "# TODO" not in one]
    unloaded = re.search(r"^(# )?(SyntaxError\b|Error \[ERR_MODULE_NOT_FOUND\]|Error: Cannot find module)", text, re.M)
    return unloaded and any(map(NODE_FILE.search, names)), names


def failed_vitest(text):
    """A file that did not load is ` FAIL  {file} [ {file} ]`, its error on the next line."""
    names = [re.sub(r" \[ .* \]$", "", one) for one in re.findall(r"^ FAIL  (.+)$", text, re.M)]
    return re.search(r"^ FAIL  .+ \[ .+ \]\n(SyntaxError|Error: (Transform failed|Cannot find|Failed to (resolve|parse|load)))", text, re.M), names


def is_a_test_run(text):
    """Whether some test passed: go says `ok` of a package without one too."""
    return any("[no tests to run]" not in line for line in re.findall(r"^ok\s+\S+\s.*$", text, re.M)) or re.search(
        r"^(ℹ|#) pass [1-9]|^ +Tests  .*\b[1-9]\d* passed", text, re.M)


def verdict(code, text):
    """("green" | "red" | "no build", the failed tests), or (None, why it cannot be told)."""
    if code is None:
        return None, "it still ran at its limit"
    if code == 0:
        return ("green", []) if is_a_test_run(text) else (None, "it ended with exit 0, and no test is seen to have run")
    answers = [one(text) for one in (failed_go, failed_node, failed_vitest)]
    if any(unbuilt for unbuilt, _ in answers):
        return "no build", []
    names = list(dict.fromkeys(name for _, found in answers for name in found))
    if names:
        return "red", names
    last = " ".join((text.strip().split("\n")[-1]).split())[:200]
    return None, f"it ended with exit {code} and named no failed test, its last line: {last or 'none'}"


# The breaks

def broken(tree, one):
    """(the file in the copy, its bytes, its broken bytes), or (None, why the break does not apply, None)."""
    path = os.path.join(tree, one["file"])
    if not os.path.isfile(path):
        if os.path.isfile(one["file"]):
            raise NoAnswer(f"git ignores {one['file']}, so the copy lacks it")
        return None, f"there is no file {one['file']}", None
    if not os.path.realpath(path).startswith(tree + "/"):
        raise NoAnswer(f"{one['file']} is a link out of the checkout")
    with open(path, "rb") as handle:
        whole = handle.read()
    old, new = one["old"].encode(), one["new"].encode()
    if whole.count(old) != 1:
        return None, f"its text stands {whole.count(old)} times in {one['file']}", None
    return path, whole, whole.replace(old, new)


def write(path, content):
    with open(path, "wb") as handle:
        handle.write(content)


def answer(plan, root, tree, lock):
    """([a line per break], [what could not be told], is every break killed)."""
    began = time.monotonic()
    tree_copy(root, tree, plan["cwd"])
    folder = os.path.normpath(os.path.join(tree, plan["cwd"]))

    def left():
        return BUDGET - (time.monotonic() - began)

    started = time.monotonic()
    state, why = verdict(*run(plan["test"], folder, left(), lock))
    if state != "green":
        raise NoAnswer(f"the test command is not green before any break: {why if state is None else ' '.join([state, *why])}")
    limit = 180 + 3 * (time.monotonic() - started)  # a broken loop may never end; a loaded host is slow

    lines, unread, is_killed = [], [], True
    for one in plan["breaks"]:
        path, whole, spoiled = broken(tree, one)
        if path is None:
            lines.append(f"NOT APPLIED {one['name']}: {whole}")
            is_killed = False
            continue
        if left() <= 0:
            unread.append(f"{one['name']}: not run, the {BUDGET}s for all runs were over")
            continue
        write(path, spoiled)
        code, text = run(plan["test"], folder, min(limit, left()), lock)
        if "panic: test timed out after " in text:  # a loaded host times out too: only a second time is the break's
            code, text = run(plan["test"], folder, min(limit, left()), lock)
        state, found = verdict(code, text)
        write(path, whole)
        if state is None:
            unread.append(f"{one['name']}: {found}")
            continue
        lines.append({"red": f"KILLED {one['name']} by {', '.join(found)}", "green": f"SURVIVED {one['name']}",
                      "no build": f"NO BUILD {one['name']}"}[state])
        is_killed = is_killed and state == "red"
    return lines, unread, is_killed


def main(args):
    root = os.path.realpath(os.getcwd())
    if len(args) != 1:
        raise WrongUse("it takes one argument, BREAKS.json")
    plan = breaks_read(args[0], root)
    if sys.platform == "linux" and ctypes.CDLL(None, use_errno=True).prctl(36, 1, 0, 0, 0):  # PR_SET_CHILD_SUBREAPER
        raise NoAnswer(f"cannot become the reaper of the test's processes: {os.strerror(ctypes.get_errno())}")
    lock, tree = slot_take()
    try:
        lines, unread, is_killed = answer(plan, root, tree, lock)
    finally:
        shutil.rmtree(tree)
        lock.close()
    print("\n".join([*lines, f"COVERED {len(lines)} breaks", f"UNREAD {len(unread)}: {'; '.join(unread)}" if unread else "UNREAD none"]))
    return 0 if is_killed else 1


if __name__ == "__main__":
    try:
        sys.exit(main(sys.argv[1:]))
    except WrongUse as error:
        print(f"red-proof BREAKS.json: {error}", file=sys.stderr)
        sys.exit(2)
    except Exception as error:  # python's own exit 1 would read as an answer
        print(f"{'' if isinstance(error, NoAnswer) else type(error).__name__ + ': '}{error}", file=sys.stderr)
        sys.exit(3)
