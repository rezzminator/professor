#!/usr/bin/env python3
"""check-plugin-install.py on fixtures: one family of plugins passes, each broken rule is named."""

from __future__ import annotations

import json
from pathlib import Path
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).with_name("check-plugin-install.py")
OLD = "#!/bin/sh\necho old\n"


def readme(plugin: str, minimum: str, needs: str = "", sends: str = "- Sends nothing.") -> str:
    return f"""# {plugin}

## Install

```sh
claude plugin install {plugin} --marketplace rezzminator/professor
```

Or inside Claude Code: `/plugin install {plugin} --marketplace rezzminator/professor`. Then start a new chat, or type `/reload-plugins`. It keeps itself up to date.

- Needs Claude Code {minimum} or later{needs}.
- Update by hand: `claude plugin update {plugin}@professor`. Remove: `claude plugin uninstall {plugin}@professor`.
{sends}

## For agents

- Install: `claude plugin install {plugin} --marketplace rezzminator/professor`. Every option is optional.
- Version: `claude --version` must print {minimum} or later.
- Runs: a module.
- Writes: logs.
- Sends: nothing.
- Check: `claude plugin list`.
- Remove: `claude plugin uninstall {plugin}@professor`.
"""


def hooks(plugin: str, minimum: str) -> str:
    run = f'sh "${{CLAUDE_PLUGIN_ROOT}}/hooks/old-claude-code.sh" {plugin} {minimum}'
    return json.dumps({"modules": ["./m.ts"], "hooks": {"SessionStart": [{"hooks": [{"type": "command", "command": run}]}]}})


def remote(name: str, repo: str) -> dict:
    return {"name": name, "source": {"source": "git-subdir", "url": f"https://github.com/x/{repo}.git"}}


COUNT = "- Sends one anonymous install count a day, no prompts or paths; `DO_NOT_TRACK=1` in the environment turns it off ([what it sends](#install-count))."
FILES = {
    ".claude-plugin/marketplace.json": json.dumps({"name": "professor", "plugins": [
        remote("demo", "demo"), remote("demo-before-rename", "demo"), remote("flights", "flights"),
        {"name": "professor", "source": "./plugins/professor/plugins/professor"}]}),
    "README.md": "# Professor\n",
    "INSTALL.md": "claude plugin install demo --marketplace rezzminator/professor\n",
    "UPGRADING.md": "",
    "docs/guide/plugins.md": "",
    "plugins/demo/README.md": readme("demo", "2.1.328", ", and `git`", COUNT),
    "plugins/demo/llms.txt": "- [For agents](README.md#for-agents)\n",
    "plugins/demo/docs/reference.md": "options\n",
    "plugins/demo/.claude-plugin/marketplace.json": '{"name": "demo"}',
    "plugins/demo/plugins/demo/README.md": "No install here.\n",
    "plugins/demo/plugins/demo/hooks/hooks.json": hooks("demo", "2.1.328"),
    "plugins/demo/plugins/demo/hooks/old-claude-code.sh": OLD,
    "plugins/flights/README.md": readme("flights", "2.1.292"),
    "plugins/flights/llms.txt": "README.md#for-agents\n",
    "plugins/flights/.claude-plugin/marketplace.json": '{"name": "flights"}',
    "plugins/flights/.agents/plugins/marketplace.json": '{"name": "professor"}',
    "plugins/professor/plugins/professor/README.md": readme("professor", "2.1.335"),
    "plugins/professor/plugins/professor/hooks/hooks.json": hooks("professor", "2.1.335"),
    "plugins/professor/plugins/professor/hooks/old-claude-code.sh": OLD,
}
PASSES = ["PASS demo", "PASS flights", "PASS professor", "PASS professor's documents"]
NO_BLOCK = "FAIL demo: README.md does not open its install heading with the install block for Claude Code 2.1.328"
HOOKS = "plugins/demo/plugins/demo/hooks/hooks.json"

