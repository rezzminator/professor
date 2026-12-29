---
# professor: SOURCE TEMPLATE — edit here for a framework change (routes through the `pcm` agent); project-scaffold customization belongs in its installed local source; engine mirrors are never hand-edited.
name: housekeeping
description: Clears stale worktrees, branches, stashes — `/housekeeping [repo]`, or asks like "are these worktrees stale", "clean up old branches", "housekeeping time". Returns a state and evidence row per item, what stayed and why, recovery lines.
argument-hint: "[repo]"
---

# Housekeeping

Repository: $ARGUMENTS — with none, the main checkout of the current one. This chat only reads; every git write goes to `gitter`.

## 1. Inventory

One read-only shell call gathers:

- `{base}`: `develop` where it exists, else the remote default branch (`git symbolic-ref --short refs/remotes/origin/HEAD`)
- every linked worktree (`git worktree list --porcelain`): branch, tip, ahead and behind `{base}`, dirty count, last commit age and subject; for a `locked {reason}` record, include that reason and the lock file's age (mtime of `{common-git-dir}/worktrees/{id}/locked`, resolved with `git -C {path} rev-parse --git-path locked`, not an assumed worktree basename). A missing or unreadable lock file reports an inventory error, not an unlocked worktree
- local branches `git branch --no-merged {base}`, and the remote branch of each
- `git stash list`, each entry with `git stash show --include-untracked --stat`

`{base}`, the release branch and branches sharing no history with `{base}` (`gh-pages`-like) are not work branches: list them under left alone.

## 2. Classify

Every worktree and branch is one of:

- KEPT: a locked worktree, with its porcelain lock reason and lock-file age. Leave it and its branch alone unless the user rules it done; that ruling sends gitter to unlock it before the normal § 3–4 proof and removal. Age alone never overrides a lock.
- LANDED: the gitter sweep's exact criterion — `{base}`'s reflog has a subject starting literally `merge {branch}: `, its tip is an ancestor of `{base}`, and `status --porcelain` is empty. Match the subject with an anchored literal prefix, not a branch-name regex.
- MERGED: its tip is an ancestor of `{base}` (`git merge-base --is-ancestor`), but it lacks the full LANDED proof; manual housekeeping may inspect it, automatic gitter sweeps leave it alone.
- TRANSPLANTED: a squash or rebase put its change on `{base}` under another hash. `git cherry` reports a squash as `+`, so a same-subject commit on `{base}` is the lead, never the proof. The proof: `git diff --stat {tip} {landing} -- {files the branch touched}` shows only what the landing refined, and every test the branch has and `{base}` lacks at that path is found on `{base}` by name (`git grep -n "{TestName}" {base}`). A test found nowhere makes it WAITING.
- WAITING: any other work not on `{base}`.

A worktree's dirty files are compared with `{base}` byte for byte (`git show {base}:{f} | cmp -s - {f}`), each one same, older (the diff shows `{base}` holding the newer lines) or new. A new hunk makes the worktree WAITING unless `{base}` covers its behaviour another way, named in one line.

## 3. Submodule guard

A worktree holding initialised submodules is removable only when, per submodule (`git -C {worktree} submodule foreach`): its status is clean or only `D` entries (a half-populated checkout holds no edits), and its HEAD is in the main checkout's copy (`git -C {repo}/{path} cat-file -e {sha}`) or on its remote (`git branch -r --contains {sha}`). A modification, an untracked file or a HEAD found nowhere makes it WAITING.

## 4. Remove through gitter

One `gitter` dispatch carries every local removal. Per item: the path, the branch, the tip to re-verify (a moved tip stops that item), the evidence line, and the command:

- the removal: `cd {repo} && ~/.claude/scripts/worktree.sh remove {name}` only when `{repo}` has `.claude/scripts/worktree.conf` without `worktrees = off` and the physical path is exactly `{repo}/.worktrees/{name}` (one direct child; it frees ports, tears the stack down and judges submodules), with `--discard`, which the settings must allow (`discard = on`), named only for dirty files classified same or older; a repository tracking its own `.claude/scripts/worktree.sh` instead runs that one; every other path uses `git worktree remove {path}` without port or stack teardown, with `--force` named only for those files or submodules § 3 cleared
- `git -c branch.{branch}.remote=none branch -d {branch}` for MERGED or LANDED, the override because `-d` judges a pushed branch by its upstream, which it equals; `git branch -D` for TRANSPLANTED, its landing commit named; a KEPT item enters this dispatch only after the user's done ruling, with `git worktree unlock {path}` before removal
- `git worktree prune` last

Out of scope in that brief: pushes, remote branches but a removed LANDED one's own copy, stashes, `{base}` and the main checkout's untracked files. A refusal `gitter` returns is traced to its cause; a cause the evidence clears goes back with that evidence, any other cause makes the item WAITING.

## 5. Remote branches and stashes

Both are listed for the user before anything happens: a remote branch with its tip matched to the removed local tip, a stash with its branch, message and `--stat`. Each runs only on the user's answer.

- A remote delete: `gitter` gets it with the user's ask quoted from their current message. When `gitter` still refuses, give the user the line to run from their own prompt: `! git push origin --delete {branch} && git fetch --prune origin`.
- A dropped stash's report carries its recovery line, `git stash store -m '{message}' {sha}`, the sha taken from `gitter`'s `Dropped … ({sha})` output.

## 6. WAITING work

WAITING work stays. Report what it holds and what finishing it takes; when the user asked for the work to be done, dispatch the foreman tier its difficulty calls for with the branch, the worktree and what is left.

## Report

- a table: item · state · evidence (landing commit, file comparison, where moved tests live)
- what was left alone, and why
- recovery lines for dropped stashes
- the final `git worktree list`, `git branch --list` and `git stash list`, read by this chat, never relayed from `gitter`
