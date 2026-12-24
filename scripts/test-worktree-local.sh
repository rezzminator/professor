#!/usr/bin/env bash
# This repo's own worktree script: create populates every plugin (from the main checkout's copy when
# the plugin's remote lacks the gitlink, a WARN either way it falls back), land only fast-forwards
# develop and never commits a plugin checkout behind its pin, sync brings a clean plugin to the merged
# pin, remove keeps plugin work, commit takes exactly the files named and leaves the rest of the index alone.
set -uo pipefail
SOURCE_ROOT="${SOURCE_ROOT:-$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)}"
SUT="${1:-$SOURCE_ROOT/.claude/scripts/worktree.sh}"
SHTEST_TAG=worktree-local
source "$SOURCE_ROOT/scripts/shtest.sh"
shtest_isolate_host
export GIT_AUTHOR_NAME=fixture GIT_AUTHOR_EMAIL=fixture@example.invalid GIT_COMMITTER_NAME=fixture GIT_COMMITTER_EMAIL=fixture@example.invalid
export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=protocol.file.allow GIT_CONFIG_VALUE_0=always
g() { /usr/bin/git -C "$1" -c commit.gpgsign=false "${@:2}"; }
remote="$T/plugin-remote"; repo="$T/repo space"
g "$T" init -q -b develop "$remote" && printf 'v1\n' > "$remote/lib.txt" && g "$remote" add lib.txt && g "$remote" commit -q -m v1 || exit 2
g "$T" init -q -b develop "$repo" && printf 'base\n' > "$repo/base.txt" || exit 2
mkdir -p "$repo/.claude/scripts" && cp "$SUT" "$repo/.claude/scripts/worktree.sh" || exit 2
printf '.worktrees/\n' > "$repo/.gitignore"
g "$repo" submodule add -q "$remote" plugins/p && g "$repo" config -f .gitmodules submodule.plugins/p.ignore dirty || exit 2
g "$repo" add -A && g "$repo" commit -q -m base || exit 2
invoke() { (cd "$repo" && bash .claude/scripts/worktree.sh "$@") > "$T/out" 2>&1; rc=$?; out="$(cat "$T/out")"; }
has_branch() { g "$repo" show-ref --verify --quiet "refs/heads/flight/$1"; }
# commit_in <name>: one committed change on the flight's branch; tip is its commit.
commit_in() { printf '%s\n' "$1" > "$repo/.worktrees/$1/work.txt" && g "$repo/.worktrees/$1" add work.txt && g "$repo/.worktrees/$1" commit -q -m "$1" && tip="$(g "$repo/.worktrees/$1" rev-parse HEAD)" || exit 2; }

invoke create clean
w="$repo/.worktrees/clean"
if [[ "$rc" -eq 0 && "$(g "$w" symbolic-ref --short HEAD)" == flight/clean && "$(cat "$w/plugins/p/lib.txt" 2>&1)" == v1 ]]; then
  ok 'create: a flight worktree on flight/<name> from develop, its plugin populated'
else bad 'create: a flight worktree on flight/<name> from develop, its plugin populated' "rc=$rc; out=$out"; fi
invoke create clean
if [[ "$rc" -ne 0 && "$out" == 'Error: branch flight/clean already exists; nothing created' ]]; then
  ok 'create: an existing branch refuses in one line'
else bad 'create: an existing branch refuses in one line' "rc=$rc; out=$out"; fi
commit_in clean
invoke land clean
if [[ "$rc" -eq 0 && "$(g "$repo" rev-parse develop)" == "$tip" && ! -d "$w" && "$out" == *'Landed: flight/clean on develop'* ]] && ! has_branch clean; then
  ok 'land: a clean branch fast-forwards develop, then the worktree and branch are removed'
else bad 'land: a clean branch fast-forwards develop, then the worktree and branch are removed' "rc=$rc; out=$out"; fi

