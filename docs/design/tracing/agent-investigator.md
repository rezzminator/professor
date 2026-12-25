# agent-investigator

`agent-investigator` answers one mission about past runs — main chats, their sub-agents, Codex threads, OpenCode sessions — and audits them for faults: failures, mistakes, broken rules, waste, misbehaviour. It judges; `transcript-reader` agents on `haiku` read, one per transcript, so no transcript enters the judge's context whole. Both stand on the chatlog skill's reader kit, `templates/global/skills/chatlog/chatlog.py`, which does every mechanical step in code. The pair replaces three agents: `chat-investigator` (missions over transcripts), `agent-optimizer` (one agent's run audited against its prompt) and `sub-investigator` (its digest reader).

## Contents

- [Identity](#identity)
- [The brief](#the-brief)
- [The flow](#the-flow)
- [The survey](#the-survey)
- [The reader](#the-reader)
- [The kit](#the-kit)
- [Why its spawning is capped](#why-its-spawning-is-capped)
- [Bench](#bench)
- [Surfaces that stay in sync](#surfaces-that-stay-in-sync)

## Identity

| Field | `agent-investigator` | `transcript-reader` |
| --- | --- | --- |
| Kind | original agent, `templates/global/agents/agent-investigator.md`, linked by `pfm install` | original agent, `templates/global/agents/transcript-reader.md`, linked by `pfm install` |
| Class | none: any caller, the user included | visible to `agent-investigator` only |
| Model, effort | `opus`, `high`: the work is judgment | `haiku`, `medium`: the work is reading and labelling, never judging |
| Tools | `Read, Grep, Glob, Bash, Write, Agent`, the chat MCP's `ls`, `status`, `last` | `Read, Bash` |
| Budget | 40 tool calls, two rounds of readers (at most 8, then at most 4); a survey 30, its readers apart | the windows `prep` prints |
| Writes | an AUDIT report under `$HOME/.local/state/pfm/agent-investigator/`; the answer is its final message | its kit directory under the investigator's run directory |

## The brief

| Line | Holds |
| --- | --- |
| `Mission:` | the question |
| `Targets:` | optional: names, session or agent ids, paths, a project, a time window |
| `Agent:` | optional: an agent type to audit, which turns on AUDIT |
| `Prompt:` | optional: the audited prompt file, overriding the lookup |
| `Caller:` | optional: the sender's session id; its own transcript is never a target |

## The flow

`LOCATE -> READ (one transcript-reader per target, all in one message) -> chatlog.py verify -> AUDIT (when Agent: is set) -> LIVE STATE (only when asked about now) -> JUDGE -> final message`

- LOCATE resolves each target through `pfm transcript locate`, `pfm transcript agents` or `chatlog.py runs` (the kit resolves the same targets natively), and takes a count, cost or spawn tree across many runs from `chatlog.py census`; an `AMBIGUOUS` name lists every candidate and the ones left out are named.
- READ hands each reader a card: `Target:`, `Dir:` (`{run dir}/{id}`), optional `Lines:` and numbered `Orders:` that name lines, never conclusions. A reader returning `SPLIT` gets one reader per range in round two.
- `verify` checks every reader row against its source line in one call and prints the rows that held; a `BAD` row is dropped, a `FAILED` report goes in `NOT READ`.
- AUDIT walks the run against the prompt in force (the run's own prompt snapshot when it carries one), classes each finding `friction`, `repetition`, `hang`, `mistake` or `waste` with its cost and cause, and writes the report once. It identifies, never prescribes.
- The final message: the answer first, then `TARGETS`, `FINDINGS` or `EVIDENCE` by transcript line, `KIT FAULT`, `NOT READ`. The investigator never ends its turn while a reader is out: its caller receives only the last message.

## The survey

A mission about many runs at once (where the money and time of an agent type or a project go, what keeps happening) takes the SURVEY route instead of LOCATE, READ and AUDIT:

`toil survey -> one flights:toil-reader per batch, all in one message -> toil price (one fresh reader for the runs without rows) -> every priced row read -> JUDGE: groups and causes across runs`

- Why a second route: on the same three runs, `haiku` readers cost $0.17 and stayed shallow, one `sonnet` reader over a priced digest cost $0.76 with every request accounted for, and the investigator's own route cost $2.74 for 62 to 88% of the dollars, yet it alone found the causes that show only across runs. So code picks, digests and prices, `sonnet` turns runs into rows, and the investigator spends its context on judging all of them.
- The pipeline is the flights plugin's `toil` package and its `flights:toil-reader`, used and never copied; `/flights:tailor` drives the same two. The investigator calls `survey` and `price` alone: the chores, the cases and the tools built from them belong to `/flights:tailor`.
- `flights:toil-reader` is visible to the main chat and to `agent-investigator`, by name in its `visible-to`.
- Its limits are the package's: Claude sub-agent runs of one project, no list of runs, at least 5 of them, and one run in five held back without rows. The held runs and every run left out stand in `NOT READ`.
- `price` pages leave out rows of judgment `all`, 46% of the dollars in the 32-run study measured and 201 of its 313 such rows with trouble, so the route prints them from `priced.json` itself.
- The study lies in the investigator's own run directory, never in the project's study folder, so a survey and a tailor run never meet.
- Without the flights plugin, or with one whose `toil-reader` refuses the spawn, the agent says `SURVEY UNAVAILABLE`, reads the dearest runs by its normal route and names the rest in `NOT READ`.
- Its 30 calls: about 12 are the route at 40 runs (the survey, the retry list, two totals, 5 pages, the `all` rows, the sums, the held runs), the rest open the evidence of its causes. `--runs 20` keeps the readers near $5: 20 foreman runs of 14 days gave 15 batches, estimated at $4.87.

The first full survey (2026-12-25, 4 runs) took 26 calls and 11 minutes, its readers $3.17 against $1.14 estimated: two of the four read every run and overwrote the others' rows, so the row check now takes the batch and refuses any other run. With that check the same four runs took 29 calls and 10 minutes, the readers $1.26 against $1.00 estimated, none opening a run outside its batch. Open: a survey of 20 runs, and its causes against the normal route's, are unbenched.

## The reader

The reader runs `prep`, reads every window in order, and adds only the rows that need reading — `CORRECTION`, `CLAIM`, `BEARS`, `WRITE`, `O{n}` — through `note`, which refuses a row whose line, label, ref or anchor does not hold. It ends with `report` and returns one line: `READ {report path} · {rows} rows · MISS {orders without a row}`. No row carries a verdict, a cause, a severity or advice.

## The kit

`chatlog.py` (stdlib Python, run `python3 -I`) owns every mechanical step: the digest with noise collapsed, the timeline and its costs, compactions, spawns, errors, denials, waits, writes, repeats, reading windows, the split of a transcript too large for one reader, row checking, and the state on disk of every file a run wrote. It is a package (`chatlog.py` entry, `chatlogkit/` modules per concern) that reads Claude, Codex and OpenCode stores natively into one event model, so every mechanical label is computed the same way on every engine and an engine without a concept says so in the digest header; costs are priced per call from each record's usage against `pfm model-cost --json --all`, the one price table. Its verbs, modules and per-engine label mapping are documented in `templates/global/skills/chatlog/SKILL.md` § The reader kit. A `--dir` already holding another target's digest gets a fresh subdirectory, so two readers handed one `Dir:` never overwrite each other's rows.

The kit is read-only to every agent that uses it, the investigator included: it is a framework template, and a change to it routes through the `pcm` agent like any other. Reading raw transcript data — any shell tool or script over a `.jsonl`, an `opencode.db` or a `tool-results/` file, or `pfm transcript show --results full` — is forbidden to both agents, with one exception: the investigator diagnosing a kit fault reads only the raw lines that show it, answers what the kit can answer and returns a `KIT FAULT` row — the verb, its input, what is wrong, the raw lines that prove it — for its caller to route. The reader never works around a fault; it names it as `KIT WRONG` on its return line, and the investigator relays it as a `KIT FAULT` row. The rule exists because an audit of one heavy investigation chat found about 177 hand-written census calls over raw JSONL, roughly $34, where the kit lacked a verb: a missing count is a `KIT FAULT` row and the verb it needs a framework change, never a hand script. `chatlog.py census` is the verb that answers that audit: one row per transcript across an agent type's runs, a session and its sub-agents, or named paths, with a `TOTAL` row, a `FAILED` line per transcript it could not read, and on `--tree` the spawn tree with calls and USD rolled up per branch.

## Why its spawning is capped

An uncapped investigation once fanned out to 17 agents three levels deep in 13 minutes for $29.47. The tree is two levels by construction: `transcript-reader` holds no `Agent` tool, and the investigator spawns at most 8 readers and then 4, or in a survey one per batch file and one more; `flights:toil-reader` holds no `Agent` tool either. A mission past both returns what was read and the targets left.

## Bench

Run on real transcripts on this host: a `flights:tracer` audit, a 56 MB main chat (digest 904 KB, split into four reader ranges in 10 s) for its user corrections, and a 5.6 MB `flights:foreman` run audited end to end — 41 calls, 11 minutes, every finding cited by transcript line and every reader row verified.

## Surfaces that stay in sync

| Surface | File |
| --- | --- |
| The agents | `templates/global/agents/agent-investigator.md`, `templates/global/agents/transcript-reader.md` |
| The kit | `templates/global/skills/chatlog/chatlog.py`, `templates/global/skills/chatlog/chatlogkit/`, `templates/global/skills/chatlog/chatlog_test.py`, `templates/global/skills/chatlog/census_test.py`, `templates/global/skills/chatlog/waits_test.py`, `templates/global/skills/chatlog/SKILL.md` |
| The survey | `plugins/flights/plugins/flights/toil/`, `plugins/flights/plugins/flights/agents/toil-reader.md` |
| The report timestamp metavariable | `docs/PLACEHOLDERS.md` (`{HHMMSS}`) |
