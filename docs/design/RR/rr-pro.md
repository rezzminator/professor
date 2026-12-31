# rr-pro

`rr-pro` is the `rr` lead on `opus` with wider caps: 6 diggers a round, a ceiling of 5 rounds, 12 verification pages, `opus` at effort `medium`. Every other line of its prompt is `rr.md`'s, so the run, the document, the marks and the verification rules are the family's (`rr.md` in this directory). This file holds what is its own: the caps, how it differs from `rr`, what it costs, when a caller picks it, and what its runs measured.

## Contents

- [Identity](#identity)
- [How it differs from rr](#how-it-differs-from-rr)
- [Cost](#cost)
- [Running it](#running-it)
- [When a caller picks it](#when-a-caller-picks-it)
- [What the runs measured](#what-the-runs-measured)
- [Surfaces that stay in sync](#surfaces-that-stay-in-sync)

## Identity

| Field | Value |
| --- | --- |
| Kind | agent, harvester's `plugins/harvester/omp/agents/rr-pro.md` |
| Model, effort | `opus`, `medium` |
| Tools | `rr`'s |
| Spawns | `sub-rr` |
| Writes | the run's plan and synthesis, `plan.md` and `{slug}.md` in its run directory (`rr.md` § The document) |

Description, verbatim: `rr tier 2 on opus medium`

## How it differs from rr

`rr-pro.md` is a whole file beside `rr.md` in harvester's `plugins/harvester/omp/agents/`. Three things differ: `name` and `description`, `model: opus`, and § Budget:

`- Diggers: at most 6 a round.` · `- Rounds: at most 5 — a safety ceiling, never a target.` · `- Verification: at most 12 source pages.`

The procedure's steps cite § Budget by name, so the caps change without touching a step. An edit of the shared body goes into both lead files.

## Cost

A run costs `r(d + 1) + 6` lead calls (the family's lead-call budget: one spawn message and one note per digger each round, 2 to open, 1 to claim the run directory, 1 to verify, 2 to save and return). At the ceiling of 5 rounds of 6 diggers that is 41 calls, each re-sending the lead's whole context. A digger costs the lead one call on return, so the extra width is bought knowingly; the convergence stops (every sub-area settled, or a round that settled nothing and added no sub-area) usually end a run well before the ceiling.

## Running it

- Run it from an interactive session or as a sub-agent. A headless `claude -p` wrapper ends its process when its own turn ends, and a lead waiting on its diggers dies with it, their work lost.
- In Claude Code a session that started before the plugin was installed answers `Agent type 'harvester:rr-pro' not found` until its registry reloads.

## When a caller picks it

| Need | Agent |
| --- | --- |
| A map of a question, cheaply | `rr` |
| A map where a wrong or missing fact costs something | `rr-pro` |

## What the runs measured

Three runs on one query (how faithfully fetch-and-answer tools quote a page) set these numbers.

- Budget held: rounds of 4 and 2 diggers cost 13 lead calls against a budget of 13; with the round status block in the prompt, a run ended at 2 rounds with `Digging ended: every sub-area settled (after round 2)` on the record.
- Verification is where the variant earns its effort. The first run confirmed 20 of 20 re-checked facts yet missed a quote its digger had made up from the fetch model's own prose; once verification judged the quoted sentence and checked the pages behind `unquoted` facts first, the next run struck 2 facts and corrected 3 figures a digger had drifted (`5000` reported as `50000`, "over 1200" as "1,294"), and the one after struck 4.
- Digger citations of pages never fetched fell from 12% to 5% of findings' links, and harvester reads rose from 2 to 10 calls a run, after `sub-rr` gained the live harvester tools and the snippet rule.
- The return in the family's fixed shape is about 2 KB against about 10 KB when it repeated the map.

## Surfaces that stay in sync

| Surface | File |
| --- | --- |
| The agent | harvester's `plugins/harvester/omp/agents/rr-pro.md` |
| The body it shares | `rr.md` in the same folder |
| The family doc, with every other surface | `docs/design/RR/rr.md` |
