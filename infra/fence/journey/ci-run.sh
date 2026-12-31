#!/usr/bin/env bash
# ci-run.sh — pfm's tests on GitHub Actions over the checkout exactly as it is on disk, uncommitted work and
# unpushed plugin commits included; no local machine.
#   bash infra/fence/journey/run.sh --ci-linux|--ci-mac|--ci-gate|--ci-plugin plugins/{name} ...   (run.sh hands its flags here)
# --ci-linux runs `journey (linux)` and `gate (e2e)`, --ci-mac `journey (macos)`, `macos (unit)` and
# `macos (e2e)`, --ci-gate the full gate, every `gate` slice; all flags together are one run of ci.yml, whose
# dispatch input `only` skips every other job. --ci-plugin, once per plugin, runs that plugin's own check.yml in
# its own repository beside it; alone, it pushes and runs nothing of pfm. scripts/check/ calls the last two for
# test.sh on an overloaded machine.
# The snapshot: one commit whose tree is the disk (tracked edits, deletions, untracked files not ignored), parent
# HEAD, built with a throwaway index; a clean checkout is HEAD itself. Each plugin (a submodule) records the
# commit on its disk the same way, or its recorded gitlink when not populated (its objects then in the main
# repository's modules/ directory). The caller's branch, HEAD, index, working tree and stash stay untouched, and
# no local ref is made. It pushes the snapshot with a plain `git push` to
# origin's ci-tmp/{branch}-{UTC stamp}-{short id}, so .githooks/pre-push runs the leak gate on it, then each
# plugin commit that no branch of the repository .gitmodules records for the plugin holds, or --ci-plugin names, under the same branch
# name in that repository, each scanned by scripts/leak-check.sh before anything is pushed. CI clones plugins from
# those recorded URLs, while a plugin checkout's own origin may be a local copy (a worktree populated from the
# main checkout), so that origin is never read or pushed to. It starts the runs, prints each
# URL, waits for them (bound JOURNEY_CI_WAIT_S, an hour), prints one line per job (name, result, duration)
# and keeps each failed job's failed-step log and a run's journey artifacts in {checkout}/tmp/journey/ci/{run
# id}/. Every pushed branch is deleted on any exit, an interrupt or a timeout first cancelling the runs; a branch
# that would not go is named with the command that deletes it.
# A push is publication: .claude/rules/journey-ci-publication.md says who runs this and when.
# BROKEN STATE: `journey-ci: REFUSED {cause}` and exit 2 before anything is dispatched (no gh, gh not
# authenticated, origin not on GitHub, a plugin's recorded repository unreadable, the leak gate not armed, with no terms or red on a plugin, a push refused); exit 1 when
# a selected job did not succeed or a run outlived the bound; 130 on an interrupt.
set -uo pipefail
HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
ROOT="$(cd -- "$HERE/../../.." && pwd -P)"
POLL_S="${JOURNEY_CI_POLL_S:-30}"
WAIT_S="${JOURNEY_CI_WAIT_S:-3600}"

say() { echo "journey-ci: $*"; }
refuse() { echo "journey-ci: REFUSED $*" >&2; exit 2; }

linux=0 mac=0 gate=0 plugins=()
while [ $# -gt 0 ]; do
  case "$1" in
    --ci-linux) linux=1 ;;
    --ci-mac) mac=1 ;;
    --ci-gate) gate=1 ;;
    --ci-plugin)
      [ -n "${2:-}" ] || refuse "--ci-plugin takes a plugin's folder, plugins/{name}"
      plugins+=("${2%/}")
      shift ;;
    *) refuse "'$1': beside a --ci flag only CI flags are taken (CI runs the whole suite; go test flags and --keep are local)" ;;
  esac
  shift
done
entries=()
[ "$gate" = 0 ] || entries+=("gate")
[ "$linux" = 0 ] || entries+=("journey (linux)" "gate (e2e)")
[ "$mac" = 0 ] || entries+=("journey (macos)" "macos (unit)" "macos (e2e)")
[ "$((${#entries[@]} + ${#plugins[@]}))" -gt 0 ] || refuse "usage: run.sh --ci-linux|--ci-mac|--ci-gate|--ci-plugin plugins/{name} ..."
only="$(IFS=,; printf '%s' "${entries[*]}")"

