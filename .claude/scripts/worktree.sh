#!/usr/bin/env bash
# worktree.sh — this repo's flight worktrees.
#
# Interface, fixed: pfm's git-guard (Claude) and engine guard (Codex) key on this path
# (.claude/scripts/worktree.sh) and leave the script, every verb below, to a Claude or Codex main chat
# alone while git tracks this file unchanged from HEAD; sub-agents but Claude's gitter are denied. Every
# refusal exits non-zero with one stderr line and goes to gitter, on Codex to the user. Everything behind
# the verbs is free.
#
#   .claude/scripts/worktree.sh create <name> [base]           # base defaults to BASE_BRANCH
#   .claude/scripts/worktree.sh sync <name>                    # merge BASE_BRANCH into the flight's branch
#   .claude/scripts/worktree.sh land <name> [-m <msg>]         # fast-forward BASE_BRANCH, then remove
#   .claude/scripts/worktree.sh remove <name> [--delete-branch]
#   .claude/scripts/worktree.sh list
#   .claude/scripts/worktree.sh commit [--repo <dir>] (-m <msg> | -F <file>) -- <path>...
#
# <name> is the kebab-case flight name: branch flight/<name>, path .worktrees/<name>.
#
# create prints `Worktree ready: <dir>` and `Branch: <branch> (from <base> at <sha12>)`, then one line per
# plugin its remote could not serve, also on stderr when it happens; the exit stays 0, so the caller
# greps `^WARN submodule `:
#   WARN submodule <path>: pinned <sha12> not fetchable from remote — initialised from local clone <main copy> (push it)
#   WARN submodule <path>: not initialised (<git's last error line>) — worktree created without it
#
# sync prints one line: `Synced <branch> with <BASE_BRANCH>: <n> commits`, or `<branch> is current with
# <BASE_BRANCH>`.
#
# commit records exactly the files named, hooks running, and leaves every other staged or changed file as
# it is. <dir> is the main checkout (the default), a worktree under .worktrees/, or a submodule checkout
# inside either; a <path> is literal, relative to <dir> or absolute inside it, one file or one submodule's
# gitlink, never a directory; both sides of a rename are named. It prints `Committed: <sha12> <subject> on
# <branch>`, the name-status lines, then `Left uncommitted: <n> paths` (what git status lists). A commit a
# hook widened or narrowed stands, with an Error line naming the difference and exit 1.

set -euo pipefail

# The main checkout, also when this copy runs from inside a worktree.
ROOT="$(cd "$(git -C "$(dirname "$0")" rev-parse --path-format=absolute --git-common-dir)/.." && pwd)"
# The branch every flight starts from and lands on.
BASE_BRANCH="develop"

usage() {
  echo "Usage: $0 {create <name> [base]|sync <name>|land <name> [-m <msg>]|remove <name> [--delete-branch]|list|commit [--repo <dir>] (-m <msg>|-F <file>) -- <path>...}" >&2
  return 2
}

# init_from_main_copy <worktree> <name> <path>: populate one plugin from the main checkout's copy.
# A remote clone that landed but lacks the gitlink keeps its remote and fetches the copy's HEAD and
# branches; with no clone, the plugin clones from the copy, which hands over every object it holds.
init_from_main_copy() {
  if [[ -e "$1/$3/.git" ]]; then
    git -C "$1/$3" fetch -q "$ROOT/$3" HEAD 'refs/heads/*:refs/remotes/main-checkout/*' &&
      git -C "$1" submodule update -- "$3"
  else
    git -C "$1" -c protocol.file.allow=always -c "submodule.$2.url=$ROOT/$3" submodule update --init -- "$3"
  fi
}

