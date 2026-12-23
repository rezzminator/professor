# Logging

What `/design:observability` designs for the log door. Every line of the design names a path, symbol, command or count of the target; a sentence that would hold for any project is cut.

The log door is `/design:codebase`'s façade for logging. A unit is one deployable program (backend, frontend, worker, CLI). Units sharing a codebase share one, each entry point opening it under its unit's name; a launcher in another language is part of the door's `before it opens`.

## Logger census

Per unit, three readings, each command recorded with its total:

- Code, counts per file: loggers constructed · prints and console calls · stock-logger calls · error-tracker calls · swallowed errors (a handler that neither logs, returns nor rethrows). The last comes from the linter's rule or a typed pass over the syntax tree, each hit classed: harmless close, converted for the caller, or lost. A program's own output (a CLI's answer, a protocol frame, its words to a person on stderr) is counted apart: it is no log line.
- The log the unit writes today: rows per level and operation, the most frequent operations, rows without a cause or an id.
- Its readers: everything outside the unit that reads the log or sets a rule on its row; the keys they rely on are fixed.

An existing module that call sites across the unit can import becomes the door, kept and completed: library, encoder, call shape and keys unchanged. Modules wrapping one another are one chain, whose door is the one that writes; of several chains the most imported wins unless it cannot meet § The door; the rest fold into it. A new module is designed only where none qualifies. The migration orders the files: the door's own gaps, entry points, lost errors, then the rest by count.

## The door

One record per door, every field filled; a kept door marks each field `has` or `missing`:

- module: its path, files and exported functions; a new door sits on the stack's standard or maintained logging library. It alone constructs the logger, writes a log line anywhere, and calls the error tracker or log shipper.
- output: the one named function a program's words to a person pass; it also logs the failure they tell of.
- before it opens: the one named function that reports a failure earlier than the logger, and its exit code. A door that cannot write says so once on stderr, and the program goes on.
- adapters: each framework, HTTP, database, queue and cloud client in the lockfile → the hook that hands it the door's logger, or, for a client with none, the function every call to it passes; the language's stock logger is bridged in.
- call: one logger per module, then level, operation, message, typed fields. The operation is stable and never interpolated: ✗ `"sent invoice 81"` → ✓ `invoice.send.end`, `invoice_id=81`. Field names are constants the writer and the reader share.
- record: `ts level op msg module pid version`, plus the ids of the entities in play; `dur_ms` and `outcome`, one of the closed words of `doors.md` § Outcomes, on an end; `err` on a failure. A new door uses these keys; a kept one maps each to its own. Two kept doors spelling one key differently are an open ruling.
- context: the request, run or job id, bound once at each entry; per boundary, its carrier (HTTP header, message attribute, job payload column, child-process variable).
- coverage: a table from the tree, `file:symbol` · operation · level · fields · today (`logged`, `bare`, `silent`): every entry point, outside call (HTTP, database, process, queue, file), state change, decision branch, retry and background job. An adapter covering a whole kind is one row with its site count. A unit of work logs its start and its end, at `debug` where its runs per day × row size, estimated here, would fill the log's size limit; the door catches the uncaught exception.
- levels: what each means here, `error` only where the product broke a promise, never for a case of `alarms.md` § Quiet cases, with one operation of this unit; the one environment variable that sets it; tests and pre-release default to debug.
- errors: type, stack and cause kept, logged once, where handled. A failed read is logged as failed, never as empty.
- redaction: inside the door, denying by default: an undeclared field, or a value shaped like a secret, an email or a body, loses its value, inside nested values and error messages too. Its test sends each through the door and reads the output.
- destination: per environment (test run, local, production) its own, shared by every unit that can reach it; the path or stream, the rotation or retention with its size limit, what production ships where. A program whose stdout is its output logs elsewhere. A client sends as `doors.md` § Doors says.
- flood: an operation that fills over a fifth of the log's rows by repeating while one condition lasts is told once, with a count, first and last time; name each one the census found.
- reading: the command that prints the log and its filter by id, the same for a person and an agent.
- guard: the `facade-<name>` check of `/design:codebase` § Mechanical gates, or the linter's own rule. Given here: its patterns (plain greps reproducing the census count of the kinds they cover), the door's path, the baseline, each exemption with its reason, and its failure message.

One field, filled for an invented worker:

```markdown
- context: `job_id`, bound by `log.bind_job(job)` in `worker/loop.py:run_one`; arrives in the `jobs.trace_id` column the backend writes from `X-Request-Id`; leaves to the PDF child process as `TRACE_ID` · missing: the child process
```

## The rule

One rule per door, written under `/law:rules` into `rules/` beside the design document: `logging.md` for a project with one door, else `logging-<unit>.md`.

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
