# engine-sync

engine-sync carries a project's Claude Code configuration to Codex and OpenCode. It is one Go binary and one Claude Code plugin in their own repository, `rezzminator/engine-sync`, mounted here as the submodule `plugins/engine-sync/`. The binary is the single writer of every Codex and OpenCode artifact derived from Claude sources; pfm execs it and never imports its packages.

**Status:** built; the latest release is v0.5.0.

## Contents

- [Layout](#layout)
- [Doors](#doors)
- [Config](#config)
- [ENGINE_SYNC_DISABLE](#engine_sync_disable)
- [Ownership](#ownership)
- [Vocabulary](#vocabulary)

## Layout

Packages and their responsibilities: `plugins/engine-sync/docs/architecture.md` § Package responsibilities. The verbs, flags, config keys and JSON contract: `plugins/engine-sync/docs/interface.md`.

## Doors

- **The binary:** `~/.local/bin/engine-sync`, a link `pfm install` writes to `~/.local/share/engine-sync/bin/engine-sync`, the stable link the plugin's wrapper keeps pointed at the resolved release binary. An existing entry at `~/.local/bin/engine-sync` that is not pfm's link stays untouched and `pfm doctor` warns.
- **Verbs:** `engine-sync codex build|check|agents`, `engine-sync opencode build|check|doctor`, `engine-sync global`, `engine-sync hook claude mark|stop|start`, `engine-sync hook {claude|codex|opencode} rules`, `engine-sync doctor --machine`.
- **Hooks:** the plugin's `hooks/hooks.json` is the only Claude hook door; `engine-sync global` installs the rule hook's entries in each Codex home's `hooks.json` and its plugin file in OpenCode ([rules](../rules/rules.md#the-rule-hook)). `pfm install` records Codex's trust of those entries, leaving one the user turned off or untrusted. `hook claude mark` marks a project's mirrors dirty after a write, `hook claude stop` builds and checks them when dirty, `hook claude start` repairs stale projects and refreshes the machine roster. No project script runs the compiler.
- **pfm:** `pfm install` runs `engine-sync global`, which writes the Codex roles and command mirrors and carries every global rule, from the user's rules folder (`{store}/rules`) and the `rules/*.md` of the plugins listed in `machine.plugins`, to Codex, as an owned block in each Codex home's `AGENTS.md`, and to OpenCode, as `~/.local/share/engine-sync/rules/global-always-on.md` registered in the `instructions` array of `~/.config/opencode/opencode.jsonc` (a path-scoped one as a read-on-match pointer; design, order and failure behaviour: `docs/design/rules/rules.md` § Global always-on rules). The `codex` and `opencode` subcommands of `pfm` are retired: each prints one stderr line naming `engine-sync codex ...` or `engine-sync opencode ...` and `pfm doctor --project-updates`, and exits 2. There are no forwarders.
- **omp:** `pfm install` stages the plugin's `omp/index.ts` extension. It carries project `.claude/rules/` into omp sessions and includes a user rule directly in `~/.claude/rules/` only if its frontmatter says `omp: true`. It runs in omp, not through the Go binary, and writes no mirrors.

## Config

Two files hold engine-sync's policy: `~/.claude/engine-sync.json` (the global file, machine keys included) and `{project}/.claude/engine-sync.json` (project keys only). Precedence: built-in defaults < global file < project file < environment < flags. No environment variable moves the global path, `CLAUDE_CONFIG_DIR` included. `pfm install` writes the global file from `templates/global/engine-sync.json` plus the host's `targets` roster. Keys: `plugins/engine-sync/docs/interface.md`.

## ENGINE_SYNC_DISABLE

The variable `ENGINE_SYNC_DISABLE` (comma-separated `codex`, `opencode`; an unknown name exits 2; `paths.DisabledEngines`, `target.Select`) switches those engines off at project scope: project commands and hooks write, check and fail nothing for a disabled engine and print `{ENGINE} {ACTION} SKIP disabled by ENGINE_SYNC_DISABLE`. Machine scope (`global`, `doctor --machine`) ignores it. A disabled engine's existing `AGENTS.md`, `.codex/**` and `.opencode/**` stay as they are.

A project sets it in the `envs` of its `pfm.config.json` (design: `docs/design/engines/workbench.md` § Project pfm.config.json). pfm passes the project's settings envs to its one project-level engine-sync call, the workbench mirror build and check (`workbench.EnsureMirror`, `workbench.CheckMirror`; `mirrorRunner` sets `enginesync.Runner.Envs`), and reads a skipped engine as success. `Global` and `MachineDoctor` get no settings envs.

## Ownership

- A registry link is Professor's when its target lies inside a Professor root: the managed root, the source clone or `~/.professor` (`installer.ScanRegistryOwnership`).
- A regular file engine-sync writes into a machine registry carries `# managed-by: professor` after its generated header; the global file sets `machine.managedBy = "professor"` to make engine-sync write it.
- `pfm doctor` prints the `registry-ownership` rows for the five registries (`{store}/agents`, `{store}/commands`, `{store}/rules`, `{store}/skills`, `~/.agents/skills`): `STORE` (a link into the retired home store) and `ORPHAN` (an owned link the install no longer writes) fail, `DEAD` (an owned link whose target is gone) and `RETIRED` (an unmarked entry named for a retired agent, command or skill) warn, and a scan error prints `registry-ownership FAIL check failed`. Every counted row pfm prints for engine-sync, the registries, the source-fetched skills and the hooks carries `FAIL` or `WARN` after its subject; an `engine-sync doctor --machine` row prints as `doctor: engine-sync {FAIL|WARN} {row}`.
- `engine-sync doctor --machine` judges the regular files engine-sync itself writes (`INSTALLED`, `MISSING`, `STALE`, `ORPHAN`, `SHADOWED`, `SKIPPED`, `STRAY`), plus the `global-rules` rows: Codex block `MISSING`, `STALE` or `SHADOWED`, OpenCode file or `instructions` entry `MISSING` or `STALE`, `PATH-SCOPED`, `HOOK` (whether the rule hook is proven on an engine), `POINTERS` (a file still naming rules a proven hook delivers), `RULE-FRONTMATTER`, `GLOBAL-BUDGET`, and an `ok` `VISIBLE-TO` row per rule carrying a `visible-to:` key, which both engines deliver to every loop. `pfm doctor` prints its rows.

## Vocabulary

- **declaration:** a machine agent source carrying `from:`.
- **shared file:** an `.md` below a subdirectory of the source agents directory, layered through `extends`; never an agent.
- **generated agent:** the rendered Claude file a declaration produces.
- **render:** the verb for producing a generated agent.

Printed bytes keep their older spelling: `VARIANT-INVALID`, the `variant %q` error texts and the `variants pin` verb.
