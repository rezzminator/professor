# Gitter Phase Card — PUSH

Gitter phase card — every core `gitter.md` rule (Remote Publication Boundary, Scoped-commit discipline, BANNED commands, commit convention) binds here.

A `Phase: PUSH` brief runs every step; a phase whose commit still needs its push runs § 4 alone. Orchestrator may provide `$MESSAGE`.

**Hard gate:** a push core § Remote Publication Boundary never makes unasked needs the brief naming it; without one, stop with that section's line.

## 1. Survey changes

`PUSH_BRANCH` = the branch the brief names, else the one that moved; `PUSH_REMOTE` = its upstream remote, else `origin`; `PUSH_REF` = `refs/heads/$PUSH_BRANCH:refs/heads/$PUSH_BRANCH`. A repository with no remote skips the comparison below and § 4: `Not pushed: no remote`.

```bash
git status --short
known=$(git rev-parse -q --verify "refs/remotes/$PUSH_REMOTE/$PUSH_BRANCH")  # empty = never pushed
git rev-list --count "$PUSH_BRANCH" --not ${known:---remotes="$PUSH_REMOTE"}
git log --oneline -30 "$PUSH_BRANCH" --not ${known:---remotes="$PUSH_REMOTE"}
```

An optional `.professor` repository is applicable only when `.professor/.git` exists and its reported top-level is `.professor` itself, not the parent. Inspect its current branch/upstream; report failed probes as errors. Set `PROFESSOR_REMOTE` and `PROFESSOR_REF` by the same rules, the ref verified against its actual branch. A detached HEAD stops its push. An ordinary `.professor` directory is not another repository.

If clean and every applicable target was pushed before (`known` set) and lacks no commit: "Nothing to push — working tree is clean and in sync with its push targets." Stop.

## 2. Review for dangerous files

If any of these appear staged and aren't gitignored, warn and skip them:

- Secrets: `.env.local`, `.env.test`, `.env`
- Private keys: `*.pem`, `*.key`, `*.cert`
- Cloud credentials: `credentials.json`, `serviceaccount*.json`
- Dependencies: `node_modules/`, `__pycache__/`, `.venv/`
- Junk/logs: `.DS_Store`, `*.log`
- Build artifacts: `dist/`, `build/`, `.next/`, `.expo/`

## 3. Commit

If no `$MESSAGE` provided, generate one from `git diff --stat` (format `<type>: <concise description>`). On `main` — follow core § Scoped-commit discipline: stage only the named files (never `-A`, never the dangerous patterns above), verify they are staged, commit them by pathspec so anything else staged stays out, verify the commit:

```bash
git add <explicit files>  # only intended paths; NEVER -A — dangerous files stay out
git status --porcelain    # verify the intended paths are staged
git diff --cached --quiet -- <explicit files> || { printf '%s\n' "$MESSAGE" | git commit -F - -- <explicit files>; git show --stat HEAD; }
```

## 4. Push

Variables per § 1. If the parent tracks `.professor` as a gitlink, that repository's remote must hold the referenced commit first: push it there, and when that push may not or cannot go, the parent is not pushed: name the repository and commit. `-u` on a branch with no upstream; never `--no-verify`. On any push failure, release the lock. Non-fast-forward: fetch, merge the remote branch (core § Conflicts), run this block again, which takes the lock again; any other refusal leaves the commit standing: report git's or the hook's reason.

```bash
bash .claude/scripts/git-lock.sh acquire "push" || exit 1  # MERGE holds its own lock: it skips both lock lines; busy = another's lock: nothing pushed or released
pin=$(git ls-files -s -- .professor | awk '$1 == 160000 { print $2 }')
if [ -e .professor/.git ] && [ -n "${PROFESSOR_REMOTE:-}" ]; then
  git -C .professor push $(git -C .professor rev-parse -q --verify '@{upstream}' >/dev/null || echo -u) "$PROFESSOR_REMOTE" "$PROFESSOR_REF"
fi &&
if [ -n "$pin" ] && ! { git -C .professor fetch -q --prune && [ -n "$(git -C .professor branch -r --contains "$pin")" ]; }; then
  echo "Not pushed: .professor at $pin is not on its remote"
else
  git push $(git rev-parse -q --verify "$PUSH_BRANCH@{upstream}" >/dev/null || echo -u) "$PUSH_REMOTE" "$PUSH_REF"
fi
bash .claude/scripts/git-lock.sh release
```

Confirm per template.
