# flights:lander

The lander takes one worktree's whole change after every foreman on it has returned. It has the change read by the plugin's `review` tool, judges what comes back, fixes every real HIGH and MEDIUM finding and runs the full gate until every suite of every touched project is green, a red on the base apart. One worktree gets one lander: there is no separate reviewer, no second round and no second lander.

## Contents

- [The shape](#the-shape)
- [The flow](#the-flow)
- [Input](#input)
- [Sync to the target](#sync-to-the-target)
- [The review tool](#the-review-tool)
- [Judge](#judge)
- [Fix, test, gate](#fix-test-gate)
- [The waits](#the-waits)
- [The return](#the-return)
- [The bench](#the-bench)
- [Declaration](#declaration)

## The shape

`flights:lander` is Sonnet, effort medium. It spawns no reader: the reading is the `review` tool's, which asks Haiku one question per call (`$.model.complete`, no tools), so the lander's context holds what stands, and the production code itself only of a small change, never a pack or a raw answer. Its one child is `gitter`. Without the tool (Claude Code's function hooks off, or `REVIEW FAILED`) it reads the change itself, production code first, and writes the report in the same form, with HIGH and MEDIUM findings only.

- **Why a plugin tool and not agents:** a lander that spawned its readers got one wake per finished reader and paid about 150 output tokens per spawn, and each agent started on 13,000 to 21,000 tokens of context it never used.
- **Why Sonnet:** over 225 past Opus landings ($956) the review was 41% of the price and everything after it 58%; the same rest on Sonnet costs 24%.

## The flow

```text
request + returns -> sync to TARGET's tip -> `review` (one to six minutes) -> claims judged on disk
-> `review.py mark` writes the report -> every fix in one message
-> affected tests (skipped where the gate keeps verdicts) -> full gate, awaited with `wait-4-min` -> return
```

## Input

- WORKTREE, BASE (the sha the change is measured against), TARGET (the branch or sha it lands on, `develop` when absent).
- COMMANDS: each touched project's affected-test command and full gate, where the root contract lacks them.
- INTENT: the request and the foremen's returns, their decisions included, read as claims to test, as text or as the paths of the files that hold them.
- STOP_AT `review` (optional): write the report and return after the review; no fix, test or gate.
- REPORT_PATH (optional): default `flights/{flight}/review.md` in the project's flights folder (`.professor/.flights/` where the project has `.professor/`, else `.flights/`), the flight directory that also holds the spec phase's `requirements.md`, `spec.md` and `research/`.

## Sync to the target

`ls-remote` settles whether origin is ahead of the local branch; a failure is `unknown`, never up to date. When TARGET is not an ancestor of the worktree's HEAD, `gitter` stashes, rebases and pops (on Codex, where no role writes git, the lander returns `BLOCKED sync first` instead); the lander resolves each conflict with the change's intent on the tip's code, and BASE becomes the tip.

## The review tool

`hooks/review.ts` with the kit `skills/review/` (Python, no model call in it); offered to `flights:lander` and `flights:reviewer` alone.

1. `plan` cuts the change into packs (a unit of changed code with the function around it, its callers and the unchanged twins its new lines name) and words the asks: request, wiring, order, state, claims, seams, tests (asked twice), removed names still standing, unchanged users of what changed.
2. Every ask is one Haiku completion at high effort. Asks of one pack share its text as a cached prefix.
3. `settle` groups the claims by place and asks, at low effort, with the deciding code shown, whether each stands; `again` does so once more for those left open, with the code their own words name.
4. `report` prints the HIGH, MEDIUM and OPEN findings that stand (`F{n}`, `FAIL`, `BY`, `×n` readers), counts the LOW ones in one line and, for a small change, prints the production code itself; it writes REPORT_PATH with a status for each finding, a LOW one `waived — LOW, not judged`.

- **Limits:** 32 asks at once, 240 s an answer, 480 s a round, because Claude Code ends a plugin's tool after 20 minutes and keeps nothing of it. A question that got no answer is named in the result (`LOST`). A tool answer stays under 47,000 characters: past 50,000 Claude Code hands the agent a file instead.
- **Price:** the result ends with `SPENT haiku …`, the tokens of its own calls, which stand in no transcript; `/flights:doctor` prices them from that line.

## Judge

Each HIGH, MEDIUM and OPEN is read at its code in one or two calls; unless the brief says `LOW: fix`, nobody opens, judges or fixes a LOW (one the readers left undecided is no finding and stands in `dropped.txt`). Why: over 2,523 past findings 58% were LOW and 77% of those were never fixed, while judging and fixing findings is 47% of a lander's money. The findings the lander adds itself (`NEW`) are HIGH or MEDIUM only. `out` needs a line that makes the failure impossible, or the request ordering exactly that: "a later step repairs it" and "the same defect, seen from its test" were the two reasons a lander dropped true findings, so the first is no reason and `mark` refuses to fold findings that stand at different places. One look that does not settle an OPEN waives it as undecided, into RESIDUALS. A defect older than the change is `waived not this change` and never blocks. `mark REPORT_PATH` writes the judgment; the report is the file gitter's MERGE gate reads.

## Fix, test, gate

- Fixes come first, with the review still in context. Why: a fix needs the lines the review already read; a bench landing that shed the review before fixing spent 41 requests and $1.45 re-reading, against 6 requests and $0.23 where the fixes came first.
- The affected tests of the change and the fixes run first, with the project's affected-test command. Where the project says its full gate keeps the verdicts of steps whose files did not change, the lander skips that run and goes straight to the gate, which runs those tests.
- The full gate runs every suite of each touched project after the fixes.
- **Early gate:** where the manual says its full gate may start while files still change, the lander starts it in the background in the same message as the review call (never under STOP_AT `review`), waits for it at the gate step, and reruns the same command if it fixed anything since that start, the gate's own reds included.
- **A red** is the lander's, inside the change or outside it: fixed at its cause, its own tests greened (that run skipped where the gate keeps verdicts) and that suite rerun.
- **A red on the base:** one the gate's own output names as red on the base too, by the same failure, goes to RESIDUALS as `red on the base` with its test named. The lander does not search it, and it does not make the landing `FAIL`. The commit gate of gitter stays strict: the main chat mends the base before such a landing merges.
- A line `pcm` owns goes to RESIDUALS with its exact new text; the main chat hands it to `pcm` word for word.
- **`rm`:** an `rm` names a literal path, never one built from a variable or a substitution (`rm -f /tmp/gate/*.rc`, not `L=/tmp/gate; rm -f $L/*.rc`). Why: `rm -f $L/*.rc` inside a multi-line command was held 52.4 minutes on Claude Code's dangerous-rm approval although permission prompts were off. Reproduced live on Claude Code 2.1.327 on 2026-11-18 with four shapes: a literal directory with a glob ran, a variable without a glob ran, a variable with a glob on one line ran, and the multi-line variable-with-glob shape was held ("Dangerous rm operation on possibly-empty variable path").

## The waits

Commands that can run long go to the background as `rm -f {log}.rc; ({command}) > {log} 2>&1; echo $? > {log}.rc`, `{log}` a name no earlier run used (the `rm` because a log path used twice would otherwise answer with the first run's exit code; the new name because a wait can start before the `rm` has run) and are awaited with the plugin's `wait-4-min` tool: it ends at most 4 minutes after the calling message's request was sent, so a wait after a Bash call in the same message still ends inside the cache (it waits at least 15 s, and 170 s, saying so, when that moment is unknown), then each log's exit code and last lines, `RUNNING`, or `UNKNOWN` where it cannot tell; a log with no `.rc` that closes with `[exited with code N]` has ended. The lander sends one wait a message: two Bash waits in one outlast the prompt cache. Claude Code moves a sub-agent's Bash call to the background at 180 s, a plugin's tool it lets run; 4 minutes stay inside the 5-minute prompt cache. Why it matters: over 239 past landings the requests that followed one wait of 290 s or more cost $77 against $9 in slices under 300 s, and in one landing on a loaded host 14 of 32 requests were 170-second Bash waits, 28% of its price. Without the tool the wait is the Bash loop of 170 s.

## The return

```text
PASS {worktree} | FIXED {worktree} | FAIL {worktree}
SYNC {up to date | synced {old base} → {tip}, resolved {paths}}{; drift {repo} …}
FINDINGS F{n} {fixed — file:line | open — why}, … | none
GATE {project} · {last result line as printed}{; fixed {test} — {file:line}}, …
RESIDUALS {what is left open or waived}{; {n} LOW not judged} | none
DECISIONS {decision — reason}, … | none
REPORT {path}
```

`PASS`: nothing to fix; `FIXED`: no finding left open and every red fixed; both with every suite green but for a `red on the base`. `FAIL`: a finding of this change left open or any other red, whatever else is said. STOP_AT review → return `REVIEWED {WORKTREE} · {n} findings, {l} LOW not judged · REPORT {REPORT_PATH}`.

## The bench

Keyed review bench, 7 cases with 71 planted or known defects, review only, one run each:

| Reviewer | Found | Price |
| --- | --- | --- |
| this lander | 67 of 71 | $4.52 |
| plain Opus | 59 of 71 | $6.64 |
| plain Sonnet | 56 of 71 | $3.18 |

On the largest case (24 defects) this lander finds 21 for $2.24; the Opus lander it replaced found 19 for $6.36.

Whole landings of one build each: a command-help job, a map job and a compaction job; one run each, the build by `flights:foreman-sonnet` with `scout`, the landing by this lander, against the same jobs under the agents replaced (Sonnet foreman without `scout`, Opus lander with checker agents):

| Job | Before: build + landing | Now: build + landing | Acceptance rows met, blind-graded |
| --- | --- | --- | --- |
| a CLI library's help flag (Go) | $0.88 | $0.65 | 8 of 8, before 8 of 8 |
| the codebase map narrowed to a worktree's folders (Python) | $0.89 + $1.39 = $2.28 | $0.85 + $0.77 = $1.61 | 11 of 12, before 12 of 12 |
| a plugin's own compaction request (TypeScript) | $1.77 + $2.64 = $4.41 | $0.94 + $1.29 = $2.23 | 13 of 14, before 14 of 14 |

Three jobs together: $7.57 before, $4.49 now, 41% less. The one row missing in the map job is a line of a file only `pcm` writes; the lander returns such a line under RESIDUALS, and that `pcm` run is not in the price.

- **Rejected:** a lone builder landing its own work after a `review` call. Over the three jobs it saved another 8% ($4.13), nothing on the largest one, and its map build met 10 of 12 rows against 11, with 5 defects against 4 under the same blind grader.
- **Rejected:** Haiku builders, at $1.97 for the compaction job, which met 10 of 14 rows with 7 defects.
- **Reader facts:** 122 of 123 keyed defects are found by some reader at high effort, and no single code question is needed; thinking is 90% of the tool's price.
- **Unbenched:** a second run of the seven cases; a change past 10,000 lines.

The older ledger is [flights-lander-bench.md](flights-lander-bench.md).

## Declaration

- `plugins/flights/plugins/flights/agents/lander.md`: sonnet, effort medium, no `effortControl`; `tools:` Read, Write, Edit, Bash, Agent (gitter), `mcp__flights__review`, `mcp__flights__wait-4-min`, the two handoff-compaction tools, `mcp__thinking-harder__effort_ask`.
- Kits: `skills/review/`, `skills/wait-4-min/`; tools: `hooks/review.ts`, `hooks/wait-4-min.ts`, sharing `hooks/ask.ts`.
