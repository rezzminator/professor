# rr-mini

`rr-mini` reads a source the caller already located and returns each fact with its URL. `rr` maps an unknown knowledge area; `rr-mini` fetches from a known location, such as Anthropic's documentation, a named docs page or a repository file.

## Identity

| Field | Value |
| --- | --- |
| Kind | original agent, harvester's `plugins/harvester/omp/agents/rr-mini.md` ([rr.md](rr.md#surfaces-that-stay-in-sync)) |
| Model, effort | `haiku`, `high` |
| Spawns | nothing: it holds no tool for it |
| Long pages | `Grep` and `Read`, opened only on the Markdown file a harvester `read` with `include_content: false` names: WebFetch cuts a page at 100,000 characters and harvester's inline output at 50,000, while the saved file holds the whole page |
| Writes | no run directory |

## When a caller picks it

- The caller can name where the data lives: a documentation page, a URL, a repository file. `rr-mini` reads that source directly and returns each fact with its URL.
- The caller does not know where the answer lives, or the question spans several fields: use `rr`, which plans the sub-areas, digs, verifies and saves a run.

- The caller wants what the sources say, gathered and summed up. A judgment or a decision is not asked of `rr-mini` or `sub-rr`: both run on the smallest model, and their descriptions say so (the owner's ruling, 2026-12-31).
- One page and one question need no agent: harvester's `ask` answers it in the caller's own call.

## What the runs measured

One run, 2026-11-23: two questions on the Claude Code hooks reference, budget 4. It made one WebFetch. The first question came back answered with three verbatim quotes. The second came back part-answered: the page was cut at 100,000 characters before its `SubagentStart` section, and the run spent no retry on it. That run led to the long-page rule in its READ step and the SEARCH THE TEXT step.

A second run, the same day, on the same brief, after the fix: five tool calls. Both questions came back answered. The second quoted the `SubagentStart` section, found by Grep in harvester's saved copy of the 1,395,215-character page. Its quotes match the page's text, apart from one curly apostrophe turned straight and `.md` appended to one embedded link.

In omp, 2026-12-31: two questions on sqlite.org came back answered with right quotes in 33 s.

## Surfaces that stay in sync

| Surface | Holds |
| --- | --- |
| harvester's `plugins/harvester/omp/agents/rr-mini.md` | the agent |
| `rr.md` § The family | its row |
