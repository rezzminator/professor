# Gitter — History & Large-File Registry

Reference data for gitter. Behavioral merge gotchas live in `gitter-phase-merge.md` § Gotchas (same dir); this file holds query-on-demand reference only. Gitter owns and self-updates both.

## Confirmation Templates

Every gitter phase ends with the matching confirmation, one that committed or merged adding `Pushed: {branch} to {remote}/{branch} ({n} commits)` or `Not pushed: {reason}`:

- **SETUP** — `Worktrees ready. Pipeline: $PIPELINE.\n  Branch: pipeline/$PIPELINE -> $WORKTREE (ports {per-roster-project})`
- **MERGE** — `Merge complete. Pipeline: $PIPELINE.\n  Merged: pipeline/$PIPELINE -> main\n  Worktrees: cleaned up\n  Commit: <short-hash>`
- **DOCS-COMMIT** — `Docs committed. Pipeline: $PIPELINE.\n  Docs: {committed paths | no changes | none named: {git status --short list}}\n  Archive entries unmoved: {entries or none}`
- **COMMIT** — `Committed.` (+ both commit hashes when a doc commit was made too)
- **WORKTREE-CHECKPOINT** — `Checkpoint T{n}: {sha} on pipeline/$PIPELINE.`
- **SYNC** — `Synced main -> pipeline/$PIPELINE. Merged: {files}. Conflicts resolved: {files or none}.`
- **PUSH** — `Pushed. Here's what went up:\n  Commit: <short-hash>\n  Message: "$MESSAGE"`
- **PULL** — `Pulled. Up to date with origin/main.`

## ports.md Template

SETUP writes `ports.md` into the brief-named residue dir from `$WORKTREE/.env.ports` using this exact template — one row per roster project (a project with no HTTP port shows `—`), plus one row per pipeline-isolated test-infra service. `alloc-ports.sh` allocates the whole set per pipeline, so sibling worktrees never collide:

```markdown
> Author: gitter

# Port Assignments — $PIPELINE

| Service          | Port                | Worktree Path                |
| ---------------- | ------------------- | ---------------------------- |
| {PROJECT_ROLE}   | {port or —}         | $WORKTREE/{project}          |
| Test {DATABASE}  | {db_test_port}      | pipeline-isolated test infra |
| Test {QUEUE}     | {queue_test_port}   | pipeline-isolated test infra |

{Note any dev-server proxy routing, and any project whose port status is not obvious — a pure queue consumer with no HTTP port, or a consumer that also serves one endpoint and so carries a real port.} Test-infra ports are pipeline-isolated and used only during `/test` runs.
```

## Pre-Migration History (optional — fill in from your own repo)

If your repo has a history discontinuity (e.g. a submodule → monorepo migration), record how to reach pre-discontinuity history here — otherwise delete this section. Example:

```bash
git log --all -- {project}/          # history across the boundary
git blame {project}/{file}           # works through the merge boundary
```

## Large Files in Git History (optional — fill in from your own repo)

Candidates for a future `git filter-repo` / BFG pass if repo size becomes a problem. Seed the table from your repo, or delete this section.

| File | Size | Location | Introduced | Purpose |
| ------------------- | ---- | --------- | ---------- | ------- |
| {path/to/large.bin} | {MB} | {project} | {when} | {why} |

**To nuke from history later** (if migrating to LFS or removing):

```bash
git filter-repo --path {path/to/large-dir/} --invert-paths
```
