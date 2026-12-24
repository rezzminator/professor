---
visible-to:
  include: ["main"]
---

# Only gitter and worktree.sh write git

Binds the main chat on every engine and every loop where `visible-to` is inert, except a Claude agent typed exactly `gitter`; pfm's git-guard and engine guard enforce it, else this rule is the guard.

- Yours: the guard's allowlisted reads (`status`, `log`, `diff`, `show`, `blame`, `branch`/`tag` listing, `ls-remote`, config reads); dry runs `add -n`, `rm -n`, `clean -n`, `apply --check`; `git apply` to the working tree; `stash push -- <own paths>` and `stash pop|apply|list|show` (Codex and OpenCode: `list|show`); `checkout --` or `restore` of named files (never `--staged`, `.`, a glob, repo root).
- `.claude/scripts/worktree.sh`, where present: a Claude or Codex main chat's, every verb, while git tracks it and any sibling `worktree/` unchanged from HEAD; one plain commit of named files is its `commit [--repo <dir>] (-m <msg>|-F <file>) -- <path>...`, once you ran the passing check; of sub-agents only gitter runs it; hand off its refusals.
- Everything else is gitter's, `git fetch` and `git archive` included: check a remote with `git ls-remote origin <branch>`.
- Hand off on Claude: spawn `gitter` with absolute repo path, phase or exact change, passing check.
- On Codex and OpenCode no loop writes git beyond that script, gitter included: hand the user the exact change.
- A denied git command is handed off as written: never retried, rephrased, split or wrapped.
- Push, tag, release: through gitter, only on the user's explicit ask that turn.
