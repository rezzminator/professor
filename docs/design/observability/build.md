# The document, the build, the hand-over

## The document

Where the request says, else `<the project's design-doc directory, else docs/design>/observability/design.md`, rules not yet placed in `rules/` beside it. A document that must hold private figures goes, with its `rules/`, to `$HOME/.local/state/pfm/designs/<project>/observability/` instead, `<project>` as in `live-data.md`, and the reply says so; the watch map stays in the project (`parts.md`). An earlier `design.md` at either path is brought up to date, never kept as a second one; a subsystem's run updates its own parts in it, a `logging` run sections 1, 5, 9 and 11 and every other sentence it makes false, sections it never designed reading `none — logging run`. Sections:

1. In short: at most eight plain sentences for a reader who knows nothing of the design, no id or coined term: what nobody would learn today, what will interrupt whom, what is built first
2. The watch map in figures: parts by kind, connections in and out, signals required, seen, claimed, gaps; every gap in one line; after step 7, the count of the past defects replayed
3. What lies today: the signals that mislead, each with its evidence; the fixes put aside for step 7, by id alone
4. Doors, shared fields with each kept door's mapping, the one id, destinations
5. Logging
6. What speaks up: registry, daily report, outside watcher
7. The eight questions, then those of the `combine` check (`proof.md`), each with its command
8. Privacy, retention, budget
9. Phases, each with what the owner sees at its end
10. Left unwatched, by whose word
11. Rulings: taken, and open with the recommendation first

A section with nothing to design is `none — <reason>`.

## The rulings

One round, every question answerable by someone who read only section 1, the recommendation first with its cost. A `design` run stops after it. With no owner present every run stops here, the document headed `DRAFT — unruled`; a run told to decide alone takes each recommendation and lists it.

## The phases

Each phase is one flight under the project's build rules, its foremen (`flights:foreman*`, else the project's own builder) briefed from the document, never told to design: the door, its calls, the parts it covers and the signals to be seen at its end. A phase is over when it is landed and its signals were read at their destination. An edit the owner allowed in another project is a flight of its own there.

1. What lies today: reports healthy on nothing, floods, ordinary events told as errors, alarms without an act.
2. The shared fields, the log door with its redaction test, and the one id over every boundary.
3. The error door and the outcome of every entry, job and connection, worst promise first; the command that reads and joins, and the one that investigates.
4. The alarms, the daily report, the outside watcher: from here on the owner is told.
5. The rest of the map, kind by kind: usage and price, measures, feeds, clients, journeys, audit, the other side of connections.
6. The standing check, and every rule still waiting. The full proof follows as step 7 of the command.

A pattern's first instance comes first; its other instances are one sweep each. Creating an account, spending, changing a live host and deploying are the owner's: a phase that needs one builds up to it and names the act.

## The project's rules

Rules under `/law:rules`, one per concern this run found evidence for, each opening on the moment of the mistake with the right call, copyable: logging (`logging.md`), how a piece of work ends (outcome words, cause codes, quiet cases), what a new entry, job, service or schedule must bring, what may interrupt, how to investigate and what may never be printed. Placed by `/law:rules` § Placing a rule from a design; one whose door is not built yet lands in the phase that builds the last thing it names.

## The standing check

One script of the project's gate, the one of `/design:codebase` § Mechanical gates where the project has it, so the map cannot go stale:

- lists the parts, askers and sources again, by the commands the map records, except those that read traffic, which only a `check` run repeats, and fails on one without an entry, on an entry whose part is gone, on an empty list, and on a part found of a kind the map calls `none`
- fails on a `seen` signal whose symbol no longer exists, and on a `gap` neither `ruled` nor in a list that only shrinks
- fails on a signal sent around its door, a shared field (`doors.md`) a door neither writes, maps nor marks as not applying, an interpolated operation name, a swallowed failure, a failed read returned as zero or empty: the linter's rule where it can say it, else a pattern here, what the tree already holds in a list that only shrinks
- fails on an alarm row without a field

Its message says what to write instead and names the rule. Plant one violation of each and see it fail.
