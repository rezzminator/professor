---
name: design:observability
description: Designs dashboard and central logging — `/design:observability [logging] <product|store>`, "what can our data show me", "design a dashboard for X", "one logger everywhere"; `logging` = that part alone. Returns a clickable mock on real numbers, a design document and a logging rule, placed once its logger exists; edits no product code. How screens look → /design:ui-runbook.
argument-hint: "[logging] <product|store>"
---

# Observability

Two parts. Dashboard: the mock is the proposal, clicked through and judged by the owner before anything is built. Logging: every deployable unit gets one door for its log lines, fitted to its code, and the project the rule that sends every line through it.

A request runs both. `logging` as the first argument, or an ask about logging alone, runs the logger census of step 2, step 7, then writes `design.md` with its logging sections, no mock.

## Contents

1. Inputs
2. Reading the data
3. Procedure
4. Metric law
5. Views
6. Logging: census, the door, the events, the rule
7. The mock
8. Checks
9. Output and hand-off

## Inputs

- target: a product (every store it writes) or one store of it (its units are the ones writing that store). For a product that records something (a meter, an audit trail) the subject is what it records, its own health one tab.
- the owner's words: who looks and what they decide. What the request leaves open is derived from the product and listed under Open rulings.
- what already reports on it (dashboards, report commands, past analyses): material to re-derive, never a source of truth.
- the project's `ui-design-runbook` skill and token rule, where it has them.

## Reading the data

Binds every query, file read, output file and the reply. `work/` is `/tmp/{project}/observability/<target>/work/`, `{project}` the target repository's directory name minus any leading dot; it alone holds raw data, deleted once the owner accepts or drops the design.

- Read-only is held by the connection, never by care: a read-only role or transaction on a server, on a replica where one exists; a read-only open on a local file.
- Every query on a live store carries a time limit: `statement_timeout` or its equivalent on a server, `timeout 60 <client>` on a local file (a busy timeout limits only the wait for a lock).
- A large or busy local store is read through one snapshot in `work/`, taken by the store's own command in one read transaction and a single step (SQLite: `VACUUM INTO`, or a backup of all pages at once; a stepped backup restarts at every write, a file copy can be corrupt); taking and querying it get a limit set by its size.
- A source outside the store (a log, a transcript, a file) is read once into `work/` with its `as_of`; every computation and check reads that copy.
- What leaves any source, store or file, for the output or your context is aggregates, and single rows masked inside the query or script that reads it. Masked: names, emails, message text, prompts, file contents, and whatever else identifies a person or a customer; a length, a presence flag or a stand-in (`customer 3`) comes instead. A field is shown only once the owner allowed it by name; one a view needs is an open ruling, the stand-in shown meanwhile.
- A source that could not be read stays in the census, the gaps and the page as failed, with its error, never as a zero, never left out.
- The page stays a local file, or a private page on the owner's ask.

## Procedure

1. Purpose. Write who looks, how often, what they decide with it, and the outcome behind the counts. Success, return and repeat rates and conversion between stages come first; raw volume supports them. An outcome the data cannot measure heads the gaps.
2. Census. Find every store, log, event trail, report and past analysis bearing on the product, from the code that writes or reads each and from the live data, never from docs alone. One row each: source · how it is read · what it records · first and last record · rows · freshness · what it cannot see. Beside it, the logger census (§ Logging).
3. Work the data. Load the `ultimate` skill and run its § The order over the census: its Absorb reads masked rows by hand; its Design is steps 4–6 here; its Execute is the mock and the design document. Its greenfield covers what the dashboard shows and how; § Reading the data, the project's runbook and a good existing logger still bind. No metric is defined before its conclusions are written.
4. Define the metrics (§ Metric law).
5. Design the views (§ Views).
6. Rank the gaps: every missing, broken or misleading metric, log or trace met on the way, used by this dashboard or not. One row each: id · what is wrong · which decision it misleads · the fix · where the fix belongs (file, event, table). The worst-misled decision ranks first.
7. Design the logging and place its rule (§ Logging).
8. Build the mock (§ The mock), write the design document, run § Checks, reply.