# A gitlink the plugin's remote does not hold: only the main checkout's copy has the commit.
printf 'v2\n' > "$repo/plugins/p/lib.txt" && g "$repo/plugins/p" commit -q -am v2 && g "$repo" commit -q -am 'bump p' || exit 2
local_sha="$(g "$repo/plugins/p" rev-parse HEAD)"
# warned <line>: create printed the WARN line twice — on stderr when it happened and in the summary.
warned() { [[ "$(grep -cxF "$1" "$T/out")" == 2 ]]; }
local_warn="WARN submodule plugins/p: pinned ${local_sha:0:12} not fetchable from remote — initialised from local clone $repo/plugins/p (push it)"
invoke create fallback
if [[ "$rc" -eq 0 && "$out" == *'Worktree ready:'* && "$(g "$repo/.worktrees/fallback/plugins/p" rev-parse HEAD 2>&1)" == "$local_sha" ]] && warned "$local_warn"; then
  ok "create: a plugin whose remote lacks the gitlink inits from the main checkout's copy, WARN on stderr and in the summary, exit 0"
else bad "create: a plugin whose remote lacks the gitlink inits from the main checkout's copy, WARN on stderr and in the summary, exit 0" "rc=$rc; out=$out"; fi
mv "$remote" "$remote.gone" || exit 2
invoke create offline
if [[ "$rc" -eq 0 && "$(g "$repo/.worktrees/offline/plugins/p" rev-parse HEAD 2>&1)" == "$local_sha" ]] && warned "$local_warn"; then
  ok "create: a plugin whose remote cannot be cloned at all clones from the main checkout's copy"
else bad "create: a plugin whose remote cannot be cloned at all clones from the main checkout's copy" "rc=$rc; out=$out"; fi
mv "$repo/plugins/p/.git" "$T/p.git.away" || exit 2
invoke create unserved
mv "$T/p.git.away" "$repo/plugins/p/.git" && mv "$remote.gone" "$remote" || exit 2
if [[ "$rc" -eq 0 && "$out" == *'Worktree ready: '"$repo/.worktrees/unserved"* && ! -e "$repo/.worktrees/unserved/plugins/p/lib.txt" && "$(grep -cE "^WARN submodule plugins/p: not initialised \\(no local clone at $repo/plugins/p; .+\\) — worktree created without it$" "$T/out")" == 2 ]]; then
  ok "create: a plugin neither its remote nor the main checkout serves leaves it empty, WARN on stderr and in the summary, exit 0"
else bad "create: a plugin neither its remote nor the main checkout serves leaves it empty, WARN on stderr and in the summary, exit 0" "rc=$rc; out=$out"; fi

invoke create dirty
w="$repo/.worktrees/dirty"; before="$(g "$repo" rev-parse develop)"
printf 'uncommitted\n' > "$w/base.txt"
invoke land dirty
if [[ "$rc" -ne 0 && "$(cat "$w/base.txt")" == uncommitted && "$(g "$repo" rev-parse develop)" == "$before" && "$out" == "Error: $w has uncommitted changes; pass -m <message> to commit them; nothing landed" ]]; then
  ok 'land: a dirty worktree without -m refuses in one line, landing nothing'
else bad 'land: a dirty worktree without -m refuses in one line, landing nothing' "rc=$rc; out=$out"; fi
printf 'plugin edit\n' > "$w/plugins/p/lib.txt"
invoke land dirty -m 'leftover'
if [[ "$rc" -ne 0 && "$(g "$w" log -1 --format=%s)" == leftover && "$(g "$repo" rev-parse develop)" == "$before" && "$out" == *'still dirty after the commit'*'nothing landed' && "$(cat "$w/plugins/p/lib.txt")" == 'plugin edit' ]]; then
  ok 'land: -m commits what it can, then an edit inside a plugin (ignore = dirty) still refuses, landing nothing'
