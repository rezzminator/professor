#!/usr/bin/env bash
# What is left over in a repository and its submodules, and what of it is proven done.
#
#   ~/.claude/scripts/housekeeping.sh [repo ...]
#       Fetch, then one row per leftover: `VERDICT  item  proof`. Changes nothing but origin's fetched refs.
#   ~/.claude/scripts/housekeeping.sh remove [repo ...] -- landed | [--checked] [--mine] item ...
#       Judge everything again and remove. `landed` is every LANDED row.
#
# A repo is a directory; none means the current one, a linked worktree or a submodule counting as the main checkout it
# belongs to. An item is a branch with its worktree and its copy on origin, a detached worktree, or a stash; its name
# ends in the commit it was judged at, so one that moved since matches nothing and stays.
#
#   LANDED  the work is on a main branch (develop, main, master, origin's default), as the same commits, with the same
#           content or as a merged pull request, and nothing is uncommitted that a main branch never had
#   CHECK   something is not proven; the row says what. Goes only by name with --checked
#   IN USE  a process runs in it, it is locked, or it changed in the last 2 hours. --mine lets the last kind go, for
#           what the calling chat made itself
#   OTHERS  branches on origin whose last commit is another author's; never removed
#
# Every removal prints the line that brings it back. What no main branch holds as the same commits stays under refs/kept/,
# uncommitted edits included; ignored files worth a look move to kept/ in the git directory. Work only a worktree's own
# submodule holds is never removed. Exit 0: everything named is gone; 1: something stayed, with its reason; 2: usage.
set -uo pipefail
export GIT_OPTIONAL_LOCKS=0 GIT_TERMINAL_PROMPT=0 GIT_SSH_COMMAND="${GIT_SSH_COMMAND:-ssh -o BatchMode=yes -o ConnectTimeout=10}"
SELF_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
RECENT_MINUTES=120
SEP=$'\037'
TAB=$'\t'
# Ignored folders a build or an install makes again.
REBUILT=' node_modules .next .nuxt .turbo .cache .parcel-cache .vite dist build out target coverage .venv venv __pycache__ .pytest_cache .ruff_cache .mypy_cache .gradle .pnpm-store tmp .worktrees '

WORK="$(mktemp -d "${TMPDIR:-/tmp}/housekeeping.XXXXXX")" || exit 2
trap 'rm -rf "$WORK"' EXIT

die() { echo "housekeeping: $1" >&2; exit 2; }
# join <separator> <word>...
join() { local s="$1" o="" w; shift; for w in "$@"; do o="$o${o:+$s}$w"; done; printf '%s' "$o"; }
short() { printf '%.9s' "$1"; }
plural() { if [ "$1" -eq 1 ]; then printf '1 %s' "$2"; else printf '%s %ss' "$1" "$2"; fi; }

# main_checkout <dir>: the main checkout of the outermost repository dir lies in.
main_checkout() {
  local dir up
  dir="$(git -C "$1" rev-parse --show-toplevel 2>/dev/null)" || return 1
  while up="$(git -C "$dir" rev-parse --show-superproject-working-tree 2>/dev/null)" && [ -n "$up" ]; do dir="$up"; done
  up="$(git -C "$dir" worktree list --porcelain | sed -n '1s/^worktree //p')"
  # A submodule's own worktree has a git directory for its first entry: climb on from the checkout that names.
  if [ "$(git -C "$up" rev-parse --is-inside-work-tree 2>/dev/null)" != true ]; then
    up="$(git -C "$up" config core.worktree)" && up="$(cd "$(git -C "$dir" rev-parse --path-format=absolute --git-common-dir)" && cd "$up" && pwd -P)" || return 1
    main_checkout "$up"; return
  fi
  printf '%s\n' "$up"
}

# fetch_repo <dir> <key>: origin's branches, live, into $WORK/<key>.heads; no file when origin did not answer.
fetch_repo() {
  git -C "$1" remote get-url origin >/dev/null 2>&1 || { : > "$WORK/$2.none"; return; }
  git -C "$1" fetch -q --no-tags --no-prune --no-recurse-submodules origin '+refs/heads/*:refs/remotes/origin/*' >/dev/null 2>&1 &&
    git -C "$1" ls-remote --heads origin > "$WORK/$2.part" 2>/dev/null && mv "$WORK/$2.part" "$WORK/$2.heads"
}

# --- proofs; REPO, MAINS and ORIGIN_MAINS are the repository's in hand ---

# pull_request <commit>: "<state> <number> <merge commit>" of the user's own pull request with that head, asked once.
pull_request() {
  local prs="$WORK/$KEY.prs"
  if [ ! -e "$prs" ]; then
    : > "$prs"
    [ ! -e "$WORK/$KEY.heads" ] || (cd "$REPO" && gh pr list --author @me --state all --limit 500 --json number,state,headRefOid,mergeCommit \
      --jq '.[] | "\(.headRefOid) \(.state) \(.number) \(.mergeCommit.oid // "-")"') > "$prs" 2>/dev/null
  fi
  awk -v s="$1" '$1 == s { print $2, $3, $4; exit }' "$prs"
}

