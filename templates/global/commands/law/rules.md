---
name: law:rules
description: MANDATORY — load before writing or editing a rule file (`.claude/rules/**`, `~/.claude/rules/**`); `check [path…]` certifies each (APPROVED/REJECTED), `write <path>` drafts or restructures one. Prose → /law:prompt; CLAUDE.md → /law:claude-md.
argument-hint: "[check [path…] | write <path>]"
---

# Rule File Law

A rule file is a prompt the harness injects unasked. Always-on (no `paths:`) reaches every agent, sub-agents included, every turn, so the whole fleet pays each word; path-scoped (`paths:`) loads once per agent, on a Read, Write, Edit or plain shell read of a matching file (§ Placing a rule from a design). `visible-to:`, read by the professor plugin, narrows either class to the loops it names: `main` = the main chat, any other name an agent type, `*` globs; `include` keeps, `exclude` drops; with `paths:`, a loop gets the rule only when both admit it. Without the professor plugin installed the key is inert and the rule reaches every loop; Codex and OpenCode ignore it. `paths` and `visible-to` are the only frontmatter keys read, and YAML that does not parse loads the rule always-on, silently. `/law:prompt` governs each line; this law governs the file's concern, class and shape. Engine delivery and probe evidence: `docs/design/rules/rules.md` in the Professor clone (`readlink -f ~/.claude/commands/law/rules.md`, four directories up).

## The spine

```
---
paths:
  - "{glob}"
visible-to:
  include: ["{loop}"]
---

# {the law, stated as a claim}

{one sentence: whom it binds, the exception; at most one cost clause}

1. {law, in workflow order}
2. …
```

- Frontmatter holds `paths:` (a path-scoped rule), `visible-to:` (a rule binding only certain loops), both or neither: `paths:` a YAML list, `visible-to:` a map of `include` and `exclude` lists, every glob and loop name double-quoted (an unquoted `*` opens a YAML alias, the parse fails, the rule goes always-on).
- A glob matches the path relative to the session's project root: `**/` matches zero or more directories, dot directories included, so a rule of a repository also edited nested inside another (a submodule) prefixes every glob with it. A `~/` glob never matches, and a user rule never fires on a file outside the project.
- H1 states the law (`Only gitter writes git`), never a topic (`Git`).
- The binding sentence names whom the rule binds and what everyone else does: wherever `visible-to` is inert, every loop its class reaches reads it.
- The core is one list: numbered when its items run in order, bulleted otherwise. No `##`, nothing after the list.
- A rule holding a single law is that one item alone: no H1, no binding sentence; the item names whom it binds.

## One file per concern

- A concern's every law and its workflow order live in one rule file: never split across files, never restated in a second file, a `CLAUDE.md` or a co-loaded prompt.
- Rules sharing a trigger or an owner merge into one file.
- A path-scoped rule is its own file: its `paths:` is its scope.
- A law on certain files stays path-scoped although most shell commands do not load it, carried by its guard and its pointer line (§ Placing a rule from a design); it goes always-on only where no check can hold it and one missed write costs more than every loop paying its words.
- Class by reach: binds every agent in every session → always-on; binds work on certain files → path-scoped; binds only certain loops → either class plus `visible-to`; one task's procedure → a command or skill; one project's convention → that project's `CLAUDE.md`, or its `.claude/rules/` where it binds certain files.
- A hook-enforced invariant keeps one item naming the route the hook permits, and the rule says it is the guard where the hook is absent.

## Placing a rule from a design

Binds every command or chat that designs a rule for a project.

Claude Code alone loads a path-scoped rule on Read, Write or Edit of a matching file, and on a shell command that is nothing but plain reads (`sed -n 1,80p path`). A leading `cd` to another directory or a pipe blocks it, and a grep, script or shell write (`sed -i`, a redirect) almost never loads it, so about four writers in five start without it (`docs/design/rules/rules.md` § Reach, measured). Where engine-sync's rule hook runs, any shell command naming a matching file delivers it, and only a path the command does not show misses it. So a rule has three carriers:

- Rule file: the law's full text, held here alone.
- Guard: the check, lint or hook that fails a violation. It ends a habit where a sentence only bends it, holds exactly what it matches, and each exception it grants keeps the habit alive. Its failure message is the one text every writer meets, so it says what to write instead and names the rule's path.
- Pointer line: `Before writing {files}: read {rule path}`, which works in any command shape since the writer reads the rule file itself, in the text writers load before the work: the orientation file, a child project's its own.

A line no check can hold is marked in the rule as held by review alone; a writer the rule did not load for meets it only through the pointer line.