else bad 'land: -m commits what it can, then an edit inside a plugin (ignore = dirty) still refuses, landing nothing' "rc=$rc; out=$out"; fi
g "$w/plugins/p" checkout -q -- lib.txt || exit 2
invoke land dirty -m 'unused'
if [[ "$rc" -eq 0 && "$(g "$repo" log -1 --format=%s develop)" == leftover && "$(g "$repo" show develop:base.txt)" == uncommitted && ! -d "$w" ]]; then
  ok 'land: the committed leftover lands once the plugin is clean'
else bad 'land: the committed leftover lands once the plugin is clean' "rc=$rc; out=$out"; fi

invoke create moved
commit_in moved
printf 'moved\n' > "$repo/moved.txt" && g "$repo" add moved.txt && g "$repo" commit -q -m moved || exit 2
moved="$(g "$repo" rev-parse develop)"
invoke land moved
if [[ "$rc" -ne 0 && "$(g "$repo" rev-parse develop)" == "$moved" && "$(g "$repo" rev-parse flight/moved)" == "$tip" && -d "$repo/.worktrees/moved" && "$out" == 'Error: develop has commits flight/moved lacks; run sync moved first; flight/moved keeps its commits; nothing landed' ]]; then
  ok 'land: a develop that moved refuses in one line, keeping the branch, its commit and the worktree'
else bad 'land: a develop that moved refuses in one line, keeping the branch, its commit and the worktree' "rc=$rc; out=$out"; fi

invoke create locked
commit_in locked
g "$repo" worktree lock --reason 'gate running' "$repo/.worktrees/locked" || exit 2
invoke land locked
if [[ "$rc" -eq 0 && "$(g "$repo" rev-parse develop)" == "$tip" && -d "$repo/.worktrees/locked" && "$out" == *"Worktree kept (locked): $repo/.worktrees/locked — gate running"* ]] && has_branch locked; then
  ok 'land: a locked worktree lands and is kept with its branch'
else bad 'land: a locked worktree lands and is kept with its branch' "rc=$rc; out=$out"; fi

invoke create unpushed
w="$repo/.worktrees/unpushed"
# A commit on a plugin branch with HEAD back on the gitlink: status is clean, the commit lives only here.
recorded="$(g "$w/plugins/p" rev-parse HEAD)" || exit 2
g "$w/plugins/p" switch -q -c feature && printf 'local only\n' > "$w/plugins/p/lib.txt" && g "$w/plugins/p" commit -q -am local || exit 2
g "$w/plugins/p" checkout -q --detach "$recorded" || exit 2
invoke remove unpushed --delete-branch
if [[ "$rc" -ne 0 && -d "$w/plugins/p" && "$out" == *'plugin work only this worktree holds'*'nothing removed'* ]] && has_branch unpushed; then
  ok 'remove: a plugin commit on no remote and absent from the main copy refuses removal'
else bad 'remove: a plugin commit on no remote and absent from the main copy refuses removal' "rc=$rc; out=$out"; fi
invoke remove fallback --delete-branch
if [[ "$rc" -eq 0 && ! -d "$repo/.worktrees/fallback" && "$out" == *'Branch deleted: flight/fallback'* ]]; then
  ok "remove: a plugin commit the main checkout's copy holds is removed with --force, branch deleted"
else bad "remove: a plugin commit the main checkout's copy holds is removed with --force, branch deleted" "rc=$rc; out=$out"; fi
invoke remove unpushed --discard
if [[ "$rc" -eq 2 && -d "$w" && "$out" == 'Error: unknown removal option: --discard (discarding is gitter'"'"'s); nothing removed' ]]; then
  ok 'remove: --discard is refused, discarding stays gitter'"'"'s'
else bad 'remove: --discard is refused, discarding stays gitter'"'"'s' "rc=$rc; out=$out"; fi

