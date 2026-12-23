# reviewer

`flights:reviewer` (`plugins/flights/plugins/flights/agents/reviewer.md`) reviews one diff of any size and writes its report: the lander's reading and judging without the landing. Sonnet, effort medium, the `review` tool, then the judgment through `review.py mark`. It fixes nothing and runs nothing; REPORT_PATH is its one file. A brief with no diff to review (compare two patches, grade work, review a plan) returns `BLOCKED: not a diff review` before any call.

## Inputs

| Input | Meaning |
| --- | --- |
| TREE | the checkout to read |
| BASE | the sha the change is measured against |
| HEAD | optional: a sha reviews the commits BASE..HEAD and TREE must sit on it; absent or `WORKTREE` reviews everything in TREE that BASE lacks, uncommitted and untracked work included |
| PATHSPECS | optional: only findings at files under them count |
| MODE | `pre-merge` (default) or `post-merge` |
| INTENT | the request, a builder's return, commit messages: claims to test |
| REPORT_PATH | default `/tmp/{project}/review/{BASE7}-{HEAD7\|WORKTREE}.md` |

## Verdict and report

- **Verdict by MODE:** pre-merge gives MERGE or DO NOT MERGE; post-merge gives KEEP, FIX-FORWARD or REVERT. A HIGH finding left open decides against.
- **Refused names:** Claude Code refuses a sub-agent's write to a `.md` named `REPORT*` or `SUMMARY*`, and the reviewer then returns `NOT SAVED` with the report inline.
- **Readers:** `gitter` Phase MERGE refuses while the file is absent or a finding is neither `resolved` nor `waived`; `/pfm:release` dispatches one `flights:reviewer` over the `pfm-update` area's PATHSPECS when the cut changes that area. `flights:lander` dispatches no reviewer: it has its worktree read by the same tool ([flights-lander.md](../flights/flights-lander.md)).

## Bench

The lander's keyed review bench ([flights-lander.md](../flights/flights-lander.md#the-bench)) is this agent's bench, the reading being the same tool and the judging the same text. The reviewer's own run on two of its cases:

| Case | `flights:reviewer` | A plain Opus chat |
| --- | --- | --- |
| first | 12 of 14 defects, $0.64 | 11 of 14, $1.30 |
| second | 7 of 7, $0.29 | 7 of 7, $0.53 |

The older ledger is [reviewer-bench.md](reviewer-bench.md).