- When: in this run, once the rule's right call exists, shown by its own example compiling or running in a scratch copy. Until then, or while the brief forbids project edits, the finished rule waits in the design's output, and the build order places it in the change that builds the last thing it names: a rule naming a missing door misleads every agent. A placed rule names only what exists: a line whose mechanism is missing, the guard's included, stays out, and the build step that adds the mechanism adds the line.
- Who: the `pcm` agent where one is registered, since its guard refuses every other writer; a run that cannot dispatch it returns the rule and its pointer line as the caller's next step; elsewhere, by hand.
- Merge: a rule or orientation line already governing the concern is merged into the rule, never left beside it.

The designing command runs two checks before its reply, each printing the three-state line of `/design:codebase` § Protocol:

- `rule`: in each placed rule, every path, symbol and command exists, its example compiles or runs, the guard fails a violation planted in a scratch copy (plain files, git reading them through `GIT_DIR` and `GIT_WORK_TREE`, never a new repository) with a message saying what to write instead and naming the rule's path, the pointer line is in its file, and `/law:rules check` approves — FAIL lists each; ERROR when a rule the reply calls placed, or its pointer's file, cannot be read, or its guard did not run. A placed rule whose guard, or that guard's message, is still to be built prints PASS with `no guard` and its build step; one no check can hold, PASS with `review only`; a waiting rule, PASS with `waiting` and what it waits for; no rule designed, PASS with its `none — <reason>` line, ERROR without one.
- `globs`: every glob of every rule matches a tracked file (`git ls-files -- ':(glob)<glob>'`) — FAIL lists the empty globs; ERROR when git listed nothing. A glob of a planned path is listed as planned.

## Words

- Aggressively compact: one law per bullet, one step per numbered item, the fewest words that keep it, a precise word over a phrase (`/law:prompt` § Compact aggressively).
- Impact by naming: the agent, tool, command, path or flag to use; a definition inline as `{term} = {meaning}`; an example only where it pins behavior (`no rm -rf "$DIR"`).
- Engine-neutral: a Claude mechanism is named with what holds on an engine without it.
- The always-on global set stays within 13,312 bytes (`engine-sync doctor --machine` reports `GLOBAL-BUDGET`).

## Modes

- No argument: the law above, applied while writing.
- `check [path…]`: read-only; no path means every `.md` under the project's `.claude/rules/` and `~/.claude/rules/`, symlinks resolved. Emit `APPROVED: {path}`, `REJECTED: {path} — checks {n,…}` with each failure in one line, or `UNREAD: {path} — {error}`; only a file read earns a verdict.
- `write <path>`: the steps below, to the law.

Checks:

1. Frontmatter: a key other than `paths` and `visible-to`; a `visible-to` key other than `include` and `exclude`; an unquoted glob or loop name; a `~/` glob; YAML that does not parse (`python3 -c 'import sys,yaml; yaml.safe_load(open(sys.argv[1]).read().split("---")[1])' {path}`).
2. Concern: two concerns in one file; a law of its concern held in another rule file, a `CLAUDE.md` or a co-loaded prompt (grep the concern's key nouns across both rule directories and every `CLAUDE.md` on the path).
3. Class: always-on while it binds only work on certain files, save the always-on case of § One file per concern, or path-scoped while it binds regardless of files; a rule binding only certain loops without `visible-to`; a one-task procedure; a one-project convention in `~/.claude/rules/`.
4. Spine: an H1 naming a topic; a multi-law rule missing its H1 or binding sentence, or a single-law rule carrying either; a core not one list; ordered items bulleted or unordered items numbered; a `##` or text after the list.
5. Words: a bullet holding two laws or a numbered item two steps; a phrase where one word carries it; rationale past one cost clause; a directive naming no tool, path, command or threshold; a date, an incident, "now / no longer".
6. Truth: an agent, command, hook or path it names that does not exist where it binds.
7. Budget: the always-on global set over 13,312 bytes.
8. Prose: the `/law:prompt` pre-commit self-check fails.
9. Carriers: a project's path-scoped rule that neither names a guard nor has a pointer line (grep its file name in the orientation files).

Write steps:

1. Name the concern: its trigger and whom it binds; grep both rule directories and every `CLAUDE.md` for its key nouns; an existing home takes the edit, and rules sharing its trigger or owner merge in.
2. Pick the class; for path-scoped, write the globs project-relative and quoted.
3. Draft the spine, items in workflow order.
4. Compact until neither `/law:prompt` pass fires.
5. For a project's path-scoped rule, name its guard and write its pointer line (§ Placing a rule from a design).
6. Run `check`; report the byte change, each merge and each cut in one line.
