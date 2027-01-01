# engine-guard

`engine-guard` is the guard every Codex and OpenCode chat runs, main loop and every role alike, `gitter` included: it denies every git write of a shell command but a clone into a new folder outside every git repository, with one allowance: a Codex main chat runs the committed, unchanged worktree script, the machine-global `~/.claude/scripts/worktree.sh` or the repository's own `.claude/scripts/worktree.sh`, every verb, as a Claude main chat does. Otherwise only Claude writes git, under [git-guard](git-guard.md). Body: `pfm/internal/hookentry/engine_guard.go` (`EngineGuard`), run as `pfm internal engine-guard --engine codex|opencode` (the `engine-guard` branch of `runInternal`, `pfm/cmd/pfm/main.go`).

Decisions live in this file. A change lands here first, then in the code, then in every surface under [Surfaces that stay in sync](#surfaces-that-stay-in-sync).

## Contents

- [Why](#why)
- [Where it runs](#where-it-runs)
- [What it judges](#what-it-judges)
- [What it denies](#what-it-denies)
- [How it fails](#how-it-fails)
- [Named gaps](#named-gaps)
- [Tests](#tests)
- [Surfaces that stay in sync](#surfaces-that-stay-in-sync)

## Why

Neither engine carries a Claude hook, and a prose rule ("only gitter writes git") alone does not hold a chat. One guard over each engine's own tool-call hook closes that door without a second set of rules: git writes are Claude's alone, on every engine, and a denial tells the caller to return the change to the user.

## Where it runs

| Engine | Carrier | Installed by |
| --- | --- | --- |
| Codex | one `PreToolUse` handler, matcher `Bash`, timeout 10 s (`codexEngineGuardTimeoutSeconds`), command `{home}/.local/bin/pfm internal engine-guard --engine codex`, in every Codex home's `hooks.json` (`codexEngineGuardHook`, `pfm/internal/installer/codex_hooks.go`) | `pfm install`: ledger-recorded, trust-recorded like the other pfm handlers, its timeout rewritten when it differs and an owned handler under another matcher replaced; the Codex probe expects it ([hooks.md](hooks.md#codex-hooksjson)) |
| OpenCode | the plugin `pfm-engine-guard.js` in the `plugins/` directory beside the configured OpenCode config path as written, the directory OpenCode scans even when the config file is a symlink (`wireOpenCodePlugins`, `pfm/internal/installer/opencode_plugins.go`; body `pfm/internal/workbench/opencode_engine_guard_plugin.js`, staged with the absolute `{home}/.local/bin/pfm`) | `pfm install` stages or refreshes it and `pfm uninstall` removes it (`wireOpenCodePlugins` runs in both modes); `pfm doctor` reports it MISSING, STALE or UNREADABLE (`probeOpenCodePlugins`); every OpenCode chat on the host loads it at its start, launched by pfm or not, so one already running is judged only after a restart |

The Codex handler and the OpenCode plugin judge the main chat and every role alike. The OpenCode plugin judges in `tool.execute.before`, ahead of OpenCode's permission prompt, for the tool `bash` alone; it pipes `{"tool_name","tool_input","cwd"}` to the entry with a 10 s timeout and throws the deny reason, which OpenCode hands the model as the tool's error. `--engine` takes `codex` or `opencode` alone; any other value or shape exits 2 with usage.

## What it judges

| Engine | Tool | Read as |
| --- | --- | --- |
| Codex | `Bash` | a shell command, `tool_input.command` |
| OpenCode | `bash` | a shell command, `tool_input.command`; `tool_input.workdir` joins the cwd |

Any other tool name is allowed unread (`engineGuardShells`). No `agent_type` exempts a caller.

## What it denies

**Every git write**, by git-guard's own judge in engine mode (`engineGuardGit`, `gitGuardCheck`), which reads a command the way [git-guard.md](git-guard.md#how-it-reads-a-command) says, a literal `bash -c` string and an `eval` included:

- The same parts git-guard blocks ([git-guard.md](git-guard.md#what-it-blocks)): `worktree`, `remote` and `submodule` by their read lists, a `submodule foreach` by the command it runs, `git reflog` past `show` and `exists`, and every subcommand neither judged by its arguments nor listed as a read in `engineGuardGitReads` (`bisect`, `sparse-checkout`, `init`, an alias).
- A whole `git stash`: only `list` and `show` pass.
- Every run of a worktree script but a Codex main chat's. A Codex hook call is a main chat when the rollout at its `transcript_path` opens with a `session_meta` read as a user thread whose id is the hook's `session_id`, and that chat runs the script under git-guard's own conditions ([git-guard.md](git-guard.md#who-is-exempt)); every Codex sub-agent, any unread or unmatched rollout, and all of OpenCode stay denied.

Git reads stay open: `status`, `log`, `diff`, `show`, `blame`, `ls-files`. One message names every denied part and the ban (`engineGuardGitBan`): "Codex and OpenCode never write git: only Claude does", ending with "return the change to the user". It names no `gitter`, since no git writer runs on these engines. The deny is the `PreToolUse` `permissionDecision` `deny` object every pfm guard writes.

## How it fails

- **Payload unreadable or undecodable, or empty:** one `pfm internal engine-guard: … (fail-open)` stderr line, the call allowed.
- **The parser itself errors:** fail-open the same way.
- **A command it cannot read that mentions git** (a part that does not parse, a `-c` string or `eval` it cannot know, a parse bound): denied as git-guard denies it ([git-guard.md](git-guard.md#how-it-fails)). One that does not mention git is allowed.
- **The pfm binary missing, or the guard failing or timing out:** the call runs unjudged. Codex treats a failed hook as no hook; the OpenCode plugin logs `engine guard did not run (fail-open)` and returns.
- **The deny cannot be written:** stderr line and exit 1.

## Named gaps

The gaps of the shared reading are git-guard's ([git-guard.md](git-guard.md#named-gaps)). These weigh more here, where nothing else stands between the chat and git:

- **Code the command line does not hold as shell text.** Only the typed command, a `-c` string and an `eval` are read. Git run from a heredoc fed to a shell (`bash <<EOF`), a script file, whoever wrote it and when, a pipe into a shell (`echo … | bash`) or interpreter code (`python -c`, `node -e`) passes.
- **Writes into `.git/`.** The guard judges git commands, so a redirect or an edit tool that writes a file under `.git/` passes.
- **Codex MCP tools.** The handler's matcher covers `Bash` alone, so an MCP tool that writes git state is not seen.
- **Interactive programs.** A program driven through `write_stdin` after it started (a shell, an editor, an interpreter) is judged only at its start; what is typed into it later is never a hook call.
- **Compiled binaries and build tools.** A program that runs git from inside its own code (`make`, `go run`, a compiled tool) is read as a plain program.
- **Fail-open.** A guard that does not run (a missing or failing binary, a timeout) allows the call.

## Tests

- Unit: `pfm/internal/hookentry/engine_guard_test.go` (`TestEngineGuardGit`, `TestEngineGuardJudgesOnlyTheShellsGit`, `TestEngineGuardEngineFlag`) and `engine_guard_codex_test.go` (`TestEngineGuardCodexMainChatRunsTheCommittedWorktreeScript`).
- Install: `pfm/internal/installer/expected_hooks_test.go` (`TestUpdateCodexHooksReplacesTheGuardsFormerMatcher`), the Codex rows of `hook_probe_test.go`, and `opencode_plugins_test.go` (`TestOpenCodePluginsRoundTrip`).
- Plugin: `pfm/internal/workbench/opencode_herdr_jail_test.go` (`TestOpenCodeEngineGuardPlugin`), the plugin run against a recording pfm.
- Journey: `pfm/journey/step_guards_codex_test.go` — in a Codex chat, `git commit` is denied and `git status --short` passes.

## Surfaces that stay in sync

- [hooks.md](hooks.md) — the Codex and OpenCode rows, the count table and the Codex probe's expected handlers.
- `pfm/internal/installer/codex_hooks.go`, `codex_hooks_herdr.go`, `settings_ownership.go` — the handler, its ledger and trust.
- `pfm/internal/installer/opencode_plugins.go`, `pfm/internal/workbench/opencode_herdr.go` — the plugin's staging.
- `templates/global/engine-sync.json`, `.claude/engine-sync.json` — what Codex and OpenCode are told about the ban (`codex.rootAdapter`, both agent preambles, `opencode.permission`).
- `pfm/harness-prompts/codex/professor.md`, `pfm/harness-prompts/opencode/professor.md` — the same rule in each engine's fleet prompt.
- `docs/dev/pfm-surface.md` — the `internal` row.
