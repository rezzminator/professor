"""What changed, and whether anything did: the files that differ from where the branch left its base,
and the digests that tell two states of the checkout apart. A git failure is CouldNotTell, never an
empty list."""

from __future__ import annotations

import hashlib
import os
import stat
import subprocess
from concurrent.futures import ThreadPoolExecutor

BASES = ("develop", "origin/develop")
REFS = ("refs/remotes/origin/main", "refs/heads/develop", "refs/remotes/origin/develop")
# What a gate step reads beside HEAD: the lint base with its VERSION, and the release tags. Another branch,
# develop too, is none of theirs: flights move those all day.
GATE_REFS = ("refs/remotes/origin/main", "refs/tags")
# Names no digest reads: what a run itself writes, and trees no check reads.
UNREAD = {".git", "tmp", ".worktrees", "node_modules", "__pycache__"}


class CouldNotTell(Exception):
    """Git or the file system did not answer."""


def git(repo, *args):
    done = subprocess.run(["git", "--no-optional-locks", "-C", repo, *args], capture_output=True, check=False)
    if done.returncode:
        why = done.stderr.decode(errors="replace").strip() or f"exit {done.returncode}"
        raise CouldNotTell(f"git {' '.join(args[:2])} in {repo}: {why}")
    return done.stdout


def names(raw):
    return [os.fsdecode(name) for name in raw.split(b"\0") if name]


def sha(*parts):
    total = hashlib.sha256()
    for part in parts:
        data = part if isinstance(part, bytes) else str(part).encode("utf-8", "surrogateescape")
        total.update(b"%d:" % len(data) + data)
    return total.hexdigest()


def digest(path):
    """One path as a reader sees it: a file's bytes, a directory's names, `-` when it is not there."""
    link = os.readlink(path) if os.path.islink(path) else ""
    try:
        mode = os.stat(path).st_mode
        if stat.S_ISDIR(mode):
            return sha("dir", link, *sorted(name for name in os.listdir(path) if name not in UNREAD))
        if stat.S_ISREG(mode):
            with open(path, "rb") as source:
                return sha("file", link, mode & 0o7777, source.read())
    except (FileNotFoundError, NotADirectoryError):
        return "-" + link
    except OSError as error:
        raise CouldNotTell(f"{path}: {error}") from error
    return f"other {mode}"


def gitlinks(root):
    """Every submodule path of the index with its pin."""
    rows = (row.split("\t", 1) for row in names(git(root, "ls-files", "-s", "-z")))
    return {path: meta.split()[1] for meta, path in rows if meta.startswith("160000")}


def differing(repo, base, skip=()):
    """(changed or new, deleted) files of a checkout against a commit; `skip` names its submodules."""
    # the untracked first: a file staged between the two looks is then in one of them
    others = names(git(repo, "ls-files", "-z", "--others", "--exclude-standard"))
    fields = names(git(repo, "diff", "--name-status", "-z", "--no-renames", "--ignore-submodules=dirty", base))
    changed, gone = set(), set()
    for word, path in zip(fields[::2], fields[1::2]):
        if path not in skip:
            (gone if word == "D" else changed).add(path)
    changed.update(others)
    return sorted(changed), sorted(gone - changed)


class Change:
    """The files of a branch that differ from its base: committed, uncommitted and untracked."""

    def __init__(self, root):
        self.root, self.ref, self.base = root, "", ""
        self.plugins, self.unknown = {}, []
        missed = []
        for ref in BASES:
            try:
                self.base = git(root, "merge-base", ref, "HEAD").decode().strip()
                self.ref = ref
                break
            except CouldNotTell as error:
                missed.append(str(error))
        if not self.base:
            raise CouldNotTell("; ".join(missed))
        plugins = gitlinks(root)
        rows = (row.split("\t", 1) for row in names(git(root, "ls-tree", "-r", "-z", self.base)))
        pins = {path: meta.split()[2] for meta, path in rows if meta.startswith("160000")}
        self.files, self.deleted = differing(root, self.base, {*plugins, *pins})
        with ThreadPoolExecutor() as pool:  # one git process for each
            list(pool.map(lambda path: self.plugin(path, pins.get(path, ""), plugins[path]), plugins))
        self.plugins = dict(sorted(self.plugins.items()))
        self.unknown.sort()

    def plugin(self, path, base_pin, pin):
        checkout = os.path.join(self.root, path)
        if not os.path.exists(os.path.join(checkout, ".git")):
            if base_pin != pin:
                self.unknown.append(f"{path}: its pin moved and it is not checked out")
            return
        try:
            if base_pin:
                changed, gone = differing(checkout, base_pin)
            else:  # a new plugin: every file of it
                changed, gone = names(git(checkout, "ls-files", "-z", "--cached", "--others", "--exclude-standard")), []
        except CouldNotTell as error:
            self.unknown.append(f"{path}: {error}")
            return
        if changed or gone:
            self.plugins[path] = changed + gone

    def digest(self):
        """Equal while no changed file moves; a commit of the same content leaves it equal."""
        rows = [self.base, *self.unknown, *self.deleted]
        for path in self.files:
            rows += [path, digest(os.path.join(self.root, path))]
        for plugin, files in sorted(self.plugins.items()):
            for path in files:
                rows += [plugin, path, digest(os.path.join(self.root, plugin, path))]
        return sha(*rows)


