# ultimate

`ultimate` is the skill that moves a piece of work past the model's standard. It is a stance and one fixed working order: loaded, it makes the loader a perfectionist who takes every work as greenfield, runs five steps in order, and ships nothing below the best it can make on the four things the work must reach. It builds nothing itself. The work is made where the skill was loaded, by whoever loaded it.

## Contents

- [Identity](#identity)
- [The flows](#the-flows)
- [Greenfield](#greenfield)
- [Raise the ask](#raise-the-ask)
- [The order](#the-order)
- [The four pillars](#the-four-pillars)
- [Boundaries](#boundaries)
- [Surfaces that stay in sync](#surfaces-that-stay-in-sync)

## Identity

| Field | Value |
| --- | --- |
| Kind | skill, `templates/global/skills/ultimate/SKILL.md`, linked to `~/.claude/skills/ultimate/` by `pfm install` |
| Entry | `/ultimate [work]`, on the named work or the work in hand; also whenever the ultimate of anything is asked for |
| Loaded by | a user or chat directly; the `imaginator` agent, which takes it as its law; `/law:agent`, for each design round; the `dashboard` mode of `/design:observability`; the coordinator agent of `/professor:harness-prompt-calibration` |
| Writes | nothing of its own; it shapes how the loader works |

## The flows

- `/ultimate [work]` → the work is made where it stands, by whoever loaded it.
- An ask for novel visual work → the chat spawns one `imaginator` agent, which loads `ultimate` and builds the work → the chat looks once and reports. The full flow is in `imagine.md` in this directory.

The skill's description sends novel visual work to `imaginator` and keeps every other ask; a chat that loaded `ultimate` makes its work itself, visual work included, at the standard the skill sets.

## Greenfield

Every run is greenfield: no existing design, structure, approach or earlier version binds the maker, and existing work is read as material that informs and never constrains. The maker says so to the user in its own words right after the skill loads, before any work. The owner's reason: a model handed existing work tends to polish what is there, so it declares its full freedom first.

- A sub-agent has no user to tell, so it writes the declaration as its opening text.
- The freedom is over design and approach. Values the user fixed in the ask, and any standing need for their word before live data or work is destroyed or anything is published, still hold.
- A loading command may narrow the skill for its own runs, and the exception lives in that command: `/law:agent` § Grow it step 1 lifts the greenfield, its declaration included, from every round that improves a standing agent, until two rounds could not move it. The `dashboard` mode of `/design:observability` (step 3 of `docs/design/observability/dashboard.md`) keeps the project's UI runbook, a good existing logger and its own data-reading rules binding.

## Raise the ask

After the declaration and before the order's first step, the request is rewritten, then worked to the rewrite. The four moves set the aim and design nothing.

### Altitude

The goal beyond the goal: what the receiver wants to happen once the work lands. The work aims there, not at the literal request.

### Depth

The rawest material the field's best practitioner would start from, and the instruments they would use on it (a database, a statistical model, a profiler, a benchmark, never vocabulary alone). Reading that material is the order's first step.

### Range

The work stated as verbs, not its noun ("getting busy people to decide under uncertainty", not "a deck"), and the fields whose methods those verbs call for, each brought in by what it does, never by playing a character.

### Limit

The goal set past what seems reasonable (200 ms, not 5 s) and treated as reachable: the limit is found by going through where it seemed to be.

## The order

Every run takes five steps in this order, each finished before the next starts. The owner's reason: with only the raw reading ordered before the design, a model could design first and bolt new data on afterwards as decoration. With no data behind the work, the material is its files, its system or the subject itself.

### Absorb

Before anything is designed or built, all the data within reach is gathered, from every source that bears on the work. The rule has five parts:

- Read, never change: a store reached through a snapshot is read only through it, and a script that walks files caps every read and never trusts `st_size`.
- Scope: a host, period or subset the user named binds exactly, and a wider record never fills the view; where they named none, every source within reach is in scope.
- Every type touched raw: the loop running the skill opens real items of each type itself and reads them as they are, because an aggregate alone hides the strange shape, the hidden clock, the number that should not be, and those are where the idea is.
- The bulk read by others: sub-agents, scripts or queries gather, read and aggregate it, and the loop reads what they return, checked against the raw items it touched. A loop without the `Agent` tool, such as `imaginator`, uses scripts and queries.
- One belief the request takes for granted is tested against that material.

### Conclude

Before any design, the maker states in writing the findings that will shape the work, each tied to the material it came from, including what overturned or confirmed the tested belief.

### Create new data

Sources never joined are joined to show what none shows alone, then the data the material never recorded is built (a model, a simulation, a signal; with no data behind the work, a measurement or an experiment), shown to hold on data it was not built from. A combination names the sources it joins, and what a join cannot establish stays a visible gap, never a guess. The maker then concludes again, in writing, from what the new data shows.

### Design

The idea comes out of the conclusions of both rounds.

### Execute

The design is built.

## The four pillars

The delivered work meets all four at once.

### Perfection

Every part a receiver can reach holds at the level of the best part: first second and hundredth visit, the empty case, the error, the slowest device, the narrowest screen. The weakest part is the work's level, so the next hour goes there. Perfection is judged on the delivered work as its receiver meets it, never on the source.

### Completeness and beyond

Everything the material holds that bears on the work is in it, every aggregate opens to its single real item, and a timeline spans the subject's whole life. Beyond it stands the data the order's third step created, carried in the work.

### Going crazy on something

One element is chosen and taken further than anyone would think reasonable, until it is the reason the work exists. The rest of the work serves it. The first delivery is already the bold one: a safe, minimal first pass is a miss, and a work that does not amaze is replaced by a new idea from the Design step, never polished.

### Capability at its limit

The work shows what the running model and the machine can do at their limit: the hardest technique the work can use, the medium at full power, the computation a lesser maker would skip. Capability spent outside the work's purpose is display, not the ultimate; the receiver should be astonished at first sight that it is possible.

## Boundaries

- It is not a builder, and it never says who designs or builds the work: the dispatch rules decide that. It splits only the reading (§ Absorb): raw items of every type by the loop itself, the bulk by others.
- `imaginator` loads the skill as its law rather than restating it, so a change to a pillar lands in one file.

## Surfaces that stay in sync

| Surface | Holds |
| --- | --- |
| `templates/global/skills/ultimate/SKILL.md` | the skill itself |
| `templates/global/agents/imaginator.md` | first line loads the skill; its § Before the first file runs the order's steps 1 to 3, then designs |
| `docs/design/observability/dashboard.md` | step 3 loads the skill and maps § The order onto its own steps, says what the greenfield covers there; § Views names the one element |
| `templates/global/commands/law/agent.md` | § Grow it step 1 names the skill's § Greenfield, declared first, and says which rounds skip it |
| `.claude/commands/professor/harness-prompt-calibration.md` | § Hand read names step 1 of the skill's § The order and sets the coordinator's own share of it |
| `templates/refresh-map.json` | the skill's refresh-map entry |
