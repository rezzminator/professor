#!/usr/bin/env python3
# flights guard 2
"""This project's own tools: `run NAME ARGS...`; `run` alone lists them. A tool answers only while its files are the proven ones and its
cases come out right with the commands and files it rests on now.
Exit 0 answered; 1 answered, and the answer is a red; 2 wrong use; 3 REFUSED, do it by hand; 4 in part, see UNREAD.
Written by `project_tools place` of the flights plugin: an edit here is lost."""
import contextlib, glob, hashlib, json, os, re, shutil, signal, subprocess, sys, tempfile, time  # noqa: E401
MOST_BYTES, MOST_SAID = 1_000_000, 4000  # what a tool may print; what a refusal shows of it
COVERED, UNREAD = re.compile(r"COVERED [0-9]+ [^\s,][^,]*(?:, [0-9]+ [^\s,][^,]*)*"), re.compile(r"UNREAD (?:none|[1-9][0-9]*: \S.*)")
FLAGS = ("core.fsmonitor=false", "core.sparseCheckout=false", "core.hooksPath=/dev/null", "commit.gpgSign=false")
class Refused(Exception):
    """No answer; the message says why."""
class Unlooked(Refused):
    """The guard itself could not look: nothing is said about the tool."""
class Wrong(Exception):
    """A case that is not right: (the kind of fault, what was expected and what came)."""
class Answer:
    def __init__(self, code, out=b"", err="", why=""):
        self.exit, self.out, self.err, self.why, self.lines = code, out, err, why, out.decode("utf-8", "replace").rstrip("\n").split("\n")
def short(text, most=300):
    text = " ".join(str(text).split())
    return text if len(text) <= most else text[:most] + "..."
def read(path, what, is_json=False):
    try:
        with open(path, "rb") as handle: raw = handle.read()
        if is_json and not isinstance(raw := json.loads(raw), dict): raise ValueError("it is no JSON object")
        return raw
    except (OSError, ValueError, RecursionError) as error:
        raise Refused(f"{what} cannot be read: {getattr(error, 'strerror', None) or error}") from None
def matching(root, pattern): return sorted(filter(os.path.isfile, glob.glob(os.path.join(glob.escape(root), pattern), recursive=True)))
def main_checkout(root):
    """The plugin's project_home.main_checkout, kept here too: this file works where no plugin is."""
    try:
        place = os.path.join(root, re.match(r"gitdir: (.*)", os.fsdecode(read(os.path.join(root, ".git"), "")))[1].strip())
        main = common = os.path.realpath(os.path.join(place, os.fsdecode(read(os.path.join(place, "commondir"), "")).strip()))
        if os.path.basename(common) != ".git":  # a submodule's repository names its checkout itself
            named = re.search(r"^\s*worktree = (.+)$", os.fsdecode(read(os.path.join(common, "config"), "")), re.M)[1].strip()
            main = os.path.join(os.path.realpath(os.path.join(common, named)), ".git")
        return os.path.dirname(main) if os.path.isdir(os.path.dirname(main)) else root
    except (Refused, TypeError): return root
def outer(root, hidden=()):
    """The caller's environment for a command in `root`: nothing in it points git elsewhere or names a hidden folder."""
    names = re.compile("|".join(re.escape(one) + r"(?![\w.-])" for one in hidden) or r"(?!)")
    return {**{key: os.pathsep.join(one for one in value.split(os.pathsep) if not names.search(one) and not names.match(os.path.realpath(one)))
               for key, value in os.environ.items() if not key.startswith("GIT_") and key != "OLDPWD"}, "PWD": root}
def git(root, *args, env=None, feed=b"", missing=None):
    """What git prints; Unlooked when it cannot say, `missing` when its exit 1 says that a thing is not there."""
    try:
        done = subprocess.run(["git", *(part for flag in FLAGS for part in ("-c", flag)), *args], cwd=root, input=feed, capture_output=True,
                              timeout=300, env={**outer(root), "LC_ALL": "C", "GIT_OPTIONAL_LOCKS": "0", **(env or {})})
    except (OSError, subprocess.TimeoutExpired) as error:
        raise Unlooked(f"its cases need git, which did not run: {error}") from None
    if done.returncode == 1 and missing: raise missing
    if done.returncode: raise Unlooked(f"git {args[0]} failed (exit {done.returncode}): {short(done.stderr.decode('utf-8', 'replace'))}")
    return done.stdout
def elsewhere(real):
    """A folder for throwaway trees that lies in none of the real checkouts."""
    return next(one for one in (tempfile.gettempdir(), "/tmp", "/var/tmp") if not any((os.path.realpath(one) + "/").startswith(at + "/") for at in real))
