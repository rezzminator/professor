#!/usr/bin/env bash
# The machine-global worktree.sh, run through a link as pfm install leaves it, against throwaway projects that
# each hold their own settings file: every settings refusal, what a project without one keeps, the check
# before a commit and a landing, each verb's safety, and what each verb pushes to a bare repository.
set -uo pipefail
SOURCE_ROOT="${SOURCE_ROOT:-$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)}"
SUT="${1:-$SOURCE_ROOT/templates/global/scripts/worktree.sh}"
SHIPPED_CONF="${2:-$SOURCE_ROOT/templates/project/scripts/worktree.conf}"
SHTEST_TAG=worktree-safety
source "$SOURCE_ROOT/scripts/shtest.sh"
shtest_isolate_host
LINK="$HOME/.claude/scripts/worktree.sh"
mkdir -p "$T/bin" "${LINK%/*}" && ln -s "$(cd "$(dirname "$SUT")" && pwd -P)/${SUT##*/}" "$LINK" || exit 2
cat > "$T/bin/git" <<'EOF'
#!/usr/bin/env bash
if [[ "$*" == *'worktree remove'* && "${FAIL_REMOVE:-0}" == 1 ]]; then echo 'synthetic removal failure' >&2; exit 3; fi
if [[ "$*" == *'worktree list'* && "${FAIL_LIST:-0}" == 1 ]]; then echo 'synthetic enumeration failure' >&2; exit 3; fi
if [[ "$*" == *'submodule update'* && "${FAIL_SUBMODULE:-0}" == 1 ]]; then echo 'synthetic submodule failure' >&2; exit 3; fi
if [[ "$*" == *'hash-object --stdin'* && "${FAIL_HASH:-0}" == 1 ]]; then echo 'synthetic content hash failure' >&2; exit 3; fi
# The stall bound at one second, for the one case whose remote never answers.
if [[ "${QUICK_STALL:-0}" == 1 ]]; then exec /usr/bin/git "${@/#http.lowSpeedTime=120/http.lowSpeedTime=1}"; fi
exec /usr/bin/git "$@"
EOF
cat > "$T/bin/npm" <<'EOF'
#!/usr/bin/env bash
echo "npm $* in ${PWD##*/}" >> "${ALLOC_TRACE:?}.install"
if [[ "${FAIL_INSTALL:-0}" == 1 ]]; then echo 'synthetic install failure' >&2; exit 3; fi
EOF
chmod +x "$T/bin/git" "$T/bin/npm"
CONF=.claude/scripts/worktree.conf
fgit() { /usr/bin/git -C "$1" -c user.name=fixture -c user.email=fixture@example.invalid -c commit.gpgsign=false "${@:2}"; }
# settings: the settings lines of a fixture. INSTALL_CASE 1 installs by npm, 2 by npm and then by a script of
# the project; NUKE_CASE=1 names a teardown target; ENV_FILES (default none) names the env file copied into a
# worktree, its PORT rewritten unless REWRITE_ENV=0; CHECK_CASE=1 names a check.
settings() {
  printf '# fixture\n\nmain-branch = main\nbranch-prefix = pipeline\ndiscard=on\nports = .claude/scripts/alloc-ports.sh\n'
  [[ "${INSTALL_CASE:-0}" == 0 ]] || echo 'install = . npm ci'
  [[ "${INSTALL_CASE:-0}" != 2 ]] || echo 'install = . .claude/scripts/bootstrap.sh'
  [[ "${NUKE_CASE:-0}" == 0 ]] || echo 'teardown = . nuke-test-pipeline'
  [[ -z "${ENV_FILES:-}" ]] || printf 'env = %s\n' "$ENV_FILES"
  [[ -z "${ENV_FILES:-}" || "${REWRITE_ENV:-1}" == 0 ]] || echo "env-port = $ENV_FILES PORT FIXTURE_PORT"
  [[ "${CHECK_CASE:-0}" == 0 ]] || echo 'check = .claude/scripts/check.sh'
}
seq=0
fixture() {
  seq=$((seq + 1)); repo="$T/repo space $seq"
  mkdir -p "$repo/.claude/scripts"
  /usr/bin/git init -q -b main "$repo" || exit 2
  printf 'base\n' > "$repo/base.txt"
  settings > "$repo/$CONF"
  cat > "$repo/.claude/scripts/alloc-ports.sh" <<'EOF'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "${ALLOC_TRACE:?}"
if [[ "$1" == free && "${FAIL_FREE:-0}" == 1 ]]; then echo 'allocation-release-failed' >&2; exit 3; fi
if [[ "$1" == alloc ]]; then echo 'FIXTURE_PORT=12345'; fi
EOF
  printf '#!/usr/bin/env bash\necho "bootstrap in ${PWD##*/}" >> "${ALLOC_TRACE:?}.install"\n' > "$repo/.claude/scripts/bootstrap.sh"
  # The check records its place and arguments, then does what CHECK_DOES says.
  printf '#!/usr/bin/env bash\nprintf "%%s|" "$PWD" "$@" > "${ALLOC_TRACE:?}.check"\neval "${CHECK_DOES:-:}"\n' > "$repo/.claude/scripts/check.sh"
  chmod +x "$repo/.claude/scripts/"*.sh
  fgit "$repo" add -A && fgit "$repo" commit -q -m base || exit 2
  trace="$T/trace-$seq"
}
invoke_in() { # invoke_in <dir> <arguments>...
  (cd "$1" && env PATH="$T/bin:$PATH" ALLOC_TRACE="$trace" FAIL_REMOVE="${FAIL_REMOVE:-0}" FAIL_LIST="${FAIL_LIST:-0}" FAIL_SUBMODULE="${FAIL_SUBMODULE:-0}" FAIL_FREE="${FAIL_FREE:-0}" FAIL_HASH="${FAIL_HASH:-0}" FAIL_INSTALL="${FAIL_INSTALL:-0}" CHECK_DOES="${CHECK_DOES:-}" QUICK_STALL="${QUICK_STALL:-0}" bash "$LINK" "${@:2}") > "$T/out" 2>&1
  rc=$?; out="$(cat "$T/out")"
}
invoke() { invoke_in "$repo" "$@"; }
add_worktree() { /usr/bin/git -C "$repo" worktree add -q -b "pipeline/$1" "$repo/.worktrees/$1" || exit 2; }
fixture; add_worktree dirty
printf 'uncommitted\n' > "$repo/.worktrees/dirty/base.txt"
invoke remove dirty
if [[ "$rc" -ne 0 && -f "$repo/.worktrees/dirty/base.txt" && "$out" != *'Worktree removed'* && ! -f "$trace" ]]; then
  ok 'F1: dirty removal preserves changes and performs no teardown'
else bad 'F1: dirty removal preserves changes and performs no teardown' "rc=$rc; out=$out"; fi
fixture; add_worktree failed
FAIL_REMOVE=1 invoke remove failed --delete-branch
if [[ "$rc" -ne 0 && -d "$repo/.worktrees/failed" && ! -f "$trace" && "$out" != *'Worktree removed'* ]] && /usr/bin/git -C "$repo" show-ref --verify --quiet refs/heads/pipeline/failed; then
  ok 'F1: removal error is propagated before branch or port teardown'
else bad 'F1: removal error is propagated before branch or port teardown' "rc=$rc; out=$out"; fi
fixture; add_worktree discard
printf 'uncommitted\n' > "$repo/.worktrees/discard/base.txt"
invoke remove discard --delete-branch --discard
if [[ "$rc" -eq 0 && ! -d "$repo/.worktrees/discard" && "$out" == *'Flight cleaned up'* ]] && grep -qx 'free discard' "$trace" && ! /usr/bin/git -C "$repo" show-ref --verify --quiet refs/heads/pipeline/discard; then
  ok 'F1: explicit discard accepts both options and completes cleanup'
else bad 'F1: explicit discard accepts both options and completes cleanup' "rc=$rc; out=$out"; fi
fixture
/usr/bin/git -C "$repo" worktree add -q -b live "$repo/.worktrees/live space" || exit 2
mkdir -p "$repo/.worktrees/orphan" "$repo/.worktrees/foreign" "$repo/.worktrees/dangling"
printf 'valuable\n' > "$repo/.worktrees/live space/base.txt"
printf 'unknown git registration\n' > "$repo/.worktrees/foreign/.git"
ln -s "$repo/missing-git-dir" "$repo/.worktrees/dangling/.git"
printf 'valuable\n' > "$repo/.worktrees/dangling/keep"
invoke prune
if [[ "$rc" -eq 0 && -f "$repo/.worktrees/live space/base.txt" && -f "$repo/.worktrees/foreign/.git" && -f "$repo/.worktrees/dangling/keep" && -L "$repo/.worktrees/dangling/.git" && ! -d "$repo/.worktrees/orphan" && "$out" == *'REGISTERED-NO-DOCS: live space'* ]]; then
  ok 'F9: NUL porcelain preserves registered paths with spaces, unknown Git checkouts and dangling Git metadata'
else bad 'F9: NUL porcelain preserves registered paths with spaces, unknown Git checkouts and dangling Git metadata' "rc=$rc; out=$out"; fi
fixture; mkdir -p "$repo/.worktrees/orphan"
FAIL_FREE=1 invoke prune
if [[ "$rc" -ne 0 && -d "$repo/.worktrees/orphan" && "$out" == *'port allocation release failed for orphan'* ]]; then
  ok 'F9: failed port release keeps the directory and fails visibly'
else bad 'F9: failed port release keeps the directory and fails visibly' "rc=$rc; out=$out"; fi
invoke prune
if [[ "$rc" -eq 0 && ! -d "$repo/.worktrees/orphan" && "$out" == *'PRUNED: orphan'* ]] && grep -qx 'free orphan' "$trace"; then
  ok 'F9: the next prune retries the kept directory and releases its ports'
else bad 'F9: the next prune retries the kept directory and releases its ports' "rc=$rc; out=$out"; fi
fixture; mkdir -p "$repo/.worktrees/orphan"
FAIL_LIST=1 invoke prune
if [[ "$rc" -ne 0 && -d "$repo/.worktrees/orphan" && ! -f "$trace" && "$out" == *'enumerat'* ]]; then
  ok 'F9: failed registration enumeration deletes nothing and fails visibly'
else bad 'F9: failed registration enumeration deletes nothing and fails visibly' "rc=$rc; out=$out"; fi
INSTALL_CASE=1 fixture
FAIL_INSTALL=1 invoke create install-failed
if [[ "$rc" -ne 0 && -d "$repo/.worktrees/install-failed" && "$out" == *'partial worktree:'* && "$out" != *'Worktree ready:'* && ! -f "$trace" ]]; then
  ok 'F16: failed dependency installation names partial worktree and never claims readiness'
else bad 'F16: failed dependency installation names partial worktree and never claims readiness' "rc=$rc; out=$out"; fi
INSTALL_CASE=2 fixture
FAIL_INSTALL=1 invoke create multi-command
if [[ "$rc" -ne 0 && -d "$repo/.worktrees/multi-command" && "$out" == *'partial worktree:'* && "$out" != *'Worktree ready:'* && ! -f "$trace" ]]; then
  ok 'F16: a failing command followed by a succeeding one fails dependency installation'
else bad 'F16: a failing command followed by a succeeding one fails dependency installation' "rc=$rc; out=$out"; fi
INSTALL_CASE=2 fixture
FAIL_INSTALL=1 invoke create partial-retry
[[ "$rc" -ne 0 && -d "$repo/.worktrees/partial-retry" ]] || { echo 'test-worktree: setup failure: the first create did not leave a partial worktree' >&2; exit 2; }
FAIL_INSTALL=1 invoke create partial-retry
if [[ "$rc" -ne 0 && "$out" != *'Worktree ready:'* && "$out" != *'already exists'* && -d "$repo/.worktrees/partial-retry" && ! -f "$trace" ]]; then
  ok 'F16: a retry whose installation still fails reports failure, never an existing worktree'
else bad 'F16: a retry whose installation still fails reports failure, never an existing worktree' "rc=$rc; out=$out"; fi
rm "$trace.install"
invoke create partial-retry
if [[ "$rc" -eq 0 && "$out" == *'Worktree ready:'* && "$(cat "$trace.install")" == $'npm ci in partial-retry\nbootstrap in partial-retry' ]] && grep -qx 'alloc partial-retry' "$trace"; then
  ok 'F16: a retry with the cause fixed completes provisioning and reports ready'
