# SETUP — Installing Professor

Run inside your target project after `pfm init`. The command scaffolds project templates once, with tokens intact and per-file baseline pins. Claude reads this file, conducts the install interview, records your answers in `.professor/manifest.json`, renders them into those local files once through `pfm init --render`, and adapts in place what the render leaves. Result: a `.claude/` that reads like it was written for your project, because it was.

---

## Contents

- [Prerequisites](#prerequisites)
- [How to install](#how-to-install)
- [Install interview](#install-interview)
- [Phase 1 — The interview](#phase-1--the-interview)
- [Phase 2 — Customization](#phase-2--customization)
- [Phase 3 — Smoke test](#phase-3--smoke-test)
- [Common gotchas](#common-gotchas)
- [After install](#after-install)
- [Staying current](#staying-current)

---

## Prerequisites

- Git repository (at least one commit on `main` or `master`)
- Claude Code CLI installed and configured
- `pfm` installed with a permanent tagged blueprint clone recorded by `pfm install --yes`
- 10 minutes for the interview

---

## How to install

**The fastest path:** scaffold once, then let Claude conduct the interview.

```bash
# Inside YOUR project
cd /path/to/your-project
pfm init .
claude
# Then type /pfm:init: it conducts the Install interview below.
```

`pfm init` prints the exact permanent blueprint `docs/SETUP.md` path to follow. Keep that clone: updates and template diffs read it.

Claude runs Phase 1 (questions), Phase 2 (local adaptation), then Phase 3 (smoke test). You answer about 10 questions. Claude does the rest.

**The manual path:** run `pfm init`, read `PLACEHOLDERS.md`, write the install-time values into the `tokens` object of `.professor/manifest.json` and render them once with `pfm init --render`, then adapt what its `LEFT` lines name and pin any additional template mappings by hand. Slower but doable.

---

## Install interview

This section is the runnable handoff from `pfm init`; `/pfm:init` runs it. Work only in the target project. The blueprint clone is read-only input.

1. Read this file and `docs/PLACEHOLDERS.md` from the blueprint path printed by `pfm init`. Conduct every applicable Phase 1 question below and show the complete local write plan. Wait for the user to type **"go"**.

2. Write `.professor/manifest.json` with the confirmed answers in its `interview` object, including `blueprint_clone_path`, roster, tool commands, ports, compliance answers, and engine choices — `pfm init` writes only `.professor/baseline.json`, so the interview creates `manifest.json` in the format Phase 2 step 10 shows; on a re-run, preserve every field outside `interview` and `tokens`. `manifest.json` is the user-owned install record; `.professor/baseline.json` remains pfm-owned provenance. Beside `interview`, write a `tokens` object: one key per registered install-time token of `docs/PLACEHOLDERS.md` that has one project-wide value, named without braces (`"PROJECT_NAME"`), its value a JSON string (multi-line allowed). A per-roster-entry token — `{PROJECT}`, `{PROJECT_ROLE}`, `{PROJECT_PKG_MGR}` and the other roster-entry tokens — goes into `tokens` only in a single-project install; in a multi-project install it has one value per entry and stays for step 3. Lowercase `{project}` and every token under `docs/PLACEHOLDERS.md` § Runtime metavariables stay literal and never go into `tokens`. Then run `pfm init --render`. It validates every key before writing anything (`INVALID <key>: <reason>` exits `1` with nothing written: correct the manifest and run it again), renders each pinned file still exactly as `pfm init` scaffolded it (`RENDERED <local> (<n> substitutions)`, otherwise `SKIP <local>: <reason>`), and names every file still carrying an install-time token as `LEFT <local>: {TOKEN} ...`. These files are now the project's source of truth; do not regenerate them from templates or rewrite `.professor/baseline.json`. Files skipped by `pfm init` as `CONFLICT` stay unpinned and unchanged unless the user explicitly includes them in the plan. A file `pfm init` prints as `SKIPPED <cause>` (an entry it could not inspect, read, write or hash) stays unpinned and reads `NEW` in the report; every other file deploys and pins, and `pfm init` exits `1` naming the count.

3. Fill by hand only what the render cannot: the tokens the `LEFT` lines name, the roster expansion ([Phase 2](#phase-2--customization) § Materialization: pattern blocks, `PROJECTS=(…)` arrays, per-entry tokens), and the install's KEEP/INSTALL decisions. Materialize the roster-only source that `pfm init` deliberately skips: `templates/project/rules/per-project/testing.md` → `.claude/rules/{project}-testing.md`, one per roster entry with a testing fact its commands do not say ([Phase 2](#phase-2--customization) step 5).

   Re-running `pfm init --render` lists what is still `LEFT`; it renders nothing already changed.

4. Write the root `CLAUDE.md` with `/law:claude-md write CLAUDE.md`, the next step `pfm init` prints, from the interview answers; in a roster of 2+, write each child with `/law:claude-md write {project}/CLAUDE.md`. No template backs an orientation file, so none is pinned.

5. Verify that no required token remains, every generated agent reference resolves, and scripts preserve executable mode. If Codex is enabled, run `engine-sync codex build` and `engine-sync codex check` from the target project after the local Claude files are final.

6. **Close by pinning every file deployed by the interview.** For each local created from a roster-only template, run:

   ```bash
   pfm update pin --template project/rules/per-project/testing.md <local>
   ```

   Use the matching template path for any other interview-deployed template. Many local files may pin the same template. Do not re-pin files scaffolded by `pfm init`; their template-byte pins already exist and local token filling does not invalidate them.

---

## Phase 1 — The interview

Claude (in your target project) asks these questions, in this order. Answer them however you want — short, long, with examples. Claude will turn them into template parameters.

### 1. Project identity

> What does your project do, in one sentence?

This becomes `{PROJECT_NAME}`. Example: "Acme is a developer-tooling platform that watches CI runs and assists the engineer."

### 2. Character name & voice (MANDATORY — cannot be skipped)

> Default character is **Professor** — grandfatherly polymath with 15+ PhDs, one in whatever area the work touches. Warm, precise, gently devastating. Cross-disciplinary lens. Takes life easy but not too easy. Pick: keep Professor, rename (voice stays), or supply a custom voice (3–6 tone keywords + a one-line vibe). You MUST land on one — the persona section is load-bearing infrastructure, not optional flavor.

Most adopters keep Professor as-is. The voice transplants well across domains. If you want a different name (e.g., "Beatrix" for a finance project, "Gandalf" for an open-source library), name it. The voice can stay.

The Professor (`professor.md`) ships as ONE version: the **session style** loaded on every main-loop turn.

Sacred ground (the topics where humor drops) is collected in question 8; the Professor persona itself stays generic.

### 3. Project roster

A workbench is not a roster project: it lives inside one and is made with `/pfm:workbench`.

> How many projects does this repo hold, and what is each one? **One project is valid and first-class** — a single-project repo is a roster of one, not a stripped-down path. For each project, give: directory, role (what it does), tech stack, package manager, test runner, build tool, and dev server port(s).

This becomes the **roster** — the ordered list of 1..N projects that drives the whole install. Templates carry generic per-project PATTERN blocks; Phase 2 expands each block once per roster entry (see "Materialization" below), so a 1-project and a 7-project repo get correctly-sized files from the same source. **The blueprint assumes no fixed project count** — whatever you list here is the truth.

For each roster entry, Claude needs:

- Directory name (you choose; for a roster of one this is the repo root itself)
- Role label (your own words — one line saying what it is; the blueprint has no role names of its own)
- Tech: language, framework, package manager, test runner, build tool, dev server port(s)
- Ownership facts, each answered by naming at most one entry: which owns the shared infra/orchestration (`Makefile`, containers, DB, queue); which owns the migrations dir; which holds the LLM-calling code, if any; which serves the public site, if any

**Single-project repo (roster of one):** the worktree is the repo root (no per-project subdir), there are no cross-project/integration steps, routing is trivially that one project, and the multi-project framing collapses to "the project." Skip child `CLAUDE.md` files (nothing to consolidate). Any project agent lives flat at `.claude/agents/`; a flight's executors and lander are machine-global and picked by the index row's `rating`, with no per-project fan-out.

**Multi-project repo (roster of 2+):** the main-loop session designs cross-project contracts directly (no dedicated consolidation agent). For each entry, create `{project}/CLAUDE.md` and `{project}/.claude/agents/`.

Example rosters (two possible shapes — yours may have one entry or seven; the names are yours):

- Roster of one: `.` — the whole repo: Go, `go test`, port 8080; owns its own infra (`Makefile` + compose)
- Roster of three: `a` — the HTTP service: TypeScript, pnpm, vitest, port 3000 · `b` — the queue consumer: Python, uv, pytest, no port · `c` — owns the shared infra: `Makefile` + Docker Compose for PostgreSQL + Redis, no port

**Specialist agents:** the flights agents build and gate every project; add a specialist when a narrow concern justifies it:

| When to add one | What it owns |
| ---------------------------------------- | --------------------------------------------------- |
| Visual/interaction layer is non-trivial | Colors, typography, spacing, layout (`ui-ux`) |
| Schema/migration changes are risky | Data layer, migrations, seeding (`db-admin`) |
| Deployment configs are real code | Infra configs, environment promotion (`devops`) |
| Prompt engineering is its own discipline | Prompts, evals, knowledge ingestion (`ai-engineer`) |

A specialist is an executor like any other: the orchestration brief names the agent type that runs each task file.

### 4. Tech stack details

For each subproject, Claude pins these into the agents and scripts:

- Test command (`pnpm test`, `pytest`, `cargo test`, etc.)
- Lint command
- Typecheck command (if applicable)
- Build command
- Dev server start command
- Dependency install command (`pnpm install`, `uv sync`, `cargo build`, etc.)

These go into `worktree.conf` and each project's `CLAUDE.md` § Runtime.

### 5. (retired)

Question 5 (Professor's disciplines) is retired — the persona's qualification is fixed prose ("15+ PhDs, one in whatever area the work touches"), nothing to collect. The number is kept so `--re-interview N` stays stable for questions 6+.

### 6. (retired)

Question 6 (Council panel) is retired because no Council command ships. Omit `council_panel` from the manifest. The number is kept so later question references stay stable.

### 7. Compliance frame

> Do you have regulatory exposure? GDPR, HIPAA, FDA, SOC2, ISO 27001, MiFID, export controls, supply-chain rules, financial reporting? Which jurisdiction and legal-entity type do you operate under?

If yes, fill in `{REGULATION}` (the framework name(s)), `{JURISDICTION}` (country + regions) and `{LEGAL_ENTITY_TYPE}` (BV, LLC, GmbH, Ltd, etc.); the `/audit:*` commands and the `legal` skill shelf read them. If no, skip.

### 7b. Codex dual-runtime (OPTIONAL)

> Do you also use OpenAI Codex? (Everything works without it — this adds a second runtime for cheaper implementation.)

If yes: the interview creates `.codex/` as a pointer layer over the project's local Claude sources, then runs `engine-sync codex build` and `engine-sync codex check`; engine-sync is the compiler of the Codex and OpenCode mirrors. `AGENTS.md`, command and skill pointers, and `.codex/agents/*.toml` are generated; `config.toml` and `rules/*.rules` keep their hand-written portions. Opt-in `"orientation": "native"` in `.claude/engine-sync.json` generates no `AGENTS.md`: Codex reads `CLAUDE.md` through a generated `project_doc_fallback_filenames` fence in `config.toml`, OpenCode reads it natively, and neither gets `.claude/rules/` or `codex.rootAdapter`. Claude and Codex read the same Professor contract; the pointer layer translates mechanics, not identity. Either runtime can orchestrate when invoked with the matching command surface. `pfm install` writes Professor's engine-sync policy, `templates/global/engine-sync.json`, plus the host's `targets` roster, to `~/.claude/engine-sync.json` (mode 0600; a file there without `machine.managedBy: "professor"` is the operator's and stays unchanged); a project's own overrides go in `.claude/engine-sync.json`.

If no: skip — the entire Codex layer is omitted. No pipeline operation requires it.

### 8. Sacred ground

> What does "do no harm" mean in your domain? Privacy, safety, correctness, financial integrity, narrative coherence, scientific reproducibility, security?

This becomes `{SACRED_GROUND}`, read by `/audit:security` and the docs hub's `standards.md`.

Be specific. "Privacy" is too vague. "Patient session content and identifying details" is concrete. "Financial transaction integrity at the millisecond level" is concrete. "Scientific data reproducibility for FDA submissions" is concrete.

### 9. Port allocation

> What port ranges are free on your dev machine?

Claude pins them into `alloc-ports.sh` as `{PORT_DEFAULTS}` — one range per roster entry that serves a port (something like 3000-3099 for the first, 8080-8179 for the next), plus 5432-5531 for postgres, etc. — adjust to whatever's free.

### 10. Confirmation

Claude shows you a summary of all answers + a list of files that will be written. You confirm or edit. Then Phase 2 begins.

---

## Phase 2 — Customization

> **Materialization — how the roster expands.** Several templates carry per-project **PATTERN blocks**, written once with generic `{project}` tokens: the per-project testing rules `.claude/rules/{project}-testing.md` (plus any specialist agents), the `install`, `env` and `env-port` lines of `worktree.conf`, and the `PROJECTS=(…)` array in `alloc-ports.sh`. For each roster entry, Claude **expands every pattern block once**, substituting that entry's directory, role, stack, package manager, test runner, and port — then writes those lines and fills the array so both cover the real roster. A roster of one expands each block once; a roster of seven expands it seven times. **Never carry a pattern block for a project the roster does not list** — no installed file may reference a testing rule or an agent for a project that does not exist, and no `{project}` placeholder may remain unexpanded. **Single-project install:** the worktree is the repo root, each directory a `worktree.conf` line names is `.`, the `PROJECTS=()` array holds the single entry, and cross-project consolidation steps are omitted.

Claude takes your answers and:

1. **Writes root `CLAUDE.md`** with `/law:claude-md write CLAUDE.md` ([Install interview](#install-interview) step 4): one `# Vocabulary` entry per roster entry, plus one per other tracked top-level directory; a single-project install collapses the multi-project framing to "the project."
2. **Writes per-project `CLAUDE.md` files** (roster of 2+) with `/law:claude-md write {project}/CLAUDE.md`, one per entry, carrying that entry's tech stack and conventions. A roster of one has no child CLAUDE.md.
3. **Writes Tier A command files** — `/audit:*` (`/flights:doctor` and `/flights:spec` arrive with the `flights` plugin, `/pfm`, `/law:*`, `/design:*` and `/improve:iterative` by `pfm install`). Voice intact, domain content filled.
4. **Writes root agents** — `gitter` always (`pcm`, `documenter`, `flights:foreman`, `flights:foreman-sonnet`, the standalone user-requested `flights:speccer` outside the build/land lifecycle, `flights:lander`, which reads the change through the plugin's `review` tool, `flights:tracer` with its child `flights:sub-tracer`, `flights:reviewer`, and `harvester:rr`; the `flights:*` and `harvester:*` agents ship with the plugins of those names that `pfm install` installs, the rest are machine-global agents linked into `~/.claude/agents/`; none is copied into the project). Cross-project consolidation for a roster of 2+ runs in the main-loop session, not a dedicated agent.
5. **Writes the per-project testing rules** — for each roster entry with a testing fact beyond its commands (what isolates runs, a gate, a trap, what is never touched), instantiates `.claude/rules/{project}-testing.md` from `templates/project/rules/per-project/testing.md`; every agent that opens one of the entry's tests receives it, so no per-project `developer` or `qa` agent ships. `{project}` is the entry's name, in a roster of one the repository's. `paths:` holds one quoted glob per item, over the entry's test files and its test runner script or config, each matching a tracked file (`git ls-files -- ':(glob)<glob>'`). A bullet with nothing to say, or one the entry's `CLAUDE.md` already holds, its run commands included, is deleted; the last bullet repeats per trap; the file stays within 2.5 KB and passes `/law:rules check`, its pointer line (`Before writing or running a test: read .claude/rules/{project}-testing.md`) in the entry's `CLAUDE.md`. An entry with nothing beyond its commands gets no rule: they stand in its `CLAUDE.md` § Runtime. When no entry has one, `pfm update ignore project/rules/per-project/testing.md`. Specialists from Q3 are written under `{project}/.claude/agents/` only when the project wants them; no shipped command spawns one by name.
6. **Writes scripts and the worktree settings** — `alloc-ports.sh` and `worktree.conf`. The worktree script itself is machine-global: `pfm install` links `templates/global/scripts/worktree.sh` to `~/.claude/scripts/worktree.sh`, and a project never holds a copy. `worktree.conf` is data the script reads: `key = value` lines whose keys the script's header lists, an unknown one refused by name. Writes the project's branches, one `install` line per install command, one `env` line per env file, `env-port` for each key naming a test port, `teardown` for the project that owns the test stack, `push = off` where commits must stay on the host (by default each is pushed at once, but on `main` or `master`), and, where the project proves its commits, a `check` script of its own. Git must track the file and every script it names, or the script refuses. Fills the `PROJECTS=(…)` array of `alloc-ports.sh` from the roster, port ranges pinned. 6a. **Installs skills.** The blueprint bundles the attributed `legal` reference shelf under `templates/project/skills/legal/`; the project registry `templates/project/skills/sources.json` ships empty (`"source_fetched": {}`): the registry skills are host-global, fetched by `pfm install` as below, so no project clones them. An entry an adopter adds there is **source-fetched** from its canonical public repo into `.claude/skills/{name}/`: the installer clones it, parameterizes where needed, and removes the clone's `.git/` directory so the installed skill is plain files. The reasoning protocols that once shipped as bundled skills — `/law:prompt`, `/law:doc`, `/audit:code-hygiene`, `/audit:security` — are **commands**. Project-specific commands live under `templates/project/commands/`; shared commands live under `templates/global/commands/`, machine-global skill directories under `templates/global/skills/`, and machine-global rules under `templates/global/rules/` — all linked by host installation. The host-global registry `templates/global/skills/sources.json` is owned by `pfm install`: it shallow-clones each registered repo (its `{GH_USER}` resolved to the owner in the source clone's `.professor/manifest.json` `installed_from.repo`, else the owner of the release URL themes download from) into `~/.local/share/pfm/install/skills/{name}/`, re-clones the default-branch head into a staging directory and swaps it in whenever `git ls-remote` reports a commit other than the one its record beside the store (`skills/.{name}.commit`) names, or the store lacks a usable root `SKILL.md` (never running git inside a store), and links the store into every Claude account's `skills/` and `~/.agents/skills/` — into `~/.agents/skills/` alone while an enabled Claude plugin carries the skill's name, removing its earlier Claude links, since the plugin replaces it there. The table records each subject's source path and its parameterization.

| Skill / command | Source | Parameterization |
| --------------------- | --------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------- |
| `legal` | Bundled `templates/project/skills/legal/` | None |
| `god-speed` | host-global source-fetched (`templates/global/skills/sources.json`), fetched and linked by `pfm install` <https://github.com/rezzminator/god-speed> | None |
| `/flights:doctor` | Command `plugins/flights/plugins/flights/commands/doctor.md` — shipped by the `flights` plugin, installed by `pfm install` | None (pipeline-coupled) |
| `/flights:spec` | Command `plugins/flights/plugins/flights/commands/spec.md` — shipped by the `flights` plugin, installed by `pfm install` | None (pipeline-coupled) |
| `/law:prompt` | Command `templates/global/commands/law/prompt.md` | Replace `{DOMAIN_ADJ}`, `{SENSITIVE_DATA}` |
| `/law:doc` | Command `templates/global/commands/law/doc.md` | Replace `{DATABASE}`, `{ORM}`, `{API_PROTOCOL}` in examples |
| `/law:description` | Command `templates/global/commands/law/description.md` | None |
| `/law:claude-md` | Command `templates/global/commands/law/claude-md.md` | None |
| `/law:rules` | Command `templates/global/commands/law/rules.md` — host-global, linked by `pfm install` | None |
| `/law:agent` | Command `templates/global/commands/law/agent.md` — host-global, linked by `pfm install` | None |
| `/improve:iterative` | Command `templates/global/commands/improve/iterative.md` — host-global, linked by `pfm install` | None |
| `/law:markdown` | Command `templates/global/commands/law/markdown.md`, config `templates/project/rumdl-policy.toml` → adopter `.rumdl.toml` | None |
| `/design:codebase`, `/design:test-suite`, `/design:ui-runbook`, `/design:observability` | Commands `templates/global/commands/design/{codebase,test-suite,ui-runbook,observability}.md` — host-global, linked by `pfm install` | None |
| `/audit:code-hygiene` | Command `templates/project/commands/audit/code-hygiene.md` | Hydrated by RR (Phase 2.5) |
| `/audit:security` | Command `templates/project/commands/audit/security.md` | Hydrated by RR (Phase 2.5) |

6b. **Installs statusline** — obtains the `pfm` binary and runs `pfm install --yes`; the status line rides interactive Claude chat launches; query launches omit it. Hooks and MCP settings ride managed non-query Claude launches; query launches omit them. The native renderer shows model, fleet counts, context, git, cache state, cost, spend and rate limits; detached refreshers keep network work off the render path. The installer strips pfm-owned legacy account-file entries.

6b-i. **Installs global settings** — `pfm install` manages `cleanupPeriodDays` (the machine-scope value, default 36500) and `"prependPlugins": []` in pfm's drop-in in the Claude managed-settings directory, using sudo when required. The empty `prependPlugins` keeps Claude Code 2.1.299+ from seating its built-in security plugin ahead of the person's plugins, which would skip their hooks; install adds it only when absent, never rewrites an existing value, and leaves it out when another managed source already sets it. It preserves other keys and writes no cleanup key into account `settings.json`; doctor inspects the managed file for missing, wrong, missing-`prependPlugins`, non-list-`prependPlugins` and unreadable states.

6c. **Configures markdown auto-formatter** — `format-md.sh` hooks into Claude Code's `PostToolUse` event for `Edit` and `Write` tools. When Claude edits a Professor-owned `.md` file (CLAUDE.md, `.claude/`, `docs/commands/`, the docs hub (`docs/_index.md`, `docs/standards.md`) and its `architecture/`, `api/`, `map/` and `features/` clusters, `docs/epics/`, `docs/dev/`, `docs/business/`, or child project CLAUDE.md files), `rumdl` formats it under the repo-root `.rumdl.toml` policy (`/law:markdown`). Non-Professor files, generated mirrors and any repository other than the session's project that has no `.rumdl.toml` of its own (a plugin submodule) are ignored; the session's own project without one gets a stderr hint instead. Add to `.claude/settings.json`:

    ```json
    {
      "hooks": {
        "PostToolUse": [
          {
            "matcher": "Edit|Write",
            "hooks": [
              {
                "type": "command",
                "command": "/absolute/path/to/your-project/.claude/scripts/format-md.sh"
              }
            ]
          }
        ]
      }
    }
    ```

    Requires `jq` and `rumdl` (provisioned by `pfm install`). A missing tool prints one stderr line naming it and leaves the file unformatted — never a silent skip.

    `pfm install` also writes rumdl's user config (`$XDG_CONFIG_HOME/rumdl/rumdl.toml`, else `~/.config/rumdl/rumdl.toml`) when none exists, with `[global] cache = false`: a rumdl run that finds no project `.rumdl.toml` then writes no stray `.rumdl_cache`. An existing user config is never rewritten.

6d. **(Opt-in) Installs multi-account fleet tooling** — obtain the versioned binary using [INSTALL.md](../INSTALL.md), then run `pfm install` to preview or `pfm install --yes` to apply. Read-only host checks refuse BLOCK rows before any write; `pfm doctor` prints their fixes. Install creates missing shared store entries, links every account to `~/.claude`, writes global registries once into that store and stages the clone-sourced shim and platform scheduler. Hooks, status line and MCP ride managed non-query Claude launches; query launches omit them. Plugins install once through the primary account. Opt-in VS Code retains its enablement and offers **Professor** in its Extensions view and terminal dropdown, with the `PFM` terminal selected as default. Codex homes receive the owned fleet appendix in `developer_instructions`. Claude always has account 1 at `~/.cc/1` by default; explicitly empty Codex and OpenCode rosters remain empty. Custom settings are preserved. The write gate refuses a running name-sync job at once with exit 97; it waits up to 90 s for a running schedule fire, then refuses with exit 97 if the fire is still running. Service activation failures remain errors. Uninstall removes owned registrations and staged assets. Skipped if the user declines.

6d-i. **Harvester plugin** — Harvester installs through Claude Code's plugin manager, and `pfm install` then registers its MCP server on Codex and OpenCode unless you registered it there yourself; follow the [Harvester install guide](../plugins/harvester/README.md) for Claude Code, Codex and OpenCode. Its MCP server is named `harvester`. Professor exposes no Harvester doctor command. `/pfm:reload` remains in the shared command registry.

6e. **Git-host bridge: machine-global only** — the marker that `gh` is installed and authenticated on this host is the global command `/h:gh` (`templates/global/commands/h/gh.md`), linked into `~/.claude/commands/h/` by `pfm install`; an install or refresh never writes a project copy (no `.claude/skills/host-*`, no `.claude/commands/h/`). It covers GitHub only: no GitLab (`glab`) bridge ships.

6f. **Installs themes** — places each Professor theme into `~/.claude/themes/`: every `templates/themes/{name}/` directory is one theme, a profile, found by scanning `templates/themes/` (the source clone's, or for a release install GitHub's contents listing at the release's ref, each file then fetched) — the same fixed file set for every theme (`templates/themes/README.md` § Profiles), assembled into one profile: `name`, `base` and `overrides`, plus the pins for any tmux, Herdr or VS Code key and the profile's VS Code colour theme; every key it omits is derived from the palette. Both source and release installs require every expected file to be present, canonical and valid, refusing a key nothing reads or a non-canonical file with the file and key or line named. Local theme directories also refuse extra files or directories; release installs fetch only the expected paths and do not enumerate remote extras. `pfm theme check [dir…]` runs install's checks on a theme directory, writing nothing. Claude's themes dir gets `name`, `base` and `overrides` alone; pfm keeps the whole profile in `~/.local/share/pfm/install/themes/` for `pfm theme` to read. Install also renders one complete VS Code colour theme per installed theme into the Professor extension, listed in VS Code's Preferences: Color Theme as the `Professor · {name}` group; picking one there runs `pfm theme use`, and a theme picked elsewhere switches a local VS Code window to its Professor theme. A profile is selected with `pfm theme use {name}`, `/theme`, the VS Code picker, or `"theme": "custom:{name}"` in an account's `settings.json`; an installer-owned recorded theme no longer shipped is removed at the next install only when its file is unmodified and no account selects it. If any account still selects it, install reports the account and leaves the theme in place: select another theme with `pfm theme use`, then install again to retire it. Unreadable or invalid account settings also defer retirement and are reported; correct them before retrying. Locally modified theme files remain in place with their recovery ownership retained. Custom themes need Claude Code v2.1.118+. Themes install to the user's home, so they are shared across all the user's projects. `pfm theme on` renders the theme Claude Code is set to into tmux, Herdr and VS Code and keeps them following it.

7. **Creates directory structure** — `docs/commands/`, `docs/dev/tasks/`, `docs/dev/tasks/archive/`, `.worktrees/` (gitignored).

7a. **Installs command reference docs** — copies `templates/project/docs-commands/` into `docs/commands/` verbatim; the template tree mirrors `$CDOCS` exactly (e.g. `docs-commands/git/references/gitter-history.md` → `docs/commands/git/references/gitter-history.md`), so commands that cite a reference doc find it on disk.

7b. **(If Codex opted in)** Creates `.codex/` as a pointer layer over `.claude/` — never a restatement of it. Writes `config.toml` (sandbox reach + the `{CODEX_MODEL}`/`{CODEX_REASONING_EFFORT}` pins) and `rules/repo-law.rules` (the execpolicy door lock for non-gitter roles). Runs `engine-sync codex build` to compile every root and per-project Claude source into the Codex mirrors, then `engine-sync codex check` to verify them. Registry changes require a new or reloaded Codex session. If Codex was NOT opted in, this step is skipped entirely.

8. **Updates `.gitignore`** — adds `.worktrees/`, `tmp/`.
9. **Maintains `.professor/` state** — `manifest.json` holds the user-owned interview answers, while `baseline.json` holds pfm-owned per-file template pins.
10. **Writes `.professor/manifest.json`** — created at [Install interview](#install-interview) step 2, before `pfm init --render` reads its `tokens` (`pfm init` leaves only `baseline.json`); on a re-run replace its `interview` and `tokens` objects with the confirmed answers while preserving every other field. Format:

**Build roster validation:** no installed file is allowed to carry blueprint example projects that the target repo does not have. The installer must generate testing rules (and any specialist blocks) only for roster entries, fail if any `{project}` pattern token remains unexpanded, and then verify every referenced `*/.claude/agents/*.md` path exists. A roster of `a` and `b` leaves no block for a `c` the repo does not have.

```json
{
  "schema": 1,
  "installed_from": {
    "mode": "clone",
    "repo": "rezzminator/professor",
    "version": "X.Y.Z"
  },
  "installed_at": "2026-04-28T14:32:00Z",
  "updated_at": null,
  "interview": {
    "project_name": "acme-orders",
    "project_pitch": "Example order-tracking service for a fictional shop",
    "character_name": "Professor",
    "character_voice": "keep",
    "sacred_ground": "fictional customer orders and their payment state",
    "structure": "multi-project",
    "subprojects": [
      { "dir": "a", "desc": "the order service", "pkg": "pnpm", "owns_infra": true },
      { "dir": "b", "desc": "the order-notification worker", "pkg": "uv", "owns_infra": false }
    ],
    "tech_commands": {
      "a": {
        "test": "pnpm test",
        "lint": "pnpm lint",
        "typecheck": "pnpm tsc --noEmit",
        "build": "pnpm build",
        "dev": "pnpm dev"
      },
      "b": {
        "test": "uv run pytest",
        "lint": "uv run ruff check",
        "typecheck": "uv run mypy",
        "build": "skip",
        "dev": "uv run python -m worker"
      }
    },
    "compliance": {
      "regulation": "PCI DSS",
      "jurisdiction": "US",
      "entity": "LLC"
    },
    "codex": false,
    "ports": { "a": 3000, "db": 5432 }
  },
  "tokens": {
    "PROJECT_NAME": "acme-orders",
    "SACRED_GROUND": "fictional customer orders and their payment state",
    "DOMAIN_ADJ": "retail",
    "SENSITIVE_DATA": "customer order records",
    "REGULATION": "PCI DSS",
    "JURISDICTION": "US",
    "LEGAL_ENTITY_TYPE": "LLC",
    "DATABASE": "SQLite"
  }
}
```

The `interview` field records the choices needed to understand the install; it is not an instruction to regenerate project files. `tokens` is read only by `pfm init --render`; an update never reads it. Per-file upstream comparison state lives only in `.professor/baseline.json`, whose hashes cover template bytes with tokens intact.

### 2.7 Documentation scaffold (`docs/_index.md`)

The main-loop session and every executor read a documentation hub that must exist on disk, or their references dangle. Seed it from the shipped skeletons:

1. `pfm init` scaffolds `docs/_index.md` and `docs/standards.md` from `templates/project/docs-hub/`, and `pfm init --render` fills their `{PROJECT_NAME}` from `tokens`; fill their roster tokens in place like every other scaffolded file — never copy the template over the rendered file. `pfm init` also scaffolds `templates/project/pfm.config.json` as the root `pfm.config.json` (project scope: `envs`, `harnessPrompt`, `claude.settings`, every key empty so the project overrides nothing until it sets a key, pinned like every scaffolded file, no scaffold marker); a project initialised earlier gets it as a `NEW` row of `pfm doctor --project-updates`. The file is yours after init.
2. **If the project has enough code to document** → the main-loop session builds the clusters (architecture, api, map, features) from the codebase under `/law:doc`, each with its own `_index.md`, and runs the Approval gate over each.
3. **If the project is too new** (no code yet, or the adopter skipped stack details) → defer, mirroring the empty-skill hydration pattern: keep the seeded hub + standards skeleton, leave the cluster rows pointing at to-be-created indexes, and note that the main-loop session fills them when the codebase exists. The hub must never reference a cluster file that is absent without marking it deferred.

---

## Phase 3 — Smoke test

After install, Claude runs each roster entry's test command from its `CLAUDE.md` § Runtime, then exercises one small task through the pipeline and watches its project checks. The first run reveals anything missed in adaptation. If something asks the wrong question or runs the wrong command, dispatch the `pcm` agent to fix it at the source.

Before creating the `professor: install` commit, close the update ledger per [Review and adopt upstream project changes](#review-and-adopt-upstream-project-changes): run `pfm doctor --project-updates`; run `pfm update pin --template <template> <local>` for every interview-deployed file, including per-project agents; and run `pfm update ignore <template>` for every declined or deliberately non-materialized template — `project/settings-global.json` among them, because nothing installs that template — `cleanupPeriodDays` (and the `prependPlugins` guard) reaches Claude through the `managed-settings.d/pfm.json` drop-in `pfm install` writes and each launch's `--settings`. `pfm update ignore` refuses a template a local file is still pinned to: for a declined template `pfm init` scaffolded, delete the local file and run `pfm update drop <local>` first, then `pfm update ignore <template>`. `pfm update drop` alone is never how a template is declined — it forgets the pin, and the next report lists the template as `NEW` again. Re-run `pfm doctor --project-updates`; it must exit 0 and end in `clean` before the commit.

---

## Common gotchas

1. **Worktree script can't find your tools.** It runs each `install` line with the `PATH` of the chat that called it. Put the tool on that `PATH`, or name a tracked script of the project in the `install` line that sets its own.
2. **Port allocation false positives.** `lsof -i :PORT` checks aren't always reliable across IPv4/IPv6 — adjust the script if you see false positives on your OS.
3. **Gitter tries to merge with conflicts unresolved.** That's a gap in your gitter setup; the template handles it, but if you simplified, restore the conflict-detection block.
4. **Agents writing to permanent docs.** Only the main loop, or the `documenter` agent it dispatches, should write to the docs hub (`docs/_index.md` and the clusters it links) or `{project}/docs/`. If another agent tries, that's a `pcm` fix at the source agent.
5. **`.worktrees/.ports` corrupted.** Manually edit; the format is one whitespace-separated line per pipeline.
6. **Character feels generic after install.** You probably stripped voice instead of parameterizing content. Voice is non-negotiable — adapt content, preserve character. Dispatch the `pcm` agent and tell it which command lost its voice.

---

## After install

- Keep the ground rules the root `CLAUDE.md` was written with as they stand: only `gitter` and the main chat's `~/.claude/scripts/worktree.sh` write git, any loop's `git clone` into a new folder outside every git repository apart, code changes on worktree branches only, nothing merges before its gate.
- Verify the statusline shows model, fleet counts, context %, and git branch in a pfm-launched Claude chat; its command rides the launch settings. `pfm doctor` names missing or displaced host wiring.
- Send code with judgment left in its edits, whatever its size, to a `flights:foreman` tier, land it with `flights:lander`, and meter it with `/flights:doctor`. Dispatch the `pcm` agent to evolve the pipeline. Run the Professor analysis for cross-disciplinary analysis.

**When something feels wrong** after a few real pipelines:

- An agent always asks the same clarification → add it to the agent definition (via the `pcm` agent).
- A step always gets skipped → remove it or make it conditional (via the `pcm` agent).
- A bug class keeps recurring → add a non-negotiable rule to the relevant CLAUDE.md (via the `pcm` agent).
- A character feels off → describe what's missing to the `pcm` agent and let it edit the persona at the source.

The pipeline is supposed to evolve. Static configurations rot — evolving ones get sharper with use.

---

## Staying current

New Professor versions ship as semver git tags. Each tier stays current from its own source of truth:

| Tier | Truth | Mechanism |
| ----------------------------------------------------------- | ---------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------ |
| Machine-global commands, agents, and skills | Blueprint originals | Symlink-live. `pfm update` advances the recorded tagged clone, rebuilds the binary, runs `pfm install --yes`, and refreshes registrations. |
| Project files (`CLAUDE.md`, `.claude/**`, docs, scripts) | The local file, full stop | `.claude/**`, docs and scripts scaffolded once by `pfm init`; `CLAUDE.md` written at install by `/law:claude-md write`. Upstream changes are reports to review and hand-apply; pfm never rewrites these files during update. |
| Engine mirrors (`AGENTS.md`, `.codex/**`, OpenCode outputs) | Generated from local project files | Never edit by hand. Run the owning compiler, `engine-sync codex build` and `engine-sync codex check`, after changing its local sources. |

Before either tier moves, read every release note between the installed and the target version and merge their `#### → For:` actions — the rule lives in `INSTALL.md` § Updating.

### Review and adopt upstream project changes

0. An install that predates `pfm init` has no `.professor/baseline.json`: run `pfm update adopt` once inside it. It pins every mapped template whose local file exists, writes nothing else, and reports `adopted / kept / absent` counts. A file it cannot read is named `pfm update adopt: skipped <local>: <error>` on stderr, counted `unreadable` and left unpinned (the report reads it `NEW`); the rest pin and the command exits `1`. `--at <ref>` pins at the blueprint ref the install was last synced from, so the first report lists every template change since then instead of a false `clean`.
1. Run `pfm doctor --project-updates` inside the project. It only reads the blueprint, `.professor/baseline.json`, and local paths; it does not fetch, build, install, or write. It exits `0` clean, `1` when an item needs review, `3` on a failure. After a successful machine update, bare `pfm update` prints the same report, including the retired-name scan, when it finds a baseline. Without one it prints `NOT-MANAGED` and directs you to run `pfm doctor --project-updates` inside each adopted project. Plain `pfm doctor` also checks every adopted project a chat on this host ran in (the fleet index's recorded chat working directories, a flight worktree standing for its project, plus the current directory) and prints one `doctor: warning project_updates root=…` row per project naming each row still open — `UPDATED`, `NEW`, `GONE-UPSTREAM`, `DEPRECATED`, `MOVED`, `LOCAL-DELETED`, `RETIRED-NAME`, a pin, template or file the report or scan could not read (`UNREADABLE`) or read only in part (`INCOMPLETE`, a line over 4 MiB or the 8 MiB per-file scan limit) — or `UNREADABLE` when the project cannot be inspected or its report is not built within 60 seconds; these rows never change `pfm doctor`'s exit code, and a project with every row closed prints none.
2. Read every non-current row:
   - `UPDATED` — each row prints `<local>   <template>  pinned @<pinned>`, then an `upstream change: git -C <blueprint> diff <pinned> -- templates/<template>` line followed by that diff, which compares the pinned commit with the clone's working tree: `<blueprint>` is the blueprint clone the report read — `interview.blueprint_clone_path` in `.professor/manifest.json`, else `$HOME/.professor` — and `<pinned>` is the blueprint commit the file was last pinned at, the `pinnedSha` of `files.<local>` in `.professor/baseline.json`. The row also lists, oldest first, the blueprint commits that changed the template since the pin; a pin many releases back is ported commit by commit (`git -C <blueprint> show <commit> -- templates/<template>`), not by applying the whole diff as a patch. Read what upstream changed — the diff is the intent of the change —, carry what applies into `<local>` by judgment, keep the project's own edits, then `pfm update pin <local>`, as the row's last line says. A version kept apart on purpose is closed the same way and stays on record: `pfm update pin <local> --keep "<what you did not take, and why>"` advances the pin and writes `kept` (reason, date, the commit before the first untaken change) into `.professor/baseline.json`; the report then shows a `KEPT` row (never review) with the `git diff` of the untaken change, and a later upstream change to that file shows the earlier decision on its `UPDATED` row. `--keep` takes one named `UPDATED` file and a reason, never `--all`. A plain `pfm update pin <local>` leaves the record in place; `pfm update pin <local> --unkeep` drops it once the untaken change was ported after all. A baseline holding a `kept` record or a retired-name hit acceptance is written as version 2; an explicit coverage acceptance requires version 3, which older readers refuse (`BASELINE-VERSION 3: unsupported`) rather than broadening its scope. A baseline with neither decision stays version 1. There is no rendering, no values file, no three-way merge and no token or marker check on update; install-time values are never read. A row whose `<pinned>` or store has no git history prints `review:` lines instead; `upstream change EMPTY` names the `diff` to compare by hand; `upstream change UNREADABLE` is a failure (exit `3`) to resolve before porting that file. `upstream commits UNAVAILABLE — <why>` means the commit list since the pin, or the pinned template the diff is checked against, could not be read: the diff still prints and the row stays review.
   - `NEW` — adopt it only if useful: copy the template to its local path, adapt it to the project by judgment, then `pfm update pin --template <template> <local>`. A template this project will never take is silenced with `pfm update ignore <template>...` (`--undo` reverses; it counts as `ignored`, never as review). For a scaffolded file the project does not use, follow the delete/drop/ignore sequence in [Phase 3 — Smoke test](#phase-3--smoke-test).
   - `GONE-UPSTREAM` — delete the local file and run `pfm update drop <local>`; a retired framework surface left live can work against the new framework unsupervised. Keep it as your own file and drop its pin only if the project deliberately still uses it.
   - `DEPRECATED` — the file moved to the machine-global tier; today two entries, listed in a Go table beside `renamedProjectTemplates` in `pfm/internal/professor/scaffold.go`. `.claude/scripts/worktree.sh`, now `~/.claude/scripts/worktree.sh` with the project's values in `.claude/scripts/worktree.conf`, is reported only while pinned: to move, write the copy's values into `worktree.conf` (a commit proof as `check`, a verb of its own as a `verb` line), delete the copy in the same commit, then `pfm update drop <local>`; to keep a script of your own, only drop the pin. A project with its own copy and no `worktree.conf` is refused by the global script, so its proofs are never skipped. The other is `.claude/rules/git-writes-through-gitter.md`, now `~/.claude/rules/git-writes-through-gitter.md` (source `templates/global/rules/git-writes-through-gitter.md`). It fires whenever the file exists in the project, pinned or not, even in a project with no `.professor/baseline.json`, and when only its pin is left; for that file it replaces the `GONE-UPSTREAM` row. A project copy loads the rule twice. It counts as unresolved (non-zero exit), and plain `pfm doctor` prints it as a `doctor: warning project_updates …` line naming the project root, the file and the global rule. Pinned file: move any project-only lines into their own rule, delete the file, then `pfm update drop <local>`. Unpinned file: delete it. Pin only: `pfm update drop <local>`.
   - `MOVED` — upstream renamed the template. Keep your local file and edits, move it to the new local path printed in the row, then run `pfm update pin --template <new-template> <new-local>` and `pfm update drop <old-local>` as printed. This is a move, not the deletion action for `GONE-UPSTREAM`. A testing manual moved to `.claude/rules/{project}-testing.md` is also rewritten to the new template: its command frontmatter carries no `paths:`, so unchanged it would load in every session, whole; retarget every line that named the manual.
   - `LOCAL-DELETED` — restore the local file, or run `pfm update drop <local>` then `pfm update ignore <template>` if the project no longer needs it: dropping the pin alone leaves the upstream template as `NEW`.
   - `UNREADABLE` — a pinned local file or template, or a `templates/project/` entry (a symlink included), the report could not read: an `UNREADABLE` count, then one `<local or template> — <error>` row each, every other row still shown. The report ends `FAILED`, exit `3`, until the read succeeds; no verb closes it.
   - `RETIRED-NAME` — the report's last section: a count, then one `path:line` row per hit. It scans the project's own text files: Git-tracked and unignored files in a Git worktree, otherwise a directory walk excluding dependency, build and cache directories. Pinned files whose template status is not CURRENT are excluded because their report rows already cover them; CURRENT pinned files remain scanned. The baseline ledger, `AGENTS.md`, generated `.codex/**` outputs and `.opencode/**` are excluded too; hand-written `.codex/config.toml` remains scanned. It looks for a command, agent, skill, phase, tool or path name Professor has retired. A hit means the file still names something that no longer exists: edit the reference to the successor the row prints (`now {successor}`), or delete it when the row says `no successor`. A mention that must stay (a record of finished work, a deliberate local use) is accepted on record: `pfm update accept <path> --reason "<why>" [--name <retired-name>]` covers every hit in that file or directory (or only that retired name), is refused when the path covers no current hit or a file at, under or above it could not be scanned (a whole-scan failure refuses every path), never accepts incomplete coverage, and shows as an `ACCEPTED` row, never review; `pfm update accept --undo <path> [--name <retired-name>]` removes the rule, naming the same `--name` it was recorded with; a rule covering no hits any more prints that undo line. A name the project itself defines (its own `.claude/commands/{name}.md`, agent or skill file) is not flagged, and a match inside a URL is not a project reference. An `UNREADABLE` row names a file or directory the scan could not read, or a failed file enumeration; it exits `3` until resolved.
   - `INCOMPLETE` — a file reached the 8 MiB byte cap (plus one sentinel byte) or a line exceeded 4 MiB. The incomplete line and later text are not matched; earlier hits remain. Inspect that unscanned text, then `pfm update accept <path> --coverage --reason "<why>"` accepts only reviewed coverage for the file or directory and descendants; earlier retired-name hits still need a separate hit acceptance. `--coverage` and `--name` are mutually exclusive, and an existing path-wide hit rule never accepts coverage. The report retains each `accepted incomplete coverage` diagnostic and the rule's reason; JSON keeps them in that accepted rule's `incomplete` list rather than the open list. The `ACCEPTED` headline counts hits, so it can show zero hits alongside an accepted gap. This decision can close the report to `clean`; `pfm update accept --undo <path> --coverage` reopens only the gap, preserving independently accepted hits. Named rules cannot accept unscanned text, and read or enumeration failures remain failures.

3. After reviewing and applying an `UPDATED` file, accept its new template baseline with `pfm update pin <local>`. Use `--all` only after every reported updated file has been reviewed and applied. A file whose local copy or template cannot be read is named `pfm update pin: skipped <local>: <error>` on stderr and left unpinned; the rest pin and the command exits `1`.
4. Re-run `pfm doctor --project-updates` until it exits `0` and ends in `clean`; a session ends only there. Each review row closes with its own verbs: `UPDATED` by porting and `pin` or `pin --keep`; `NEW` by `pin --template` or `ignore`; `GONE-UPSTREAM` by `drop`; `DEPRECATED` by deleting the file and `drop` where a pin exists; `LOCAL-DELETED` by restoring the file or `drop` then `ignore`; `MOVED` by `pin --template` and `drop`; `RETIRED-NAME` by editing the hit or `accept`; `INCOMPLETE` by inspecting the unscanned text and `accept --coverage`. `accept` never closes a `NEW` row or a read failure. A deferral is a recorded decision, never a row left open. The report prints this contract under its rows only when a review row (`UPDATED`, `NEW`, `GONE-UPSTREAM`, `DEPRECATED`, `MOVED`, `LOCAL-DELETED` or `RETIRED-NAME`) is open. Rebuild opted-in engine mirrors from the resulting local source files.

The report is the update UI. There is no project regeneration, interview replay, or automatic application.