# develop moves the plugin's pin forward (v3 descends from the old pin, both on its remote) while the
# flights lag and follow still hold checkouts at the old pin.
for f in lag follow; do invoke create "$f"; [[ "$rc" -eq 0 ]] || { echo "test-worktree-local: setup failure: create $f: $out" >&2; exit 2; }; done
pinned="$(g "$repo/plugins/p" rev-parse HEAD)" || exit 2
printf 'v3\n' > "$repo/plugins/p/lib.txt" && g "$repo/plugins/p" commit -q -am v3 && g "$repo/plugins/p" push -q origin HEAD:refs/heads/next && g "$repo" commit -q -am 'bump p v3' || exit 2
moved_pin="$(g "$repo/plugins/p" rev-parse HEAD)" && before="$(g "$repo" rev-parse develop)" || exit 2
w="$repo/.worktrees/lag"
g "$w" merge -q --ff-only develop && printf 'lag\n' > "$w/work.txt" || exit 2
invoke land lag -m 'leftover'
if [[ "$rc" -ne 0 && "$out" == "Error: plugins/p is checked out at ${pinned:0:12}, behind its pin ${moved_pin:0:12} on flight/lag; committing it would roll the pin back — run git -C $w submodule update -- plugins/p; nothing landed" && "$(g "$repo" rev-parse develop)" == "$before" && "$(g "$repo" rev-parse flight/lag)" == "$before" && -f "$w/work.txt" && -z "$(g "$w" diff --cached --name-only)" ]]; then
  ok 'land: -m with a plugin checkout behind its pin refuses in one line, staging, committing and landing nothing'
else bad 'land: -m with a plugin checkout behind its pin refuses in one line, staging, committing and landing nothing' "rc=$rc; out=$out"; fi
w="$repo/.worktrees/follow"
invoke sync follow
if [[ "$rc" -eq 0 && "$out" == *'Synced flight/follow with develop: 1 commits' && "$(g "$w/plugins/p" rev-parse HEAD)" == "$moved_pin" && -z "$(g "$w" status --porcelain --ignore-submodules=none)" ]]; then
  ok 'sync: a clean plugin checkout at the old pin follows the merged pin'
else bad 'sync: a clean plugin checkout at the old pin follows the merged pin' "rc=$rc; out=$out; plugin at $(g "$w/plugins/p" rev-parse HEAD 2>&1)"; fi
# The flight's own plugin commit, ahead of its pin and on the remote, so removal keeps nothing.
printf 'v4\n' > "$w/plugins/p/lib.txt" && g "$w/plugins/p" commit -q -am v4 && g "$w/plugins/p" push -q origin HEAD:refs/heads/ahead && printf 'ahead\n' > "$w/work.txt" || exit 2
ahead="$(g "$w/plugins/p" rev-parse HEAD)" || exit 2
invoke land follow -m 'ahead'
if [[ "$rc" -eq 0 && "$(g "$repo" rev-parse develop:plugins/p)" == "$ahead" && "$(g "$repo" log -1 --format=%s develop)" == ahead && ! -d "$w" ]]; then
  ok 'land: -m with a plugin checkout ahead of its pin commits the moved pin and lands'
else bad 'land: -m with a plugin checkout ahead of its pin commits the moved pin and lands' "rc=$rc; out=$out"; fi
invoke create ghost
w="$repo/.worktrees/ghost"; ghost=0123456789abcdef0123456789abcdef01234567
[[ "$rc" -eq 0 ]] && g "$w" update-index --cacheinfo "160000,$ghost,plugins/p" && g "$w" commit -q -m ghost && printf 'ghost\n' > "$w/work.txt" || exit 2
before="$(g "$repo" rev-parse develop)" && tip="$(g "$w" rev-parse HEAD)" || exit 2
invoke land ghost -m 'ghost'
if [[ "$rc" -ne 0 && "$out" == "Error: could not tell whether plugins/p at ${ahead:0:12} is behind its pin ${ghost:0:12} on flight/ghost (object missing?); nothing landed" && "$(g "$repo" rev-parse develop)" == "$before" && "$(g "$w" rev-parse HEAD)" == "$tip" ]]; then
  ok 'land: -m with a pin the plugin cannot resolve refuses, an ancestry check that cannot run never passing'