else bad 'F16: a retry with the cause fixed completes provisioning and reports ready' "rc=$rc; out=$out"; fi
invoke create partial-retry
if [[ "$rc" -eq 1 && "$out" == 'Error: branch pipeline/partial-retry already exists; nothing created' ]]; then
  ok 'F16: a create over a provisioned worktree refuses in one line'
else bad 'F16: a create over a provisioned worktree refuses in one line' "rc=$rc; out=$out"; fi
NUKE_CASE=1 fixture; add_worktree teardown
invoke remove teardown
if [[ "$rc" -ne 0 && ! -d "$repo/.worktrees/teardown" && "$out" == *'teardown failed'* && "$out" != *'Flight cleaned up'* ]]; then
  ok 'F1: teardown failure after successful removal is propagated, never reported as cleaned'
else bad 'F1: teardown failure after successful removal is propagated, never reported as cleaned' "rc=$rc; out=$out"; fi
# A Makefile owning the stack teardown: it records each pipeline it nukes in nuke-trace and fails for a pipeline
# whose name ends in -nukefails.
nuke_makefile() {
  printf 'nuke-test-pipeline:\n\t@echo $(PIPELINE) >> nuke-trace\n\t@case "$(PIPELINE)" in *-nukefails) exit 1;; esac\n' > "$repo/Makefile"
}
NUKE_CASE=1 fixture; nuke_makefile; add_worktree unmerged
fgit "$repo/.worktrees/unmerged" commit -q --allow-empty -m work || exit 2
invoke remove unmerged --delete-branch
if [[ "$rc" -ne 0 && ! -d "$repo/.worktrees/unmerged" && "$out" == *'branch deletion failed'* && "$out" != *'Flight cleaned up'* ]] && grep -qx 'free unmerged' "$trace" && grep -qx unmerged "$repo/nuke-trace" && /usr/bin/git -C "$repo" show-ref --verify --quiet refs/heads/pipeline/unmerged; then
  ok 'F4: a refused branch deletion still frees the ports and tears the stack down, and fails visibly'
else bad 'F4: a refused branch deletion still frees the ports and tears the stack down, and fails visibly' "rc=$rc; out=$out; nuke-trace=$(cat "$repo/nuke-trace" 2>&1)"; fi
NUKE_CASE=1 fixture; nuke_makefile; mkdir -p "$repo/.worktrees/a-nukefails" "$repo/.worktrees/b-orphan"
invoke prune
if [[ "$rc" -ne 0 && ! -d "$repo/.worktrees/a-nukefails" && ! -d "$repo/.worktrees/b-orphan" && "$out" == *'Prune complete: 2 orphaned'* && "$out" == *'teardown failed for 1 pruned worktree(s): a-nukefails'* ]] && grep -qx a-nukefails "$repo/nuke-trace" && grep -qx b-orphan "$repo/nuke-trace" && grep -qx 'free b-orphan' "$trace"; then
  ok 'F5: a failed stack teardown does not abort the prune: the rest is pruned, the summary printed, the failure named and non-zero'
else bad 'F5: a failed stack teardown does not abort the prune: the rest is pruned, the summary printed, the failure named and non-zero' "rc=$rc; out=$out"; fi
# A caller umask of 077 checks the tree out world-readable (a container of another uid bind-mounts its
# files), while the env files create writes after the checkout keep that umask.
mode() { ls -ld "$1" | cut -c1-10; }
ENV_FILES=.env.test fixture
mkdir -p "$repo/init" && printf 'init\n' > "$repo/init/01-init.txt" && printf '#!/bin/sh\n' > "$repo/init/02-init.sh" || exit 2
chmod 755 "$repo/init/02-init.sh" && fgit "$repo" add init && fgit "$repo" commit -q -m init || exit 2
printf 'PORT=1\n' > "$repo/.env.test" && chmod 644 "$repo/.env.test" || exit 2
caller_umask="$(umask)"; umask 077
invoke create umask-077
umask "$caller_umask"
w="$repo/.worktrees/umask-077"
modes="file=$(mode "$w/init/01-init.txt") exec=$(mode "$w/init/02-init.sh") dir=$(mode "$w/init")"
if [[ "$rc" -eq 0 && "$modes" == 'file=-rw-r--r-- exec=-rwxr-xr-x dir=drwxr-xr-x' ]]; then
  ok 'umask: a 077 caller gets a checkout readable by another uid (644 files, 755 executables and dirs)'
else bad 'umask: a 077 caller gets a checkout readable by another uid (644 files, 755 executables and dirs)' "rc=$rc; $modes; out=$out"; fi
envmodes="env=$(mode "$w/.env.test") ports=$(mode "$w/.env.ports")"
if [[ "$rc" -eq 0 && "$envmodes" == 'env=-rw------- ports=-rw-------' ]]; then
  ok 'umask: the env files create writes after the checkout keep the caller 077 umask (600)'
else bad 'umask: the env files create writes after the checkout keep the caller 077 umask (600)' "rc=$rc; $envmodes; out=$out"; fi
# provisioned_fixture <name> [tracked|ignored]: copy/rewrite inside create, before final bytes are recorded.
provisioned_fixture() {
  ENV_FILES=.env.test fixture
  printf 'PORT=1\n' > "$repo/.env.test"
  if [[ "${2:-}" == tracked ]]; then fgit "$repo" add .env.test && fgit "$repo" commit -q -m env || exit 2; fi
  if [[ "${2:-}" == ignored ]]; then printf '.env.test\n.env.ports\n' > "$repo/.gitignore"; fgit "$repo" add .gitignore && fgit "$repo" commit -q -m ignored || exit 2; fi
  invoke create "$1"
  [[ "$rc" -eq 0 && -f "$repo/.worktrees/$1/.env.test" && -f "$repo/.worktrees/$1/.env.ports" ]] || { echo "test-worktree: setup failure: create did not provision the env file: $out" >&2; exit 2; }
  local expected=12345
  [[ "${REWRITE_ENV:-1}" == 1 ]] || expected=1
  [[ "$(cat "$repo/.worktrees/$1/.env.test")" == "PORT=$expected" ]] || { echo 'test-worktree: setup failure: env rewrite did not run inside create' >&2; exit 2; }
}
provisioned_fixture env-untracked
invoke remove env-untracked
if [[ "$rc" -eq 0 && ! -d "$repo/.worktrees/env-untracked" && "$out" == *'Worktree removed'* ]] && grep -qx 'free env-untracked' "$trace"; then
  ok 'F6: an untracked env file the script provisioned and rewrote does not make a worktree dirty'
else bad 'F6: an untracked env file the script provisioned and rewrote does not make a worktree dirty' "rc=$rc; out=$out"; fi
provisioned_fixture env-tracked tracked
invoke remove env-tracked
if [[ "$rc" -eq 0 && ! -d "$repo/.worktrees/env-tracked" && "$out" == *'Worktree removed'* ]] && grep -qx 'free env-tracked' "$trace"; then
  ok 'F6: a tracked env file the script provisioned and rewrote does not make a worktree dirty'
else bad 'F6: a tracked env file the script provisioned and rewrote does not make a worktree dirty' "rc=$rc; out=$out"; fi
provisioned_fixture env-and-work
printf 'uncommitted\n' > "$repo/.worktrees/env-and-work/base.txt"
invoke remove env-and-work
if [[ "$rc" -ne 0 && "$(cat "$repo/.worktrees/env-and-work/base.txt")" == uncommitted && "$out" == *'dirty worktree refused'* && "$out" != *'Worktree removed'* ]] && ! grep -qx 'free env-and-work' "$trace"; then
  ok 'F6: a real dirty file still refuses removal beside a provisioned env file'
else bad 'F6: a real dirty file still refuses removal beside a provisioned env file' "rc=$rc; out=$out"; fi
for kind in untracked tracked; do
  REWRITE_ENV=0 provisioned_fixture "env-copied-$kind" "$kind"
  invoke remove "env-copied-$kind"
  if [[ "$rc" -eq 0 && ! -d "$repo/.worktrees/env-copied-$kind" && "$out" == *'Flight cleaned up'* ]]; then
    ok "F6: unchanged copied $kind env bytes permit removal"
  else bad "F6: unchanged copied $kind env bytes permit removal" "rc=$rc; out=$out"; fi
done
for kind in untracked tracked ignored; do
  provisioned_fixture "env-edited-$kind" "$kind"
  w="$repo/.worktrees/env-edited-$kind"
  cp -p "$w/.env.test" "$repo/env-before"
  printf 'PORT=54321\n' > "$w/.env.test"
  touch -r "$repo/env-before" "$w/.env.test"
  # An already-ready create must not bless edits by recording a fresh hash.
  invoke create "env-edited-$kind"
  [[ "$rc" -eq 1 ]] || { echo "test-worktree: setup failure: a create over a ready worktree passed: $out" >&2; exit 2; }
  invoke remove "env-edited-$kind"
  if [[ "$rc" -ne 0 && -f "$w/.env.test" && "$(cat "$w/.env.test")" == 'PORT=54321' && "$out" == *'dirty worktree refused'* ]]; then
    ok "F6: later $kind env edit with unchanged size/mtime is preserved and refused"
  else bad "F6: later $kind env edit with unchanged size/mtime is preserved and refused" "rc=$rc; out=$out"; fi
done
provisioned_fixture env-ports-edited ignored
w="$repo/.worktrees/env-ports-edited"
printf 'USER_PORT=54321\n' >> "$w/.env.ports"
invoke remove env-ports-edited
if [[ "$rc" -ne 0 && -f "$w/.env.ports" && "$out" == *'dirty worktree refused'* ]] && grep -qx 'USER_PORT=54321' "$w/.env.ports"; then
  ok 'F6: later edits to ignored generated port bytes are preserved and refused'
else bad 'F6: later edits to ignored generated port bytes are preserved and refused' "rc=$rc; out=$out"; fi
for change in deleted symlink; do
  provisioned_fixture "env-$change" ignored
  w="$repo/.worktrees/env-$change"
  rm "$w/.env.test"
  if [[ "$change" == symlink ]]; then ln -s "$repo/.env.test" "$w/.env.test"; fi
  invoke remove "env-$change"
  if [[ "$rc" -ne 0 && -d "$w" && "$out" == *'dirty worktree refused'* ]]; then
    ok "F6: $change provisioned env is refused even when gitignored"
  else bad "F6: $change provisioned env is refused even when gitignored" "rc=$rc; out=$out"; fi
done
# A pre-metadata worktree has provisioned bytes, not a trusted hash receipt.
NUKE_CASE=1 fixture; nuke_makefile; add_worktree legacy
w="$repo/.worktrees/legacy"
printf 'FIXTURE_PORT=12345\n' > "$w/.env.ports"
printf 'keep this work\n' > "$w/base.txt"
invoke remove legacy
if [[ "$rc" -ne 0 && -f "$w/.env.ports" && "$(cat "$w/base.txt")" == 'keep this work' && "$out" == *'back up'* && "$out" == *'--discard'* && "$out" == *'stack volumes'* && ! -f "$trace" && ! -f "$repo/nuke-trace" ]]; then
  ok 'F15: legacy metadata refusal names an explicit backup-and-discard route and preserves work and stack'
else bad 'F15: legacy metadata refusal names an explicit backup-and-discard route and preserves work and stack' "rc=$rc; out=$out"; fi

for change in missing corrupt; do
  provisioned_fixture "env-metadata-$change" ignored
  w="$repo/.worktrees/env-metadata-$change"
  hashes="$(fgit "$w" rev-parse --absolute-git-dir)/provisioned-env-hashes"
  if [[ "$change" == missing ]]; then rm -rf "$hashes"; else mkdir -p "$hashes"; printf 'broken\n' > "$hashes/complete"; fi
  invoke remove "env-metadata-$change"
  if [[ "$rc" -ne 0 && -f "$w/.env.test" && "$(cat "$w/.env.test")" == 'PORT=12345' && "$out" == *'could not inspect provisioned env hashes'* ]]; then
    ok "F6: $change provisioning metadata keeps user bytes and fails visibly"
  else bad "F6: $change provisioning metadata keeps user bytes and fails visibly" "rc=$rc; out=$out"; fi