# landed <commit> <main ref>...: HOW and WHERE, or 1. HOW is the row's words after WHERE, empty for the same commits.
landed() {
  local sha="$1" ref base squash state number merge; shift
  HOW=""
  for ref in "$@"; do
    git -C "$REPO" merge-base --is-ancestor "$sha" "$ref" 2>/dev/null && { WHERE="$ref"; return 0; }
  done
  for ref in "$@"; do
    # Merging it would change nothing, or each commit's patch is there already, or that of all its commits as one.
    base="$(git -C "$REPO" merge-base "$ref" "$sha" 2>/dev/null)" || continue
    squash="$(git -C "$REPO" commit-tree "$sha^{tree}" -p "$base" -m squash)"
    if [ "$(git -C "$REPO" merge-tree --write-tree "$ref" "$sha" 2>/dev/null)" = "$(git -C "$REPO" rev-parse "$ref^{tree}")" ] ||
      { [ -z "$(git -C "$REPO" rev-list --merges -1 "$ref..$sha")" ] && ! git -C "$REPO" cherry "$ref" "$sha" | grep -q '^+'; } ||
      [ "$(git -C "$REPO" cherry "$ref" "$squash" | cut -c1)" = - ]; then
      HOW=" under other commits"; WHERE="$ref"; return 0
    fi
  done
  read -r state number merge <<< "$(pull_request "$sha")"
  [ "$state" = MERGED ] || return 1
  for ref in "$@"; do
    git -C "$REPO" merge-base --is-ancestor "$merge" "$ref" 2>/dev/null && { HOW=" as pull request $number"; WHERE="$ref"; return 0; }
  done
  return 1
}

# unlanded_words <commit>: the commits no main branch has, newest first, each with the main commit of the same subject.
unlanded_words() {
  local sha="$1" count base line subject twin n=0 out="" state number _
  count="$(git -C "$REPO" rev-list --count "$sha" --not "${MAINS[@]}")"
  [ "${#busy[@]}" -eq 0 ] || { printf '%s not on %s' "$(plural "$count" commit)" "$(short_ref "${MAINS[0]}")"; return; }
  base="$(git -C "$REPO" merge-base "$sha" "${MAINS[0]}" 2>/dev/null)"
  while IFS= read -r line; do
    n=$((n + 1)); [ "$n" -le 4 ] || { out="$out, ..."; break; }
    subject="${line#* }"
    twin="$(git -C "$REPO" log --format='%h %s' "${MAINS[@]}" ${base:+"^$base"} | awk -v s="$subject" '{ h = $1; sub(/^[^ ]+ /, "") } $0 == s { print h; exit }')"
    out="$out${out:+, }${line%% *} \"$subject\"${twin:+ (same title on main: $twin)}"
  done < <(git -C "$REPO" log --no-merges --format='%h %s' "$sha" --not "${MAINS[@]}")
  read -r state number _ <<< "$(pull_request "$sha")"
  printf '%s not on %s, last %s%s: %s' "$(plural "$count" commit)" "$(short_ref "${MAINS[0]}")" "$(git -C "$REPO" log -1 --format=%cs "$sha")" \
    "${state:+, pull request $number $(printf '%s' "$state" | tr '[:upper:]' '[:lower:]')}" "$out"
}
short_ref() { local r="${1#refs/heads/}"; printf '%s' "${r#refs/remotes/}"; }

# dirty_tree <tree>: OWN, the uncommitted files whose content no main branch ever had, and SEEN, how many it had.
dirty_tree() {
  local tree="$1" entry code path hash
  OWN=() SEEN=0
  git -C "$tree" status --porcelain -z --untracked-files=all --ignore-submodules=dirty > "$WORK/status" 2>/dev/null || { OWN=("status unreadable"); return; }
  while IFS= read -r -d '' entry; do
    code="${entry:0:2}" path="${entry:3}"
    case "$code" in *[RC]*) IFS= read -r -d '' hash || : ;; esac
    if [ "${#OWN[@]}" -lt 200 ]; then
      case "$code" in
        '??'|' M'|'M '|'A ')
          if [ -f "$tree/$path" ] && [ ! -L "$tree/$path" ] && hash="$(git -C "$tree" hash-object -- "$path")" &&
            [ -n "$(git -C "$REPO" log -1 --format=%h --find-object="$hash" "${MAINS[@]}" -- ":(top,literal)$path" 2>/dev/null)" ]; then
            SEEN=$((SEEN + 1)); continue
          fi
          # A submodule at a commit main's own is past.
          if [ -d "$tree/$path" ] && git -C "$REPO/$path" merge-base --is-ancestor "$(git -C "$tree/$path" rev-parse HEAD)" \
            "$(git -C "$REPO" rev-parse "${MAINS[0]}:$path")" 2>/dev/null; then SEEN=$((SEEN + 1)); continue; fi ;;
        ' D'|'D ')
          if ! git -C "$REPO" cat-file -e "${MAINS[0]}:$path" 2>/dev/null; then SEEN=$((SEEN + 1)); continue; fi ;;
      esac
    fi
    OWN+=("$path")
  done < "$WORK/status"
}

