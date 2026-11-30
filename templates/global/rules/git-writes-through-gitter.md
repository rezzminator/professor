---
visible-to:
  include: ["main"]
---

# Only Claude's gitter writes git

Binds the main chat on every engine, and every loop where `visible-to` is inert, except a Claude agent typed exactly `gitter`; git-guard (Claude) and pfm's engine guard (Codex, OpenCode) enforce it; without either, this rule is the guard.

- Yours: the guard's allowlisted reads (`status`, `log`, `diff`, `show`, `blame`, `branch`/`tag` listing, `ls-remote`, config reads); dry runs `add -n`, `rm -n`, `clean -n`, `apply --check`; `git apply` to the working tree; `stash push -- <own paths>` and `stash pop|apply|list|show` (Codex and OpenCode: `list|show`); `checkout --` or `restore` of named files (never `--staged`, `.`, a glob or the repo root).
- `.claude/scripts/worktree.sh`, where present: a Claude main chat's alone, every verb its header declares, while git tracks it and any sibling `worktree/` unchanged from HEAD; no sub-agent but gitter runs it; every refusal goes to gitter.
- Everything else is gitter's, `git fetch` included: check a remote with `git ls-remote origin <branch>`.
- Hand off on Claude: spawn `gitter` with the absolute repo path, its phase or the exact change, and the check that passed.
- On Codex and OpenCode no loop writes git, gitter included: hand the exact change to the user.
- A denied git command goes to its hand-off as written: never retried, rephrased, split or wrapped.
- Push, tag and release run only on the user's explicit ask in the current turn, through gitter.
