---
name: pfm
description: Operates the fleet CLI — `pfm` verb map, adopter updates (`pfm doctor --project-updates`, `pfm update adopt|pin|ignore|drop|accept`), `pfm install --yes`, `pfm doctor`, chat MCP; load for any `pfm` verb or question. Not for editing framework files → the `pcm` agent; setting a project up → /pfm:init.
argument-hint: [verb|question]
---

# pfm — the fleet CLI

$ARGUMENTS

`pfm` is the host binary Professor ships: it manages the chat fleet, the host integration, and this project's template baseline. This file is the map; the flags of any verb are `pfm <verb> --help` — never invent one. Template store `{clone}`: the Professor clone `pfm install` links from, `readlink -f ~/.claude/commands/pfm.md` minus `/templates/global/commands/pfm.md` (`~/.professor` unless installed from elsewhere).

With the professor plugin on, bare `/pfm` typed by the person in a Claude Code terminal session opens that plugin's full-window chat menu instead of this command; `/pfm` with an argument runs this command.

For creating, adopting, modifying or checking a workbench, load `/pfm:workbench`.

For moving this chat into a named Herdr space or back to its project space, load `/pfm:space`.

For setting Professor up in a new project, load `/pfm:init`.

## Verb map

Operator verbs:

- ls: list or pick fleet chats (`--killed` for the graveyard, `--menu` the JSON the professor plugin's chat menu reads)
- chat: operate on one chat — new, open, switch, status, last, read, stream, call, ask, watch, capture, keys, recover, name, kill, unkill, end, reload, find, save, branch, history, resolve, schedule, space
- link: name another machine's pfm, reached over SSH — `add [name] {ssh-host} | ls | rename | test | rm | self` (`self`: the name this machine answers to); kept in `{clone}/pfm.config.json` under `links` and `self`
- headless: run Claude or Codex through one isolated process interface (`pfm headless exec`)
- index: refresh the transcript index
- whoami: this chat's own tmux session name
- reap: classify the socket graveyard; `--apply` reclaims it
- archive: move killed chats and old subagent transcripts out of sight, reversibly
- heal: report or repair wedged Codex history projections
- install: wire the self-contained host integration (`--yes` non-interactive)
- uninstall: remove it
- generate: rebuild what install compiles from the source clone — harness prompts, machine agents, the Codex fleet prompt — with no pfm rebuild; `--plan` previews
- update: bare form updates the binary from its source clone; `adopt|pin|ignore|drop|accept` manage this project's template baseline (`pfm doctor --project-updates` reports it)
- init: scaffold project templates once and pin their baselines (`pfm init [dir] [--force]`); `pfm init --render [dir]` fills install-time tokens once from `.professor/manifest.json`
- restart: end every chat, then restart Herdr and every pfm service that was running before, each verified up; a unit found stopped stays stopped, named; `--dry-run` prints the ordered plan and changes nothing
- config: `init | show | validate` machine configuration
- accounts: Claude accounts ranked by limit left, Fable ignored — `--json` for tools, `--best` the account number alone; best is the primary account until one of its windows is full; `prefer <account>` sets the primary; VS Code's Claude follows best, rewritten by the usage hook when it changes
- doctor: fleet database and jail health — exit 0 machine checks clean (`project_updates` rows advisory), 1 warnings, 3 failures
- log: read this home's activity log (`--since --level --chat --cmd --follow`)
- model-cost: the model price table, USD per million tokens (`MODEL_ID | --all | --check`)
- tokens: audit transcripts for where the tokens went (`--codex`, `--opencode`, `--tree SESSION|AGENT`)
- transcript: digest one Claude, Codex or OpenCode transcript — `show | locate | agents`
- theme: Claude Code's theme rendered into tmux, Herdr and VS Code — `status | sync | on | off | list | use | check`
- version: print the pfm version

Wiring verbs (hooks and services call these; you rarely type them): name-sync, statusline, usage-hook, mcp (`ls | serve | <server> enable|disable|serve`).

## Adopter update flow

The blueprint never rewrites a project file after `pfm init`; every upstream change is hand-applied.

1. `pfm doctor --project-updates` — counts `current` pins and `ignored` templates, reports each `UPDATED`, `NEW`, `GONE-UPSTREAM`, `MOVED`, `LOCAL-DELETED` or `DEPRECATED` row, and prints under each `UPDATED` row the upstream commits and diff since its pin (`upstream commits UNAVAILABLE — {why}` when the history cannot be read; the diff still prints). `DEPRECATED` names a project file, pinned or not, or a pin alone, whose rule moved to the machine-global tier (`~/.claude/rules/`), in place of its `GONE-UPSTREAM` row. `KEPT` (a pin kept apart on purpose) and `ACCEPTED` (retired-name hits accepted by a recorded rule) are decisions on record, never review. Its `RETIRED-NAME` section lists project-file references to the retired names in `{clone}/templates/global/retired.json` (`names`), including CURRENT pins; non-CURRENT pins are covered by their report rows, and the baseline ledger and generated engine mirrors are excluded; a name the project defines itself (its own command, agent or skill file) and a match inside a URL are not hits. `UNREADABLE` names a pin, template or file the report or scan could not read, every other row still shown, and ends the report FAILED, exit 3. Every readable text file is scanned in full; a line over 4 MiB ends that file's scan with one `INCOMPLETE` coverage row, prefix hits retained; that gap alone never exits 3, and a report with only such gaps ends INCOMPLETE at exit 0, not clean. It writes nothing: exit 0 for clean or incomplete coverage, 1 for review, 3 for failure. `FAILED — .professor/baseline.json not found` means the install predates scaffolding: run `pfm update adopt [--at REF]` once, then re-run the report.
2. Read each printed diff and `RETIRED-NAME` hit, and decide per file what applies locally; install-time values are never read on update. A pin many releases back is ported commit by commit from the row's commit list (`git -C <blueprint> show <commit> -- templates/<template>`), never by applying the whole diff as a patch.
3. Port what applies through the `pcm` agent, keeping the project's own edits.
4. Close every row with a verb: `pfm update pin <local>...` (or `--all`) once ported (a file it cannot read is named `skipped`, left unpinned, the rest pinned, exit 1); a version kept on purpose is `pfm update pin <local> --keep "<what you did not take, and why>"` (one `UPDATED` file, recorded, shown as `KEPT`; `pfm update pin <local> --unkeep` drops the record once the untaken change is ported); a `RETIRED-NAME` mention that must stay is `pfm update accept <path> --reason "<why>" [--name <name>]` (refused for a path at, under or above a file the scan could not read; `--undo <path> [--name <name>]` reverses); an `INCOMPLETE` row whose unscanned text you reviewed: `pfm update accept <path> --coverage --reason "<why>"` (`--undo <path> --coverage` reverses); a `NEW` template you adopt: `pfm update pin --template <template> <local>`; a `MOVED` file: keep it, move it to the row's new local path, then `pfm update pin --template <new-template> <new-local>` and `pfm update drop <old-local>`; one you will never take: `pfm update ignore <template>...` (`--undo` reverses); a `GONE-UPSTREAM` or `LOCAL-DELETED` file you keep or forget: `pfm update drop <local>...` (a dropped pin's template then reads `NEW`: adopt or `ignore` it); a `DEPRECATED` file: pinned, move any project-only lines into their own rule, delete it and `pfm update drop <local>`; unpinned, delete it; a pin alone, `pfm update drop <local>`.
5. Re-run `pfm doctor --project-updates` until it ends `clean`, exit 0; a session ends only there, and a deferral is one of the recorded verbs above, never an open row.

