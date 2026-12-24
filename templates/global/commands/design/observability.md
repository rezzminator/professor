---
name: design:observability
description: Puts projects under full watch — `/design:observability [design] [logging] <project|subsystem>` designs, builds and proves logs, metrics, alarms; `design` stops before building, `check` finds new gaps, `dashboard` only where the user names one; "put X under my watch", "alert me when X breaks", "why did nobody notice". Returns the watch map's count and open gaps. Tests → /design:test-suite.
argument-hint: "[design] [logging] | check | dashboard <project|subsystem>"
---

# Observability

Record everything, through one door per kind; interrupt for very little; count a signal only once it was seen arriving.

THE MAIN LAW: EVERYTHING THIS PLACES MUST COMBINE. BY JOINING AND AGGREGATING THE LOGS, METRICS, OUTCOMES AND EVERY OTHER SIGNAL, THE OWNER CAN TRACK, TRACE AND GET ANY RESULT HE WANTS, INCLUDING ONE NOBODY PLANNED FOR. A SIGNAL THAT CANNOT BE JOINED WITH THE REST IS A GAP.

At the least, a project is under watch when its owner can answer these eight questions at any moment, each with one command, and is told without asking when an answer turns bad:

1. Is it up, seen from outside?
2. Does it work for the people who use it: how much succeeded, failed, was refused, never finished?
3. What broke: since when, how often, for how many, in which version?
4. What happened to this one: one id, its whole path through every part?
5. What does it use and cost: time, money, tokens, disk, quota?
6. Who did what: sign-ins, access, changes by an operator?
7. Is it used, and where do people stop?
8. Is the watching itself alive and complete?

## Modes

- none: steps 1–8.
- `logging`: the log door alone: the logger census in place of steps 1 and 2, `logging.md` and the sections it cites in `doors.md` and `alarms.md` as step 3, no step 4, then steps 5–8 for the door, its calls, its id and its rule.
- `design`, alone or before `logging`: stops after step 5. In a sub-agent, which has no owner and spawns no foreman, none and `logging` stop there too.
- `check`: a project already watched: step 1 again against its watch map, then the drills whose `seen_on` is older than the last release; returns what is new, unwatched or no longer true, and changes nothing, the map included. With no watch map it says so and stops.
- `dashboard`: only where the owner names a dashboard: `$REF/dashboard.md`, whole; its procedure replaces the one below.

## References

```bash
REF="$(cd "$(dirname "$(readlink -f "$HOME/.claude/commands/design/observability.md")")/../../../../docs/design/observability" && pwd)"
```

Run it first; when it fails, or a file below is missing, stop with `DESIGN-UNREACHABLE <the directory the cd tried>`. Read each whole at the step that names it, never all at the start:

| File | Holds | Read at |
| --- | --- | --- |
| `live-data.md` | reading stores and logs safely, and what may leave them | before the first store or log is opened |
| `parts.md` | finding the parts and both sides, the signals each kind must give, the watch map | step 1 |
| `doors.md` | the doors, the shared fields, the one id, the destinations, the stack by project size, privacy, budget | step 3 |
| `logging.md` | the logger census, the logging door, the logging rule | step 3 |
| `alarms.md` | what may interrupt, the registry, quiet cases, the daily report, the outside watcher | step 4 |
| `build.md` | the document, the rulings, the phases, the project's rules, the standing check | step 5 |
| `proof.md` | seeing signals arrive, drills, past defects, the checks | step 7; its § Checks before every reply |
| `laws.md` | why each law below has its shape | where a law is weighed against another |
| `dashboard.md` | the dashboard: metrics, views, mock, its own checks and output | `dashboard` mode |

## Laws

- No gap: every part has every signal its kind requires, or a written reason why not. A gap is named on the map, never passed over.
- Both sides: every connection, from whoever requests the project and to whatever it requests, is on the map with its signals, or a written reason why not.
- One door: every signal of a kind passes one module; nothing is sent around it.
- One id: it follows a piece of work through every process, queue, child and store, and the user can quote it.
- Outcome: each piece of work ends in one word of a closed list, with its cause code, duration and ids, in a store that can be counted.
- Unknown is said: unread, unmeasured and lost each read as themselves, never as zero, empty or healthy.
- Absence is a signal: what should have happened and did not is told by something other than the part that stopped.
- Interrupt for little: an interrupt says a person must act now and names the act; everything else waits where its reader already looks, or answers when asked.
- Seen, not assumed: code that writes a signal is a claim; the signal read at its destination is the proof.
- Watched from outside: something off the project's machine, or for a tool on people's machines outside its process, tells when all of it is dead, the alarm path included.
- Never in the way: recording neither delays nor fails the work it records, and what it drops is counted and shown.
- Privacy: ids, codes, counts and lengths, never content; the door denies by default.
- It stays complete: a new part without its signals fails the project's gate.

## Procedure

### 1. Map every part and both sides

By `parts.md`: list every part from its registry, then both sides, who asks the project and whom it asks; give each its kind, and per signal the kind requires, what exists today: `seen` (this run read it at its destination), `claimed` (code writes it, nobody saw it arrive), `gap`, or `not needed` with its reason. Count them, connections included; this is the first figure the owner gets.

### 2. Read what it already tells

By `live-data.md`: every log, store, error list, alarm and report: what it holds, who reads it, how often it fired and what was done. Mark what lies: healthy on nothing read, floods, an ordinary event told as an error, an alarm with no act. From the fix history, by title alone, list the defects a person met before any signal told, and the alarms that cried for nothing; put the newest third of each aside unopened, for step 7, and open the rest: each is a gap to map or an alarm to repair.

### 3. Design the doors, the shared fields, the id and the destinations

By `doors.md` and `logging.md`. Keep a door that already works and complete it; add a new service only where nothing in the project can hold the signal.

### 4. Design what speaks up

By `alarms.md`: the registry of alarms, the daily report, the outside watcher, and the one command that investigates.

### 5. Write it down and take the rulings

By `build.md`: the design document and the watch map file, then the owner's rulings in one round: what may interrupt and where, each threshold no history sets, what may be recorded and for how long, with the questions that die when its rows go, each service and its cost, each edit in another of his projects, listed by project, what stays unwatched. A choice the owner already made elsewhere is not asked again.

### 6. Build

By `build.md`: phase by phase through foremen, the standing check and the project's rules included, in the order given there, the worst blindness first within each, a phase landed and seen working before the next one starts.

### 7. Prove

By `proof.md`: read every signal at its destination, cause every alarm's fault and its quiet case, kill the whole thing once and see the outside watcher speak, replay the defects put aside, then ask the questions nobody planned for. In every step a signal turns `seen` by such a reading, never by its code.

### 8. Hand over

Confirm every rule is placed and the standing check runs in the project's gate, then answer the eight questions live, one command each.

## Reply

First line: the project's name and `<seen> of <required> signals seen arriving, <n> only claimed, <n> gaps; <n> connections in, <n> out`. Then the eight questions, each with its command and today's answer, or `no answer yet — <what is missing>`; the `combine` questions with theirs; what interrupts the owner, and where; each gap left, with what would close it; what waits on the owner (a deploy, an account, a cost, an edit in another project); the check lines; the document's path last. A `logging` run gives each unit's door, kept or new, its census totals before and after, and its rule's state in place of the first line and the questions.

The project is called under watch only when every required signal is `seen`, save the gaps the owner ruled, and every alarm passed both halves of its drill.
