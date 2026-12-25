"""The checkout at one moment: what a gate step's verdict stands on (`Tree.key`) and what moved since
(`moved`). A step infra/fence/gate-blind.tsv names stands on every file but those it is blind to; any other on
the whole checkout. Stamps are inode change times, directories' included, so an edit taken back and a file
made and removed both show."""

from __future__ import annotations

import os
from concurrent.futures import ThreadPoolExecutor

import blind
import change
import keep


def stamps(root):
    """{path: change time} of every file and directory a run can see."""
    found, folders = {".": os.lstat(root).st_ctime_ns}, [""]
    while folders:
        folder = folders.pop()
        try:
            with os.scandir(os.path.join(root, folder)) as rows:
                for row in rows:
                    if row.name in change.UNREAD:
                        continue
                    found[folder + row.name] = row.stat(follow_symlinks=False).st_ctime_ns
                    if row.is_dir(follow_symlinks=False):
                        folders.append(f"{folder}{row.name}/")
        except FileNotFoundError:
            continue  # gone while it was walked: the next walk shows it, and its parent's stamp
        except OSError as error:
            raise change.CouldNotTell(f"{folder or root}: {error}") from error
    return found


def moved(was, now):
    return {path for path in was.keys() | now.keys() if was.get(path) != now.get(path)}


class Tree:
    def __init__(self, root):
        self.root, self.stamps, self.keys = root, stamps(root), {}  # the stamps first: an edit from here on shows
        self.rows, self.rules = blind.table(root), keep.rules(root)
        self.everything = change.identity(root)
        links = change.gitlinks(root)
        listed = change.names(change.git(root, "ls-files", "-z", "--cached", "--others", "--exclude-standard"))
        self.files = sorted({path for path in listed if path not in links})
        with ThreadPoolExecutor() as pool:
            self.digests = dict(zip(self.files, pool.map(lambda path: change.digest(os.path.join(root, path)), self.files)))
            homes = {path: (os.path.join(root, path), path) for path in links}
            homes.update({path: (source, f"{path} mounted")
                          for path, source in change.mounted(root, change.main_checkout(root)) if path in links})
            self.plugins = dict(zip(homes, pool.map(change.state, *zip(*homes.values())))) if homes else {}
        log = os.path.join(root, change.git(root, "rev-parse", "--git-path", "logs/HEAD").decode().strip())
        # The reflog is this worktree's own: it tells a commit taken back during a run, and is in no key.
        self.reflog = os.stat(log).st_size if os.path.exists(log) else 0
        self.git = change.sha(change.git(root, "rev-parse", "HEAD"), change.git(root, "ls-files", "-s"),
                              change.git(root, "for-each-ref", *change.GATE_REFS), os.path.isfile(os.path.join(root, ".git")))

    def key(self, step):
        """Equal while nothing the step can see moved."""
        if step not in self.keys:
            row = blind.row_of(self.rows, step)
            if row is None:
                parts = [self.everything, self.git]
            else:
                parts = [part for path in self.files if not row.hides(path) for part in (path, self.digests[path])]
                parts += [part for path, state in sorted(self.plugins.items()) if not row.hides(path) for part in state]
                parts += [self.git] if row.git == "git" else []
            self.keys[step] = change.sha(step, self.rules, *parts)
        return self.keys[step]

    def differs(self, step, later):
        """Whether what the step sees is not what it was, a git state left and returned to included."""
        row = blind.row_of(self.rows, step)
        return later.key(step) != self.key(step) or ((row is None or row.git == "git") and later.reflog != self.reflog)

    def mixed(self, step, paths):
        """Whether one of the moved paths is one the step can see."""
        row = blind.row_of(self.rows, step)
        return bool(paths) if row is None else any(not row.hides(path) for path in paths)
