# Professor — the discipline layer for Claude Code

This repo is the framework, not an app that uses it: everything under `templates/` is shipped source, one clone away from an adopter's live agent prompts, so every prompt line is production code.

Where Vocabulary or Runtime disagrees with the code on a path, command or convention, follow the code and name each mismatch in your reply; `# Rules` binds regardless.

# Vocabulary

- machine-global tier: files symlinked into `~/.claude/{agents,commands,rules,scripts,skills}` by `pfm install`, except `templates/global/codex/config.toml` (Codex defaults merged into each Codex home, existing keys winning), `templates/global/engine-sync.json` (policy, rendered with this host's targets into `~/.claude/engine-sync.json`), `templates/global/pcm/` (the global `pcm`'s references, read via its link), `templates/global/plugin-ci/` (workflows each plugin copies) and `templates/global/retired.json` (the lists every retirement step and the `RETIRED-NAME` scan read from the clone); a `from:` declaration renders into `templates/generated/agents/`, the fence gate holding it equal to a fresh render · `templates/global/`, `templates/generated/README.md`
- project tier: templates `pfm init` scaffolds into an adopter once and pins in `{adopter}/.professor/baseline.json`; the adopter's local file is the truth, and pfm never rewrites it after init · `templates/project/`
- project-tier update: the adopter's session ports what `pfm doctor --project-updates` reports, keeping its own edits, closing every row with a `pfm update` verb until the report ends `clean` · `pfm/internal/professor/`, `pfm/internal/update/`, rows and verbs `templates/global/commands/pfm.md`
- host update: this host's pfm build, `pfm install` and plugin repoint, never the project-tier update · `.claude/commands/pfm/update.md`
- placeholder: the registered token for a project-specific value in a template · `docs/PLACEHOLDERS.md`
- spec: the adopter install interview and generation law · `docs/SETUP.md`
- design docs: one directory per family, indexed by its `_index.md` · `docs/design/{family}/`
- refresh: `pcm`'s pass re-deriving `templates/project/**` from a live project, on request, detached from the release · `$CDOCS/pcm/$REFS/refresh.md`, `templates/refresh-map.json`, `scripts/refresh-scope.sh`, `scripts/genericize.sh`
- public face: the files a visitor or adopter reads first · `README.md`, `INSTALL.md`, `CHANGELOG.md`, `VERSION`, `releases/v{X.Y.Z}.md`
- leak gate: the `pre-push` identifying-content scan · `scripts/leak-check.sh`, `.githooks/pre-push`
- pfm: the fleet engine, Go · `pfm/cmd/pfm/`, `pfm/internal/` · child `pfm/CLAUDE.md`
- fleet prompt: the main chat's system layer per engine, tracked at `pfm/harness-prompts/generated/{engine}.md`; sub-agents never receive it, so the dispatch law lives under § Rules · generated from `pfm/harness-prompts/` by `pfm install`
- host assets: files `pfm install` stages onto the host, owned here alone · `pfm/internal/installer/assets/`
- harvester: standalone web and document harvester over a pinned Python conversion sidecar · `plugins/harvester/`
- flights: foreman tiers and lander that build and land work, their `{scout|review|wait-4-min}` tools, tracer, its tracetree kit and manual, reviewer, meter `/flights:doctor`, persona and life-cycle rule (the `open-flights` tool's description) · `plugins/flights/plugins/flights/{agents,commands,hooks,skills,rules}/` · design `docs/design/flights/`
- flights code rule: how code and tests are written, what code logs; held, after `persona.md`, by foremen and lander; other loops open the file · `plugins/flights/plugins/flights/agent-rules/code.md`
- laws: the `/law:{x}` commands, the rule set every prompt and orientation-file edit but a line fix loads before writing its subject; `/design:{x}` returns a design document · `templates/global/commands/law/`, `templates/global/commands/design/` · design `docs/design/law/`
- fence: the shared `pfm-dev` container, own namespaces, HOME and `/tmp` per call, and the `pfm-sim` browser target · `infra/fence/` · design `docs/dev/isolated-dev-foundation.md`
- install record: this repo's pfm install (`VERSION`, `manifest.json`, whose `installed_from.repo` pfm's theme install reads) · `.professor/`
- private overlay: maintainers' private files, listed in `{checkout}/.private/paths`, tracked only by a second repo over it, `{origin}-private`, which the git hooks commit and push to · `.githooks/private-overlay`
- this repo's install: the project tier this repo runs, source of truth for its engine mirrors; machine-global originals reach it only through `~/.claude/` symlinks, never a local copy · `.claude/`
- engine-sync: the single writer of every Claude-derived Codex and OpenCode artifact, a Go binary and Claude plugin; pfm execs it, `pfm install` links it as `~/.local/bin/engine-sync` · `plugins/engine-sync/` · design `docs/design/engine-sync/`
- engine mirrors: `AGENTS.md`, `.codex/**`, `.opencode/**`, untracked, so a fresh clone generates before it checks · generated from `CLAUDE.md` and `.claude/` by engine-sync
- Codex keeper: the one hand-written, tracked file under `.codex/` · `.codex/config.toml`
- marketplace: the plugin listing · `.claude-plugin/marketplace.json`
- plugins: each a git submodule of its own repo on `develop` except the in-tree `plugins/professor/`, shipped in Professor's own release, not every one listed in the marketplace; edits inside a submodule leave this repo's status clean (`ignore = dirty`) · `plugins/{plugin}/`, `.gitmodules`
- omp part: a plugin's extension for omp, entry `omp/index.ts`, may import the plugin's `core/` alone; `pfm install` copies it from the plugin Claude Code has enabled into each omp home's `extensions/` · `plugins/{plugin}/plugins/{plugin}/omp/`
- professor plugin: Professor's own plugin; its mod draws each sub-agent's row through the `AgentRow` ui.render hook from `pfm statusline --agents`; it holds the prompt-cache control and keep-warm (`/cache`, `/keepwarm`); it also ships the MCP server `headless-chrome`, each chat's own throwaway windowless Chrome, downloaded if missing at the first browser call · `plugins/professor/plugins/professor/`
- CI: GitHub Actions; `make release-check` runs release checks locally · `.github/workflows/`, `.claude/rules/ci-workflows.md`, `Makefile`

