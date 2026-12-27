---
name: chat-experiment
description: 'Probes model behaviour live — Claude Code or Codex: "does model X do Y across N turns", a prompt-wording A/B, a plugin on vs off, a setting''s effect; driver `scripts/claude-chat.sh start|say|stop`. Returns the plan, k-of-n per arm, the verdict. Not for past chats → chatlog, agent-investigator.'
---

# chat-experiment

Answer a question about chat behaviour with repeated runs whose outcome the artifacts prove. What a unit test proves without a model takes a test, not this.

Root: `/tmp/{project}/experiment/{name}/`, `{project}` the repo directory's name minus any leading dot; run `{n}` of arm `{arm}` lives in `{root}/{arm}/run-{n}/`, called `{run}`.

## 1 Plan before any run

Write `{root}/plan.md`:

- Question: one sentence.
- Arms: differing in one variable; a reference arm runs today's behaviour.
- Outcome: measured from artifacts (files the chat wrote, transcript entries, hook marks, tool calls), never the chat's own report.
- Manipulation check: proof the mechanism under test fired in that run, at the size or condition the question names.
- Runs per arm: 3 at least.
- Cost cap: per run and in total.
- Stop rule: what ends the batch early.

Size the scenario so the mechanism fires where the question asks: a question about compaction at 250k needs runs that compact at 250k, and a run that compacted at 70k, or never, answers nothing. A run whose manipulation check failed is not exercised: excluded, counted and reported, never a pass or a fail.

## 2 Pilot, then batch

- Pilot: one run of one arm on the cheapest model that exercises the mechanism, proving the driver, the scorer and the manipulation check; launch the batch only once all three hold.
- Arms interleave in launch order (A1 B1 A2 B2 …); every arm runs one binary version, recorded per run.
- Isolation: cwd `{run}/ws`, a fresh `git init` (a cloned history lets the model read answers); runs share nothing but the binary.
- Identical runs of one setup often vary more than two setups differ: report "k of n"; a 1-run difference in 3 is noise and the report says so; a decision on a small difference needs more runs.

## Claude Code: the driver

Launch every Claude chat through `~/.claude/skills/chat-experiment/scripts/claude-chat.sh`, never `claude` on PATH: that may be a launcher listing each chat in the user's fleet. The driver runs the real binary (newest `~/.local/share/claude/versions/{v}`, or `CHAT_EXPERIMENT_CLAUDE_BIN`) under its own tmux server, never a pane the user sees, and records its version in `{run}/run.json`.

| Command | Does |
| --- | --- |
| `start {run} [-- {claude args…}]` | `ws` with `git init`, hook-mark settings, `CLAUDE_CODE_DISABLE_AUTO_MEMORY=1`, the trust dialog answered, waits for the prompt |
| `say {run} {text} [timeout-s]` | Sent once its UserPromptSubmit mark lands, done at the Stop mark after it, never at pane silence; prints the transcript path; exit 0 done, 5 timeout, 3 chat gone, 1 a failure with the pane in `{run}/pane-fail.txt` |
| `stop {run}` | `/exit`, entered only once the composer shows it; kills the tmux server and every process holding `{run}`, kills the session's pfm fleet row; exit 0 only once 0 of either is left |

- Seat: the user's own config by default, its settings, plugins and hooks loading as in the user's chats; never a copied credentials file, as a token rotation can revoke the real seat. pfm lists every transcript in a seat as a fleet row, hence `stop`'s row kill; a throwaway `CLAUDE_CONFIG_DIR` keeps rows out but needs its own sign-in and first-run setup. `-- --setting-sources project` keeps the seat's settings out; the arm then needs its own `--permission-mode`, as a permission prompt fails the turn.
- Caller inputs: `CHAT_EXPERIMENT_SETTINGS`, a JSON object merged into the run's `--settings`; `CHAT_EXPERIMENT_ENV`, `KEY=VALUE` lines added to the chat's environment, which is built from an allowlist so no other host variable reaches it.
- Plugin under test: `-- --plugin-dir {checkout}`, its installed copy disabled in the same settings (`{"enabledPlugins": {"{name}@{marketplace}": false}}`); an option the seat's settings `env` also sets goes in that settings' `env`, since a settings `env` beats a launch variable.
- Before `stop`, copy the transcript into `{run}/transcript.jsonl`.

## Codex: headless

No driver: one `codex exec --json` per turn, the eval-harness standard.

- First check every flag below in `codex exec --help` and `codex exec resume --help` on the installed build; a missing flag stops the experiment and is reported.
- Turn 1, from `{run}/ws`: `codex exec --json --skip-git-repo-check "{prompt}" > {run}/turn-1.jsonl`, the `thread_id` read from its `thread.started` event; turn k: `codex exec resume {thread_id} --json "{prompt}" > {run}/turn-{k}.jsonl`, checking the `thread_id` is unchanged.
- `codex exec` sandboxes read-only: a turn that writes adds `-c sandbox_mode="workspace-write"`.
- State stays out of the user's Codex: a throwaway `CODEX_HOME` (created first) with `CODEX_API_KEY` passed inline per command; or the account home with `--ignore-user-config --ephemeral`, for single-turn runs only, since `--ephemeral` keeps no rollout and a resume may open a new thread. Never a copied `auth.json`; never keys sent to a Codex pane the user runs.
- Usage: each `turn.completed` event's `input_tokens`, `cached_input_tokens` (a subset of input) and `output_tokens`.

## Metering and scoring

- Keep each run's raw usage; on a Professor host `pfm tokens --session {id}` prices a Claude session. Every cost is a client-side estimate. Back-to-back arms share a warm prompt cache: record cache read and write tokens.
- One script reads each run's artifacts into `{run}/score.json`, proven on the pilot.
- Report: per arm one table row (outcome k of n, manipulation fired k of n, cost per run), then the verdict and the not-exercised runs.

## Cleanup

- Every exit path runs `stop` (`trap '… stop {run}' EXIT` in the batch shell); a Codex run is a foreground process per turn and needs no stop.
- Prove zero leftovers in one shell call: `ps -axo pid=,command= | grep -c '[/]tmp/{project}/experiment/{name}'` prints 0 (the bracket keeps the check from counting its own shell), and `pfm ls --all --tsv | awk -F '\t' -v r='{root}' 'index($4, r) && $10 != "true"'` prints nothing (without `--all` the listing covers only the current repo and shows 0 while rows exist).
- Once the report is written, remove each `{run}/ws` by literal absolute path; keep the results until the user has the report.

## Examples

- Compaction keeps a fact: arms native vs plugin; outcome, the fact in a file the last turn wrote; manipulation, a `compact_boundary` transcript entry whose `compactMetadata.preTokens` is near the size asked about; scenario turns sized to cross it before the recall turn.
- Wording A/B: arms old vs new wording; outcome, the tool call the wording asks for in the transcript; manipulation, the situation the wording addresses arose in that run (the nudge fired), else not exercised.
- Pilot launch: `start {run} -- --model haiku`, one `say` that writes a file, one that reads it back, `stop`; check 2 UserPromptSubmit and 2 Stop marks, the file's content and the transcript's last assistant text.

A run counts only once its manipulation check fired, and an experiment ends only with no process and no fleet row left.
