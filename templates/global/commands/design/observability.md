---
name: design:observability
description: Designs dashboard and central logging — `/design:observability [logging] <product|store>`, "what can our data show me", "design a dashboard for X", "one logger everywhere"; `logging` = that part alone. Returns a clickable mock on real numbers, a design document and a logging rule, placed once its logger exists; edits no product code. How screens look → /design:ui-runbook.
argument-hint: "[logging] <product|store>"
---

# Observability

Two parts. Dashboard: the mock is the proposal, so the owner clicks through the finished dashboard and judges the end result before anything is built. Logging: every deployable unit gets one door for its log lines, fitted to its code, and the project gets the rule that sends every line through it.

A request runs both parts. `logging` as the first argument, or an ask about logging alone, runs the logging part alone: the logger census of step 2, step 7, then `design.md` with its logging sections and no mock.

Any product, any stack, any kind of store; angle-bracket slots are filled from the target.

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

- target: a product (every store it writes) or one store of it (its units are the ones writing that store).
- the owner's words: who looks and what they decide. What the request leaves open is derived from the product and listed under Open rulings.
- what already reports on it (dashboards, report commands, past analyses): material to re-derive, never a source of truth.
- the project's `ui-design-runbook` skill and token rule, where it has them.

## Reading the data

Binds every query, every log file read, every output file and the reply:

- Read-only is held by the connection, never by care: a read-only role or transaction on a server, on a replica where one exists; a read-only open on a local file.
- Every query carries a time limit: `statement_timeout` or its equivalent on a server, `timeout 60 <client>` on a local file (a busy timeout limits only the wait for a lock).
- A large or busy local store is read through one snapshot, taken with the store's own backup command (a file copy of a live database can be corrupt), kept in `work/` under the output directory and deleted before the reply.
- What leaves the store is aggregates, and single rows masked inside the query. Masked: names, emails, message text, prompts, file contents, and whatever else identifies a person or a customer; the query returns a length, a presence flag or a stand-in (`customer 3`) instead. A field is shown only once the owner allowed that field by name; one a view needs is an open ruling, the stand-in shown meanwhile.
- A source that could not be read stays in the census, the gaps and the page as failed, with its error; it is never a zero and never left out.
- The page stays a local file, or a private page on the owner's ask.

## Procedure

1. Purpose. Write who looks, how often, what they decide with it, and the outcome behind the counts. Success rates, return and repeat rates and conversion between stages come first; raw volume supports them. An outcome the data cannot measure heads the gaps.
2. Census. Find every store, log, event trail, report and past analysis bearing on the product, from the code that writes or reads each and from the live data, never from docs alone. One row each: source · how it is read · what it records · first and last record · rows · freshness · what it cannot see. Beside it, the logger census (§ Logging).
3. Work the data. Load the `ultimate` skill and run its § The order over the census: its Absorb reads masked rows by hand; its Design is steps 4–6 here; its Execute is the mock and the design document. Its greenfield covers what the dashboard shows and how; § Reading the data, the project's runbook and a good existing logger still bind. No metric is defined before its conclusions are written.
4. Define the metrics (§ Metric law).
5. Design the views (§ Views).
6. Rank the gaps: every missing, broken or misleading metric, log or trace met on the way, the ones this dashboard does not use included. One row each: id · what is wrong · which decision it misleads · the fix · where the fix belongs (file, event, table). The worst-misled decision ranks first.
7. Design the logging and place its rule (§ Logging).
8. Build the mock (§ The mock), write the design document, run § Checks, reply.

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

## Logging

Every line of this part names a path, symbol, command or count of the target; a sentence that would hold for any project is cut.

- unit: one deployable program (backend, frontend, worker, CLI).
- door: the one module every log line of a unit goes through, `/design:codebase`'s façade for logging. Units sharing a codebase share one door, each entry point opening it under its unit's name.

### Logger census

Per unit, counts per file: loggers constructed · prints and console calls · stock-logger calls · error-tracker calls · swallowed errors (a handler that neither logs, returns nor rethrows). Each column is one command, recorded with its total. A program's own output (a CLI's answer, a protocol frame on stdout) is counted apart: it is no log line.