`pfm update` (bare) advances the source clone to the latest release tag (or `--to vX.Y.Z`), rebuilds and installs the binary, runs `pfm doctor` (rolling back on failure), then prints the same report `pfm doctor --project-updates` prints for this project — start step 2 from there. Plain `pfm doctor` also warns, one `project_updates` row per adopted project a chat on this host ran in or the current directory sits in, about every row still open (`UPDATED`, `NEW`, `GONE-UPSTREAM`, `MOVED`, `LOCAL-DELETED`, `DEPRECATED`, `RETIRED-NAME`, `UNREADABLE`); those rows never change its exit code.

## Codex mirror

engine-sync, the `engine-sync` plugin's binary (on PATH after `pfm install`), is the SINGLE writer of `AGENTS.md`, `.codex/` and `$HOME/.codex/`: `engine-sync codex build [repo-root]` writes them, `engine-sync codex check` gates drift (non-zero names each MISSING, STALE, ORPHANed, or CONFLICTing artifact). Opt-in `"orientation": "native"` in `.claude/engine-sync.json` writes no `AGENTS.md` (retiring one it wrote): Codex reads `CLAUDE.md` through a generated `project_doc_fallback_filenames` fence in `.codex/config.toml`, OpenCode reads it natively, and neither gets `.claude/rules/` or `codex.rootAdapter`. The engine-sync plugin's hooks run both after any Edit/Write to a Claude source; a Bash-driven write bypasses the hook, so run `engine-sync codex build . && engine-sync codex check .` yourself. `engine-sync codex agents` compiles the machine-global agent `.toml` twins. `pfm` has no `codex` or `opencode` verb: either prints one line naming its `engine-sync` successor and exits 2, so port an old script that calls it through `pfm doctor --project-updates`.