done
fixture
FAIL_HASH=1 invoke create hash-failed
w="$repo/.worktrees/hash-failed"
if [[ "$rc" -ne 0 && -f "$w/.env.ports" && "$out" == *'could not record provisioned env hashes'* && "$out" != *'Worktree ready:'* ]]; then
  ok 'F6: failed content hashing leaves incomplete provisioning and reports why'
else bad 'F6: failed content hashing leaves incomplete provisioning and reports why' "rc=$rc; out=$out"; fi
invoke create hash-failed
if [[ "$rc" -eq 0 && "$out" == *'Worktree ready:'* && "$out" == *'Resuming incomplete provisioning:'* ]]; then
  ok 'F6: retry after hashing recovers records final bytes before readiness'
else bad 'F6: retry after hashing recovers records final bytes before readiness' "rc=$rc; out=$out"; fi
# A repo with a submodule: create populates it, so a clean worktree holds an initialized submodule
# (`ignore = dirty`, as this repo's plugins carry it, hides the submodule's own edits from plain status).
# submodule_repo: a fixture whose main checkout holds the initialized submodule vendor; submodule_fixture
# then creates worktree <name> from it.
submodule_repo() {
  fixture
  local sub="$T/sub $seq"
  /usr/bin/git init -q -b main "$sub" || exit 2
  printf 'vendored\n' > "$sub/lib.txt"
  /usr/bin/git -C "$sub" add lib.txt
  /usr/bin/git -C "$sub" -c user.name=fixture -c user.email=fixture@example.invalid -c commit.gpgsign=false commit -q -m lib || exit 2
  /usr/bin/git -C "$repo" submodule add -q "$sub" vendor || exit 2
  /usr/bin/git -C "$repo" config -f .gitmodules submodule.vendor.ignore dirty || exit 2
  /usr/bin/git -C "$repo" add .gitmodules
  /usr/bin/git -C "$repo" -c user.name=fixture -c user.email=fixture@example.invalid -c commit.gpgsign=false commit -q -m vendor || exit 2
}
submodule_fixture() {
  submodule_repo
  invoke create "$1"
  [[ "$rc" -eq 0 && -f "$repo/.worktrees/$1/vendor/lib.txt" ]] || { echo "test-worktree: setup failure: create did not populate the submodule: $out" >&2; exit 2; }
}
export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=protocol.file.allow GIT_CONFIG_VALUE_0=always
# A gitlink only the main checkout's clone holds: its remote never received the commit.
submodule_repo
printf 'local only\n' > "$repo/vendor/lib.txt" && fgit "$repo/vendor" commit -q -am local && fgit "$repo" commit -q -am 'bump vendor' || exit 2
local_sha="$(fgit "$repo/vendor" rev-parse HEAD)"
invoke create unpushed-pin
if [[ "$rc" -eq 0 && "$out" == *'Worktree ready:'* && "$(fgit "$repo/.worktrees/unpushed-pin/vendor" rev-parse HEAD 2>&1)" == "$local_sha" && "$(grep -c "^WARN submodule vendor: pinned ${local_sha:0:12} not fetchable from remote — initialised from local clone $repo/vendor (push it)$" "$T/out")" == 2 ]]; then
  ok 'F16: a pinned submodule commit missing on its remote inits from the main checkout clone, WARN on stderr and in the summary, exit 0'
else bad 'F16: a pinned submodule commit missing on its remote inits from the main checkout clone, WARN on stderr and in the summary, exit 0' "rc=$rc; out=$out"; fi
submodule_repo
FAIL_SUBMODULE=1 invoke create submodule-failed
if [[ "$rc" -eq 0 && "$out" == *'Worktree ready:'* && ! -e "$repo/.worktrees/submodule-failed/vendor/lib.txt" && "$(grep -c '^WARN submodule vendor: not initialised (synthetic submodule failure) — worktree created without it$' "$T/out")" == 2 ]] && grep -qx 'alloc submodule-failed' "$trace"; then
  ok 'F16: a submodule neither its remote nor the main checkout clone serves leaves the create complete, WARN on stderr and in the summary, exit 0'
else bad 'F16: a submodule neither its remote nor the main checkout clone serves leaves the create complete, WARN on stderr and in the summary, exit 0' "rc=$rc; out=$out"; fi
submodule_fixture clean-sub
invoke remove clean-sub
if [[ "$rc" -eq 0 && ! -d "$repo/.worktrees/clean-sub" && "$out" == *'Worktree removed'* ]] && grep -qx 'free clean-sub' "$trace"; then
  ok 'F1: a clean script-created worktree (its own .env.ports, an initialized submodule) is removed without --discard'
else bad 'F1: a clean script-created worktree (its own .env.ports, an initialized submodule) is removed without --discard' "rc=$rc; out=$out"; fi
submodule_fixture dirty-sub
printf 'uncommitted\n' > "$repo/.worktrees/dirty-sub/vendor/lib.txt"
invoke remove dirty-sub
if [[ "$rc" -ne 0 && "$(cat "$repo/.worktrees/dirty-sub/vendor/lib.txt")" == uncommitted && "$out" != *'Worktree removed'* ]] && ! grep -qx 'free dirty-sub' "$trace"; then
  ok 'F1: an edit inside a submodule ignored as dirty still refuses removal without --discard'
else bad 'F1: an edit inside a submodule ignored as dirty still refuses removal without --discard' "rc=$rc; out=$out"; fi
submodule_fixture unpushed-sub
w="$repo/.worktrees/unpushed-sub"
printf 'local only\n' > "$w/vendor/lib.txt"
/usr/bin/git -C "$w/vendor" -c user.name=fixture -c user.email=fixture@example.invalid -c commit.gpgsign=false commit -q -am local || exit 2
/usr/bin/git -C "$w" add vendor || exit 2
/usr/bin/git -C "$w" -c user.name=fixture -c user.email=fixture@example.invalid -c commit.gpgsign=false commit -q -m bump || exit 2
invoke remove unpushed-sub
if [[ "$rc" -ne 0 && -d "$w/vendor" && "$out" == *'on no remote branch'* && "$out" != *'Worktree removed'* ]] && ! grep -qx 'free unpushed-sub' "$trace"; then
  ok 'F1: a submodule commit on no remote branch refuses removal without --discard (its objects go with the worktree)'
else bad 'F1: a submodule commit on no remote branch refuses removal without --discard (its objects go with the worktree)' "rc=$rc; out=$out"; fi
# A commit on a local submodule branch whose HEAD went back to the recorded commit: status is clean,
# yet the branch's objects live only in this worktree's private Git directory.
submodule_fixture branch-sub
w="$repo/.worktrees/branch-sub"
recorded="$(fgit "$w/vendor" rev-parse HEAD)"
fgit "$w/vendor" switch -q -c feature && printf 'branch only\n' > "$w/vendor/lib.txt" && fgit "$w/vendor" commit -q -am feature || exit 2
fgit "$w/vendor" checkout -q --detach "$recorded" || exit 2
invoke remove branch-sub
if [[ "$rc" -ne 0 && "$out" == *'on no remote branch'* && "$out" != *'Worktree removed'* ]] && fgit "$w/vendor" rev-parse -q --verify feature >/dev/null; then
  ok 'F1: a submodule branch commit on no remote refuses removal even with HEAD back on the recorded commit'
else bad 'F1: a submodule branch commit on no remote refuses removal even with HEAD back on the recorded commit' "rc=$rc; out=$out"; fi
# Two local submodule branches: the main checkout's copy holds the newer commit, only the worktree the older.
submodule_fixture branches-sub
w="$repo/.worktrees/branches-sub"
recorded="$(fgit "$w/vendor" rev-parse HEAD)"
fgit "$w/vendor" switch -q -c older && GIT_COMMITTER_DATE='@1000000000 +0000' fgit "$w/vendor" commit -q --allow-empty -m older || exit 2
fgit "$w/vendor" switch -q -c newer "$recorded" && GIT_COMMITTER_DATE='@2000000000 +0000' fgit "$w/vendor" commit -q --allow-empty -m newer || exit 2
fgit "$w/vendor" checkout -q --detach "$recorded" && fgit "$repo/vendor" fetch -q "$w/vendor" newer || exit 2
older="$(fgit "$w/vendor" rev-parse older)" || exit 2
invoke remove branches-sub
if [[ "$rc" -ne 0 && "$out" == *"vendor (commit $older on no remote branch)"* && "$out" != *'Worktree removed'* ]] && fgit "$w/vendor" rev-parse -q --verify older >/dev/null; then
  ok 'F1: an older submodule branch commit only the worktree holds refuses removal though the main checkout holds the newer one'
else bad 'F1: an older submodule branch commit only the worktree holds refuses removal though the main checkout holds the newer one' "rc=$rc; out=$out"; fi
submodule_fixture stash-sub
w="$repo/.worktrees/stash-sub"
printf 'stashed\n' > "$w/vendor/lib.txt" && fgit "$w/vendor" stash -q || exit 2
invoke remove stash-sub
if [[ "$rc" -ne 0 && "$out" != *'Worktree removed'* ]] && fgit "$w/vendor" rev-parse -q --verify refs/stash >/dev/null; then
  ok 'F1: a stash inside a submodule refuses removal without --discard'
else bad 'F1: a stash inside a submodule refuses removal without --discard' "rc=$rc; out=$out"; fi
# A submodule pinned to a release tag whose branch is gone: the remote holds the commit.
submodule_fixture tag-sub
w="$repo/.worktrees/tag-sub"; sub="$T/sub $seq"
fgit "$sub" switch -q -c release && printf 'released\n' > "$sub/lib.txt" && fgit "$sub" commit -q -am release && fgit "$sub" tag v1 || exit 2
fgit "$sub" switch -q main && fgit "$sub" branch -q -D release || exit 2
fgit "$w/vendor" fetch -q --tags origin && fgit "$w/vendor" checkout -q --detach v1 || exit 2
fgit "$w" add vendor && fgit "$w" commit -q -m pin || exit 2
invoke remove tag-sub
if [[ "$rc" -eq 0 && ! -d "$w" && "$out" == *'Worktree removed'* ]]; then
  ok 'F1: a submodule pinned to a remote tag on no branch is removed without --discard'
else bad 'F1: a submodule pinned to a remote tag on no branch is removed without --discard' "rc=$rc; out=$out"; fi
unset GIT_CONFIG_COUNT GIT_CONFIG_KEY_0 GIT_CONFIG_VALUE_0
# land commits in the worktree under this identity.
export GIT_AUTHOR_NAME=fixture GIT_AUTHOR_EMAIL=fixture@example.invalid GIT_COMMITTER_NAME=fixture GIT_COMMITTER_EMAIL=fixture@example.invalid
# land_fixture <name>: a script-created worktree holding one committed change; tip is its branch's commit.
land_fixture() {
  fixture
  [[ -z "${LAND_PREP:-}" ]] || "$LAND_PREP"
  invoke create "$1"
  [[ "$rc" -eq 0 ]] || { echo "test-worktree: setup failure: create $1 failed: $out" >&2; exit 2; }
  w="$repo/.worktrees/$1"
  printf 'work\n' > "$w/work.txt" && fgit "$w" add work.txt && fgit "$w" commit -q -m work || exit 2
  tip="$(fgit "$w" rev-parse HEAD)" && base="$(fgit "$repo" rev-parse main)" || exit 2
}
has_branch() { /usr/bin/git -C "$repo" show-ref --verify --quiet "refs/heads/pipeline/$1"; }
land_fixture clean-land
invoke land clean-land
if [[ "$rc" -eq 0 && "$(fgit "$repo" rev-parse main)" == "$tip" && ! -d "$w" && "$out" == *'Landed: pipeline/clean-land on main'* ]] && ! has_branch clean-land && grep -qx 'free clean-land' "$trace"; then
  ok 'land: a clean branch fast-forwards main, then the worktree and branch are removed'
