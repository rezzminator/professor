# The dashboard mode

The instructions of `/design:observability dashboard <product|store>`. The mock is the proposal, clicked through and judged by the owner before anything is built. It is a mode of [the command](../../../templates/global/commands/design/observability.md); [live-data.md](live-data.md), [logging.md](logging.md), [build.md](build.md) § The project's rules and [proof.md](proof.md) § Checks bind it, read before step 1, and this file holds only what the dashboard adds to them.

## Contents

- [Inputs](#inputs)
- [Reading the data](#reading-the-data)
- [Procedure](#procedure)
- [Metric law](#metric-law)
- [Views](#views)
- [Events for the metrics](#events-for-the-metrics)
- [The mock](#the-mock)
- [Checks](#checks)
- [Output and hand-off](#output-and-hand-off)

## Inputs

- target: a product (every store it writes) or one store of it (its units are the ones writing that store). For a product that records something (a meter, an audit trail) the subject is what it records, its own health one tab.
- the owner's words: who looks and what they decide. What the request leaves open is derived from the product and listed under Open rulings.
- the target's observability design, where one exists: its eight questions with their commands, and its registry of alarms, are this dashboard's list of questions.
- what already reports on the product (dashboards, report commands, past analyses): material to re-derive, never a source of truth.
- the project's `ui-design-runbook` skill and token rule, where it has them.

## Reading the data

Beside the rules of `live-data.md`:

- A source outside the store (a log, a transcript, a file) is read once into `work/` with its `as_of`; every computation and check reads that copy.
- A field that names or describes a person is shown only once the owner allowed it by name; one a view needs is an open ruling, the stand-in shown meanwhile.
- A source that could not be read stands in the gaps and on the page as failed, with its error, never as a zero, never left out.

## Procedure

1. Purpose. Write who looks, how often, what they decide with it, and the outcome behind the counts. Success, return and repeat rates and conversion between stages come first; raw volume supports them. An outcome the data cannot measure heads the gaps.
2. Census. Step 2 of the command and the logger census of `logging.md`, widened to every store, log, event trail, report and past analysis bearing on the product, found from the code that writes or reads each and from the live data, never from docs alone. Each row adds: where it is written · rows and span · how it is read · first and last record · freshness · what it cannot see.
3. Work the data. Load the `ultimate` skill and run its § The order over the census: its Absorb opens real rows of every type, masked, and takes the bulk as aggregates from scripts, queries or sub-agents, each sub-agent's brief carrying `live-data.md`; its Design is steps 4–6 here; its Execute is the mock and the design document. Its greenfield covers what the dashboard shows and how; `live-data.md`, the project's runbook and a good existing logger still bind. No metric is defined before its conclusions are written.
4. Define the metrics (§ Metric law).
5. Design the views (§ Views).
6. Rank the gaps: every missing, broken or misleading metric, log or trace met on the way, used by this dashboard or not. One row each: id · what is wrong · which decision it misleads · the fix · where the fix belongs (file, event, table). The worst-misled decision ranks first.
7. Design the logging and place its rule (`logging.md`), then § Events for the metrics.
8. Build the mock (§ The mock), write the design document, run § Checks, reply.

## Metric law

Each metric is defined once, in the design document, with every field filled:

- id, and a plain name saying who or what is counted and over which period: ✗ "Compactions" → ✓ "Main chats that compacted at least once, last 7 days".
- formula, source, unit, denominator (`none` for a plain count), sample size, and whole: the metric its values must add up to per entity, or `none`.
- blind spots: who or what is never counted, and which way that skews the number. "None found" names what was looked for.
- statistic, with its reason from the data's shape: a growing series takes a rolling window and its change against the previous window, never a lifetime mean or median; skewed per-item data takes a median or a percentile; a modelled value states its score on held-out data.

Two populations never share a label: they are two metrics, or one metric split by population. An existing number that disagrees with its source is reported as wrong, with the cause.

One record, filled for an invented store of agent runs:

```markdown
### subagent-peak-context — Largest context each sub-agent run reached, last 7 days
- formula: per `agent_id`, max(`context_tokens`); median and p90 over the runs
- source: `requests`, `agent_id` set, `state = 'finished'`
- unit: tokens · denominator: none · whole: none · sample: <n> runs
- blind spots: a run with no recorded request is missing (direction unknown); one still working reads low
- statistic: median and p90; a mean hides the tail, which meets the context limit
```

## Views

- One tab per subject, opening with the question it answers in the owner's words; the first tab holds the outcomes of step 1.
- Rankings of the entities the product has (files, agents, companies) and trends over the data's whole life; every aggregate opens to its top or latest masked rows, the page saying how many of how many it shows.
- The one element the `ultimate` skill takes to its limit is named in the design document, with the decision it serves.
- Headline: the three to five metrics fit for a one-line surface such as a status line, each with a short label that still says of what.

## Events for the metrics

Each gap whose fix is data no store records gets one row: gap id · unit · operation · fields · the metric's formula over them; every other gap, the line `<gap id>: no event — <reason>`. The event is a row of a named table where the product has a store, else a log line written at every verbosity; it is kept, or rolled up, for at least the metric's window.

## The mock

`index.html`, self-contained: styles, scripts and data inline, no network request.

- Every tab, ranking and drill-down works.
- Every figure is drawn from one embedded JSON block keyed by metric id (value or series, sample size, window, `as_of`), the list § Checks walks; a figure in text is a slot naming its metric id and field.
- Every view has its loading, empty and failed-source states, reachable from a switch on the page.
- Anything illustrative says so on the element itself and names the gap that keeps it from being real.
- The look comes from the project's runbook and tokens; the charts from a data-visualization skill where one is installed.
- The page stays a local file, or a private page on the owner's ask.

## Checks

The `census`, `privacy`, `rule` and `globs` of `proof.md` § Checks, and these four, in its form:

- `numbers`: every value in the data block equals a second query that reaches it another way (another table, or the raw rows recounted) at the same `as_of`, a modelled one standing on its held-out score instead; per entity, not only in total, the parts add up to their whole; a script lists the digits in the page text no slot produced; each sentence with a slot is read once against its value — FAIL lists id and both values, broken sums, figures outside a slot, untrue sentences; ERROR when the block parsed empty or a source did not answer.
- `metrics`: every id in the block has its record with every field — FAIL lists id and field; ERROR when no record was parsed.
- `tabs`: in a rendered browser, at 1440 and 390 px, every tab, state and drill-down opened and its screenshot looked at — FAIL on a blank region, a console error, a network request, or text cut, overlapping or wider than the screen; ERROR when no browser ran.
- `events`: every gap id stands in an event row or a `no event` line with its reason — FAIL lists the rest; ERROR when no gap and no `none` line was parsed.

## Output and hand-off

Written to `$HOME/.local/state/pfm/designs/{project}/observability/<target>/dashboard/`: `index.html`, `design.md` and `rules/`. Sections of `design.md`, in this order:

1. Purpose
2. Census
3. Conclusions, each tied to its data
4. Metrics
5. Views: per tab its question, metrics and drill-downs, then the headline
6. Gaps, or `none — <reason>`
7. Logging: the logger census with its commands, then per unit the door, coverage and migration, then the events for the metrics and each rule with its state (placed at a path, or waiting). Where the target has an observability design, that document's Logging is updated as `build.md` § The document says of a `logging` run, and this section holds its path and the events.
8. Data for the build: the data model, or the tested queries
9. Build order, the door first with its redaction test, guard and rule
10. Open rulings, each with the recommendation first, then the alternative with its cost

The reply, short: the paths of the mock and the design document, the path and size of `work/`, what the data says in three lines, the worst gaps, each unit's door (kept or new) with its census totals, each rule with its state, the open rulings, the check lines. The owner's corrections change every file they touch, a placed rule included, and rerun § Checks. The placed rule and its pointer line are the run's only edits to the project, none where the brief forbids them; building starts only on the owner's word.

A run that reaches no real data delivers neither mock nor dashboard document and names each source with its error. Its logging part still runs, on the code, and is written as a `design logging` run writes it (`build.md` § The document).
