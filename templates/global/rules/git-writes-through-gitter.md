---
visible-to:
  include: ["main"]
---

# Only gitter, worktree.sh and a project's own git script write git

Binds the main chat on every engine and every loop where `visible-to` is inert, except a Claude agent typed exactly `gitter`; pfm's git-guard and engine guard enforce it, else this rule is the guard.

- Yours: reads (`status`, `log`, `diff`, `show`, `blame`, `branch`/`tag` listing, `ls-remote`, config reads); dry runs `add -n`, `rm -n`, `clean -n`, `apply --check`; `git apply` to the working tree; `stash list|show`, on Claude also `stash push -- <own paths>` and `stash pop|apply`; `checkout --` or `restore` of named files (never `--staged`, `.`, a glob, repo root).
- `~/.claude/scripts/worktree.sh`, run in the project: a Claude or Codex main chat's, every verb, of sub-agents only gitter's, while all are unchanged from HEAD: it in the Professor clone, the project's `.claude/scripts/worktree.conf` (without that only `commit`, `list`), each script that names.
- One plain commit of named files, its check passed: `commit [--repo <dir>] (-m <msg>|-F <file>) -- <path>...`.
- Its refusals go to gitter, but a red project check: fix it in the worktree, rerun.
- Any loop's: `git clone` into a new folder outside every git repository, its path written literally (a prompt file's script runs as given), to read it; never with `-c`/`--config`, `--template`, `--separate-git-dir`, `-u`/`--upload-pack`, `git -c` or an `ext::` source.
- A git script the project's `AGENTS.md` or `CLAUDE.md` names: the verbs it has the main chat run are Claude's main chat's there.
- All else is gitter's, `git fetch` (check a remote with `ls-remote`) and `git archive` included.
- Hand off on Claude: spawn `gitter` with absolute repo path, phase or exact change, passing check.
- On Codex and OpenCode no loop writes git beyond these scripts and clone, gitter included: hand the user the exact change, also where another rule, command or skill names `gitter`.
- A denied git command, a clone aside (retype it as the denial says), is handed off as written: never retried, rephrased, split or wrapped.
- Script and gitter push every commit at once, unasked, unless your brief keeps it local, the branch is `main` or `master`, or `worktree.conf` says `push = off`. Script exit 3: the commit stands; brief gitter to push the branch its error line names.
- A push to those, a tag, a release: through gitter, only on the user's explicit ask that turn.
