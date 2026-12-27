# Gitter Phase Card — DOCS-COMMIT

Gitter phase card — every core `gitter.md` rule (Remote Publication Boundary, Scoped-commit discipline, BANNED commands, commit convention) binds here.

Invoked for permanent docs the main chat's `~/.claude/scripts/worktree.sh commit` refused, or a brief that splits them out of a mixed tree. A flight's working notes live in its residue dir, never tracked under `docs/`, so nothing is archived here: `Archive:` is `none`, and an entry a brief names anyway is reported back unmoved.

`{ROSTER_DOC_PATHS}` below is one `{project}/docs/` per roster project. At roster size 1 the repo-root `docs/` already covers it, so the per-project list may be empty.

## 1. Check for doc changes

```bash
git status --short docs/ {ROSTER_DOC_PATHS}
```

No changes: say "No doc changes to commit" and stop.

## 2. Commit doc changes

On `main` — follow core § Scoped-commit discipline: stage only the doc paths the brief names (none named: return step 1's list to the caller and stop), verify they are staged, commit them by pathspec so anything else staged stays out, verify the commit.

```bash
git add -- <named doc paths>
git status --porcelain  # verify the named doc paths are staged
if ! git diff --cached --quiet -- <named doc paths>; then
  git commit -F - -- <named doc paths> <<EOF
docs($PIPELINE): update docs
EOF
  git show --stat HEAD  # verify the commit holds ONLY the named doc paths
fi
```

Push per core § Remote Publication Boundary, then confirm per template.