def main_checkout(root):
    common = git(root, "rev-parse", "--path-format=absolute", "--git-common-dir").decode().strip()
    return os.path.dirname(common)


def everything(root, refs=REFS):
    """A digest of all a fenced run can read of this checkout: every repository's commit, changed and
    untracked bytes, ignored files by size and time, the main checkout's untracked inputs, and where the
    refs stand."""
    main, rows = main_checkout(root), []  # no row names where a checkout lies: worktrees share these digests
    for path in ("scripts/leak-terms.txt", "infra/fence/.env"):
        rows += [path, digest(os.path.join(main, path))]
    rows.append(git(root, "for-each-ref", "--format=%(refname) %(objectname)", *refs))
    repos = [(root, ".")] + [(os.path.join(root, path), path) for path in gitlinks(root)]
    repos += [(source, f"{path} mounted") for path, source in mounted(root, main)]
    with ThreadPoolExecutor() as pool:  # one git process for each
        for part in pool.map(state, *zip(*repos)):
            rows += part
    return sha(*rows)


def identity(root):
    """The tree a full gate's verdict is about."""
    return everything(root, GATE_REFS)


def mounted(root, main):
    """(plugin path, source) of each plugin the fence mounts from outside the checkout (fence-env.sh)."""
    found = []
    for name, variable in (("engine-sync", "ENGINE_SYNC_SRC"), ("harvester", "HARVESTER_SRC")):
        path = f"plugins/{name}"
        if os.environ.get(variable):
            found.append((path, os.environ[variable]))
        elif not os.path.exists(os.path.join(root, path, "go.mod")):
            found.append((path, os.path.join(main, path)))
    return found


def state(repo, label):
    """One repository's commit and every byte that differs from it."""
    if not os.path.exists(os.path.join(repo, ".git")):
        # not a repository, and there: its files by size and time
        return [label, "not checked out", *(stamps(repo) if os.path.isdir(repo) else [])]
    for _ in range(3):
        head = git(repo, "rev-parse", "HEAD")
        status = git(repo, "status", "--porcelain", "-z", "--no-renames", "--untracked-files=all",
                     "--ignored=matching", "--ignore-submodules=all")
        if git(repo, "rev-parse", "HEAD") == head:  # else the status is another commit's
            break
    else:
        raise CouldNotTell(f"{repo}: HEAD kept moving while it was read")
    rows = [label, head]
    for row in names(status):
        full = os.path.join(repo, row[3:])
        if row.startswith("!!") and os.path.basename(row[3:].rstrip("/")) in UNREAD:
            continue
        rows += [row, *(stamps(full) if row.startswith("!!") else [digest(full)])]
    return rows


def stamps(path):
    """An ignored file, or every file of an ignored directory, by size and modification time."""
    rows = []
    try:
        if not os.path.isdir(path):
            info = os.lstat(path)
            return [info.st_size, info.st_mtime_ns]
        for folder, folders, files in os.walk(path):
            folders[:] = sorted(name for name in folders if name not in UNREAD)
            for name in sorted(files):
                info = os.lstat(os.path.join(folder, name))
                rows += [os.path.relpath(folder, path), name, info.st_size, info.st_mtime_ns]
    except OSError as error:
        raise CouldNotTell(f"{path}: {error}") from error
    return rows
