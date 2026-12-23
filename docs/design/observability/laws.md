# The laws of observability

Why each law of [`/design:observability`](../../../templates/global/commands/design/observability.md) § Laws exists: the failure it prevents, and why it has this shape and not a nearby one. The command holds each law's text; the headings here are its names.

## Contents

- [The idea behind the set](#the-idea-behind-the-set)
- [What is watched](#what-is-watched)
- [What a signal says](#what-a-signal-says)
- [What may interrupt](#what-may-interrupt)
- [The watcher itself](#the-watcher-itself)
- [The five quiet cases](#the-five-quiet-cases)
- [Evidence](#evidence)

## The idea behind the set

The common belief is that a project is badly observed because signals are missing. In the systems examined most signals existed: nobody was reached by them, or they lied. So the design starts at the reader (who must learn what, how soon, and what they do), then takes the outcome each unit of work records, then the doors, then what may interrupt, then the proof that each signal arrives and each quiet case stays quiet. A dashboard is one place to show a watch row, never the design, so the command draws one only where the user asks for it by name.

The design is tried on the project's own past: defects a person had to report are replayed through it, on cases held back from the design; where none of those is real, invented faults, labelled so, stand in. A design judged on the cases it was drawn from always passes.

## What is watched

### Reader first

**Prevents:** reports, folders and pages that are written for months and opened by nobody.

Collecting first and finding a reader later is the natural order, and it is how such files appear. Naming the reader and the next action before the signal exists removes them at the design. The log lines that explain a piece of work share one row per unit, because they have one reader, who comes with an id and needs the whole path: a row per line would name that reader again each time, and deleting the lines would leave the path with holes. `debug` is exempt because whoever is already investigating switches it on.

### Outcome

**Prevents:** a product that cannot say how often it succeeds, because the end of its work was never written down.

A missing outcome cannot be repaired later: no amount of log lines recovers how past work ended. The list of words is closed so that outcomes can be counted, and `refused` and `cut` are kept apart from `failed` so that a success rate does not fall when the product says no by design. Parsing a number out of message text breaks silently at the next rewording.

### User first

**Prevents:** a night alarm for high memory while customers notice nothing, and silence while work arrives late.

A cause can be harmful or harmless; what the user feels is harmful by definition, and it also covers the causes nobody thought of. The exception is a cause that ends in a loss that cannot be undone once the user feels it.

### Absence

**Prevents:** a stopped job that raises no error, because an error needs something running to raise it.

The judge has to be another part than the one that stopped: a scheduler that died cannot report its own missed run.

### Growth

**Prevents:** a watch list filled from a catalogue of things one could measure, whose noise hides the few rows that matter.

A blind escape proves that a row was missing, and an incident that one was wrong. A guess proves nothing, and each row costs attention for as long as it exists.

## What a signal says

### Blame

**Prevents:** an error level nobody reads, because most of its lines describe a person's mistake or a closed browser tab.

The test is whether the product broke a promise, not whether an exception was thrown. A quiet case still leaves an outcome, so a burst of refusals, which can be a defect after all, stays visible. The caller asking for what cannot exist is named because it looks like refused input: when the caller is the product's own code, the refusal is the first sign of a defect.

### Unknown is said

**Prevents:** a reader who takes a blind instrument for a healthy system.

A failed read turned into zero is the costliest lie here, since it reassures. The coverage line comes first in a report because a reader stops at the first good news, and the exit code is non-zero because a scheduled reader sees nothing else.

### Once

**Prevents:** one lasting condition written so often that it hides every other line.

The count and the two times hold all that the repetitions say. Grouping by cause needs ids, numbers and times removed, or every occurrence becomes its own group.

### One thread

**Prevents:** an investigation that ends at a queue or a child process, where the id was not handed on.

One id across every boundary is cheap when each boundary is designed and close to impossible to rebuild from timestamps.

### Enough to explain

**Prevents:** the answer "add a log line and wait until it happens again".

The measure is a question a reader can answer, not a number of lines. Content stays out because the ids, lengths and classes explain nearly every failure, and stored text is a privacy loss on each of them.

## What may interrupt

### Registry

**Prevents:** thresholds scattered through the code and alarms whose receiver does not know what to do.

One registry can be read, reviewed and checked by its schema. The first action is the test of the alarm: where nobody can name it, the row belongs on a surface.

### Environment

**Prevents:** a test machine teaching its owner to ignore the channel.

The other environments keep recording, since a fault seen there is worth finding, just not worth waking for.

### Drill

**Prevents:** an alarm path that broke unnoticed, whose silence reads as health.

Causing the fault proves the alarm arrives; causing the quiet case proves it does not cry. Either half alone is satisfied by a broken alarm: one that never fires, or one that always does. It runs at release because that is when the path changes.

### False alarm

**Prevents:** muting, which removes the noise and the next real warning together.

Fixing the condition and keeping the case beside the row makes the same false alarm a tested case.

## The watcher itself

### Never in the way

**Prevents:** a slow log destination or a full queue that stops the product it watches.

Bounds force a choice between waiting and dropping; dropping is right as long as the drops are counted, which the next law shows to the reader.

### Loss is told

**Prevents:** a report that looks complete although part of its data never arrived.

A warning in the log reaches only someone who already suspects the loss. The reader of the number is the one misled, so the loss stands in the same view as the number.

### Watched from outside

**Prevents:** a dead alarm path that is noticed only through the incident it missed.

Nothing can report its own death. A small tool with no second machine is allowed the weaker form, a state check run by a person, provided the design says how long the silence can last.

### Privacy

**Prevents:** personal data in a log, where it is copied, shipped and kept beyond every deletion.

Denying by default at the one door fails safe: a new field shows up without its value until somebody declares it. A list of forbidden names fails open at the first field nobody thought of.

### Budget

**Prevents:** a disk filled by the logs, a bill nobody expected, a hot path slowed by its own recording.

A limit without a point that enforces it is a wish. The cost per unit of work is measured, because a guess is usually made for one line and paid for all of them.

## The five quiet cases

The five of Blame were read out of one product's fixes that quieted false alarms, then tried on later fixes they were not drawn from, and held.

The limit: one product, few cases, one reader. A project's own false alarms decide.

## Evidence

From this repository's own logs, `pfm` and `callmeter`.

### A signal nobody is sent to

The weekly report over the plugin logs ran ten times and no person or agent had opened one. Behind Reader first.

### A report that read nothing looks like health

Eight of those ten reports hold no row, since the job rotated the logs before it read them. Each prints its empty headings and exits zero. Behind Unknown is said.

### Loss kept as a warning is loss untold

In 47 days `callmeter` logged 21,785 errors and 23,624 transcript faults, 12,437 of them in one week. Twelve chats ever queried the faults, and the reports computed from that data do not mention them. Behind Loss is told.

### Volume hides

One `pfm` warning, "the cost ledger holds lines that are not rows", was written 153,711 times in 11 days, 56,882 of them in one day: 63% of all `pfm` warnings. Behind Once.

### Work whose end was never recorded

Of 34,979 sub-agent runs in the `callmeter` store, 30,715 carry no readable outcome, so no success rate, forecast or alarm can be built on them. Behind Outcome.

### Reading happens where a command exists

The `pfm` log was read 372 times in 54 chats by agents diagnosing something, because `pfm log` filters by chat; the scheduled report files, over the same period, never. Behind the `ask` reach and the Reading part of step 5.
