---
name: law:prompt
description: How to write a prompt file — load before writing or changing a `CLAUDE.md`, rule, command, skill, agent file, `description:`, MCP tool text or reference doc. Holds the size limits and loading facts a model cannot guess. A rule designed with its own check → /design:codebase.
---

# Writing a prompt

A prompt is any text an agent works from: a `CLAUDE.md`, rule, command, skill, agent file, `description:` or tool text. Whoever makes the change writes it.

1. Read the whole file first, and whatever else the same agent receives on the subject. A line that already covers the point is changed or removed; never add a second one beside it.
2. Say what to do and when, in ordinary full sentences. Say where the rule stops.
3. Give the reason in a few words when it helps the agent judge a case the rule does not name; leave out the story behind it.
4. Leave out what a good model does anyway.
5. One name per thing, all the way through.
6. Keep shouting for what cannot be undone.

## What you cannot guess

- **Description:** `description:` rides in every session and is all the model sees when it decides to load the thing. At most 280 characters, 400 when it has many entry points. Name every mode and alias it answers to, each as the user types it: an unnamed one is never reached. What only the user starts gets `disable-model-invocation: true`.
- **MCP tool:** it has no body, so its description is the whole manual, in at most 500 characters, counted before you finish: what it does, one example call with the real field names, every value a field takes, and how a failure looks different from an empty result.
- **Rule file:** the order itself in one to three sentences, with no heading and no introduction; only a file holding several separate orders gets headings; a command that gives its own shape for a rule keeps it. Without `paths:` it reaches every agent on every turn. `paths:` is a YAML list, each glob in double quotes, relative to the project root, never `~/`. It loads when a matching file is read or edited with the file tools; most shell writes miss it, so the `CLAUDE.md` also gets a line `Before writing {files}: read {rule}`. `visible-to:` with `include:` or `exclude:` limits a rule to named agents (`main` is the main chat).
- **Agent file:** an agent sees its own file, the `CLAUDE.md`, the rules and its brief, nothing of the chat. Its file says what the brief must hold, what it returns (first line fixed, so the caller can match it), and how a failure, a part not read and nothing found each look. `name:` is the file's name; `model:` and `effort:` are set; `tools:` lists exactly what it calls, since a wrong name fails silently. A new agent exists from the next session on.
- **`CLAUDE.md`:** every agent reads it before its first step. At most 200 lines and 16,000 bytes, holding only what the code cannot show: the project's words with their paths, the commands that build and test, the rules. It opens with the line that the code wins where the two disagree: without it agents follow a stale file. Before renaming a heading, grep for who cites it. `AGENTS.md`, `.codex/` and `.opencode/` are generated from it and from `.claude/`; never edit them by hand.
- **Doc under `docs/`:** what is true now and the code cannot show: why it is so, how the parts meet, what breaks. No history, no dates, no `file:line`, no retelling of what reading the code tells. Names are spelled as in the code. At most 500 lines a file; each folder has an `_index.md` that lists its files.
- After writing: `rumdl fmt {file}` from the repo root. A line that code reads (a marker, a fence) has a blank line above and below, or formatting joins it to its neighbour.