# 1. What a dispatch needs, checked before anything is pushed.
command -v gh >/dev/null || refuse "gh is not installed (https://cli.github.com)"
command -v jq >/dev/null || refuse "jq is not installed"
gh auth status >/dev/null 2>&1 || refuse "gh is not authenticated (gh auth login)"
# github_repo <url> prints its {owner}/{repository}, or fails where it is none of GitHub's.
github_repo() {
  local name
  case "$1" in
    https://github.com/*) name="${1#https://github.com/}" ;;
    git@github.com:*) name="${1#git@github.com:}" ;;
    ssh://git@github.com/*) name="${1#ssh://git@github.com/}" ;;
    *) return 1 ;;
  esac
  name="${name%/}" name="${name%.git}"
  [[ "$name" =~ ^[^/]+/[^/]+$ ]] && echo "$name"
}
url="$(git -C "$ROOT" config --get remote.origin.url)" || refuse "$ROOT has no origin remote"
repo="$(github_repo "$url")" || refuse "origin $url is not a GitHub repository"
common="$(git -C "$ROOT" rev-parse --path-format=absolute --git-common-dir)" || refuse "$ROOT is not a git checkout"
# The leak gate: a plain push runs .githooks/pre-push only when core.hooksPath points at it, and a worktree holds
# no private terms file of its own, so LEAK_TERMS points at the main checkout's.
hooks="$(git -C "$ROOT" config --get core.hooksPath || true)"
case "$hooks" in .githooks | "$ROOT/.githooks") ;; *) refuse "the leak gate is not armed: core.hooksPath is '${hooks:-unset}', not .githooks, so a push would skip scripts/leak-check.sh" ;; esac
[ -x "$ROOT/.githooks/pre-push" ] || refuse "the leak gate is not armed: $ROOT/.githooks/pre-push is missing or not executable"
export LEAK_TERMS="${LEAK_TERMS:-$(dirname "$common")/scripts/leak-terms.txt}"
[ -f "$LEAK_TERMS" ] || refuse "the leak gate has no terms: $LEAK_TERMS does not exist (set LEAK_TERMS)"
grep -qx '!structural-only' "$LEAK_TERMS" && refuse "the leak gate has no private terms: $LEAK_TERMS is structural-only"
grep -qvE '^[[:space:]]*(#|!|$)' "$LEAK_TERMS" || refuse "the leak gate has no terms: $LEAK_TERMS holds none"

SCRATCH="$(mktemp -d "${TMPDIR:-/tmp}/journey-ci.XXXXXX")" || refuse "cannot create a scratch directory"
pushed=() # one "{-C|--git-dir}\t{path}\t{remote}\t{ref}" per remote branch made, so cleanup deletes exactly those
runs=() # one "{run id}\t{repository}\t{plugin folder, empty for ci.yml}" per run started
views="$SCRATCH/view" # {views}.{number in runs}: a run's jobs, there once it has completed
# cleanup cancels each run that has not completed, deletes every branch pushed and removes the scratch. A second
# signal (test.sh stopping its whole group) no longer ends it halfway.
cleanup() {
  local rc=$? line opt dir remote ref i id repo of
  trap '' INT TERM HUP
  set +e
  for i in "${!runs[@]}"; do
    IFS=$'\t' read -r id repo of <<<"${runs[$i]}"
    [ ! -e "$views.$i" ] || continue
    if gh run cancel "$id" --repo "$repo" >/dev/null 2>&1; then say "cancelled run $id"
    else say "could not cancel run $id: gh run cancel $id --repo $repo" >&2; fi
  done
  for line in "${pushed[@]}"; do
    IFS=$'\t' read -r opt dir remote ref <<<"$line"
    if git "$opt" "$dir" push -q "$remote" --delete "$ref" >/dev/null 2>&1; then say "deleted $remote $ref ($dir)"
    elif git "$opt" "$dir" ls-remote --exit-code "$remote" "$ref" >/dev/null 2>&1; [ $? = 2 ]; then :
    else say "could not delete $remote $ref: git $opt $(printf '%q' "$dir") push $remote --delete $ref" >&2; rc=1; fi
  done
  rm -rf "$SCRATCH"
  exit "$rc"
}
trap cleanup EXIT
trap 'say interrupted; exit 130' INT TERM HUP

