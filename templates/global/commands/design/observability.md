---
name: design:observability
description: Designs a product's owner dashboard — `/design:observability <product|store>`, "what can our data show me", "which metrics matter here", "design a dashboard for X", over scattered stores, logs and reports. Returns a clickable mock on real numbers and a design document; edits no product code. How screens look → /design:ui-runbook.
argument-hint: <product|store>
---

# Observability

The mock is the proposal: the owner clicks through the finished dashboard and judges the end result before anything is built. Any product that records data, any kind of store; angle-bracket slots are filled from the target.

## Inputs

- target: a product (every store it writes) or one store of it.
- the owner's words: who looks and what they decide. What the request leaves open is derived from the product and listed under Open rulings.
- what already reports on it (dashboards, report commands, past analyses): material to re-derive, never a source of truth.
- the project's `ui-design-runbook` skill and token rule, where it has them.

## Reading the data

Binds every query, both output files and the reply:

- Read-only is held by the connection, never by care: a read-only role or transaction on a server, on a replica where one exists; a read-only open on a local file.
- Every query carries a time limit: `statement_timeout` or its equivalent on a server, `timeout 60 <client>` on a local file (a busy timeout limits only the wait for a lock).
- A large or busy local store is read through one snapshot, taken with the store's own backup command (a file copy of a live database can be corrupt), kept in `work/` under the output directory and deleted before the reply.
- What leaves the store is aggregates, and single rows masked inside the query. Masked: names, emails, message text, prompts, file contents, and whatever else identifies a person or a customer; the query returns a length, a presence flag or a stand-in (`customer 3`) instead. A field is shown only once the owner allowed that field by name; one a view needs is an open ruling, the stand-in shown meanwhile.
- A source that could not be read stays in the census, the gaps and the page as failed, with its error; it is never a zero and never left out.
- The page stays a local file, or a private page on the owner's ask.

## Procedure

1. Purpose. Write who looks, how often, what they decide with it, and the outcome behind the counts. Success rates, return and repeat rates and conversion between stages come first; raw volume supports them. An outcome the data cannot measure heads the gaps.
2. Census. Find every store, log, event trail, report and past analysis bearing on the product, from the code that writes or reads each and from the live data, never from docs alone. One row each: source · how it is read · what it records · first and last record · rows · freshness · what it cannot see.
3. Work the data. Load the `ultimate` skill and run its § The order over the census: its Absorb reads masked rows by hand; its Design is steps 4–6 here; its Execute is the mock and the design document. Its greenfield covers what the dashboard shows and how; § Reading the data and the project's runbook still bind. No metric is defined before its conclusions are written.
4. Define the metrics (§ Metric law).
5. Design the views (§ Views).
6. Rank the gaps: every missing, broken or misleading metric, log or trace met on the way, the ones this dashboard does not use included. One row each: id · what is wrong · which decision it misleads · the fix · where the fix belongs (file, event, table). The worst-misled decision ranks first.
7. Build the mock (§ The mock), write the design document, run § Checks, reply.

## Metric law

Each metric is defined once, in the design document, with every field filled:

- id, and a plain name saying who or what is counted and over which period, so nobody asks "of what?": ✗ "Compactions" → ✓ "Main chats that compacted at least once, last 7 days".
- formula, source, unit, denominator (`none` for a plain count) and sample size.
- blind spots: who or what is never counted, and which way that skews the number. "None found" names what was looked for.
- statistic, with its reason from the data's shape: a growing series takes a rolling window and its change against the previous window, never a lifetime mean or median; skewed per-item data takes a median or a percentile.

Two populations never share a label: they are two metrics, or one metric split by population. An existing number that disagrees with its source is reported as wrong, with the cause.

One record, filled for the callmeter store:

```markdown
### subagent-peak-context — Largest context each sub-agent run reached, last 7 days
- formula: per `agent_id`, max(`context_tokens`); median and p90 over the runs
- source: `requests`, `agent_id` set, `pending = 0`, `source IS NOT 'ledger'`
- unit: tokens · denominator: none · sample: <n> runs
- blind spots: a run whose requests were never recorded is missing (direction unknown); a run still working reads low
- statistic: median and p90, because the tail, which a mean hides, is what meets the context limit
```

## Views

- One tab per subject, opening with the question it answers in the owner's words; the first tab holds the outcomes of step 1.
- Rankings of the entities the product has (files, agents, companies) and trends over the data's whole life; every aggregate opens to its masked rows.
- The one element the `ultimate` skill takes to its limit is named in the design document, with the decision it serves.
- Headline: the three to five metrics fit for a one-line surface such as a status line, each with a short label that still says of what.

## The mock

`index.html`, self-contained: styles, scripts and data inline, no network request.

- Every tab, ranking and drill-down works.
- Every figure is drawn from one embedded JSON block keyed by metric id (value or series, sample size, window, `as_of`), the list § Checks walks.
- Every view has its loading, empty and failed-source states, reachable from a switch on the page.
- Anything illustrative says so on the element itself and names the gap that keeps it from being real.
- The look comes from the project's runbook and tokens; the charts from a data-visualization skill where one is installed.

## Checks

Run on both files before the reply, each printing the three-state line of `/design:codebase` § Protocol (`CHECK <id> PASS|FAIL|ERROR <detail>`):

- `numbers`: every value in the data block equals a second query that reaches it another way (another table, or the raw rows recounted) at the same `as_of` — FAIL lists id and both values, and any figure drawn from outside the block; ERROR when the block parsed empty or a source did not answer.
- `metrics`: every id in the block has its record with every field — FAIL lists id and field; ERROR when no record was parsed.
- `privacy`: neither file holds an email address or a value of any masked column, compared inside a script that prints only column and count — FAIL lists them; ERROR when no masked column was listed or its values could not be read.
- `tabs`: in a rendered browser, every tab, state and drill-down opened — FAIL on a blank region, a console error or a network request; ERROR when no browser ran.

## Output and hand-off

Written to `/tmp/{project}/observability/<target>/`, `{project}` the target repository's directory name minus any leading dot: `index.html` and `design.md`. Sections of `design.md`, in this order: Purpose · Census · Conclusions, each tied to its data · Metrics · Views, per tab its question, metrics and drill-downs, then the headline · Gaps · Data for the build (the data model, or the tested queries) · Build order · Open rulings, each with the recommendation first, then the alternative with its cost.

The reply, short: the mock's path, the design document's path, what the data says in three lines, the worst gaps, the open rulings, the check lines. The owner's corrections change both files and rerun § Checks. Building starts only on the owner's word.

A run that reaches no real data stops and names each source with its error: a document without the mock, or a mock on invented numbers, is not a delivery.