else bad 'land: a clean branch fast-forwards main, then the worktree and branch are removed' "rc=$rc; out=$out"; fi
land_fixture dirty-land
printf 'uncommitted\n' > "$w/base.txt"
invoke land dirty-land
if [[ "$rc" -ne 0 && "$(cat "$w/base.txt")" == uncommitted && "$(fgit "$repo" rev-parse main)" == "$base" && "$out" == "Error: $w has uncommitted changes; pass -m <message> to commit them; nothing landed" ]] && has_branch dirty-land; then
  ok 'land: a dirty worktree without -m refuses in one line, landing and committing nothing'
else bad 'land: a dirty worktree without -m refuses in one line, landing and committing nothing' "rc=$rc; out=$out"; fi
land_fixture message-land
printf 'leftover\n' > "$w/base.txt"
invoke land message-land -m 'leftover work'
if [[ "$rc" -eq 0 && "$(fgit "$repo" log -1 --format=%s main)" == 'leftover work' && "$(fgit "$repo" show main:base.txt)" == leftover && "$(fgit "$repo" show --name-only --format= main)" == base.txt && ! -d "$w" ]] && ! has_branch message-land; then
  ok 'land: -m commits the dirty work (never the provisioned .env.ports) and lands it'
else bad 'land: -m commits the dirty work (never the provisioned .env.ports) and lands it' "rc=$rc; out=$out"; fi
land_fixture moved-land
printf 'moved\n' > "$repo/moved.txt" && fgit "$repo" add moved.txt && fgit "$repo" commit -q -m moved || exit 2
moved="$(fgit "$repo" rev-parse main)"
invoke land moved-land
if [[ "$rc" -ne 0 && "$(fgit "$repo" rev-parse main)" == "$moved" && "$(fgit "$repo" rev-parse pipeline/moved-land)" == "$tip" && -d "$w" && "$out" == 'Error: main has commits pipeline/moved-land lacks; run sync moved-land first; pipeline/moved-land keeps its commits; nothing landed' ]]; then
  ok 'land: a base that moved refuses in one line, keeping the branch, its commit and the worktree'
else bad 'land: a base that moved refuses in one line, keeping the branch, its commit and the worktree' "rc=$rc; out=$out"; fi
# An env file the repo git-ignores is refused by git add as an exclude pathspec; one it does not ignore needs the exclude.
land_prep_env_ignored() {
  printf '.env.test\n.env.ports\n' > "$repo/.gitignore"; fgit "$repo" add .gitignore && fgit "$repo" commit -q -m ignored || exit 2
  printf 'PORT=1\n' > "$repo/.env.test"
}
land_prep_env_untracked() { printf 'PORT=1\n' > "$repo/.env.test"; }
for kind in ignored untracked; do
  ENV_FILES=.env.test LAND_PREP="land_prep_env_$kind" land_fixture "env-$kind-land"
  [[ -f "$w/.env.test" && -f "$w/.env.ports" ]] || { echo "test-worktree: setup failure: create did not provision the env files: $out" >&2; exit 2; }
  printf 'leftover\n' > "$w/base.txt"
  invoke land "env-$kind-land" -m 'leftover work'
  if [[ "$rc" -eq 0 && "$(fgit "$repo" log -1 --format=%s main)" == 'leftover work' && "$(fgit "$repo" show main:base.txt)" == leftover && "$(fgit "$repo" show --name-only --format= main)" == base.txt && "$(fgit "$repo" ls-tree -r --name-only main | grep -c '^\.env')" == 0 && ! -d "$w" ]] && ! has_branch "env-$kind-land"; then
    ok "land: -m lands the dirty work with its provisioned env files $kind, committing neither"
  else bad "land: -m lands the dirty work with its provisioned env files $kind, committing neither" "rc=$rc; out=$out"; fi
done
land_fixture locked-land
/usr/bin/git -C "$repo" worktree lock --reason 'post-merge gate running' "$w" || exit 2
invoke land locked-land
if [[ "$rc" -eq 0 && "$(fgit "$repo" rev-parse main)" == "$tip" && -d "$w" && "$out" == *"Worktree kept (locked): $w — post-merge gate running"* ]] && has_branch locked-land && ! grep -qx 'free locked-land' "$trace"; then
  ok 'land: a locked worktree lands and is kept with its branch, its lock reason reported'
else bad 'land: a locked worktree lands and is kept with its branch, its lock reason reported' "rc=$rc; out=$out"; fi
# main moves the submodule's pin forward (v2 descends from the old pin) while the pipelines lag-land
# and follow-sync still hold checkouts at the old pin.
export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=protocol.file.allow GIT_CONFIG_VALUE_0=always
submodule_repo
for p in lag-land follow-sync; do invoke create "$p"; [[ "$rc" -eq 0 ]] || { echo "test-worktree: setup failure: create $p: $out" >&2; exit 2; }; done
sub="$T/sub $seq"; pinned="$(fgit "$repo/vendor" rev-parse HEAD)" || exit 2
printf 'v2\n' > "$sub/lib.txt" && fgit "$sub" commit -q -am v2 && fgit "$repo/vendor" pull -q --ff-only && fgit "$repo" commit -q -am 'bump vendor' || exit 2
moved_pin="$(fgit "$repo/vendor" rev-parse HEAD)" && base="$(fgit "$repo" rev-parse main)" || exit 2
w="$repo/.worktrees/lag-land"
fgit "$w" merge -q --ff-only main && printf 'lag\n' > "$w/work.txt" || exit 2
invoke land lag-land -m 'leftover'
if [[ "$rc" -ne 0 && "$out" == "Error: vendor is checked out at ${pinned:0:12}, behind its pin ${moved_pin:0:12} on pipeline/lag-land; committing it would roll the pin back — run git -C $w submodule update -- vendor; nothing landed" && "$(fgit "$repo" rev-parse main)" == "$base" && "$(fgit "$repo" rev-parse pipeline/lag-land)" == "$base" && -f "$w/work.txt" && -z "$(fgit "$w" diff --cached --name-only)" ]]; then
  ok 'land: -m with a submodule checkout behind its pin refuses in one line, staging, committing and landing nothing'
else bad 'land: -m with a submodule checkout behind its pin refuses in one line, staging, committing and landing nothing' "rc=$rc; out=$out"; fi
w="$repo/.worktrees/follow-sync"
invoke sync follow-sync
if [[ "$rc" -eq 0 && "$out" == *'Synced pipeline/follow-sync with main: 1 commits'$'\n'"Not pushed: $w has no remote" && "$(fgit "$w/vendor" rev-parse HEAD)" == "$moved_pin" && -z "$(fgit "$w" status --porcelain --untracked-files=no --ignore-submodules=none)" ]]; then
  ok 'sync: a clean submodule checkout at the old pin follows the merged pin'
else bad 'sync: a clean submodule checkout at the old pin follows the merged pin' "rc=$rc; out=$out; vendor at $(fgit "$w/vendor" rev-parse HEAD 2>&1)"; fi
# The pipeline's own submodule commit, ahead of its pin and on the remote, so removal keeps nothing.
printf 'v3\n' > "$w/vendor/lib.txt" && fgit "$w/vendor" commit -q -am v3 && fgit "$w/vendor" push -q origin HEAD:refs/heads/ahead && printf 'ahead\n' > "$w/work.txt" || exit 2
ahead="$(fgit "$w/vendor" rev-parse HEAD)" || exit 2
invoke land follow-sync -m 'ahead'
if [[ "$rc" -eq 0 && "$(fgit "$repo" rev-parse main:vendor)" == "$ahead" && "$(fgit "$repo" log -1 --format=%s main)" == ahead && ! -d "$w" ]]; then
  ok 'land: -m with a submodule checkout ahead of its pin commits the moved pin and lands'
else bad 'land: -m with a submodule checkout ahead of its pin commits the moved pin and lands' "rc=$rc; out=$out"; fi
invoke create ghost-land
w="$repo/.worktrees/ghost-land"; ghost=0123456789abcdef0123456789abcdef01234567
[[ "$rc" -eq 0 ]] && fgit "$w" update-index --cacheinfo "160000,$ghost,vendor" && fgit "$w" commit -q -m ghost && printf 'ghost\n' > "$w/work.txt" || exit 2
base="$(fgit "$repo" rev-parse main)" && tip="$(fgit "$w" rev-parse HEAD)" || exit 2
invoke land ghost-land -m 'ghost'
if [[ "$rc" -ne 0 && "$out" == "Error: could not tell whether vendor at ${ahead:0:12} is behind its pin ${ghost:0:12} on pipeline/ghost-land (object missing?); nothing landed" && "$(fgit "$repo" rev-parse main)" == "$base" && "$(fgit "$w" rev-parse HEAD)" == "$tip" ]]; then
  ok 'land: -m with a pin the submodule cannot resolve refuses, an ancestry check that cannot run never passing'
else bad 'land: -m with a pin the submodule cannot resolve refuses, an ancestry check that cannot run never passing' "rc=$rc; out=$out"; fi
# commit: exactly the files named, in the main checkout, a worktree or a submodule of either.
ENV_FILES=.env.test submodule_repo
printf 'PORT=1\n' > "$repo/.env.test" && mkdir "$repo/dir" && printf 'x\n' > "$repo/dir/kept.txt" && printf 'x\n' > "$repo/gone.txt" && printf 'x\n' > "$repo/theirs.txt" || exit 2
fgit "$repo" add -A && fgit "$repo" commit -q -m 'commit fixture' || exit 2
invoke create verb
w="$repo/.worktrees/verb"
[[ "$rc" -eq 0 && "$(cat "$w/.env.test")" == PORT=12345 && -f "$w/.env.ports" ]] || { echo "test-worktree: setup failure: create verb: $out" >&2; exit 2; }
# snapshot <checkout>: its commit, index and status; an intent-to-add entry left behind shows in it.
snapshot() { fgit "$1" rev-parse HEAD; fgit "$1" ls-files -s; fgit "$1" status --porcelain --untracked-files=all; }
# refuses <label> <checkout> <error text> <commit arguments>...: one line, after what `above` says git, a hook
# or cat printed first; nothing committed, the index as before.
refuses() {
  local label="commit: refuses $1" at="$2" want="${above:-}Error: $3; nothing committed" was; shift 3
  was="$(snapshot "$at" 2>&1)"
  invoke commit "$@"
  if [[ "$rc" -ne 0 && "$out" == "$want" && "$(snapshot "$at" 2>&1)" == "$was" ]]; then ok "$label"
  else bad "$label" "rc=$rc; out=$out" "want=$want"; fi
}
# commits <label> <checkout> <branch> <name-status lines, comma-joined> <commit arguments>...: one commit on top.
commits() {
  local label="commit: $1" at="$2" branch="$3" want="$4" was held; shift 4
  was="$(fgit "$at" rev-parse HEAD)"
  invoke commit "$@"
  held="$(fgit "$at" show --format= --name-status --no-renames HEAD | tr '\t\n' ' ,')"
  if [[ "$rc" -eq 0 && "$out" == "Committed: $(fgit "$at" rev-parse --short=12 HEAD) $(fgit "$at" log -1 --format=%s) on $branch"* && "$(fgit "$at" rev-parse HEAD^)" == "$was" && "$held" == "$want" ]]; then ok "$label"
  else bad "$label" "rc=$rc; out=$out; held=$held"; fi
}
printf 'staged\n' > "$repo/theirs.txt" && fgit "$repo" add theirs.txt && printf 'later\n' > "$repo/theirs.txt" && printf 'mine\n' > "$repo/base.txt" && printf 'mine\n' > "$repo/dir/a b.txt" && rm "$repo/gone.txt" && printf 'PORT=2\n' > "$repo/.env.test" || exit 2
staged="$(fgit "$repo" diff --cached)"
printf 'from a file\n\n# kept\n' > "$T/msg" || exit 2
commits "-F, a new, a modified and a deleted file and the checkout's own env file, on main" "$repo" main 'M .env.test,M base.txt,A dir/a b.txt,D gone.txt,' -F "$T/msg" -- base.txt 'dir/a b.txt' gone.txt .env.test ./base.txt
if [[ "$(fgit "$repo" log -1 --format=%B)" == "$(cat "$T/msg")" && "$(fgit "$repo" diff --cached)" == "$staged" && "$(cat "$repo/theirs.txt")" == later ]]; then
  ok "commit: the message stays as written, another chat's staged and unstaged work as it was"