else bad 'land: -m with a pin the plugin cannot resolve refuses, an ancestry check that cannot run never passing' "rc=$rc; out=$out"; fi
# commit: exactly the files named, in the main checkout, a worktree or a submodule of either.
pin="$(g "$repo" rev-parse HEAD:plugins/p)" && g "$repo/plugins/p" fetch -q origin && g "$repo/plugins/p" checkout -q -B develop "$pin" || exit 2
# state <checkout>: its commit, index and status; an intent-to-add entry left behind shows in it.
state() { g "$1" rev-parse HEAD; g "$1" ls-files -s; g "$1" status --porcelain --untracked-files=all; }
# held <checkout>: the name-status lines of its last commit, comma-joined.
held() { g "$1" show --format= --name-status --no-renames HEAD | tr '\t\n' ' ,'; }
# refuses <label> <checkout> <error text> <commit arguments>...: one line, after what `above` says git, a hook
# or cat printed first; nothing committed, index as before.
refuses() {
  local label="commit: refuses $1" at="$2" want="${above:-}Error: $3; nothing committed" was; shift 3
  was="$(state "$at")"
  invoke commit "$@"
  if [[ "$rc" -ne 0 && "$out" == "$want" && "$(state "$at")" == "$was" ]]; then ok "$label"
  else bad "$label" "rc=$rc; out=$out" "want=$want" "$(diff <(printf '%s\n' "$was") <(state "$at"))"; fi
}
# commits <label> <checkout> <held> <commit arguments>...: one commit on top, holding exactly <held>.
commits() {
  local label="commit: $1" at="$2" want="$3" was; shift 3
  was="$(g "$at" rev-parse HEAD)"
  invoke commit "$@"
  if [[ "$rc" -eq 0 && "$(g "$at" rev-parse HEAD^)" == "$was" && "$(held "$at")" == "$want" ]]; then ok "$label"
  else bad "$label" "rc=$rc; out=$out; held=$(held "$at")"; fi
}
mkdir -p "$repo/sub dir" && for f in gone theirs loose dropped 'sub dir/kept'; do printf 'x\n' > "$repo/$f.txt"; done || exit 2
g "$repo" add -A && g "$repo" commit -q -m 'commit fixture' || exit 2
# Another chat's work: a staged edit with a later one on top, a staged new file, an unstaged edit, an
# untracked file whose name the glob-like path would match.
printf 'staged\n' > "$repo/theirs.txt" && printf 'new\n' > "$repo/theirs-new.txt" && g "$repo" add theirs.txt theirs-new.txt || exit 2
printf 'later\n' > "$repo/theirs.txt" && printf 'edit\n' > "$repo/loose.txt" && printf 'u\n' > "$repo/slug.txt" || exit 2
theirs="$(g "$repo" status --porcelain)"; staged="$(g "$repo" diff --cached)"
for f in base 'sub dir/a b' '[slug]*'; do printf 'mine\n' > "$repo/$f.txt"; done && rm "$repo/gone.txt" || exit 2
invoke commit -m 'plain commit' -- base.txt 'sub dir/a b.txt' '[slug]*.txt' "$repo/sub dir/../gone.txt" ./base.txt
want="Committed: $(g "$repo" rev-parse --short=12 HEAD) plain commit on develop"$'\nA\t[slug]*.txt\nM\tbase.txt\nD\tgone.txt\nA\tsub dir/a b.txt\nLeft uncommitted: 4 paths'
if [[ "$rc" -eq 0 && "$out" == "$want" && "$(g "$repo" status --porcelain)" == "$theirs" && "$(g "$repo" diff --cached)" == "$staged" ]]; then
  ok "commit: a new, a modified and a deleted file, one with a space, one spelled like a glob, beside another chat's staged and unstaged work left as it was"
else bad "commit: a new, a modified and a deleted file, one with a space, one spelled like a glob, beside another chat's staged and unstaged work left as it was" "rc=$rc; out=$out" "$(g "$repo" status --porcelain)"; fi