# ignored_tree <tree>: IGNORED, the ignored entries that no build makes again and the main checkout does not hold alike.
ignored_tree() {
  local tree="$1" entry rebuilt name parts
  IGNORED=()
  while IFS= read -r -d '' entry; do
    rebuilt=""; IFS=/ read -r -a parts <<< "$entry"
    for name in "${parts[@]}"; do case "$REBUILT" in *" $name "*) rebuilt=1 ;; esac; done
    [ -z "$rebuilt" ] || continue
    case "$entry" in
      */) [ -n "$(find "$tree/$entry" -type f ! -name .DS_Store 2>/dev/null | head -1)" ] || continue
          if [ -d "$REPO/$entry" ] && ! diff -rq "$tree/$entry" "$REPO/$entry" 2>&1 | grep -qv "^Only in $REPO"; then continue; fi ;;
      *.log|*.pyc|*.tsbuildinfo|*.DS_Store|*.env.ports) continue ;;
      *) cmp -s "$tree/$entry" "$REPO/$entry" 2>/dev/null && continue ;;
    esac
    IGNORED+=("$entry")
  done < <(git -C "$tree" ls-files -z --others --ignored --exclude-standard --directory 2>/dev/null)
}

# submodule_work <tree>: what only the tree's own submodule checkouts hold, one line each.
submodule_work() {
  local tree="$1" path sub commit
  git -C "$tree" submodule foreach --quiet --recursive 'printf "%s\n" "$displaypath"' 2>/dev/null | while IFS= read -r path; do
    sub="$tree/$path"
    [ -e "$sub/.git" ] || continue
    # A checkout git never filled reads as every file deleted.
    if [ -n "$(find "$sub" -mindepth 1 -maxdepth 1 ! -name .git | head -1)" ] && [ -n "$(git -C "$sub" status --porcelain --untracked-files=all 2>&1)" ]; then
      echo "$path has uncommitted files"
    fi
    git -C "$sub" rev-parse -q --verify refs/stash >/dev/null && echo "$path has a stash"
    for commit in $(git -C "$sub" rev-list --max-count=50 HEAD --branches --not --remotes --tags 2>/dev/null); do
      [ -n "$(git -C "$REPO/$path" for-each-ref --count=1 --contains "$commit" 2>/dev/null)" ] ||
        { echo "$path has commit $(short "$commit") nobody else has"; break; }
    done
  done
}

# list_processes: the folder every running process stands in.
list_processes() { lsof -w -d cwd -Fpcn > "$WORK/cwd" 2>/dev/null; }

