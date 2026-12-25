"""Is a red test red on the base too? In the fence, for reds alone: the base commit's tree is laid over the
checkout in a mount namespace of its own (the same path, so Go's build cache serves), the plugins as they
are now, and the red tests run there, nothing else.
BROKEN STATE: a base that cannot be laid out, and a test that gave no verdict in TIMEOUT_S, are said so."""

from __future__ import annotations

import os
import re
import subprocess

import gotest
import shell

TIMEOUT_S = 600
TOO, OTHER = "red on the base too", "red on the base too, but there it says"
GREEN, ABSENT, UNKNOWN = "green on the base", "not on the base", "not compared with the base"
# $1 the base's tree, $2 a scratch directory; then the command.
OVER = r'''set -e
base=$1 now=$2; shift 2
mount --rbind "$PWD" "$now"
mount --bind "$base" "$PWD"
cd "$PWD"
for path in .git plugins/*; do
  [ -e "$now/$path" ] && [ -e "$path" ] || continue
  if [ "$path" = .git ] || [ -z "$(ls -A "$path")" ]; then mount --bind "$now/$path" "$path"; fi
done
exec "$@"'''


class Base:
    def __init__(self, commit, scratch):
        self.commit, self.tree, self.now, self.error = commit, os.path.join(scratch, "base"), os.path.join(scratch, "now"), ""
        for folder in (self.tree, self.now):
            os.makedirs(folder)
        code, tar, why = shell.git("archive", commit)
        if code:
            self.error = f"git archive {commit[:12]}: {why.strip()}"
            return
        done = subprocess.run(["tar", "-x", "-C", self.tree], input=tar, capture_output=True, check=False)
        if done.returncode:
            self.error = f"tar: {done.stderr.decode(errors='replace').strip()}"
        elif os.path.isfile(os.path.join(shell.ROOT, ".git")):  # a worktree's: a file to mount the present one on
            open(os.path.join(self.tree, ".git"), "w", encoding="utf-8").close()
        elif os.path.isdir(os.path.join(shell.ROOT, ".git")):
            os.mkdir(os.path.join(self.tree, ".git"))

    def run(self, argv, env=None):
        return shell.run(["unshare", "--mount", "--propagation", "private", "bash", "-c", OVER, "_", self.tree, self.now,
                          "timeout", str(TIMEOUT_S), *argv], env)

    def compare(self, red):
        """{test: how it stands on the base} for one red job."""
        if self.error:
            return {red["label"]: f"{UNKNOWN}: {self.error}"}
        return self.go(red) if red["run"] == "go" else self.script(red)

    def go(self, red):
        folder, names = os.path.join(self.tree, red["folder"]), red["names"]
        have = set()
        for name in os.listdir(folder) if os.path.isdir(folder) else ():
            if name.endswith("_test.go"):
                with open(os.path.join(folder, name), encoding="utf-8", errors="replace") as source:
                    have.update(re.findall(r"^func (\w+)\(", source.read(), re.M))
        ends = {name: ABSENT for name in names if name not in have}
        asked = [name for name in names if name in have]
        if not asked:
            return ends
        tags = ["-tags", red["tags"]] if red["tags"] else []
        code, out, _ = self.run(["go", "-C", "pfm", "test", "-v", *gotest.flags(), *tags, "." + red["folder"][len("pfm"):] + "/",
                                 "-run", f"^({'|'.join(asked)})$"])
        said = gotest.Output(out, red["folder"])
        for name in asked:
            word = "FAIL" if name == said.crashed else said.verdicts.get(name)
            if word == "FAIL":
                there = [row["what"] for row in said.failures if re.match(rf"{re.escape(name)}\b", row["what"])]
                ends[name] = same([what for what in red["said"] if re.match(rf"{re.escape(name)}\b", what)], there)
            elif word == "PASS":
                ends[name] = GREEN
            else:
                ends[name] = f"{UNKNOWN}: " + ("the base does not compile" if gotest.NOT_BUILT.search(out) or said.broken else
                                               f"no verdict in {TIMEOUT_S} s" if code == 124 else word or "it did not run")
        return ends

    def script(self, red):
        label = red["label"]
        test = next((word for word in red["argv"] if os.path.isfile(os.path.join(shell.ROOT, word))), "")
        if not os.path.isfile(os.path.join(self.tree, test)):
            return {label: ABSENT}
        env = {**os.environ, **({"PYTHONPATH": red["pythonpath"]} if red.get("pythonpath") else {})}
        code, out, _ = self.run(red["argv"], env)
        if code == 124:
            return {label: f"{UNKNOWN}: no verdict in {TIMEOUT_S} s"}
        return {label: same(red["said"], [row["what"] for row in shell.places(out)]) if code else GREEN}


def plain(what):
    """A failure's words without what differs from run to run."""
    return re.sub(r"/tmp/\S+|\d+", "#", what)


def same(here, there):
    known = {plain(what) for what in there}
    if all(plain(what) in known for what in here):
        return TOO
    return f"{OTHER}: {there[0]}" if there else TOO