# Every refusal below names a changed file, so only the fault under test stops it.
printf 'next\n' > "$repo/base.txt" && printf 'n\n' > "$repo/fresh.txt" && printf 'x\n' > "$T/outside.txt" && printf '/*.log\n' >> "$repo/.git/info/exclude" && printf 'l\n' > "$repo/ignored.log" || exit 2
refuses 'no path' "$repo" 'no path named after --' -m m --
refuses 'paths without --' "$repo" 'unknown commit option: base.txt (paths follow --)' -m m base.txt
refuses 'the whole checkout' "$repo" "path '.' names the whole checkout; name each file" -m m -- base.txt .
refuses 'a directory' "$repo" 'sub dir is a directory; name each file' -m m -- base.txt 'sub dir/'
unchanged='has no change to commit (unchanged, missing or ignored; a path is literal, never a glob)'
refuses 'a glob' "$repo" "*.txt $unchanged" -m m -- fresh.txt '*.txt'
refuses 'pathspec magic' "$repo" ":(glob)** $unchanged" -m m -- ':(glob)**'
refuses 'a path with no change' "$repo" "sub dir/kept.txt $unchanged" -m m -- base.txt 'sub dir/kept.txt'
refuses 'an ignored file' "$repo" "ignored.log $unchanged" -m m -- ignored.log
refuses 'a relative path outside the checkout' "$repo" "path '../outside.txt' lies outside $repo" -m m -- base.txt ../outside.txt
refuses 'an absolute path outside the checkout' "$repo" "path '$T/outside.txt' lies outside $repo" -m m -- "$T/outside.txt"
refuses 'an empty message' "$repo" 'empty message' -m $' \n' -- base.txt
refuses 'no message' "$repo" 'empty message' -- base.txt
printf 'from a file\n\n# kept\nNames no Co-Authored-By: trailer; see https://claude.ai/download\n' > "$T/msg" || exit 2
refuses 'both -m and -F' "$repo" 'one message only, -m or -F' -m m -F "$T/msg" -- base.txt
above="$(cat -- "$T/no-msg" 2>&1)"$'\n' refuses 'an unreadable message file' "$repo" "could not read the message file $T/no-msg" -F "$T/no-msg" -- base.txt
refuses 'an attribution line' "$repo" 'the message carries a Co-Authored-By line' -m $'m\n\nco-authored-by: A <a@example.invalid>' -- base.txt
refuses 'a session URL' "$repo" 'the message carries a session URL' -m $'m\n\nhttps://claude.ai/code/session_0abc' -- base.txt
refuses 'a checkout of another repository' "$remote" "$remote is neither the main checkout, a worktree under .worktrees/ nor a submodule inside one" --repo "$remote" -m m -- lib.txt
refuses 'a directory that is no checkout' "$repo" "$repo/sub dir is not the top of a checkout" --repo "$repo/sub dir" -m m -- kept.txt
g "$repo" worktree add -q -b elsewhere "$T/elsewhere" && printf 'e\n' > "$T/elsewhere/base.txt" || exit 2
refuses 'a worktree outside .worktrees/' "$T/elsewhere" "$T/elsewhere is neither the main checkout, a worktree under .worktrees/ nor a submodule inside one" --repo "$T/elsewhere" -m m -- base.txt
commits '-F takes the message whole, a mention of the trailer and a plain URL included' "$repo" 'M base.txt,' -F ../msg -- base.txt
if [[ "$(g "$repo" log -1 --format=%B)" == "$(cat "$T/msg")" ]]; then ok 'commit: -F leaves every message line as written'
else bad 'commit: -F leaves every message line as written' "$(g "$repo" log -1 --format=%B)"; fi

