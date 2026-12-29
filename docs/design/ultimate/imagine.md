# imagine

`imaginator` is the agent for novel visual work (a page, canvas, scene, terminal screen or desktop surface), made at the model's highest level, past its standard, from the user's words to a delivered result. The owner ruled that this is its one purpose; the ultimate of any other work is asked of `/ultimate`. The chat that was asked spawns it directly and meets the work once at the end; no command, skill or rule stands between them. The `ultimate` skill (`ultimate.md` in this directory) is the law the agent loads.

## Contents

- [Identity](#identity)
- [The flow](#the-flow)
- [Why the agent alone](#why-the-agent-alone)
- [Why one builder](#why-one-builder)
- [The dispatch and the brief](#the-dispatch-and-the-brief)
- [The caller's look](#the-callers-look)
- [The imaginator agent](#the-imaginator-agent)
- [Boundaries](#boundaries)
- [Surfaces that stay in sync](#surfaces-that-stay-in-sync)

## Identity

| Field | Value |
| --- | --- |
| Kind | agent, `templates/global/agents/imaginator.md` |
| Entry | asks for novel visual work |
| Spawned by | the main chat; the `themer` agent, for a new theme |
| Model, effort | `sonnet`, `xhigh`, unless the user names a model for the run |
| Owns | the brief, the build, its checkpoint, its publish, the law of the work |
| Returns | `BUILT`, `PARTIAL` or `BLOCKED`, how to see it, what was verified and on what, what a further pass would raise, and what the caller does next |

## The flow

The ask → the caller spawns `imaginator` with the user's words and edges → the agent loads `ultimate`, writes `$HOME/.local/state/imagine/{slug}/brief.md` and builds the work → the caller looks once and reports to the user.

## Why the agent alone

The owner ruled that the agent alone is sufficient. A chat routes to it by its `description:`, so everything the caller must know sits in the two texts it reads: what to pass is in the description, and what to do afterwards is the last line of the return.

## Why one builder

- One `imaginator` run builds all of it, whatever its size and however many units it crosses, beside no foreman or second builder: one maker means one conception, and the work is conceived whole.
- Raise passes go back to the same agent by message, because it holds the checkpoint and the idea; a fresh builder would re-conceive the work.

## The dispatch and the brief

The caller passes the user's words verbatim; every edge they fixed (medium, target, scope, budget); where the material lives, an existing version of the work included, and its read-only route; and the build directory when there is one. The agent writes `brief.md` from that itself, so the caller has no document to write and no room to decide in advance what the agent was sent to imagine: a form or design the caller adds is a suggestion, never an edge.

The build directory is the one passed; work inside a project goes where its rules put it (a worktree); otherwise it is `build/` beside the brief.

A sub-agent has nobody to ask, so words that read two ways take the likelier reading, named in the return's `OPEN` line.

## The caller's look

The return ends with a `CALLER` line, because the caller reads the return and never the agent's prompt. It carries three rules:

- The caller meets the finished work once on its real surface, then reports how to see it first, its own findings, then the agent's `NEXT` list.
- A further pass runs only on the user's word, by message to the same agent, on the list the user ruled.
- A reaction is read by its content, never its tone. An ambiguous one (a swearing "what is this?") keeps the boldest element, which the line names, and gets one question: push it further, or take it out? This keeps the element from being deleted as a mistake when the user was reacting to its force.

## The imaginator agent

The agent is the one maker. Its prompt carries the law in five parts:

| Part | What it holds |
| --- | --- |
| The nine laws | floor not ceiling; imagine; the boldest element; one living view; imagination not a menu; the form imagined and the facts read, never invented; look and raise; deliver plain; raise the work, never the permissions |
| Imagine | the steps before the first file: find the work's own conception in the written conclusions, push past the first idea until one surprises, leap in kind not polish, name the boldest element, go deeper never wider |
| Make | one maker, one finished work, a prototype before wiring into an existing system, a work its receiver watches as one living view with time as its motion, scripted numbers, chosen details |
| Look and raise | meeting the work on its real surface with real input, the real frames and measurements on the target, the harshest-expert judgment, forcing a failure to prove it |
| Page, canvas or scene | the target proof (an `Artifact` that is absent or denied ends the run as `BLOCKED`, never a local file in its place), the limits, the traps met before, the browser look, publishing |

Its run is bounded by a checkpoint: `CHECKPOINT.md` in the build directory is updated at every milestone and before every compaction, and a resumed or raised build starts from it, never from a fresh read of the brief. The agent's own first move after loading `ultimate` is to write the brief, raise the ask and run the skill's order through its first three steps, the conclusions written to `CHECKPOINT.md` before anything is designed.

### Three counted passes

The imaginator makes the work in three counted passes and returns once.

- Pass 1 builds the imagined work whole: every part present and working before any part is raised.
- Passes 2 and 3 each open with one look at the whole work as the harshest expert, list what that look raises, weakest first, and close when the list is done and one look confirms it.
- A fix to what a pass itself broke belongs to that pass; anything else found mid-pass goes on the next pass's list, and after pass 3 into the return's `NEXT` line, which names what a fourth pass would raise.
- A pass whose opening look lists nothing ends the passes.
- A raise from the caller is one more pass, on the caller's list alone.
- The pass in hand is the first line of `CHECKPOINT.md` (`pass {n} of 3`), so the count survives a compaction.

Why a count: under the earlier stop rule ("stop when only polish is left") the agent judged its own stopping point. On 2026-12-13 three runs lasted 5.4 to 7 hours before the owner called them back, and a run's first return came after 3.7 to 5.4 hours. The owner ruled out any clock or time budget and fixed the count instead: the ultimate result first, then two improvements.

Open item: the count of three rests on no bench run.

## Boundaries

- The agent writes only in the brief's folder, the build directory and the target; the material and everything else are read-only.
- It spawns no agent, foreman or second maker; a helper only gathers, reads and aggregates bulk material.
- Nothing is published, pushed or committed beyond the target the user's words name.

## Surfaces that stay in sync

| Surface | Holds |
| --- | --- |
| `templates/global/agents/imaginator.md` | the agent and the law |
| `templates/global/skills/ultimate/SKILL.md` | the skill it loads; its description sends novel visual work to the agent |
| `.claude/agents/themer.md` | the dispatch for a new theme and its edges |
| `templates/global/retired.json` | the retired names that point adopters at the agent |
| `templates/refresh-map.json` | the agent's refresh-map entry |
