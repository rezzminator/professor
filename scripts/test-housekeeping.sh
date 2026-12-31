#!/usr/bin/env bash
# The machine-global housekeeping.sh on one repository with a submodule and a leftover of every kind: each is judged
# right with its reason, `landed` removes the proven ones and nothing else, a name takes the rest only with its flag,
# work in use or held by one submodule checkout never goes, and the printed lines bring back what went.
set -uo pipefail
SOURCE_ROOT="${SOURCE_ROOT:-$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)}"
SUT="$SOURCE_ROOT/templates/global/scripts/housekeeping.sh"
SHTEST_TAG=housekeeping
source "$SOURCE_ROOT/scripts/shtest.sh"
shtest_isolate_host
export GIT_AUTHOR_NAME=me GIT_AUTHOR_EMAIL=me@example.invalid GIT_COMMITTER_NAME=me GIT_COMMITTER_EMAIL=me@example.invalid
export GIT_CONFIG_COUNT=2 GIT_CONFIG_KEY_0=protocol.file.allow GIT_CONFIG_VALUE_0=always GIT_CONFIG_KEY_1=user.email GIT_CONFIG_VALUE_1=me@example.invalid
export GIT_AUTHOR_DATE='2026-01-05T10:00:00Z' GIT_COMMITTER_DATE='2026-01-05T10:00:00Z'
# No pull request is asked of GitHub.
mkdir -p "$T/bin" && printf '#!/bin/sh\nexit 1\n' > "$T/bin/gh" && chmod +x "$T/bin/gh" || exit 2
export PATH="$T/bin:$PATH"

# put <dir> <file> <text>: one commit of one file.
put() { printf '%s\n' "$3" > "$1/$2" && git -C "$1" add "$2" && git -C "$1" commit -q -m "$3"; }
flight() { git -C "$repo" worktree add -q -b "flight/$1" "$repo/.worktrees/$1" develop; }