# snapshot <dir> [path=sha…] prints the commit whose tree is <dir>'s work tree as on disk, each named gitlink set
# to its sha; HEAD itself when that tree is HEAD's. The caller's index is copied, never written.
snapshot() {
  local dir="$1" idx head tree pair real
  shift
  head="$(git -C "$dir" rev-parse --verify -q HEAD)" || { echo "journey-ci: $dir has no HEAD commit" >&2; return 1; }
  idx="$(mktemp "$SCRATCH/index.XXXXXX")" || return 1
  real="$(git -C "$dir" rev-parse --path-format=absolute --git-path index)" || return 1
  if [ -f "$real" ]; then cp "$real" "$idx" || return 1; else rm -f "$idx"; fi
  GIT_INDEX_FILE="$idx" git -C "$dir" add -A -- . || return 1
  for pair in "$@"; do
    GIT_INDEX_FILE="$idx" git -C "$dir" update-index --cacheinfo "160000,${pair#*=},${pair%%=*}" || return 1
  done
  tree="$(GIT_INDEX_FILE="$idx" git -C "$dir" write-tree)" || return 1
  if [ "$tree" = "$(git -C "$dir" rev-parse "$head^{tree}")" ]; then echo "$head"; return 0; fi
  git -C "$dir" commit-tree "$tree" -p "$head" -m "journey-ci: snapshot of the checkout on disk at $STAMP"
}

# unpublished_base <opt> <dir> <sha> <url> prints nothing when a branch of <url> holds <sha>, else the commit its
# leak scan starts from: the branch tip there with the fewest commits missing, or the empty tree when it has none.
# Another run's temporary branch holds nothing for long, so it does not count. Tips not on this machine are fetched
# as objects alone; no ref moves.
unpublished_base() {
  local heads head count least='' base="$empty" absent=()
  heads="$(git "$1" "$2" ls-remote "$4" 'refs/heads/*')" || return 1
  heads="$(awk '$2 !~ "^refs/heads/ci-tmp/" { print $1 }' <<<"$heads")"
  for head in $heads; do
    git "$1" "$2" cat-file -e "$head^{commit}" 2>/dev/null || absent+=("$head")
  done
  [ "${#absent[@]}" = 0 ] || git "$1" "$2" fetch -q --no-write-fetch-head --no-tags --no-recurse-submodules \
    --no-auto-maintenance "$4" "${absent[@]}" || return 1
  for head in $heads; do
    count="$(git "$1" "$2" rev-list --count "$3" "^$head")" || return 1
    [ "$count" != 0 ] || return 0
    if [ -z "$least" ] || [ "$count" -lt "$least" ]; then least="$count" base="$head"; fi
  done
  echo "$base"
}

# 2. The snapshot: each plugin's commit first, then the parent's tree with those gitlinks.
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
links=() plugin_push=() plugin_runs=()
empty="$(git -C "$ROOT" hash-object -t tree /dev/null)"
while read -r key path; do
  [ -n "$path" ] || continue
  name="${key#submodule.}" name="${name%.path}"
  sha="$(git -C "$ROOT" ls-files -s -- "$path" | awk '$1 == "160000" { print $2 }')"
  [ -n "$sha" ] || continue # a .gitmodules entry whose gitlink the checkout no longer holds
  if [ "$(git -C "$ROOT/$path" rev-parse --path-format=absolute --show-toplevel 2>/dev/null)" = "$ROOT/$path" ]; then
    opt=-C dir="$ROOT/$path"
    sha="$(snapshot "$ROOT/$path")" || refuse "cannot snapshot the plugin checkout $path (above)"
  else
    opt=--git-dir dir="$common/modules/$name"
    git "$opt" "$dir" cat-file -e "$sha^{commit}" 2>/dev/null ||
      refuse "plugin $path is not populated and its recorded commit $sha is not in $common/modules/$name"
  fi
  links+=("$path=$sha")
  recorded="$(git config -f "$ROOT/.gitmodules" --get "submodule.$name.url")" ||
    refuse ".gitmodules records no url for plugin $path"
  base="$(unpublished_base "$opt" "$dir" "$sha" "$recorded" </dev/null)" ||
    refuse "cannot read what $recorded, the repository .gitmodules records for plugin $path, holds (above)"
  asked=0
  for p in "${plugins[@]}"; do [ "$p" != "$path" ] || asked=1; done
  if [ "$asked" = 1 ]; then
    plugin_repo="$(github_repo "$recorded")" || refuse "$recorded, the repository .gitmodules records for plugin $path, is not on GitHub"
    plugin_runs+=("$plugin_repo"$'\t'"$path")
  fi
  [ "$asked" = 0 ] && { [ -z "$base" ] || [ "${#entries[@]}" = 0 ]; } ||
    plugin_push+=("$opt"$'\t'"$dir"$'\t'"$sha"$'\t'"$path"$'\t'"$recorded"$'\t'"$base")
