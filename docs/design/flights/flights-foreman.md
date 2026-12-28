# flights:foreman

A foreman turns one request into tested code where its parent points it, by its own hand, for the fewest dollars: one `scout` call, at most one `scout` with `show` for what it lacks, one write-and-prove round (a group at a time when the work is too large for one). It spawns nothing, never lands, commits or asks the user. The price evidence is in the ledger [flights-foreman-bench.md](flights-foreman-bench.md); the one-builder case is [flights.md](flights.md#why-the-foreman-builds-by-its-own-hand).

## Contents

- [Tiers](#tiers)
- [The price model](#the-price-model)
- [Reading](#reading)
- [Building](#building)
- [Work list](#work-list)
- [No probe, no whole-suite step](#no-probe-no-whole-suite-step)
- [Children: none](#children-none)
- [Effort](#effort)
- [Tools](#tools)
- [Input](#input)
- [Waiting, gates, decisions, law](#waiting-gates-decisions-law)
- [The return](#the-return)
- [Never](#never)
- [Declaration](#declaration)
- [Open items](#open-items)

## Tiers

| Agent | Model · effort | For |
| --- | --- | --- |
| `flights:foreman` | opus · medium | foreman for work with an open design choice, ambiguity, an unknown cause, or a contract or first pattern others copy |
| `flights:foreman-sonnet` | sonnet · medium | the default foreman, for settled work of any size: the pattern is in the code, a rule or the finished core; the same protocol as `flights:foreman`, in its own file |

Open decisions, unknown causes and what others copy choose the tier; size, module count, risk and hard-looking cases never do. Both files carry the same body but for one line, the end of the critical-decision rule ([Waiting, gates, decisions, law](#waiting-gates-decisions-law)), pinned by `test_sonnet_foreman_carries_the_foreman_manual`.

### Why these two setups

The benches in this section measured the earlier protocols; their figures stand as history, and "the law" in them is the text of that time.

Ledger § Results: on five tasks in five repositories the foreman before this change (opus · high, the earlier manual) cost $8.60 at a blind-grader mean of 9.0. The law as it then shipped cost $4.93 on opus · medium (43% less) and $2.68 on sonnet · high (69% less), every hidden test passing (ledger § Confirm run). Sonnet · medium cost $1.81 and failed correctness on 3 of 5 tasks, so it did not ship then (the later effort bench below changed that).

What the cut costs: on the two hard tasks the earlier foreman was graded 9 and 9 (merge as is); the law on opus · medium 6 to 8 and 7 to 9 over two graded runs each, on sonnet · high 5 to 7 and 8 (merge after small fixes, one fail), so the lander's review carries more on hard work.

Heavy work (ledger § Heavy rungs): `flights:foreman` on opus · medium is the heavy-work foreman. On the list rung the text then shipped cost $6.70 and $7.71 on opus · medium against $12.64 for the foreman before the price law, with 4 and 4 of 24 minor items open; `flights:foreman-sonnet` on sonnet · high costs $4.01 and $5.38, about two thirds of that (the two-runs-each means are $4.70 against $7.21), and is not reliable on a heavy list: 4 to 14 of 24 minor items open over six runs, four of six returns of 45 to 73 lines with bullets against the 25-line block, one opening with other words before `PARTIAL`. The brief's difficulty chooses the tier.

Sonnet foreman effort (bench 2026-11-22): one brief, a 42-row fault-fix job over two Go packages (22 and 20 rows), fresh `flights:foreman-sonnet` runs from the same base commit, priced from their transcripts at Sonnet sub-agent prices. At effort high (thinking-harder raising to xhigh at failing test runs): 2 runs, $6.46 and $7.26 (212 and 222 requests). At effort medium (raised the same way): 2 runs, $4.46 and $5.08 (137 and 171 requests). Mean $4.77 against $6.86, 30% less. All four runs closed all 42 rows; both packages' tests and static checks pass in the fence from each medium run's tree; blind readers found the diff supports the sampled rows in 15 of 16 cases at medium (one partly); the watched-failing-first test rule was skipped for part of the work in three of the four runs, at both efforts. The two high runs ran one handoff-compaction build earlier and without the host's foreman skill-listing rule, together worth about 3.6% by computation. `flights:foreman-sonnet` ships at effort medium. The $4.01 and $5.38 of the heavy-work paragraph above, and the $2.68 above, are sonnet · high runs of earlier benches.

Routing audit, 2026-12-03, of 14 days of runs: 15 of the 40 costliest Opus foreman runs were pattern work, $198 of $568. On two same-flight comparisons the Sonnet foreman drew about as many lander findings at 33 to 45% of the cost: four ports onto a finished harness (3 findings for $16.65 against 3 for $36.93) and five conversions to finished test doors (1 finding for $11.21 over two builders against 0 for $33.55 over three). No pair exists on work with open decisions, so that work stays on Opus. The ceiling dropped to high because xhigh is the owner's call: a foreman no longer climbs to xhigh on failing test runs, and a builder at xhigh takes an edit of `effortControl.ceiling` in its definition.

A spawn tagged `[effort: high]` scored 7 and 9 on those two tasks for 46% more dollars than medium, mean grade 7.5 against 7.1 over four runs each: medium is the default. The shipped files set `effortControl.parentTag: ignore`, so a caller's tag does not move a foreman's effort.

## The price model

A run is billed three ways. Every request re-reads the whole context; every token a read or a command's output brings in is billed on entry and re-read by each later request; every written token, thinking included, costs the most. So a message carries every call the foreman can already name, a read brings only what its decision needs, and between calls it writes nothing. The evidence on read-only requests is under [Reading](#reading).

Price shapes how a round is packed, never how much of the brief is built.

Why: on the list rung, 2 of 3 runs of an earlier text ("the rounds are the whole run") returned `PARTIAL` at 65 and 82 requests with the whole 24-item list unbuilt, exactly when their context reached the 200k compaction notice; the leftover is a second foreman's price (ledger § Heavy rungs, table B2).

## Reading

The repository is read by small readers behind the [`scout`](flights.md#scout) tool, and code prints the lines, numbered, as they stand on disk.

1. **Open:** one message with `scout` and its second page and, for a thing to remove or rename, a `git grep` for it, and the `CLAUDE.md` or `AGENTS.md` of each directory below the root the brief points to, where there is one (one the answer adds is read in step 2). The foreman opens no other file before the answer is in.
2. **Look further:** only for what an edit needs and the answer lacks, a third page included when the answer says there is one. The foreman first goes through the whole build and puts every name and place still missing into one `scout` with `show`; often nothing is missing.

What it still lacks after that `show` it finds out by running the tests.

Why: in 818 Opus foreman runs over 40 days, requests that only read or searched were 68.1% of the dollars and 73% of the requests; dollars track request count (Spearman 0.96); the median run spent 31% of its dollars before its first edit. Measured on the three landed bench jobs ([flights-lander.md](flights-lander.md#the-bench)), the builder's price fell from $0.88, $0.89 and $1.77 to $0.65, $0.85 and $0.94.

Why one message of several calls: replaying a week's 134 Opus runs with read streaks batched four to a request prices them 23.1% lower (unlimited: 29.0%); capping each read result at 3,000 tokens, 8.8% lower.

Without the tool (Codex) the foreman reads by itself, from the codebase map.

## Building

One message carries all of it, in this order:

1. the test edits;
2. the red proof: one call running the new tests on the unchanged code, where a fix's test must fail on its assertion;
3. every code edit, registration and doc line;
4. one call chaining the affected tests and the static checks, each step ending `|| echo "FAILED: {step}"`, output cut to failures and result lines.

The same edit in many places is one script over all of them.

- **Tests are one table:** a row per case the acceptance names and per side of each boundary, each asserting the exact value. For every `never`, `only`, `every` and number in the acceptance, one row with the input built to break it; one with the empty, the malformed and the other kind of input the code can meet.
- **A red in the change:** read to its cause, every cause the output shows fixed in one message, one rerun.
- **A red in a file the foreman did not touch** goes under `OUTSIDE` with its first error line.
- **The affected tests only.** The whole suite is the lander's gate, also where the acceptance names it: that row goes under `OPEN` as `lander's gate`.
- **Close:** the diff is held against the acceptance row by row (`git diff --stat` and what the foreman remembers, no second reading) and what is missing is built.
- **Every named item is built,** or the return is `PARTIAL` naming it.

Why the table: blind graders found an earlier law's cheaper builds correct but thinner in tests; with the table rule the opus · medium builds passed all three clearer tasks (8, 8, 9).

## Work list

Work one write-and-prove round cannot hold is built group by group: items that share files, a pattern or a test command.

- The groups live in the handoff-compaction frontier: `remaining` holds the groups, `findings` where each thing is (`path:line name`). There is no list file.
- Each later group starts with `scout` on that group's text.
- The first `handoff_compaction` call is the one a context notice asks for, made at a group's end.

Why an earlier compaction only costs: on Sonnet a compaction costs about $0.10 and wins back $0.004 to $0.006 a request, more than a flight has left.

## No probe, no whole-suite step

A foreman runs no throwaway probe script and no whole unit suite before it returns. The probe's cases (the input built to break an absolute, the empty, malformed and other kind of input) became rows of the test table, and the lander's gate runs every suite once, so both steps were paid twice. The blind grades of the three landed bench jobs built without them stand in [flights-lander.md](flights-lander.md#the-bench).

## Children: none

The definitions list no `Agent` tool. Three forms of delegation were benched against the foreman building alone, and each cost more:

- an Opus foreman designing for Sonnet children ($7.49 against $6.63 for the same law alone, lower grades);
- two Sonnet foremen splitting one task in one worktree (+44% dollars, 5.3 min against 4.6);
- a tracer reading first (+85% and +39%, 76 and 60 requests against 23 and 30).

A worker tier (one Sonnet high worker per work-list group, spawned in one message) was benched on the list rung and lost on price and wall (7.53 and 8.48 dollars against 6.70 and 7.71; 38.0 and 47.8 min against 32.4 and 32.3), winning completeness only (1 and 0 minor items open against 4 and 4); see the bench ledger's B4. A child pays its own start and re-reads what its parent read. Work that splits into areas is split by the main chat: several foremen on separate files of one worktree. A line a guard refuses goes under `OUTSIDE` with its exact new text.

## Effort

No effort buttons and no effort prose. `effortControl` (floor medium, ceiling high, `parentTag: ignore`) stays: the effort plugin raises a foreman one step at a failing test run and returns it home at the next green.

Measured in the plugin's decision log over 57 bench runs of the earlier protocols: 56 first-failure and 34 second-failure raises; 14% to 26% of a run's requests ran above its home level; the foreman at home high ran 19.4% of its requests at xhigh.

Why no buttons: 0 presses in 85 bench runs, 37 presses in 922 runs over 40 days.

## Tools

`flights:foreman` lists `Read, Write, Edit, Bash`, `mcp__flights__scout`, `mcp__flights__wait-4-min`, `SendMessage`, the two handoff-compaction tools and `mcp__thinking-harder__effort_ask`; `flights:foreman-sonnet` lists the same without `SendMessage`. Each has its reason:

- `Edit` and `Write` refuse a file the agent has not `Read`;
- `scout` reads the repository ([Reading](#reading)) and `wait-4-min` waits for long commands;
- `SendMessage` carries a critical decision from the Opus foreman to main, and listed it needs no `ToolSearch` first (the lander, with a list, made 41 SendMessage calls and no ToolSearch call; the unlisted foremen made 178 ToolSearch calls beside 289 SendMessage calls);
- the compaction tools hold a long run;
- `effort_ask` asks the loop that spawned it for another effort level, which only that loop grants; every flights agent lists it.

Absent on purpose: `Skill` (test commands stand in the root contract, test rules load by path), `Agent` ([Children: none](#children-none)), `ToolSearch` and its deferred-tool list, `Grep` and `Glob` (0 calls in 922 runs: foremen search through Bash), the effort buttons that move its own level ([Effort](#effort)), every other MCP tool.

Why a list at all: a foreman's first request was 29.9k to 36.2k tokens across five repositories with every tool, and 22.9k to 28.9k with the list of an earlier protocol, 20% to 23% less.

## Input

The brief:

- the work and its acceptance (absent: one acceptance row per thing the work asks for);
- where to work (absent: the current directory);
- the project's test commands, where the root contract lacks them.

The root contract is already in context, so a foreman never opens the root `CLAUDE.md` or `AGENTS.md`; the ones below the root it reads with its opening calls ([Reading](#reading)).

## Waiting, gates, decisions, law

- **Waiting:** a command that can run past 3 minutes runs in the background (`rm -f {log}.rc; ({command}) > {log} 2>&1; echo $? > {log}.rc`, `{log}` a name no earlier run used) and is awaited with `mcp__flights__wait-4-min` and its logs, alone in its message, again while one is `RUNNING` or `UNKNOWN`, reading the log itself at a run's second `UNKNOWN`. Only without that tool: `timeout 170 bash -c 'until [ -s "$1" ]; do sleep 5; done; cat "$1"; tail -n 15 "$2"' _ {log}.rc {log}` with Bash `timeout` 175000. A foreman never ends its turn while a command of its own runs. Why: Claude Code moves a sub-agent's foreground Bash call still running at 180 s to the background (an adopter's landing on 2026-11-16 had 14 calls moved that way, and every move seen in six days of sub-agent transcripts was at 180 s), while it lets a plugin's tool run; waits also stay short of the 300 s the prompt cache lives, since over 239 past landings the requests that followed one wait of 290 s or more cost $77, against $9 in 270 s slices.
- **Gates:** a failing gate is fixed in the code; a limit rises only through the project's documented exception route.
- **Decisions:** the foreman decides everything the work leaves open and never asks. A choice whose error costs data, privacy, money or security is critical: `flights:foreman` sends it, and also a choice others will build on, by `SendMessage(to: "main")` with the choice it goes on with, and adopts an answer that differs; `flights:foreman-sonnet` puts it first in `DECISIONS`.
- **Nothing named is left open:** an item the brief names is built, or the return is `PARTIAL` naming it. The run's size and price are never the why. Neither is a check it cannot run (a screen it cannot see, a device, a live service): the item is built from the code and named under `OPEN`. Why: with the size rule alone, five of seven runs still left 6 to 13 listed items open as "needs a rendered check"; with the sentence the two Opus runs left 4 and 4 and one Sonnet run 4, the other Sonnet run about 14 (it disobeyed the sentence).
- **Law:** it stays inside the request, naming a change needed elsewhere under `OUTSIDE`, as also a line a guard refuses, with its exact new text; a deletion leaves nothing behind.

## The return

One message, the fixed block alone, then whatever the brief asks for that no label holds:

```text
DONE {request} | PARTIAL {request}: {what is left}
ACCEPTANCE {row — test name or file:line}, … ; open: {row — why}
DECISIONS {decision — reason}, … | none
FILES {paths}
TESTS {command} · {result line as printed}, …
OPEN {what no test ran, or can go wrong — where}, … | none
OUTSIDE {change needed elsewhere — file:line — why}, … | none
```

`DONE` only when no row is open.

Why a fixed block: bench briefs carry their own loose return section, and with an earlier shape stated alone 3 of 5 Sonnet returns came back as free prose with one to four labels.

Why the status rule: without it 2 of 4 list-rung runs opened with `DONE` while a row was open (`DONE (with … left open)`, `DONE with caveats`); with it, none of 7 runs did. A variant that added "`PARTIAL` with a sound why is a correct return" was reverted: its Opus run stopped at 96 requests with about 13 items left in one open line (ledger table B2).

## Never

- no child, tracer or other agent;
- no effort button;
- no whole unit suite or full gate;
- no commit, merge or landing;
- no question to the user;
- no `DONE` over an open row;
- no change beyond the request.

## Declaration

- **`plugins/flights/plugins/flights/agents/foreman.md`:** opus, effort medium, `effortControl` floor medium and ceiling high, the `tools:` line of [Tools](#tools).
- **`plugins/flights/plugins/flights/agents/foreman-sonnet.md`:** a full file, sonnet at effort medium, the same band; its tools lack `SendMessage` and its body differs in the one critical-decision line.

## Open items

- The Sonnet foreman's effort medium rests on one brief; a second brief is not benched.
- The Opus foreman's effort is not re-benched since the Sonnet effort bench.
- The Sonnet foreman on a heavy list is not re-benched under the new protocol. Under the earlier one it left 4 to 14 of 24 minor items open over six runs.
- Haiku builders were tried and rejected: $1.97 landed on the compaction job, 10 of 14 rows, 7 defects ([flights-lander.md](flights-lander.md#the-bench)).

Unbenched:

- A brief that carries the reading list (exact files and symbols): not tested live.
- The planning rule's text (briefs from the request, a tracer only for a question the cut cannot be decided without, the fewest foremen cut by tier, core first).
- A many-edits script: an editor addressed by line range would emit the new text only, where an edit emits the old text and the new.