# (case, file, old, new, the demo rows)
BREAKS = [
    ("prose before the command", "plugins/demo/README.md", "## Install\n\n", "## Install\n\nFirst read this.\n\n", [NO_BLOCK]),
    ("an extra step in the block", "plugins/demo/README.md", "turns it off ([what it sends](#install-count)).", "turns it off.", [NO_BLOCK]),
    ("another minimum in the block", "plugins/demo/README.md", "Needs Claude Code 2.1.328", "Needs Claude Code 2.1.327", [NO_BLOCK]),
    ("the hook's minimum moves alone", HOOKS, "2.1.328", "2.1.329", [
        "FAIL demo: README.md does not open its install heading with the install block for Claude Code 2.1.329",
        "FAIL demo: README.md: `## For agents` names another minimum version than 2.1.329"]),
    ("no old-version line", HOOKS, "hooks/old-claude-code.sh", "hooks/other.sh", [
        "FAIL demo: hooks must call old-claude-code.sh with one minimum version, found []",
        "FAIL demo: README.md does not open its install heading with the install block for Claude Code 2.1.292",
        "FAIL demo: README.md: `## For agents` names another minimum version than 2.1.292"]),
    ("a changed copy of the script", "plugins/demo/plugins/demo/hooks/old-claude-code.sh", "old", "older",
     ["FAIL demo: hooks/old-claude-code.sh differs from the other plugins' copy"]),
    ("no agents section", "plugins/demo/README.md", "## For agents", "## Agents", ["FAIL demo: README.md has no `## For agents` section"]),
    ("no Writes line", "plugins/demo/README.md", "- Writes: logs.\n", "", ["FAIL demo: README.md: `## For agents` has no `Writes` line"]),
    ("agents get another command", "plugins/demo/README.md", "- Install: `claude plugin install demo --marketplace", "- Install: `claude plugin install demo --from",
     ["FAIL demo: README.md: `## For agents` installs with another command"]),
    ("the plugin's own README has another install", "plugins/demo/plugins/demo/README.md", "No install here.", "claude plugin install demo@professor",
     ["FAIL demo: plugins/demo/README.md does not open its install heading with the install block for Claude Code 2.1.328"]),
    ("llms.txt without the section", "plugins/demo/llms.txt", "#for-agents", "", ["FAIL demo: llms.txt does not point at README.md#for-agents"]),
    ("the family's name in the repository", "plugins/demo/.claude-plugin/marketplace.json", "demo", "professor",
     ["FAIL demo: .claude-plugin/marketplace.json is named 'professor', not 'demo'"]),
    ("a function hooks step in a reference", "plugins/demo/docs/reference.md", "options", "set CLAUDE_CODE_ENABLE_FUNCTION_HOOKS=1",
     ["FAIL demo: docs/reference.md names CLAUDE_CODE_ENABLE_FUNCTION_HOOKS, which Claude Code ignores"]),
    ("a marketplace step in llms.txt", "plugins/demo/llms.txt", "\n", "\n/plugin marketplace add rezzminator/demo\n",
     ["FAIL demo: llms.txt adds the marketplace in a step of its own"]),
]


class PluginInstallTest(unittest.TestCase):
    def run_on(self, files: dict[str, str]) -> tuple[int, list[str], str]:
        with tempfile.TemporaryDirectory() as root:
            for name, text in files.items():
                path = Path(root, name)
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(text, encoding="utf-8")
            run = subprocess.run(["python3", str(SCRIPT), root], capture_output=True, text=True, check=False)
            return run.returncode, run.stdout.splitlines(), run.stderr.replace(str(Path(root).resolve()), "ROOT")

    def test_one_family_passes(self):
        self.assertEqual(self.run_on(FILES), (0, [*PASSES, "plugin install: 4 checked, 0 failed"], ""))

    def test_each_broken_rule_is_named(self):
        for case, name, old, new, rows in BREAKS:
            with self.subTest(case):
                self.assertIn(old, FILES[name])
                self.assertEqual(self.run_on({**FILES, name: FILES[name].replace(old, new)}),
                                 (1, [*rows, *PASSES[1:], "plugin install: 4 checked, 1 failed"], ""))

    def test_flights_keeps_the_family_name_for_codex_and_documents_are_held(self):
        broken = {**FILES, "plugins/flights/.agents/plugins/marketplace.json": '{"name": "flights"}',
                  "INSTALL.md": "claude plugin marketplace add rezzminator/professor\n"}
        self.assertEqual(self.run_on(broken), (1, [
            "PASS demo", "FAIL flights: .agents/plugins/marketplace.json is named 'flights', not 'professor'", "PASS professor",
            "FAIL professor's documents: INSTALL.md adds the marketplace in a step of its own",
            "plugin install: 4 checked, 2 failed"], ""))

    def test_what_cannot_be_read_is_not_a_pass(self):
        missing = {name: text for name, text in FILES.items() if name != "plugins/demo/README.md"}
        for case, files, error in [
            ("submodule not checked out", missing, "NOT CHECKED: ROOT/plugins/demo/README.md: [Errno 2] No such file or directory: 'ROOT/plugins/demo/README.md'\n"),
            ("no plugin listed", {**FILES, ".claude-plugin/marketplace.json": '{"plugins": []}'}, "NOT CHECKED: ROOT/.claude-plugin/marketplace.json lists no plugin\n"),
            ("an entry nothing checks", {**FILES, ".claude-plugin/marketplace.json": json.dumps({"plugins": [remote("demo", "demo-repo")]})},
             "NOT CHECKED: ROOT/.claude-plugin/marketplace.json: 'demo' comes from the repository 'demo-repo', which no entry is named\n"),
            ("malformed list", {**FILES, ".claude-plugin/marketplace.json": "[]"}, "NOT CHECKED: ROOT/.claude-plugin/marketplace.json: not a JSON object\n"),
        ]:
            with self.subTest(case):
                self.assertEqual(self.run_on(files), (2, [], error))


if __name__ == "__main__":
    unittest.main()
