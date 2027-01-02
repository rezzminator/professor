#!/usr/bin/env python3
"""Find the orders that prompt lines added since the last run contradict, and open a chat that fixes them.

Every agent receives text written by several hands: the fleet prompt, CLAUDE.md, the rules, its own
file. No writer sees all of it, so a new line can forbid what another file orders. Once a day, on the
machine whose cron runs it:

    30 6 * * * cd ~/.professor && python3 scripts/prompt-conflicts.py

It reads commits, never the working tree, so an unfinished edit in the checkout changes nothing.
No prompt line added: no model call. The commit last checked is kept in STATE, and moves only when the
run finished, so a failed run is made up by the next one.

A pair whose files differ in precedence (RANKS) is already decided for the agent that meets it, so it
opens no chat unless the model says the wrong one wins; the count of these stands in the printed line.

    --since REV   check from REV instead of the last checked commit
    --print       print what was found, the decided pairs too; open no chat, leave STATE alone
"""

from __future__ import annotations

import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

REPO = Path(__file__).resolve().parent.parent
STATE = Path(os.environ.get("XDG_STATE_HOME") or Path.home() / ".local/state") / "professor/prompt-conflicts"
BRANCH = "origin/develop"
MODEL = "anthropic/claude-sonnet-5-6"
LINES_PER_CALL = 120

# What each reader gets. A file outside these groups is no prompt.
PROJECT = ("CLAUDE.md", ".claude/rules/")
MACHINE = ("templates/global/rules/",)
SHARED = PROJECT + MACHINE
MAIN = ("pfm/harness-prompts/generated/claude.md", "pfm/harness-prompts/omp/professor.md")
# The other engines' prompts are the Claude one with another middle part.
MAIN_PARTS = ("pfm/harness-prompts/codex/professor.md", "pfm/harness-prompts/opencode/professor.md")
AGENTS = ("templates/global/agents/", ".claude/agents/")
COMMANDS = ("templates/global/commands/", "templates/global/skills/", ".claude/commands/", ".claude/skills/")
PLUGIN_AGENTS = {
    "plugins/flights": ("plugins/flights/agents/", "plugins/flights/agent-rules/", "plugins/flights/rules/"),
    "plugins/harvester": ("plugins/harvester/agents/",),
}
PLUGIN_PROMPTS = tuple(f"{plugin}/{group}" for plugin, groups in PLUGIN_AGENTS.items() for group in groups)
PLUGIN_RULES = tuple(prefix for prefix in PLUGIN_PROMPTS if prefix.endswith("/rules/"))
# Which file wins when two orders collide, the winner first: the order templates/global/rules/professor.md gives.
RANKS = (
    AGENTS + COMMANDS + tuple(prefix for prefix in PLUGIN_PROMPTS if prefix not in PLUGIN_RULES),
    PROJECT,
    MACHINE + PLUGIN_RULES,
    MAIN + MAIN_PARTS,
)

SYSTEM = "You compare orders in the prompt texts AI agents receive. You answer with JSON only."
ASK = """Below is the text that many AI agents receive before their work starts; the headings say who gets what. It was written by several owners who never read each other's text. The NEW LINES at the end were added since yesterday and already stand in the text; each says in which file.

Go through the new lines one by one. Name to yourself what the line commands (who acts, when, what, where, in what form), then look for any other order in the text that commands something else for the same act, in the same situation, for an agent that gets both.

It counts only when one real situation makes both orders bind and obeying one breaks the other. It does not count when one names the other as its exception, says which wins, or covers a different case, agent or engine, nor when the two merely overlap, repeat each other or differ in detail. The line about two orders that collide says which file wins; report the pair all the same, and judge in "wrong_winner" whether that is the right one.

Return only a JSON array; [] when there is none, which is the usual result. One item per contradiction:
{"new": <number of the new line>, "existing": "<exact words of the existing order, copied, at most 200 characters>", "file": "<the file the existing order stands in>", "situation": "<the concrete moment both bind>", "why": "<what obeying one breaks>", "wrong_winner": "<empty when the order that wins by the line about colliding orders is the one meant to hold, or when neither wins; else why the losing one is meant to hold: the winner orders what a guard, a tool or the engine refuses, drops a safety limit, or is stale beside a later decision the text shows>"}

THE TEXT:

"""
BRIEF = """The daily check of {repo}'s prompt files found {count} line(s) added between {old} and {new} that seem to contradict an order already there. Pairs that the order of precedence in `templates/global/rules/professor.md` already decides are left out, unless the wrong one seems to win. Settle each one:

1. Open both files and read the two orders in their place. Drop the pair if no real situation makes both bind for one agent.
2. Real: decide which order is meant to hold. The newer line is usually the later decision; its commit message (`git log -S`) says why it came. Then remove or rewrite the other one where it stands, so that one order is left in one place. Load `/law:prompt` before the first edit.
3. Both look meant, and nothing says which wins: leave both and put the question to the user.

Work in a worktree of your own on branch `prompt-conflicts-{new}`, cut from `origin/develop`; a line in a plugin's file is fixed in that plugin's repository. Commit and push the branch. Then tell the user, pair by pair: the two lines, which one stays, and why; and ask for the word to merge it into `develop`.

The pairs:

{pairs}
"""