## Metric law

Each metric is defined once, in the design document, with every field filled:

- id, and a plain name saying who or what is counted and over which period: ✗ "Compactions" → ✓ "Main chats that compacted at least once, last 7 days".
- formula, source, unit, denominator (`none` for a plain count), sample size, and whole: the metric its values must add up to per entity, or `none`.
- blind spots: who or what is never counted, and which way that skews the number. "None found" names what was looked for.
- statistic, with its reason from the data's shape: a growing series takes a rolling window and its change against the previous window, never a lifetime mean or median; skewed per-item data takes a median or a percentile; a modelled value states its score on held-out data.

Two populations never share a label: they are two metrics, or one metric split by population. An existing number that disagrees with its source is reported as wrong, with the cause.

One record, filled for the callmeter store:

```markdown
### subagent-peak-context — Largest context each sub-agent run reached, last 7 days
- formula: per `agent_id`, max(`context_tokens`); median and p90 over the runs
- source: `requests`, `agent_id` set, `pending = 0`, `source IS NOT 'ledger'`
- unit: tokens · denominator: none · whole: none · sample: <n> runs
- blind spots: a run with no recorded request is missing (direction unknown); one still working reads low
- statistic: median and p90; a mean hides the tail, which meets the context limit
```

## Views

- One tab per subject, opening with the question it answers in the owner's words; the first tab holds the outcomes of step 1.
- Rankings of the entities the product has (files, agents, companies) and trends over the data's whole life; every aggregate opens to its top or latest masked rows, the page saying how many of how many it shows.
- The one element the `ultimate` skill takes to its limit is named in the design document, with the decision it serves.
- Headline: the three to five metrics fit for a one-line surface such as a status line, each with a short label that still says of what.

## Logging

Every line of this part names a path, symbol, command or count of the target; a sentence that would hold for any project is cut.

- unit: one deployable program (backend, frontend, worker, CLI).
- door: the one module every log line of a unit goes through, `/design:codebase`'s façade for logging. Units sharing a codebase share one door, each entry point opening it under its unit's name; a launcher in another language (a shell wrapper) is no unit but part of the door's `before it opens`.

### Logger census

Per unit, three readings, each command recorded with its total:

