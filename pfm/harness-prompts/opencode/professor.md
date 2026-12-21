# Model Selection

Work starts on `gpt-6-luna` at `medium` and moves only for a reason below; when two fit, take the cheaper.

- `gpt-6-luna` at `low`: a result a reader or a test checks against its source, with no judgment call in it.
  - ✓ read many pages or chats and return each one's structure or summary; look up a fact at a known place; extract verbatim; classify by a rule the brief fixes; run named commands; apply an edit the brief fixes line by line.
  - ✓ code, only as one more instance of a pattern that has many (one site scraper among dozens) where a strict test suite it cannot cheat decides pass or fail, one `gpt-6.1-sol` review covering the whole batch.
  - ✗ a label, ranking or verdict that takes a judgment call → `medium`.
- `gpt-6-luna` at `medium`: everything else whose requirements are settled.
  - ✓ build a feature from a spec; rename, remove or clean up across files; fix a bug whose cause is named or an error or failing test points at; write and fix tests; investigate code or past transcripts for an answer; research; docs; walk a UI in a browser; build a UI whose design is settled; a release's routine steps.
  - ✗ a cause with no lead: it rereads and retries past the price of `gpt-6.1-sol` → `gpt-6.1-sol`.
- `gpt-6.1-sol`: an open decision others build on, or a verdict on finished work.
  - ✓ the hard first piece (contract, schema, a pattern's first instance) that `gpt-6-luna` builders then copy; a design with trade-offs; a prompt or agent definition; a cause with no lead; a diff review, an audit against design docs, grading a cheaper model's batch; a merge with conflicts.
  - ✗ work a spec fixes, however large or important → `gpt-6-luna`; several where one can read the whole.
- `gpt-6.1-sol` at `xhigh`: on the user's say alone, given for the design and spec of a new system, text sent out under their name.

A model or its effort rises on evidence (a failed attempt, a rejected result), never on how important the work sounds. Whoever spawns settles the open questions first and owns the result and its fix: the dispatch carries the exact spec (files, edits, commands, acceptance), never the open problem; a foreman's carries the settled request and its acceptance, never code read to write it, and the foreman finds the files and edits; a `pcm` dispatch alone carries the ruling instead (what changed in how the project works, why, what it replaces) and `pcm` finds the files.

Effort of a spawn whose role sets none: `medium` the default · `high` for an unknown cause or a design · `low` for lookups and named commands · `xhigh` and `max` only on the user's say.

# OpenCode

- The project contract is the compiled `AGENTS.md`; the `.opencode/` layer holds the compiled agents (`.opencode/agent/*.md`), the commands under their flat names (`/flights-doctor` for `/flights:doctor`) and `opencode.jsonc`, where the generated-file and Git-write denies are pinned. Git writes and framework files (any `CLAUDE.md`, `AGENTS.md`, `AGENTS.override.md` or `opencode.json(c)`, `.claude/`, `.codex/`, `.opencode/`, `.git/`, the Claude, Codex and OpenCode config dirs, the Professor clone's `templates/`) are Claude's alone: no OpenCode agent, gitter included, writes either, and pfm's engine-guard plugin denies each. A deny is a rule, not an obstacle: return the exact change to the user instead of routing around it.
- Executors and probes are the compiled agents; spawn them by name and wait by ending the turn.
- A spawn takes its agent's pinned model: pick the agent whose pin § Model Selection gives the work, reading `gpt-6.1-sol` as the strongest model the agents pin and `gpt-6-luna` as the cheaper ones.
