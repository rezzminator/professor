# Standing text

Where a plugin puts text that must stay in every chat's context, and why. The rules are `plugins/CLAUDE.md` § Standing text; this page holds their reasons.

## The home

The home is the opening of the description of one of the plugin's own working tools, registered at session start with `isDeferred: false`. The tool list is sent ahead of the system prompt, so its bytes are read from the prompt cache by every later chat while the cache is warm.

Measured on Claude Code 2.1.354 (2026-12-24): plugin tools are sorted by full name (`mcp__{plugin}__{tool}`) whatever the plugin load order, in the main chat and in general-purpose sub-agents, so plugins need no agreement on order.

## Rejected homes

Same probe:

| Home | Why not |
| --- | --- |
| `prompt.compose` section | follows plugin load order, reaches no sub-agent, left out under `--system-prompt-file` |
| `prompt.context` | follows load order |
| `SessionStart` hook text | came in a different order between runs of the same setup; sits in messages, which each new chat writes to the cache again |
| rule linked into `~/.claude/rules` | also message text; needs a link and cleanup on the host |
| the Agent tool's own description (`tool.describe`) | gets no agent id, so every loop holding Agent would read it |

## Size and audience

- Claude Code cuts a tool description over 4,096 characters and marks it `[truncated]`. `CLAUDE_CODE_MAX_MCP_DESCRIPTION_LENGTH` lifts the cut, which a plugin cannot rely on.
- `tool.offer` carries the agent id and type, so a plugin hides its tool from the loops the text is not for. Law for one agent goes into that agent's definition.
- A fixed order solves no contradiction between two plugins, which is why each subject has one owning plugin.

## Users and guard

- handoff-compaction: tool `handoff_compaction`, its base prompt.
- flights: tool `open-flights`, the persona, then the build-and-land rule.
- Guard: `scripts/check-plugin-prompts.py`, run by `make plugin-check` and the CI `scan` job. It runs the real Claude Code with every plugin in both load orders against a local stand-in API and compares the prompts. It judges the main chat and a general-purpose sub-agent only, and a program that ignores the proxy variables could reach the network unseen.
