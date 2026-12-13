---
# professor: SOURCE TEMPLATE — edit here for a framework change (routes through the `pcm` agent); project-scaffold customization belongs in its installed local source; engine mirrors are never hand-edited.
name: pfm:init
description: Makes a project Professor-managed — `/pfm:init [dir]`, default the working directory; asks like "set Professor up here", "install Professor in this repo". /pfm:init → pcm → main chat → pcm. Returns the closing `pfm doctor --project-updates` line. Not for a nested sub-project → /pfm:workbench.
argument-hint: "[dir]"
---

# Init

Arguments: $ARGUMENTS

The main chat runs this and orchestrates; `pcm` writes every project file. `{dir}`: the argument as an absolute path, else the working directory. `{clone}`: as `/pfm` defines it. Set up = `{dir}/.professor/manifest.json` holds an `interview` object. pcm's two modes, `init survey` and `init apply`, follow `{clone}/templates/global/pcm/init.md`, which defines the answers file and every return label. Every `pcm` spawn's prompt carries that manual's resolved absolute path, so a project-local `pcm` without these modes still follows it.

## State

1. Set up, with `{dir}/.professor/baseline.json`: run the project-tier update (`/pfm` § Adopter update flow) instead; never re-run the setup.
2. Set up, without `baseline.json`: the install predates scaffolding; run `pfm update adopt` per `/pfm` § Adopter update flow step 1 instead.
3. Not set up, with `baseline.json`: `pfm init` already ran; go to § Survey.
4. Neither file: run `pfm init {dir}`; a non-zero exit is relayed verbatim and ends the command.

## Survey

Spawn `pcm` with `init survey {dir}`. It reads the manual, `docs/SETUP.md` and `docs/PLACEHOLDERS.md`, surveys `{dir}` read-only and returns `SURVEY {answers}`: the Phase 1 interview pre-filled with what it inferred, plus the Phase 2 write plan. A `REFUSED` return is relayed with its route; `NOT SAVED` ends the command.

## Interview

Sub-agents cannot reach the user, so the main chat conducts SETUP.md § Phase 1 from `{answers}`:

1. One AskUserQuestion per question of `## Interview`, the `Inferred:` value as the first option with its `Evidence:` in the question text; question 2 (persona) always lands on one choice.
2. Write each answer into that question's `Answer:` line.
3. Any answer differing from its `Inferred:` value: spawn a fresh `pcm` with `init survey {dir} {answers}` to redraw `## Write plan`.
4. Show the write plan and wait for the user's "go"; an edit returns to step 2.

## Apply

After "go", spawn a fresh `pcm` with `init apply {dir} {answers}`: Phase 2, `pfm init {dir} --render`, the Phase 3 smoke test, done only at `pfm doctor --project-updates --root {dir}` `clean`.

- `QUESTION …`: ask the user, write the answer into `{answers}`, spawn a fresh `pcm` with `init apply {dir} {answers}`; it resumes.
- `FAILED …` or `NOT CLEAN …`: relay it; a fix the user approves goes to a fresh `pcm` spawn.
- `APPLIED …`: run `pfm doctor --project-updates --root {dir}` yourself; the setup is done only when it exits 0 and ends `clean`.

Never message a finished `pcm`; every follow-up is a fresh spawn carrying `{answers}`. Setup commits nothing: hand `gitter` nothing unless the user asks.

Report: the files pcm wrote, the doctor's closing line, and that the user reviews and commits.