# fixture <dir>: origin.git, plug.git and repo/, whose plugins/p is a checkout of plug.git, with one leftover per case.
fixture() {
  local root="$1" name w
  repo="$root/repo" plug="$root/repo/plugins/p"
  git init -q --bare -b develop "$root/origin.git" && git init -q --bare -b develop "$root/plug.git" && git init -q -b develop "$root/seed" || return 1
  put "$root/seed" lib.txt 'plugin base' && git -C "$root/seed" push -q "$root/plug.git" develop || return 1
  git init -q -b develop "$repo" && git -C "$repo" remote add origin "$root/origin.git" || return 1
  printf '.worktrees/\n.env.local\nnode_modules/\n' > "$repo/.gitignore"
  # With settings of its own, a flight goes through worktree.sh; the plugin's and the detached one go through git.
  mkdir -p "$repo/.claude/scripts" && printf 'main-branch = develop\nbranch-prefix = flight\n' > "$repo/.claude/scripts/worktree.conf" || return 1
  printf 'note, first draft\n' > "$repo/note.txt"
  git -C "$repo" submodule add -q "$root/plug.git" plugins/p && git -C "$repo" add -A && git -C "$repo" commit -q -m base || return 1
  put "$repo" note.txt 'note, final' && git -C "$repo" push -q -u origin develop || return 1

  # Finished: the same commits, pushed; two commits landed as one, changed again since; a detached one elsewhere.
  flight "done" && put "$repo/.worktrees/done" done.txt 'add done' && git -C "$repo/.worktrees/done" push -q origin flight/done &&
    git -C "$repo" merge -q --ff-only flight/done || return 1
  flight squashed && put "$repo/.worktrees/squashed" sq.txt 'squash one' && put "$repo/.worktrees/squashed" sq.txt 'squash two' &&
    git -C "$repo" merge -q --squash flight/squashed >/dev/null && git -C "$repo" commit -q -m 'squashed flight' && put "$repo" sq.txt 'changed since' || return 1
  git -C "$repo" worktree add -q --detach "$root/look" develop || return 1
  # On origin alone: mine and finished, mine and not, another author's.
  git -C "$repo" push -q origin develop develop:refs/heads/ci-tmp/done || return 1
  flight away && put "$repo/.worktrees/away" away.txt 'only on origin' && git -C "$repo/.worktrees/away" push -q origin flight/away &&
    git -C "$repo" worktree remove "$repo/.worktrees/away" && git -C "$repo" branch -q -D flight/away || return 1
  git -C "$root/seed" fetch -q "$root/origin.git" develop && git -C "$root/seed" checkout -q -b theirs FETCH_HEAD &&
    GIT_AUTHOR_EMAIL=other@example.invalid put "$root/seed" their.txt 'their work' && git -C "$root/seed" push -q "$root/origin.git" theirs || return 1

  # At the main branch's own tip, told apart only by what is in the folder or runs there.
  for name in dirty copied ignored locked deadlock live recent subwork pinned; do flight "$name" || return 1; done
  printf 'nowhere else\n' > "$repo/.worktrees/dirty/new.txt"
  printf 'note, first draft\n' > "$repo/.worktrees/copied/note.txt"
  mkdir -p "$repo/.worktrees/ignored/node_modules" && echo x > "$repo/.worktrees/ignored/node_modules/x" && echo KEY=1 > "$repo/.worktrees/ignored/.env.local"
  git -C "$repo" worktree lock --reason 'kept for the demo' "$repo/.worktrees/locked" &&
    git -C "$repo" worktree lock --reason 'agent (pid 99999999)' "$repo/.worktrees/deadlock" || return 1
  w="$repo/.worktrees/subwork"
  git -C "$w" submodule update -q --init && put "$w/plugins/p" only.txt 'plugin work nobody has' || return 1
  flight open && put "$repo/.worktrees/open" open.txt 'half a feature' || return 1

  # The plugin's own leftovers.
  git -C "$plug" worktree add -q -b fix/landed "$repo/.worktrees/p-landed" && put "$repo/.worktrees/p-landed" fix.txt 'plugin fix' &&
    git -C "$plug" merge -q --ff-only fix/landed && git -C "$plug" push -q origin develop || return 1
  # Its plugin checkout is at a commit main pins later.
  w="$repo/.worktrees/pinned"
  git -C "$w" submodule update -q --init && git -C "$w/plugins/p" fetch -q && git -C "$w/plugins/p" checkout -q --detach origin/develop || return 1
  git -C "$plug" checkout -q -b fix/open && put "$plug" idea.txt 'plugin idea' && git -C "$plug" checkout -q develop || return 1

  # Stashes: one main has by now, one it has not.
  echo 'changed since' > "$repo/late.txt" && git -C "$repo" add late.txt && git -C "$repo" stash push -q -m landed-later && put "$repo" late.txt 'changed since' &&
    echo 'try' > "$repo/note.txt" && git -C "$repo" stash push -q -m experiment || return 1
  git -C "$repo" add plugins/p && git -C "$repo" commit -q -m 'bump p' && git -C "$repo" push -q origin develop || return 1

  # Everything is a day old, but for one file.
  find "$root" -exec touch -h -t 202601060000 {} + && echo '// now' > "$repo/.worktrees/recent/done.txt" &&
    git -C "$repo/.worktrees/recent" commit -qam 'just now' && git -C "$repo" merge -q flight/recent -m 'take recent' && git -C "$repo" push -q origin develop
}

run() { (cd "$repo" && /bin/bash "$SUT" "$@") > "$T/out" 2>&1; rc=$?; }
# judged <item> <verdict> <words>: the row of that item says both.
judged() {
  local line; line="$(grep -E "^[A-Z ]{7} $1@" "$T/out")"
  case "$line" in "$2"*"$3"*) ok "$1: $2, $3" ;; *) bad "$1: $2, $3" "row: $line" ;; esac
}
id() { grep -oE "(^|[ /])$1@[0-9a-f]{9}" "$T/list" | head -1 | tr -d ' '; }
there() { git -C "$repo" show-ref -q --verify "$1"; }

root="$(cd "$T" && pwd -P)/f"; mkdir -p "$root"
fixture "$root" || { echo "$SHTEST_TAG: the fixture did not build" >&2; exit 2; }
(cd "$repo/.worktrees/live" && shtest_hold housekeeping) & live=$!

run; cp "$T/out" "$T/list"
eq 'listing: exit 0' 0 "$rc"
judged flight/done LANDED 'worktree .worktrees/done + branch + on origin: on develop'
judged flight/squashed LANDED 'on develop under other commits'
judged "tree:$root/look" LANDED 'its commit is on'
judged ci-tmp/done LANDED 'on origin: on develop'
judged flight/away CHECK '"only on origin"'
judged flight/dirty CHECK '1 uncommitted file found nowhere else: new.txt'
judged flight/copied LANDED '1 uncommitted file that develop had or has'
judged flight/pinned LANDED '1 uncommitted file that develop had or has'
judged flight/ignored CHECK 'ignored by git and only here: .env.local'
judged flight/locked 'IN USE' 'locked: kept for the demo'
judged flight/deadlock LANDED 'on develop'
judged flight/live 'IN USE' 'runs in it'
judged flight/recent 'IN USE' 'changed in the last 2 hours'
judged flight/subwork CHECK 'submodule plugins/p has commit'
judged flight/open CHECK '1 commit not on develop'
judged plugins/p//fix/landed LANDED 'worktree .worktrees/p-landed + branch: on develop'
judged plugins/p//fix/open CHECK '"plugin idea"'
eq 'stashes: one landed, one not' '1 1' "$(grep -c '^LANDED  stash@.*landed-later' "$T/out") $(grep -c '^CHECK   stash@.*experiment' "$T/out")"
eq "another author's branch is only named" 1 "$(grep -c '^OTHERS .*: theirs$' "$T/out")"

