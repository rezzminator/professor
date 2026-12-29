# Gitter Phase Card — SETUP

Gitter phase card — every core `gitter.md` rule (Remote Publication Boundary, Scoped-commit discipline, BANNED commands, commit convention) binds here.

Creates the worktree a flight runs in, before its first foreman is dispatched.

## 1. Validate preconditions

- Run `gitter.md` § Sweep before creating anything; the caller's own worktree is excluded.
- Resolve `$RESIDUE` (`gitter.md` § Pipeline context) and `mkdir -p` it.
- Confirm no leftover worktree: `~/.claude/scripts/worktree.sh list $PIPELINE`. If it exists, warn and stop — never overwrite.
- **Uncommitted changes on main** — handle per the orchestrator's `CarryWIP` directive (`commit` | `leave`, default `leave`). Run only when `git status --porcelain` is non-empty:
  - `commit` — commit the WIP paths the brief names (untracked included) so the branch inherits them as a shared ancestor, per core § Scoped-commit discipline; a brief naming no paths gets `leave`, reported:

    ```bash
    git add -- <named paths>
    git status --porcelain  # verify the named paths are staged
    printf '%s\n' "chore(wip): carry into pipeline/$PIPELINE" | git commit -F - -- <named paths>
    git show --stat HEAD    # verify the commit holds ONLY the named paths
    ```

  - `leave` — leave main's WIP exactly in place, NO stash: `git worktree add` cuts the branch from the COMMITTED ref, so a dirty main never blocks or contaminates worktree creation. A stash+pop window makes live-lane ledgers vanish from sibling readers mid-window, and an aborted phase orphans the stash; a live flight's residue dir is never stashed.
- **Orphan check** — a `pre-pipeline stash: *` entry in `git stash list` is an ABORTED prior SETUP's orphan: stop and report it before any new work (never stack a second; gitter.md § Aborted phase).

## 2. Create worktree

```bash
~/.claude/scripts/worktree.sh create $PIPELINE
```

By `.claude/scripts/worktree.conf`: creates branch `pipeline/$PIPELINE` from `main`, checks out the full repo at `.worktrees/$PIPELINE/`, initializes any submodule projects (`git worktree add` leaves submodule dirs empty; a `WARN submodule` line names one its remote could not serve), copies each `env` file, runs each `install` line, allocates ports, writes `.env.ports`. Then init the audit trail (`$WORKTREE/.checkpoint.json` logs which agent did what; gitignored, archived at MERGE):

```bash
bash .claude/scripts/checkpoint.sh init "$WORKTREE" "$PIPELINE"
```

## 3. Record port assignments

Read `$WORKTREE/.env.ports` and write `ports.md` into the brief-named residue dir (`$RESIDUE`) from the template in `gitter-history.md` § ports.md Template (`> Author: gitter` byline, per-roster-project + test-infra port table, proxy + port-less notes).

Confirm per template.