else bad "commit: the message stays as written, another chat's staged and unstaged work as it was" "$(fgit "$repo" status --porcelain)"; fi

# Every refusal below names a changed file, so only the fault under test stops it.
for at in "$repo" "$w"; do printf 'next\n' > "$at/base.txt" && printf 'n\n' > "$at/fresh.txt" || exit 2; done
refuses 'no path' "$repo" 'no path named after --' -m m --
refuses 'paths without --' "$repo" 'unknown commit option: base.txt (paths follow --)' -m m base.txt
refuses 'an option without its value' "$repo" '-m needs a value' -m -- base.txt
refuses 'two messages' "$repo" 'one message only, -m or -F' -m m -F "$T/msg" -- base.txt
above="$(cat -- "$T/no-msg" 2>&1)"$'\n' refuses 'an unreadable message file' "$repo" "could not read the message file $T/no-msg" -F "$T/no-msg" -- base.txt
refuses 'an empty message' "$repo" 'empty message' -m $' \n' -- base.txt
refuses 'an attribution line' "$repo" 'the message carries a Co-Authored-By line' -m $'m\n\nco-authored-by: A <a@example.invalid>' -- base.txt
refuses 'a session URL' "$repo" 'the message carries a session URL' -m $'m\n\nhttps://claude.ai/code/session_0abc' -- base.txt
refuses 'a directory that is no checkout' "$repo" "$repo/dir is not the top of a checkout" --repo "$repo/dir" -m m -- kept.txt
refuses 'a checkout of another repository' "$T/sub $seq" "$T/sub $seq is neither the main checkout, a worktree under .worktrees/ nor a submodule inside one" --repo "$T/sub $seq" -m m -- lib.txt
refuses 'the whole checkout' "$repo" "path '.' names the whole checkout; name each file" -m m -- base.txt .
refuses 'a path outside the checkout' "$repo" "path '../msg' lies outside $repo" -m m -- base.txt ../msg
refuses 'a directory' "$repo" 'dir is a directory; name each file' -m m -- base.txt dir/
refuses 'a glob, a path with no change' "$repo" '*.txt has no change to commit (unchanged, missing or ignored; a path is literal, never a glob)' -m m -- base.txt '*.txt'
for f in .env.test .env.ports; do
  refuses "$f, provisioned into a worktree" "$w" "$f is an env file this script provisions into a worktree, never committed from one" --repo "$w" -m m -- base.txt "$f"
done
refuses 'a file of a submodule named from its superproject' "$w" "vendor/lib.txt lies in another checkout ($w/vendor); name it with --repo" --repo "$w" -m m -- vendor/lib.txt
refuses 'a detached HEAD' "$w/vendor" "$w/vendor is on a detached HEAD" --repo "$w/vendor" -m m -- lib.txt
fgit "$w" rm -q --cached theirs.txt || exit 2
refuses 'a file staged as deleted that still lies on disk' "$w" "theirs.txt is staged as deleted while it still lies on disk, which only a commit from the index records" --repo "$w" -m m -- theirs.txt
fgit "$w" reset -q -- theirs.txt && mv "$w/dir" "$T/dir" || exit 2
refuses 'a tracked directory gone from disk' "$w" 'dir is a directory holding dir/kept.txt; name each file' --repo "$w" -m m -- dir
mv "$T/dir" "$w/dir" && fgit "$w" symbolic-ref HEAD refs/heads/unborn || exit 2
refuses 'a branch with no commit' "$w" "unborn in $w has no commit yet" --repo "$w" -m m -- base.txt
fgit "$w" symbolic-ref HEAD refs/heads/pipeline/verb || exit 2
# The file is written directly: git 2.53 refuses update-ref on MERGE_HEAD.
merge_head="$(fgit "$w" rev-parse --path-format=absolute --git-path MERGE_HEAD)" && fgit "$w" rev-parse main > "$merge_head" || exit 2
refuses 'a merge in progress' "$w" "a merge, rebase or cherry-pick is in progress in $w (MERGE_HEAD)" --repo "$w" -m m -- base.txt
rm -- "$merge_head" || exit 2
hook="$repo/.git/hooks/pre-commit"
mkdir -p "$repo/.git/hooks" && printf '#!/bin/sh\necho "hook refused" >&2\nexit 1\n' > "$hook" && chmod +x "$hook" || exit 2
above=$'hook refused\n' refuses 'what a hook refuses, a new file among the paths' "$repo" 'git commit refused (see above)' -m m -- base.txt fresh.txt
printf '#!/bin/sh\ngit add fresh.txt\n' > "$hook" || exit 2
invoke commit -m widened -- base.txt
sha="$(fgit "$repo" rev-parse --short=12 HEAD)"
if [[ "$rc" -eq 1 && "$out" == "Committed: $sha widened on main"*"Error: $sha does not hold exactly the named paths (a hook?): unnamed fresh.txt; the commit stands on main, not pushed" ]]; then
  ok 'commit: a commit a hook widened is an error naming the extra path'
else bad 'commit: a commit a hook widened is an error naming the extra path' "rc=$rc; out=$out"; fi
rm "$hook" || exit 2

commits 'a file in a worktree, named by its absolute path' "$w" pipeline/verb 'M base.txt,' --repo "$w" -m m -- "$w/base.txt"
fgit "$w/vendor" switch -q -c feature && printf 'p\n' > "$w/vendor/lib.txt" || exit 2
commits "a file inside a worktree's submodule" "$w/vendor" feature 'M lib.txt,' --repo "$w/vendor" -m m -- lib.txt
commits "that submodule's gitlink, ahead of its pin" "$w" pipeline/verb 'M vendor,' --repo "$w" -m m -- vendor/
pin="$(fgit "$w" rev-parse HEAD:vendor)" && fgit "$w/vendor" checkout -q --detach HEAD^ && at="$(fgit "$w/vendor" rev-parse HEAD)" || exit 2
refuses 'a gitlink whose checkout is behind its pin' "$w" "vendor is checked out at ${at:0:12}, behind its pin ${pin:0:12} on pipeline/verb; committing it would roll the pin back — run git -C $w submodule update -- vendor" --repo "$w" -m m -- fresh.txt vendor
commits 'a file beside a submodule behind its pin that nobody named' "$w" pipeline/verb 'A fresh.txt,' --repo "$w" -m m -- fresh.txt
unset GIT_CONFIG_COUNT GIT_CONFIG_KEY_0 GIT_CONFIG_VALUE_0
# The settings file. put_settings <line>...: commit these lines as the fixture's settings.
put_settings() { printf '%s\n' "$@" > "$repo/$CONF" && fgit "$repo" add -f "$CONF" && fgit "$repo" commit -q --allow-empty -m settings || exit 2; }
# says <label> <exit code> <whole output> <command>...
says() {
  local label="$1" code="$2" want="$3"; shift 3
  "$@"
  if [[ "$rc" -eq "$code" && "$out" == "$want" ]]; then ok "$label"; else bad "$label" "rc=$rc; out=$out" "want rc=$code; $want"; fi
}
fixture
main='main-branch = main' script='names one script inside the project, never a command line:'
while IFS='|' read -r line want; do
  put_settings "$main" "$line"
  says "settings: refuses '$line'" 1 "Error: $CONF line 2$want; nothing done" invoke list
done <<EOF
chekc = .claude/scripts/check.sh|: unknown setting 'chekc'
Check = .claude/scripts/check.sh|: unknown setting 'Check'
main-branch = main| repeats main-branch
check .claude/scripts/check.sh| is no key = value: check .claude/scripts/check.sh
check =|: check takes plain words, not ''
check = a.sh; id|: check takes plain words, not 'a.sh; id'
check = \$(id)|: check takes plain words, not '\$(id)'
check = .claude/scripts/check.sh --fast|: check $script .claude/scripts/check.sh --fast
check = /bin/true|: check $script /bin/true
check = tools/../../check.sh|: check $script tools/../../check.sh
ports = .claude/scripts/alloc-ports.sh list|: ports $script .claude/scripts/alloc-ports.sh list
verb = prove|: verb takes a name and one script inside the project, not 'prove'
verb = prove .claude/scripts/check.sh --all|: verb takes a name and one script inside the project, not 'prove .claude/scripts/check.sh --all'
verb = prove ../check.sh|: verb takes a name and one script inside the project, not 'prove ../check.sh'
verb = -m .claude/scripts/check.sh|: verb takes a name and one script inside the project, not '-m .claude/scripts/check.sh'
verb = create .claude/scripts/check.sh|: create is this script's own verb
verb = sync .claude/scripts/check.sh|: sync is this script's own verb
verb = land .claude/scripts/check.sh|: land is this script's own verb
verb = remove .claude/scripts/check.sh|: remove is this script's own verb
verb = list .claude/scripts/check.sh|: list is this script's own verb
verb = prune .claude/scripts/check.sh|: prune is this script's own verb
verb = commit .claude/scripts/check.sh|: commit is this script's own verb
install = . git push|: install takes a directory, then a package manager or a script of the project, not '. git push'
install = . bash -c id|: install takes a directory, then a package manager or a script of the project, not '. bash -c id'
install = . /bin/sh|: install takes a directory, then a package manager or a script of the project, not '. /bin/sh'
install = npm|: install takes a directory, then a package manager or a script of the project, not 'npm'
install = ../other npm ci|: install takes a directory, then a package manager or a script of the project, not '../other npm ci'
env = ../.env|: env names one file inside the project, not '../.env'
env-port = .env PORT|: env-port takes an env file, a key and a {NAME}_PORT, not '.env PORT'
env-port = .env PORT APP|: env-port takes an env file, a key and a {NAME}_PORT, not '.env PORT APP'
discard = yes|: discard is on or off, not 'yes'
worktrees = no|: worktrees is on or off, not 'no'
push = yes|: push is on or off, not 'yes'
branch-prefix = -x|: branch-prefix is no branch name: -x
protected-branch = a..b|: protected-branch is no branch name: a..b
teardown = . nuke all|: teardown takes a directory and a make target, not '. nuke all'
residue = ~/../notes|: residue is no directory: ~/../notes
EOF
put_settings "$main" 'verb = prove .claude/scripts/check.sh' 'verb = prove .claude/scripts/bootstrap.sh'
says 'settings: refuses one verb named twice' 1 "Error: $CONF line 3 repeats the verb prove; nothing done" invoke list
put_settings "$main" 'env-port = .env PORT APP_PORT'
says 'settings: refuses an env-port in a file no env line copies' 1 "Error: $CONF: env-port names .env, which no env line copies; nothing done" invoke list
put_settings "$main" 'env = .env' 'env-port = .env PORT APP_PORT'
says 'settings: refuses an env-port without a port script' 1 "Error: $CONF: env-port needs ports; nothing done" invoke list
for text in '' 'branch-prefix = x'; do
  put_settings "$text"
  says "settings: refuses a file without main-branch ('$text')" 1 "Error: $CONF sets no main-branch; nothing done" invoke list
done
put_settings '# a comment' "  $main "$'\r' $'check=.claude/scripts/check.sh\r'
listed="$(fgit "$repo" worktree list)"
says 'settings: blanks, a comment, no blanks round the = and CRLF line ends all parse' 0 "$listed" invoke list
cat "$SHIPPED_CONF" > "$repo/$CONF" && fgit "$repo" commit -q -am shipped || exit 2
says "settings: the shipped template parses" 0 "$(fgit "$repo" worktree list)"$'\n\n=== Port Allocations ===' invoke list

