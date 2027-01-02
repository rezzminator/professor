---
name: pfm:release
description: 'Ships develop''s tip as cut — `/pfm:release cut {patch|minor|major} "{summary}" [--hold {plugin,…}] [--dry]` releases and pins unreleased plugins, then gates, notes and publishes; `--plugins-only` stops after the plugins; typing it is the publish request, `--dry` releases and pushes nothing. /pfm:release → claude, changelogger, flights:reviewer. Returns the release URL or its STOP.'
argument-hint: 'cut {patch|minor|major} "{summary}" [--hold {plugin,…}] [--dry] | --plugins-only [--hold {plugin,…}]'
---

# PFM Release

One pass releases `develop`'s tip as it stands at the cut. Nothing is fixed inside a release except plugin pins and the price seed: step 1 first releases every unreleased plugin `--hold` does not name and pins each plugin at its latest release, then refreshes the price seed; every other check is a STOP, its fix lands on `develop` through a normal flight, and the user cuts again. The note grammar is `docs/RELEASE.md` § Release notes; the design is `docs/design/release/`.

## Constants

- Public repo `rezzminator/professor` — this repo IS the upstream.
- Typing `/pfm:release cut` or `/pfm:release --plugins-only` is the user's explicit publish request for this version and for every plugin release and the pin and seed pushes step 1 makes (project contract § Publication). `--dry` runs steps 1 to 4, closes with § Dry close, releases no plugin and pushes nothing.
- `--plugins-only` runs step 1 alone, without its Professor half (`PREV`, `NEW`, the nothing-to-release and existing-tag STOPs), with `DIR` = `$HOME/.local/state/pfm/releases/{project}/plugins-{UTC yyyymmddThhmm}/`, and ends after step 1's `{time} plugins PASS …` line, reporting that line and each released plugin's tag and release URL: the marketplace installs every submodule plugin from its own repo's `main` (`.claude-plugin/marketplace.json` `ref: main`), so a plugin release reaches users with no Professor cut.
- The command spawns only the agents it names, at the model it names, with no per-plugin or per-check fan-out; a cheaper model the owner's settings impose is never raised.
- `BUMP` and `SUMMARY` from the arguments, both required by `cut`. `PREV` = the newest suffix-free `v*` tag, written `vX.Y.Z`; `NEW` = `PREV` bumped by `BUMP`, written `X.Y.Z` — every tag, branch and path spells it `v{NEW}`; `NEXT` = `NEW` with minor + 1 and patch 0.
- `HOLD` = the comma list after `--hold`, each a plugin's directory name under `plugins/` (e.g. `handoff-compaction`); a request excluding plugins in prose ("all plugins except X") is `--hold X`, and a held name `.gitmodules` does not register at `C` is a STOP. A held plugin is never released by the cut: it ships pinned at its latest release, a gitlink past that release pinned back to it (`BACK`), while its own `develop` keeps the work for a later cut; the next host update moves the gitlink forward to that `develop` tip again.
- `C` = the full sha of `develop`'s HEAD after step 1: the commit the release gates and ships.
- `WT` = `{repo}/.worktrees/release/`, on branch `release/v{NEW}`.
- `DIR` = `$HOME/.local/state/pfm/releases/{project}/v{NEW}/`, `{project}` = this repo's directory name with the leading dot stripped. `DIR/run.md` gets one line per step, `{time} {step} {PASS|STOP|SKIP} @{C7} — {one line}`; each cut opens with `{time} CUT @{C7}`.
- A STOP records its line in `run.md`, reports the step, its output and its file under `DIR`, and ends the cut. Before step 5, the chat then removes `WT` (`git worktree remove`, with `--force` only once its submodule commits are proven in the live checkout's copies) and deletes the local branch `release/v{NEW}` (never pushed); `DIR` stays. At step 5 or later nothing is removed: report every ref that stands.

## cut

1. `gh auth status` names the repo owner. In the live checkout, on `develop` with a clean `git status --porcelain` (else STOP): `git pull --ff-only origin develop`, then `git fetch --tags origin`; STOP on failure. `git merge-base --is-ancestor origin/main develop` fails: STOP — `main` holds a commit `develop` lacks. Set `C`, `PREV` (`git tag --list 'v*' --sort=-v:refname | grep -xE 'v[0-9]+\.[0-9]+\.[0-9]+' | head -1`) and `NEW`; `git rev-list origin/main..{C}` printing nothing is a STOP (nothing to release), and an existing tag `v{NEW}` is a STOP. Create `DIR`.

   Plugins release first: every plugin `.gitmodules` registers at `C` counts as released when neither its gitlink nor its own `develop` holds a commit that changes a file (an empty merge-back changes none) past its latest GitHub release, whose tag the releases API names, since tag schemes differ per plugin; a held plugin counts on its gitlink alone. This loop, run in the live checkout with `{HOLD}` substituted like `{C}`, prints one line per plugin: `PASS`, `HELD`, `PIN` when its gitlink lacks a file-changing commit of its latest release, `BACK` when it is held and its gitlink holds a file-changing commit past its latest release, `FAIL` with both unreleased counts, or `ERROR` when it could not look.

   ```bash
   err() { printf 'ERROR %s — %s: %s\n' "$path" "$what" "$(printf %s "${out##*gh: }" | tr '\n' ' ')"; }
   git config --blob {C}:.gitmodules --get-regexp '^submodule\..*\.path$' | while read -r key path; do
     name=${key#submodule.}; name=${name%.path}
     url=$(git config --blob {C}:.gitmodules "submodule.$name.url"); r=${url#https://github.com/}; r=${r%.git}
     g=$(git rev-parse --verify -q "{C}:$path") || { what="gitlink" out="none at {C}" err; continue; }
     t=$(gh api "repos/$r/releases/latest" --jq .tag_name 2>&1) || { what="$r latest release" out="$t" err; continue; }
     o=$(gh api "repos/$r/compare/$t...$g" --jq '"\(.ahead_by) \(.files|length)"' 2>&1) || { what="$r compare $t...${g:0:7}" out="$o" err; continue; }
     read -r a f <<<"$o"; [ "$f" = 0 ] && a=0
     o=$(gh api "repos/$r/compare/$t...develop" --jq '"\(.ahead_by) \(.files|length)"' 2>&1) || { what="$r compare $t...develop" out="$o" err; continue; }
     read -r d f <<<"$o"; [ "$f" = 0 ] && d=0
     o=$(gh api "repos/$r/compare/$g...$t" --jq '"\(.ahead_by) \(.files|length)"' 2>&1) || { what="$r compare ${g:0:7}...$t" out="$o" err; continue; }
     read -r b f <<<"$o"; [ "$f" = 0 ] && b=0
     case ",{HOLD}," in *",${path##*/},"*) h=1 ;; *) h= ;; esac
     if [ -n "$h" ] && [ "$a" != 0 ]; then echo "BACK $path $t — gitlink ${g:0:7} +$a unreleased commits, held by --hold: pins back to $t"
     elif [ "$a" != 0 ] || { [ "$d" != 0 ] && [ -z "$h" ]; }; then echo "FAIL $path $t — gitlink ${g:0:7} +$a, develop +$d unreleased commits"
     elif [ "$b" != 0 ]; then echo "PIN $path $t — gitlink ${g:0:7} is $b commits behind its latest release"
     elif [ "$d" != 0 ]; then echo "HELD $path $t — develop +$d unreleased commits, held by --hold"
     else echo "PASS $path $t"; fi
   done > DIR/plugins.txt
   ```

   - Zero lines or any `ERROR` line: STOP quoting it.
   - Under `--dry`: no plugin is released or pinned; each `FAIL`, `PIN` and `BACK` line is recorded as a `SKIP plugins` line, and the preflight's T1 lines for those plugins are no STOP; § Dry close names both as gaps the real cut closes.
   - Otherwise every `FAIL` plugin is released inside the cut by one `Agent(subagent_type: "claude", model: "sonnet")` for them all, working each plugin's live checkout on its `develop`. Per plugin, new version = its latest release's version bumped minor when an unreleased commit (`git log --no-merges origin/main..develop`) is a `feat`, major when one is breaking (`!`, `BREAKING CHANGE`, or a removal or rename the plugin's own `CLAUDE.md` or `CHANGELOG.md` calls major), else patch. It moves every version place the plugin's `scripts/release-check.sh` (else its `make release`) names, adds a dated `CHANGELOG.md` section from those commits, regenerates checksums where the plugin's own docs say a release does, and passes the plugin's full check and `make release-check`, each gate's exit code make's own, never a pipe's. It then publishes every plugin itself, the cut being the publish request: per plugin release commit `release: {X.Y.Z}`, push `develop`, pull request `develop` → `main`, all `ci` checks watched concurrently until green, merge with a merge commit, `publish.yml` tags the merge and verifies it, `develop` fast-forwarded to `main` and pushed. It returns each plugin's tag and release merge sha. A failed plugin release is a STOP naming it; plugins already released stay released.
   - Pin, when a plugin was released this cut or any line is `PIN` or `BACK`: the chat, in the live checkout, moves the gitlink on `develop` of each such plugin to its latest release's tagged commit (`{tag}^{commit}` in the plugin's checkout after fetching its tags; for a plugin released this cut, its release merge) by `git update-index --cacheinfo 160000,{sha},{path}`, every plugin checkout and branch left as it sits; once `git diff --cached --name-only` lists exactly those gitlinks, it commits without a pathspec, since a pathspec commit records each checkout's HEAD instead: `chore(plugins): pin {plugin X.Y.Z, …} at their release merges`; pushes `develop`; `C` becomes `develop`'s new HEAD.
   - The loop runs again at `C`; now any line other than `PASS` or `HELD` is a STOP quoting every such line.
   - Then record `{time} plugins PASS @{C7} — {N} plugins released, {R} released this cut: {names}, {P} pinned forward: {names}, {B} pinned back: {name tag, …}, {H} held: {names}`, `P` and `B` counting the first loop's `PIN` and `BACK` lines, `H` the held plugins; each part after the first only when its count is above 0.
   - Then the price seed, in the live checkout: `pfm model-cost --force --all --json > DIR/prices.json`, whatever its exit code. When `refresh.persisted` is `true` and `cmp -s {file} pfm/internal/pricing/prices.json` exits non-zero, copy `{file}` over `pfm/internal/pricing/prices.json`; the chat, in the live checkout, commits exactly that file (`git commit -m 'chore(prices): refresh the price seed' -- pfm/internal/pricing/prices.json`) and pushes `develop`; `C` becomes `develop`'s new HEAD. Record `{time} prices PASS @{C7} — {seed refreshed, fetched_at {value} | seed already current}`. Under `--dry` a seed that would change is neither copied nor committed, and is recorded as a `SKIP prices` line. `refresh.persisted` not `true` (a failed or offline refresh, or a fetched table that could not be saved): the seed stays as it is and the cut goes on, never a STOP; record `{time} prices SKIP @{C7} — {refresh.error, refresh.persist_error or the status}`, and step 7's report names it.

2. `git worktree add -b release/v{NEW} {WT} {C}`, then its submodules initialized as `plugins/CLAUDE.md` says; an existing `WT` or branch is a STOP naming it.

3. Launch every check below in one message — the background commands and the agents together — and wait for all of them. Each one that fails is a STOP; record each result in `run.md`. Commands run in `WT`.
   1. Gate: `./.claude/scripts/test.sh --full > DIR/gate.log 2>&1; echo "EXIT $? @$(git rev-parse HEAD)" >> DIR/gate.log; cp "$(sed -n 's/^log: //p' DIR/gate.log)" DIR/gate-full.log` in the background, over the clean tree at `C`. It passes when its last line is `EXIT 0 @{C}` and `git status --porcelain`, run after it, prints nothing: the gate writes Markdown and Go formatting into the checkout and can still exit 0. Any path printed is a STOP naming it: that formatting is committed to `develop` first, and the cut starts again from the new tip.
   2. Leak: `LEAK_TERMS={repo}/scripts/leak-terms.txt scripts/leak-check.sh --range origin/main {C} > DIR/leak.txt 2>&1` exits 0.
   3. Preflight: `node scripts/release-check.mjs preflight --base origin/main --head {C} > DIR/preflight.txt 2>&1` exits 0. Exit 1 lists `FAIL` lines, exit 2 an `ERROR`: both STOP.
   4. Notes: `./.claude/scripts/dev.sh iso run go -C pfm run ./cmd/pfm help > DIR/pfm-help.txt`, then one `Agent(subagent_type: "changelogger")` with `WT`, `BASE` = `origin/main`'s sha, `C`, `NEW`, `PREV`, `BUMP`, `SUMMARY` and `DIR`. It writes `DIR/v{NEW}.md`, `DIR/changelog.line` and `DIR/coverage.tsv`, never `WT`, whose tree the gate is reading. Then `node scripts/release-check.mjs notes DIR/v{NEW}.md --base origin/main --head {C} --coverage DIR/coverage.tsv --version {NEW} --pfm-help DIR/pfm-help.txt` exits 0; on a `FAIL`, a fresh changelogger gets the same inputs, the written files and the failure lines, two rounds at most, then STOP.
   5. Review, only when `node scripts/release-check.mjs scope --base origin/main --head {C} > DIR/scope.txt` prints an `AREA pfm-update` line (or a split `AREA pfm-update…` line): one `Agent(subagent_type: "flights:reviewer")`, one round and no delta round, `MODE` pre-merge, `TREE` = `WT`, `BASE` = `origin/main`'s sha, `HEAD` = `{C}`, `PATHSPECS` = the pathspecs of every such `AREA` line, `REPORT_PATH` = `DIR/review.md`, `INTENT` = the premise that an adopter reaches this release by running the PREVIOUS release's binary: `pfm update` from `PREV` drives the update. A CRITICAL or HIGH finding on the update, install or doctor path is a STOP; every other finding is listed in the note's `## Verification` as not fixed in this release, the LOW ones, which nobody judged, as one count. Without such a line, record `SKIP review — no pfm-update hunks`.

4. In `WT`, once step 3 passed whole:
   1. Copy `DIR/v{NEW}.md` to `releases/v{NEW}.md` and prepend `DIR/changelog.line` as the first entry under `CHANGELOG.md` `## Releases`.
   2. Write the note's `## Verification` section, last in the file, from facts only: the gate's `EXIT` line and its `STEPS` line (in `DIR/gate-full.log`), or, when every step was kept and that log has none, the answer's `N of M gate steps kept` line in `DIR/gate.log`, the leak scan's and the preflight's result lines, the reviews dispatched (0 or 1) with their findings by severity and each judged one not fixed in this release, and the line `No pre-release update run: the release ships develop's tip as cut.`
   3. `VERSION` and `.professor/VERSION` become `NEW`. When `git diff --quiet origin/main {C} -- plugins/professor/plugins/professor` exits non-zero, the in-tree professor plugin's `version` moves one patch step in `plugins/professor/plugins/professor/.claude-plugin/plugin.json`, `plugins/professor/plugins/professor/src/version.ts` (its `VERSION` constant), `plugins/professor/package.json` and both root entries of `plugins/professor/package-lock.json`, because Claude Code updates a marketplace install only when that version changes.
   4. `node scripts/release-check.mjs notes releases/v{NEW}.md --base origin/main --head {C} --coverage DIR/coverage.tsv --version {NEW} --previous {PREV} --bump {BUMP} --pfm-help DIR/pfm-help.txt` exits 0, and `LEAK_TERMS={repo}/scripts/leak-terms.txt scripts/leak-check.sh --files releases/v{NEW}.md CHANGELOG.md` is clean. A `V3` floor above `BUMP` is a STOP naming the floor.
   5. Commit in `WT`, by pathspec, exactly `releases/v{NEW}.md`, `CHANGELOG.md`, `VERSION` and `.professor/VERSION`, plus those four plugin files when item 3 moved them: `release: v{NEW} — {SUMMARY}`. This commit stays local: only step 5 pushes `release/v{NEW}`.
   6. `git -C WT diff --name-only {C} HEAD` printing any path outside those files is a STOP: the published commit is the gated commit plus the release files alone.

5. Unless `--dry`: `gh api repos/rezzminator/professor/rules/branches/main` lists `pull_request`, `non_fast_forward`, `deletion` and `required_status_checks`, the last listing exactly one context, `ci`, the aggregate job of `.github/workflows/ci.yml` (`grep -xF "    name: ci" .github/workflows/ci.yml`); a missing rule or any other context is a STOP naming it. Then, in `WT`:

   1. `git fetch origin main`; `git merge-base --is-ancestor origin/main HEAD` fails: STOP.
   2. `make release-check` passes.
   3. `git push origin release/v{NEW}`, then `gh pr create --base main --head release/v{NEW} --title "release: v{NEW} — {SUMMARY}" --body-file releases/v{NEW}.md`, which starts `ci.yml`.
   4. `gh pr checks --required --watch` until `ci` passes; "no checks reported" is retried every 30 seconds for up to 5 minutes. A red or missing `ci` is a STOP; an admin override is never used.
   5. `gh pr merge --merge --subject "release: v{NEW} — {SUMMARY}"`.
   6. Watch the run it starts: `gh run watch $(gh run list --workflow publish.yml --event pull_request --branch release/v{NEW} --limit 1 --json databaseId --jq '.[0].databaseId') --exit-status`; its `publish` job tags `v{NEW}` and its `verify` job checks the published assets.
   7. `git fetch origin main --tags`: `origin/main` is the merge commit and `v{NEW}` names it.

   A failed step is a STOP naming it; a failure after the tag exists is reported as it is — the tag is public, and the fix is a patch release, never a moved tag.

6. Close, in the live checkout: a dirty `git status --porcelain` is a STOP naming the paths; `git fetch origin`, then `git merge --no-ff origin/main -m 'merge: v{NEW} back into develop'`; `VERSION` and `.professor/VERSION` become `{NEXT}-alpha`, committed as `chore(release): open v{NEXT}-alpha on develop`; `git push origin develop`; `git branch -d release/v{NEW}` and `git push origin --delete release/v{NEW}`; remove `WT` as a STOP does. A failed close names what stayed. Then the main chat loads `/pfm:update` and runs it bare in the live checkout, building this host's pfm from `develop` at `{NEXT}-alpha`; `pfm --version` prints `pfm {NEXT}-alpha`. A failed update or another version is named in step 7's report; the release stands.

7. Report the PR URL, the merge SHA, the tag URL, the `verify` job's conclusion, the `pfm --version` line, `run.md`'s `plugins` line and `DIR/run.md`, ending with: `Blueprint released: v{NEW}. URL: https://github.com/rezzminator/professor/releases/tag/v{NEW}`

## Dry close

After step 4 under `--dry`: `make release-check` in `WT` (against `origin/main` as step 1 fetched it), recorded in `run.md`; then the chat removes `WT` and deletes the unpushed local branch `release/v{NEW}` as a STOP does. Report `DIR/run.md`, the note at `DIR/v{NEW}.md`, every check's result and, as named gaps, every `SKIP` (each `SKIP plugins` line with the preflight's T1 lines for that plugin) and `CI runs only on the release pull request`.

## Hard rules

**NEVER:** push secrets; commit project-specific identifiers (a private project's brand name, current and former, user PII, internal URLs, machine-absolute home paths such as `/home/…` and `/Users/…`); force-push; bypass the pre-push hook; publish a commit other than `C` plus the release commit; move or delete a published tag; stage anything from a scratch directory. **The repo is PUBLIC — every push is world-visible, and a leak cannot be unpublished.**
