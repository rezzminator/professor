# Flights

The foreman exists to raise the ratio of code written to tokens read. That ratio is the family's one measure: a rule, an agent or a step that does not raise it does not exist here.

## Contents

- [The measure](#the-measure)
- [Why the foreman builds by its own hand](#why-the-foreman-builds-by-its-own-hand)
- [The family](#the-family)
- [The life cycle](#the-life-cycle)
- [How the rules reach loops](#how-the-rules-reach-loops)
- [Choosing a tier](#choosing-a-tier)
- [What passes between agents](#what-passes-between-agents)
- [Reading and the trace store](#reading-and-the-trace-store)
- [Scout](#scout)
- [Waiting](#waiting)
- [Tests](#tests)
- [Effort buttons](#effort-buttons)
- [Decisions](#decisions)
- [What the build/land lifecycle never carries](#what-the-buildland-lifecycle-never-carries)
- [Harness settings](#harness-settings)
- [Surfaces that stay in sync](#surfaces-that-stay-in-sync)
- [Open items](#open-items)

## The measure

| Number | Definition | Reported by |
| --- | --- | --- |
| Landed lines per million input tokens | code lines added plus removed in what landed (tests, docs, generated and lock files excluded) ÷ input tokens (input + cache read + cache write) of every agent in the tree, × 10⁶ | `pfm tokens --tree`, first line of `/flights:doctor` |
| Written / read | bytes an agent wrote through Edit and Write to repo files ÷ bytes of tool results it read | per agent and per agent type, same tools |
| Silent share | share of the tree's input tokens taken by agents that wrote no code | same tools |

Reading is the cost; writing is the product. The family raises the ratio three ways:

- **One builder reads once.** The foreman reads what the build needs and writes the change itself; it spawns nothing, and the main chat splits work that divides by area.
- **A big reading may go to a tracer once.** The answer is reused while its files are unchanged.
- **Review and the full gate run once per worktree.** They happen at the very end, inside one lander, whose `review` tool has small readers go through the change. Small code work, every edit fixed in advance, has no lander; docs and framework files (prompts, rules, commands, agent definitions, config, scripts) are never a flight.

## Why the foreman builds by its own hand

One brief (`pfm restart`, base `e4e4fa09`) was built three ways on 2026-10-18 and 2026-10-19:

| Build | Cost | Wall time | Requests | Notes |
| --- | --- | --- | --- | --- |
| native `general-purpose`, opus medium | $8.04 | 34 min | 134 | one agent |
| `flights:foreman` tree | $19.03 | 59 min | 550 | 24 agents; 6 workers on one package, 18 of 21 test runs red from siblings' half-written files; the foreman idle about 37 of the 59 min; workers re-read 15 of the 27 files their briefs summarized from the tracer |
| one-builder prototype | $6.87 | 39 min | 133 | one agent |

Flight merges over the prior 60 days averaged 1.42 Go test lines per code line, against 0.92 and 0.78 for the two single agents. So the foreman is the builder: it reads what the build needs, writes the whole change, and tests once it is whole. Splitting costs reading (each child re-reads what its brief summarized) and wall time (siblings break each other's runs), so a foreman spawns no child; the main chat splits work across several foremen on separate files of one worktree.

## The family

| Member | Kind | Model · effort | Does |
| --- | --- | --- | --- |
| `flights:foreman-sonnet` | agent | sonnet · medium | The default foreman, for settled work of any size: the pattern is in the code, a rule or the finished core; the same protocol as `flights:foreman`, in its own file |
| `flights:foreman` | agent | opus · medium | Foreman for work with an open design choice, ambiguity, an unknown cause, or a contract or first pattern others copy |
| `flights:lander` | agent | sonnet · medium | Reviews, fixes and gates a worktree change, then returns it for the merge |
| `flights:speccer` | agent | opus · xhigh | On-demand specification outside the build/land lifecycle; returns a `spec.md` path and token price to its caller |
| `review`, `scout`, `wait-4-min` | tools | Haiku or none | Read a change for the lander and reviewer, read the repository for the foremen, wait for long commands |
| `open-flights` | tool | none | Carries the persona and the build-and-land rule in its description; a call lists the repository's open worktrees |
| `/flights:spec` | command | the main chat | Grills the user until no decision is open, writes `requirements.md`, hands it to `flights:speccer`; the spec waits for the user's go to build |
| `/flights:doctor` | command | the main chat | Measures a flight: the measure first, then where the reading went |

- **The speccer is user-invoked:** the user, or the main chat on the user's request, calls it, most often through `/flights:spec`, which hands it the grilled `requirements.md`. No foreman or lander hands work to it; it returns to its caller and hands off to nobody. Its spec, research and calibration files live in its flight directory, outside the message-only build/land protocol.
- **Landers are spawned only by the main chat.**
- **`flights:tracer` and `gitter`** are fleet agents the family uses; they are not its members.

## The life cycle

```text
main chat -> worktree.sh create (gitter on a refusal; or develop) -> foreman tier, worktree path in its brief
foreman -> reads, writes the whole change, runs the affected tests once -> one return message
every foreman on the worktree returned -> main chat -> flights:lander -> the `review` tool, then its own judging
lander fixes HIGH and MEDIUM findings -> affected tests until green (skipped where the gate keeps verdicts) -> full gate until green -> lander returns
main chat -> worktree.sh land (gitter commits / merges on a refusal; a red check is fixed and rerun) -> verified teardown (or KEEP lock, gitter's)
flight abandoned without merge -> writers stopped -> main chat -> worktree.sh remove (gitter on a refusal)
```

1. **Settle.** The main chat settles open requirements with the user before any dispatch. Before the first dispatch or edit of every build, a flight or the small and non-code work made on the current branch, its reply opens by telling the user plainly what will be built: first any difference from what the user literally asked, then what it does, when it runs and what stays as it is. It is a statement, not a gate: the build goes on without waiting for approval (`plugins/flights/plugins/flights/rules/life-cycle.md` rule 1).

2. **Place.** The main chat makes the worktree with the machine-global `~/.claude/scripts/worktree.sh create`, which reads the repo's settings (`.claude/scripts/worktree.conf`; without them it refuses), gitter making it on a refusal, or names `develop` or the checkout, and passes the path in the brief. Several foremen may share one worktree, cut by tier into the fewest foremen and built core first (`plugins/flights/plugins/flights/rules/life-cycle.md` rules 3–5). A flight builds software, program source and its tests; docs and framework files (prompts, rules, commands, agent definitions, config, scripts) are never a flight, whatever judgment they hold: the main chat edits them on the current branch with no worktree, foreman or lander (through the agent a guard reserves the files to, such as `pcm`, else by hand), and gitter commits on the passing check. Size counts the code edits alone, never the file count: code work whose every edit is fixed in advance (a rename, a move, a known fix, a spec fixing every line), with no other agent writing its files, is small at any file count, made by hand on the current branch with no worktree and no lander; an edit still to design or debug, or a new function or test, is never small; code work with judgment left is a flight in `.worktrees/{flight}/`, its code written by foremen, never by the main chat (`plugins/flights/plugins/flights/rules/life-cycle.md` rule 2). Related work joins the open flight's worktree, code or not, small or not; that is the only way non-code work enters a worktree.

3. **Build.** A foreman builds the request by its own hand.
   - **Reads:** one `scout` call, at most one `scout` with `show` for what it lacks, only the contract files below the root opened before the answer; see [scout](#scout).
   - **Writes:** one message holding the tests, their red proof on the unchanged code, the code and one run of the affected tests and static checks; a group at a time when the work is too large for one. No probe script and no whole unit suite.
   - **Children:** none; the foreman spawns no agent.
   - **Returns:** one message; every item the brief names is built, or the return is `PARTIAL` naming it.

4. **Land.** Once every foreman on a worktree has returned, the main chat spawns one `flights:lander`. The lander:
   1. syncs the worktree to TARGET's tip;
   2. has the whole change read by the `review` tool and judges what comes back;
   3. fixes every real HIGH and MEDIUM finding, the LOW ones left unjudged unless the brief says `LOW: fix`;
   4. runs the affected tests until green, unless the project's full gate keeps the verdicts of steps whose files did not change;
   5. runs the full gate, fixing every red until every suite is green but for a red on the base; a gate the project lets start while files change is started beside the review ([flights-lander.md](flights-lander.md#fix-test-gate));
   6. returns.

   One worktree gets one lander: no separate reviewer, no second round, no second lander.

5. **Merge and tear down.** On `PASS` or `FIXED`, the main chat runs `worktree.sh land {name}`: it runs the project's check on what would land, a red one refusing with nothing committed, then commits a dirty worktree (`-m`), fast-forwards the base, pushes it unless it is `main` or `master`, and removes the worktree and branch, one stderr line and a non-zero exit on every refusal. Exit 3 is no refusal: the landing stands and its worktree is closed, only the push failed, and gitter finishes that push alone. Gitter takes every refusal but a red check, which is fixed in the worktree: it commits and merges with the lander's report path as its REPORT_PATH, and teardown belongs to that same MERGE dispatch. Either way `git worktree list` verifies it. The return ends `worktree removed: {path} · branch {deleted|kept}` or `worktree kept (locked): {path} — {reason}`. A needed keep is `KEEP: {reason}` in the brief, never a teardown ban; gitter keeps the branch and locks the worktree with that reason. A reasonless removal ban becomes a lock with reason `kept by caller, no reason given`. The main chat that kept it carries the `kept (locked)` line in its Verdict until it orders gitter to unlock and remove it.

6. **Close without a merge.** A lander `FAIL` not retried, an abandoned foreman `PARTIAL`, a dropped flight or an abandoned dead agent's flight still closes, after its writers stop. The main chat removes the clean linked worktree with `worktree.sh remove` (gitter on a refusal), keeping and naming any unmerged branch (`-d` only, never `-D`). Dirty work is locked with the reason it waits and the user is asked what to do with its changes; the Verdict names what stayed. The main checkout is never a close target.

7. **Measure.** `/flights:doctor`, run by the user, reports the measure for the tree.

## How the rules reach loops

Flights links no rule into `~/.claude/rules`. At each main-chat session start it removes the `flights-{stem}.md` symlinks to a `rules/{stem}.md` that earlier versions left there; a user's own file or other link stays.

- The persona (`plugins/flights/plugins/flights/agent-rules/persona.md`: one paragraph, word for word from the MIT-licensed project ponytail, never adapted or trimmed, saying to solve the whole problem with the least new code) opens the description of the tool `open-flights` and stands verbatim before the code rule in the definitions of `flights:foreman`, `flights:foreman-sonnet` and `flights:lander`.
- The description of `open-flights` carries the persona, then the build-and-land rule (`plugins/flights/plugins/flights/rules/life-cycle.md`); the tool is offered to the main chat and `flights:speccer` only. A call lists the repository's open worktrees with branch and uncommitted state (package `open_flights`).
- The flights code rule (`plugins/flights/plugins/flights/agent-rules/code.md`: how code is written, what it records about itself, how tests are written) stands verbatim in the definitions of the same three agents; persona and code rule are rendered there by the plugin's `scripts/agent-rules.py`. The main chat and other loops, `flights:speccer` included, do not hold it.

Reasons, Codex and OpenCode delivery: `docs/design/rules/rules.md` § Flights-owned rules.

## Choosing a tier

The main chat chooses at dispatch; a foreman spawns nothing.

| Choice | Decided by | Rule |
| --- | --- | --- |
| Foreman tier | open decisions, unknown causes and what others copy; never size, module count, risk or hard-looking cases | `flights:foreman-sonnet`: the rest, kept maximal — edits a pattern fixes (existing code, a rule, the finished core), its brief naming that pattern, a large rest split by area · `flights:foreman`: the core, built first — what the rest depends on or copies, each pattern's first instance, every open decision and unknown cause, its brief ending at its last open decision · before either, the laziest rung that reaches the whole acceptance: what exists, small work by hand, judgment-free toil to a `haiku` agent, else `sonnet` |

The lander itself has no tiers: `flights:lander` lands every worktree.

## What passes between agents

In the build/land lifecycle:

- **Messages only.** A brief is the spawn prompt, and a return is the final message.
- **One build/land file.** The build/land protocol creates no run log, brief file, return file, gate file or spec file; its one file is the lander's review, `review.md` in the flight directory `flights/{flight}/` in the project's flights folder (`.professor/.flights/` where the project has `.professor/`, else `.flights/`), the lander's default REPORT_PATH, so one directory per flight holds its requirements, spec, research and review.
- **The other path that travels** is a tracer run, when one exists, named in a brief so the receiver may reuse it (a foreman spawns no tracer).
- **A foreman's brief carries:**
  - the work and its acceptance;
  - where to work;
  - the project's test commands, where its root contract lacks them;
  - a tracer run path, when one exists.
- **A foreman's return:**
  - first line `DONE {name}` or `PARTIAL {name}: {what is left}`;
  - the fixed block: `ACCEPTANCE`, `DECISIONS`, `FILES`, `TESTS`, `OPEN`, `OUTSIDE`; `DONE` only when no row is open ([flights-foreman.md](flights-foreman.md#the-return)).
- **A lander's return:**
  - first line `PASS`, `FIXED` or `FAIL {worktree}`;
  - then each judged finding, fixed or listed;
  - the sync outcome;
  - each project's last full-gate verdict line;
  - the residuals, with the count of LOW findings not judged, and the decisions;
  - the lander's report path.

## Reading and the trace store

- **The foreman reads what the build needs:** the files it changes, the code it calls at its signatures and contracts, and the closest pattern once.
- **A foreman calls no tracer.** It reads through [`scout`](#scout); a tracer run path in its brief may be reused.
- **The store is per repo.** Every tracer run lives under `/tmp/{project}/tracer/`, and each answer records the sha256 of every file it cited.
- **The tracer checks the store first.** Recall searches every earlier run of the same repo root, with no age limit.
  - An answer whose cited files all match their recorded hashes is fresh: it is returned with no walk.
  - An answer with changed files re-walks only the threads that cite them.
- **No hook prepares, forces or gates a tracer.** The tracer opens its own run and recalls as its first command.

## Scout

`scout` is the plugin tool (`plugins/flights/plugins/flights/hooks/scout.ts`, kit `skills/scout/`) that reads the repository for `flights:foreman` and `flights:foreman-sonnet`. Why: a foreman paid most of its price for finding and rereading code.

- **Rounds:** `seek` ranks the files the brief points at and asks which to open, `read` opens them and keeps line ranges, `more` does the same for what those readers named and did not see, `check` takes places out and names what is missing, then `lines` prints what is left. Haiku answers the asks; the rest is Python.
- **Pages:** a long answer has a second and a third page, asked for with `page`; a later page never reads the repository again.
- **`show`:** the same tool prints what the foreman names (definitions with their uses and tests, a file, a line range). It runs no model and leaves out lines the foreman has already been shown.
- **Claude Code's limits on plugin tools** shape `hooks/ask.ts` and the tools on it: a hook ends after 40 s of its own time, so a wait sits inside an engine call, and a tool ends after 20 minutes and keeps nothing, so a round of asks is capped.
- **Codex:** the Codex foremen keep the codebase map instead.

## Waiting

- **Agents** are waited on by ending the turn; the lander's one child is `gitter`.
- **Commands** that can run long, in `flights:lander`, `flights:foreman` and `flights:foreman-sonnet`, go to the background as `rm -f {log}.rc; ({command}) > {log} 2>&1; echo $? > {log}.rc`, `{log}` a name no earlier run used, and are awaited with the plugin's `wait-4-min` tool: it ends at most 4 minutes after the calling message's request was sent, waiting at least 15 s, or, when that moment is unknown, 170 s from the call, saying so, with each log's exit code and last lines, or `RUNNING`; a log Claude Code's own background writes has ended at its `[exited with code N]` line. A run started in another form ends the wait too, because agents wrote `{stem}.rc` in spite of the form and 10 of 11 waits ran their full 4 minutes: that name is read as well, and without an exit code the run has ended, code unknown, once no live process is found that writes its log; `UNKNOWN` says it could not be told. Claude Code moves a sub-agent's Bash call to the background at 180 s, a plugin's tool it lets run, and 4 minutes stay inside the 5-minute prompt cache. Why it matters: over 239 past landings the requests that followed one wait of 290 s or more cost $77, against $9 in slices under 300 s. Without the tool the wait is a Bash loop of 170 s.
- **A lander message that opens with none of `PASS`, `FIXED`, `FAIL`, `REVIEWED` or `BLOCKED` is a stall, never a return.** The main chat reads which children finished with `pfm transcript agents {session}` and resumes that lander by `SendMessage` at once. Why: in an adopter's landing on 2026-11-16 a lander ended its turn waiting for agents that had already returned and sat idle 297.5 minutes.
- **Never end a turn while your own command runs.** An agent woken by its own finished background command can have its final notice delivered to the main chat instead of its parent.

## Tests

- **Who runs what:**
  - a foreman runs the new tests red on the unchanged code and then the affected tests and static checks, never the whole unit suite, also where the acceptance names it (that row goes under `OPEN` as `lander's gate`); a red in a file it did not touch goes under `OUTSIDE`; the full gate is the lander's;
  - on a flight, only the lander runs the full gate, for the merge of its worktree, after every HIGH and MEDIUM finding is fixed and the affected tests are green, those tests left to the gate where it keeps the verdicts of steps whose files did not change; a gate the project lets start while files change starts beside the review instead (never under STOP_AT `review`). The gate reruns after a fixed red, or after any fix since an early start;
  - on small code work, the main chat runs the full gate when the change spans layers or the project's done-gate requires it, then commits through `worktree.sh commit` once the check passes, gitter on a refusal other than a red check.
- **A red full gate:** a red anywhere, inside the change or outside it, is the lander's: it fixes the cause, gets the failing tests green with the affected-test command (skipped where the gate keeps verdicts), then reruns that gate, until every suite is green, with no repeat cap. The one exception is a red the gate's own output names as red on the base too, by the same failure: it goes to RESIDUALS as `red on the base` with its test named, unsearched, and does not make the landing `FAIL`. The commit gate of gitter stays strict: the main chat mends the base before such a landing merges.
- **A project's test commands:** its root `CLAUDE.md` names the affected-test command and the full gate (this repo's § Fence). Its path-scoped testing rule, where one exists (this repo's `.claude/rules/pfm-testing.md`), arrives by itself once an agent opens a test file or names the test runner.
- **Where tests run:** this repo runs every test in the fence through `.claude/scripts/test.sh`.

## Effort buttons

The `thinking-harder` plugin gives an agent whose frontmatter carries `effortControl` three tools, `effort_up`, `effort_down` and `effort_auto` (`mcp__thinking-harder__…`), and steers its effort while it works (`plugins/thinking-harder/README.md`). `effortControl: on` takes the plugin's default band, floor medium and ceiling xhigh. The two foremen take a narrower band, below.

| Agent | `effortControl` |
| --- | --- |
| `flights:foreman`, `flights:foreman-sonnet` | floor medium, ceiling high; both start at medium |
| `documenter` | `on` |

`pcm` does not carry `effortControl`. `flights:lander` carries no `effortControl` and no buttons. Every steered agent but the two foremen lists the three tools in its own `tools:` line under the `mcp__thinking-harder__` prefix; the two foremen carry no effort buttons and a `tools:` line without them. The plugin steers a foreman: one step up at a failing test run, home at the next green ([flights-foreman.md](flights-foreman.md#effort)).

## Decisions

- **A failing gate is fixed in the code.** A foreman raises a limit only through the project's documented exception route, the reason recorded there and in its `DECISIONS`; the lander judges it.
- **Never ask.** A foreman or lander never asks the user. It decides, and lists its decisions in its return.
- **Critical decisions go to the main chat.** A critical decision is one where being wrong costs data, privacy or patient data, money, security, or anything irreversible. `flights:foreman` sends it to the main chat (`SendMessage(to: "main")`) with the choice it is proceeding with, keeps working, and adopts an answer that differs, and does the same for a choice others will build on; `flights:foreman-sonnet` and the lander, which hold no `SendMessage`, list it first in their return's `DECISIONS`.
- **The place is the parent's.** A foreman's prompt names no worktree: it works where its parent points it, and the main chat owns the place, the landing and git.

## What the build/land lifecycle never carries

| Absent | Instead |
| --- | --- |
| Agent hooks (cut gate, call cap, stop hooks, wait denial) | the protocol in the agent file |
| A call or round cap | the foreman's `scout` call, one `show` for what it lacks and one write round are its protocol |
| A foreman's child | the main chat splits work across foremen |
| Flight files and a run log | messages |
| Review lenses (a security seat, fixed tracers) | the `review` tool's questions and the lander's judging |
| A second gate round | fixes inside the one lander |
| A required specification or requirements interview step | the main chat settles requirements; the user may independently request `flights:speccer` |

## Harness settings

The deepest chain is main → `flights:speccer` → `flights:tracer` → `flights:sub-tracer` → its child `flights:sub-tracer`: four levels below the main chat; a foreman spawns nothing and sits at one. pfm writes `CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH` and `CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS` onto every Claude Code launch line (`pfm/internal/claudelaunch/knobs.go`). A spawn refused at the concurrency limit never started, and goes out again once a slot frees.

## Surfaces that stay in sync

| Surface | File | Holds |
| --- | --- | --- |
| The agents | `plugins/flights/plugins/flights/agents/*.md`, shipped by the `flights` plugin as `flights:{name}`; Codex and OpenCode keep the hyphen names `flights-{name}` | The protocols |
| The lander's kit | `plugins/flights/plugins/flights/skills/review/`, `hooks/review.ts` | The `review` tool |
| The foremen's kits | `plugins/flights/plugins/flights/skills/scout/`, `skills/show/`, `hooks/scout.ts` | The `scout` tool |
| The wait kit | `plugins/flights/plugins/flights/skills/wait-4-min/`, `hooks/wait-4-min.ts` | The `wait-4-min` tool |
| The command | `plugins/flights/plugins/flights/commands/doctor.md` | The meter |
| The rules | `plugins/flights/plugins/flights/rules/life-cycle.md`, `agent-rules/`, `hooks/open-flights.ts`, `open_flights/`, `scripts/agent-rules.py` | [How the rules reach loops](#how-the-rules-reach-loops) |
| The measurement | `pfm tokens --tree` in `pfm/internal/tokens/` | The measure's numbers |
| Dispatch routing | `plugins/flights/plugins/flights/agents/foreman.md`, `plugins/flights/plugins/flights/agents/foreman-sonnet.md` — `description:` | Foreman suitability; main chat → foreman → main chat → flights:lander → gitter |
| Landing | `plugins/flights/plugins/flights/agents/lander.md` | Main-only landing after every foreman returns: sync, review, fix, affected tests where the gate keeps no verdicts, full gate, report |
| The tracer | `plugins/flights/plugins/flights/agents/tracer.md`, `plugins/flights/plugins/flights/skills/tracetree/`, `docs/design/tracing/` | The store and its reuse |
| This directory | `docs/design/flights/` | One file per member, this file for what they share |

## Open items

- The baseline before this design: a median of 41 landed lines per million input tokens over 166 flights in the 14 days to 2026-10-18. Agents that wrote no code took 61% of the input. The first flights on this design are measured against it with `/flights:doctor`.