def commit_all(tree):
    """The tree as a repository of one commit, which nobody's git settings shape."""
    for args in (("init", "-q", "--template="), ("add", "-A", "-f"),
                 ("-c", "user.name=flights", "-c", "user.email=flights@localhost", "commit", "-qm", "case")):
        git(tree, *args, env={"GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1"})
def signalled(group, number):
    try: return os.killpg(group, number) is None
    except OSError: return False  # none left; macOS says EPERM for one that ended and was not collected
def start(argv, cwd, env, seconds):
    """How a tool ended: one that hangs, floods, dies or leaves a process behind has not answered, whatever it printed."""
    with tempfile.TemporaryFile() as out, tempfile.TemporaryFile() as err:
        try: child = subprocess.Popen(argv, cwd=cwd, env=env, stdin=subprocess.DEVNULL, stdout=out, stderr=err, start_new_session=True)
        except (OSError, ValueError) as error: return Answer(3, why=f"it could not start: {error}")
        why, end, over = "", time.monotonic() + seconds, None
        try:
            while not why:
                over = over or child.poll() is not None and time.monotonic()
                if max(os.fstat(one.fileno()).st_size for one in (out, err)) > MOST_BYTES: why = f"it printed more than {MOST_BYTES} bytes"
                elif over and not signalled(child.pid, 0): break
                elif over and time.monotonic() > over + 1: why = "it left a process of its own running"
                elif not over and time.monotonic() > end: why = f"it took longer than {seconds}s"
                time.sleep(0.01)
        finally:  # asked first: a tool with process groups of its own ends them itself
            with contextlib.suppress(subprocess.TimeoutExpired): signalled(child.pid, signal.SIGTERM) and child.wait(2)
            signalled(child.pid, signal.SIGKILL), child.wait()
        out.seek(0), err.seek(0)
        answer = Answer(child.returncode, out.read(MOST_BYTES), err.read(MOST_BYTES).decode("utf-8", "replace"))
    last, end = short(answer.err.strip().split("\n")[-1]) or "none", ["", *answer.lines][-2:]
    rows = ((why, why), (answer.exit < 0, f"it was killed by signal {-answer.exit}"),
            (answer.exit > 2, f"it ended with exit {answer.exit}, its last error line: {last}"), (answer.exit == 2, ""),
            (not COVERED.fullmatch(end[0]) or not UNREAD.fullmatch(end[1]),
             f"its last two lines do not say what it covered and what it left unread, its last error line: {last}"),
            (not any(map(int, re.findall(r"(?:^COVERED|,) ([0-9]+) ", end[0]))), f"it covered nothing: {short(end[0])}"))
    answer.why = next((said for is_so, said in rows if is_so), "")
    answer.exit = 3 if answer.why else 4 if answer.exit < 2 and end[1] != "UNREAD none" else answer.exit
    return answer
def inside(tree, path):
    if (os.path.realpath(os.path.dirname(os.path.join(tree, path))) + "/").startswith(tree + "/"): return os.path.join(tree, path)
    raise Wrong("case", f"{path} leaves its tree")
def spoil(kind, path):
    """Unreadable holds for root too: where a mode stops nobody, a link to itself does."""
    if not os.path.lexists(path) or kind != "remove" and os.path.isdir(path): raise Wrong("case", f"it holds no file {path} to spoil")
    if kind == "unreadable" and not os.path.islink(path):
        try: os.chmod(path, 0), open(path, "rb").close()
        except OSError: return
    shutil.rmtree(path) if os.path.isdir(path) and not os.path.islink(path) else os.unlink(path)
    if kind == "empty": open(path, "wb").close()
    if kind == "unreadable": os.symlink(os.path.basename(path), path)
def without(command, path, beside):
    """PATH with each folder that holds the command replaced by one of links to all else in it."""
    folders = path.split(os.pathsep)
    for at, folder in enumerate(folders):
        if not os.path.lexists(os.path.join(folder, command)): continue
        folders[at] = f"{beside}-{command}-{at}"
        os.mkdir(folders[at])
        for name in set(os.listdir(folder)) - {command}:
            os.symlink(os.path.join(os.path.abspath(folder), name), os.path.join(folders[at], name))
    return os.pathsep.join(folders)
def fault(case, answer):
    """(kind, what was expected and what came) of an answer that is not the case's; None when it is right."""
    lacks = [line for line in case.get("says", []) if line not in answer.lines]
    lacks += [case["out"]] if case.get("out", "\n".join(answer.lines)).rstrip("\n").split("\n") != answer.lines else []
    never = [text for text in case.get("never", []) if any(text in line for line in answer.lines)]
    rows = (("exit", answer.exit != case["exit"] and f"exit {case['exit']}"), ("answer", lacks and short(lacks[0])),
            ("never", never and f"no line with {short(never[0])}"))
    came = f"came exit {answer.exit}{f' ({answer.why})' if answer.why else ''}: {short(' | '.join(answer.lines))}"
    return next(((kind, f"expected {wanted}, {came}") for kind, wanted in rows if wanted), None)