# Only the settings git tracks unchanged from HEAD count, and every script they name.
fixture; stale="Error: $repo/$CONF is not tracked and unchanged from HEAD; nothing done"
printf 'mine\n' > "$repo/base.txt" && printf 'worktrees = on\n' >> "$repo/$CONF" || exit 2
says 'settings: an uncommitted edit refuses a commit' 1 "$stale" invoke commit -m m -- base.txt
says 'settings: an uncommitted edit refuses its own commit' 1 "$stale" invoke commit -m m -- "$CONF"
fgit "$repo" add "$CONF" || exit 2
says 'settings: a staged edit refuses a create' 1 "$stale" invoke create x
fgit "$repo" reset -q --hard && rm "$repo/$CONF" || exit 2
says 'settings: a deleted file still in HEAD refuses, never the defaults' 1 "$stale" invoke list
fgit "$repo" show "HEAD:$CONF" > "$T/conf" && ln -s "$T/conf" "$repo/$CONF" || exit 2
says 'settings: a link to the same bytes refuses' 1 "$stale" invoke list
rm "$repo/$CONF" && fgit "$repo" rm -q --cached "$CONF" && fgit "$repo" commit -q -m 'no settings' && settings > "$repo/$CONF" || exit 2
says 'settings: an untracked file refuses' 1 "$stale" invoke list
rm "$repo/$CONF" && printf 'mine\n' > "$repo/base.txt" || exit 2
says 'no settings: list runs' 0 "$(fgit "$repo" worktree list)" invoke list
for verb in 'create x' 'sync x' 'land x' 'remove x' prune prove; do
  # shellcheck disable=SC2086 # a verb and its name
  says "no settings: $verb refuses" 1 "Error: ${verb% x} needs this project's settings, and $repo has no $CONF; nothing done" invoke $verb
done
invoke commit -m 'bare commit' -- base.txt
if [[ "$rc" -eq 0 && "$out" == "Committed: $(fgit "$repo" rev-parse --short=12 HEAD) bare commit on main"$'\nM\tbase.txt\nLeft uncommitted: 0 paths\n'"Not pushed: main goes out only on the user's order" ]]; then ok 'no settings: commit runs'
else bad 'no settings: commit runs' "rc=$rc; out=$out"; fi
own=.claude/scripts/worktree.sh; printf 'x\n' > "$repo/$own" && printf 'next\n' > "$repo/base.txt" || exit 2
own_first="Error: $repo runs its own $own until it has $CONF; nothing done"
says "no settings: a project with a worktree.sh of its own is refused whole" 1 "$own_first" invoke commit -m m -- base.txt
fgit "$repo" add "$own" && fgit "$repo" commit -q -m own && rm "$repo/$own" || exit 2
says "no settings: the same while only HEAD still holds it" 1 "$own_first" invoke commit -m m -- base.txt

fixture; put_settings 'worktrees = off' 'verb = prove .claude/scripts/prove.sh'
for verb in 'create x' 'sync x' 'land x' 'remove x' prune list; do
  # shellcheck disable=SC2086 # a verb and its name
  says "worktrees = off: $verb refuses" 1 "Error: ${verb% x} is off in this repository: work lands in its one checkout, never a worktree; nothing done" invoke $verb
done
printf 'mine\n' > "$repo/base.txt" || exit 2
says 'worktrees = off: commit runs, --dry-run committing nothing' 0 'Would commit: 1 paths on main' invoke commit --dry-run -m m -- base.txt
says 'commit: --dry-run still refuses what a commit would' 1 'Error: gone.txt has no change to commit (unchanged, missing or ignored; a path is literal, never a glob); nothing committed' invoke commit --dry-run -m m -- gone.txt
prove=.claude/scripts/prove.sh; proven="Error: $prove is not a file git tracks unchanged from HEAD in $repo; nothing done"
says "a project's verb: a script that is missing refuses" 1 "$proven" invoke prove
printf '#!/bin/sh\necho "$WORKTREE_SH|$WORKTREE_ROOT|$*"\n' > "$repo/$prove" && chmod +x "$repo/$prove" || exit 2
says "a project's verb: an untracked script refuses" 1 "$proven" invoke prove
fgit "$repo" add "$prove" && fgit "$repo" commit -q -m prove || exit 2
says "a project's verb: the committed script runs, told this script and the main checkout" 0 "$LINK|$repo|--all a b" invoke prove --all 'a b'
printf 'echo edited\n' >> "$repo/$prove" || exit 2
says "a project's verb: an uncommitted edit of the script refuses" 1 "$proven" invoke prove
fgit "$repo" checkout -q -- "$prove" && chmod -x "$repo/$prove" || exit 2
says "a project's verb: a script that is not executable refuses" 1 "Error: $repo/$prove is not executable; nothing done" invoke prove
invoke approve
if [[ "$rc" -eq 2 && "$out" == Usage:* ]]; then ok 'a verb neither the script nor the settings know is a usage error'
else bad 'a verb neither the script nor the settings know is a usage error' "rc=$rc; out=$out"; fi

# The project is the one the current directory lies in.
fixture; put_settings "$main"; invoke create here
if [[ "$rc" -eq 0 && "$(fgit "$repo/.worktrees/here" symbolic-ref --short HEAD)" == flight/here ]]; then ok 'create: the default branch prefix is flight'
else bad 'create: the default branch prefix is flight' "rc=$rc; out=$out"; fi
printf 'w\n' > "$repo/.worktrees/here/base.txt" && mkdir "$repo/.worktrees/here/deep" || exit 2
says 'commit: from inside a worktree its checkout is the default' 0 'Would commit: 1 paths on flight/here' invoke_in "$repo/.worktrees/here/deep" commit --dry-run -m m -- base.txt
other="$repo"; fixture
export GIT_DIR="$other/.git" GIT_WORK_TREE="$other"
says "the project is the current directory's, never the environment's" 0 "$(env -u GIT_DIR -u GIT_WORK_TREE /usr/bin/git -C "$repo" worktree list)"$'\n\n=== Port Allocations ===' invoke list
unset GIT_DIR GIT_WORK_TREE
says 'a directory in no checkout refuses' 1 "Error: $T lies in no Git checkout; nothing done" invoke_in "$T" list

# The check: what it is given, what red, a file changed under it and a script edited under it do.
CHECK_CASE=1 fixture
check=.claude/scripts/check.sh; unproven="Error: $check is not a file git tracks unchanged from HEAD in $repo; nothing done"
printf 'mine\n' > "$repo/base.txt" && printf 'mine\n' > "$repo/a b.txt" || exit 2
before="$(fgit "$repo" rev-parse HEAD)"
# held_back <label> <output> <command>...: the exact refusal, and main and the index as they were.
held_back() {
  says "$1" 1 "$2" "${@:3}"
  [[ "$(fgit "$repo" rev-parse HEAD)" == "$before" && -z "$(fgit "$repo" diff --cached --name-only)" ]] || bad "$1: main or the index moved" "$(fgit "$repo" status --porcelain)"
}
CHECK_DOES='echo no proof >&2; exit 7' held_back 'check: red refuses the commit' $'no proof\n'"Error: the check $check did not pass (exit 7, see above); nothing committed" invoke commit -m m -- base.txt 'a b.txt'
if [[ "$(cat "$trace.check")" == "$repo|main|base.txt|a b.txt|" ]]; then ok 'check: runs in the checkout with the branch and the named files'
else bad 'check: runs in the checkout with the branch and the named files' "$(cat "$trace.check")"; fi
CHECK_DOES='echo later >> base.txt' held_back 'check: a named file changed while it ran refuses' 'Error: a named file changed while the check ran; nothing committed' invoke commit -m m -- base.txt
rm "$trace.check" || exit 2
says 'commit: --dry-run names a check it does not run' 0 'Would commit: 1 paths on main' invoke commit --dry-run -m m -- base.txt
printf '# edited\n' >> "$repo/$check" || exit 2
held_back 'check: an uncommitted edit of the script refuses' "$unproven" invoke commit -m m -- base.txt
held_back 'check: its own edit is refused too' "$unproven" invoke commit -m m -- "$check"
fgit "$repo" show "HEAD:$check" > "$T/check.sh" && chmod +x "$T/check.sh" && rm "$repo/$check" && ln -s "$T/check.sh" "$repo/$check" || exit 2
held_back 'check: a link to the same bytes refuses' "$unproven" invoke commit -m m -- base.txt
rm "$repo/$check" || exit 2
held_back 'check: a missing script refuses' "$unproven" invoke commit -m m -- base.txt
if [[ ! -e "$trace.check" ]]; then ok 'check: none of these ran it'
else bad 'check: none of these ran it' "$(cat "$trace.check")"; fi
fgit "$repo" checkout -q -- "$check" || exit 2
invoke commit -m green -- base.txt
if [[ "$rc" -eq 0 && "$(fgit "$repo" log -1 --format=%s)" == green && "$(cat "$trace.check")" == "$repo|main|base.txt|" ]]; then ok 'check: green lets the commit through'
else bad 'check: green lets the commit through' "rc=$rc; out=$out"; fi
rm "$repo/a b.txt" && invoke create checked
w="$repo/.worktrees/checked"
printf 'work\n' > "$w/work.txt" && fgit "$w" add work.txt && fgit "$w" commit -q -m work && printf 'left\n' > "$w/base.txt" && printf 'new\n' > "$w/new file.txt" || exit 2
before="$(fgit "$repo" rev-parse main)" tip="$(fgit "$w" rev-parse HEAD)" was="$(fgit "$w" status --porcelain)"
# not_landed <label> <output> <command>...: refused, with main, the flight's branch and its leftovers as they were.
not_landed() {
  says "$1" 1 "$2" "${@:3}"
  [[ "$(fgit "$repo" rev-parse main)" == "$before" && "$(fgit "$w" rev-parse HEAD)" == "$tip" && "$(fgit "$w" status --porcelain)" == "$was" ]] || bad "$1: something moved" "$(fgit "$w" status --porcelain)"
}
CHECK_DOES='echo no proof >&2; exit 1' not_landed 'check: red refuses the landing before the leftovers are committed' $'no proof\n'"Error: the check $check did not pass (exit 1, see above); nothing landed" invoke land checked -m left
if [[ "$(cat "$trace.check")" == "$w|main|base.txt|work.txt|new file.txt|" ]]; then ok 'check: a landing hands it main and every file that would land, never .env.ports'
else bad 'check: a landing hands it main and every file that would land, never .env.ports' "$(cat "$trace.check")"; fi
printf '# edited\n' >> "$repo/$check" || exit 2
not_landed 'check: an uncommitted edit of the script refuses the landing' "$unproven" invoke land checked -m left
fgit "$repo" checkout -q -- "$check" || exit 2
CHECK_DOES='echo x > late.txt' says 'check: a worktree that changed while it ran refuses the landing' 1 "Error: $w changed while the check ran; nothing landed" invoke land checked -m left
rm "$w/late.txt" || exit 2
CHECK_DOES='exit 1' says 'check: a worktree commit runs it on its own branch' 1 "Error: the check $check did not pass (exit 1, see above); nothing committed" invoke commit --repo "$w" -m m -- base.txt
if [[ "$(cat "$trace.check")" == "$w|pipeline/checked|base.txt|" ]]; then ok 'check: a worktree commit names the worktree and its branch'
else bad 'check: a worktree commit names the worktree and its branch' "$(cat "$trace.check")"; fi
invoke land checked -m left
if [[ "$rc" -eq 0 && "$(fgit "$repo" log -1 --format=%s main)" == left && ! -d "$w" ]]; then ok 'check: green lands the branch and its leftovers'
else bad 'check: green lands the branch and its leftovers' "rc=$rc; out=$out"; fi

# env-port: the allocated port takes the port's place in a value, whatever else the value holds.
fixture
put_settings "$main" 'ports = .claude/scripts/alloc-ports.sh' 'env = .env.test' 'env = .env.absent' 'env-port = .env.test BARE FIXTURE_PORT' 'env-port = .env.test QUOTED FIXTURE_PORT' \
  'env-port = .env.test HOST FIXTURE_PORT' 'env-port = .env.test URL FIXTURE_PORT' 'env-port = .env.test SLASH FIXTURE_PORT' 'env-port = .env.absent X FIXTURE_PORT'
