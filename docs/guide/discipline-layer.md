# The discipline layer (`templates/`)

Clone it into a repo and you get the complete agent, command, hook and script template set; `CLAUDE.md` is yours to write, and `pfm init` points you at `/law:prompt` for it. `docs/SETUP.md` walks an interview that substitutes your project's names into every placeholder; `docs/PLACEHOLDERS.md` is the substitution law. Every template is the live source file verbatim — never a skeleton.

The single idea underneath it is the **honest-looking absence** — an instrument that answers "nothing found" both when nothing is there and when the instrument itself is broken. The rules say it out loud:

> An empty enumeration is never a verdict.

- **Every chat and agent runs its own git.** `~/.claude/scripts/worktree.sh` pushes each commit it makes at once, but on `main` or `master` or where `.claude/scripts/worktree.conf` says `push = off`.
- **Framework edits.** A change to `.claude/**`, a rule file, a `CLAUDE.md` or `templates/**` is written by whoever makes the change, with `/law:prompt` loaded.
- **The judge is never the thing being judged.** Verdicts are read from disk, never from a brief that asserts green.
- **The flight pipeline.** Code with judgment left in its edits goes to one foreman, never written by the main chat, its tier picked by difficulty and ambiguity, never size: `flights:foreman-sonnet` for a clear path where the pattern is in the code, `flights:foreman` for design choices, ambiguity, unfamiliar code, an unknown cause, several modules or the toughest work. The foreman starts from the plugin's `scout` tool, not from the codebase map (the main chat and Codex builders keep the map), and writes the whole change by its own hand, spawning no child. Once every foreman on the worktree has returned, the main chat sends one `flights:lander`: it has the change read by the plugin's `review` tool, judges each finding on disk, fixes every real one, runs the gate, then the main chat lands it through `~/.claude/scripts/worktree.sh` (a red project check is fixed and rerun, any other refusal finished with plain git). `/flights:doctor` meters the flight from transcripts and git — landed lines per million input tokens — never from what an agent said it did.
- **On-demand specifications.** The user, or the main chat on the user's request, invokes `flights:speccer` for a spec and token price. It returns to its caller, outside the build/land lifecycle; no lifecycle agent or command invokes it.
- **The persona is load-bearing.** The Professor prompt replaces the vendor system prompt; the vendor baselines are pinned by sha256 so `pfm doctor` reports `MATCHES / DRIFT / CHECK FAILED / CANNOT CAPTURE` — never silence.

Professor ships no GPT agents. `claude.gptAgents` in the machine config `pfm.config.json` (default `false`, disabled) is the switch for the engine-sync GPT-twin feature: it declares the engine-sync capability `gpt-agents`, and engine-sync installs only agents whose `requires` that capability satisfies. No agent requires it today. [gpt-gateway](https://github.com/rezzminator/gpt-gateway) is a separate model route that serves GPT model IDs over your ChatGPT login.

A legal skill shelf ships for teams that want one.

## Rules that bite

One of the mandatory rules every install ships with: **an error never renders as ABSENCE** — "we failed to look" is never shown as "nothing there".
