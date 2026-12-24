# Doors, the one id, destinations

What `/design:observability` step 3 designs. Every line of the design names a path, symbol or command of the target. A program is what `logging.md` calls a unit.

## Doors

A door is the one module every signal of a kind passes. It alone knows the library, the destination and the redaction; the code around it says only what happened.

| Door | Takes | Goes to |
| --- | --- | --- |
| Log | what happened, step by step (`logging.md`) | the log store |
| Error | a broken promise with its stack, grouped by cause: code, place, message with ids, numbers and times removed | the error list; a new cause tells its reader |
| Outcome | the end of each piece of work | the metrics store |
| Usage | units, price, version of the price list | the metrics store |
| Measure | a figure sampled over time: depth, age, size, free space | the metrics store |
| Alarm | a registry row whose condition holds (`alarms.md`) | the owner's channel |
| Audit | who did what to whose data | its own append-only store, longer kept, fewer readers |

- One module may hold several doors; the error door is fed by the log door's error level, so one call does both.
- A client (browser, mobile, extension) has no door to the outside: it batches to an endpoint of the backend's door, which redacts again and limits size and rate.
- A program that dies before its door opens has one named function that says so and exits non-zero.
- Code nobody can edit (a database, a proxy, a container) writes to its own output; one collector reads that, redacts it and hands it to the log store.
- Name each door's bound (queue length, wait), what is dropped first when it is full, never an alarm, and where the drop count shows.

## Shared fields

What makes the command's main law hold. Every signal of every door carries these, the same name, type and unit everywhere, declared once where all doors import them:

| Field | Holds |
| --- | --- |
| `ts` | time in UTC, ISO 8601 with milliseconds |
| `id`, `parent_id` | § The one id |
| `op` | the operation's stable name |
| `part` | the part, by its name on the watch map |
| `asker` | who requested the work: a client's or key's name or id, never the key, an address or a person's name; bound at the first entry and carried with `id` |
| `source` | on a request the project makes: whom it asked |
| `outcome`, `cause` | § Outcomes |
| `dur_ms` | duration in milliseconds |
| `version`, `env` | the running version, the environment |
| `<record>_id` | each record in play |

- A field that cannot apply is left out; one that applies and is not known reads `unknown`.
- A kept door, another program's log, or a product row that serves as an outcome keeps its own keys; one mapping beside the declaration gives each its shared name, type and unit when read. What cannot be mapped is a gap.
- Single rows are kept, and every total is computed from them, never stored alone. Where volume or retention folds or deletes them, the design says which questions die with them, and when, for the owner's ruling.
- The join runs over ids, codes and counts: a question only content could answer is closed by § Privacy, not a gap.

## Outcomes

Every piece of work (a request, a job run, a command, a hook call, an agent run) ends in one word: `done` · `refused` (it said no by design) · `failed` (it broke a promise) · `cut` (stopped from outside); a start without an end reads `lost`. With it, the shared fields, its cause code from a closed list. Where the work's own stored row already proves `done`, that row is the outcome, and only a run that ended otherwise gets a row of its own. Rates, alarms and reports are computed from outcomes, never parsed out of message text.

## The one id

- Born at the first entry: a request, a schedule firing, a command. An id arriving from outside is kept only in the expected form.
- Bound once in the language's task-local context, so every line, error, outcome and usage row carries it without being handed it.
- Carried over every boundary: header, queue attribute, job column, child-process variable, stored row. List each boundary with its carrier and `has` or `missing`.
- Given back: on the response, and in short form on every error a person sees, so "it failed, reference K4TQ-9M2X" (invented) leads to the whole path.
- Kept by a retry and at every hop. Work that starts many others (a batch and its items) gives each its own id and its own as their `parent_id`; one lookup follows both.

## Destinations

Destinations are kinds, not products: log store, error list, metrics store, audit store (beside the metrics store, with its own writer and readers), the owner's channel, and the outside watcher. Take the smallest stack that keeps single rows the reading command can join, and first what the project or its host already runs:

| Project | Log store and error list | Metrics store | Channel | Outside watcher |
| --- | --- | --- | --- | --- |
| Tool, plugin, command line on people's machines | a rotated file, one JSON record per line, and a command that filters it | the tool's own local store, or a SQLite file | the surface already in use: status line, the chat, the command's own answer | the state command, run by the host's scheduler or at the tool's next start |
| Service on one host | a self-hosted error tracker that also takes logs (the Sentry protocol: GlitchTip, Bugsink, Sentry) or the host journal with a reader command | a separate database, writer and reader roles apart | mail or push to the phone | a scheduled job on another machine, or the code host's scheduled workflow, whose failure sends mail |
| Several hosts or a team | OpenTelemetry into the stack the team runs or rents | the same | the team's alerting service | the provider's outside probe |

Check a product's current state in its own docs before choosing it, and give its cost, memory and upkeep in one line. The metrics store stands apart from the product's own database wherever a full or broken product database would blind the watch.

- Environments: production alone interrupts, a marked drill excepted; a staged version sends the same signals to its own place, marked; tests write to the test run's own place.
- Reading: one command reads every store and joins them by id, time and any shared field, with filters and grouping, the same for a person and an agent, its output parseable; each of the eight questions is one call of it, or of a command that already answers. It reads with its reader's own rights, a store closed to him named as missing. It opens with what it looked at (sources, span, rows) and what is missing. A source that could not be read exits non-zero, or gives the failure line an outside contract defines.
- Investigating: one command or runbook that takes an alarm, a reference or an id and gives the chain: trigger, each hop, what failed, what the person saw, whether they recovered.

## Privacy, retention, budget

- Every field a door accepts is declared; an undeclared field loses its value, inside nested values and error texts too. Ids, codes, counts, durations, lengths pass; names, addresses, message text, prompts, file contents, tokens never do.
- Per store: what personal data it can hold, who can read it (checked against the mode of the file and of every folder above it, or the role's grants), how long it is kept, what deletes it, and what happens to it when a person asks to be erased.
- Per kind: volume a day, size limit, and the point that enforces each; the added time per piece of work, measured. The watch's own stores are backed up or named as losable.