env_lines() { printf '# ports\nBARE=%s\nQUOTED="%s"\nHOST=localhost:%s\nURL="postgres://u:p4@db:%s/name1?x=1:2"\nSLASH=http://localhost:%s/\nURL_OTHER=http://x:5432/\n' "$1" "$1" "$1" "$1" "$1"; }
env_lines 5432 > "$repo/.env.test" || exit 2
invoke create ported
if [[ "$rc" -eq 0 && "$(cat "$repo/.worktrees/ported/.env.test")" == "$(env_lines 12345)" && "$(env_lines 5432)" == "$(cat "$repo/.env.test")" ]]; then ok "env-port: a bare, a quoted, a host's and a URL's port are rewritten, the rest of the file and the project's own copy kept"
else bad "env-port: a bare, a quoted, a host's and a URL's port are rewritten, the rest of the file and the project's own copy kept" "rc=$rc; out=$out" "$(cat "$repo/.worktrees/ported/.env.test" 2>&1)"; fi
seen=0
for value in 'OTHER=1' 'BARE=' 'BARE=localhost' 'BARE=http://localhost/'; do
  seen=$((seen + 1)); w="$repo/.worktrees/portless-$seen"
  env_lines 5432 | sed "s|^BARE=.*|$value|" > "$repo/.env.test" || exit 2
  says "env-port: '$value' leaves no port to rewrite and the create fails" 1 "Error: could not put FIXTURE_PORT in BARE of .env.test (no such port, key or port in its value); partial worktree: $w" invoke create "portless-$seen"
done

# An env file the repository ignores never stops a sync of dirty work (git refuses an ignored exclude pathspec).
ENV_FILES=.env.test fixture
printf '.env.test\n.env.ports\n.worktrees/\n' > "$repo/.gitignore" && fgit "$repo" add .gitignore && fgit "$repo" commit -q -m ignore && printf 'PORT=1\n' > "$repo/.env.test" || exit 2
invoke create ignored-env
w="$repo/.worktrees/ignored-env"
printf 'moved\n' > "$repo/moved.txt" && fgit "$repo" add moved.txt && fgit "$repo" commit -q -m moved && printf 'dirty\n' > "$w/base.txt" && printf 'new\n' > "$w/new.txt" || exit 2
export GIT_AUTHOR_NAME=fixture GIT_AUTHOR_EMAIL=fixture@example.invalid GIT_COMMITTER_NAME=fixture GIT_COMMITTER_EMAIL=fixture@example.invalid
invoke sync ignored-env
if [[ "$rc" -eq 0 && "$out" == 'Synced pipeline/ignored-env with main: 1 commits'$'\n'"Not pushed: $w has no remote" && "$(cat "$w/base.txt" "$w/new.txt" "$w/moved.txt" "$w/.env.test")" == $'dirty\nnew\nmoved\nPORT=12345' ]]; then ok 'sync: dirty work rides the merge beside git-ignored env files'
else bad 'sync: dirty work rides the merge beside git-ignored env files' "rc=$rc; out=$out"; fi

# The push: every branch a verb moved goes to its remote, here a bare repository beside the project.
main_stays="Not pushed: main goes out only on the user's order"
hub_for() { hub="$T/hub $seq.git"; /usr/bin/git init -q --bare -b develop "$hub" && fgit "$repo" remote add origin "$hub" || exit 2; }
# push_fixture <settings line>...: main and develop pushed, develop checked out and its flights' main-branch.
push_fixture() {
  fixture; hub_for
  fgit "$repo" switch -q -c develop && put_settings 'main-branch = develop' 'branch-prefix = pipeline' "$@" && fgit "$repo" push -q -u origin develop main || exit 2
}
# edit <checkout>: the change the next commit takes.
edit() { seen=$((seen + 1)); printf 'edit %s\n' "$seen" > "$1/base.txt" || exit 2; }
# pushes <label> <exit code> <last lines> <refs of the hub> <command>...: the hub holds exactly these refs
# afterwards, each `<ref>=<revision of the project>`, a full sha standing for itself.
pushes() {
  local label="$1" code="$2" want="$3" refs="$4" pair held wanted; shift 4
  "$@"
  wanted="$(for pair in $refs; do echo "${pair%%=*} $(fgit "$repo" rev-parse "${pair#*=}")"; done | sort)"
  held="$(fgit "$hub" for-each-ref --format='%(refname:short) %(objectname)' | sort)"
  if [[ "$rc" -eq "$code" && $'\n'"$out" == *$'\n'"$want" && "$held" == "$wanted" ]]; then ok "$label"
  else bad "$label" "rc=$rc; out=$out" "want rc=$code; $want" "hub: $held" "want: $wanted"; fi
}
# another <branch>: someone else's commit on the hub's branch, its sha in theirs.
another() {
  local at="$T/another $seq"
  [[ -d "$at" ]] || /usr/bin/git clone -q "$hub" "$at" || exit 2
  fgit "$at" fetch -q && fgit "$at" checkout -q --detach "origin/$1" && fgit "$at" commit -q --allow-empty -m theirs && fgit "$at" push -q origin "HEAD:refs/heads/$1" || exit 2
  theirs="$(fgit "$at" rev-parse HEAD)" || exit 2
}
# refusing <repository>: its pre-push hook says why on two lines and refuses.
refusing() { mkdir -p "$1/hooks" && printf '#!/bin/sh\necho "scanning"\necho "the gate is red" >&2\nexit 1\n' > "$1/hooks/pre-push" && chmod +x "$1/hooks/pre-push" || exit 2; }
# stands <label> <checkout> <sha>: its branch holds one commit on top of <sha>, the one whose push failed.
stands() { if [[ "$(fgit "$2" rev-parse HEAD^)" == "$3" ]]; then ok "$1"; else bad "$1" "$(fgit "$2" log --oneline -3)"; fi; }

push_fixture; old="$(fgit "$repo" rev-parse develop)"
fgit "$repo" commit -q --allow-empty -m "another chat's" && fgit "$repo" tag -a -m v v9 && fgit "$repo" config push.followTags true && edit "$repo" || exit 2
pushes 'push: --dry-run pushes nothing' 0 'Would commit: 1 paths on develop' "develop=$old main=main" \
  invoke commit --dry-run -m m -- base.txt
pushes "push: a commit goes out with the ones other chats left, the count named, no tag beside them" 0 'Pushed: develop to origin/develop (2 commits)' 'develop=develop main=main' \
  invoke commit -m m -- base.txt
fgit "$repo" config --unset push.followTags || exit 2
refusing "$repo/.git"; old="$(fgit "$repo" rev-parse develop)"; edit "$repo"
pushes "push: a pre-push hook that refuses is exit 3, its output passed on and its last line the reason" 3 $'scanning\nthe gate is red\nError: committed on develop, but the push failed: the gate is red' "develop=$old main=main" \
  invoke commit -m m -- base.txt
stands 'push: the commit a hook kept back stands' "$repo" "$old"
printf '#!/bin/sh\ngit add extra.txt\n' > "$repo/.git/hooks/pre-commit" && chmod +x "$repo/.git/hooks/pre-commit" && rm "$repo/.git/hooks/pre-push" && printf 'x\n' > "$repo/extra.txt" && edit "$repo" || exit 2
invoke commit -m widened -- base.txt
if [[ "$rc" -eq 1 && "$out" == *'the commit stands on develop, not pushed' && "$(fgit "$hub" rev-parse develop)" == "$old" ]]; then ok 'push: a commit a hook widened stays here'
else bad 'push: a commit a hook widened stays here' "rc=$rc; out=$out"; fi

# Another process switches the shared checkout while git commits: the commit is on a branch nobody pushes.
push_fixture; old="$(fgit "$repo" rev-parse develop)"; fgit "$repo" branch -q other || exit 2
printf '#!/bin/sh\ngit symbolic-ref HEAD refs/heads/other\n' > "$repo/.git/hooks/pre-commit" && chmod +x "$repo/.git/hooks/pre-commit" && edit "$repo" || exit 2
invoke commit -m m -- base.txt
if [[ "$rc" -eq 1 && "$out" == "Error: committed $(fgit "$repo" rev-parse --short=12 other), but not on develop (the checkout switched branches), so it is not pushed" && "$(fgit "$hub" rev-parse develop)" == "$old" ]]; then ok 'push: a commit that landed on another branch is named, nothing pushed'
else bad 'push: a commit that landed on another branch is named, nothing pushed' "rc=$rc; out=$out"; fi

# A remote that takes the connection and never answers: git's own bound ends the push, the commit stands.
push_fixture; old="$(fgit "$repo" rev-parse develop)"; edit "$repo"
python3 -c 'import signal, socket, sys
s = socket.create_server(("127.0.0.1", 0)); print(s.getsockname()[1], file=open(sys.argv[1], "w")); signal.pause()' "$T/mute.port" & mute=$!
shtest_wait_until 'the mute remote listens' test -s "$T/mute.port"
fgit "$repo" remote set-url origin "http://127.0.0.1:$(cat "$T/mute.port")/hub.git" || exit 2
QUICK_STALL=1 invoke commit -m m -- base.txt
kill "$mute"; wait "$mute" 2>/dev/null
if [[ "$rc" -eq 3 && "$out" == *$'\nError: committed on develop, but the push failed: fatal: '*'Operation too slow'* ]]; then ok 'push: a remote that stalls is exit 3, never a hang'
else bad 'push: a remote that stalls is exit 3, never a hang' "rc=$rc; out=$out"; fi
stands 'push: the commit whose push stalled stands' "$repo" "$old"

push_fixture; another develop; old="$(fgit "$repo" rev-parse develop)"; edit "$repo"
pushes "push: a remote that moved is exit 3, nothing forced" 3 'Error: committed on develop, but the push failed: origin/develop holds commits develop lacks' "develop=$theirs main=main" \
  invoke commit -m m -- base.txt
stands 'push: the commit the remote refused stands' "$repo" "$old"
fgit "$repo" fetch -q && edit "$repo" || exit 2
pushes "push: the same once its commits are fetched" 3 'Error: committed on develop, but the push failed: origin/develop holds commits develop lacks' "develop=$theirs main=main" \
  invoke commit -m m -- base.txt
/usr/bin/git init -q --bare "$T/fork.git" && fgit "$repo" remote add fork "$T/fork.git" && fgit "$repo" switch -q -c topic main && fgit "$repo" config branch.topic.remote fork && edit "$repo" || exit 2
fgit "$repo" checkout -q develop -- "$CONF" && fgit "$repo" commit -q -m settings "$CONF" || exit 2
invoke commit -m m -- base.txt
if [[ "$rc" -eq 0 && "$out" == *$'\nPushed: topic to fork/topic ('*' commits)' && "$(fgit "$T/fork.git" rev-parse topic)" == "$(fgit "$repo" rev-parse topic)" ]]; then ok "push: the upstream's remote is taken before origin"
else bad "push: the upstream's remote is taken before origin" "rc=$rc; out=$out"; fi
fgit "$repo" switch -q -c lone && fgit "$repo" remote remove origin && edit "$repo" || exit 2
pushes 'push: remotes without an origin or an upstream are exit 3' 3 "Error: committed on lone, but the push failed: $repo has no remote named origin" "develop=$theirs main=main" \
  invoke commit -m m -- base.txt

for name in main master; do
  push_fixture; old="$(fgit "$repo" rev-parse main)"
  fgit "$repo" switch -q -C "$name" develop && fgit "$repo" branch -q "--set-upstream-to=origin/develop" && edit "$repo" || exit 2
  pushes "push: $name stays, whatever its upstream" 0 "Not pushed: $name goes out only on the user's order" "develop=develop main=$old" \
    invoke commit -m m -- base.txt
done
push_fixture 'push = off'; old="$(fgit "$repo" rev-parse develop)"; edit "$repo"
pushes 'push: push = off keeps the commit here' 0 "Not pushed: push = off in $CONF" "develop=$old main=main" invoke commit -m m -- base.txt

# A flight branch whose upstream is main: the push writes its own name and never main.
push_fixture; fgit "$repo" worktree add -q --track -b pipeline/up "$repo/.worktrees/up" origin/main || exit 2
w="$repo/.worktrees/up"; edit "$w"
pushes "push: a branch that tracks origin/main goes out under its own name, main left alone" 0 'Pushed: pipeline/up to origin/pipeline/up (1 commits)' 'develop=develop main=main pipeline/up=pipeline/up' \
  invoke commit --repo "$w" -m m -- base.txt
if [[ "$(fgit "$repo" config branch.pipeline/up.merge)" == refs/heads/pipeline/up ]]; then ok 'push: the first push sets the upstream'
else bad 'push: the first push sets the upstream' "$(fgit "$repo" config --get-regexp '^branch\.')"; fi
old="$(fgit "$repo" rev-parse pipeline/up)"; edit "$repo"
invoke commit -m 'develop moves' -- base.txt
fgit "$w" checkout -q HEAD^ -- base.txt && fgit "$w" commit -q -m back || exit 2
pushes 'push: sync pushes the branch it merged into' 0 $'Synced pipeline/up with develop: 2 commits\nPushed: pipeline/up to origin/pipeline/up (4 commits)' 'develop=develop main=main pipeline/up=pipeline/up' \
  invoke sync up