- Code, counts per file: loggers constructed · prints and console calls · stock-logger calls · error-tracker calls · swallowed errors (a handler that neither logs, returns nor rethrows). The last comes from the linter's rule or a typed pass over the syntax tree, each hit classed: harmless close, converted for the caller, or lost. A program's own output (a CLI's answer, a protocol frame, its words to a person on stderr) is counted apart: it is no log line.
- The log the unit writes today: rows per level and operation, the most frequent operations, rows without a cause or an id.
- Its readers: everything outside the unit that reads the log or sets a rule on its row; the keys they rely on are fixed.

An existing module that call sites across the unit can import becomes the door, kept and completed: library, encoder, call shape and keys unchanged. Modules wrapping one another are one chain, whose door is the one that writes; of several chains the most imported wins unless it cannot meet § The door; the rest fold into it. A new module is designed only where none qualifies. The migration orders the files: the door's own gaps, entry points, lost errors, then the rest by count.

### The door

One record per door, every field filled; a kept door marks each field `has` or `missing`:

- module: its path, files and exported functions; a new door sits on the stack's standard or maintained logging library. It alone constructs the logger, writes a log line anywhere, and calls the error tracker or log shipper.
- output: the one named function a program's words to a person pass; it also logs the failure they tell of.
- before it opens: the one named function that reports a failure earlier than the logger, and its exit code. A door that cannot write says so once on stderr, and the program goes on.
- adapters: each framework, HTTP, database, queue and cloud client in the lockfile → the hook that hands it the door's logger, or, for a client with none, the function every call to it passes; the language's stock logger is bridged in.
- call: one logger per module, then level, operation, message, typed fields. The operation is stable and never interpolated: ✗ `"sent invoice 81"` → ✓ `invoice.send.end`, `invoice_id=81`. Field names are constants the writer and the reader share.
- record: `ts level op msg module pid version`, plus the ids of the entities in play; `dur_ms` and `outcome` on an end; `err` on a failure. A new door uses these keys; a kept one maps each to its own. Two kept doors spelling one key differently are an open ruling.
- context: the request, run or job id, bound once at each entry; per boundary, its carrier (HTTP header, message attribute, job payload column, child-process variable).
- coverage: a table from the tree, `file:symbol` · operation · level · fields · today (`logged`, `bare`, `silent`): every entry point, outside call (HTTP, database, process, queue, file), state change, decision branch, retry and background job. An adapter covering a whole kind is one row with its site count. A unit of work logs its start and its end, at `debug` where its runs per day × row size, estimated here, would fill the log's size limit; the door catches the uncaught exception.
- levels: what each means here, with one operation of this unit; the one environment variable that sets it; tests and pre-release default to debug.
- errors: type, stack and cause kept, logged once, where handled. A failed read is logged as failed, never as empty.
- redaction: inside the door, denying by default: an undeclared field, or a value shaped like a secret, an email or a body, loses its value, inside nested values and error messages too. Its test sends each through the door and reads the output.
- destination: per environment (test run, local, production) its own, shared by every unit that can reach it; the path or stream, the rotation or retention with its size limit, what production ships where. A program whose stdout is its output logs elsewhere. A browser batches to an endpoint of the backend's door, which redacts again and limits size and rate.
- reading: the command that prints the log and its filter by id, the same for a person and an agent.
- guard: the `facade-<name>` check of `/design:codebase` § Mechanical gates, or the linter's own rule. Given here: its patterns (plain greps reproducing the census count of the kinds they cover), the door's path, the baseline, each exemption with its reason, and its failure message.

One field, filled for an invented worker:

```markdown
- context: `job_id`, bound by `log.bind_job(job)` in `worker/loop.py:run_one`; arrives in the `jobs.trace_id` column the backend writes from `X-Request-Id`; leaves to the PDF child process as `TRACE_ID` · missing: the child process
```

### Events for the metrics

Each gap whose fix is data no store records gets one row: gap id · unit · operation · fields · the metric's formula over them; every other gap, the line `<gap id>: no event — <reason>`. The event is a row of a named table where the product has a store, else a log line written at every verbosity; it is kept, or rolled up, for at least the metric's window. A logging-only run takes the gaps of the target's earlier `design.md` and of the owner's words, else writes `none — no metric asked`.

### The rule

One rule per door, written under `/law:rules` into `rules/` of the output directory: `logging.md` for a project with one door, else `logging-<unit>.md`.

```markdown
---
paths:
  - "<unit dir>/**/*.<ext>"
---

# Every <unit> log line goes through `<door path>`

Binds every agent editing <unit> code; exempt: <the door, the function that reports before it opens, a program's answer on stdout, `<output function>` for its words to a person>.

- Get the logger with `<import and construct, copyable>`; call it as `<one real call: operation, message, fields>`.
- Log the start and end of a unit of work, every state change, decision, retry, and each outside call <the adapters> do not cover: `debug` <meaning>, `info` <meaning>, `warn` <meaning>, `error` <meaning>.
- Bind `<id>` once at the entry with `<call>`; hand it on through `<carrier>`.
- Log an error once, where it is handled, with its stack: `<call>`.
- Declare a new field in `<file>`, else the door drops its value.
- Never call <print, console, stock logger, library constructor>.
- Move an existing bare call to the door when an edit changes its line.
- Read the log: `<command>`; one piece of work: `<filter>`.
- Guard: `<command>` fails a call outside the door; review alone holds the other lines.
- Production: <level, destination, retention>.
```

Placed by `/law:rules` § Placing a rule from a design. With no door yet, or a kept one lacking what the rule's own call uses, the rule waits in `rules/` for the change that adds it. The guard's message gives the import and call of the rule's first item; the pointer line, in the orientation file, reads `Before adding a log line under <unit dir>: read <rule path>`.

## The mock

`index.html`, self-contained: styles, scripts and data inline, no network request.

- Every tab, ranking and drill-down works.
- Every figure is drawn from one embedded JSON block keyed by metric id (value or series, sample size, window, `as_of`), the list § Checks walks; a figure in text is a slot naming its metric id and field.
- Every view has its loading, empty and failed-source states, reachable from a switch on the page.
- Anything illustrative says so on the element itself and names the gap that keeps it from being real.
- The look comes from the project's runbook and tokens; the charts from a data-visualization skill where one is installed.

## Checks

Run on every file written, before the reply; a logging-only run skips `numbers`, `metrics` and `tabs`. Each prints `CHECK <id> PASS|FAIL|ERROR <detail>`:

- `numbers`: every value in the data block equals a second query that reaches it another way (another table, or the raw rows recounted) at the same `as_of`, a modelled one standing on its held-out score instead; per entity, not only in total, the parts add up to their whole; a script lists the digits in the page text no slot produced; each sentence with a slot is read once against its value — FAIL lists id and both values, broken sums, figures outside a slot, untrue sentences; ERROR when the block parsed empty or a source did not answer.
- `metrics`: every id in the block has its record with every field — FAIL lists id and field; ERROR when no record was parsed.
- `privacy`: no file written outside `work/`, a placed rule included, holds an email address or a masked column's value, one under 8 characters matched as a whole word, compared inside a script that prints only column, count and how many values it left out as fixed words of the program — FAIL lists them; ERROR when a store or log was read and no masked column was listed, or its values could not be read.
- `tabs`: in a rendered browser, at 1440 and 390 px, every tab, state and drill-down opened and its screenshot looked at — FAIL on a blank region, a console error, a network request, or text cut, overlapping or wider than the screen; ERROR when no browser ran.
- `census`: every logger-census command, run again, gives the recorded counts — FAIL lists each difference; ERROR when a command failed or the unit listed no source file.
- `events`: every gap id stands in an event row or a `no event` line with its reason — FAIL lists the rest; ERROR when no gap and no `none` line was parsed.
- `rule`, `globs`: the two checks of `/law:rules` § Placing a rule from a design. The planted violation is a bare print; `globs` also FAILs on a source file of the unit no glob covers, listing it.

## Output and hand-off

Written to `$HOME/.local/state/pfm/designs/{project}/observability/<target>/`: `index.html`, `design.md` and `rules/`. Sections of `design.md`, in this order: Purpose · Census · Conclusions, each tied to its data · Metrics · Views, per tab its question, metrics and drill-downs, then the headline · Gaps · Logging: the logger census with its commands, then per unit the door, coverage and migration, then the events for the metrics and each rule with its state (placed at a path, or waiting) · Data for the build (the data model, or the tested queries) · Build order, the door first with its redaction test, guard and rule · Open rulings, each with the recommendation first, then the alternative with its cost. A logging-only run rewrites, in the target's existing `design.md`, Logging, its part of Build order and Open rulings, and every other sentence the run makes false; with none, the document holds those three.

The reply, short: the paths of the mock and the design document, the path and size of `work/`, what the data says in three lines, the worst gaps, each unit's door (kept or new) with its census totals, each rule with its state, the open rulings, the check lines. The owner's corrections change every file they touch, a placed rule included, and rerun § Checks. The placed rule and its pointer line are the run's only edits to the project, none where the brief forbids them; building starts only on the owner's word.

A dashboard run that reaches no real data delivers neither mock nor dashboard document and names each source with its error. Its logging part still runs, on the code.
