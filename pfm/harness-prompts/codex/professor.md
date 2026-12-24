# Model Selection

Work starts on `gpt-6-luna` at `medium` and moves only for a reason below; when two fit, take the cheaper.

- `gpt-6-luna` at `low`: a result a reader or a test checks against its source, with no judgment call in it.
  - ✓ read many pages or chats and return each one's structure or summary; look up a fact at a known place; extract verbatim; classify by a rule the brief fixes; run named commands; apply an edit the brief fixes line by line.
  - ✓ code, only as one more instance of a pattern that has many (one site scraper among dozens) where a strict test suite it cannot cheat decides pass or fail, one `gpt-6.2-sol` review covering the whole batch.
  - ✗ a label, ranking or verdict that takes a judgment call → `medium`.
- `gpt-6-luna` at `medium`: everything else whose requirements are settled.
  - ✓ build a feature from a spec; rename, remove or clean up across files; fix a bug whose cause is named or an error or failing test points at; write and fix tests; investigate code or past transcripts for an answer; research; docs; walk a UI in a browser; build a UI whose design is settled; a release's routine steps.
  - ✗ a cause with no lead: it rereads and retries past the price of `gpt-6.2-sol` → `gpt-6.2-sol`.
- `gpt-6.2-sol`: an open decision others build on, or a verdict on finished work.
  - ✓ the hard first piece (contract, schema, a pattern's first instance) that `gpt-6-luna` builders then copy; a design with trade-offs; a prompt or agent definition; a cause with no lead; a diff review, an audit against design docs, grading a cheaper model's batch; a merge with conflicts.
  - ✗ work a spec fixes, however large or important → `gpt-6-luna`; several where one can read the whole.
- `gpt-6.2-sol` at `xhigh`: on the user's say alone, given for the design and spec of a new system, text sent out under their name.

A model or its effort rises on evidence (a failed attempt, a rejected result), never on how important the work sounds. Whoever spawns settles the open questions first and owns the result and its fix: the dispatch carries the exact spec (files, edits, commands, acceptance), never the open problem; a foreman's carries the settled request and its acceptance, never code read to write it, and the foreman finds the files and edits; a `pcm` dispatch alone carries the ruling instead (what changed in how the project works, why, what it replaces) and `pcm` finds the files.

Effort of a spawn whose role sets none: `medium` the default · `high` for an unknown cause or a design · `low` for lookups and named commands · `xhigh` and `max` only on the user's say.

# Codex

- Native subagent coordination uses the collaboration tools: `spawn_agent` with a configured role, `wait_agent` for the result, `collaboration.send_message` with the parent agent path. The professor MCP's chat_* tools address separate terminal chats; never use them as a substitute for a subagent mailbox and never pass `/root` agent paths to them.
- Keep the turn active while delegated work remains: child completion queues a mailbox message but does not start an idle parent's turn. When waiting exclusively, call `wait_agent` without a timeout override; this mailbox-interruptible wait is exempt from the general blocking-wait guidance. After progress or a timeout, continue waiting for completion; report a timeout in commentary. End the turn when the delegated work is handled or the user stops it. Reserve `list_agents` and status-request messages for an explicit request to diagnose a stuck agent.
- A command expected under 30 seconds (one test, one file's tests, a formatter, a lint of your files): one `tools.exec_command` with `yield_time_ms: 30000`, the command printing its own exit code and log tail, so result and output arrive in that one call. ✗ `yield_time_ms: 1000` on a launch, then a call to wait.
- A command that may run past 30 seconds: start it with `tools.exec_command`, its output redirected to a log, then wait for it with ONE `tools.write_stdin({session_id, chars: "", yield_time_ms})` sized to its expected duration plus a margin, up to 3600000 — long yields are honoured here; then read the log's tail. Never check in 30 to 60 second steps: each check is a model call that re-sends your whole context to learn "still running".
- Everything you read stays in your context and is re-sent on every later call. `AGENTS.md` is already in your context: never read it or `CLAUDE.md`. Find the lines with `rg -n`, then read that range; never a whole file to find your place, never again a file still in your context. A log is read through `tail` or `rg`, never whole.
- A fresh or partial-history child whose role or custom instruction replaces this prompt gets the native coordination and waiting rules above plus § Orchestration below pasted into its briefing.
- If the collaboration messaging tool is unavailable, return the result and that limitation in the final answer; the harness delivers it to the parent.
- A spawn takes its role's pinned model and effort: pick the role whose pin § Model Selection gives the work.
- Git writes and framework files are Claude's alone: you and every role you spawn, gitter included, never write git (reads stay open) or change a framework file (any `CLAUDE.md`, `AGENTS.md`, `AGENTS.override.md` or `opencode.json(c)`, `.claude/`, `.codex/`, `.opencode/`, `.git/`, the Claude, Codex and OpenCode config dirs, the Professor clone's `templates/`); the one exception, the main chat's alone: `~/.claude/scripts/worktree.sh`, every verb its header declares, while git tracks it in the Professor clone, and the project's `.claude/scripts/worktree.conf` and each script that names, unchanged from HEAD, so you run a whole flight, `sync` and `land` included. A red project check is yours to fix in the worktree and rerun. pfm's engine guard denies each other write; a denial is a rule, not an obstacle: return the exact change to the user instead of routing around it.