invoke sync up
if [[ "$rc" -eq 0 && "$out" == 'pipeline/up is current with develop' ]]; then ok 'push: a sync that moved nothing says nothing of a push'
else bad 'push: a sync that moved nothing says nothing of a push' "rc=$rc; out=$out"; fi
edit "$repo"; invoke commit -m 'develop moves on' -- base.txt
refusing "$repo/.git"; old="$(fgit "$repo" rev-parse pipeline/up)"
pushes 'push: a sync whose push a hook refuses is exit 3, the merge kept' 3 'Error: merged on pipeline/up, but the push failed: the gate is red' "develop=develop main=main pipeline/up=$old" \
  invoke sync up
stands 'push: the merge a hook kept back stands' "$w" "$old"

# flight <name>: a flight whose one commit the script made, and so pushed; pushed here when it did not, so what
# follows judges its own act.
flight() {
  invoke create "$1"; w="$repo/.worktrees/$1"; edit "$w"
  invoke commit --repo "$w" -m "$1" -- base.txt
  [[ "$out" == *"Pushed: pipeline/$1 to origin/pipeline/$1 (1 commits)" ]] || { bad "push: the first commit of flight $1 goes out" "rc=$rc; out=$out"; fgit "$w" push -q -u origin "pipeline/$1" || exit 2; }
  tip="$(fgit "$w" rev-parse HEAD)" || exit 2
}
push_fixture; flight clean
pushes 'push: land pushes develop and deletes the pushed flight branch' 0 'Pushed: develop to origin/develop (1 commits)' "develop=$tip main=main" invoke land clean
if [[ "$out" == *$'\nRemote branch deleted: origin/pipeline/clean\n'* && ! -d "$w" ]] && ! has_branch clean; then ok 'push: land names the branch it deleted on the remote'
else bad 'push: land names the branch it deleted on the remote' "$out"; fi
flight shared; another pipeline/shared
pushes "push: land leaves a flight branch someone else added a commit to" 0 'Pushed: develop to origin/develop (1 commits)' "develop=$tip main=main pipeline/shared=$theirs" invoke land shared
if [[ "$out" == *$'\n'"Remote branch kept: origin/pipeline/shared (its ${theirs:0:12} is not proven to be in origin/develop)"$'\n'* ]]; then ok 'push: land names the branch it left there and why'
else bad 'push: land names the branch it left there and why' "$out"; fi
flight red; refusing "$repo/.git"; old="$(fgit "$hub" rev-parse develop)"
pushes 'push: a landing whose push a hook refuses is exit 3, the flight branch left on the remote' 3 'Error: landed on develop, but the push failed: the gate is red' "develop=$old main=main pipeline/red=$tip pipeline/shared=$theirs" invoke land red
if [[ "$(fgit "$repo" rev-parse develop)" == "$tip" && ! -d "$w" ]] && ! has_branch red; then ok 'push: the landing stands and its worktree is closed'
else bad 'push: the landing stands and its worktree is closed' "$out"; fi
rm "$repo/.git/hooks/pre-push" || exit 2
flight open; old="$(fgit "$hub" rev-parse develop)"
pushes 'push: remove keeps a pushed branch that never landed, here and on the remote' 1 $'Error: branch deletion failed (unmerged?), branch kept: pipeline/open\nError: cleanup of open finished with failures (see above)' "develop=$old main=main pipeline/open=pipeline/open pipeline/red=$(fgit "$hub" rev-parse pipeline/red) pipeline/shared=$theirs" \
  invoke remove open --delete-branch

fixture; hub_for; fgit "$repo" push -q -u origin main || exit 2
old="$(fgit "$repo" rev-parse main)"; flight release
pushes 'push: land onto main pushes nothing and leaves the flight branch on the remote' 0 "$main_stays" "main=$old pipeline/release=$tip" invoke land release
if [[ "$(fgit "$repo" rev-parse main)" == "$tip" && ! -d "$w" ]]; then ok 'push: that landing is complete here'
else bad 'push: that landing is complete here' "$out"; fi

# Submodules: a parent never names a commit its submodule's remote lacks. Both hubs write to one list.
export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=protocol.file.allow GIT_CONFIG_VALUE_0=always
order="$T/order"
listing() { printf '#!/bin/sh\nwhile read -r _ _ ref; do echo "%s $ref"; done >> "%s"\n' "$2" "$order" > "$1/hooks/post-receive" && chmod +x "$1/hooks/post-receive" || exit 2; }
push_fixture; lib="$T/lib.git"
/usr/bin/git init -q --bare -b main "$lib" && /usr/bin/git init -q -b main "$T/seed" && fgit "$T/seed" commit -q --allow-empty -m lib && fgit "$T/seed" push -q "$lib" main || exit 2
fgit "$repo" submodule add -q "$lib" vendor && fgit "$repo" commit -q -m vendor && fgit "$repo" push -q || exit 2
listing "$hub" parent; listing "$lib" vendor
invoke create pins; w="$repo/.worktrees/pins"
# bump: a commit in the flight's submodule that no remote has; pin is its sha.
bump() { fgit "$w/vendor" commit -q --allow-empty -m bump && pin="$(fgit "$w/vendor" rev-parse HEAD)" || exit 2; }
fgit "$w/vendor" switch -q -c feature && bump || exit 2
pushes "push: a submodule's commit goes out before the parent that names it" 0 $'Submodule pushed first: vendor, feature to origin/feature (1 commits)\nPushed: pipeline/pins to origin/pipeline/pins (1 commits)' 'develop=develop main=main pipeline/pins=pipeline/pins' \
  invoke commit --repo "$w" -m m -- vendor
if [[ "$(cat "$order" 2>&1)" == $'vendor refs/heads/feature\nparent refs/heads/pipeline/pins' && "$(fgit "$lib" rev-parse feature)" == "$pin" ]]; then ok 'push: the remotes saw them in that order'
else bad 'push: the remotes saw them in that order' "$(cat "$order" 2>&1)"; fi
kept="$(fgit "$repo" rev-parse pipeline/pins)"
gitdir="$(fgit "$w/vendor" rev-parse --absolute-git-dir)"; refusing "$gitdir"; bump
pushes "push: a submodule whose push is refused holds its parent back, exit 3" 3 "Error: committed on pipeline/pins, but the push failed: submodule vendor at ${pin:0:12} is not on its remote: the gate is red" "develop=develop main=main pipeline/pins=$kept" \
  invoke commit --repo "$w" -m m -- vendor
rm "$gitdir/hooks/pre-push" && fgit "$w/vendor" checkout -q --detach && bump || exit 2
pushes "push: a submodule commit on no branch holds its parent back, exit 3" 3 "Error: committed on pipeline/pins, but the push failed: submodule vendor at ${pin:0:12} is not on its remote: no checkout here has it on a branch" "develop=develop main=main pipeline/pins=$kept" \
  invoke commit --repo "$w" -m m -- vendor
fgit "$w/vendor" switch -q -C main && bump || exit 2
pushes "push: a submodule on main waits for the user's order, and its parent with it" 0 "Not pushed: submodule vendor at ${pin:0:12} is not on its remote: main goes out only on the user's order" "develop=develop main=main pipeline/pins=$kept" \
  invoke commit --repo "$w" -m m -- vendor
if [[ "$(fgit "$lib" rev-parse main)" == "$(fgit "$T/seed" rev-parse main)" ]]; then ok "push: the submodule's main stayed on its remote as it was"
else bad "push: the submodule's main stayed on its remote as it was" "$(fgit "$lib" for-each-ref)"; fi
fgit "$w/vendor" switch -q -C feature || exit 2
pushes "push: a landing sends the submodule's commit before develop" 0 'Pushed: develop to origin/develop (4 commits)' 'develop=develop main=main' invoke land pins
if [[ "$out" == *$'\nSubmodule pushed first: vendor, feature to origin/feature (3 commits)\n'* && "$(fgit "$lib" rev-parse feature)" == "$pin" ]]; then ok 'push: that landing names the submodule it sent first'
else bad 'push: that landing names the submodule it sent first' "$out"; fi
# A branch the submodule's remote dropped leaves its tracking ref here: the remote is asked, never the ref.
invoke create stale; w="$repo/.worktrees/stale"; fgit "$w/vendor" switch -q -c gone && bump && refusing "$repo/.git" || exit 2
invoke commit --repo "$w" -m m -- vendor
[[ "$rc" -eq 3 && "$(fgit "$lib" rev-parse gone)" == "$pin" ]] || bad 'push: setup, the submodule goes out and its parent is refused' "rc=$rc; out=$out"
rm "$repo/.git/hooks/pre-push" && fgit "$lib" update-ref -d refs/heads/gone && edit "$w" || exit 2
invoke commit --repo "$w" -m m -- base.txt
if [[ "$rc" -eq 0 && "$out" == *$'\nSubmodule pushed first: vendor, gone to origin/gone ('* && "$(fgit "$lib" rev-parse gone)" == "$pin" ]]; then ok 'push: a submodule commit its remote dropped goes out again before the parent'
else bad 'push: a submodule commit its remote dropped goes out again before the parent' "rc=$rc; out=$out"; fi
unset GIT_CONFIG_COUNT GIT_CONFIG_KEY_0 GIT_CONFIG_VALUE_0

# A create cut short after a submodule lost its copied origin: the resumed one names the real one again.
export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=protocol.file.allow GIT_CONFIG_VALUE_0=always
INSTALL_CASE=1 submodule_repo
FAIL_INSTALL=1 invoke create cut; w="$repo/.worktrees/cut"
fgit "$w/vendor" remote remove origin || exit 2
invoke create cut
if [[ "$rc" -eq 0 && "$(fgit "$w/vendor" config remote.origin.url)" == "$T/sub $seq" ]]; then ok 'create: a resumed create restores a submodule origin'
else bad 'create: a resumed create restores a submodule origin' "rc=$rc; out=$out; origin=$(fgit "$w/vendor" config remote.origin.url 2>&1)"; fi

# A submodule git skips has no checkout, so its directory is the parent's: the parent gains no remote.
submodule_repo
fgit "$repo" config -f .gitmodules submodule.vendor.update none && fgit "$repo" add .gitmodules && fgit "$repo" commit -q -m skip || exit 2
invoke create skipped
if [[ "$rc" -eq 0 && -e "$repo/vendor/.git" && ! -e "$repo/.worktrees/skipped/vendor/.git" && -z "$(fgit "$repo" remote)" ]]; then ok 'create: a skipped submodule gives its parent no remote'
else bad 'create: a skipped submodule gives its parent no remote' "rc=$rc; out=$out; remotes=$(fgit "$repo" remote -v)"; fi
unset GIT_CONFIG_COUNT GIT_CONFIG_KEY_0 GIT_CONFIG_VALUE_0

# The fixed interface: the header and the case dispatch name one verb set (the header is what callers read).
source "$SOURCE_ROOT/scripts/worktree-verbs.sh"
worktree_verbs_agree "$SUT"; agree=$?
if [[ "$agree" -eq 0 && "$WORKTREE_VERBS_REPORT" == "header($SUT)={commit create land list prune remove sync } case={commit create land list prune remove sync }" ]]; then
  ok 'interface: the header and the case dispatch name the same verbs'
else bad 'interface: the header and the case dispatch name the same verbs' "rc=$agree; $WORKTREE_VERBS_REPORT"; fi
sed 's/^  prune)/  sweep)/' "$SUT" > "$T/drifted.sh" || exit 2
worktree_verbs_agree "$T/drifted.sh"; agree=$?
if [[ "$agree" -eq 1 && "$WORKTREE_VERBS_REPORT" == "header($T/drifted.sh)={commit create land list prune remove sync } case={commit create land list remove sweep sync }" ]]; then
  ok 'interface: a dispatch verb the header does not name is a mismatch'
else bad 'interface: a dispatch verb the header does not name is a mismatch' "rc=$agree; $WORKTREE_VERBS_REPORT"; fi
shtest_end
