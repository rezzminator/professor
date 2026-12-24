# The laws of observability

Why each law of [`/design:observability`](../../../templates/global/commands/design/observability.md) § Laws, and the main law above them, exists: the failure it prevents, and why it has this shape and not a nearby one. The command holds each law's text; the headings here are its names.

## Contents

- [The idea behind the set](#the-idea-behind-the-set)
- [The laws](#the-laws)
- [The quiet cases](#the-quiet-cases)
- [Evidence](#evidence)

## The idea behind the set

Two beliefs each fail alone. "Collect everything" ends in stores nobody opens and alarms nobody trusts; "keep only the few signals with a known reader" ends in a defect nobody can explain, because the part that broke was never thought of. The set takes one half of each: records are complete, interrupts are few. A record costs storage and is there on the day it is asked for; an interrupt costs a person's attention each time, so it alone has to earn its place.

Most signals of a badly watched project exist already: nobody was reached by them, or they lied. So a run first maps what exists and what each part lacks, repairs what misleads, and calls nothing watched until a signal was read where it was meant to arrive. A dashboard is one place to show an answer, never the design, so the command draws one only where the owner names it.

The result is tried on the project's own past: defects a person had to report are replayed through it, on cases held back from the design; where too few of those are real, invented faults, marked so, stand in. A design judged on the cases it was drawn from always passes.

## The laws

### The main law

**Prevents:** records that are all there and still cannot answer, because each store names, times or counts things its own way.

No design can list what its owner will ask, so it fixes the joins and leaves the questions open: shared fields over single rows answer any of them, while a stored total answers the one it was computed for. A kept log is mapped when read, not renamed, since its readers rely on its keys. The proof uses questions the design was not made for, because the eight pass on any design drawn from them.

### No gap

**Prevents:** the part nobody thought of, failing in silence.

A watch list grown from past defects covers only what already hurt once. A catalogue asks about each kind of part, so no past defect is needed first. Asking everything is affordable because records are cheap and only interrupts cost attention: the records are complete, the interrupts few. A written reason for a missing signal is allowed because it can be read and disputed; a gap passed over cannot.

### Both sides

**Prevents:** a fault each end blames on the other, and an asker nobody knew of, broken by a change.

One end cannot count what never arrived; two counts compared can. Code does not know every asker, and traffic does not show the source used once a year, so the lists are made from both and their difference is read.

### One door

**Prevents:** a second path, where redaction, ids and loss counts do not apply and which no reader knows to open.

Whatever must hold for every signal of a kind is written once, in the door; a rule repeated at each call site is broken at the first one that forgets it. The door is a module and not a convention, so a check can find what goes around it.

### One id

**Prevents:** an investigation that ends at a queue or a child process, where the id was not handed on, and the answer "add a log line and wait until it happens again".

One id across every boundary is cheap when each boundary is designed and close to impossible to rebuild from timestamps. The user can quote it because the person who met the failure is often the only one who knows it happened. What the path must hold is measured by the questions it answers (what was asked, what was decided and why, which outside call answered what, how it ended), not by a number of lines.

### Outcome

**Prevents:** a product that cannot say how often it succeeds, because the end of its work was never written down.

A missing outcome cannot be repaired later: no amount of log lines recovers how past work ended. The list of words is closed so that outcomes can be counted, and `refused` and `cut` are kept apart from `failed` so that a success rate does not fall when the product says no by design. Parsing a number out of message text breaks silently at the next rewording. Where the work already leaves a row that proves `done`, a second row per run doubles the writes and tells nothing new.

### Unknown is said

**Prevents:** a reader who takes a blind instrument for a healthy system.

A failed read turned into zero is the costliest lie here, since it reassures. What a report looked at and what is missing comes first in it because a reader stops at the first good news, and the exit code is non-zero because a scheduled reader sees nothing else; where an outside contract fixes that code, its reader looks at the failure line the contract defines.

### Absence is a signal

**Prevents:** a stopped job that raises no error, because an error needs something running to raise it.

The judge has to be another part than the one that stopped: a scheduler that died cannot report its own missed run.

### Interrupt for little

**Prevents:** a channel its owner learned to ignore, and reports, folders and pages written for months and opened by nobody.

- Few: each alarm costs attention for as long as it exists, so one added on a guess hides the ones that matter. An incident proves that a row was missing or wrong.
- Named reader and first act: they are the test of an interrupt. Where nobody can name the act, the row belongs on a surface, and what waits must wait where its reader already looks.
- What people feel: a cause can be harmful or harmless; what the user feels is harmful by definition, and it also covers the causes nobody thought of. The exception is a cause that ends in a loss that cannot be undone once the user feels it.
- Told once: one lasting condition written again and again hides every other line, while a count with the first and last time holds all that the repetitions say. Grouping by cause needs ids, numbers and times removed, or every occurrence becomes its own group.
- Quiet cases stay below an error: the test is whether the product broke a promise, not whether an exception was thrown. Their outcome is still recorded, so a burst of refusals, which can be a defect after all, stays visible. A caller of ours asking for what cannot exist looks like refused input, and is the first sign of a defect.
- One registry: thresholds scattered through the code cannot be read, reviewed or checked together.
- Production alone: a test machine that interrupts teaches its owner to ignore the channel. The other environments keep recording, since a fault seen there is worth finding, just not worth waking for.
- Repaired, never muted: muting removes the noise and the next real warning together, while the case kept beside its row makes the same false alarm a tested one.

### Seen, not assumed

**Prevents:** a signal that code writes and no destination ever received.

Between the call and the store stand a level, a filter, a queue, a key and a network, and each can lose the signal without the code looking wrong. So only a reading at the destination, by the command its reader will use, counts. For an alarm it takes two: causing the fault proves it arrives, causing the quiet case proves it does not cry. Either half alone is satisfied by a broken alarm, one that never fires or one that always does. The drill runs at each release because that is when the path changes.

### Watched from outside

**Prevents:** a dead alarm path that is noticed only through the incident it missed.

Nothing can report its own death. A tool on people's machines, with no second one, is allowed the weaker form, a state command run at the next use, provided the design says how long the silence can last.

### Never in the way

**Prevents:** a slow log destination or a full queue that stops the product it watches, and a report that looks complete although part of its data never arrived.

Bounds force a choice between waiting and dropping; dropping is right as long as the drops are counted. A warning in the log reaches only someone who already suspects the loss: the reader of the number is the one misled, so the loss stands in the same view as the number.

The same holds for cost: a disk filled by the logs, a bill nobody expected and a hot path slowed by its own recording are the watch harming its product. A limit without a point that enforces it is a wish, and the cost per piece of work is measured, because a guess is usually made for one line and paid for all of them.

### Privacy

**Prevents:** personal data in a log, where it is copied, shipped and kept beyond every deletion.

Denying by default at the one door fails safe: a new field shows up without its value until somebody declares it. A list of forbidden names fails open at the first field nobody thought of. Content stays out because ids, lengths and codes explain nearly every failure, and stored text is a privacy loss on each of them.

### It stays complete

**Prevents:** a map that was true on its first day only.

Each new route, job or service is a new gap, made by someone who never read the map. A gate that lists the parts again from the registries meets that person at the moment of the change; a document or a yearly review does not.

## The quiet cases

The five of [alarms.md](alarms.md) § Quiet cases were read out of one product's fixes that quieted false alarms, then tried on later fixes they were not drawn from, and held.

The limit: one product, few cases, one reader. A project's own false alarms decide.

## Evidence

From this repository's own logs, `pfm` and `callmeter`.

### A signal nobody is sent to

The weekly report over the plugin logs ran ten times and no person or agent had opened one. Behind Interrupt for little.

### A report that read nothing looks like health

Eight of those ten reports hold no row, since the job rotated the logs before it read them. Each prints its empty headings and exits zero. Behind Unknown is said.

### Loss kept as a warning is loss untold

In 47 days `callmeter` logged 21,785 errors and 23,624 transcript faults, 12,437 of them in one week. Twelve chats ever queried the faults, and the reports computed from that data do not mention them. Behind Never in the way.

### Volume hides

One `pfm` warning, "the cost ledger holds lines that are not rows", was written 153,711 times in 11 days, 56,882 of them in one day: 63% of all `pfm` warnings. Behind Interrupt for little and the flood line of [logging.md](logging.md).

### Work whose end was never recorded

Of 34,979 sub-agent runs in the `callmeter` store, 30,715 carry no readable outcome, so no success rate, forecast or alarm can be built on them. Behind Outcome.

### Reading happens where a command exists

The `pfm` log was read 372 times in 54 chats by agents diagnosing something, because `pfm log` filters by chat; the scheduled report files, over the same period, never. Behind the Ask reach of [alarms.md](alarms.md) and the reading commands of [doors.md](doors.md).
