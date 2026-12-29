#!/usr/bin/env python3
"""check-plugin-install.py [ROOT] — every listed plugin installs with the one command its README opens with.

For each plugin of ROOT's `.claude-plugin/marketplace.json` (default: the current directory):

  README         the install heading is followed at once by the block `block()` returns: the command, the
                 same command inside Claude Code, what it needs, how to update, how to remove, what it sends.
                 A plugin's own README below `plugins/` holds it too wherever it names the command.
                 `## For agents` names each of AGENT_LABELS, with the same command and minimum version.
  llms.txt       points at that section.
  marketplace    the repository's own `.claude-plugin/marketplace.json` carries the plugin's name: two
                 marketplaces of one name refuse each other, and `professor` is this repository's.
  old versions   a plugin with a module says its minimum version through `hooks/old-claude-code.sh`, the
                 same bytes in every plugin; the README names that minimum.
  stale steps    no document asks for CLAUDE_CODE_ENABLE_FUNCTION_HOOKS or a separate `marketplace add`.
                 This repository's own documents (DOCS) are held to that too.

Output: `PASS {plugin}` or one `FAIL {plugin}: {rule}` per broken rule, then `plugin install: N checked,
M failed`. Exit 0 all pass, 1 a rule broken, 2 could not look (a missing or unreadable file, a submodule
not checked out, no plugin listed): `NOT CHECKED …`, never a pass.
"""

from __future__ import annotations

import re
import sys
from pathlib import Path

from plugin_files import CouldNotLook, read, read_json

FAMILY = "rezzminator/professor"
# The first Claude Code whose `claude plugin install` takes --marketplace.
INSTALL_FLAG_MINIMUM = "2.1.292"
# Its hooks and MCP server run on every release the command does; the module only adds to them.
MODULE_IS_OPTIONAL = {"crosschat"}
# Released under `professor`: `codex plugin marketplace upgrade` refuses a marketplace that changed its name.
CODEX_KEEPS_FAMILY_NAME = {"flights", "harvester"}
AGENT_LABELS = ["Install", "Version", "Runs", "Writes", "Sends", "Check", "Remove"]
DOCS = ["README.md", "INSTALL.md", "UPGRADING.md", "docs/guide/plugins.md"]
HEADING = r"^##+ Install(?: the plugin)?\n\n"
STALE = [
    (re.compile(r"CLAUDE_CODE_ENABLE_FUNCTION_HOOKS"), "names CLAUDE_CODE_ENABLE_FUNCTION_HOOKS, which Claude Code ignores"),
    (re.compile(r"(?:claude |/)plugin marketplace add rezzminator/"), "adds the marketplace in a step of its own"),
]


def listed(root: Path) -> list[tuple[str, Path, bool]]:
    """(plugin, its repository's directory, whether it has a repository of its own); a renamed plugin's shim is left out."""
    path = root / ".claude-plugin/marketplace.json"
    found = []
    try:
        entries = read_json(path)["plugins"]
        names = {entry["name"] for entry in entries}
        for entry in entries:
            name, source = entry["name"], entry["source"]
            if isinstance(source, str):
                found.append((name, root / "plugins" / name, False))
                continue
            repository = source["url"].rstrip("/").rsplit("/", 1)[-1].removesuffix(".git")
            if repository == name:
                found.append((name, root / "plugins" / name, True))
            elif repository not in names:  # a shim names the repository of a plugin listed under its own name
                raise CouldNotLook(f"{path}: {name!r} comes from the repository {repository!r}, which no entry is named")
    except (KeyError, TypeError, AttributeError) as err:
        raise CouldNotLook(f"{path}: an entry without a name or a source: {err!r}") from err
    if not found:
        raise CouldNotLook(f"{path} lists no plugin")
    return found


def command(plugin: str) -> str:
    return f"plugin install {plugin} --marketplace {FAMILY}"


def block(plugin: str, minimum: str) -> str:
    """The install block as a pattern: only the prerequisites and the link to what is sent are the plugin's own."""
    line = re.escape
    return (
        line(f"```sh\nclaude {command(plugin)}\n```\n\n")
        + line(f"Or inside Claude Code: `/{command(plugin)}`. Then start a new chat, or type `/reload-plugins`. It keeps itself up to date.\n\n")
        + line(f"- Needs Claude Code {minimum} or later") + r"(?:, [^\n]+)?\.\n"
        + line(f"- Update by hand: `claude plugin update {plugin}@professor`. Remove: `claude plugin uninstall {plugin}@professor`.\n")
        + r"(?:- Sends nothing\.|"
        + line("- Sends one anonymous install count a day, no prompts or paths; `DO_NOT_TRACK=1` in the environment turns it off ([what it sends](")
        + r"[^)\n]+\)\)\.)(?:\n|\Z)"
    )