## Path vars

- `$CDOCS`: `docs/commands`
- `$REFS`: `references`
- `$RESEARCH`: `research`
- `$RESOURCE`: `resource`

# Runtime

## Claude

- `CLAUDE.md` is the one hand-edited orientation file; `AGENTS.md` is compiled from it, never a symlink; each engine's adapter translates mechanics, never identity or protocol.
- Every `.claude/agents/*.md` role compiles for Codex and OpenCode.
- Saving a machine-global template is the deploy (symlink-live); on this host `~/.professor` is this checkout.
- The engine-sync plugin's Stop hook recompiles and checks both mirrors; after a Bash-driven write: `engine-sync codex build . && engine-sync codex check .` then `engine-sync opencode build . && engine-sync opencode doctor .`

## Codex

- Reads `AGENTS.md`, whose § Codex adapter comes from `.claude/engine-sync.json` (`codex.rootAdapter`), and `.codex/`.
- A role is a `.toml` twin `pfm install` (through `engine-sync global`, or `engine-sync codex agents`) writes as a marker-owned regular file (Codex refuses a symlink) into each Codex home's agent directory.

## OpenCode

- Reads the same `AGENTS.md` (preferred over `CLAUDE.md`) plus `.opencode/`: `agent/*.md`, flat `/name` commands, skill links, and `opencode.jsonc` pinning the Git-write denies.

## Local