# tree_use <tree> <git dir>: BUSY, why the tree is in use, and FRESH, what changed in it lately.
tree_use() {
  local tree="$1" gitdir="$2" reason pid
  BUSY="" FRESH=""
  if [ -e "$gitdir/locked" ]; then
    reason="$(tr '\n' ' ' < "$gitdir/locked")"
    pid="$(printf '%s' "$reason" | sed -nE 's/.*pid[ :=]*([0-9]+).*/\1/p')"
    if [ -z "$pid" ] || ps -p "$pid" >/dev/null 2>&1; then BUSY="locked${reason:+: ${reason% }}"; fi
  fi
  [ -d "$tree" ] || return
  pid="$(awk -v t="$tree" '/^p/ { p = substr($0, 2) } /^c/ { c = substr($0, 2) } /^n/ { d = substr($0, 2); if (d == t || index(d, t "/") == 1) { print c " " p; exit } }' "$WORK/cwd")"
  [ -z "$pid" ] || BUSY="${BUSY:+$BUSY; }process $pid runs in it"
  FRESH="$({ find "$gitdir/logs/HEAD" -mmin "-$RECENT_MINUTES"
    find "$tree" -name node_modules -prune -o -name .git -prune -o -type f -mmin "-$RECENT_MINUTES" -print; } 2>/dev/null | head -1)"
  case "$FRESH" in "$gitdir"/*) FRESH="a commit or checkout" ;; "$tree"/*) FRESH="${FRESH#"$tree"/}" ;; esac
}

# --- the rows ---

# row <verdict> <item> <proof> <name> <local sha> <origin sha, when it may go> <tracked-only sha> <tree> <flags>
row() { printf '%s\n' "$1$SEP$KEY$SEP$2$SEP$3$SEP$4$SEP$5$SEP$6$SEP$7$SEP$8$SEP$9" >> "$WORK/rows"; }
item() { printf '%s%s@%s' "${PREFIX:+$PREFIX//}" "$1" "$(short "$2")"; }

# judge <name> <local sha> <origin sha> <tracked-only sha> <tree> <detached head>
judge() {
  local name="$1" loc="$2" org="$3" gone="$4" tree="$5" head="$6"
  local tip="${loc:-${org:-${gone:-$head}}}" gitdir="" where="" verdict=LANDED flags="" work names
  local has=() say=() why=() busy=()
  # A branch that never shared a commit with a main branch (gh-pages) is no leftover.
  [ -n "$head" ] || git -C "$REPO" merge-base "$tip" "${MAINS[0]}" >/dev/null 2>&1 || return 0
  [ -z "$tree" ] || has+=("worktree ${tree#"$ROOT"/}")
  [ -z "$loc" ] || has+=(branch)
  [ -z "$org" ] || has+=("on origin")
  [ -z "$gone" ] || has+=("gone from origin, last copy here")

  if [ -n "$tree" ]; then
    gitdir="$(tree_gitdir "$tree")"
    tree_use "$tree" "$gitdir"
    [ -z "$BUSY" ] || { busy+=("$BUSY"); flags="$flags busy"; }
    [ -z "$FRESH" ] || { busy+=("changed in the last 2 hours: $FRESH"); flags="$flags fresh"; }
  elif [ -n "$loc" ]; then
    [ -z "$(find "$COMMON/logs/refs/heads/$name" -mmin "-$RECENT_MINUTES" 2>/dev/null)" ] || { busy+=("moved in the last 2 hours"); flags="$flags fresh"; }
  elif [ -n "$org" ] && [ $(($(date +%s) - $(git -C "$REPO" log -1 --format=%ct "$org"))) -lt $((RECENT_MINUTES * 60)) ]; then
    busy+=("committed in the last 2 hours"); flags="$flags fresh"
  fi

  if [ -n "$head" ] && [ -n "$(git -C "$REPO" for-each-ref --count=1 --contains "$head" refs/heads refs/remotes refs/tags)" ]; then
    say+=("its commit is on $(short_ref "$(git -C "$REPO" for-each-ref --count=1 --contains "$head" --format='%(refname)' refs/heads refs/remotes refs/tags)")")
  elif landed "$tip" "${MAINS[@]}"; then
    where="$(short_ref "$WHERE")"
    say+=("on $where$HOW"); [ -z "$HOW" ] || flags="$flags keep"
  else
    why+=("$(unlanded_words "$tip")"); flags="$flags keep"
  fi
  if [ -n "$org" ]; then
    if [ "$org" != "$tip" ] && ! landed "$org" "${MAINS[@]}"; then
      why+=("origin's copy differs: $(unlanded_words "$org")"); flags="$flags keeporigin"
    elif [ "${#why[@]}" -eq 0 ] && ! { [ "${#ORIGIN_MAINS[@]}" -gt 0 ] && landed "$org" "${ORIGIN_MAINS[@]}"; }; then
      say+=("its copy on origin stays until $where is pushed"); org=""
    fi
  fi

  if [ -n "$tree" ]; then
    if [ ! -d "$tree" ]; then say+=("its folder is gone")
    else
      dirty_tree "$tree"
      [ "$SEEN" -eq 0 ] || say+=("$(plural "$SEEN" "uncommitted file") that ${where:-main} had or has")
      if [ "${#OWN[@]}" -gt 0 ]; then
        names="$(join ', ' "${OWN[@]:0:5}")"; [ "${#OWN[@]}" -le 5 ] || names="$names, ..."
        why+=("$(plural "${#OWN[@]}" "uncommitted file") found nowhere else: $names")
      fi
      [ $((SEEN + ${#OWN[@]})) -eq 0 ] || flags="$flags dirty"
      ignored_tree "$tree"
      if [ "${#IGNORED[@]}" -gt 0 ]; then
        names="$(join ', ' "${IGNORED[@]:0:5}")"; [ "${#IGNORED[@]}" -le 5 ] || names="$names, ..."
        why+=("ignored by git and only here: $names"); flags="$flags ignored"
      fi
      work="$(submodule_work "$tree")"
      [ -z "$work" ] || { why+=("submodule ${work//$'\n'/, }"); flags="$flags stuck"; }
    fi
  fi

  [ "${#why[@]}" -eq 0 ] || { verdict=CHECK; flags="$flags unproven"; }
  if [ "${#busy[@]}" -gt 0 ]; then verdict='IN USE'
  elif [ "$verdict" = LANDED ] && [ -n "$tree" ] && [ -d "$tree" ]; then
    say+=("$(du -sh "$tree" 2>/dev/null | awk '{ print $1 }') to free")
  fi
  row "$verdict" "$(item "$name" "$tip")" \
    "$(join ' + ' "${has[@]}"): $(join '; ' ${busy[@]+"${busy[@]}"} ${why[@]+"${why[@]}"} ${say[@]+"${say[@]}"})" \
    "$name" "$loc" "$org" "$gone" "$tree" "$flags "
}
# tree_gitdir <tree>: its git directory, known also when the folder is gone.
tree_gitdir() {
  local f
  for f in "$COMMON"/worktrees/*/gitdir; do [ "$(cat "$f" 2>/dev/null)" = "$1/.git" ] && { dirname "$f"; return; }; done
  git -C "$1" rev-parse --absolute-git-dir 2>/dev/null
}