g "$repo" rm -q --cached dropped.txt || exit 2
refuses 'a file staged as deleted that still lies on disk' "$repo" "dropped.txt is staged as deleted while it still lies on disk, which is gitter's" -m m -- dropped.txt
rm "$repo/dropped.txt" || exit 2
commits 'a staged deletion whose file is gone from disk' "$repo" 'D dropped.txt,' -m m -- dropped.txt
mv "$repo/sub dir" "$T/sub dir" || exit 2
refuses 'a tracked directory gone from disk' "$repo" 'sub dir is a directory holding sub dir/a b.txt; name each file' -m m -- 'sub dir'
mv "$T/sub dir" "$repo/sub dir" || exit 2

# The hooks run, reading pathspecs as ever: this one refuses unless its own glob finds the files.
hook="$repo/.git/hooks/pre-commit"
mkdir -p "$repo/.git/hooks" && printf '#!/bin/sh\necho "hook saw $(git diff --cached --name-only -- "*.txt" | tr "\\n" " ")" >&2\nexit 1\n' > "$hook" && chmod +x "$hook" || exit 2
printf 'h\n' > "$repo/base.txt" || exit 2
above=$'hook saw base.txt fresh.txt theirs.txt \n' refuses "what a hook refuses, its output passed through, a new file and another chat's staged one among the paths" "$repo" 'git commit refused (see above)' -m m -- base.txt fresh.txt theirs.txt
printf '#!/bin/sh\ngit add slug.txt\n' > "$hook" || exit 2
was="$(g "$repo" rev-parse HEAD)"
invoke commit -m widened -- base.txt
sha="$(g "$repo" rev-parse --short=12 HEAD)"
if [[ "$rc" -eq 1 && "$(g "$repo" rev-parse HEAD^)" == "$was" && "$out" == "Committed: $sha widened on develop"*"Error: $sha does not hold exactly the named paths (a hook?): unnamed slug.txt; the commit stands on develop" ]]; then
  ok 'commit: a commit a hook widened is an error naming the extra path'
else bad 'commit: a commit a hook widened is an error naming the extra path' "rc=$rc; out=$out"; fi
rm "$hook" || exit 2

invoke create verb
w="$repo/.worktrees/verb"
[[ "$rc" -eq 0 ]] && printf 'w\n' > "$w/base.txt" && printf 'w\n' > "$w/work.txt" && printf 'p\n' > "$w/plugins/p/lib.txt" || exit 2
before="$(state "$repo")"
commits 'a file in a worktree, named by its absolute path' "$w" 'M work.txt,' --repo "$w" -m m -- "$w/work.txt"
if [[ "$(state "$repo")" == "$before" ]]; then ok 'commit: a worktree commit leaves the main checkout as it was'
else bad 'commit: a worktree commit leaves the main checkout as it was' "$(diff <(printf '%s\n' "$before") <(state "$repo"))"; fi
refuses 'a file of a submodule named from its superproject' "$w" "plugins/p/lib.txt lies in another checkout ($w/plugins/p); name it with --repo" --repo "$w" -m m -- plugins/p/lib.txt
refuses 'a gitlink whose submodule moved nowhere' "$w" "plugins/p $unchanged" --repo "$w" -m m -- plugins/p
refuses 'a detached HEAD' "$w/plugins/p" "$w/plugins/p is on a detached HEAD" --repo "$w/plugins/p" -m m -- lib.txt
g "$w/plugins/p" switch -q -c feature || exit 2
commits "a file inside a worktree's submodule" "$w/plugins/p" 'M lib.txt,' --repo "$w/plugins/p" -m m -- lib.txt
commits "that submodule's gitlink, ahead of its pin" "$w" 'M plugins/p,' --repo "$w" -m m -- plugins/p/
pin="$(g "$w" rev-parse HEAD:plugins/p)" && g "$w/plugins/p" checkout -q HEAD^ && at="$(g "$w/plugins/p" rev-parse HEAD)" || exit 2
refuses 'a gitlink whose checkout is behind its pin' "$w" "plugins/p is checked out at ${at:0:12}, behind its pin ${pin:0:12} on flight/verb; committing it would roll the pin back — run git -C $w submodule update -- plugins/p" --repo "$w" -m m -- base.txt plugins/p
g "$w" submodule --quiet add "$remote" plugins/q || exit 2
commits 'a submodule just added, beside one behind its pin' "$w" 'M .gitmodules,A plugins/q,' --repo "$w" -m m -- .gitmodules plugins/q
printf 'q\n' > "$w/plugins/q/lib.txt" && g "$w/plugins/q" commit -q -am q || exit 2
commits "a gitlink ahead of its pin, beside one behind its pin that nobody named" "$w" 'M plugins/q,' --repo "$w" -m m -- plugins/q
commits 'a file beside a submodule behind its pin that nobody named' "$w" 'M base.txt,' --repo "$w" -m m -- base.txt
g "$w/plugins/p" switch -q feature && printf 'm\n' > "$repo/plugins/p/lib.txt" || exit 2
commits "a file inside the main checkout's submodule" "$repo/plugins/p" 'M lib.txt,' --repo plugins/p -m m -- lib.txt