done < <(git -C "$ROOT" config -f "$ROOT/.gitmodules" --get-regexp '^submodule\..*\.path$' 2>/dev/null)
for p in "${plugins[@]}"; do
  grep -qxF -- "$p" < <(printf '%s\n' "${plugin_runs[@]#*$'\t'}") || refuse "$p is no plugin of this checkout (.gitmodules)"
done
snap="$(snapshot "$ROOT" "${links[@]}")" || refuse "cannot snapshot $ROOT (above)"
current="$(git -C "$ROOT" symbolic-ref --short -q HEAD || echo detached)"
BRANCH="ci-tmp/$current-$STAMP-${snap:0:8}"
git check-ref-format "refs/heads/$BRANCH" || refuse "the temporary branch name $BRANCH is not a valid ref"
say "snapshot $snap of $ROOT ($current) for: $only${plugins[*]:+${only:+,}$(IFS=,; printf '%s' "${plugins[*]}")}"

# 3. The plugins' leak gate: a plugin push runs no hook of this repository, so every plugin commit about to
# leave is scanned here by the gate the parent's push runs, before anything is pushed.
for p in "${plugin_push[@]}"; do
  IFS=$'\t' read -r opt dir sha path recorded base <<<"$p"
  [ -n "$base" ] || continue # a branch there holds it already
  PFM_DEV_REPO_GIT_DIR="$(git "$opt" "$dir" rev-parse --absolute-git-dir)" PFM_DEV_REPO_WORK_TREE="$ROOT/$path" \
    "$ROOT/scripts/leak-check.sh" --range "$base" "$sha" ||
    refuse "the leak gate refused plugin $path's $sha (above); nothing was pushed"
done

# 4. The pushes: the parent first, through .githooks/pre-push.
# Each branch is recorded before its push: a signal after origin took the ref still deletes it.
if [ "${#entries[@]}" -gt 0 ]; then
  pushed+=("-C"$'\t'"$ROOT"$'\t'origin$'\t'"refs/heads/$BRANCH")
  git -C "$ROOT" push origin "$snap:refs/heads/$BRANCH" ||
    refuse "the push of $snap to origin $BRANCH was refused (above: the leak gate or origin)"
  say "pushed origin refs/heads/$BRANCH ($url)"
fi
for p in "${plugin_push[@]}"; do
  IFS=$'\t' read -r opt dir sha path recorded base <<<"$p"
  pushed+=("$opt"$'\t'"$dir"$'\t'"$recorded"$'\t'"refs/heads/$BRANCH")
  git "$opt" "$dir" push "$recorded" "$sha:refs/heads/$BRANCH" ||
    refuse "the push of plugin $path's $sha to $recorded $BRANCH was refused (above)"
  say "pushed $path refs/heads/$BRANCH ($recorded)"
done

# 5. The runs.
# start <repository> <workflow> <plugin folder or nothing> [-f input] dispatches it on the branch and records it.
start() {
  local repo="$1" workflow="$2" of="$3" out run_url deadline
  shift 3
  out="$(gh workflow run "$workflow" --repo "$repo" --ref "$BRANCH" "$@" 2>&1)" ||
    refuse "gh workflow run refused the dispatch: $out"
  run_url="$(grep -o 'https://[^ ]*/actions/runs/[0-9]*' <<<"$out" | tail -n 1)"
  deadline=$((SECONDS + 120))
  while [ -z "$run_url" ]; do # an older gh prints no run URL: the branch is this run's alone
    run_url="$(gh run list --repo "$repo" --workflow "$workflow" --branch "$BRANCH" --event workflow_dispatch \
      --json url --jq '.[0].url // empty' 2>/dev/null)"
    [ -n "$run_url" ] && break
    [ "$SECONDS" -lt "$deadline" ] || refuse "the dispatch on $BRANCH named no run within 120s: $out"
    sleep "$POLL_S" & wait $! # POLL-STEP: GitHub's run list, bounded by the deadline above
  done
  runs+=("${run_url##*/}"$'\t'"$repo"$'\t'"$of")
  say "run $run_url"
}
[ "${#entries[@]}" = 0 ] || start "$repo" ci.yml '' -f only="$only"
for p in "${plugin_runs[@]}"; do
  IFS=$'\t' read -r plugin_repo path <<<"$p"
  start "$plugin_repo" check.yml "$path"