judge_stash() {
  local sha="$1" subject="$2" ref file hash new=1 files
  for ref in "${MAINS[@]}"; do
    [ "$(git -C "$REPO" merge-tree --write-tree --merge-base="$sha^1" "$ref" "$sha" 2>/dev/null)" = "$(git -C "$REPO" rev-parse "$ref^{tree}")" ] && { new=""; break; }
  done
  if [ -z "$new" ] && git -C "$REPO" rev-parse -q --verify "$sha^3" >/dev/null; then
    while IFS="$TAB" read -r hash file; do
      hash="${hash##* }"
      [ -n "$(git -C "$REPO" log -1 --format=%h --find-object="$hash" "${MAINS[@]}" -- ":(top,literal)$file")" ] || { new=1; break; }
    done < <(git -C "$REPO" -c core.quotePath=false ls-tree -r "$sha^3")
  fi
  files="$({ git -C "$REPO" diff --name-only "$sha^1" "$sha"; git -C "$REPO" ls-tree -r --name-only "$sha^3" 2>/dev/null; } | awk 'NR <= 5 { o = o (NR > 1 ? ", " : "") $0 } END { print NR " file" (NR == 1 ? "" : "s") ": " o (NR > 5 ? ", ..." : "") }')"
  if [ -n "$new" ]; then row CHECK "$(item stash "$sha")" "\"$subject\", $(git -C "$REPO" log -1 --format=%cs "$sha"), $files" "" "$sha" "" "" "" " stash keep unproven "
  else row LANDED "$(item stash "$sha")" "\"$subject\": all its changes are on $(short_ref "$ref")" "" "$sha" "" "" "" " stash keep "; fi
}

# repo_state: the REPO row of the checkout itself; a submodule in step with origin gives none.
repo_state() {
  local branch up="" ahead behind n gitdir say=()
  branch="$(git -C "$REPO" symbolic-ref -q --short HEAD)"
  gitdir="$(git -C "$REPO" rev-parse --absolute-git-dir)"
  if [ -e "$gitdir/MERGE_HEAD" ] || [ -d "$gitdir/rebase-merge" ] || [ -d "$gitdir/rebase-apply" ]; then say+=("a merge or rebase stands unfinished"); fi
  if [ -e "$WORK/$KEY.none" ]; then say+=("no origin")
  elif [ ! -e "$WORK/$KEY.heads" ]; then say+=("ORIGIN DID NOT ANSWER, its branches are not judged")
  else
    if [ -n "$branch" ]; then up="refs/remotes/origin/$branch"; elif [ "${#ORIGIN_MAINS[@]}" -gt 0 ]; then up="${ORIGIN_MAINS[0]}"; fi
    if [ -n "$up" ] && git -C "$REPO" show-ref -q --verify "$up"; then
      ahead="$(git -C "$REPO" rev-list --count "$up..HEAD")" behind="$(git -C "$REPO" rev-list --count "HEAD..$up")"
      [ -n "$branch" ] || [ "$ahead" -eq 0 ] || [ -z "$(git -C "$REPO" for-each-ref --count=1 --contains HEAD refs/remotes/origin)" ] || ahead=0
      [ "$ahead" -eq 0 ] || say+=("$(plural "$ahead" commit) to push")
      [ "$behind" -eq 0 ] || say+=("$(plural "$behind" commit) to pull from $(short_ref "$up")")
    elif [ -n "$branch" ]; then say+=("$branch is not on origin"); fi
  fi
  git -C "$REPO" status --porcelain --ignore-submodules=dirty > "$WORK/status"
  n="$(($(wc -l < "$WORK/status")))"
  [ "$n" -eq 0 ] || say+=("$(plural "$n" "uncommitted file"): $(awk 'NR <= 5 { o = o (NR > 1 ? ", " : "") substr($0, 4) } END { print o (NR > 5 ? ", ..." : "") }' "$WORK/status")")
  [ -n "$branch" ] || [ -n "$PREFIX" ] || say+=("detached at $(short "$(git -C "$REPO" rev-parse HEAD)")")
  if [ -n "$PREFIX" ] && [ "${#say[@]}" -eq 0 ]; then echo "$PREFIX" >> "$WORK/instep"; return; fi
  [ "${#say[@]}" -gt 0 ] || say=("clean, in step with origin")
  row REPO "${PREFIX:-$REPO}${branch:+ [$branch]}" "$(join '; ' "${say[@]}")" "" "" "" "" "" ""
}

