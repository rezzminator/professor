---
name: design:observability
description: Designs how projects are watched — who learns what, how soon, from which signal; `/design:observability [logging|dashboard] <project|subsystem>`, "design our observability", "one logger everywhere", "why did nobody notice", before building monitoring; `dashboard` only where the user names one. Returns a design document and its rules, placed or waiting; edits no code. Tests → /design:test-suite.
argument-hint: "[logging|dashboard] <project|subsystem>"
---

# Observability

Work from the reader back to the signal, never from the data forward to a page.

Modes, by the first argument:

- none: the whole design. It draws no dashboard, page or mock and offers none.
- `logging`, or an ask about logging alone: the logger census of step 2, then § Logging, its rule placed. The document holds Logging with each rule's state, its part of Build order, and Open rulings.
- `dashboard`, only where the user asks for a dashboard: read `$DESIGN/dashboard.md` whole and follow it; § Reading the data and § Logging bind it.

The design record, read from disk:

```bash
DESIGN="$(cd "$(dirname "$(readlink -f "$HOME/.claude/commands/design/observability.md")")/../../../../docs/design/observability" && pwd)"
```

Run it first; when it fails, or `$DESIGN` lacks `laws.md` or `dashboard.md`, stop and report `DESIGN-UNREACHABLE <the directory the cd tried>`. In every mode read `$DESIGN/laws.md` whole before the first step: per law of § Laws, the failure it prevents and why it has this shape.

## Inputs

- target: a project, or one subsystem.
- live tree: the entry registries (routes, commands, jobs, queues, hooks), build and deploy configuration, settings schema, read from code, never docs or memory.
- fix history: version control, issue tracker, incident notes: what broke and who noticed.
- live records: every log, store, error tracker, alarm and report the project has (§ Reading the data).
- orientation file: privacy rules, environments, who operates it; each absent one is an Open ruling.
- owner: the rulings of step 9.

## Terms