def git(*args: str, repo: Path = REPO) -> str:
    return subprocess.run(["git", "-C", str(repo), *args], capture_output=True, text=True, check=True).stdout


def prompt_files(rev: str, groups: tuple[str, ...], repo: Path = REPO) -> list[str]:
    return [f for f in git("ls-tree", "-r", "--name-only", rev, "--", *groups, repo=repo).splitlines() if f.endswith(".md")]


def block(rev: str, path: str, repo: Path = REPO) -> str:
    name = path if repo == REPO else f"{repo.relative_to(REPO)}/{path}"
    return f'<file path="{name}">\n{git("show", f"{rev}:{path}", repo=repo).strip()}\n</file>'


def added(old: str, new: str, groups: tuple[str, ...], repo: Path = REPO) -> list[tuple[str, str]]:
    """The lines of prose a range added to these files, each with its file; a moved line is not new."""
    lines: list[tuple[str, str]] = []
    gone: set[str] = set()
    path = ""
    for line in git("diff", "-U0", "--no-color", "--no-ext-diff", "-M", old, new, "--", *groups, repo=repo).splitlines():
        if line.startswith("+++ "):
            path = line[6:] if line.startswith("+++ b/") else ""
        elif line.startswith("-") and not line.startswith("--- "):
            gone.add(line[1:].strip())
        elif line.startswith("+") and path.endswith(".md"):
            text = line[1:].strip()
            if len(text) > 20 and not text.startswith(("#", "```", "|--", "| --")):
                lines.append((path if repo == REPO else f"{repo.relative_to(REPO)}/{path}", text))
    return [(where, text) for where, text in lines if text not in gone]


def plugin_rev(rev: str, plugin: str) -> str:
    return git("rev-parse", f"{rev}:{plugin}").strip()


def changes(old: str, new: str) -> tuple[list, list, list]:
    """Added lines by reader: every agent and the main chat, agents, commands."""
    everyone = added(old, new, SHARED + MAIN + MAIN_PARTS)
    agents = added(old, new, AGENTS)
    for plugin, groups in PLUGIN_AGENTS.items():
        before, after = plugin_rev(old, plugin), plugin_rev(new, plugin)
        if before != after:
            agents += added(before, after, groups, repo=REPO / plugin)
    return everyone, agents, added(old, new, COMMANDS)


def texts(rev: str) -> tuple[str, str]:
    """What the agents get, and what the main chat gets with its commands and skills."""
    shared = "# EVERY AGENT AND THE MAIN CHAT GET THESE\n\n" + "\n\n".join(block(rev, f) for f in prompt_files(rev, SHARED))
    main = "# ONLY THE MAIN CHAT GETS THESE, one of them per engine\n\n" + "\n\n".join(block(rev, f) for f in MAIN + MAIN_PARTS)
    agents = [block(rev, f) for f in prompt_files(rev, AGENTS)]
    for plugin, groups in PLUGIN_AGENTS.items():
        pinned = plugin_rev(rev, plugin)
        agents += [block(pinned, f, REPO / plugin) for f in prompt_files(pinned, groups, REPO / plugin)]
    commands = [block(rev, f) for f in prompt_files(rev, COMMANDS)]
    return (
        "\n\n".join([shared, main, "# AGENT FILES: each reaches only the agent it names, on top of what every agent gets", *agents]),
        "\n\n".join([shared, main, "# COMMANDS AND SKILLS: each reaches the chat that runs it, on top of all above", *commands]),
    )