printf 'more\n' > "$repo/.worktrees/open/open.txt" && git -C "$repo/.worktrees/open" commit -qam more
run remove -- --checked --mine "$(id flight/open)"
if [ "$rc" = 1 ] && grep -q '^STAYS .*it moved, now flight/open@' "$T/out" && [ -d "$repo/.worktrees/open" ]; then ok 'a branch that moved since it was listed stays'
else bad 'a branch that moved since it was listed stays' "rc=$rc $(cat "$T/out")"; fi

run remove -- --checked --mine "$(id flight/locked)" "$(id flight/live)" "$(id flight/subwork)"
eq 'locked, live and submodule-only work stay whatever the flags' '1 3' "$rc $(grep -c '^STAYS' "$T/out")"
run remove -- "$(id flight/dirty)" "$(id flight/recent)"
eq 'unproven and recent stay without their flags' '1 2' "$rc $(grep -c '^STAYS' "$T/out")"

run remove -- landed; cp "$T/out" "$T/gone"
eq 'landed: exit 0' 0 "$rc"
eq 'landed: every proven item went' "$(grep '^LANDED' "$T/list" | awk '{ print $2 }' | sort)" "$(awk '/^REMOVED/ { print $2 }' "$T/gone" | sort)"
eq 'landed: the worktrees left are the unproven and the used' 'dirty ignored live locked open recent subwork' "$(cd "$repo/.worktrees" && echo *)"
eq 'landed: origin keeps the unlanded and the foreign branch' 'develop flight/away theirs' "$(git -C "$root/origin.git" for-each-ref --format='%(refname:short)' refs/heads | paste -sd ' ' -)"

run remove -- --checked "$(id flight/dirty)" "$(id flight/ignored)" "$(id flight/away)" "$(id plugins/p//fix/open)" nothing@123456789
eq 'named with --checked: exit 1 only for the name that is none' 1 "$rc"
stash="$(awk '$1 == "CHECK" && $2 ~ /^stash@/ { print $2 }' "$T/list")"
run remove -- --mine --checked "$stash" "$(id flight/recent)"
eq '--mine takes what changed lately, --checked the open stash' '0 2' "$rc $(grep -c '^REMOVED' "$T/out")"
cat "$T/out" >> "$T/gone"

# What went comes back by the printed lines alone.
sed -n 's/^ *back[:,] .*\(git -C .*\)$/\1/p' "$T/gone" | awk '!/--detach/' > "$T/back.sh"
eq 'every line that brings something back runs' 0 "$(/bin/bash -e "$T/back.sh" >/dev/null 2>&1; echo $?)"
if [ -d "$repo/.worktrees/done" ] && [ -d "$root/look" ] && there refs/heads/flight/done && there refs/heads/flight/squashed && git -C "$root/origin.git" show-ref -q --verify refs/heads/flight/done && [ "$(git -C "$repo" stash list | wc -l)" -eq 2 ]; then
  ok 'worktrees, branches, the copy on origin and both stashes are back'
else bad 'worktrees, branches, the copy on origin and both stashes are back' "$(cat "$T/back.sh")"; fi
eq 'uncommitted edits are kept' 'nowhere else' "$(git -C "$repo" show "$(git -C "$repo" for-each-ref --format='%(refname)' 'refs/kept/flight/dirty*-edits')":new.txt 2>/dev/null)"
eq 'ignored files are kept' KEY=1 "$(cat "$repo"/.git/kept/flight/ignored@*/.env.local 2>/dev/null)"

kill "$live"; wait "$live" 2>/dev/null
run remove -- "$(id flight/live)"; eq 'a landed one goes once nothing runs in it' 0 "$rc"
run remove -- landed --wrong; eq 'an unknown option removes nothing' 2 "$rc"
shtest_end