# use_repo <line of $WORK/repos>: everything the judging of one repository reads.
use_repo() {
  local name ref
  IFS="$SEP" read -r KEY ROOT PREFIX REPO <<< "$1"
  COMMON="$(git -C "$REPO" rev-parse --path-format=absolute --git-common-dir)"
  MAINS=() ORIGIN_MAINS=()
  for name in develop "$(git -C "$REPO" symbolic-ref -q --short refs/remotes/origin/HEAD | sed 's|^origin/||')" main master; do
    [ -n "$name" ] || continue
    for ref in "refs/heads/$name" "refs/remotes/origin/$name"; do
      git -C "$REPO" show-ref -q --verify "$ref" || continue
      case " ${MAINS[*]+${MAINS[*]}} " in *" $ref "*) continue ;; esac
      MAINS+=("$ref"); case "$ref" in refs/remotes/*) ORIGIN_MAINS+=("$ref") ;; esac
    done
  done
}

# judge_repo: every row of REPO.
judge_repo() {
  local name sha ref tree head branch mine org live="$WORK/$KEY.heads" current
  repo_state
  [ "${#MAINS[@]}" -gt 0 ] || { row CHECK "${PREFIX:-$REPO}" "no main branch found, nothing else judged" "" "" "" "" "" " stuck "; return; }
  current="$(git -C "$REPO" symbolic-ref -q HEAD)"

  # Worktrees: tree <tab> branch ref or empty <tab> head, the checkout itself left out.
  git -C "$REPO" worktree list --porcelain | awk -v OFS="$SEP" '/^worktree /{ t = substr($0, 10); n++ } /^HEAD /{ h = $2 } /^branch /{ b = $2 }
    /^$/ { if (n > 1) print t, b, h; b = "" }' > "$WORK/trees"
  git -C "$REPO" for-each-ref --format="%(refname)$SEP%(objectname)$SEP%(authoremail:trim)" refs/heads refs/remotes/origin > "$WORK/refs"
  mine="$(git -C "$REPO" config user.email)"

  while IFS="$SEP" read -r ref sha _; do
    case "$ref" in refs/heads/*) ;; *) continue ;; esac
    case " ${MAINS[*]} $current " in *" $ref "*) continue ;; esac
    name="${ref#refs/heads/}" org=""
    if grep -q "${TAB}$ref\$" "$live" 2>/dev/null; then
      # Another author's copy on origin is theirs.
      org="$(awk -F "$SEP" -v r="refs/remotes/origin/$name" -v m="$mine" '$1 == r && $3 == m { print $2 }' "$WORK/refs")"
    fi
    tree="$(awk -F "$SEP" -v b="$ref" '$2 == b { print $1; exit }' "$WORK/trees")"
    judge "$name" "$sha" "$org" "" "$tree" ""
  done < "$WORK/refs"

  while IFS="$SEP" read -r tree branch head; do
    [ -n "$branch" ] || judge "tree:${tree#"$ROOT"/}" "" "" "" "$tree" "$head"
  done < "$WORK/trees"

  if [ -e "$live" ]; then
    # Branches only origin has, or had: name, commit on origin, commit it had, and the count of other authors'.
    tr '\t' "$SEP" < "$live" | awk -F "$SEP" -v OFS="$SEP" -v m="$mine" -v mains=" ${ORIGIN_MAINS[*]+${ORIGIN_MAINS[*]}} " '
      NR == FNR { live[$2]; next }
      $1 ~ /^refs\/heads\// { local[$1]; next }
      $1 == "refs/remotes/origin/HEAD" || index(mains, " " $1 " ") { next }
      { name = substr($1, 21); head = "refs/heads/" name; if (head in local) next }
      $3 == m { print name, (head in live ? $2 : ""), (head in live ? "" : $2); next }
      head in live { if (++n <= 5) names = names (n > 1 ? ", " : "") name }
      END { if (n) print "", n, names (n > 5 ? ", ..." : "") }' - "$WORK/refs" > "$WORK/remote"
    while IFS="$SEP" read -r name org sha; do
      if [ -n "$name" ]; then judge "$name" "" "$org" "$sha" "" ""
      else row OTHERS "${PREFIX:-$REPO}" "$org on origin, not judged: $sha" "" "" "" "" "" ""; fi
    done < "$WORK/remote"
  fi

  while IFS="$TAB" read -r sha name; do [ -z "$sha" ] || judge_stash "$sha" "$name"; done < <(git -C "$REPO" stash list --format="%H$TAB%gs")
}

# gather <repo>...: judge every repository and submodule into $WORK/rows.
gather() {
  local dir root path n=0 line seen=" "
  : > "$WORK/rows"; : > "$WORK/repos"; : > "$WORK/instep"
  [ $# -gt 0 ] || set -- .
  for dir in "$@"; do
    root="$(main_checkout "$dir")" || die "$dir is in no git repository"
    case "$seen" in *" $root "*) continue ;; esac
    seen="$seen$root "
    n=$((n + 1)); printf '%s\n' "$n$SEP$root$SEP$SEP$root" >> "$WORK/repos"
    while IFS= read -r path; do
      [ -e "$root/$path/.git" ] || continue
      n=$((n + 1)); printf '%s\n' "$n$SEP$root$SEP$path$SEP$root/$path" >> "$WORK/repos"
    done < <(git -C "$root" submodule foreach --quiet --recursive 'printf "%s\n" "$displaypath"' 2>/dev/null)
  done
  while IFS= read -r line; do fetch_repo "${line##*"$SEP"}" "${line%%"$SEP"*}" & done < "$WORK/repos"
  list_processes
  [ -s "$WORK/cwd" ] || die "lsof shows no running processes, so nothing can be judged unused"
  wait
  while IFS= read -r line <&3; do use_repo "$line"; judge_repo; done 3< "$WORK/repos"
}

show() {
  local verdict
  for verdict in REPO LANDED CHECK 'IN USE' OTHERS; do
    awk -F "$SEP" -v v="$verdict" '$1 == v { printf "%-7s %s  %s\n", $1, $3, $4 }' "$WORK/rows"
  done
  [ ! -s "$WORK/instep" ] || echo "Submodules clean and in step with origin: $(paste -sd ' ' "$WORK/instep")"
  awk -F "$SEP" '{ n[$1]++ } END { printf "%d landed, %d to check, %d in use\n", n["LANDED"], n["CHECK"], n["IN USE"] }' "$WORK/rows"
}

# --- removal ---

keep_ref() { git -C "$REPO" update-ref "refs/kept/$1" "$2"; }

# save_edits <tree> <name>: every uncommitted file as one commit on the tree's, under refs/kept/.
save_edits() {
  local index="$WORK/index" tree sha
  cp "$(git -C "$1" rev-parse --path-format=absolute --git-path index)" "$index" &&
    GIT_INDEX_FILE="$index" git -C "$1" add -A 2>/dev/null && tree="$(GIT_INDEX_FILE="$index" git -C "$1" write-tree)" &&
    sha="$(git -C "$1" commit-tree "$tree" -p HEAD -m "uncommitted files of $1")" && keep_ref "$2" "$sha"
}

# drop_tree <tree> <name>: through the project's worktree.sh where it has one, which also ends the tree's ports and stack.
drop_tree() {
  local tree="$1" script=""
  if [ "$tree" = "$ROOT/.worktrees/${tree##*/}" ] && [ -z "$PREFIX" ] && [ -d "$tree" ]; then
    if [ -x "$ROOT/.claude/scripts/worktree.sh" ]; then script="$ROOT/.claude/scripts/worktree.sh"
    elif [ -e "$ROOT/.claude/scripts/worktree.conf" ]; then script="$SELF_DIR/worktree.sh"; fi
  fi
  if [ -e "$2/locked" ]; then git -C "$REPO" worktree unlock "$tree" || return 1; fi
  if [ -n "$script" ]; then (cd "$ROOT" && bash "$script" remove "${tree##*/}") > "$WORK/said" 2>&1
  else git -C "$REPO" worktree remove --force "$tree" > "$WORK/said" 2>&1; fi
  if [ $? -ne 0 ] || [ -d "$tree" ]; then return 1; fi
}