## Host integration

`pfm install --yes` stages the host assets and symlinks the machine-global agents, commands, rules and skills from `{clone}`, one link per rule file in `~/.claude/rules/`; `engine-sync global` carries the always-on rules to Codex (an owned block in each Codex home's `AGENTS.md`) and OpenCode (an `instructions` entry); saving a global template IS the deploy. A clean `pfm install --yes` then moves every linked machine's Professor clone to this machine's commit, which must be on origin (a dirty or unpushed remote clone is skipped), rebuilds and installs there, one `link {name}: …` line each; a link's failure never fails this install, and `--skip-links` leaves links untouched. A link whose pfm predates links reads `runs no link protocol … update pfm on {link}`: update pfm there by hand once. `pfm doctor [--verbose]` is the health check to run after an install or update, and the first thing to run when a fleet verb misbehaves. `pfm doctor` runs the own doctor (`libexec/doctor --since T`) of every enabled, installed Professor plugin, one section per plugin; a plugin's WARN or FAIL counts as a pfm doctor warning, never a failure, so a plugin's own health never rolls back `pfm update`.

## Chat: MCP first, shell for the rest

Inside a chat, the `mcp__chat-professor__*` MCP tools are preferred for `call`, `last`, `ls`, `status`, `whoami`, `new`, and `save`. `ask`, `end`, `modal`, `watch`, `stream`, `recover`, and `history` are shell-only `pfm chat` commands. `pfm chat call` refuses `/compact`: pfm never types a compaction. `pfm chat call --to a,b` (or repeated `--to`; MCP `call{targets:[…]}`) broadcasts in parallel, one report per target in the order given, and exits 6 unless every target took it. Exit codes: 0 done · 2 usage · 3 chat dead · 4 no such chat · 5 answer timed out · 6 message not delivered.

A chat on a linked machine is `{link}:{chat}` (`devbox:api-work`) in `ls`, `status`, `last`, `read`, `call`, `ask`, `new`, `open`, `kill` and the MCP tools; `X:Y` is remote only when `X` is a link name, and `{self}:{chat}`, `{self}` this machine's name as the listing's machine column shows it, is the local chat, `call --to` included. `pfm chat ls` leads each row with its machine (this one's self name included) and adds each link's chats in a repo of the same directory name, `--all` every chat; `{link}: unreachable (…)` is a failed read, never no chats. A tool or voice go-between reads `pfm chat ls [--all] --json` in place of the table's columns: one object, `{"chats":[{"machine","name","session","state","presence","dir","lastPrompt","note"}],"failures":[{"machine","error"}]}`, a link it could not list under `failures`, exiting as the table does. A message from another machine carries a reply line naming `{link}:{chat}`: `call` that address to answer. `pfm chat new --name {link}:{name}` without `--cwd` starts in the link's copy of this directory (the same path under its home), else its home.

## Config

`pfm config show` prints the config path (`{clone}/pfm.config.json` by default; `pfm --config PATH` or `PFM_CONFIG` overrides) and every effective key with its source (file or default) — accounts, `claude.systemPrompt` (`production | lean | professor`), `claude.permissionMode`, `mcp.servers.*`, `ask.*`. `pfm config claude [--account N]` prints the resolved Claude launch settings. `pfm config validate` checks the file; `pfm config init [--force]` writes a fresh one.

One file name, `pfm.config.json`, serves two scopes: the machine file `{clone}/pfm.config.json` takes every key, and an optional project file `{project}/pfm.config.json` at the project root (the directory holding `.professor/baseline.json`; a linked git worktree reads its own copy), tracked with the project, layers `envs`, `harnessPrompt` and `claude.settings` per key over the machine file for every Claude, Codex and OpenCode chat pfm opens in the project: `{"harnessPrompt": {"extend": "notes/house-style.md"}, "envs": {"APP_STAGE": "staging"}, "claude": {"settings": {"showThinkingSummaries": false}}}`. Any other key in the project file is ignored with a warning. `pfm init` writes it from `templates/project/pfm.config.json` with every key empty (`envs` `{}`, `harnessPrompt` `null`, `claude.settings` `{}`), so the project overrides nothing until it sets a key, and pins it like every scaffolded file, so a project initialised before it shipped receives it as a `NEW` row of `pfm doctor --project-updates`. A leftover `pfm.settings.json` is not read; `pfm doctor` warns about it. All three keys are optional, `harnessPrompt: null` counting as absent. `harnessPrompt` takes exactly one of `extend` (the engine's fleet prompt, a blank line, then the file) or `replace` (the file alone), a path relative to the root naming a non-empty regular file inside it; a nested workbench's own prompt wins over it. `envs` values are strings, names upper snake starting with a letter; a file setting a variable pfm itself sets (`PFM_*`, `CODEX_HOME`, `CLAUDE_CONFIG_DIR`), in `envs` or `claude.settings.env`, is faulty, and any other variable pfm assigns for the launch keeps pfm's value. `ENGINE_SYNC_DISABLE` in `envs` (comma-separated `codex`, `opencode`) switches those engines' mirrors off for the project: engine-sync's hooks and commands, and pfm's own workbench mirror build and check, leave `AGENTS.md`, `.codex/**` or `.opencode/**` untouched; machine-wide installs ignore it. `claude.settings` is a Claude settings object laid over every Claude chat pfm launches (Codex, OpenCode and `pfm headless exec` ignore it), a JSON object whose `hooks` and `env`, when present, are objects, `null` counting as absent; layers stack pfm's shipped launch defaults (`pfm config claude` lists them) < pfm's computed `--settings` < the machine file's `claude.settings` < the project file's `claude.settings` < a `--settings` the caller types, each key replaced whole except `env`, merged per variable with the later layer winning, and `hooks`, joined per event in that order. The machine keys `claude.webSearchesPerSession`, `claude.autoCompactWindow`, `claude.helperModel`, `claude.tmuxTruecolor`, `claude.nativeCursor`, `claude.maxSubagentSpawnDepth`, `claude.maxConcurrentSubagents` and `claude.cleanupPeriodDays` are retired: set the matching `claude.settings` entry instead (`cleanupPeriodDays`, or the `env` variable such as `CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION`). A faulty file never blocks a launch: the chat opens without the settings, and a warning names the fault.
