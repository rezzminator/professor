"""What pfm's packages embed (`//go:embed`) and who imports them, read from the source: the plan is made on the
host, which need not have go, and go's list no longer names a deleted file. Every build tag's files count. A
folder or file that cannot be read is CouldNotTell, never "nothing embeds it"."""

from __future__ import annotations

import fnmatch
import os
import re

import change

DIRECTIVE = re.compile(r"^[ \t]*//go:embed[ \t]+(.+)$", re.M)
PATTERN = re.compile(r'"[^"]*"|`[^`]*`|\S+')
COMMENT = re.compile(r"//[^\n]*|/\*.*?\*/", re.S)
PACKAGE = re.compile(r"^[ \t]*package[ \t]+\w+", re.M)
# One import declaration, read only where the last one ended: source text quoting an import further down is none.
IMPORT = re.compile(r'[\s;]*import\b\s*(\([^)]*\)|[\w.]*\s*"[^"]*")')


def imported(text):
    """The import paths of one Go file's header."""
    text = COMMENT.sub(" ", text)
    clause, found = PACKAGE.search(text), set()
    at = clause.end() if clause else len(text)
    while declaration := IMPORT.match(text, at):
        found.update(re.findall(r'"([^"]*)"', declaration[1]))
        at = declaration.end()
    return found


def matches(pattern, name):
    """Whether go embeds `name`, a path inside the package's folder, for this pattern: the file itself, or one
    under a folder it names, where go leaves out `.` and `_` names unless the pattern says `all:`."""
    every = pattern.startswith("all:")
    want, have = pattern.removeprefix("all:").split("/"), name.split("/")
    if len(have) < len(want) or not all(fnmatch.fnmatchcase(part, glob.replace("[^", "[!")) for part, glob in zip(have, want)):
        return False
    return every or not any(part.startswith((".", "_")) for part in have[len(want):])


class Embeds:
    def __init__(self, root, module):
        self.module, self.packages = module, {}

        def failed(error):
            raise change.CouldNotTell(f"what pfm embeds: {error}")

        for full, folders, files in os.walk(os.path.join(root, "pfm"), onerror=failed):
            folders[:] = sorted(name for name in folders if name != "testdata"
                                and name[0] not in "._" and not os.path.exists(os.path.join(full, name, "go.mod")))
            for name in sorted(files):
                if not name.endswith(".go") or name[0] in "._":
                    continue
                try:
                    with open(os.path.join(full, name), encoding="utf-8-sig", errors="replace") as source:
                        text = source.read()
                except OSError as error:
                    failed(error)
                folder = os.path.relpath(full, root)
                row = self.packages.setdefault(folder, {"build": [], "test": [], "imports": set(), "tested": False})
                test = name.endswith("_test.go")
                row["tested"] |= test
                row["imports"] |= imported(text)
                for line in DIRECTIVE.findall(text):
                    row["test" if test else "build"] += [word.strip('"`') for word in PATTERN.findall(line)]

    def selects(self, path):
        """The package folders with tests that a change of this file can break."""
        found = []
        for folder, row in self.packages.items():
            if not path.startswith(f"{folder}/"):
                continue
            name = path[len(folder) + 1:]
            if any(matches(pattern, name) for pattern in row["build"]):
                named = self.module + folder[len("pfm"):]
                found += [folder, *(other for other, its in self.packages.items() if named in its["imports"])]
            elif any(matches(pattern, name) for pattern in row["test"]):
                found.append(folder)
        return [folder for folder in dict.fromkeys(found) if self.packages[folder]["tested"]]