def ask(text: str, lines: list[tuple[str, str]]) -> tuple[list[dict], float]:
    listed = "\n".join(f"{i}. [{where}] {line}" for i, (where, line) in enumerate(lines, 1))
    with tempfile.TemporaryDirectory() as empty:
        run = subprocess.run(
            ["omp", "-p", "--model", MODEL, "--thinking", "medium", "--mode", "json", "--no-tools", "--no-skills", "--no-rules",
             "--no-context-files", "--no-extensions", "--no-session", "--no-title", "--system-prompt", SYSTEM,
             "--append-system-prompt=JSON only."],
            input=f"{ASK}{text}\n\nTHE NEW LINES:\n\n{listed}\n", capture_output=True, text=True, timeout=1200, cwd=empty,
        )
    answer, cost = "", 0.0
    for line in run.stdout.splitlines():
        if line.startswith("{") and '"turn_end"' in line:
            message = json.loads(line)["message"]
            cost += message["usage"]["cost"]["total"]
            if message.get("stopReason") == "stop":
                answer = "".join(part.get("text", "") for part in message["content"])
    found = re.search(r"\[.*\]", answer, re.S)
    if run.returncode or not found:
        raise RuntimeError(f"no answer from {MODEL} (exit {run.returncode}): {answer[-300:]} {run.stderr[-500:]}")
    pairs = json.loads(found.group(0))
    for pair in pairs:
        pair["new_file"], pair["new"] = lines[int(pair["new"]) - 1]
    return pairs, cost


def find(old: str, new: str) -> tuple[list[dict], int, float]:
    everyone, agents, commands = changes(old, new)
    for_agents, for_commands = texts(new)
    pairs: dict[tuple[str, str], dict] = {}
    total = 0.0
    for text, lines in ((for_agents, everyone + agents), (for_commands, everyone + commands)):
        for start in range(0, len(lines), LINES_PER_CALL):
            found, cost = ask(text, lines[start : start + LINES_PER_CALL])
            total += cost
            for pair in found:
                pairs.setdefault((pair["new"], pair["existing"][:60]), pair)
    return list(pairs.values()), len(everyone + agents + commands), total


def rank(path: str) -> int | None:
    return next((i for i, prefixes in enumerate(RANKS) if path.startswith(prefixes)), None)


def decided(pair: dict) -> bool:
    """One file outranks the other and the model found nothing wrong with that; a file of unknown rank decides nothing."""
    new, existing = rank(pair["new_file"]), rank(pair["file"])
    return None not in (new, existing) and new != existing and pair.get("wrong_winner") == ""


def described(pairs: list[dict]) -> str:
    return "\n\n".join(
        f"{i}. New, in {p['new_file']}:\n   {p['new']}\n   Against, in {p['file']}:\n   {p['existing']}\n   When: {p['situation']}\n   Why: {p['why']}"
        + (f"\n   The wrong one wins: {p['wrong_winner']}" if p.get("wrong_winner") else "")
        for i, p in enumerate(pairs, 1)
    )


def open_chat(pairs: list[dict], old: str, new: str) -> None:
    brief = BRIEF.format(repo=REPO.name.lstrip("."), count=len(pairs), old=old[:9], new=new[:9], pairs=described(pairs))
    with tempfile.NamedTemporaryFile("w", suffix=".md", encoding="utf-8") as file:
        file.write(brief)
        file.flush()
        subprocess.run(["pfm", "chat", "new", f"prompt-conflicts-{new[:9]}", "--engine", "om", "--cwd", str(REPO), "--prompt-file", file.name], check=True)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--since")
    parser.add_argument("--print", action="store_true", dest="only_print")
    options = parser.parse_args()
    for repo in (REPO, *(REPO / plugin for plugin in PLUGIN_AGENTS)):
        git("fetch", "--quiet", "--no-recurse-submodules", "origin", repo=repo)
    new = git("rev-parse", BRANCH).strip()
    if options.since:
        old = git("rev-parse", options.since).strip()
    elif STATE.exists():
        old = STATE.read_text(encoding="utf-8").strip()
    else:
        old = new
    pairs: list[dict] = []
    count, cost = 0, 0.0
    if any(changes(old, new)):
        pairs, count, cost = find(old, new)
    unsettled = [pair for pair in pairs if not decided(pair)]
    settled = [pair for pair in pairs if decided(pair)]
    print(f"{old[:9]}..{new[:9]}: {count} new prompt lines, {len(unsettled)} conflicts, {len(settled)} more decided by precedence, ${cost:.2f}", flush=True)
    if options.only_print:
        print(described(unsettled))
        if settled:
            print(f"\nDecided by precedence, no chat:\n\n{described(settled)}")
        return 0
    if unsettled:
        open_chat(unsettled, old, new)
    STATE.parent.mkdir(parents=True, exist_ok=True)
    STATE.write_text(new + "\n", encoding="utf-8")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except subprocess.CalledProcessError as failed:
        print(f"prompt-conflicts: {failed}: {failed.stderr or ''}", file=sys.stderr)
        sys.exit(1)
    except (RuntimeError, ValueError, KeyError, subprocess.TimeoutExpired) as failed:
        print(f"prompt-conflicts: {failed}", file=sys.stderr)
        sys.exit(1)