# remove_row: one row, its fields in V ITEM PROOF NAME LOC ORG GONE TREE FLAGS. Prints what went and how it comes back.
remove_row() {
  local kept back=() folder="" gitdir ref entry dest git="git -C $REPO"
  kept="$NAME@$(short "${LOC:-${ORG:-$GONE}}")"
  case "$FLAGS" in
    *' stash '*)
      keep_ref "stash@$(short "$LOC")" "$LOC" || return 1
      ref="$(git -C "$REPO" stash list --format="%H %gd" | awk -v s="$LOC" '$1 == s { print $2; exit }')"
      git -C "$REPO" stash drop -q "$ref" || return 1
      echo "REMOVED $ITEM"; echo "        back: $git stash store -m kept $LOC"; return ;;
  esac
  if [ -n "$TREE" ]; then
    gitdir="$(tree_gitdir "$TREE")" kept="${NAME#tree:}@$(short "$(git -C "$REPO" rev-parse "${LOC:-$(cat "$gitdir/HEAD")}")")"; kept="${kept#/}"
    # A detached head only this tree holds goes with it.
    [ -n "$LOC" ] || keep_ref "$kept" "$(cat "$gitdir/HEAD")" || return 1
    if [ -d "$TREE" ]; then
      case "$FLAGS" in *' ignored '*)
        ignored_tree "$TREE"; dest="$COMMON/kept/$kept"
        for entry in ${IGNORED[@]+"${IGNORED[@]}"}; do
          entry="${entry%/}"
          mkdir -p "$(dirname "$dest/$entry")" && mv "$TREE/$entry" "$dest/$entry" || return 1
        done
        back+=("ignored files: $dest") ;;
      esac
      case "$FLAGS" in *' dirty '*)
        save_edits "$TREE" "$kept-edits" || { echo "could not save its uncommitted files" > "$WORK/said"; return 1; }
        back+=("uncommitted files: $git worktree add --detach $TREE refs/kept/$kept-edits")
        # The project's worktree.sh refuses a dirty tree; every file is saved by now.
        git -C "$TREE" reset -q --hard && git -C "$TREE" clean -fdq || return 1
        # A reset leaves a submodule at its other commit; where this fails too, worktree.sh names it.
        git -C "$TREE" submodule --quiet update --no-fetch --force 2>/dev/null ;;
      esac
    fi
    if ! drop_tree "$TREE" "$gitdir"; then
      [ "${#back[@]}" -eq 0 ] || printf '        saved, %s\n' "${back[@]}"
      return 1
    fi
    # Printed last: it needs the branch back first.
    folder="worktree: $git worktree add $TREE ${LOC:+$NAME}$([ -n "$LOC" ] || echo "refs/kept/$kept")"
  fi
  case "$FLAGS" in *' keep '*) [ -n "$LOC$ORG$GONE" ] && { keep_ref "$kept" "${LOC:-${ORG:-$GONE}}" || return 1; } ;; esac
  case "$FLAGS" in *' keeporigin '*) keep_ref "$NAME@$(short "$ORG")" "$ORG" || return 1 ;; esac
  if [ -n "$LOC" ]; then
    # Refused by git when the branch moved since it was judged.
    git -C "$REPO" update-ref -d "refs/heads/$NAME" "$LOC" 2> "$WORK/said" || return 1
    git -C "$REPO" config --remove-section "branch.$NAME" 2>/dev/null
    back+=("branch: $git branch $NAME $LOC")
  fi
  if [ -n "$ORG" ]; then
    git -C "$REPO" push -q --no-verify --force-with-lease="refs/heads/$NAME:$ORG" origin ":refs/heads/$NAME" 2> "$WORK/said" || return 1
    back+=("on origin: $git push origin $ORG:refs/heads/$NAME")
  fi
  [ -z "$GONE" ] || { git -C "$REPO" update-ref -d "refs/remotes/origin/$NAME" "$GONE" || return 1; back+=("branch: $git branch $NAME $GONE"); }
  [ -z "$folder" ] || back+=("$folder")
  echo "REMOVED $ITEM  $PROOF"
  printf '        back, %s\n' "${back[@]}"
}

