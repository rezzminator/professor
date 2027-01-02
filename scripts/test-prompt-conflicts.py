#!/usr/bin/env python3
"""Run prompt-conflicts in a throwaway repository, with the model and the chat starter replaced by stubs."""

from __future__ import annotations

import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().with_name("prompt-conflicts.py")
OLD_ORDER = "Write every report to a file in the docs folder."
NEW_ORDER = "Never write a report to a file; send it as the reply."
PLUGIN_ORDER = "The reviewer returns its findings as one table."


class PromptConflictsTests(unittest.TestCase):
    def setUp(self) -> None:
        holder = tempfile.TemporaryDirectory()
        self.addCleanup(holder.cleanup)
        self.root = Path(holder.name)
        self.repo = self.root / "work"
        self.home = self.root / "state"
        self.env = {
            **os.environ,
            "GIT_CONFIG_GLOBAL": os.devnull,
            "GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
            "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com",
            "XDG_STATE_HOME": str(self.home),
            "PATH": f"{self.root / 'bin'}{os.pathsep}{os.environ['PATH']}",
        }
        self.state = self.home / "professor/prompt-conflicts"
        self.repository(self.repo)
        for plugin in ("flights", "harvester"):
            inside = self.repo / "plugins" / plugin
            self.repository(inside)
            self.write(inside, f"plugins/{plugin}/agents/reviewer.md", "You review code.")
            self.commit(inside)
        for engine in ("generated/claude", "omp/professor", "codex/professor", "opencode/professor"):
            self.write(self.repo, f"pfm/harness-prompts/{engine}.md", "Answer the user in plain words.")
        self.write(self.repo, "CLAUDE.md", OLD_ORDER)
        shutil.copy(SCRIPT, self.make(self.repo / "scripts/prompt-conflicts.py"))
        self.first = self.commit(self.repo)
        self.make(self.state).write_text(self.first + "\n")

    def make(self, path: Path) -> Path:
        path.parent.mkdir(parents=True, exist_ok=True)
        return path

    def git(self, repo: Path, *args: str) -> str:
        return subprocess.run(["git", "-C", str(repo), *args], env=self.env, text=True, capture_output=True, check=True).stdout.strip()

    def repository(self, path: Path) -> None:
        origin = self.root / f"{path.name}.git"
        subprocess.run(["git", "init", "-q", "--bare", "-b", "develop", str(origin)], env=self.env, check=True)
        subprocess.run(["git", "init", "-q", "-b", "develop", str(path)], env=self.env, check=True)
        self.git(path, "remote", "add", "origin", str(origin))

    def write(self, repo: Path, name: str, *lines: str) -> None:
        self.make(repo / name).write_text("\n\n".join(lines) + "\n")

    def commit(self, repo: Path) -> str:
        self.git(repo, "add", "-A")
        self.git(repo, "commit", "-qm", "change")
        self.git(repo, "push", "-q", "origin", "develop")
        return self.git(repo, "rev-parse", "HEAD")

    def stub(self, name: str, body: str) -> None:
        path = self.make(self.root / "bin" / name)
        path.write_text(f"#!/bin/sh\n{body}\n")
        path.chmod(0o755)

    def run_check(self, answer: list | None) -> subprocess.CompletedProcess[str]:
        """Run it once; the stub model saves what it was asked and gives this answer, or fails on None."""
        text = json.dumps(answer)
        event = {"type": "turn_end", "message": {"usage": {"cost": {"total": 0.5}}, "stopReason": "stop", "content": [{"type": "text", "text": text}]}}
        (self.root / "event.json").write_text(json.dumps(event) + "\n")
        give = "exit 1" if answer is None else f"cat '{self.root / 'event.json'}'"
        self.stub("omp", f"cat >> '{self.root / 'asked'}'\n{give}")
        self.stub("pfm", f"for last; do :; done\necho \"$*\" > '{self.root / 'chat'}'\ncat \"$last\" > '{self.root / 'brief'}'")
        return subprocess.run(
            ["python3", str(self.repo / "scripts/prompt-conflicts.py")], env=self.env, text=True, capture_output=True, timeout=60, check=False
        )

    def add_orders(self) -> str:
        inside = self.repo / "plugins/flights"
        self.write(inside, "plugins/flights/agents/reviewer.md", "You review code.", PLUGIN_ORDER)
        self.commit(inside)
        self.write(self.repo, "templates/global/rules/reports.md", NEW_ORDER)
        return self.commit(self.repo)

    def pair(self, **changed: str) -> dict:
        """The new machine-wide order against the project's old one, as the model would return it."""
        return {"new": 1, "existing": OLD_ORDER, "file": "CLAUDE.md", "situation": "a report is due", "why": "one forbids the file", "wrong_winner": "", **changed}

    def test_no_prompt_line_added_asks_no_model(self) -> None:
        self.write(self.repo, "README.md", "A page that no agent receives as its prompt.")
        self.write(self.repo, "CLAUDE.md", "# A new heading over the same order", OLD_ORDER)
        last = self.commit(self.repo)
        result = self.run_check(None)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse((self.root / "asked").exists())
        self.assertEqual(self.state.read_text().strip(), last)

    def test_a_conflict_opens_a_chat_with_both_lines(self) -> None:
        last = self.add_orders()
        result = self.run_check([self.pair(wrong_winner="the later rule dropped the file")])
        self.assertEqual(result.returncode, 0, result.stderr)
        asked = (self.root / "asked").read_text().split("THE NEW LINES:")
        self.assertIn(f"1. [templates/global/rules/reports.md] {NEW_ORDER}", asked[1])
        self.assertIn(f"2. [plugins/flights/plugins/flights/agents/reviewer.md] {PLUGIN_ORDER}", asked[1])
        self.assertNotIn(OLD_ORDER, asked[1].split("Below is the text")[0])
        self.assertIn(f"prompt-conflicts-{last[:9]}", (self.root / "chat").read_text())
        brief = (self.root / "brief").read_text()
        self.assertEqual((brief.count(NEW_ORDER), brief.count(OLD_ORDER)), (1, 1), brief)
        self.assertIn("The wrong one wins: the later rule dropped the file", brief)
        self.assertEqual(self.state.read_text().strip(), last)

    def test_a_pair_that_precedence_decides_opens_no_chat(self) -> None:
        last = self.add_orders()
        result = self.run_check([self.pair()])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("0 conflicts, 1 more decided by precedence", result.stdout)
        self.assertFalse((self.root / "chat").exists())
        self.assertEqual(self.state.read_text().strip(), last)

    def test_only_the_pairs_precedence_leaves_open_reach_the_chat(self) -> None:
        self.add_orders()
        same_rank = ("templates/global/rules/other.md", "plugins/flights/plugins/flights/rules/life-cycle.md")
        unknown = "a file the model misnamed"
        pairs = [self.pair(file=name, existing=f"Order of {name}") for name in (*same_rank, unknown)]
        outranked = [self.pair(file=name, existing=f"Order of {name}") for name in (
            "pfm/harness-prompts/generated/claude.md", "templates/global/commands/report.md", "plugins/flights/plugins/flights/agents/reviewer.md")]
        result = self.run_check(pairs + outranked)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("3 conflicts, 3 more decided by precedence", result.stdout)
        brief = (self.root / "brief").read_text()
        for pair in pairs:
            self.assertIn(pair["existing"], brief)
        for pair in outranked:
            self.assertNotIn(pair["existing"], brief)

    def test_a_failed_model_call_leaves_the_range_for_the_next_run(self) -> None:
        self.add_orders()
        result = self.run_check(None)
        self.assertEqual(result.returncode, 1)
        self.assertIn("no answer from", result.stderr)
        self.assertFalse((self.root / "chat").exists())
        self.assertEqual(self.state.read_text().strip(), self.first)


if __name__ == "__main__":
    unittest.main()
