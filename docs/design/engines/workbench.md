# Workbench

## Contents

- [Manifest](#manifest)
- [Discovery and ownership](#discovery-and-ownership)
- [Persona precedence](#persona-precedence)
- [Launch doors](#launch-doors)
- [Project pfm.config.json](#project-pfmconfigjson)
- [Mirrors](#mirrors)
- [Picker rows](#picker-rows)
- [Cache](#cache)
- [Doctor](#doctor)
- [Operator manual and installation](#operator-manual-and-installation)

## Manifest

A workbench is a nested sub-project marked by `{dir}/.professor/workbench.json`, below the nearest managed root containing `.professor/baseline.json`. It holds its own persona prompt, `CLAUDE.md`, Claude settings, and optional `.claude/agents/` and `.claude/skills/`. The manifest and prompt are read at launch; the nearest eligible bench owns the cwd. Sources: `pfm/internal/workbench/manifest.go`, `pfm/internal/workbench/discover.go`, `pfm/internal/professor/project.go`, `pfm/internal/paths/paths.go` (`WorkbenchManifest`).

| field | default | validation |
| --- | --- | --- |
| `prompt` | required | Relative regular non-empty file inside `.professor/`, including after physical-path resolution. |
| `engines` | `["claude"]` | Non-empty ordered array of distinct `claude`, `codex`, `opencode` words. |
| `title` | `filepath.Base(dir)` | String; empty reads as absent. |
| `name` | `naming.WorkbenchPrefix(title)` | Non-empty string without whitespace or `:`. |
| `effort` | none | String; `action.WorkbenchPersona` validates through `ClaudeEffort`, `CodexEffort` or `OpenCodeEffort` and lower-cases it; unknown values refuse the launch naming the bench. |
| `model` | none | String passed verbatim; OpenCode requires non-empty `provider/model` parts. |

`LoadBench` uses `DisallowUnknownFields`; field type errors and unknown fields invalidate the bench. Errors retain its identity and use `{manifest path}: {fault}`. `WorkbenchPrefix` uppercases the title, retains Unicode letters/digits and falls back to `WORKBENCH`; `NextNumbered` chooses the first positive `{prefix}.{n}` free both as written and as `{prefix}:{n}`, which also reads as a numbered name. `chat.WorkbenchName` reads live and killed roster names and refuses on a roster read error. Sources: `pfm/internal/naming/workbench.go`, `pfm/internal/chat/workbench_name.go`.

The shared example is `/work/acme/docs/scribe` beneath `/work/acme`, with `{"prompt": "scribe.md", "title": "Scribe", "name": "_SCRIBE", "effort": "xhigh"}` and `.professor/scribe.md` holding `You are scribe.` Its key is `acme › Scribe`.

## Discovery and ownership

`Discover` walks depths 1–6 below each managed root, descends into `.professor/`, `.workbenches/`, and nested git repositories, skips other dot-directories, `node_modules`, `vendor`, `venv`, and follows no symlink. It sorts benches by directory and returns `WalkError` separately; a failed directory does not stop other branches. Its text is `workbench discovery under {Root} could not read {Path}: {Err}`. `ManagedRoots` deduplicates the nearest managed ancestors. Source: `pfm/internal/workbench/discover.go`.

`Owner` and `Nearest` pick the nearest eligible bench above cwd. In a linked git worktree, `Owner` maps cwd to the main checkout at the same relative path (`gitroot.MainCheckout`), so the picker groups the chat under the main checkout's bench; `Nearest` finds the managed root through that main-checkout path, then walks and loads the worktree's own bench at the same relative path, whose prompt and mirror the launched engine reads (a bench only on the worktree's branch launches on its persona; a bench missing from the worktree gives none); discovery and lookup share `eligibleBench`. `Project` is the label the picker gives chat rows in the managed root, `gitroot.Project(Root)`'s name: a managed root nested in a git repository groups under that repository beside its chats, and a bench inside a nested repository still groups under its managed root's project. Duplicate titles within a project use `{Project} › {dir relative to the project's repository root}` for both keys, and a key two clones of one repository still share uses `{Project} › {absolute dir}`; other keys are `{Project} › {Title}`. Sources: `pfm/internal/workbench/discover.go`, `pfm/internal/gitroot/`.

## Persona precedence

`ForLaunch` reads the owning manifest and prompt. Invalid manifests refuse both `New` and `Resume`. An explicitly requested disabled engine in `New` refuses with `workbench {dir} does not enable {word}: add "{word}" to "engines" in {manifest path}`; a disabled engine in `Resume` gets a zero persona and the fleet prompt. Source: `pfm/internal/workbench/persona.go`.

| value | explicit | workbench | fleet |
| --- | --- | --- | --- |
| prompt | Claude `--harness-prompt`/per-socket record or bare `--system-prompt-file`; bare Codex `-c developer_instructions=…` | Manifest prompt through the engine's system channel. | Account/config/machine prompt policy. |
| effort | `--effort` or `-c model_reasoning_effort=…` | Manifest `effort`. | No bench default. |
| model | `--model` or `-m` | Manifest `model`. | No bench default. |

Claude carries `--system-prompt-file {abs}`. Codex carries the body through `action.CodexDeveloperInstructionsArg`. OpenCode's `OPENCODE_CONFIG_CONTENT` adds the manifest prompt to `instructions`, which OpenCode unions across config layers, and names the staged plugin; `PFM_OPENCODE_SYSTEM_FILE` names the manifest prompt and `PFM_OPENCODE_FLEET_FILE` the composed fleet prompt `pfm install` lists in OpenCode's machine `instructions`. `WorkbenchSeat` removes that fleet block from `output.system` in `experimental.chat.system.transform`; the provider prompt, environment, `AGENTS.md` instructions and the operator's other entries stay. It throws when the workbench prompt is unreadable or blank, and when a request carries the workbench prompt while OpenCode lists a fleet prompt whose text it cannot find. Sources: `pfm/internal/action/persona.go`, `pfm/internal/action/headless.go`, `pfm/internal/hookentry/codex_launch.go`, `pfm/internal/workbench/opencode_seat.go`, `pfm/internal/installer/opencode_instructions.go`.

OpenCode carries model and effort through `PFM_OPENCODE_MODEL` and `PFM_OPENCODE_VARIANT`. `WorkbenchSeat` pins the selected default agent's model and variant without replacing its policy, permissions or tools. `chat.message` overrides a remembered variant for that agent; `chat.params` refuses a resolved-model mismatch, unsupported variant or message-variant mismatch, and rethrows configuration failures at the model-call boundary. Effort without an explicit or configured model refuses the launch. Composed launch policy travels separately as `PFM_OPENCODE_POLICY` and is appended to `output.system`, not to the initial user prompt (`--prompt`); `PlanOpenCode` avoids duplicating the workbench body already carried by `instructions`. Sources: `pfm/internal/action/headless.go`, `pfm/internal/action/persona.go`, `pfm/internal/workbench/opencode_seat.go`.

`--agent-role` composes onto the explicit harness, else workbench prompt, else fleet prompt. `BasePrompt` and `ResolveSeatPrompt` share this base across new seats. An inherited Claude branch model is kept; absent one, the bench model applies. Sources: `pfm/internal/agentrole/base_prompt.go`, `pfm/internal/agentrole/agentrole.go`, `pfm/internal/action/headless.go`.

An omitted engine in `chat new` keeps the current engine when enabled with an account, else `PickEngine` chooses the first enabled engine with an account. An explicit disabled engine is refused. Sources: `pfm/internal/workbench/engine_pick.go`, `pfm/cmd/pfm/chat_new_command.go`.

## Launch doors

| door | mode | source and route |
| --- | --- | --- |
| Picker ✦ new Claude | `New` | `pfm/internal/action/persona.go`, `pfm/internal/action/synth.go`: `Executor.Open` → `Synthesize(NewClaude)`. |
| Picker resume/agent | `Resume` | `pfm/internal/chat/open.go`, `pfm/internal/action/executor.go`, `pfm/internal/action/synth.go`: `Synthesize(ResumeClaude, Agent, ResumeCodex, ResumeOpenCode)`. |
| Picker ✦ new OpenCode | `New` | `pfm/internal/action/persona.go`, `pfm/internal/action/synth.go`: mirror/plugin preparation → `Synthesize(NewOpenCode)`. |
| Picker ✦ new Codex, bare `cx` | `New` or `Resume` for resume/continue/fork | `pfm/internal/action/persona.go` checks the picker request; `pfm/internal/hookentry/codex_launch.go`: `CodexLaunch` builds the mirror and inserts persona flags. |
| Bare `claude`, `internal launch`, `internal claude-launch` | `New` or `Resume` for resume/continue/fork | `pfm/internal/hookentry/launch.go`, `pfm/internal/hookentry/claude_launch.go`, `pfm/internal/hookentry/launch_typed.go`, `pfm/internal/claudelaunch/render.go`: `Launch` → `launchTyped`. |
| agent-open | `Resume` | `pfm/internal/agentopen/real.go`: `ExecCommands.Resume`. |
| `pfm chat new` | `New` | `pfm/internal/chatrouter/launch.go`: `PlanClaude` / `PlanCodex` / `PlanOpenCode` (OpenCode: Herdr only). |
| `pfm chat open`, `switch`, `branch` | `Resume` | `pfm/internal/chatrouter/launch.go`, handed to crosschat with the chat. |
| `pfm chat reload` | none; `Resume` with `--account` | crosschat's reload keeps the arguments the chat was launched with, a given effort or model replacing its flag; the prompt is not recomposed and no Codex mirror is rebuilt. `--account` composes today's launch line in `pfm/internal/chatrouter/launch.go`, so the prompt is recomposed and a Codex mirror refreshed. |

omp takes no persona: a launch that would carry one is refused, because pfm puts nothing of Professor's into an omp chat's context. Attaching to an already live seat does not relaunch it. Bare non-session administrative commands pass through. `pfm headless exec`, `PurposeQuery` probes (agent-open queries) are outside this rule. OpenCode `chat new` supports native Herdr seats only; `--agent-role`, reload and branch remain refused.

## Project pfm.config.json

pfm has one config file name, `pfm.config.json`, one schema and one parser (`pfm/internal/config`). Machine scope is `{clone}/pfm.config.json` (gitignored; `PFM_CONFIG` overrides; seeded from `example.pfm.config.json`, which lists every key at its default). Project scope is `{root}/pfm.config.json` at a project's managed root (the directory holding `.professor/baseline.json`, workbench roots included; a linked git worktree reads its own copy): tracked in the adopter, sparse, and it applies to every Claude, Codex and OpenCode chat pfm opens in the project (`pfm/internal/workbench/persona.go`: `ForLaunch`, `settingsPersona`, `readRootSettings`).

- **Layering is per key, never whole-file:** shipped defaults < machine file < project file < the launch account's `accounts[].claude.settings` < a caller's flags and `--settings`. `claude.settings` deep-merges per key; `envs` per name; `harnessPrompt` is replaced by the project's.
- **Accepted keys:** project scope accepts only `envs`, `harnessPrompt` and `claude.settings`. Any other key there is ignored with a launch warning and a `pfm doctor` warning. When the project root's file is the machine file (the Professor clone root), it is read once, as the machine file.
- **`pfm.settings.json` is gone:** a leftover file is not read; launch and `pfm doctor` warn `pfm.settings.json is no longer read: move its keys into pfm.config.json`.
- **`harnessPrompt`:** optional. `{"harnessPrompt": {"extend": "path"}}` sends the fleet prompt, a blank line, then the project's file; `{"harnessPrompt": {"replace": "path"}}` sends the file alone.
- **`envs`:** `{NAME: value}` set on each such chat, every engine, engine-sync calls included (`ENGINE_SYNC_DISABLE` is set here). A file holding only `envs` is valid. It is a different mechanic from the machine key `claude.env`, which `pfm install` writes into each account's `settings.json` for Claude only.
- **`claude.settings`:** optional, `{"claude": {"settings": {…any Claude settings…}}}`. `readRootSettings` decodes it through `claudelaunch.DecodeOwnerSettings`: it must be a JSON object, its `hooks` and `env`, when present, objects; `null` counts as absent; any other key under `claude` is a fault. It is carried as `workbench.Persona.ClaudeSettings` into `claudelaunch.Request.Settings` at every Claude launch door that carries the file's envs (new chats, resume and agent open, the launcher wrapper including Herdr seats, reload, a restored chat via `pfm chat open`, `pfm chat new`, the picker) and merges between pfm's computed keys and the caller's own `--settings` ([claude-launch.md](claude-launch.md#knobs)). Codex and OpenCode ignore it; `pfm headless exec` does not read it.
- **Precedence:** a nested workbench's prompt wins over the root file's `harnessPrompt`; the `envs` still apply. A restored chat (`pfm chat open`) and a reload carry the `envs`; a restored chat and a reload in a Herdr pane also run on the workbench's current prompt, unless the chat was launched with a role's.
- **Refused names:** `PFM_*`, `CODEX_HOME` and `CLAUDE_CONFIG_DIR` (`config.EnvReserved`, `pfm/internal/config/scope.go`), in `envs` and in `claude.settings.env` alike: Claude applies its settings `env` to its own process and every hook it runs.
- **Scaffolded template:** `pfm init` writes `templates/project/pfm.config.json` to the project root as `pfm.config.json` (`initTemplatePaths` in `pfm/internal/professor/scaffold.go`) and pins it in `.professor/baseline.json`; JSON takes no scaffold marker. A project initialised earlier sees it as a `NEW` row of `pfm doctor --project-updates`. The file is the adopter's after init. The template sets every project-scope key empty: `"envs": {}`, `"harnessPrompt": null` (null counts as absent) and `"claude": {"settings": {}}`, so a scaffolded project overrides nothing until it sets a key: a project file layers per key over the machine file, and a copy of the shipped launch defaults there would re-impose them over the machine file's own `claude.settings`. `TestProjectTemplateKeepsTheMachineSettings` (`pfm/internal/claudelaunch/defaults_test.go`) layers the template over a machine file that changes a default and turns another off, and fails when the template overrides either. A new project-scope key lands in the template, empty, in the same change. Outside the file: values pfm computes at launch (hooks, statusLine, theme, `CLAUDE_CODE_NO_FLICKER`, `CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT`, cost-ledger, hygiene and shell process env); a project overrides any default through `claude.settings`.
- **Faults:** a faulty file never blocks a launch; the chat opens without the whole file and a warning names the fault.

## Mirrors

A workbench owns its own CLAUDE.md: engine-sync codex build {dir} compiles it into {dir}/AGENTS.md, and without it every Codex launch in the workbench is refused.

`EnsureMirror` builds Codex/OpenCode before a persona launch; a compiler failure refuses it as `build the {engine} mirror of workbench {dir}: {error}`. `CheckMirror` returns every mirror problem, split into rebuildable outputs and failures, with compiler errors returned separately. Claude needs no mirror. Source: `pfm/internal/workbench/mirror.go`.

engine-sync's Codex and OpenCode compilers skip a child marked by a workbench manifest whether discovered or explicitly listed: each bench builds as its own root. An unreadable manifest is an error; a symlinked manifest or `.professor` directory is no workbench. `engine-sync codex build` without a root inside a bench resolves that bench rather than its git/managed parent. Builds at a bench write no home-level Codex skills/prompts or OpenCode commands. Sources (under `plugins/engine-sync/internal/`): `target/codex/project_discovery.go`, `target/codex/target.go`, `target/opencode/target.go`, `reconcile/reconcile.go`, `cli/codex.go`.

Codex `.codex/agents/` is generated only from the bench's own `.claude/agents/*.md`. A bench without roles gets no empty agents directory: the role lookup can continue to the managed root. Codex and OpenCode also load ancestor `AGENTS.md` files, so the parent repo's rules reach their workbench seats. Sources: `plugins/engine-sync/internal/target/codex/agents.go`, `pfm/internal/agentrole/agentrole.go` (`roleLadderRoot`).

## Picker rows

Owned rows carry `Row.Workbench = Bench.Dir` and `Row.Project = Bench.Key`. Managed-root families retain activity ordering; bench groups follow their parent in directory order. A chatless bench still gets its group. Opening the picker inside one prioritizes its family while keeping the top ✦ row at the managed root. Source: `pfm/internal/compose/workbench.go`.

The first bench row is ✦ `New {Short} chat`, with cwd at the bench and engines filtered to enabled engines with accounts in manifest order. Invalid manifests, walk failures and no available account produce `WorkbenchInvalid` notices. Killed view adds neither bench launch nor error rows. Source: `pfm/internal/compose/workbench.go`.

The bench carousel uses its row's `Engines`; a global engine absent there resolves to the first one for rendering, Enter and account cycling. The top carousel remains global. Notices render `⚠ WORKBENCH ⚠  {name}`, have inert Enter and refuse kill as `⌃X refused — the workbench error row is a notice, not a chat`. Name-fold identity is bench directory plus NUL plus prefix, keeping equal prefixes in different benches and ordinary projects apart; ordinary cross-project folds keep their existing behaviour. Sources: `pfm/internal/ui/workbench_rows.go`, `pfm/internal/ui/model.go`, `pfm/internal/ui/listpanel.go`, `pfm/internal/ui/deckrow.go`, `pfm/internal/ui/dossier.go`.

Claude ✦ launches choose a numbered name from the live/killed roster. Codex/OpenCode picker rows do not pre-name through that path. A deleted bench directory refuses open as `open: workbench directory {dir} is missing`, including detached open; plain rows retain their cwd fallback. Source: `pfm/internal/chat/open.go`.

## Cache

`paths.WorkbenchCache` names `workbenches.json` beside `CacheDB`. The version-1 cache stores bench directories/roots and discovery failures, not prompt content. `ReadCache` reloads manifests, skips deleted entries, recalculates duplicate-title keys, distinguishes missing from corrupt files, and returns saved walk failures; an entry with an invalid or unstattable directory is one walk failure and every other bench still loads. `WriteCache` publishes atomically. Source: `pfm/internal/workbench/cache.go`.

Picker first paint uses this cache without walking; refresh discovers benches and publishes both rows and cache. A corrupt cache produces a first frame with an error row naming the cache, and refresh repairs it. Fleet scans opt in through `Request.Workbenches`; plain scans keep their existing rows. Sources: `pfm/internal/picker/pipeline.go` (`refreshWorkbenches`), `pfm/internal/fleet/scan.go`.

## Doctor

`printWorkbenchDoctor` resolves the managed root and walks it afresh. No managed root prints `doctor: workbench none — not inside a Professor project`; a managed root with no benches and no discovery failures prints `doctor: workbench none under {root}`. Neither counts. Lookup failure prints `doctor: workbench UNREADABLE {err}` and counts one failure. Source: `pfm/internal/doctor/workbench_checks.go`, wired by `pfm/internal/doctor/doctor.go`.

| output pattern | count | repair |
| --- | --- | --- |
| `doctor: workbench none — not inside a Professor project` | none | Run from a managed root or bench to inspect its workbenches. |
| `doctor: workbench none under {root}` | none | No workbench was found under this managed root. |
| `doctor: workbench {dir} ok · engines {engines} · prompt {prompt}` | none | Manifest valid; printed after mirror checks only when none failed. |
| `doctor: workbench {dir} FAILED: {fault}` | failure | Repair the named manifest/prompt; no mirror check runs for it. |
| `doctor: workbench {dir} {engine} mirror STALE: {problems} — the next launch there rebuilds it` | warning | Stale, missing, wrong-mode and orphaned outputs are cleared by a build. The next launch rebuilds them, or run `engine-sync {engine} build {dir}`. |
| `doctor: workbench {dir} {engine} mirror FAILED: {problem} — the next launch there fails; fix it, then run engine-sync {engine} build {dir}` | failure per problem | Repair every named failure, build the mirror, then rerun doctor. |
| `doctor: workbench {dir} {engine} mirror STALE: {problems} — rebuilt by engine-sync {engine} build {dir} once the failures are fixed` | warning | Rebuildable outputs accompany failures; fix those failures before building. |
| `doctor: workbench {dir} {engine} mirror BROKEN: {err}` | failure | Repair the named compiler input and rebuild. |
| `doctor: workbench discovery FAILED: {WalkError text} — whether more workbenches exist there is UNKNOWN` | failure | Restore access to the path and rerun discovery. |
| `doctor: workbench UNREADABLE {err}` | failure | Repair the managed-root lookup path and rerun doctor. |

## Operator manual and installation

`templates/global/commands/pfm/workbench.md` defines `/pfm:workbench new|adopt|modify|check`; `templates/global/commands/pfm.md` routes workbench requests there. Creation writes the manifest, persona, bench `CLAUDE.md`, and `.claude/settings.json` with `claudeMdExcludes: ["!**/docs/scribe/CLAUDE.md"]` and `autoMemoryEnabled: false`. Adoption keeps the existing prompt and translates effort/harness/name into the manifest before retiring the old launcher.

`pfm install` links each top-level entry in `templates/global/commands/`, so the `pfm/` directory becomes `~/.claude/commands/pfm` beside `~/.claude/commands/pfm.md`. Project-local `/pfm:release` remains in the project's own command directory. Source: `pfm/internal/installer/installer.go` (`wireGlobalCommands`). The refresh map marks the manual curated.