- On the host, `.claude/scripts/dev.sh {status|install|build|typecheck} {templates|pfm}` and pfm's untagged `go test`, its unit tier inside the unit net, run in place; `{verify|test|cover|all|gate}` re-run as `dev.sh iso …`; a tagged binary re-runs in the fence, or refuses without one · `pfm/internal/testjail/`
- Scratch lives in the session scratchpad when one is given, else `/tmp/{project}/{purpose}/`: `{project}` is this repo's directory name minus any leading dot (`.professor` → `professor`), never hardcoded.
- One scratch subdirectory per purpose, owned by its protocol (`/tmp/{project}/{test|fence|journey}/`); a run never dirties the checkout outside its ignored `tmp` folder, `test.sh`'s formatting excepted: the journey's profiles in `{checkout}/tmp/journey/`, a clone-installed pfm's logs in `{clone}/tmp/logs/pfm/`; a scratch path named to anyone is absolute.

## Fence

- `.claude/scripts/dev.sh iso {install|build|typecheck|verify|test|cover|all|status|e2e|shell} [project]`, `iso gate` or `iso {run|sim} {command…}` runs in the fence against the invoking checkout (the main one or `.worktrees/{flight}/`), mounted read-only; needs a reachable docker daemon.
- Tests: `.claude/scripts/test.sh` for what the branch changed, `.claude/scripts/test.sh <path>[::<selector>]…` for one file or test, `.claude/scripts/test.sh --full` for everything; it runs here, or on GitHub's runners when this machine is overloaded (named paths always here); exit 3 = still running, type it again.
- The marked `INSTALL.md` blocks and the install and update path: `PFM_FENCE_NET=shared .claude/scripts/dev.sh iso run 'bash scripts/fresh-install-test.sh'`.
- `bash infra/fence/journey/run.sh --ci-linux|--ci-mac` runs that OS's journey and installer e2e jobs on CI from a temporary branch on origin; who and when: `.claude/rules/journey-ci-publication.md`.
- On the host, a plugin's `make check` takes `LEAK_TERMS={absolute path to Professor's main checkout}/scripts/leak-terms.txt`: untracked, so absent in a worktree.

## CI

- `.github/workflows/ci.yml` runs on a pull request into `main`: `gate ({unit|e2e|race|mirrors|rest})`, the fence gate's steps sliced by `PFM_GATE_ONLY`/`PFM_GATE_SKIP`, run natively; `macos ({unit|e2e})`; `journey ({linux|macos})`, pfm's end-to-end suite; `fresh-install ({ubuntu-latest|macos-15})`; `build`; `scan` (the HOL scan, `scripts/check-plugin-workflows.py`, `make plugin-check` with its `scripts/check-plugin-{prompts|install}.py`); `release` (`make release`).
- Its `ci` job fails unless every other job succeeded and is `main`'s only required status check.
- `ci.yml` also runs on `workflow_dispatch` from any branch: `gh workflow run ci.yml --ref {branch} -f exclude='{jobs}'` skips the named jobs (macOS alone: `gate journey fresh-install build scan release`), and `-f only='{job or entry},…'` runs just the named jobs and matrix entries (`journey (linux),gate (e2e)`); no workflow runs on a push.
- `.github/workflows/publish.yml` runs only when a pull request into `main` closes: on a merge, `publish` tags `v{VERSION}` on the merge commit and creates the GitHub release, which `verify` checks.

## Host

- The host mirror build is `make -C pfm host-install`.

# Rules

## Publication (this repo's sacred ground)

- **Every commit is pushed at once, unasked, by `worktree.sh` or `gitter`; no tag, release or push to `main` without an explicit request in the current turn.** A finished task, a green build, a "finish it" or a release document is NEVER that request.
- **`main` is release-only:** all work lands on `develop`; `main` moves only when `/pfm:release` merges the release PR from `release/v{X.Y.Z}` into `main` (gitter Phase RELEASE) — GitHub's ruleset refuses every other route; the merge tags the release, and no tag is pushed by hand · guard `.githooks/pre-push`
- **Nothing identifying ships:** no source-project brand, user PII, client domain content or machine-absolute path (`/home/…`, `/Users/…`) in any tracked file; write it clean the first time · guard `scripts/leak-check.sh`, run by `.githooks/pre-push`
- **A private overlay file is NEVER `git add`ed to this repo;** delete one with `.private/sync.sh rm {path}`: a missing file is restored · guard `.githooks/pre-push`
- **Template example values are invented placeholders**, NEVER mined from a live private repo.
- **Version discipline:** `VERSION`, `CHANGELOG.md`, `releases/v{X.Y.Z}.md` and the tag MUST agree; between releases `develop`'s `VERSION` is the next `{X.Y.Z}-alpha`; `/pfm:release` owns the sequence.
- **Release notes are NEVER written during development:** `/pfm:release` derives them from `develop`'s diff against `main` and its commit messages.

## Dispatch

Tiers and effort live in the fleet prompt's § Model Selection; the cast and each agent's pinned model in `.claude/agents/` frontmatter.

- A dispatch carries all four, unless the agent's description or rule names what to pass instead: the goal in one sentence and the artifact it returns, its shape named; the boundary, in scope and explicitly out; the tier and effort, plus a budget when the task can run away; what its own failure looks like — a dead end, an empty result, a tool that would not run.
- All sibling agents of a round go in one message; agents dispatched and reports received must match; a missing report is a named coverage hole.
- An invariant enforced across layers (Go + shell + prompt): the brief names it and that it spans layers; the builder lists every place that enforces it before the first edit.
- Agent reports are evidence: verify a claim yourself before relaying it.

## Prompt & template code

- Only `pcm` writes `templates/**`; `templates/themes/` goes to `themer`.
- A template is the live source file, verbatim — same structure, mechanics, character and logic; only project-specific values swap for placeholders; prose is never abstracted or genericized.
- One canonical token per concept — never a synonym for a registered placeholder.
- No dangling pointers: grep before you cite; a pointer to a file, agent or command the install lacks is deleted, or its target ships.
- The judge is never the thing being judged: read the artifact from disk, never a verdict asserted in a brief; an empty enumeration is clean only once the enumerator provably ran, and the parent reports which.
- Surgical changes: every changed line traces to the task; fix broken things you hit; remove dead code, references and deps end to end, including `README.md`, `docs/SETUP.md` and `templates/refresh-map.json`.
- No duplication: grep for the existing rule or section and reference it; code and scripts follow the flights code rule.
- Twins move together: a `.claude/**` change any adopter could use lands in its `templates/{project|global}/**` twin in the same pass, the commit message carrying the adopter-facing change; one only this repo wants stays local; unsure → ask.
- Right-size and finish: the simplest thing that works, no speculative abstractions, no stubs or deferred TODOs; where correct and convenient diverge, take correct, even at re-architecting cost.

## Engine code (Go / TS / JS / Python)

- Every `catch` and `if err != nil` logs full context and handles or returns the error.
- Validate at data entry.
- What can fit into one of our plugins goes there, never into pfm: an extension, hook, command or tool for any engine; pfm only installs it.
- Dependency runs one way: pfm and Professor may depend on a plugin; no plugin depends on pfm, Professor or another plugin, engine-sync as a build tool excepted, the professor plugin alone calling pfm.
- Follow the package's existing naming and structure; a new directory or pattern only when the task requires it.

## Process

- Commit only code whose tests pass.
- Code builds and tests run in the fence (§ Fence).
- Fence runs leave the host's `~/.local/bin` and the real `$HOME` untouched; a live config change the user orders is edited in place.
- Before hand-setting a host flag, a user-ordered one too: would a fresh `pfm install` break or block without it? Yes → a pfm default in `pfm/internal/claudelaunch/defaults.json`, `templates/global/codex/config.toml` or `pfm.config.json`'s `herdr` section, mirrored in `example.pfm.config.json`, routed by install or launch, test-held; no → the user's config — a live-file edit is lost on the next machine.
- Once a fenced flight merges, the main chat runs the host mirror build under § Host.
- At every milestone, checkpoint the plan to a file and store the frontier with `handoff_compaction`, which works mid-turn.
- AskUserQuestion is the user's whole screen: context travels inside the question text; each round simpler and more concrete, never a rephrase.

## Testing

- Only a suite you watched run is reported.
- A skipped or filtered suite is a named gap in the report, never a pass.