printf 'w2\n' > "$w/work.txt" && g "$w" branch -q main && g "$w" switch -q main || exit 2
refuses 'the branch main' "$w" "$w is on main, which moves only by a release" --repo "$w" -m m -- work.txt
g "$w" switch -q -c side flight/verb~4 && printf 'side\n' > "$w/side.txt" && printf 'side\n' > "$w/base.txt" && g "$w" add side.txt base.txt && g "$w" commit -q -m side && g "$w" switch -q flight/verb || exit 2
in_progress() { # in_progress <what> <state> <git command that stops midway>...
  local what="$1" stopped="$2"; shift 2
  g "$w" "$@" > /dev/null 2>&1 && [[ "$what" != merge ]] && { echo "test-worktree-local: setup failure: $what did not stop" >&2; exit 2; }
  refuses "a $what in progress" "$w" "a merge, rebase or cherry-pick is in progress in $w ($stopped)" --repo "$w" -m m -- work.txt
  g "$w" "$what" --abort || exit 2
}
in_progress merge MERGE_HEAD merge --no-commit --no-ff -s ours side
in_progress cherry-pick CHERRY_PICK_HEAD cherry-pick side
mv "$w/work.txt" "$T/work.txt" && g "$w" checkout -q -- work.txt || exit 2
g "$w" rebase -q --exec false HEAD^ > /dev/null 2>&1
mv "$T/work.txt" "$w/work.txt" || exit 2
refuses 'a rebase in progress' "$w" "a merge, rebase or cherry-pick is in progress in $w (rebase-merge)" --repo "$w" -m m -- work.txt
g "$w" checkout -q -- work.txt && g "$w" rebase --abort && printf 'w2\n' > "$w/work.txt" || exit 2
commits 'the same file once nothing is in progress' "$w" 'M work.txt,' --repo "$w" -m m -- work.txt
# The fixed interface: the header and the case dispatch name one verb set (git-guard keys on it).
source "$SOURCE_ROOT/scripts/worktree-verbs.sh"
worktree_verbs_agree "$SUT"; agree=$?
if [[ "$agree" -eq 0 && "$WORKTREE_VERBS_REPORT" == "header($SUT)={commit create land list remove sync } case={commit create land list remove sync }" ]]; then
  ok 'interface: the header and the case dispatch name the same verbs'
else bad 'interface: the header and the case dispatch name the same verbs' "rc=$agree; $WORKTREE_VERBS_REPORT"; fi
sed 's/^  list)/  ls)/' "$SUT" > "$T/drifted.sh" || exit 2
worktree_verbs_agree "$T/drifted.sh"; agree=$?
if [[ "$agree" -eq 1 && "$WORKTREE_VERBS_REPORT" == "header($T/drifted.sh)={commit create land list remove sync } case={commit create land ls remove sync }" ]]; then
  ok 'interface: a dispatch verb the header does not name is a mismatch'
else bad 'interface: a dispatch verb the header does not name is a mismatch' "rc=$agree; $WORKTREE_VERBS_REPORT"; fi
shtest_end
