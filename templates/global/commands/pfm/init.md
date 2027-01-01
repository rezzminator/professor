---
# professor: SOURCE TEMPLATE — edit here for a framework change; project-scaffold customization belongs in its installed local source; engine mirrors are never hand-edited.
name: pfm:init
description: Makes a project Professor-managed — `/pfm:init [dir]`, default the working directory; asks like "set Professor up here", "install Professor in this repo". Returns the closing `pfm doctor --project-updates` line. Not for a nested sub-project → /pfm:workbench.
argument-hint: "[dir]"
---

# Init

Arguments: $ARGUMENTS

You run the whole setup in this chat. `{dir}`: the argument as an absolute path, else the working directory. `{clone}`: as `/pfm` defines it, read-only. Every `pfm` and `engine-sync` command runs from `{dir}`. The procedure is `{clone}/docs/SETUP.md` (§ Install interview through § Phase 3) with `{clone}/docs/PLACEHOLDERS.md`; this file says only where it starts and where it stops.

## Where to start

`{dir}/.professor/manifest.json` with an `interview` object means the project is set up.

1. Set up, with `{dir}/.professor/baseline.json`: run the project-tier update (`/pfm` § Adopter update flow) instead; never re-run the setup.
2. Set up, without `baseline.json`: run `pfm update adopt` per `/pfm` § Adopter update flow step 1 instead.
3. Not set up, with `baseline.json`: go to § Setup.
4. Neither file: run `pfm init {dir}`, then § Setup; a non-zero exit is relayed verbatim and ends the command.

## Setup

1. Survey `{dir}` without writing: its tree, dependency manifests, test, lint, build and dev-server commands, ports, an existing `.codex/`.
2. Interview the user with SETUP.md § Phase 1, one AskUserQuestion per question, what you inferred as the first option with the file it rests on. The persona question always gets one choice. The questions on compliance and sacred ground are inferred only from what the project itself states, never from its domain.
3. Show every file you will create, render, adapt or drop, and wait for the user's "go".
4. Apply SETUP.md § Install interview steps 2–6, § Phase 2 and § Phase 3. A `CONFLICT` file or a value the interview left open is a question to the user, never a guess. An interrupted setup resumes from the files on disk.
5. Run `pfm doctor --project-updates --root {dir}`; the setup is done only when it exits 0 and ends `clean`.

Setup commits nothing. Report the files written, each test command with its result, the doctor's closing line, and that the user reviews and commits.