class Project:
    """The flights folder of one checkout, and its tools."""
    def __init__(self, home):
        above = os.path.dirname(home)
        is_top = os.path.basename(above) != ".professor" or os.path.lexists(os.path.join(above, ".git"))
        self.home, self.root = home, above if is_top else os.path.dirname(above)
        self.main, self.inside, self.tools = main_checkout(self.root), os.path.relpath(home, self.root), os.path.join(home, "tools")
        self.state = os.path.join(self.main, self.inside, "state")
    def files_hash(self, name):
        """Over every file of the tool, its cases too, but its proof."""
        digest, folder = hashlib.sha256(), os.path.join(self.tools, name)
        for place, folders, files in os.walk(folder, onerror=lambda error: read(error.filename, "its folder")):
            folders[:] = sorted(one for one in folders if one != "__pycache__")
            for path in (os.path.join(place, one) for one in folders + sorted(files) if one != ".DS_Store"):
                part = os.path.relpath(path, folder)
                if os.path.islink(path): raise Refused(f"its {part} is a link: a tool holds its own files")
                if not os.path.isdir(path) and part != "proof.json":
                    digest.update(os.fsencode(part) + b"\0" + hashlib.sha256(read(path, f"its {part}")).digest())
        return digest.hexdigest()
    def proven(self, name):
        """(its contract, its files' hash) while its files are those `prove` judged, the contract among them."""
        tool, found = read(os.path.join(self.tools, name, "tool.json"), "its tool.json", True), self.files_hash(name)
        if read(os.path.join(self.tools, name, "proof.json"), "it is not proven: its proof.json", True).get("hash") != found:
            raise Refused("its files changed since it was proven")
        return tool, found
    def fingerprint(self, tool, found):
        """What its answers rest on here: its files, the commands it needs, the files it depends on."""
        parts = [found]
        for need in dict.fromkeys([*tool["needs"], *(one for one in tool["run"][:1] if "/" not in one)]):
            if not (path := shutil.which(need)): raise Refused(f"it needs {need}, which is not on PATH")
            parts.append((need, os.path.realpath(path), os.stat(path).st_size, os.stat(path).st_mtime_ns))
        for pattern in tool["depends"]:
            files = [os.path.relpath(path, self.root) for path in matching(self.root, pattern)]
            if not files: raise Refused(f"nothing here matches {pattern}, which it depends on")
            parts += [(part, hashlib.sha256(read(os.path.join(self.root, part), f"{part}, which it depends on,")).hexdigest()) for part in files]
        return hashlib.sha256(json.dumps(parts).encode()).hexdigest()
    def ask(self, tool, name, args, root, env):
        return start([part.replace("{tool}", os.path.join(root, self.inside, "tools", name)) for part in tool["run"]] + args, root, env, tool["seconds"])
    def run_case(self, tool, name, case, spoils=(), look=None):
        """Its answer to a case in a throwaway tree that names the real checkout nowhere; `look` sees the tree before it is spoiled."""
        real, commit, paths = {self.root, self.main}, case.get("at"), case.get("paths")
        if any(one in part for one in real for part in [*tool["run"], *case["args"]]): raise Wrong("case", "its arguments name the real checkout")
        with tempfile.TemporaryDirectory(prefix="flights-tool-", dir=elsewhere(real)) as top:
            os.mkdir(tree := os.path.join(os.path.realpath(top), "tree"))
            index = {"GIT_INDEX_FILE": tree + ".index"}
            if paths:  # never `git archive`: it leaves out what a repository marks export-ignore
                git(self.root, "rev-parse", "--verify", "--quiet", commit + "^{commit}", missing=Wrong("UNCHECKED", f"this clone does not hold {commit}"))
                git(self.root, "read-tree", commit, env=index)
                files = git(self.root, "--literal-pathspecs", "ls-files", "-z", "--error-unmatch", "--", *paths, env=index,
                            missing=Wrong("case", f"commit {commit} does not hold all of {', '.join(paths)}"))
                git(self.root, "checkout-index", "-f", "-z", "--stdin", f"--prefix={tree}/", env=index, feed=files)
            for path, text in case.get("made", {}).items():
                os.makedirs(os.path.dirname(inside(tree, path)), exist_ok=True)
                with open(inside(tree, path), "w", encoding="utf-8") as handle: handle.write(text)
            mine, own = os.path.join(tree, self.inside, "tools", name), os.path.join(self.tools, name)
            shutil.rmtree(mine, ignore_errors=True)
            shutil.copytree(own, mine, ignore=lambda folder, _: {"cases", "proof.json"} if folder == own else {"__pycache__"})
            commit_all(tree)
            if look: look(tree)
            env = outer(tree, real)
            for kind, what in (pair for one in [*case.get("break", []), *spoils] for pair in one.items()):
                if kind == "hide": env["PATH"] = without(what, env.get("PATH", os.defpath), tree)
                else: spoil(kind, inside(tree, what))
            return self.ask(tool, name, case["args"], tree, env)
    def hold(self, tool, name, mark):
        """Its cases, run again whenever what its answers rest on changed; a proof that stands serves every worktree."""
        if tool.get("suites"): return  # a test run is judged by `prove`; what outdated it since makes its runner run more, never fewer
        if os.path.isfile(proof := os.path.join(self.state, "proofs", f"{name}-{mark}")): return
        seen = 0
        for path in sorted(glob.glob(os.path.join(glob.escape(self.tools), name, "cases", "*.json"))):
            try: wrong = fault(case := read(path, "its case", True), self.run_case(tool, name, case))
            except Wrong as error: wrong = error.args
            if wrong and wrong[0] != "UNCHECKED": raise Refused(f"its case {os.path.basename(path)} is not right here: {': '.join(wrong)}")
            seen += not wrong and not case.get("break") and case["exit"] < 2
        if not seen: raise Refused("none of its answering cases could be checked: this clone does not hold their commits")
        if self.fingerprint(*self.proven(name)) != mark: raise Refused("what it rests on changed while its cases ran")
        self.keep(proof, "", "its proof, so its cases run again at each call,")
    def keep(self, path, text, what):
        """State stays out of git; what cannot be written is said, and changes no answer."""
        try:
            os.makedirs(os.path.dirname(path), exist_ok=True)
            for file, said in ((os.path.join(self.state, ".gitignore"), "" if os.path.exists(os.path.join(self.state, ".gitignore")) else "*\n"), (path, text)):
                with open(file, "a", encoding="utf-8", errors="backslashreplace") as handle: handle.write(said)
        except OSError as error: print(f"{what} could not be kept: {error}", file=sys.stderr)