def minimum_version(plugin: str, home: Path, script: str) -> tuple[str, list[str]]:
    hooks = home / "hooks"
    if not (hooks / "hooks.json").is_file() or not read_json(hooks / "hooks.json").get("modules") or plugin in MODULE_IS_OPTIONAL:
        return INSTALL_FLAG_MINIMUM, []
    callers = [hooks / "hooks.json", *sorted(p for p in hooks.glob("*.sh") if p.name != "old-claude-code.sh")]
    said = sorted({m for path in callers for m in re.findall(rf'old-claude-code\.sh\\?" {re.escape(plugin)} (\d+\.\d+\.\d+)', read(path))})
    if len(said) != 1:
        return INSTALL_FLAG_MINIMUM, [f"hooks must call old-claude-code.sh with one minimum version, found {said}"]
    if read(hooks / "old-claude-code.sh") != script:
        return said[0], ["hooks/old-claude-code.sh differs from the other plugins' copy"]
    return said[0], []


def check_agents(name: str, text: str, plugin: str, minimum: str) -> list[str]:
    section = re.search(r"^## For agents\n(.*?)(?=^## |\Z)", text, re.M | re.S)
    if not section:
        return [f"{name} has no `## For agents` section"]
    lines = dict(re.findall(r"^- (\w+): (.*)$", section.group(1), re.M))
    broken = [f"{name}: `## For agents` has no `{label}` line" for label in AGENT_LABELS if label not in lines]
    if "Install" in lines and not lines["Install"].startswith(f"`claude {command(plugin)}`"):
        broken.append(f"{name}: `## For agents` installs with another command")
    if "Version" in lines and f" {minimum} or later" not in lines["Version"]:
        broken.append(f"{name}: `## For agents` names another minimum version than {minimum}")
    return broken


def stale(name: str, text: str) -> list[str]:
    return [f"{name} {what}" for pattern, what in STALE if pattern.search(text)]


def check(plugin: str, repo: Path, own_repository: bool, script: str) -> list[str]:
    home = repo / "plugins" / plugin
    minimum, broken = minimum_version(plugin, home, script)
    inner = home / "README.md"
    front = repo / "README.md" if own_repository else inner
    texts = {str(front.relative_to(repo)): read(front)}
    if inner.is_file():
        texts[str(inner.relative_to(repo))] = read(inner)
    for name, text in texts.items():
        if name == str(front.relative_to(repo)) or f"plugin install {plugin}" in text:
            if not re.search(HEADING + block(plugin, minimum), text, re.M):
                broken.append(f"{name} does not open its install heading with the install block for Claude Code {minimum}")
    broken += check_agents(str(front.relative_to(repo)), texts[str(front.relative_to(repo))], plugin, minimum)
    if own_repository:
        texts["llms.txt"] = read(repo / "llms.txt")
        if "README.md#for-agents" not in texts["llms.txt"]:
            broken.append("llms.txt does not point at README.md#for-agents")
        for folder in (".claude-plugin", ".agents/plugins"):
            path = repo / folder / "marketplace.json"
            if folder != ".claude-plugin" and not path.is_file():
                continue
            want = "professor" if folder != ".claude-plugin" and plugin in CODEX_KEEPS_FAMILY_NAME else plugin
            name = read_json(path).get("name")
            if name != want:
                broken.append(f"{folder}/marketplace.json is named {name!r}, not {want!r}")
    for path in sorted((repo / "docs").glob("*.md")):
        texts[f"docs/{path.name}"] = read(path)
    return broken + [row for name, text in texts.items() for row in stale(name, text)]


def main(argv: list[str]) -> int:
    root = Path(argv[1] if len(argv) > 1 else ".").resolve()
    try:
        script = read(root / "plugins/professor/plugins/professor/hooks/old-claude-code.sh")
        rows = [(plugin, check(plugin, repo, own, script)) for plugin, repo, own in listed(root)]
        rows.append(("professor's documents", [row for name in DOCS for row in stale(name, read(root / name))]))
    except CouldNotLook as err:
        print(f"NOT CHECKED: {err}", file=sys.stderr)
        return 2
    for plugin, broken in rows:
        print("\n".join(f"FAIL {plugin}: {rule}" for rule in broken) or f"PASS {plugin}")
    failed = sum(bool(broken) for _, broken in rows)
    print(f"plugin install: {len(rows)} checked, {failed} failed")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