An existing module that call sites across the unit can import becomes the door: kept and completed, its library, call shape and field spellings unchanged. Of several, the one with the most importers wins unless it cannot meet § The door; the others fold into it. A new module is designed only where none qualifies. The migration orders the files: the door's own gaps, entry points, swallowed errors, then the rest by count.

### The door

One record per door, every field filled; a kept door marks each field `has` or `missing`:

- module: its path, files and exported functions, over the stack's standard or maintained logging library. It alone constructs the logger, writes to stdout, stderr or a file, and calls the error tracker or log shipper.
- before it opens: the one named function that reports a failure earlier than the logger, and its exit code. A door that cannot write says so once on stderr, and the program goes on.
- adapters: each framework, HTTP, database, queue and cloud client in the lockfile → the hook that hands it the door's logger; the language's stock logger, which libraries use, is bridged in.
- call: one logger per module, then level, operation, message, typed fields. The operation is stable and never interpolated: ✗ `"sent invoice 81"` → ✓ `invoice.send.end`, `invoice_id=81`. Field names are constants the writer and the reader share.
- record: `ts level op msg module pid version`, plus the ids of the entities in play; `dur_ms` and `outcome` on an end; `err` on a failure. One shape across units; where kept doors spell a key differently, the one that moves is an open ruling.
- context: the request, run or job id, bound once at each entry; per boundary, its carrier (HTTP header, message attribute, job payload column, child-process variable), so one id follows a piece of work through every unit.
- coverage: a table from the tree, `file:symbol` · operation · level · fields · today (`logged`, `bare`, `silent`): every entry point, outside call (HTTP, database, process, queue, file), state change, decision branch, retry and background job. An adapter covering a whole kind is one row with its site count. A unit of work logs its start and its end; the door catches the uncaught exception.
- levels: what each means here, with one operation of this unit as its example; the one environment variable that sets it; tests and pre-release default to debug.
- errors: type, stack and cause kept, logged once, where handled. A failed read is logged as failed, never as empty.
- redaction: inside the door, denying by default: an undeclared field, or a value shaped like a secret, an email or a body, loses its value, inside nested values and error messages too. Its test sends each through the door and reads the output.
- destination: per environment (test run, local, production) its own, shared by every unit that can reach it; the path or stream, the rotation or retention with its size limit, what production ships where. A program whose stdout is its output logs elsewhere. A browser batches to an endpoint of the backend's door, which redacts again and limits size and rate.
- reading: the command that prints the log and its filter by id, the same for a person and an agent.
- guard: the `facade-<name>` check of `/design:codebase` § Mechanical gates, or the linter's own rule. Given here: its patterns (the census commands), the door's path, the baseline, and each exemption with its reason.

One field, filled for an invented worker:

```markdown
- context: `job_id`, bound by `log.bind_job(job)` in `worker/loop.py:run_one`; arrives in the `jobs.trace_id` column the backend writes from `X-Request-Id`; leaves to the PDF child process as `TRACE_ID` · missing: the child process
```

### Events for the metrics

Each gap whose fix is data no store records gets one row: gap id · unit · operation · fields · the metric's formula over them. Such an event is written at every verbosity and kept, or rolled up, for at least the metric's window. A logging-only run takes the gaps of the target's earlier `design.md` and of the owner's words, else writes `none — no metric asked`.

### The rule

One rule per door, written under `/law:rules` into `rules/` of the output directory: `logging.md` for a project with one door, else `logging-<unit>.md`.

```markdown
---
paths:
  - "<unit dir>/**/*.<ext>"
---

# Every <unit> log line goes through `<door path>`

Binds every agent editing <unit> code; exempt: <the door, the function that reports before it opens, the program's output function>.

- Get the logger with `<import and construct, copyable>`; call it as `<one real call: operation, message, fields>`.
- Log the start and end of a unit of work, every state change, decision, retry, and each outside call <the adapters> do not cover: `debug` <meaning>, `info` <meaning>, `warn` <meaning>, `error` <meaning>.
- Bind `<id>` once at the entry with `<call>`; hand it on through `<carrier>`.
- Log an error once, where it is handled, with its stack: `<call>`.
- Declare a new field in `<file>`, else the door drops its value.
- Never call <print, console, stock logger, library constructor>.
- Move an existing bare call to the door when an edit changes its line.
- Read the log: `<command>`; one piece of work: `<filter>`.
- Guard: `<command>` fails a call outside the door.
- Production: <level, destination, retention>.
```

