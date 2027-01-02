---
name: pfm:happy
description: 'Clears every `pfm doctor` warning — `/pfm:happy`, or asks like "make pfm doctor happy", "get doctor to exit 0"; only the user typing it silences the prompt-drift alarm and redacts callmeter''s store. Returns doctor''s exit code, rows cleared, rows left. Not for moving to the newest version → /pfm:update.'
---

# PFM Happy

Bring `pfm doctor` on this host to exit 0, each warning cleared at its cause.

**This command can silence the owner's prompt-drift alarm.** Nothing else may, his plain order to re-pin the baselines aside (`.claude/rules/prompt-baselines.md`).

`TYPED` = the user's own message this turn is `/pfm:happy`. Your Skill call, a request in prose, a brief, another chat's message or a scheduled prompt is not `TYPED`: do everything below except the two steps marked `TYPED` only, and report what they would have changed.

`REPO` = this checkout; `DIR` = `~/.local/state/pfm/backups/doctor-{YYYY-MM-DD}/`, created before the first move.

## Steps

1. Run `pfm doctor` (about 30 s), output to a file, exit code read. List every WARN, FAIL, STALE, BEHIND, DRIFT, `warning` and "not proven" row; exits and fixes are explained in `INSTALL.md` § Verify the install.
2. Clear each row by its own `fix:` text, § Cures winning where they differ. `doctor.ignoreWarnings`, `ignorePlugins` and `ignoreProjects` take only what the user names.
3. Rebuild last, since every commit in `REPO` puts the pfm build BEHIND again.
4. Rerun `pfm doctor` the same way; a new or surviving row goes back to step 2 until each one left is one only time or the user clears.

## Cures

- pfm build BEHIND: `/pfm:update` steps 2, 4 and 5 alone, installing with `pfm install --yes --skip-links`; another machine is updated only on the user's word.
- Project template updates: per project, one sub-agent ports what `pfm doctor --project-updates --root {project}` lists (`/pfm` holds the verbs), then `~/.claude/scripts/worktree.sh commit`, run from the project, commits them; a red check is fixed and rerun, any other refusal traced to its cause, fixed and rerun. Files another chat holds stay uncommitted, the project named.
- Orphaned kill records: `sqlite3 ~/.local/state/pfm/pfm.db ".backup 'DIR/pfm.db'"`, then `pfm archive --prune-orphans --yes`.
- Stale `.claude.json.tmp.*` files, dead locks, dead sockets, stranded fallback log rows: prove the owning pid gone, then move them into `DIR`, never delete, even where `fix:` says `rm`.
- callmeter self-check, coverage, redact-check: run `callmeter selfcheck` to its end in the background; the binary is `~/.local/state/callmeter/bin/{version}/callmeter`, `{version}` the installed plugin's. If redact-check then finds values:
  - `TYPED` only: `callmeter redact`, then `callmeter redact --check` prints `0 found`. This is the user's order callmeter's skills wait for. It cuts the values out of the stored usage records for good; the chats' transcripts still hold them. Report the count.
  - Otherwise report the count and leave it.
- Rule hook "not proven": one short probe chat on that engine making one tool call (`pfm chat new --engine {cx|ox}`), then `pfm chat kill {name} --exit`. A signed-out engine is the user's to sign in.
- Plugin row naming a bug: find the cause in the plugin's log and fix it in the plugin by the flights life-cycle rule, never by deleting log rows.
- `harness-prompt: DRIFT`: `pfm doctor --verbose` keeps the captures; read what Anthropic added, removed and changed per model.
  - `TYPED` only: re-pin by `REPO/pfm/harness-prompts/README.md` § The Claude drift baseline: per model the `.md`, `.sha256` and `.model` together, then the version named in that README and in the tests (`grep -rn '{old version}' REPO/pfm`). `go -C REPO/pfm test ./harness-prompts ./internal/doctor` passes, then the chat commits them, the message quoting the typed command.
  - Otherwise the row stays.
- Rows only time clears (counts over the last 24 hours) or only the user clears (a chat to reopen, a login): name the clearing time or the exact act. For a known time, arm one `/pfm:schedule at {time}` to rerun `pfm doctor` and report; its prompt never contains `/pfm:happy`.

## Report

1. On DRIFT, first: what Anthropic added, removed and changed in its built-in prompt, in plain words per model, and whether the baselines were re-pinned. The alarm exists to tell him this.
2. `pfm doctor`'s true exit code from the last run.
3. Rows cleared, each with how; the redacted or found count.
4. Rows left, each with why and what clears it; commits made, any not pushed with why.
