"""pfm.unit-proof's verdict per Go package. The step traces every path a test binary asks the kernel for and
is red when one starts a program (pfm/scripts/unit-proof.sh), so {out}/reads/ names all the checkout a green
package looked at; with what its binary is built of ({out}/built.json) that is all its verdict stands on."""

from __future__ import annotations

import json
import os
import time

import change
import gotest
import keep
import tree

STEP = "pfm.unit-proof"
MODULE = "github.com/rezzminator/professor/pfm"
JUDGE = ("pfm/scripts/unit-proof.sh", "pfm/.arch/unit-proof-allow.txt", ".gitignore", "pfm/.gitignore",
         "infra/fence/checks.sh")
TOOLS = (f"{MODULE}/internal/testjail/unitproof", f"{MODULE}/scripts/jailtests")  # the programs it runs: judges as well


def lines(*path):
    with open(os.path.join(*path), encoding="utf-8", errors="replace") as source:
        return source.read().splitlines()


def passed(folder):
    """The packages whose tests all passed, none skipped."""
    good, bad = set(), set()
    for line in lines(folder, "tests.json"):
        if '"Action":"output"' in line or not line.startswith("{"):
            continue
        try:
            event = json.loads(line)
        except ValueError:
            continue  # a last line cut off by a stop: its package has no verdict yet
        if event.get("Action") in ("fail", "skip"):
            bad.add(event.get("Package"))
        elif event.get("Action") == "pass" and "Test" not in event:
            good.add(event.get("Package"))
    return good - bad


def green(folder, now):
    """{package: what it read, by digest} of the packages this run proved on an unmoved tree."""
    try:
        listed = gotest.listed("\n".join(lines(folder, "built.json")))
        packages = passed(folder)
        if os.path.exists(os.path.join(folder, "tripwire.log")):
            return {}  # it does not say whose
        reach, reads = os.listdir(os.path.join(folder, "reach")), os.listdir(os.path.join(folder, "reads"))
        errors = os.listdir(os.path.join(folder, "errors")) if os.path.isdir(os.path.join(folder, "errors")) else []
    except OSError:
        return {}  # the step died before it wrote them: nothing of it is kept
    home = next((row["Dir"][:-len("/pfm" + path[len(MODULE):])] for path, row in listed.items()
                 if path.startswith(MODULE + "/") and row.get("Dir", "").endswith("/pfm" + path[len(MODULE):])), "")
    tools = [gotest.sources(listed, tool, home, now.root) for tool in TOOLS]
    if not home or None in tools:
        return {}  # what judged them is not known
    judge = set(JUDGE).union(*tools)
    rows, unknown, found = tree.stamps(now.root), {}, {}
    for package in packages:
        slug = (package[len(MODULE) + 1:] or ".").replace("/", "%")

        def own(names, slug=slug):
            return [name for name in names if name.removesuffix(".tsv").split("#")[0] == slug]

        mine = own(reads)
        if not mine or own(errors) or any(lines(folder, "reach", name) for name in own(reach)):
            continue
        built = gotest.sources(listed, package, home, now.root)
        paths = {path for name in mine for path in lines(folder, "reads", name)}
        if built is None or "?" in paths:
            continue
        paths |= built | judge
        if not any(moved(path, now, rows, unknown) for path in paths):
            found[package] = {"read": {path: change.digest(os.path.join(now.root, path)) for path in sorted(paths)},
                              "rules": now.rules, "when": time.time()}
    late = tree.moved(rows, tree.stamps(now.root))  # the digests were taken between the two walks
    return {} if late else found


def moved(path, now, rows, seen):
    """Whether a path a package read may have changed since the run began; an absent one is judged by the
    nearest folder above it that is there."""
    if path not in seen:
        parts = path.split("/")
        if set(parts[:-1]) & change.UNREAD or parts[-1] in change.UNREAD - {".git", "tmp"}:
            seen[path] = True
        else:
            at = path
            while at not in rows and at not in now.stamps and at not in ("", "."):
                at = os.path.dirname(at)
            at = at or "."
            seen[path] = rows.get(at) != now.stamps.get(at)
    return seen[path]


def standing(kept, now):
    """The packages whose kept verdict stands on the tree as it is."""
    digests, good = {}, []

    def holds(path, was):
        if path not in digests:
            digests[path] = change.digest(os.path.join(now.root, path))
        return digests[path] == was

    for package, rows in kept.items():
        if any(row["rules"] == now.rules and time.time() - row["when"] <= keep.MAX_AGE_S
               and all(holds(path, was) for path, was in row["read"].items()) for row in rows):
            good.append(package)
    return sorted(good)
