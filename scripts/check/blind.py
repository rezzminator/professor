"""What a gate step may not see: infra/fence/gate-blind.tsv, read alike by the view that hides it
(infra/fence/tracked-view.sh runs this file) and by the key of the step's kept verdict (gate.py), so the two
cannot disagree.

  blind.py CHECKOUT STEP    `git` or `nogit`, then every hidden path that exists, NUL-separated

BROKEN STATE: a table row that does not parse, or a step no row names, exits 1 naming it."""

from __future__ import annotations

import os
import re
import sys

import change

TABLE = "infra/fence/gate-blind.tsv"


class Row:
    def __init__(self, line):
        self.steps, self.view, self.git, paths = line.split("\t")
        if self.view not in ("whole", "inside") or self.git not in ("git", "nogit") or not paths.split():
            raise ValueError(f"{TABLE}: no such view, git word or paths: {line}")
        self.hidden = re.compile("|".join(map(pattern, paths.split())))

    def hides(self, path):
        """The path itself or a directory above it is one of the row's."""
        parts = path.split("/")
        return any(self.hidden.fullmatch("/".join(parts[:number])) for number in range(1, len(parts) + 1))


def pattern(glob):
    words = {"**/": "(?:[^/]+/)*", "*": "[^/]*"}
    return "".join(words.get(word) or re.escape(word) for word in re.split(r"(\*\*/|\*)", glob))


def table(root):
    with open(os.path.join(root, TABLE), encoding="utf-8") as source:
        return [Row(line.rstrip("\n")) for line in source if line.strip() and not line.startswith("#")]


def row_of(rows, step):
    return next((row for row in rows if re.fullmatch(row.steps, step)), None)


def main(root, step):
    try:
        row = row_of(table(root), step)
    except (OSError, ValueError, re.error) as error:
        sys.exit(f"blind.py: {error}")
    if row is None:
        sys.exit(f"blind.py: no row of {TABLE} names {step}")
    found = [row.git]
    for folder, folders, files in os.walk(root):
        inside = "" if folder == root else os.path.relpath(folder, root) + "/"
        for name in sorted(folders + files):
            if name in change.UNREAD or row.hidden.fullmatch(inside + name):
                folders[:] = [other for other in folders if other != name]
                found += [inside + name] if name not in change.UNREAD else []
    sys.stdout.buffer.write(b"\0".join(map(os.fsencode, found)) + b"\0")


if __name__ == "__main__":
    main(*sys.argv[1:3])
