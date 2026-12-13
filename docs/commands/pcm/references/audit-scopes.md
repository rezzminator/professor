# PCM audit — per-scope deep checks

Loaded by the `pcm` agent's `audit`: it reads this file when composing fan-out briefs; each agent's brief carries its scope's section below (adapted per the brief template in the `pcm` agent § Audit). Read-only checks — report `PASS/FAIL/WARN`, never fix.

## `agents` — Walk every agent file

Files: `.claude/agents/*.md`

- **Frontmatter validity:** every agent has `name`, `description`, `tools` — all non-empty, YAML parses cleanly
- **Path references:** extract every file path in each agent body → verify each exists on disk
- **Delegation chains:** if agent says "spawn", "Read and follow", or references another agent → verify target exists
- **Gitter monopoly:** grep ALL agents for `git add`, `git commit`, `git push`, `git checkout`, `git merge` → ONLY `gitter.md` should contain these
- **Size limit:** no agent file >15KB
- **Inventory sync:** agent rosters match a live `ls` of every agents dir (enumerate — never recall a number)
- **Frontmatter ↔ behavior:** `tools` field lists tools the agent actually uses in its instructions

## `commands` — Walk every command file

Files: `.claude/commands/**/*.md`

- **Agent references:** every agent name/path referenced in the command → verify agent file exists
- **Doc path references:** every `$CDOCS`, `$REFS`, `docs/` path → verify target exists on disk
- **Subcommand structure:** if command defines subcommands via table/args, verify each is handled in the body
- **Size limit:** no command file >35KB
- **Registry coverage:** every command carries `name:` + `description:` frontmatter — the routing signal the harness injects — and the `description:` matches what the command body actually handles and names every subcommand/mode/flag the body defines (`/law:description`); `disable-model-invocation: true` only on user-triggered-by-design commands

## `skills` — Walk every SKILL.md

Files: every SKILL.md under `.claude/` (`find .claude -name 'SKILL.md'` — includes command-embedded skills)

- **Structure:** SKILL.md exists in each skill dir, has identifiable trigger patterns
- **Skill registration:** every skill dir under `.claude/skills/` has a `description` frontmatter (auto-surfaced in the available-skills list) that names every mode/trigger the body defines

## `templates` — Walk the shipped product

Files: `templates/**`, `docs/{SETUP,PLACEHOLDERS,RELEASE}.md`, `templates/refresh-map.json`, root `README.md`

This is the scope with adopters downstream of it — a FAIL here ships.

- **Internal reference resolution:** every template referencing another template, agent, command, script, or reference card → the target exists under `templates/` (a pointer that only resolves in the source project is a broken install)
- **Return tokens ↔ their writers:** every token a `flights:*` agent's `description:` returns (`DONE`, `PARTIAL`, `PASS`, `FIXED`, `FAIL`) is one its body's § Return writes (`plugins/flights/plugins/flights/agents/*.md`)
- **Placeholder integrity:** every `{TOKEN}` in a template is registered in `PLACEHOLDERS.md`; every registered token is used or knowingly retired; no template carries a source-project value where a token belongs
- **SETUP coverage:** every file under `templates/` has a write step in `SETUP.md`; every path `SETUP.md` writes has a template
- **Cast consistency:** `README.md` agent/command/skill lists match a live `ls` of `templates/project/agents/` and `templates/project/commands/`
- **Refresh map:** every mapped template's live source path is stated; UNMAPPED templates are named (`refresh-scope.sh scan` is the mechanical check — run it and report its output verbatim, including whether it ran at all)
- **Leak sweep:** `scripts/leak-check.sh --files <changed templates>` — brand, PII, machine-absolute paths. Report the command's own exit status; a check that did not run is never a PASS
- **Size limits:** no command template >35KB, no agent template >15KB

## `scripts` — Walk each script

Files: `.claude/scripts/*.{sh,mjs}`

- **Existence & permissions:** each script exists and is executable (`+x`)
- **Referential integrity:** grep agents/commands for each script name → paths used to call it are correct
- **Safety headers:** `set -euo pipefail` present at top of every bash `.sh` — named exception: the fail-open hook `format-md.sh` runs `set -uo pipefail` by design
- **No hardcoded paths:** no absolute paths or project-specific paths that should be variables

## `structure` — Walk repo skeleton

Files: project dirs, CLAUDE.md files, permanent docs, lock files

- **Project dirs:** every roster project named in root `CLAUDE.md` and `.claude/scripts/dev.sh` exists on disk, and every project dir on disk is named in both
- **Permanent docs:** `docs/commands/` exists with the reference dirs its commands name
- **Stale names:** grep `CLAUDE.md`, agents, and commands for old/renamed project names or typos
- **Manifests:** each roster project's manifest is present (`pfm/go.mod`) and its stack description in `CLAUDE.md` matches it
- **Install state:** `.professor/{VERSION,manifest.json}` exist and `VERSION` agrees with the root `VERSION` file
- **Codex mirror:** `engine-sync codex check .` exits 0 — report its output verbatim; a non-zero exit names each generated Codex artifact (AGENTS.md, `.codex/`, `$HOME/.codex/`) that is MISSING, STALE, ORPHANed, or CONFLICTing with an unmarked file

## `cross-refs` — The glue between domains

Catches what no single-domain audit can see. Reads across ALL domains simultaneously.

- **Agent counts ↔ reality:** a live `ls` of every agents dir → matches the `pcm` agent's rule that rosters are discovered (where to `ls`, never a recalled count); root `CLAUDE.md` carries no agent roster — each agent's `description:` is its entry
- **Command count ↔ reality:** every `.claude/commands/*.md` carries `name:` + `description:` frontmatter (the harness registry)
- **Skill count ↔ reality:** every dir in `ls .claude/skills/` has valid SKILL.md frontmatter
- **Frontmatter validity:** every agent has non-empty `name`/`description`/`tools`; root agent `name` matches its `subagent_type` registry entry
- **Orientation files:** `/law:claude-md check` over `CLAUDE.md` and `pfm/CLAUDE.md` — each verdict line verbatim; a REJECTED or UNREAD file is a FAIL
- **Invariant spot-check:** sample 3 critical invariants from the `pcm` agent § Critical invariants → verify they hold in the actual files
- **Co-loaded duplication sweep:** the same rule stated in two co-loaded files (pcm.md ↔ root CLAUDE.md ↔ `/law:prompt`; child CLAUDE.md ↔ root; a command ↔ its reference cards) — each rule lives in exactly ONE canonical home, others carry at most a pointer (`/law:prompt` anti-patterns 3 & 11)
- **Claims ↔ code:** spot-check factual claims (paths, mechanisms, configs, counts) in root + child CLAUDE.md against the code — a claim wrong in the reassuring direction is CRITICAL, never INFO

## `conflicts` — Read each situation's files together

Files: `CLAUDE.md`, `pfm/CLAUDE.md`, `.claude/{agents,commands,rules,skills}/**`, `templates/global/{agents,commands,rules,skills}/**` (this host's machine-global set), `plugins/flights/plugins/flights/rules/`; every manual, card or doc those files tell an agent to read

- **Situations:** enumerate the situations an agent meets (the main chat at each command, each agent at its spawn, each manual's reader) and, per situation, the files it loads
- **Meaning conflicts:** read each situation's files together as that agent; two telling it different things in the same situation (a field required in one, forbidden in another; a step one demands, another skips; two owners of one file) → `FAIL: {situation} — {path:line} says X; {path:line} says Y`
- **Coverage:** name every situation read; a situation with a file left unread is a WARN, never a PASS