# still_so <row>: judge the item once more, right before it goes; the answer must not have changed.
still_so() {
  local rows="$WORK/rows" again
  case "$FLAGS" in *' stash '*) return 0 ;; esac
  [ -z "$TREE" ] || list_processes
  mv "$rows" "$WORK/rows.all"
  if [ -n "$LOC$ORG$GONE" ]; then judge "$NAME" "${LOC:+$(git -C "$REPO" rev-parse -q --verify "refs/heads/$NAME")}" "$ORG" "$GONE" "$TREE" ""
  else judge "$NAME" "" "" "" "$TREE" "$(cat "$(tree_gitdir "$TREE")/HEAD")"; fi
  again="$(awk -F "$SEP" '{ print $1 FS $3 FS $10 }' "$rows")"
  mv "$WORK/rows.all" "$rows"
  [ "$again" = "$V$SEP$ITEM$SEP$FLAGS" ]
}

remove() {
  local checked="" mine="" landed="" wanted=() item line refuse rc=0 found
  while [ $# -gt 0 ]; do
    case "$1" in
      --checked) checked=1 ;;
      --mine) mine=1 ;;
      landed) landed=1 ;;
      -*) die "unknown option $1; nothing removed" ;;
      *) wanted+=("$1") ;;
    esac
    shift
  done
  [ -n "$landed" ] || [ "${#wanted[@]}" -gt 0 ] || die "name the items to remove, or landed"
  [ -z "$landed" ] || while IFS= read -r item; do wanted+=("$item"); done < <(awk -F "$SEP" '$1 == "LANDED" { print $3 }' "$WORK/rows")
  [ "${#wanted[@]}" -gt 0 ] || { echo "nothing is landed"; return 0; }
  for item in "${wanted[@]}"; do
    line="$(awk -F "$SEP" -v i="$item" '$3 == i && $1 != "REPO" && $1 != "OTHERS" { print; exit }' "$WORK/rows")"
    if [ -z "$line" ]; then
      found="$(awk -F "$SEP" -v i="${item%@*}@" 'index($3, i) == 1 { print $3; exit }' "$WORK/rows")"
      if [ -z "$found" ]; then found="no such item"
      elif [ "${item%@*}" = "$item" ]; then found="name it as listed: $found"
      else found="it moved, now $found"; fi
      echo "STAYS   $item  $found"; rc=1; continue
    fi
    IFS="$SEP" read -r V KEY ITEM PROOF NAME LOC ORG GONE TREE FLAGS <<< "$line"
    use_repo "$(sed -n "${KEY}p" "$WORK/repos")"
    refuse=""
    case "$FLAGS" in *' stuck '*) refuse="land or push that submodule work first" ;; esac
    case "$FLAGS" in *' unproven '*) [ -n "$checked" ] || refuse="not proven landed" ;; esac
    case "$FLAGS" in *' fresh '*) [ -n "$mine" ] || refuse="in use" ;; esac
    case "$FLAGS" in *' busy '*) refuse="in use" ;; esac
    if [ -n "$refuse" ]; then echo "STAYS   $ITEM  $refuse: $PROOF"; rc=1; continue; fi
    if ! still_so; then echo "STAYS   $ITEM  it changed just now"; rc=1; continue; fi
    : > "$WORK/said"
    remove_row || { echo "STAYS   $ITEM  $(tail -3 "$WORK/said" | tr '\n' ' ')"; rc=1; }
  done
  return "$rc"
}

if [ "${1:-}" = remove ]; then
  shift
  repos=()
  while [ $# -gt 0 ] && [ "$1" != -- ]; do repos+=("$1"); shift; done
  [ "${1:-}" = -- ] || die "usage: housekeeping.sh remove [repo ...] -- landed | [--checked] [--mine] item ..."
  shift
  gather "${repos[@]+"${repos[@]}"}"
  remove "$@"
else
  case "${1:-}" in -h|--help) sed -n '2,/^set /{/^#/p;}' "${BASH_SOURCE[0]}"; exit 0 ;; -*) die "unknown option $1" ;; esac
  gather "$@"
  show
fi