done

deadline=$((SECONDS + WAIT_S))
while :; do
  open=()
  for i in "${!runs[@]}"; do
    [ ! -e "$views.$i" ] || continue
    IFS=$'\t' read -r id repo of <<<"${runs[$i]}"
    if view="$(gh run view "$id" --repo "$repo" --json status,conclusion,jobs 2>&1)" &&
      [ "$(jq -r .status <<<"$view")" = completed ]; then
      printf '%s\n' "$view" >"$views.$i"
      continue
    fi
    open+=("$id")
    [ -n "$(jq -r '.status // empty' <<<"$view" 2>/dev/null)" ] || say "warning: gh run view $id failed: $view" >&2
  done
  [ "${#open[@]}" -gt 0 ] || break
  [ "$SECONDS" -lt "$deadline" ] || { say "FAIL run ${open[*]} not completed after ${WAIT_S}s"; exit 1; }
  sleep "$POLL_S" & wait $! # POLL-STEP: the runs' own status, bounded by WAIT_S
done

# 6. The verdict of each run: a line per job that ran, the failed steps' logs, the journey artifacts. A plugin's
# job is named behind its folder.
rc=0
for i in "${!runs[@]}"; do
  IFS=$'\t' read -r id repo of <<<"${runs[$i]}"
  of="${of:+$of }" view="$(cat "$views.$i")"
  jq -r '.jobs[] | select(.conclusion != "skipped")
    | [.name, .conclusion, ((try ((.completedAt | fromdate) - (.startedAt | fromdate)) catch null) // "?" | tostring) + "s"] | @tsv' <<<"$view" |
    while IFS=$'\t' read -r name result took; do printf 'journey-ci: job %-18s %-10s %s\n' "$of$name" "$result" "$took"; done
  OUT="$ROOT/tmp/journey/ci/$id"
  mkdir -p "$OUT" || { say "FAIL cannot create $OUT"; exit 1; }
  # An entry is one job; `gate` is all of its slices, and a plugin's check all of its jobs, one at least.
  wanted=("${entries[@]}")
  [ -z "$of" ] || wanted=('')
  for e in "${wanted[@]}"; do
    while IFS= read -r got; do
      [ -z "$got" ] || { say "FAIL $of$got"; rc=1; }
    done < <(jq -r --arg n "$e" '[.jobs[] | select($n == "" or .name == $n or ($n == "gate" and (.name | startswith("gate ("))))]
      | if . == [] then "\(if $n == "" then "check" else $n end): absent"
        else .[] | select(.conclusion != "success") | "\(.name): \(.conclusion)" end' <<<"$view")
  done
  while IFS=$'\t' read -r job name; do
    [ -n "$job" ] || continue
    log="$OUT/$(tr -c 'a-z0-9\n' '-' <<<"$name" | tr -s '-' | sed 's/-$//').log"
    if gh run view "$id" --repo "$repo" --job "$job" --log-failed >"$log" 2>&1; then
      say "$of$name failed; its failed-step log $log ($(wc -l <"$log") lines) ends:"
      cut -f3- "$log" | sed 's/^[0-9T:.-]*Z //' | grep -vE '^\s*$|^go: downloading |^##\[(group|endgroup)\]' | tail -n 70 | cut -c1-250
    else
      say "$of$name failed; its failed-step log could not be read (gh: $(tail -n 1 "$log"))"
    fi
  done < <(jq -r '.jobs[] | select(.conclusion == "failure") | [.databaseId, .name] | @tsv' <<<"$view")
  [ -z "$of" ] && [ "$((linux + mac))" -gt 0 ] || continue
  if gh run download "$id" --repo "$repo" --dir "$OUT" --pattern 'journey-*' >/dev/null 2>"$SCRATCH/download"; then
    say "artifacts $OUT"
  else
    say "warning: the run's journey artifacts could not be downloaded into $OUT: $(tail -n 1 "$SCRATCH/download")" >&2
  fi
done
[ "$rc" = 0 ] && say "PASS every selected job succeeded" || say "FAIL not every selected job succeeded"
exit "$rc"