The guard holds the shell writes on which no path-scoped rule loads. The rule states only what the code does today: a line whose mechanism is missing stays out, and the build step that adds the mechanism adds the line.

- The door exists (the rule's own example compiles or imports in a scratch copy of the unit): place the rule in the project's `.claude/rules/` in this run. Where a `pcm` agent is registered it places the rule, since its guard refuses every other writer; a run that cannot dispatch it returns the rule as the caller's next step. Elsewhere, write it by hand. A rule or orientation-file line already governing logging is merged into it, never left beside it.
- No door yet: the rule waits in `rules/`, and the build order places it in the same change that adds the door, since a rule naming a missing module misleads every agent.

## The mock

`index.html`, self-contained: styles, scripts and data inline, no network request.

- Every tab, ranking and drill-down works.
- Every figure is drawn from one embedded JSON block keyed by metric id (value or series, sample size, window, `as_of`), the list § Checks walks.
- Every view has its loading, empty and failed-source states, reachable from a switch on the page.
- Anything illustrative says so on the element itself and names the gap that keeps it from being real.
- The look comes from the project's runbook and tokens; the charts from a data-visualization skill where one is installed.

## Checks

Run on every file written, before the reply; a logging-only run skips `numbers`, `metrics` and `tabs`. Each prints the three-state line of `/design:codebase` § Protocol (`CHECK <id> PASS|FAIL|ERROR <detail>`):

- `numbers`: every value in the data block equals a second query that reaches it another way (another table, or the raw rows recounted) at the same `as_of` — FAIL lists id and both values, and any figure drawn from outside the block; ERROR when the block parsed empty or a source did not answer.
- `metrics`: every id in the block has its record with every field — FAIL lists id and field; ERROR when no record was parsed.
- `privacy`: no file written, a placed rule included, holds an email address or a value of any masked column, compared inside a script that prints only column and count — FAIL lists them; ERROR when a store or log was read and no masked column was listed, or its values could not be read.
- `tabs`: in a rendered browser, every tab, state and drill-down opened — FAIL on a blank region, a console error or a network request; ERROR when no browser ran.
- `census`: every logger-census command, run again, gives the recorded counts per file — FAIL lists file and both counts; ERROR when a command failed or the unit listed no source file.
- `events`: every gap whose fix is unrecorded data has its event row — FAIL lists the gaps; ERROR when no gap and no `none` line was parsed.
- `rule`: in each placed rule, every path, symbol and command exists, the guard fails a bare print planted in a scratch copy, and `/law:rules check` approves — FAIL lists each; ERROR when a rule the reply calls placed cannot be read or its guard did not run. A placed rule whose guard is still to be built prints PASS with `no guard` and its build step; a waiting rule prints PASS with `waiting` and its build step.
- `globs`: every glob of every rule matches a tracked file (`git ls-files -- ':(glob)<glob>'`), and together they cover every source file of the unit — FAIL lists the empty globs and the uncovered files; ERROR when git listed nothing. A glob of a planned unit is listed as planned.

## Output and hand-off

Written to `/tmp/{project}/observability/<target>/`, `{project}` the target repository's directory name minus any leading dot: `index.html`, `design.md` and `rules/`. Sections of `design.md`, in this order: Purpose · Census · Conclusions, each tied to its data · Metrics · Views, per tab its question, metrics and drill-downs, then the headline · Gaps · Logging: the logger census with its commands, then per unit the door, coverage and migration, then the events for the metrics and each rule with its state (placed at a path, or waiting) · Data for the build (the data model, or the tested queries) · Build order, the door first with its redaction test, guard and rule · Open rulings, each with the recommendation first, then the alternative with its cost. A logging-only run rewrites Logging and its part of Build order and Open rulings in the target's existing `design.md`; with none, the document holds those three.

The reply, short: the mock's path, the design document's path, what the data says in three lines, the worst gaps, each unit's door (kept or new) with its census totals, each rule with its state, the open rulings, the check lines. The owner's corrections change every file they touch, a placed rule included, and rerun § Checks. The placed rule is the run's one edit to the project; building starts only on the owner's word.

A dashboard run that reaches no real data delivers no dashboard and names each source with its error: a dashboard document without the mock, or a mock on invented numbers, is not a delivery. Its logging part still runs, since it reads code.