- unit: one deployable program (backend, frontend, worker, CLI).
- unit of work: what a unit does once, with a start and an end: a request, a job run, a command, a hook call, an agent run.
- outcome: how a unit of work ended, one word of a closed list: `done`, `refused` (it said no by design), `failed` (it broke a promise), `cut` (stopped from outside); a start without an end reads `lost`.
- signal: one recorded thing, of one kind: outcome · log line · measure (a number sampled over time: queue depth, disk, age) · error report (failures grouped by cause) · heartbeat (proof something still runs) · state check (a command answering "is it healthy now") · alarm (a condition that interrupts).
- reach: how a signal gets to its reader: `interrupt` (pushed; someone acts now) · `surface` (shown where the reader already looks: a status line, a report's head, a daily mail) · `ask` (answered by one command when asked).
- watch row: one thing somebody must learn, with its signal and reach.
- door: the one module every signal of a kind goes through.
- blind escape: a defect a person met or reported before any signal told of it.
- false alarm: an interrupt after which nobody had anything to do.
- quiet case: a condition that looks like a failure and must not interrupt; Blame lists five.

## Laws

### What is watched

- Reader first: every signal but a `debug` line serves a watch row naming who reads it and what they do next. The log lines that explain a unit of work share one standing watch row per unit: its reader is whoever investigates a piece of work by its id, its reach `ask`, its first action the command that prints that work's path. A signal serving no row is deleted or drops to `debug`. A file, folder or page nobody is sent to is not a reach.
- Outcome: every unit of work records exactly one outcome, with its cause code, duration and ids, in a store that can be counted. Rates, alarms and reports derive from outcomes; a number parsed out of message text is refused.
- User first: interrupts sit on what the user of the product feels (work failed, late, missing, wrong); a cause inside the machine (memory, retries, queue depth) is surfaced, and interrupts only where it foretells a loss nobody can undo in time (a full disk, a stale backup, an expiring certificate).
- Absence: whatever should happen on a schedule or after another event has a limit after which its not happening is the signal, judged by something other than the thing that stopped.
- Growth: the watch list grows from evidence only: a blind escape or an incident adds a row or repairs one; a new feature adds its outcomes, and a row where someone must learn of it.

### What a signal says

- Blame: `error` means the product broke a promise and someone should act. Five quiet cases stay below it, recorded as outcomes and alarmed only as a burst: the person's own refused input · the client that left · a retry still granted · an optional part that fell back · the monitor's own hiccup under its floor (the misses in a row it allows). A caller asking for what cannot exist is a defect of the caller, and an error.
- Unknown is said: a source that could not be read, a window with lost records, a value never measured, each reads as itself, never as zero, empty or healthy. Every report opens with what it looked at (sources, span, rows) and what it lost; zero rows where rows must exist is `could not look`, exiting non-zero.
- Once: one lasting condition is one signal with a count, first and last time, however often code meets it. Errors group by cause: code, place and message with every id, number and time removed.
- One thread: one id follows a piece of work through every unit, queue, child process and store, so one command prints its whole path in order.
- Enough to explain: from the records alone, without a rerun or an added log line, a reader can tell what was asked, what was decided and why, which outside call answered what, and how it ended. Content is told by id, length and class, never by its text.

### What may interrupt

- Registry: an alarm is a row of one registry in code: condition · threshold and window · grouping · channel · environment · first action · quiet case. With no first action it is surfaced instead.
- Environment: only the one that serves people interrupts; every other records the same signal elsewhere.
- Drill: every alarm is proven twice: its fault caused, and the alarm seen arriving at its channel; its quiet case caused, and nothing arriving. The drill is a command, run at release.
- False alarm: a defect with an owner, fixed at its condition, never muted, its case added as the row's quiet case.

### The watcher itself

- Never in the way: recording neither delays nor fails the work it records: bounded queue, bounded wait, drops counted by kind.
- Loss is told: a drop, a failed write, an unreadable source shows on the surface that uses the data, in the same view as the number it makes wrong; a warning in a log is not telling.
- Watched from outside: a heartbeat judged by a separate process, machine or service tells of a dead alarm path; where the project has none, the state check a person runs does, and the design says how long a dead path stays unknown.
- Privacy: redaction sits in the door and denies by default. The design lists every personal or secret field, each kind's retention, and who can read it.
- Budget: per kind, volume a day, size limit and retention, with the point that enforces each; the added cost per unit of work, measured.

## Reading the data

Binds every query, file read, output and reply. `work/` is `/tmp/{project}/observability/<target>/work/`, `{project}` the target repository's directory name minus any leading dot; it alone holds raw data, deleted once the owner accepts or drops the design.

- Read-only is held by the connection: a read-only role, transaction or open, on a replica where one exists. A production system is read only through access the project already grants for reading.
- Every query on a live store has a time limit: `statement_timeout` or its equivalent on a server, `timeout 60 <client>` on a local file (a busy timeout limits only the wait for a lock).
- A large or busy local store is read through one snapshot in `work/`, taken by the store's own command in one read transaction and a single step (SQLite: `VACUUM INTO`, or a backup of all pages at once; a stepped backup restarts at every write, a file copy can be corrupt), its time limit set by its size.
- What leaves a source, for an output or your context, is aggregates, or single rows masked inside the query or script that reads them: no name, email, message text, prompt, file content or whatever else identifies a person or customer; a length, a presence flag or a stand-in (`customer 3`) comes instead.
- A source that could not be read stays in the census as failed, with its error, never left out.

## Procedure

Step 3's lists and what it puts aside come first; then the rest of steps 1–3 together, then 4–10 in order.

### 1. Read the product

- Entries: from the registries, every capability, its unit of work, who triggers it, and the promise a user would say it broke. An empty pass is `DERIVE-FAILED` until its enumerator provably ran.
- Boundaries: every crossing between units, processes, queues, schedules and outside services, and what it carries across.
- Environments, and who operates each: a person, an agent, nobody.

### 2. Census of signals

One row per signal the project has: kind · where written · what it says · rows and span · its reader · when it was last read, from evidence (access log, command history, agent transcripts), else `unknown`; the command behind each count recorded. Every alarm: times fired, and what was done each time; where step 3 put its case aside, the count alone, the case staying closed until step 8. Beside it § Logger census. Mark: no reader, no first action, reads healthy on nothing, floods, says error in a quiet case. A signal floods when it is over a fifth of its kind's rows through repeating within one unit of work or standing outside any; a line written a fixed number of times per unit of work (its start, its end) never does.

### 3. Blind escapes and false alarms

1. From the fix history, list fixes by date and one-line title only, sorted by what the title says: blind escapes (a defect a user or operator met) and false alarms (a fix that quieted a signal).
2. Put the newest third of each list aside at once, unopened, for step 8. With fewer than six blind escapes listed, put none of them aside and use all of them in step 4; step 8 then replays invented faults, one per entry, labelled so.
3. Open the rest alone and record, per blind escape: what went wrong · since when · who noticed, and how · what record existed then · how long nobody knew; per false alarm: its case, and which quiet case of Blame it is, or a new one. A fix that turns out to be neither leaves its list.

### 4. The watch list

From the promises, the cases step 3 opened (those put aside stay closed) and the owner's own decisions, one row each, worst harm first, then the standing row of Reader first per unit:

`<id> · who learns · what, in their words · how soon · signal and its kind · condition · reach and place · first action · if the signal dies`

Filled for an invented invoicing product:

```text
invoices-stopped · owner, by phone · "customers are not getting invoices" · 15 min · outcome invoice.send · fewer than 1 done in 15 min while orders arrive · interrupt, push message · open `billing trace --last-failed invoice.send` · the external watcher reports the missing heartbeat within 10 min
```

A row an outcome can answer uses the outcome; a new measure is added only for what no unit of work ends with. Keep the interrupts few enough that each is acted on.

### 5. Outcomes, signals and doors

- Outcomes: per unit of work, its operation name, its closed cause codes with the word each belongs to, its fields and ids, what marks one `lost`, and where the row lives: a table of the product's store, else a log record kept as long as the longest window that counts it.
- The door per kind (outcome, measure, error report, alarm, heartbeat, state check): module, call, destination per environment, its bound and its drop count. One module may hold several kinds; the logging door is § Logging. A kind the project does not need is `none — <reason>`: a small tool often needs outcomes, one log and one state check. An outside service or library is chosen from its current docs, its cost named.
- Alarms: per `interrupt` row, its registry row and its drill command; the heartbeat, and what judges it.
- The thread: the id, where it is born, and per boundary its carrier.
- Reading: `ask` rows get one command per question, the same for a person and an agent, with an output an agent can parse: one piece of work by id, the last failures of an operation, outcomes over a window.

### 6. Logging

§ Logging.

### 7. Refused shapes and rules

§ Refused shapes, § Rules.

### 8. Replay

Open what step 3 put aside and record the fields it names; a fix that turns out to be neither is a row `neither`, counted apart. When no blind escape put aside proves real, replay invented faults, one per entry, labelled so, as with fewer than six listed. Run each blind escape through the design as written, changing nothing yet: `escape · how long nobody knew · watch row that tells · told after · would the records explain it`; and each false alarm: `case · silent, or still interrupts`. Give the totals before any repair, saying how many cases were real and how many invented. Then repair the design for each miss, marking the rows it added. This table opens the document.

### 9. Owner review

The owner rules: every interrupt, its channel and quiet hours; thresholds; what personal data may be recorded, for how long, who reads it; outside services and their cost; what is left unwatched. Present each in one plain line, recommendation first; each ruling moves from Open rulings into its section. With no owner present the document is marked `DRAFT — unruled`.

### 10. Rules

Write each into `rules/` and place it (§ Rules).

## Logging

Every line of this part names a path, symbol, command or count of the target; a sentence that would hold for any project is cut.

The logging door is `/design:codebase`'s façade for logging. Units sharing a codebase share one, each entry point opening it under its unit's name; a launcher in another language (a shell wrapper) is no unit but part of the door's `before it opens`.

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
- record: `ts level op msg module pid version`, plus the ids of the entities in play; `dur_ms` and `outcome`, one of the closed words of § Terms, on an end; `err` on a failure. A new door uses these keys; a kept one maps each to its own. Two kept doors spelling one key differently are an open ruling.
- context: the request, run or job id, bound once at each entry; per boundary, its carrier (HTTP header, message attribute, job payload column, child-process variable).
- coverage: a table from the tree, `file:symbol` · operation · level · fields · today (`logged`, `bare`, `silent`): every entry point, outside call (HTTP, database, process, queue, file), state change, decision branch, retry and background job. An adapter covering a whole kind is one row with its site count. A unit of work logs its start and its end, at `debug` where its runs per day × row size, estimated here, would fill the log's size limit; the door catches the uncaught exception.
- levels: what each means here, `error` held to the Blame law, with one operation of this unit; the one environment variable that sets it; tests and pre-release default to debug.
- errors: type, stack and cause kept, logged once, where handled. A failed read is logged as failed, never as empty.
- redaction: inside the door, denying by default: an undeclared field, or a value shaped like a secret, an email or a body, loses its value, inside nested values and error messages too. Its test sends each through the door and reads the output.
- destination: per environment (test run, local, production) its own, shared by every unit that can reach it; the path or stream, the rotation or retention with its size limit, what production ships where. A program whose stdout is its output logs elsewhere. A browser batches to an endpoint of the backend's door, which redacts again and limits size and rate.
- reading: the command that prints the log and its filter by id, the same for a person and an agent.
- guard: the `facade-<name>` check of `/design:codebase` § Mechanical gates, or the linter's own rule. Given here: its patterns (plain greps reproducing the census count of the kinds they cover), the door's path, the baseline, each exemption with its reason, and its failure message.

One field, filled for an invented worker:

```markdown
- context: `job_id`, bound by `log.bind_job(job)` in `worker/loop.py:run_one`; arrives in the `jobs.trace_id` column the backend writes from `X-Request-Id`; leaves to the PDF child process as `TRACE_ID` · missing: the child process
```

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

## Refused shapes

Each is a rule in the project's linter, or a check in the one script of `/design:codebase` § Mechanical gates where the linter cannot express it, with one planted violation; what the tree already holds sits in a shrink-only baseline. The message says what to write instead and names the rule.

| Shape | Held | Found by |
| --- | --- | --- |
| Second path: a log, error report, alarm or outcome sent outside its door | door | call pattern outside the door's module |
| Swallowed failure | Outcome | linter rule or typed pass: a handler that neither records, returns nor rethrows |
| Work without an outcome | Outcome | an entry of the registries with no operation in the outcome list |
| Quiet case at `error` | Blame | an error-level call in a branch on a refusal, abort or granted retry |
| Failed read shown as zero or empty | Unknown is said | a handler returning a zero value or empty collection |
| Report without its coverage line | Unknown is said | a report command exiting zero on an empty source |
| Id or free text in an operation or group key | Once | an interpolated operation name |
| Flood | Once | an operation that floods, as step 2 defines it, in the test run's log |
| Alarm missing a field | Registry | the registry's schema |
| Signal without a reader | Reader first | a registered outcome, measure or alarm naming no watch row |
| Undeclared field, personal value | Privacy | the door's redaction test |

## Rules

A rule gives the agent changing the product this project's own answer at the file it is writing.

- Which: one per concern with evidence in this run (an escape, a shape's violation count, an owner's ruling). No evidence, no rule. It never repeats an always-on rule or another file's text.
- Kinds, an open list: logging (§ Logging) · outcomes, on files holding units of work: how one ends, the cause codes, the quiet cases · alarms, on the registry and its conditions: what may interrupt, the drill · new entries, on the registries: what a new route, command or job must bring · investigating, on the read commands and their runbook: how to find what happened from an id, what may never be printed.
- Shape: it opens on the moment of the mistake: the right call, copyable; one `✗ <what the writer was about to type> → ✓ <what to write>` per mistake; limits; last the guard's command and what review alone holds.
- Guard and placement: `/law:rules` § Placing a rule from a design. The pointer line goes in the orientation file. A rule whose door is not built waits for that build step.

## Checks

Run on every file written, before the reply; a `logging` run runs `census`, `privacy`, `rule`, `globs`. Each prints `CHECK <id> PASS|FAIL|ERROR <detail>`:

- `rows`: every watch row has every field, its signal is in Outcomes, signals and doors, its first action is a command or an act a person can do — FAIL lists them; ERROR when no row was parsed.
- `entries`: every entry of step 1 has an outcome or `no outcome — <reason>` — FAIL lists the rest; ERROR when the enumerator read nothing.
- `readers`: every signal of the census and of the design names a watch row, or is marked deleted or `debug`; the standing row of Reader first counts for a log line inside a unit of work, never for a flood or a line outside one — FAIL lists the rest; ERROR when no signal was parsed.
- `replay`: every case put aside has its row, and the totals of real, invented and `neither` equal the rows — FAIL lists the rest; ERROR when no blind escape put aside proved real and no invented fault stands in.
- `census`: every census command, run again, gives the recorded counts, a live source only growing — FAIL lists each difference; ERROR when a command failed or a unit listed no source file.
- `privacy`: no file written outside `work/`, a placed rule included, holds an email address or a masked field's value, one under 8 characters matched as a whole word, compared inside a script that prints only field, count and how many values it left out as fixed words of the program — FAIL lists them; ERROR when a store or log was read and no masked field was listed, or its values could not be read.
- `rule`, `globs`: the two checks of `/law:rules` § Placing a rule from a design. The logging rule's planted violation is a bare print; its `globs` also FAILs on a source file of the unit no glob covers, listing it.

## Output and build order

Write to the path the request names, else `<the project's design-doc directory, else docs/design>/<target>-observability/design.md`, its rules in `rules/` beside it. A document holding figures from private data goes to `$HOME/.local/state/pfm/designs/{project}/observability/<target>/` instead, and the reply says so. A `logging` run that finds the target's `design.md` at either path rewrites in it Logging, its part of Build order and Open rulings, and every other sentence the run makes false; any other run renames a `design.md` it finds to `design-<its date>.md`, never overwriting it. The placed rules and their pointer lines are the run's only edits to the project. Sections, each `## <n>. <name>`:

1. Replay: the totals and the table
2. Watch list
3. The product read: entries, boundaries, environments
4. Census: signals with their readers, the blind escapes, the false alarms by case
5. Outcomes, signals and doors
6. Logging: the logger census with its commands, then per unit the door, coverage and migration
7. Alarms: the registry, the drill, the heartbeat
8. Reading: the commands
9. Privacy, retention and budget
10. Refused shapes, with today's counts
11. Rules: per rule its file, scope, evidence, guard, pointer line and state (placed at a path, or waiting for a build step or a ruling)
12. Build order
13. Not watched: what is left out, and who learns of it how
14. Open rulings: each with the recommendation first, then the alternative with its cost

A section with nothing to design has `none — <reason>` as its whole body.

Build order, each phase ending on something the owner can see:

1. What lies today: reports that read healthy on nothing, floods, quiet cases at `error`, alarms with no action. No new signal before this.
2. The logging door with its redaction test and guard; the thread across every boundary.
3. Outcomes for every unit of work, worst promise first, with the guard of Work without an outcome.
4. The reading commands.
5. Surfaces: the loss line on every report, the status line or daily mail.
6. The heartbeat and its outside judge, then the alarm registry, each alarm landing with both halves of its drill.
7. The remaining shapes' guards.

Each waiting rule lands in the phase that builds the last thing it names.

The reply, short: the document's path; the path and size of `work/`; the replay totals in one line; the worst things nobody would learn today; the interrupts proposed; each rule with its state; the open rulings; the check lines. A `logging` run gives each unit's door, kept or new, with its census totals in place of the replay, the worst things and the interrupts.
