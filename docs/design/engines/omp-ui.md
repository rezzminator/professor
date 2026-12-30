# omp's status lines, sub-agent list and /ultimate

What `pfm install` puts into an omp home, and why none of it reaches the model.

## Contents

- [The rule](#the-rule)
- [What is installed](#what-is-installed)
- [The lines](#the-lines)
- [The sub-agent list](#the-sub-agent-list)
- [Opening an agent](#opening-an-agent)
- [Where the figures come from](#where-the-figures-come-from)
- [/ultimate](#ultimate)
- [Surfaces that stay in sync](#surfaces-that-stay-in-sync)

## The rule

An omp chat starts with omp's own context and nothing of Professor's: no prompt, persona, skill, agent, tool or MCP server. A piece of Professor enters only when the owner asks for that piece. What is installed here keeps the rule: the extension registers no tool, command or prompt and sends no message, and a command's text is sent only when the user types it. A skill would break it, since omp describes every skill to the model in every chat.

## What is installed

`wireOMPUI` (`pfm/internal/installer/omp_ui.go`), for the agent directory of each omp account in use:

| Piece | Where | Source |
| --- | --- | --- |
| status lines and sub-agent list | `extensions/professor-ui.ts` | `pfm/internal/installer/assets/omp/professor-ui.ts`, embedded |
| `/ultimate` | `commands/ultimate.md` | the body of `templates/global/skills/ultimate/SKILL.md` in the source clone; none without a clone |
| sub-agents on the 5-minute prompt cache | `config.yml`: `task.agentCacheRetentionOverrides`, `short` for each agent omp ships | `ompAgentCache` |
| omp's own copies of the same facts, off | `config.yml`: `statusLine.preset` `custom`, `statusLine.leftSegments` `["pi","mode"]`, `statusLine.rightSegments` `[]`, `statusLine.contextLine` `off`, `display.pinnedAgents` `off` | `ompUISettings` |

- The display settings are changed only in the run that first creates the extension, through `omp config set`, and only where the user set nothing. One turned back later stays as the user left it.
- The sub-agents' cache lifetime is set in every run that finds none. Any value of the user's is kept, `{}` (every agent on the chat's own lifetime) included. omp takes no wildcard: an agent the user defines needs its own entry.
- A `commands/ultimate.md` pfm did not write is kept, on install and uninstall.
- `pfm uninstall` removes both files and resets each setting that still holds install's value.
- omp loads extensions and commands at start: an open chat takes a new version after `/reload` or a restart.

On a Herdr host `pfm install` also has Herdr put its own state reporter into `extensions/`: [hooks.md](../hooks/hooks.md#native-omp).

The theme is another surface: [theme-sync.md](theme-sync.md). Every colour of the lines is a token of omp's theme, so they follow it.

## The lines

Drawn below the input box. omp ignores an extension's footer (`setFooter` is a no-op), so they are a widget.

1. Model and effort, folder, branch with staged and modified counts, the chat's name, how many agents run.
2. The context gauge and pulse on the scale of pfm's status line, share and tokens of the window; the chat's age; spend; tokens in and out and tool calls; the prompt cache as `cache 1h/52m 96%` (the entry's lifetime, what is left of it or `cold`, the share of the last prompt read from it); each quota window of the model's provider with its reset.

Spend, tokens and tool calls are the chat's and every agent's below it. `$?` is a model with no price; `+?` marks a sum that misses one. A narrow terminal gives up whole parts, least missed first, and never wraps.

## The sub-agent list

One row per agent, columns aligned: state, name, gauge and pulse, share, tokens over window, type, model and effort, running time, spend, tokens, tools, cache, then agents below it (`↳`), errors and compactions, and last what it is doing now. A row says `quiet` after a minute with no event and no transcript entry. An ended agent stays for a minute with its result line. Eight rows show; the rest are counted.

## Opening an agent

With the input box empty, `↓` enters the list, which then also holds the agents that ended long ago. `↑` and `↓` move, `⏎` shows the picked agent's live transcript in place of the chat's, `Esc` or `↑` above the first row goes back to typing. `Esc` in the list never stops the turn. While an agent is on screen, typing goes to it, a `main` row leads the list, and `Esc` returns to the chat.

The extension shows an agent through `ctx.ui.agentView` where omp has it (our patch to omp, not in a release as of 19.9.0). Without it the extension calls omp's own `InteractiveMode.focusAgentSession` and `unfocusSession`. It finds that object by registering an input listener, which passes through `InteractiveMode.interceptInput`, and undoing it at once. On an omp without those methods `⏎` says that `Alt+A`, omp's Agent Hub, opens agents; the rest works on. Checked against omp 19.9.0.

## Where the figures come from

| Fact | Source |
| --- | --- |
| an agent's state, model, effort, context, tools, current step | omp's `task:subagent:progress` and `task:subagent:lifecycle` events |
| tokens, dollars, cache, errors, compactions | the session's own file and the files below its folder, read on from the last position every two seconds; entries older than the session's start were copied in by a fork and are not counted |
| branch and counts | pfm's status-line source daemon, one lookup per checkout for every chat |
| quotas | `omp usage --json --redact`, cached in `~/.cache/professor/` for every chat of the home, two minutes |

An unchanged chat is not repainted. A failed read is logged once in omp's log and leaves the last value drawn.

## /ultimate

The skill's body word for word under omp's frontmatter; omp adds the words typed after the command. The skill's description, which sends novel visual work to the `imaginator` agent, stays out: omp has no such agent.

## Surfaces that stay in sync

- `professor-ui.ts` ↔ this page ↔ `ompUISettings`.
- The pulse's scale and the gauge's width ↔ `pfm/internal/statusline/pulse.go`.
- `ompUltimateSkill` ↔ the path of the `ultimate` skill.