def main(args):
    sys.excepthook = lambda kind, error, _: (print(f"REFUSED: the guard broke: {kind.__name__}: {error}", flush=True), os._exit(3))
    project, began, tool, name = Project(os.path.dirname(os.path.realpath(__file__))), time.time(), {}, (args or [""])[0]
    if name not in (names := sorted(os.listdir(project.tools)) if os.path.lexists(project.tools) else []):
        for one in names:
            try: print("- {use}: {says}".format(**project.proven(one)[0]))
            except (Refused, KeyError) as error: print(f"LEFT OUT {one}: {error}")
        print(f"{len(names)} tools in {project.tools}" + (f", none named {name}" if name else ""))
        return 2 if name else 0
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    try:
        tool = read(os.path.join(project.tools, name, "tool.json"), "its tool.json", True)
        tool, found = project.proven(name); project.hold(tool, name, project.fingerprint(tool, found))  # noqa: E702
        answer = project.ask(tool, name, args[1:], project.root, outer(project.root))
    except (Exception, KeyboardInterrupt) as error:
        answer = Answer(3, why=str(error) if isinstance(error, Refused) else f"the guard was stopped or broke: {type(error).__name__} {error}")
    out = answer.out
    if answer.why:
        said = "".join(f"\n  | {line}" for line in answer.out[:MOST_SAID].decode("utf-8", "replace").splitlines())
        out = (f"REFUSED {name}: {short(answer.why, 1000)}\nBY HAND: {short(tool.get('by_hand') or 'its tool.json does not say how', 500)}\n"
               + (f"It said, which is no answer:{said}\n" if said else "")).encode("utf-8", "replace")
    row = {"time": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(began)), "tool": name, "args": args[1:], "exit": answer.exit,
           "seconds": round(time.time() - began, 2), "bytes": len(out), "refused": answer.why or None, "checkout": project.root}
    project.keep(os.path.join(project.state, "uses.jsonl"), json.dumps(row, ensure_ascii=False) + "\n", "the row of this use")
    sys.stderr.write("" if answer.why else answer.err)
    try: sys.stdout.buffer.write(out), sys.stdout.buffer.flush()
    except OSError as error: print(f"REFUSED {name}: its answer could not be printed: {error}", file=sys.stderr, flush=True), os._exit(3)
    return answer.exit
if __name__ == "__main__": sys.exit(main(sys.argv[1:]))