cmd_create() {
  local name="$1" base="${2:-$BASE_BRANCH}"
  local branch="flight/${name}" worktree_dir="${ROOT}/.worktrees/${name}" sha key path sub
  if git -C "$ROOT" show-ref --verify -q "refs/heads/${branch}"; then
    echo "Error: branch $branch already exists; nothing created" >&2; return 1
  fi
  if [[ -e "$worktree_dir" || -L "$worktree_dir" ]]; then
    echo "Error: path $worktree_dir already exists; nothing created" >&2; return 1
  fi
  if ! sha="$(git -C "$ROOT" rev-parse --verify -q "${base}^{commit}")"; then
    echo "Error: base $base is not a commit; nothing created" >&2; return 1
  fi
  if ! git -C "$ROOT" worktree add -q -b "$branch" "$worktree_dir" "$sha"; then
    echo "Error: git worktree add failed (see git above): $worktree_dir" >&2; return 1
  fi
  # The fence mounts the worktree read-only and cannot clone, so every plugin is populated now. A
  # gitlink the plugin's remote does not serve inits from the main checkout's copy instead
  # (init_from_main_copy); one neither serves stays empty. Neither fails the create: each adds a WARN.
  local -a warnings=()
  local entries="" pin err warn
  if [ -f "$worktree_dir/.gitmodules" ] &&
    ! entries="$(git -C "$worktree_dir" config -f .gitmodules --get-regexp '^submodule\..*\.path$')"; then
    warnings+=("WARN submodule .gitmodules: not initialised (unreadable) — worktree created without any plugin")
    echo "${warnings[-1]}" >&2; entries=""
  fi
  while [ -n "$entries" ] && read -r key path <&3; do
    sub="${key#submodule.}"; sub="${sub%.path}"
    err="$(git -C "$worktree_dir" submodule update --init -- "$path" 2>&1 >/dev/null)" && continue
    printf '%s\n' "$err" >&2
    pin="$(git -C "$worktree_dir" rev-parse --short=12 "HEAD:$path" 2>/dev/null || echo unknown)"
    if [ ! -e "$ROOT/$path/.git" ]; then
      err="no local clone at $ROOT/$path; ${err##*$'\n'}"
    elif err="$(init_from_main_copy "$worktree_dir" "$sub" "$path" 2>&1 >/dev/null)"; then
      err=""
    else
      printf '%s\n' "$err" >&2; err="${err##*$'\n'}"; err="${err:-git gave no reason}"
    fi
    if [ -z "$err" ]; then
      warn="WARN submodule $path: pinned $pin not fetchable from remote — initialised from local clone $ROOT/$path (push it)"
    else
      warn="WARN submodule $path: not initialised ($err) — worktree created without it"
    fi
    warnings+=("$warn"); echo "$warn" >&2
  done 3<<< "$entries"
  echo "Worktree ready: $worktree_dir"
  echo "Branch: $branch (from $base at ${sha:0:12})"
  (( ${#warnings[@]} == 0 )) || printf '%s\n' "${warnings[@]}"
}

# A worktree's uncommitted changes, plugin content included.
land_status() {
  git -C "$1" status --porcelain --untracked-files=all --ignore-submodules=none
}

# gitlink_rows <worktree>: one `<pin> <path>` line per plugin whose checkout differs from its gitlink
# at HEAD (the full pin sha; ignore = dirty overridden); a plugin never populated has no row.
gitlink_rows() {
  local rows meta path
  rows="$(git -C "$1" -c core.quotePath=false diff-index --raw --no-abbrev --ignore-submodules=none HEAD)" || return 1
  while IFS=$'\t' read -r meta path; do
    [[ "$meta" == ':160000 160000 '* ]] || continue
    meta="${meta#:160000 160000 }"; printf '%s %s\n' "${meta%% *}" "$path"
  done <<< "$rows"
}

# pin_guard <worktree> <branch> [<path>...]: refuse in one stderr line when a plugin's checkout is behind
# its pin at HEAD, since staging it would roll the pin back: any plugin's for land, the named paths' for
# commit. A checkout ahead of or diverged from its pin is the flight's own work and passes; an ancestry
# check that cannot run refuses.
pin_guard() {
  local wt="$1" branch="$2" undone="nothing committed" rows pin path sha rc
  shift 2
  [[ $# -gt 0 ]] || undone="nothing landed"
  if ! rows="$(gitlink_rows "$wt")"; then
    echo "Error: could not compare the plugin checkouts in $wt with their pins on $branch; $undone" >&2; return 1
  fi
  while read -r pin path <&3; do
    [ -n "$pin" ] || continue
    [[ $# -eq 0 ]] || in_list "$path" "$@" || continue
    if [ ! -e "$wt/$path/.git" ] || ! sha="$(git -C "$wt/$path" rev-parse -q --verify HEAD)"; then
      echo "Error: could not read the checkout of $path in $wt; $undone" >&2; return 1
    fi
    [ "$sha" != "$pin" ] || continue
    rc=0; git -C "$wt/$path" merge-base --is-ancestor "$sha" "$pin" 2>/dev/null || rc=$?
    # A merge fetches nothing into the worktree's copy, so the pin may be missing there: ask the
    # main checkout's copy.
    if (( rc > 1 )) && [ -e "$ROOT/$path/.git" ]; then
      rc=0; git -C "$ROOT/$path" merge-base --is-ancestor "$sha" "$pin" 2>/dev/null || rc=$?
    fi
    case "$rc" in
      0) echo "Error: $path is checked out at ${sha:0:12}, behind its pin ${pin:0:12} on $branch; committing it would roll the pin back — run git -C $wt submodule update -- $path; $undone" >&2
         return 1 ;;
      1) ;;
      *) echo "Error: could not tell whether $path at ${sha:0:12} is behind its pin ${pin:0:12} on $branch (object missing?); $undone" >&2
         return 1 ;;
    esac
  done 3<<< "$rows"
}

# Land a flight: commit its leftover work when -m names a message, fast-forward BASE_BRANCH in the
# main checkout to its branch, then remove the worktree and delete the branch. Anything but a
# fast-forward is refused, the branch keeping its commits: `sync` brings it up to BASE_BRANCH. A
# plugin checkout behind its pin is refused before anything is staged (pin_guard).
cmd_land() {
  local name="$1"
  shift
  local msg=""
  while [[ $# -gt 0 ]]; do
    case "$1" in
      -m)
        if [[ $# -lt 2 ]]; then echo "Error: -m needs a message; nothing landed" >&2; return 2; fi
        msg="$2"; shift ;;
      *) echo "Error: unknown land option: $1; nothing landed" >&2; return 2 ;;
    esac
    shift
  done
  local branch="flight/${name}" worktree_dir="${ROOT}/.worktrees/${name}"
  local top head status cur gitdir rc=0
  if [ ! -d "$worktree_dir" ] || ! top="$(git -C "$worktree_dir" rev-parse --show-toplevel 2>/dev/null)" \
    || [ "$top" != "$(cd "$worktree_dir" && pwd -P)" ]; then
    echo "Error: no worktree at $worktree_dir; nothing landed" >&2; return 1
  fi
  if ! head="$(git -C "$worktree_dir" symbolic-ref -q --short HEAD)" || [ "$head" != "$branch" ]; then
    echo "Error: $worktree_dir is on ${head:-a detached HEAD}, not its own branch $branch; nothing landed" >&2; return 1
  fi
  if git -C "$worktree_dir" rev-parse -q --verify MERGE_HEAD >/dev/null; then
    echo "Error: a merge is in progress in $worktree_dir (MERGE_HEAD); nothing landed" >&2
    return 1
  fi
  if ! status="$(land_status "$worktree_dir")"; then
    echo "Error: could not inspect $worktree_dir; nothing landed" >&2; return 1
  fi
  if [[ -n "$status" ]]; then
    if [[ -z "$msg" ]]; then
      echo "Error: $worktree_dir has uncommitted changes; pass -m <message> to commit them; nothing landed" >&2; return 1
    fi
    pin_guard "$worktree_dir" "$branch" || return 1
    if ! git -C "$worktree_dir" add -A; then
      echo "Error: could not stage the changes in $worktree_dir; nothing landed" >&2; return 1
    fi
    if ! git -C "$worktree_dir" diff --cached --quiet && ! git -C "$worktree_dir" commit -q -m "$msg"; then
      echo "Error: commit failed in $worktree_dir (its changes stay staged); nothing landed" >&2; return 1
    fi
    # git add stages no edit inside a plugin: what is left is work the commit could not take.
    if ! status="$(land_status "$worktree_dir")"; then
      echo "Error: could not inspect $worktree_dir after the commit; nothing landed" >&2; return 1
    fi
    if [[ -n "$status" ]]; then
      echo "Error: $worktree_dir is still dirty after the commit (work inside a plugin?): ${status//$'\n'/, }; nothing landed" >&2
      return 1
    fi
  fi
  if ! cur="$(git -C "$ROOT" symbolic-ref -q --short HEAD)" || [ "$cur" != "$BASE_BRANCH" ]; then
    echo "Error: the main checkout is on ${cur:-a detached HEAD}, not $BASE_BRANCH; nothing landed" >&2
    return 1
  fi
  git -C "$ROOT" merge-base --is-ancestor "$BASE_BRANCH" "$branch" || rc=$?
  case "$rc" in
    0) ;;
    1) echo "Error: $BASE_BRANCH has commits $branch lacks; run sync ${name} first; $branch keeps its commits; nothing landed" >&2
       return 1 ;;
    *) echo "Error: could not compare $BASE_BRANCH with $branch; nothing landed" >&2; return 1 ;;
  esac
  if ! git -C "$ROOT" merge --ff-only -q "$branch"; then
    echo "Error: fast-forward of $BASE_BRANCH to $branch refused (see git above); nothing landed" >&2; return 1
  fi
  echo "Landed: $branch on $BASE_BRANCH"
  if ! gitdir="$(git -C "$worktree_dir" rev-parse --absolute-git-dir)"; then
    echo "Error: $branch landed on $BASE_BRANCH, but its worktree's Git directory is unreadable; worktree kept: $worktree_dir" >&2
    return 1
  fi
  if [ -e "$gitdir/locked" ]; then
    echo "Worktree kept (locked): $worktree_dir — $(cat "$gitdir/locked")"
    echo "Branch kept: $branch"
    return 0
  fi
  if ! cmd_remove "$name" --delete-branch; then
    echo "Error: $branch landed on $BASE_BRANCH, but closing its worktree failed (see above)" >&2; return 1
  fi
}

# sync_unstash <worktree> <stash sha>: pop the stash sync pushed, found by its sha, since every worktree
# shares one stash list. On failure SYNC_STASH names the entry still holding the work.
SYNC_STASH=""
sync_unstash() {
  local ref
  ref="$(git -C "$1" stash list --format='%gd %H' | awk -v h="$2" '$2 == h { print $1; exit }')"
  SYNC_STASH="${ref:-the stash} (${2:0:12})"
  [ -n "$ref" ] && git -C "$1" stash pop -q "$ref" >&2
}

# follow_pins <worktree> <pre-merge commit>: a merge moves a gitlink, never its checkout. Bring each
# plugin still clean at its pre-merge pin to the merged one; a plugin with commits or edits of its own
# stays as it is. Prints the plugins left behind their pin, comma-separated, or nothing.
follow_pins() {
  local wt="$1" pre="$2" rows pin path sha st lagging=""
  if ! rows="$(gitlink_rows "$wt")"; then echo "the plugin checkouts (unreadable)"; return 0; fi
  while read -r pin path <&3; do
    [[ -n "$pin" && -e "$wt/$path/.git" ]] || continue
    sha="$(git -C "$wt/$path" rev-parse -q --verify HEAD)" || continue
    [ "$sha" = "$(git -C "$wt" rev-parse -q --verify "$pre:$path")" ] || continue
    if ! st="$(git -C "$wt/$path" status --porcelain --untracked-files=all)"; then
      lagging+=", $path (status unreadable)"; continue
    fi
    [ -z "$st" ] || continue
    git -C "$wt" submodule --quiet update -- "$path" >&2 || lagging+=", $path at ${sha:0:12} behind its pin ${pin:0:12}"
  done 3<<< "$rows"
  printf '%s' "${lagging#, }"
}

# Sync a flight: merge BASE_BRANCH into its branch, never a rebase, its uncommitted and untracked work
# stashed around the merge and each clean plugin brought to its merged pin. A conflict aborts the
# merge and restores the work, the branch unchanged.
cmd_sync() {
  local name="$1"
  local branch="flight/${name}" worktree_dir="${ROOT}/.worktrees/${name}"
  local top head n status old pre lagging stash="" conflicts
  if [ ! -d "$worktree_dir" ] || ! top="$(git -C "$worktree_dir" rev-parse --show-toplevel 2>/dev/null)" \
    || [ "$top" != "$(cd "$worktree_dir" && pwd -P)" ]; then
    echo "Error: no worktree at $worktree_dir; nothing synced" >&2; return 1
  fi
  if ! head="$(git -C "$worktree_dir" symbolic-ref -q --short HEAD)" || [ "$head" != "$branch" ]; then
    echo "Error: $worktree_dir is on ${head:-a detached HEAD}, not its own branch $branch; nothing synced" >&2; return 1
  fi
  if git -C "$worktree_dir" rev-parse -q --verify MERGE_HEAD >/dev/null; then
    echo "Error: a merge is in progress in $worktree_dir (MERGE_HEAD); nothing synced" >&2; return 1
  fi
  if ! n="$(git -C "$worktree_dir" rev-list --count "${branch}..${BASE_BRANCH}")"; then
    echo "Error: could not compare $branch with $BASE_BRANCH; nothing synced" >&2; return 1
  fi
  if [ "$n" -eq 0 ]; then
    echo "$branch is current with $BASE_BRANCH"; return 0
  fi
  if ! pre="$(git -C "$worktree_dir" rev-parse -q --verify HEAD)"; then
    echo "Error: could not read the tip of $branch; nothing synced" >&2; return 1
  fi
  if ! status="$(land_status "$worktree_dir")"; then
    echo "Error: could not inspect $worktree_dir; nothing synced" >&2; return 1
  fi
  if [[ -n "$status" ]]; then
    old="$(git -C "$worktree_dir" rev-parse -q --verify refs/stash)" || old=""
    if ! git -C "$worktree_dir" stash push -q --include-untracked -m "worktree.sh sync $name" >&2; then
      echo "Error: could not stash the uncommitted work in $worktree_dir (see git above); nothing synced" >&2; return 1
    fi
    stash="$(git -C "$worktree_dir" rev-parse -q --verify refs/stash)" || stash=""
    [ "$stash" != "$old" ] || stash=""
    # stash takes no edit inside a submodule: what is left would ride into the merge.
    if ! status="$(land_status "$worktree_dir")" || [[ -n "$status" ]]; then
      if [ -n "$stash" ] && ! sync_unstash "$worktree_dir" "$stash"; then
        echo "Error: $worktree_dir is still dirty after the stash (work inside a plugin?), and restoring the stashed work conflicted: it stays in $SYNC_STASH; nothing synced" >&2; return 1
      fi
      echo "Error: $worktree_dir is still dirty after the stash (work inside a plugin?): ${status//$'\n'/, }; nothing synced" >&2; return 1
    fi
  fi
  if ! git -C "$worktree_dir" merge -q --no-edit "$BASE_BRANCH" >&2; then
    if ! git -C "$worktree_dir" rev-parse -q --verify MERGE_HEAD >/dev/null; then
      conflicts="merge refused (see git above)"
    else
      conflicts="$(git -C "$worktree_dir" diff --name-only --diff-filter=U)"
      conflicts="conflicts in ${conflicts//$'\n'/, }"
      if ! git -C "$worktree_dir" merge --abort >&2; then
        echo "Error: merging $BASE_BRANCH into $branch: $conflicts, and merge --abort failed${stash:+; the uncommitted work stays in stash ${stash:0:12}}: $worktree_dir" >&2
        return 1
      fi
    fi
    if [ -n "$stash" ] && ! sync_unstash "$worktree_dir" "$stash"; then
      echo "Error: merging $BASE_BRANCH into $branch: $conflicts, $branch unchanged; restoring the stashed work conflicted: it stays in $SYNC_STASH; nothing synced" >&2
      return 1
    fi
    echo "Error: merging $BASE_BRANCH into $branch: $conflicts; $branch unchanged; nothing synced" >&2
    return 1
  fi
  lagging="$(follow_pins "$worktree_dir" "$pre")"
  if [ -n "$stash" ] && ! sync_unstash "$worktree_dir" "$stash"; then
    echo "Error: $branch synced with $BASE_BRANCH ($n commits), but restoring the stashed work conflicted: it stays in $SYNC_STASH, markers left in $worktree_dir${lagging:+; behind their pin: $lagging}" >&2
    return 1
  fi
  if [ -n "$lagging" ]; then
    echo "Error: $branch synced with $BASE_BRANCH ($n commits), but not every plugin followed its pin: $lagging (see git above) — run git -C $worktree_dir submodule update" >&2
    return 1
  fi
  echo "Synced $branch with $BASE_BRANCH: $n commits"
}

# Remove a clean worktree. --force is passed only once the worktree is proven clean and every plugin
# in it holds no work its private Git directory alone keeps: its status clean or only staged
# deletions (a half-populated checkout), no stash, and every local commit on a remote branch, a tag
# or the main checkout's copy.
cmd_remove() {
  local name="$1"
  shift
  local delete_branch="" status unsafe
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --delete-branch) delete_branch=1 ;;
      *) echo "Error: unknown removal option: $1 (discarding is gitter's); nothing removed" >&2; return 2 ;;
    esac
    shift
  done
  local branch="flight/${name}" worktree_dir="${ROOT}/.worktrees/${name}" gitdir
  if [ -d "$worktree_dir" ]; then
    if ! gitdir="$(git -C "$worktree_dir" rev-parse --absolute-git-dir)"; then
      echo "Error: could not locate the Git directory of $worktree_dir; nothing removed" >&2; return 1
    fi
    if [ -e "$gitdir/locked" ]; then
      echo "Error: worktree is locked ($(cat "$gitdir/locked")); its keeper unlocks it; nothing removed: $worktree_dir" >&2
      return 1
    fi
    if ! status="$(git -C "$worktree_dir" status --porcelain --untracked-files=all)"; then
      echo "Error: could not inspect worktree; nothing removed: $worktree_dir" >&2; return 1
    fi
    if [[ -n "$status" ]]; then
      echo "Error: dirty worktree refused; gitter decides on discarding it; nothing removed: $worktree_dir" >&2; return 1
    fi
    # shellcheck disable=SC2016 # expanded by each plugin's shell, not this one
    if ! unsafe="$(env MAIN_CHECKOUT="$ROOT" git -C "$worktree_dir" submodule foreach --quiet --recursive '
        s="$(git status --porcelain --untracked-files=all)" || exit 1
        if [ -n "$(printf "%s\n" "$s" | grep -v "^D  " | grep -v "^\$")" ]; then echo "$displaypath (uncommitted)"; fi
        if git rev-parse -q --verify refs/stash >/dev/null; then echo "$displaypath (stash)"; fi
        c="$(git rev-list -n 1 HEAD --branches --not --remotes --tags)" || exit 1
        if [ -n "$c" ] && ! git -C "$MAIN_CHECKOUT/$displaypath" cat-file -e "$c^{commit}" 2>/dev/null; then
          echo "$displaypath (commit $c on no remote)"
        fi')"; then
      echo "Error: could not inspect plugin state; nothing removed: $worktree_dir" >&2; return 1
    fi
    if [[ -n "$unsafe" ]]; then
      echo "Error: plugin work only this worktree holds: ${unsafe//$'\n'/, }; nothing removed: $worktree_dir" >&2; return 1
    fi
    if ! git -C "$ROOT" worktree remove --force "$worktree_dir"; then
      echo "Error: worktree removal failed; nothing removed: $worktree_dir" >&2; return 1
    fi
    echo "Worktree removed: $worktree_dir"
  else
    echo "No worktree found: $worktree_dir"
  fi
  if [ -z "$delete_branch" ]; then
    echo "Branch kept: $branch (pass --delete-branch to delete)"
  elif git -C "$ROOT" branch -q -d "$branch"; then
    echo "Branch deleted: $branch"
  else
    echo "Error: branch deletion refused (unmerged?), branch kept: $branch" >&2; return 1
  fi
}

cmd_list() {
  git -C "$ROOT" worktree list
}

commit_refuse() { echo "Error: ${1//$'\n'/ }; nothing committed" >&2; exit 1; }

# in_list <word> [<item>...]: whether an item is exactly the word.
in_list() {
  local want="$1" item
  shift
  for item in "$@"; do [[ "$item" != "$want" ]] || return 0; done
  return 1
}

# commit_is_ours <dir>: the main checkout, or a linked worktree of it under .worktrees/.
commit_is_ours() {
  local root; root="$(cd "$ROOT" && pwd -P)"
  [[ "$1" == "$root" ]] || { [[ "$1" == "$root/.worktrees/"* ]] &&
    [ "$(git -C "$1" rev-parse --path-format=absolute --git-common-dir)" = "$(git -C "$ROOT" rev-parse --path-format=absolute --git-common-dir)" ]; }
}

# commit_dir <dir>: print the checkout's physical path; anything but one of ours, or a submodule
# checkout inside one, is refused.
commit_dir() {
  local dir up
  if ! dir="$(CDPATH='' cd -- "$1" 2>/dev/null && pwd -P)" ||
    [ "$(git -C "$dir" rev-parse --show-toplevel 2>/dev/null)" != "$dir" ]; then
    commit_refuse "$1 is not the top of a checkout"
  fi
  up="$dir"
  while ! commit_is_ours "$up"; do
    up="$(git -C "$up" rev-parse --show-superproject-working-tree)" && [ -n "$up" ] ||
      commit_refuse "$1 is neither the main checkout, a worktree under .worktrees/ nor a submodule inside one"
  done
  printf '%s' "$dir"
}

# commit_path <dir> <path>: set COMMIT_PATH to the path relative to <dir>, `.` and `..` resolved by name.
COMMIT_PATH=""
commit_path() {
  local dir="$1" given="$2" head tail rest part abs=""
  if [[ "$given" == /* ]]; then
    # Its deepest existing directory made physical, as <dir> is.
    head="${given%/*}"; tail="${given##*/}"
    while [ ! -d "${head:-/}" ]; do tail="${head##*/}/$tail"; head="${head%/*}"; done
    rest="$(cd "${head:-/}" && pwd -P)/$tail/"
  else
    rest="$dir/$given/"
  fi
  while [ -n "$rest" ]; do
    part="${rest%%/*}"; rest="${rest#*/}"
    case "$part" in
      ''|.) ;;
      ..) abs="${abs%/*}" ;;
      *) abs+="/$part" ;;
    esac
  done
  [[ -n "$given" && "$abs" != "$dir" ]] || commit_refuse "path '$given' names the whole checkout; name each file"
  [[ "$abs" == "$dir"/* ]] || commit_refuse "path '$given' lies outside $dir"
  COMMIT_PATH="${abs#"$dir"/}"
}

# commit_undo: the EXIT trap while new files sit in the index as intent-to-add; a refused or killed
# commit takes them out again.
COMMIT_DIR=""
COMMIT_NEW=()
commit_undo() {
  local p
  for p in "${COMMIT_NEW[@]}"; do
    git -C "$COMMIT_DIR" cat-file -e "HEAD:$p" 2>/dev/null || git -C "$COMMIT_DIR" update-index --force-remove -- "$p" ||
      echo "Error: could not take $p out of the index of $COMMIT_DIR again" >&2
  done
}

# Commit exactly the files named. Pathspecs are spelled :(top,literal), never --literal-pathspecs, which
# git exports to the hooks.
cmd_commit() {
  local repo="$ROOT" msg="" have_msg="" dir branch old state p spec row name imode hmode parent top out sha extra="" missing=""
  local -a paths=() specs=() links=() names held=()
  while [[ $# -gt 0 && "$1" != -- ]]; do
    case "$1" in
      --repo|-m|-F) [[ $# -ge 2 && "$2" != -- ]] || commit_refuse "$1 needs a value" ;;
      *) commit_refuse "unknown commit option: $1 (paths follow --)" ;;
    esac
    if [[ "$1" == --repo ]]; then
      repo="$2"
    else
      [ -z "$have_msg" ] || commit_refuse "one message only, -m or -F"
      have_msg=1; msg="$2"
      [[ "$1" == -m ]] || msg="$(cat -- "$2")" || commit_refuse "could not read the message file $2"
    fi
    shift 2
  done
  [[ $# -ge 2 ]] || commit_refuse "no path named after --"
  shift
  [[ "$msg" == *[![:space:]]* ]] || commit_refuse "empty message"
  if grep -qiE '^[[:space:]]*co-authored-by[[:space:]]*:' <<< "$msg"; then
    commit_refuse "the message carries a Co-Authored-By line"
  fi
  if grep -qiE '(claude\.ai/(code/session|chat/|share/)|chatgpt\.com/(c|codex|share)/)' <<< "$msg"; then
    commit_refuse "the message carries a session URL"
  fi
  dir="$(commit_dir "$repo")"
  for state in MERGE_HEAD CHERRY_PICK_HEAD REVERT_HEAD rebase-merge rebase-apply sequencer; do
    [ ! -e "$(git -C "$dir" rev-parse --path-format=absolute --git-path "$state")" ] ||
      commit_refuse "a merge, rebase or cherry-pick is in progress in $dir ($state)"
  done
  branch="$(git -C "$dir" symbolic-ref -q --short HEAD)" || commit_refuse "$dir is on a detached HEAD"
  [ "$branch" != main ] || commit_refuse "$dir is on main, which moves only by a release"
  old="$(git -C "$dir" rev-parse -q --verify HEAD)" || commit_refuse "$branch in $dir has no commit yet"
  local -a read_git=(git --no-optional-locks -C "$dir")
  for p in "$@"; do
    commit_path "$dir" "$p"; p="$COMMIT_PATH"
    ! in_list "$p" "${paths[@]+"${paths[@]}"}" || continue
    parent="$(dirname -- "$dir/$p")"
    if [ -d "$parent" ]; then
      top="$(git -C "$parent" rev-parse --show-toplevel 2>/dev/null)" || top="no checkout"
      [ "$top" = "$dir" ] || commit_refuse "$p lies in another checkout ($top); name it with --repo"
    fi
    spec=":(top,literal)$p"; imode=""; hmode=""; names=()
    while IFS= read -r -d '' row; do
      [[ "${row#*$'\t'}" != "$p" ]] || imode="${row%% *}"
    done < <("${read_git[@]}" ls-files -s -z -- "$spec")
    IFS= read -r -d '' row < <("${read_git[@]}" ls-tree -z HEAD -- "$spec") && hmode="${row%% *}"
    if [[ -n "$hmode" && "$hmode" != 040000 && -z "$imode" ]] && [[ -e "$dir/$p" || -L "$dir/$p" ]]; then
      commit_refuse "$p is staged as deleted while it still lies on disk, which is gitter's"
    fi
    if [[ -d "$dir/$p" && ! -L "$dir/$p" && "$imode" != 160000 ]]; then
      commit_refuse "$p is a directory; name each file"
    fi
    while IFS= read -r -d '' name; do names+=("$name"); done < <(
      "${read_git[@]}" diff --name-only -z --no-renames --ignore-submodules=dirty HEAD -- "$spec"
      "${read_git[@]}" ls-files -z --others --exclude-standard -- "$spec")
    [[ ${#names[@]} -gt 0 ]] || commit_refuse "$p has no change to commit (unchanged, missing or ignored; a path is literal, never a glob)"
    for name in "${names[@]}"; do
      [ "$name" = "$p" ] || commit_refuse "$p is a directory holding $name; name each file"
    done
    paths+=("$p"); specs+=("$spec")
    [[ -n "$imode" || -n "$hmode" ]] || COMMIT_NEW+=("$p")
    [[ "$imode" != 160000 || ! -d "$dir/$p" ]] || links+=("$p")
  done
  [[ ${#links[@]} -eq 0 ]] || pin_guard "$dir" "$branch" "${links[@]}" || return 1

  # git commit takes a path only once the index or HEAD knows it.
  if [[ ${#COMMIT_NEW[@]} -gt 0 ]]; then
    COMMIT_DIR="$dir"
    trap commit_undo EXIT
    git -C "$dir" add -N -- "${COMMIT_NEW[@]/#/:(top,literal)}" || commit_refuse "git could not take up the new files (see git above)"
  fi
  if ! out="$(git -C "$dir" commit --only -F - -- "${specs[@]}" <<< "$msg")"; then
    [ -z "$out" ] || printf '%s\n' "$out" >&2
    if [ "$(git -C "$dir" rev-parse HEAD)" != "$old" ]; then
      echo "Error: git commit failed, yet $branch moved from ${old:0:12}; read its log" >&2; return 1
    fi
    commit_refuse "git commit refused (see above)"
  fi
  trap - EXIT
  # The commit git named, not HEAD: another chat may have committed since.
  if ! [[ "$out" =~ ^\[[^\ ]+\ ([0-9a-f]+)\] ]] || ! sha="$(git -C "$dir" rev-parse -q --verify "${BASH_REMATCH[1]}^{commit}")"; then
    echo "Error: committed on $branch, but git named no commit to prove: ${out%%$'\n'*}" >&2; return 1
  fi
  echo "Committed: ${sha:0:12} $(git -C "$dir" log -1 --format=%s "$sha") on $branch"
  git -C "$dir" -c core.quotePath=false diff-tree -r --no-commit-id --no-renames --ignore-submodules=none --name-status "$sha"
  echo "Left uncommitted: $(( $("${read_git[@]}" status --porcelain --no-renames --untracked-files=all | wc -l) )) paths"
  while IFS= read -r -d '' name; do
    held+=("$name")
    in_list "$name" "${paths[@]}" || extra+=", $name"
  done < <(git -C "$dir" diff-tree -r -z --no-commit-id --no-renames --ignore-submodules=none --name-only "$sha")
  for name in "${paths[@]}"; do in_list "$name" "${held[@]+"${held[@]}"}" || missing+=", $name"; done
  if [[ -n "$extra$missing" ]]; then
    echo "Error: ${sha:0:12} does not hold exactly the named paths (a hook?):${extra:+ unnamed ${extra#, }}${missing:+ missing ${missing#, }}; the commit stands on $branch" >&2
    return 1
  fi
}

# A name never leaves .worktrees/ nor spells an option.
if [[ "${1:-}" != commit && $# -ge 2 && ! "$2" =~ ^[a-z0-9][a-z0-9._-]*$ ]]; then
  echo "Error: invalid flight name: $2 (kebab-case); nothing done" >&2; exit 2
fi
case "${1:-}" in
  create) [[ $# -ge 2 && $# -le 3 ]] || usage; cmd_create "$2" "${3:-}" ;;
  sync)   [[ $# -eq 2 ]] || usage; cmd_sync "$2" ;;
  land)   [[ $# -ge 2 ]] || usage; cmd_land "$2" "${@:3}" ;;
  remove) [[ $# -ge 2 ]] || usage; cmd_remove "$2" "${@:3}" ;;
  list)   cmd_list ;;
  commit) cmd_commit "${@:2}" ;;
  *)      usage ;;
esac
