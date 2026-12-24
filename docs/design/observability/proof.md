# Proof

What `/design:observability` step 7 does. A signal is `seen` when this run read it at its destination, with the shared fields of `doors.md` that apply to it; reading the code that writes it proves nothing.

## Seen arriving

Per kind of part, make the thing happen in a real copy of the product (the test or staged environment; in production only what happens there by itself is read): one success, one refusal, one failure, one piece of work killed half way. Then read each signal with the command its reader will use, never with a query of your own. Follow one id from the first entry to the last store.

## Drills

One command, `<project's script dir>/watch-drill`, kept in the project and run at each release against that copy, its alarms sent to their real channels marked as drills, the outside watcher pointed at it:

- per alarm: cause its fault, see it arrive at its channel or surface; cause its quiet case, see nothing arrive; both passed, its conditions on the map turn `seen` with the date
- the store or service behind a door unreachable: the work goes on, the loss is counted and shown
- a burst: one message, not hundreds
- a personal value and a secret sent through every door: neither is found at any destination
- everything stopped at once: the outside watcher speaks within the time the design promises

A drill that reaches a person's phone runs at an hour the owner chose.

## Past defects

Open the fixes step 2 put aside, and run each through the watch as it now stands, changing nothing: what would have told, after how long, and could the records explain it. `told`, `in part` or `not told`; for a false alarm, `silent` or `still speaks`. Give the count before any repair, and say which cases a reading of the code had already given away. With fewer than six real ones, add invented faults, one per kind of part the project has, marked so. Each `not told` is a gap on the map; where its kind is missing from `parts.md`, the reply says so.

## Checks

Run before the reply, each printing `CHECK <id> PASS|FAIL|ERROR <detail>`; ERROR is a check that could not look, never a pass. A run stopped at the design runs `map`, `sides`, `combine`, `census`, `privacy`, `rule` and `globs`; `check` runs `map`, `sides`, `seen`, `alarms`, `questions`, `combine` and `privacy`; a `logging` run leaves out `sides`, `alarms`, `questions` and `combine`, and `map` and `seen` where no watch map exists; a full run runs all:

- `map`: every listed part has an entry, every required signal a state; the totals in the document equal the file
- `sides`: every asker and source that code or traffic shows is on the map, and, unless the run stopped at the design, each connection was read `seen` in its direction or is a named gap
- `seen`: every `seen` names its date and the command that read it, a condition its alarm
- `alarms`: every registry row has every field and both halves of its drill
- `questions`: each of the eight commands ran and answered
- `combine`: at least five new questions the design was not made for, each needing two doors or both sides of a connection ("which asker's failures last week came from which source, at what cost?"), were answered by the reading command of `doors.md` § Destinations, one of them confirmed by a second count; a run stopped at the design answers on paper, from the declared fields. A question that cannot be answered names the missing field or signal, a gap
- `id`: one id was followed over every boundary the design lists
- `census`: every command of the logger census, run again, gives the recorded counts, a live source only growing; ERROR when a unit listed no source file
- `privacy`: no file written outside `work/` holds an email address or a masked value, compared inside a script that prints only field and count
- `standing`: the project's own check passes, and fails on each planted violation; in a `logging` run, the log door's guard
- `rule`, `globs`: the two checks of `/law:rules` § Placing a rule from a design; the logging rule's planted violation is a bare print, and its `globs` also fails on a source file of the unit no glob covers
