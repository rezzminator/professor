#!/usr/bin/env bash
# Exercise .claude/scripts/test.sh, the one test command (scripts/check/), in two fixtures.
# A fake repository whose dev.sh and tools are stubs recording their argv: the usage line, every path
# spelling through the one resolver, the tests and checks each path brings and their argv, the one fence
# call a run and what it is given, every verdict of a test and a check, the missing tool and module, the
# host's verdict when the fence dies or contradicts itself, the log, --full and its exit codes.
# A real Go module on a branch, the real tools, dev.sh alone a stub: what changed (none, no develop,
# committed, uncommitted, untracked, in a plugin), formatting written back, the proof of new tests, each
# input whose change must drop a kept verdict, every fault in one 40-line answer, and the hold: exit 3,
# join, a stale check stopped, one nobody asks for ended with its fence run.
# The host checkout and the real fence are never touched.
#   bash scripts/test-test.sh [the entry point, repository-relative]   (in the fence or on a GitHub-hosted runner, exit 2 anywhere else)
# BROKEN STATE: a missing entry point fails every case (the copy error is printed), never 0 failed.
set -euo pipefail
HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
ENTRY="${1:-.claude/scripts/test.sh}" # the one entry point under test, repository-relative
SHTEST_TAG=test-test
# shellcheck source=scripts/shtest.sh
source "$HERE/scripts/shtest.sh"
shtest_unset_gate_env
shtest_isolate_host

NAME="ttest$$"
shtest_clean_also "/tmp/$NAME"
shtest_probe_trap_guard "/tmp/$NAME"
# shellcheck source=scripts/platform.sh
source "$HERE/scripts/platform.sh"
# The fence half under test refuses a machine that is not the fence, so every case would be red there.
platform_in_fence || { echo 'test-test: runs in the fence only: .claude/scripts/test.sh scripts/test-test.sh' >&2; exit 2; }
# The live fixture's dev.sh and the runs on the base's tree (scripts/check/base.py) each take a mount namespace.
shtest_as_root "${BASH_SOURCE[0]}" "$@"
# shellcheck source=scripts/stub-root.sh
source "$HERE/scripts/stub-root.sh"
for s in go make golangci-lint node python3 jq rumdl; do ln -s .stub "$BIN/$s"; done
# The SUT runs with PATH=$BIN alone: the host's go, make, node, python3 and docker are never reachable;
# docker exists only while a case links it.
for t in bash env sh git realpath dirname basename date mkdir cat grep sed awk tail head rm wc tr sort mktemp cp chmod ls cut uniq tee flock; do
  p="$(command -v "$t")" || continue
  ln -s "$p" "$BIN/$t"
done

mkdir -p "$R/scripts"
cp -R "$HERE/scripts/check" "$R/scripts/check"
mkdir -p "$(dirname "$R/$ENTRY")"
[ -e "$R/$ENTRY" ] || cp "$HERE/$ENTRY" "$R/$ENTRY" || true
SUT=("$R/$ENTRY")
case "$ENTRY" in *.py) SUT=(python3 -B "$R/$ENTRY") ;; esac
cp "$HERE/.claude/scripts/unit-path.sh" "$R/.claude/scripts/unit-path.sh"
cp "$HERE/scripts/platform.sh" "$R/scripts/platform.sh" # the fence half's door: platform_in_fence

# --- fixture repository ---------------------------------------------------------------------------
mkdir -p "$R/pfm/internal/a" "$R/pfm/internal/b" "$R/pfm/e2e" "$R/pfm/journey" "$R/pfm/scripts" "$R/pfm/docs" "$R/docs" \
  "$R/scripts" "$R/infra/fence/tests" "$R/tools" "$R/templates/global/commands"
printf 'package a\n\nfunc TestOne(t *testing.T) {}\nfunc TestTwo(t *testing.T) {}\nfunc FuzzSeed(f *testing.F) {}\nfunc helperTest(t *testing.T) {}\nfunc helperFuzz(f *testing.F) {}\n// func TestCommented(t *testing.T) {}\n' >"$R/pfm/internal/a/a_test.go"
printf 'package a\n\nfunc FuzzOnly(f *testing.F) {}\n' >"$R/pfm/internal/a/fuzz_test.go"
printf 'package a\n\nfunc TestMain(m *testing.M) {}\n' >"$R/pfm/internal/a/helper_test.go"
printf 'package a\n\nfunc TestGone(t *testing.T) {}\n' >"$R/pfm/internal/a/gone_test.go"
printf 'package a\n' >"$R/pfm/internal/a/a.go"
printf 'package b\n' >"$R/pfm/internal/b/b.go"
# Package j holds every tier: an untagged unit file, one negating jail, a jail file, a jail-tagged file
# not named one, a darwin-only jail file; package k holds jail files alone.
mkdir -p "$R/pfm/internal/j" "$R/pfm/internal/k"
printf 'package j\n' >"$R/pfm/internal/j/j.go"
printf 'package j\n\nfunc TestU(t *testing.T) {}\n' >"$R/pfm/internal/j/u_test.go"
printf '//go:build !jail && !e2e && !journey\n\npackage j\n\nfunc TestNotJail(t *testing.T) {}\n' >"$R/pfm/internal/j/n_test.go"
printf '//go:build jail\n\npackage j\n\nfunc TestJ(t *testing.T) {}\n' >"$R/pfm/internal/j/x_jail_test.go"
printf '//go:build jail || e2e || journey\n\npackage j\n\nfunc TestM(t *testing.T) {}\nfunc FuzzM(f *testing.F) {}\n' >"$R/pfm/internal/j/m_test.go"
printf '//go:build jail && darwin\n\npackage j\n\nfunc TestD(t *testing.T) {}\n' >"$R/pfm/internal/j/d_jail_darwin_test.go"
printf 'package k\n' >"$R/pfm/internal/k/k.go"
printf '//go:build jail\n\npackage k\n\nfunc TestK(t *testing.T) {}\n' >"$R/pfm/internal/k/k_jail_test.go"
mkdir -p "$R/pfm/internal/sweep"
printf 'package sweep\n\nimport _ "example.test/pfm/internal/testjail/sourcesweep"\n\nfunc TestSweep(t *testing.T) {}\n' >"$R/pfm/internal/sweep/sweep_test.go"
printf 'package e2e\n\nfunc TestE2E(t *testing.T) {}\n' >"$R/pfm/e2e/x_test.go"
printf 'package journey\n\nimport _ "example.test/pfm/internal/emb"\n\nfunc TestTree(t *testing.T) {}\n' >"$R/pfm/journey/tree_test.go"
# Embedded files: emb embeds data.json and, for its tests alone, golden.txt; imp imports it (both tiers),
# timp by its tests alone, bom behind a byte order mark and an indent, a folder named node_modules (go reads
# it), far only through imp, bare has no test, the journey imports it too. dir embeds a directory, a quoted name, a glob and, with all:, a hidden file.
gofile() { mkdir -p "$(dirname "$R/pfm/$1")"; printf '%s\n' "${@:2}" >"$R/pfm/$1"; } # gofile <pfm path> <line>...
gofile internal/emb/emb.go 'package emb' '' 'import _ "embed"' '' '//go:embed data.json gone.json' 'var data []byte'
gofile internal/emb/emb_test.go 'package emb' '' '//go:embed golden.txt' 'var golden []byte' '' 'func TestEmb(t *testing.T) {}'
gofile internal/imp/imp.go 'package imp' '' '// a word' 'import (' '	"fmt" // a ) in a comment' '	alias "example.test/pfm/internal/emb"' ')'
gofile internal/imp/imp_test.go 'package imp' '' 'func TestImp(t *testing.T) {}'
gofile internal/imp/imp_jail_test.go '//go:build jail' '' 'package imp' '' 'func TestImpJail(t *testing.T) {}'
gofile internal/timp/timp.go 'package timp'
gofile internal/timp/timp_test.go 'package timp_test' '' 'import "testing"' 'import _ "example.test/pfm/internal/emb"' '' 'func TestTimp(t *testing.T) {}'
gofile internal/bom/bom.go $'\xef\xbb\xbf  package bom' '' 'import "example.test/pfm/internal/emb"'
gofile internal/bom/bom_test.go 'package bom' '' 'func TestBom(t *testing.T) {}'
gofile internal/node_modules/nm.go 'package nm' '' 'import "example.test/pfm/internal/emb"'
gofile internal/node_modules/nm_test.go 'package nm' '' 'func TestNm(t *testing.T) {}'
gofile internal/far/far.go 'package far' '' 'import "example.test/pfm/internal/imp"' '' 'const src = `' 'import "example.test/pfm/internal/emb"' '`'
gofile internal/far/far_test.go 'package far' '' 'func TestFar(t *testing.T) {}'
gofile internal/bare/bare.go 'package bare' '' 'import "example.test/pfm/internal/emb"'
gofile internal/dir/dir.go 'package dir' '' 'var (' '	//go:embed assets "two words.txt" more/*.tpl' '	a embed.FS' '	//go:embed all:whole' '	b embed.FS' ')'
gofile internal/dir/dir_test.go 'package dir' '' 'func TestDir(t *testing.T) {}'
for f in emb/data.json emb/gone.json emb/golden.txt emb/loose.json dir/assets/sub/deep.md dir/assets/.hidden \
  "dir/two words.txt" dir/more/a.tpl dir/more/deeper/b.txt dir/whole/.hidden; do
  mkdir -p "$(dirname "$R/pfm/internal/$f")"; echo x >"$R/pfm/internal/$f"
done
printf 'module example.test/pfm\n\ngo 1.22\n' >"$R/pfm/go.mod"
printf "SHARDS = {\n    PREFIX + 'internal/j': 'PFM_FENCE_SHARDS_CMD',\n}\n" >"$R/pfm/scripts/test-shard.sh"
printf '# header\nexample.test/pfm/internal/a\tTestListed\thelper\tre-exec fixture\n' >"$R/pfm/scripts/known-skips.tsv"
# Every fixture script records its own run: "ran <path> <args>".
# shellcheck disable=SC2016 # the fixture body is literal: $0, $* and $REC expand when it runs
REC_BODY='#!/usr/bin/env bash\nprintf "ran %%s%%s\\n" "${0#./}" "${*:+ $*}" >>"$REC"\n'
for f in pfm/scripts/s_test.sh pfm/scripts/s.sh scripts/test-w.sh scripts/w.sh scripts/test-dev-report.sh \
  infra/fence/f.sh infra/fence/tests/f_test.sh; do
  # shellcheck disable=SC2059 # the format is the fixture body
  printf "$REC_BODY" >"$R/$f"
done
# A sourced harness brings every tracked test naming it; the iso doors' suite comes with dev.sh. The wait
# door also brings each test naming a loader sourcing it: scripts/shtest.sh by its path, a lab's
# testlib.sh relative to the test's own directory.
printf '# sources scripts/shtest.sh\n' >>"$R/infra/fence/tests/f_test.sh"
printf '# sources scripts/shtest.sh\n' >>"$R/scripts/test-w.sh"
# shellcheck disable=SC2016 # literal: the loader lines are fixture text
printf '# the harness\n. "${BASH_SOURCE[0]%%/*}/shtest-wait.sh"\n' >"$R/scripts/shtest.sh"
echo '# the wait door' >"$R/scripts/shtest-wait.sh"
mkdir -p "$R/infra/lab/tests/lib"
# shellcheck disable=SC2016 # literal: the loader lines are fixture text
printf 'source "$LAB_DIR/../../scripts/shtest-wait.sh"\n' >"$R/infra/lab/tests/testlib.sh"
# shellcheck disable=SC2059 # the format is the fixture body
printf "$REC_BODY" >"$R/infra/lab/tests/lib/l_test.sh"
# shellcheck disable=SC2016 # literal: the source line is fixture text
printf 'source "$(dirname "$0")/../testlib.sh"\n' >>"$R/infra/lab/tests/lib/l_test.sh"
# shellcheck disable=SC2059 # the format is the fixture body
printf "$REC_BODY" >"$R/infra/fence/tests/iso-housekeeping_test.sh"
echo 'print(1)' >"$R/scripts/z.py"
echo 'print(1)' >"$R/scripts/test-z.py"
echo 'print(1)' >"$R/tools/y.py"
echo 'import unittest' >"$R/tools/y_test.py"
echo 'export {}' >"$R/templates/global/commands/x.mjs"
echo 'export {}' >"$R/templates/global/commands/x.test.mjs"
echo x >"$R/pfm/docs/x.md"
echo x >"$R/docs/x.md"
echo x >"$R/docs/only.md"
echo x >"$R/docs/gone.md"
echo x >"$R/docs/plain.txt"
mkdir -p "$R/pfm/internal/py" "$R/pfm/internal/js" "$R/pfm/python"
echo 'print(1)' >"$R/pfm/python/pfm.py"
mkdir -p "$R/pfm/internal/pkg/pfm"
echo >"$R/pfm/internal/pkg/pfm/__init__.py"
echo 'import unittest' >"$R/pfm/internal/pkg/z_test.py"
echo 'import unittest' >"$R/pfm/python/pfm_test.py"
echo 'print(1)' >"$R/pfm/internal/py/browser.py"
echo 'from unittest import TestCase' >"$R/pfm/internal/py/browser_test.py"
echo 'print("ok test_a")' >"$R/pfm/internal/py/plain_test.py"
echo 'import os, unittest' >"$R/pfm/internal/py/multi_test.py"
echo 'print(1)' >"$R/pfm/internal/py/lone.py"
echo 'export {}' >"$R/pfm/internal/js/x.mjs"
echo 'export {}' >"$R/pfm/internal/js/x.test.mjs"
# The checks' own scripts: each records its argv and exits as a rule for its name says.
stubscript() { # stubscript <path> <name>
  printf '#!/usr/bin/env bash\nsource "$STUBLIB"\nstub_record %s "$@"\nstub_rule %s "$@"\nexit "$RULE_RC"\n' "$2" "$2" >"$R/$1"
}
stubscript scripts/leak-check.sh leak-check.sh
stubscript scripts/clone-check.sh clone-check.sh
stubscript scripts/shtest-clock-check.sh shtest-clock-check.sh
stubscript scripts/description-check.sh description-check.sh
echo 'export {}' >"$R/scripts/check-codex-markers.mjs"
# The catalogue's scratch-path sweep lists the tracked files through repo_git (pfm/scripts/repo-git.sh).
cp "$HERE/pfm/scripts/repo-git.sh" "$R/pfm/scripts/"
# shellcheck disable=SC2016 # literal: the functions expand when test.sh sources this file
printf '%s\n' 'source "$STUBLIB"' \
  'checks_templates_placeholders() { stub_record placeholders; stub_rule placeholders; [ "$RULE_RC" = 0 ] || fail_step "placeholders (exit $RULE_RC)"; }' \
  'checks_templates_scratch_paths() { stub_record scratch-paths; declare -F repo_git >/dev/null || { fail_step "scratch-paths: repo_git is not defined"; return; }; stub_rule scratch-paths; [ "$RULE_RC" = 0 ] || fail_step "scratch-paths (exit $RULE_RC)"; }' \
  'checks_templates_output_styles() { stub_record output-styles; stub_rule output-styles; [ "$RULE_RC" = 0 ] || fail_step "output-styles (exit $RULE_RC)"; }' \
  >"$R/infra/fence/checks.sh"
# The fence half loads the real fence config (fence_config_values): its defaults and validation.
cp "$HERE/infra/fence/shared.sh" "$HERE/infra/fence/mkdir-lock.sh" "$R/infra/fence/"
echo '# no step is blind to anything' >"$R/infra/fence/gate-blind.tsv"
git -C "$R" init -q -b develop
git -C "$R" add -A
git -C "$R" -c user.name=t -c user.email=t@t commit -qm base
rm "$R/pfm/internal/a/gone_test.go" "$R/docs/gone.md"
# The entry point runs python3 -B, which would compile scripts/check anew in each of the many runs below: both
# fixtures hold it compiled, hidden from git so no tree the check reads changes.
precompile() { echo '__pycache__/' >>"$1/.git/info/exclude"; python3 -m compileall -q "$1/scripts/check" || exit 2; }
precompile "$R"
R="$(cd "$R" && pwd -P)"

# --- harness ----------------------------------------------------------------------------------------
rule() { printf '%s\001%s\001%s\001%s\n' "$1" "$2" "$3" "${4-}" >>"$RULES"; } # rule <tool> <argv substring> <rc> [output]
reset() { : >"$RULES"; }
docker_on() { ln -sf .stub "$BIN/docker"; }
docker_off() { rm -f "$BIN/docker"; }
run() { # run <cwd> <arg>...: ANSWER holds stdout+stderr, RC the exit code, OUT the answer and the log's lines.
  # The stubs' rules are no input a kept verdict can see, so every run starts without one.
  local cwd="$1" log; shift
  : >"$REC"; : >"$REC.env"
  rm -rf "/tmp/$NAME/test"
  OUT="$(cd "$cwd" && env -u PFM_DEV_FENCE -u PFM_FENCE_NET -u PFM_FENCE_WATCH_PIDS PFM_CHECK_LOAD=0 PATH="$BIN" REC="$REC" \
    RULES="$RULES" STUBLIB="$STUBLIB" "${SUT[@]}" "$@" 2>&1)" && RC=0 || RC=$?
  ANSWER="$OUT"
  log="$(sed -n 's/^log: //p' <<<"$ANSWER")"
  [ ! -f "$log" ] || OUT+=$'\n'"$(cat "$log")"
}
expect() { # expect <name> <rc> <line that must be in OUT>
  if [ "$RC" = "$2" ] && grep -qxF -- "$3" <<<"$OUT"; then ok "$1"; else bad "$1" "rc=$RC want $2, want line: $3" "$OUT"; fi
}
rc_is() { if [ "$RC" = "$2" ]; then ok "$1"; else bad "$1" "rc=$RC want $2" "$OUT"; fi; }
out_has() { if grep -qxF -- "$2" <<<"$OUT"; then ok "$1"; else bad "$1" "no output line: $2" "$OUT"; fi; }
out_lacks() { if grep -qxF -- "$2" <<<"$OUT"; then bad "$1" "unexpected output line: $2" "$OUT"; else ok "$1"; fi; }
rec_line() { # rec_line <tool> <arg>...: the 1-based line of $REC holding exactly that call, or empty
  local want="$1" word
  for word in "${@:2}"; do printf -v word ' %q' "$word"; want+="$word"; done
  grep -nxF -- "$want" "$REC" | head -1 | cut -d: -f1 || true
}
rec_has() { # rec_has <name> <tool> <arg>...
  local name="$1"; shift
  if [ -n "$(rec_line "$@")" ]; then ok "$name"; else bad "$name" "call not recorded: $*" "$(cat "$REC")"; fi
}
rec_lacks() { # rec_lacks <name> <line prefix>
  if grep -q -- "^$2" "$REC"; then bad "$1" "recorded: $2" "$(cat "$REC")"; else ok "$1"; fi
}
env_has() { if grep -qxF -- "$2" "$REC.env"; then ok "$1"; else bad "$1" "no env line: $2" "$(cat "$REC.env")"; fi; }
ran_has() { if grep -qxF -- "ran $2" "$REC"; then ok "$1"; else bad "$1" "no run of: $2" "$(cat "$REC")"; fi; }
dev_calls() { grep -c '^dev.sh ' "$REC" || true; }
no_dev() { if [ "$(dev_calls)" = 0 ]; then ok "$1"; else bad "$1" "dev.sh was called" "$(cat "$REC")"; fi; }
checks() { sed -n 's/^CHECK \([A-Z]*\) \([a-z-]*\).*/\2/p' <<<"$OUT" | sort -u | tr '\n' ' '; }

U='usage: test.sh [--hold N] [--here] [--prove-red] [<path>[::<selector>]...] | test.sh [--hold N] [--here] --full'
GO_A=(go -C pfm test -v -count=1 -timeout 30m -exec "$R/scripts/check/testlog.sh" ./internal/a/ -run '^(TestOne|TestTwo|FuzzSeed)$')
GO_A_PKG=(go -C pfm test -v -count=1 -timeout 30m -exec "$R/scripts/check/testlog.sh" ./internal/a/)
GO_E=(go -C pfm test -v -count=1 -timeout 30m -tags e2e ./e2e/ -run '^(TestE2E)$')
A=pfm/internal/a/a_test.go
docker_off

# --- the usage rule -------------------------------------------------------------------------------
for a in '' -x --all "--hold 0" ALL 'pfm/internal/*_test.go' 'pfm/internal/a/[ab]_test.go' 'pfm/internal/a/?_test.go' "$A::"; do
  # shellcheck disable=SC2086 # --hold and its value are two words
  case "$a" in --hold*) run "$R" $a ;; *) run "$R" "$a" ;; esac
  if [ "$a" = ALL ]; then expect "ALL is no argument any more: a missing file, exit 2" 2 "test.sh: ALL is no such file in the repository"
  else expect "argument '$a' prints the usage line, exit 2" 2 "$U"; fi
  no_dev "argument '$a' never reaches dev.sh"
done
run "$R" --full x
expect "--full beside another argument prints the usage line, exit 2" 2 "$U"
run "$R" --full --prove-red
expect "--full beside --prove-red too" 2 "$U"
run "$R" pfm/e2e/x_test.go "$A::"
expect "an empty selector beside a valid file prints the usage line, exit 2" 2 "$U"
no_dev "an empty selector beside a valid file never reaches dev.sh"

# --- path spellings, all through the resolver -----------------------------------------------------
reset
run "$R" "$A"
rc_is "a repository-relative path runs green" 0
rec_has "a repository-relative path runs its file's Test and Fuzz funcs" "${GO_A[@]}"
run "$R" internal/a/a_test.go
rec_has "a pfm-relative path runs its package" "${GO_A[@]}"
run "$R/pfm/internal" a/a_test.go
rec_has "a cwd-relative path runs its package" "${GO_A[@]}"
run "$T" "$R/$A"
rec_has "an absolute path runs its package" "${GO_A[@]}"
run "$R/pfm" docs/x.md
if [ "$RC" = 2 ] && grep -q '^test.sh: docs/x.md resolves to two files: ' <<<"$OUT"; then ok "a spelling that resolves to two files exits 2 naming them"
else bad "a spelling that resolves to two files exits 2 naming them" "$OUT"; fi
: >"$T/outside.txt"
run "$R" "$T/outside.txt"
expect "a path outside the repository exits 2 naming it" 2 "test.sh: $T/outside.txt is outside the repository"
run "$R" pfm/internal/a/nope_test.go
expect "a path that is no file exits 2 naming it" 2 "test.sh: pfm/internal/a/nope_test.go is no such file in the repository"
no_dev "a path that is no file never reaches dev.sh"

# --- deletions: dropped, the unit's checks still run ------------------------------------------------
run "$R" pfm/internal/a/gone_test.go "$A"
rc_is "a file deleted at HEAD drops silently beside a live one" 0
rec_has "the live file still runs after a drop" "${GO_A[@]}"
run "$R" pfm/internal/a/gone_test.go
rc_is "a deletion-only pfm selection is green when its checks are" 0
out_has "a deletion-only pfm selection runs the sweep alone" "TESTS PASS 1"
rec_has "a deletion-only pfm selection vets the whole module" go -C pfm vet ./...
rec_has "a deletion-only pfm selection vets the whole module under the jail tag" go -C pfm vet -tags jail ./...
rec_lacks "a deletion-only selection skips fmt" golangci-lint
rec_lacks "a deletion-only selection skips leak (no file left to scan)" leak-check.sh
run "$R" docs/gone.md
out_has "a deletion-only templates selection runs the templates checks" "CHECK PASS clone"
rec_lacks "a deletion-only templates selection runs no pfm check" "go -C pfm vet"

# --- derivation: each path's affected tests ----------------------------------------------------------
run "$R" pfm/e2e/x_test.go
rec_has "an e2e file runs with the e2e tag in its own package" "${GO_E[@]}"
run "$R" pfm/journey/tree_test.go
if [ "$(grep -cxF 'go -C pfm vet -tags journey ./journey/...' "$REC")" = 2 ]; then ok "a journey file is vetted under its tag twice (Linux, then macOS)"
else bad "a journey file is vetted under its tag twice (Linux, then macOS)" "$(cat "$REC")"; fi
rec_lacks "a journey file is never run as a go test" "go -C pfm test .*journey"
run "$R" pfm/journey/tree_test.go::TestTree
expect "the journey suite takes no selector, exit 2" 2 "$U"
out_has "the journey selector refusal names the file" "test.sh: pfm/journey/tree_test.go::TestTree: the journey suite takes no selector (it is only vetted)"
# shellcheck disable=SC2016 # the $( ) is the point: a selector no shell may evaluate
run "$R" "$A"'::TestOne/sub case$(touch PWNED)|x$'
# shellcheck disable=SC2016 # literal, as above
rec_has "a selector passes byte for byte into -run, never through a shell" go -C pfm test -v -count=1 -timeout 30m -exec "$R/scripts/check/testlog.sh" ./internal/a/ -run 'TestOne/sub case$(touch PWNED)|x$'
if [ -e "$R/PWNED" ] || [ -e "$R/pfm/PWNED" ]; then bad "a selector is never evaluated by a shell" "PWNED exists"; else ok "a selector is never evaluated by a shell"; fi
run "$R" "$A::Test[AB]"
rec_has "a glob character in the selector is not a pattern" "${GO_A_PKG[@]}" -run 'Test[AB]'
run "$R" pfm/internal/a/fuzz_test.go
rec_has "a file with only Fuzz funcs runs its Fuzz func" go -C pfm test -v -count=1 -timeout 30m -exec "$R/scripts/check/testlog.sh" ./internal/a/ -run '^(FuzzOnly)$'
# The affected go test flags are the fence config's: -count and -timeout always, -p and -parallel only when set.
export PFM_FENCE_TEST_COUNT=3 PFM_FENCE_AFFECTED_TIMEOUT=7m PFM_FENCE_AFFECTED_P=2 PFM_FENCE_AFFECTED_PARALLEL=8
run "$R" "$A"
unset PFM_FENCE_TEST_COUNT PFM_FENCE_AFFECTED_TIMEOUT PFM_FENCE_AFFECTED_P PFM_FENCE_AFFECTED_PARALLEL
rec_has "the fence config's count, timeout, -p and -parallel reach an affected go test" \
  go -C pfm test -v -count=3 -timeout 7m -p 2 -parallel 8 -exec "$R/scripts/check/testlog.sh" ./internal/a/ -run '^(TestOne|TestTwo|FuzzSeed)$'
export PFM_FENCE_AFFECTED_TIMEOUT=10
run "$R" "$A"
unset PFM_FENCE_AFFECTED_TIMEOUT
expect "a malformed fence config value is a named config failure, exit 1" 1 \
  "  fence_config_values in infra/fence/shared.sh refused the fence config or could not load: iso: PFM_FENCE_AFFECTED_TIMEOUT must be duration (got '10'); nothing ran"
rec_lacks "a malformed fence config runs no go test" 'go -C pfm test -v'
# The Go tests' profile root outlives the fence call: a run directory under the fence's timing base
# (PFM_TEST_TIMING_DIR, bound from PFM_TEST_TIMING_HOST), exported as PFM_TEST_ARTIFACT_DIR, its host
# path on one PROFILE line, the newest 20 kept.
mkdir -p "$T/timing/test-sh"
for i in $(seq -w 1 25); do mkdir "$T/timing/test-sh/20000101T0000${i}Z-1"; done
export PFM_TEST_TIMING_DIR="$T/timing" PFM_TEST_TIMING_HOST=/host/timing
run "$R" pfm/internal/a/a.go "$A"
unset PFM_TEST_TIMING_DIR PFM_TEST_TIMING_HOST
prof="$(sed -n 's/^ARTIFACT=//p' < <(grep ' test -v ' "$REC.env" | grep -o 'ARTIFACT=[^ ]*') | sort -u)"
case "$prof" in
  "$T/timing/test-sh/"[0-9]*T[0-9]*Z-[0-9]*) ok "every Go test of the run profiles into one run directory under the timing base" ;;
  *) bad "every Go test of the run profiles into one run directory under the timing base" "ARTIFACT: $prof" "$(cat "$REC.env")" ;;
esac
if [ -n "$prof" ] && [ -d "$prof" ]; then ok "the profile run directory exists before the first Go test"; else bad "the profile run directory exists before the first Go test" "$prof"; fi
if [ "$(grep -c '^PROFILE ' <<<"$OUT")" = 1 ]; then ok "two Go tests print one PROFILE line"; else bad "two Go tests print one PROFILE line" "$OUT"; fi
out_has "the PROFILE line names the run directory's host path" "PROFILE /host/timing/test-sh/${prof##*/}"
if [ "$(find "$T/timing/test-sh" -mindepth 1 -maxdepth 1 | wc -l | tr -d ' ')" = 20 ] \
  && [ ! -e "$T/timing/test-sh/20000101T000006Z-1" ] && [ -e "$T/timing/test-sh/20000101T000007Z-1" ] && [ -d "$prof" ]; then
  ok "the newest 20 profile runs are kept, this one among them"
else bad "the newest 20 profile runs are kept, this one among them" "$(ls "$T/timing/test-sh")"; fi
run "$R" "$A"
out_has "with no timing base the Go tests' profile stays in the call, named" \
  "PROFILE NOT KEPT (PFM_TEST_TIMING_DIR unset: a red Go test's bundle stays in this call's /tmp)"
if grep -q 'ARTIFACT= ' "$REC.env"; then ok "with no timing base no profile root is exported"; else bad "with no timing base no profile root is exported" "$(cat "$REC.env")"; fi
export PFM_TEST_TIMING_DIR="$T/timing"
run "$R" docs/x.md
unset PFM_TEST_TIMING_DIR
if grep -q '^PROFILE' <<<"$OUT"; then bad "a run with no Go test prints no PROFILE line" "$OUT"; else ok "a run with no Go test prints no PROFILE line"; fi
run "$R" pfm/internal/a/helper_test.go
rec_has "a test file with no Test func (TestMain is none) runs its whole package" "${GO_A_PKG[@]}"
out_has "the whole-package run is labelled by its package" "TEST PASS pfm/internal/a/"
run "$R" pfm/internal/a/a.go
rec_has "a non-test Go file runs its whole package" "${GO_A_PKG[@]}"
run "$R" pfm/internal/a/a.go "$A"
if [ "$(grep -c '^go -C pfm test -v.* \./internal/a/' "$REC")" = 1 ]; then ok "a package and a file of it are one run"; else bad "a package and a file of it are one run" "$(cat "$REC")"; fi
run "$R" pfm/internal/a/a.go pfm/internal/a/a.go
if [ "$(grep -c '^go -C pfm test -v.* \./internal/a/' "$REC")" = 1 ]; then ok "a repeated invocation runs once"; else bad "a repeated invocation runs once" "$(cat "$REC")"; fi
# The tier: a jail file runs under the jail tag, any other untagged (the unit tier inside the unit net).
GO_J=(go -C pfm test -v -count=1 -timeout 30m -exec "$R/scripts/check/testlog.sh" ./internal/j/)
GO_JJ=(go -C pfm test -v -count=1 -timeout 30m -tags jail ./internal/j/)
run "$R" pfm/internal/j/u_test.go pfm/internal/j/n_test.go
rec_has "an untagged unit file and one negating jail run untagged, in one run" "${GO_J[@]}" -run '^(TestU|TestNotJail)$'
run "$R" pfm/internal/j/x_jail_test.go pfm/internal/j/m_test.go
rec_has "a jail file and one whose build line names jail, whatever its name, run under the jail tag" "${GO_JJ[@]}" -run '^(TestJ|TestM|FuzzM)$'
run "$R" pfm/internal/j/x_jail_test.go::TestJ/sub pfm/internal/j/u_test.go::TestU
rec_has "a jail file's selector runs under the jail tag" "${GO_JJ[@]}" -run 'TestJ/sub'
rec_has "a unit file's selector runs untagged" "${GO_J[@]}" -run 'TestU'
run "$R" pfm/internal/j/j.go
rec_has "a whole package runs its unit tier untagged" "${GO_J[@]}"
rec_has "a whole package then runs its jail files' funcs under the jail tag, darwin-only ones left out" "${GO_JJ[@]}" -run '^(TestM|FuzzM|TestJ)$'
out_has "the whole package's unit run is labelled by its package" "TEST PASS pfm/internal/j/"
out_has "the whole package's jail run is labelled by its package and tier" "TEST PASS pfm/internal/j/ (jail)"
# A package test-shard.sh's table names is split by the seconds its tests took last time.
echo '{"pfm/internal/j TestJ": 30, "pfm/internal/j TestM": 9, "pfm/internal/j FuzzM": 5}' >"$T/check-seconds.json"
export PFM_TEST_TIMING_DIR="$T"
run "$R" pfm/internal/j/j.go
unset PFM_TEST_TIMING_DIR
rec_has "a package whose tests stand alone runs its slowest test in a process of its own" "${GO_JJ[@]}" -run '^(TestJ)$'
rec_has "and the rest beside it, none left out" "${GO_JJ[@]}" -run '^(TestM|FuzzM)$'
run "$R" pfm/internal/k/k.go
rec_has "a package of jail files alone runs them under the jail tag" go -C pfm test -v -count=1 -timeout 30m -tags jail ./internal/k/ -run '^(TestK)$'
rec_lacks "a package of jail files alone has no untagged run" 'go -C pfm test -v -count=1 -timeout 30m \./internal/k/'

# An embedded file, which vet says nothing about: its package's tests, and for a production embed those of
# each direct importer.
unit_of() { rec_line go -C pfm test -v -count=1 -timeout 30m -exec "$R/scripts/check/testlog.sh" "./internal/$1/"; }
ran_pkgs() { sed -n 's/^go -C pfm test -v .* \.\/internal\/\([a-z_]*\)\/.*/\1/p' "$REC" | grep -vx sweep | sort | paste -sd' ' -; }
pkgs() { # pkgs <name> <path> <packages whose tests run>
  run "$R" "$2"
  if [ "$RC $(ran_pkgs)" = "0 $3" ]; then ok "$1"; else bad "$1" "rc=$RC packages run: $(ran_pkgs), want: $3" "$OUT"; fi
}
pkgs "an embedded file runs its package and each direct importer, by build or by tests alone, no importer's importer and none without a test" \
  pfm/internal/emb/data.json 'bom emb imp imp node_modules timp'
if [ -n "$(unit_of emb)" ] && [ -n "$(unit_of imp)" ] && [ -n "$(unit_of timp)" ]; then ok "each of them runs whole"; else bad "each of them runs whole" "$(cat "$REC")"; fi
rec_has "and in every tier of the package" go -C pfm test -v -count=1 -timeout 30m -tags jail ./internal/imp/ -run '^(TestImpJail)$'
if [ "$(grep -cxF 'go -C pfm vet -tags journey ./journey/...' "$REC")" = 2 ]; then ok "a journey importer of an embed is vetted, never run"; else bad "a journey importer of an embed is vetted, never run" "$(cat "$REC")"; fi
out_lacks "a covered embedded file is not called uncovered" "not covered: no test covers pfm/internal/emb/data.json"
pkgs "a file only the tests embed runs that package alone" pfm/internal/emb/golden.txt 'emb'
pkgs "a file in an embedded directory's folder without Go, an .md too" pfm/internal/dir/assets/sub/deep.md 'dir'
pkgs "a quoted pattern with a space" "pfm/internal/dir/two words.txt" 'dir'
pkgs "a glob pattern's file" pfm/internal/dir/more/a.tpl 'dir'
pkgs "all: takes a hidden file" pfm/internal/dir/whole/.hidden 'dir'
pkgs "a glob does not reach a deeper folder" pfm/internal/dir/more/deeper/b.txt ''
pkgs "an embedded directory leaves its hidden files out" pfm/internal/dir/assets/.hidden ''
pkgs "a file beside an embed that no pattern names runs nothing" pfm/internal/emb/loose.json ''
out_has "and is named uncovered" "not covered: no test covers pfm/internal/emb/loose.json"
pkgs "a changed .go file of the embedding package runs no importer's tests" pfm/internal/emb/emb.go 'emb'
rm "$R/pfm/internal/emb/gone.json"
pkgs "a deleted embedded file is still its package's, and its importers'" pfm/internal/emb/gone.json 'bom emb imp imp node_modules timp'
echo x >"$R/pfm/internal/emb/gone.json"
ln -s nowhere.go "$R/pfm/internal/emb/broken.go"
run "$R" pfm/internal/emb/data.json
if [ "$RC" = 2 ] && grep -q '^COULD NOT TELL .*what pfm embeds.*broken\.go' <<<"$OUT"; then ok "a source that cannot be read is said, never 'nothing embeds it'"
else bad "a source that cannot be read is said, never 'nothing embeds it'" "rc=$RC" "$OUT"; fi
rm "$R/pfm/internal/emb/broken.go"
run "$R" "pfm/internal/a/a.go::TestOne"
expect "a non-test Go file takes no selector, exit 2" 2 "$U"
out_has "the selector refusal names the file" "test.sh: pfm/internal/a/a.go: a non-test Go file (its whole package runs) takes no selector"
run "$R" pfm/scripts/s_test.sh
ran_has "a pfm shell test runs through bash by its path" pfm/scripts/s_test.sh
run "$R" pfm/scripts/s.sh
ran_has "a pfm script brings its _test.sh sibling" pfm/scripts/s_test.sh
run "$R" pfm/scripts/s_test.sh::x
expect "a shell test takes no selector, exit 2" 2 "$U"
no_dev "a shell test with a selector never reaches dev.sh"
run "$R" scripts/w.sh
ran_has "scripts/x.sh brings scripts/test-x.sh" scripts/test-w.sh
run "$R" infra/fence/f.sh
ran_has "infra/fence/x.sh brings infra/fence/tests/x_test.sh" infra/fence/tests/f_test.sh
run "$R" .claude/scripts/dev.sh
ran_has "dev.sh brings scripts/test-dev-report.sh run against the tree's dev.sh" "scripts/test-dev-report.sh .claude/scripts/dev.sh"
ran_has "dev.sh brings the suite of its iso doors" infra/fence/tests/iso-housekeeping_test.sh
mkdir -p "$R/templates/global/scripts" "$R/templates/project/scripts"
for f in scripts/test-worktree.sh scripts/test-worktree-local.sh; do
  # shellcheck disable=SC2059 # the format is the fixture body
  printf "$REC_BODY" >"$R/$f"
done
for f in '.claude/scripts/worktree.conf scripts/test-worktree-local.sh' 'templates/project/scripts/worktree.conf scripts/test-worktree.sh' \
  'templates/global/scripts/worktree.sh scripts/test-worktree-local.sh scripts/test-worktree.sh'; do
  : >"$R/${f%% *}"; run "$R" "${f%% *}"
  got="$(sed -n 's/^ran //p' "$REC" | sort | paste -sd' ' -)"
  if [ "$got" = "${f#* }" ]; then ok "${f%% *} brings ${f#* }"; else bad "${f%% *} brings ${f#* }" "got: $got" "$ANSWER"; fi
  rm "$R/${f%% *}"
done
rm "$R/scripts/test-worktree.sh" "$R/scripts/test-worktree-local.sh"
run "$R" scripts/shtest.sh
ran_has "scripts/shtest.sh brings a fence test that names it" infra/fence/tests/f_test.sh
ran_has "scripts/shtest.sh brings a scripts test that names it" scripts/test-w.sh
if grep -qE '^ran (pfm/scripts/s_test.sh|infra/lab/tests/lib/l_test.sh)' "$REC"; then bad "scripts/shtest.sh brings no test that does not name it" "$(cat "$REC")"
else ok "scripts/shtest.sh brings no test that does not name it"; fi
run "$R" scripts/shtest-wait.sh
ran_has "the wait door brings a test naming its loader scripts/shtest.sh" infra/fence/tests/f_test.sh
ran_has "the wait door brings a test naming a loader relative to its own directory" infra/lab/tests/lib/l_test.sh
if grep -q '^ran pfm/scripts/s_test.sh' "$REC"; then bad "the wait door brings no test naming neither it nor a loader" "$(cat "$REC")"
else ok "the wait door brings no test naming neither it nor a loader"; fi
reset; rule node '--test' 0 'ok 1 - a case\n# pass 1'; rule python3 'unittest' 0 'Ran 2 tests\n\nOK'; rule python3 'test-z.py' 0 'Ran 1 test\n\nOK'
run "$R" templates/global/commands/x.mjs
rec_has "a .mjs file brings its .test.mjs sibling under node --test" node --test --test-reporter=tap templates/global/commands/x.test.mjs
run "$R" templates/global/commands/x.test.mjs::'a case'
rec_has "a .test.mjs selector is --test-name-pattern" node --test --test-reporter=tap '--test-name-pattern=a case' templates/global/commands/x.test.mjs
run "$R" tools/y.py
rec_has "a .py file brings its _test.py sibling under unittest" python3 -m unittest tools/y_test.py
run "$R" tools/y_test.py::case
rec_has "a _test.py selector is -k" python3 -m unittest tools/y_test.py -k case
run "$R" scripts/z.py
rec_has "scripts/x.py brings scripts/test-x.py" python3 scripts/test-z.py
rc_is "a green derived python run is green" 0
run "$R" pfm/internal/py/browser_test.py
rec_has "a pfm _test.py runs under unittest" python3 -m unittest pfm/internal/py/browser_test.py
env_has "a _test.py runs with its own directory on PYTHONPATH" "python3 PYTHONPATH=pfm/internal/py -m unittest pfm/internal/py/browser_test.py"
run "$R" pfm/python/pfm.py
env_has "a directory whose module would hide the test's own package stays off PYTHONPATH" "python3 PYTHONPATH= -m unittest pfm/python/pfm_test.py"
run "$R" pfm/internal/pkg/z_test.py
env_has "a directory whose package would hide the test's own package stays off PYTHONPATH" "python3 PYTHONPATH= -m unittest pfm/internal/pkg/z_test.py"
run "$R" pfm/internal/py/browser_test.py
out_has "a pfm _test.py is its own TEST line" "TEST PASS pfm/internal/py/browser_test.py"
run "$R" pfm/internal/py/browser_test.py::case
rec_has "a pfm _test.py selector is -k" python3 -m unittest pfm/internal/py/browser_test.py -k case
run "$R" pfm/internal/py/multi_test.py
rec_has "a _test.py importing unittest in a comma list runs under unittest" python3 -m unittest pfm/internal/py/multi_test.py
run "$R" pfm/internal/py/browser.py
rec_has "a pfm .py file brings its _test.py sibling under unittest" python3 -m unittest pfm/internal/py/browser_test.py
run "$R" pfm/internal/js/x.test.mjs
rec_has "a pfm .test.mjs runs under node --test" node --test --test-reporter=tap pfm/internal/js/x.test.mjs
run "$R" pfm/internal/js/x.test.mjs::'a case'
rec_has "a pfm .test.mjs selector is --test-name-pattern" node --test --test-reporter=tap '--test-name-pattern=a case' pfm/internal/js/x.test.mjs
run "$R" pfm/internal/js/x.mjs
rec_has "a pfm .mjs file brings its .test.mjs sibling under node --test" node --test --test-reporter=tap pfm/internal/js/x.test.mjs
reset; rule python3 'plain_test.py' 0 'ok test_a\nok test_b'
run "$R" pfm/internal/py/plain_test.py
rec_has "a script-style _test.py (no unittest import) runs whole under python3" python3 pfm/internal/py/plain_test.py
out_has "a green script-style _test.py is TEST PASS" "TEST PASS pfm/internal/py/plain_test.py"
reset; rule python3 'plain_test.py' 0 'nothing'
run "$R" pfm/internal/py/plain_test.py
expect "a script-style _test.py with no ok line is NO-TEST-RAN" 1 "TEST NO-TEST-RAN pfm/internal/py/plain_test.py"
reset; rule python3 'plain_test.py' 1 'ok test_a\nFAIL test_b: boom'
run "$R" pfm/internal/py/plain_test.py
expect "a red script-style _test.py is TEST FAIL with its code" 1 "TEST FAIL pfm/internal/py/plain_test.py (exit 1)"
run "$R" pfm/internal/py/plain_test.py::test_a
expect "a script-style _test.py takes no selector, exit 2" 2 "$U"
out_has "the script-style selector refusal names the file" "test.sh: pfm/internal/py/plain_test.py: a script-style Python test (no unittest import; it runs whole) takes no selector"
reset
run "$R" pfm/internal/py/lone.py
rc_is "a pfm file no test covers runs its checks only, green" 0
out_has "a pfm file no test covers is named on its UNCOVERED line" "not covered: no test covers pfm/internal/py/lone.py"
run "$R" pfm/internal/py/lone.py::x
expect "a selector on a pfm file that is no test file is the usage line, exit 2" 2 "$U"
reset
run "$R" docs/plain.txt
rc_is "a file no test covers runs its checks only, green" 0
out_has "a file no test covers prints TESTS NONE" "TESTS NONE (no test file covers the named paths)"
out_has "a file no test covers is named on its UNCOVERED line" "not covered: no test covers docs/plain.txt"
run "$R" docs/plain.txt::x
expect "a selector on a file that is no test file is the usage line, exit 2" 2 "$U"

# --- one fence call ------------------------------------------------------------------------
run "$R" "$A" pfm/e2e/x_test.go pfm/scripts/s_test.sh docs/only.md
if [ "$(dev_calls)" = 1 ]; then ok "every named path runs in one dev.sh call"; else bad "every named path runs in one dev.sh call" "$(cat "$REC")"; fi
if grep -q '^dev.sh iso run ' "$REC"; then ok "the one call is dev.sh iso run"; else bad "the one call is dev.sh iso run" "$(cat "$REC")"; fi
if grep -qE '^dev\.sh PFM_FENCE_NET=private WATCH=[0-9]+$' "$REC.env"; then ok "the fence call runs PFM_FENCE_NET=private, watching the supervisor's pid"
else bad "the fence call runs PFM_FENCE_NET=private, watching the supervisor's pid" "$(cat "$REC.env")"; fi
out_has "a mixed selection runs the pfm checks" "CHECK PASS lint-new"
out_has "a mixed selection runs the templates checks" "CHECK PASS codex-markers"
out_has "a mixed green run counts every test" "TESTS PASS 4"
out_has "a file no test covers beside covered ones is still named" "not covered: no test covers docs/only.md"
run "$R" pfm/internal/a/a.go pfm/internal/a/a.go docs/plain.txt docs/plain.txt
if grep -qxF 'not covered: no test covers docs/plain.txt' <<<"$ANSWER"; then ok "a repeated covered file is never UNCOVERED, a repeated uncovered one named once"
else bad "a repeated covered file is never UNCOVERED, a repeated uncovered one named once" "$OUT"; fi

# --- the TEST verdicts ------------------------------------------------------------------------------
reset; rule go './internal/a/' 3; rule go './e2e/' 0 '--- PASS: TestE2E (0.00s)'
run "$R" "$A" pfm/e2e/x_test.go
rc_is "a red runner exits 1" 1
out_has "a red runner is TEST FAIL with its exit code" "TEST FAIL $A (exit 3)"
out_has "a red runner does not stop the next" "TEST PASS pfm/e2e/x_test.go"
out_has "TESTS counts the failures" "TESTS FAIL 1 of 3"
out_has "a red test still runs every check" "CHECK PASS arch"
out_has "a red run prints VERDICT FAIL" "VERDICT FAIL"
reset; rule go 'test -v' 0
run "$R" "$A"
expect "a go run that exits 0 with no PASS line is NO-TEST-RAN" 1 "TEST NO-TEST-RAN $A"
reset; rule go 'test -v' 0 'ok  \tpfm/internal/a\t0.01s [no tests to run]'
run "$R" "$A::NoSuchTest"
expect "a selector that matches nothing is NO-TEST-RAN, naming the selector" 1 "TEST NO-TEST-RAN $A::NoSuchTest"
reset; rule go 'test -v' 0 '?   \tpfm/internal/a\t[no test files]'
run "$R" "$A"
expect "[no test files] is NO-TEST-RAN" 1 "TEST NO-TEST-RAN $A"
reset; rule go 'test -v' 0 '--- PASS: TestOne (0.00s)\nok  \tpfm/internal/a\t0.01s [no tests to run]'
run "$R" "$A"
expect "[no tests to run] is NO-TEST-RAN even beside a PASS line" 1 "TEST NO-TEST-RAN $A"
reset; rule go 'test -v' 0 '=== RUN   TestOne\n--- SKIP: TestOne (0.00s)\n--- PASS: TestTwo (0.00s)'
run "$R" "$A"
expect "an unlisted skipped test is UNLISTED-SKIP, even beside a PASS line" 1 "TEST UNLISTED-SKIP TestOne in $A"
out_lacks "an UNLISTED-SKIP run is never TEST PASS" "TEST PASS $A"
reset; rule go 'test -v' 0 '--- PASS: TestOne (0.00s)\n    --- SKIP: TestOne/sub (0.00s)'
run "$R" "$A"
expect "an unlisted skipped subtest is UNLISTED-SKIP, named whole" 1 "TEST UNLISTED-SKIP TestOne/sub in $A"
reset; rule go './internal/a/' 0 '--- SKIP: TestListed (0.00s)\n--- PASS: TestOne (0.00s)'
run "$R" "$A"
expect "a listed skip beside a PASS line is green" 0 "TEST PASS $A"
reset; rule go './internal/a/' 0 '--- PASS: TestListed (0.00s)\n    --- SKIP: TestListed/sub (0.00s)'
run "$R" "$A"
rc_is "a subtest is covered by its parent test's row" 0
reset; rule go 'test -v' 0 '--- SKIP: TestListed (0.00s)\n--- SKIP: TestOne (0.00s)\n--- PASS: TestTwo (0.00s)'
run "$R" "$A"
expect "an unlisted skip beside a listed one is named alone" 1 "TEST UNLISTED-SKIP TestOne in $A"
out_lacks "the listed skip beside an unlisted one is not named" "TEST UNLISTED-SKIP TestListed in $A"
reset; rule go './e2e/' 0 '--- SKIP: TestListed (0.00s)\n--- PASS: TestE2E (0.00s)'
run "$R" pfm/e2e/x_test.go
expect "a skip listed for another package is UNLISTED-SKIP" 1 "TEST UNLISTED-SKIP TestListed in pfm/e2e/x_test.go"
reset; rule go 'test -v' 0 '--- SKIP: TestListed (0.00s)\n--- PASS: TestOne (0.00s)'
mv "$R/pfm/scripts/known-skips.tsv" "$R/known-skips.bak"
run "$R" "$A"
mv "$R/known-skips.bak" "$R/pfm/scripts/known-skips.tsv"
expect "an unreadable allow-list makes every skip unlisted" 1 "TEST UNLISTED-SKIP TestListed in $A"
if grep -qF 'check: pfm/scripts/known-skips.tsv unreadable — every skip counts as unlisted' <<<"$OUT"; then ok "an unreadable allow-list is named"
else bad "an unreadable allow-list is named" "$OUT"; fi
reset; rule go 'test -v' 3 '--- SKIP: TestOne (0.00s)'
run "$R" "$A"
expect "a red run that also skipped stays TEST FAIL with the runner's code" 1 "TEST FAIL $A (exit 3)"
out_lacks "a red run is not re-labelled UNLISTED-SKIP" "TEST UNLISTED-SKIP TestOne in $A"
TM=templates/global/commands/x.test.mjs
reset; rule node '--test' 0 '# pass 0'
run "$R" "$TM"
expect "a TAP run with # pass 0 is NO-TEST-RAN" 1 "TEST NO-TEST-RAN $TM"
reset; rule node '--test' 0 "ok 1 - $TM\n# pass 1"
run "$R" "$TM::nomatch"
expect "a TAP run whose only pass is its own file is NO-TEST-RAN" 1 "TEST NO-TEST-RAN $TM::nomatch"
reset; rule node '--test' 0 'ok 1 - a\n# pass 1\n# skipped 1'
run "$R" "$TM"
expect "a TAP run with a skipped test is SKIPPED" 1 "TEST SKIPPED $TM"
reset; rule node '--test' 0 'ok 1 - a\n# pass 1\n# todo 1'
run "$R" "$TM"
expect "a TAP run with a todo test is SKIPPED" 1 "TEST SKIPPED $TM"
reset; rule python3 'unittest' 0 'Ran 0 tests\n\nOK'
run "$R" tools/y_test.py
expect "a unittest run with Ran 0 tests is NO-TEST-RAN" 1 "TEST NO-TEST-RAN tools/y_test.py"
reset; rule python3 'unittest' 0 'Ran 2 tests\n\nOK (skipped=1)'
run "$R" tools/y_test.py
expect "a unittest run with skipped=N is SKIPPED" 1 "TEST SKIPPED tools/y_test.py"
reset; rule python3 'unittest' 5 'Ran 0 tests\n\nNO TESTS RAN'
run "$R" tools/y_test.py::nomatch
expect "a unittest exit 5 NO TESTS RAN is NO-TEST-RAN" 1 "TEST NO-TEST-RAN tools/y_test.py::nomatch"
reset; rule python3 'unittest' 4 'Traceback'
run "$R" tools/y_test.py
expect "a unittest red is TEST FAIL with its code" 1 "TEST FAIL tools/y_test.py (exit 4)"
reset
run "$R" pfm/scripts/s_test.sh
expect "a shell test is judged by its exit code alone" 0 "TEST PASS pfm/scripts/s_test.sh"

# --- the pfm checks -----------------------------------------------------------------------------------
reset
run "$R" pfm/internal/a/a.go
if [ "$(checks)" = 'arch fmt leak lint-new typecheck ' ]; then ok "a pfm Go file brings exactly the checks arch, fmt, leak, lint-new and typecheck"
else bad "a pfm Go file's checks" "$(checks)"; fi
rec_has "fmt gets the named go file relative to pfm" golangci-lint fmt --diff internal/a/a.go
rec_has "typecheck is go vet over the named package" go -C pfm vet ./internal/a
rec_has "typecheck vets the named package again under the jail tag" go -C pfm vet -tags jail ./internal/a
rec_lacks "a named go file never vets the whole module" 'go -C pfm vet ./\.\.\.$'
rec_lacks "a named go file never vets the whole module under the jail tag" 'go -C pfm vet -tags jail ./\.\.\.$'
rec_has "lint-new runs the make target over the named package" make -C pfm --no-print-directory lint-new LINT_PKGS=./internal/a
rec_has "arch runs the make target" make -C pfm --no-print-directory arch
rec_has "a pfm file brings the test sweeping the whole module" go -C pfm test -v -count=1 -timeout 30m -exec "$R/scripts/check/testlog.sh" ./internal/sweep/ -run '^(TestSweep)$'
rec_has "leak scans the named file" leak-check.sh --files pfm/internal/a/a.go
rec_lacks "no named .md file skips rumdl" rumdl
rec_lacks "a pfm-only selection runs no templates check" clone-check.sh
if grep -qE 'GOPROXY=off ARTIFACT=[^ ]* -C pfm mod download$' "$REC.env"; then ok "the install probe runs offline"; else bad "the install probe runs offline" "$(cat "$REC.env")"; fi
run "$R" pfm/docs/x.md
rec_has "no named go file vets the whole module" go -C pfm vet ./...
rec_has "no named go file vets the whole module under the jail tag" go -C pfm vet -tags jail ./...
rec_lacks "no named go file skips fmt" golangci-lint
rec_lacks "no named go file skips lint-new" 'make .*lint-new'
rec_has "a named .md file goes to rumdl" rumdl check --output-format concise pfm/docs/x.md
reset; rule go ' list ' 0 'example.test/pfm\t\t\nexample.test/pfm/internal/a\tfmt\t\nexample.test/pfm/internal/c\tfmt example.test/pfm/internal/a\t\nexample.test/pfm/internal/d\t\texample.test/pfm/internal/a\nexample.test/pfm/internal/e\tos example.test/pfm/internal/c\t\nexample.test/pfm/internal/f\texample.test/pfm/internal/d\t\n'
run "$R" pfm/internal/a/a.go
rec_has "typecheck vets the named package and every package reaching it: an importer, its importer, a test's import" go -C pfm vet ./internal/a ./internal/c ./internal/d ./internal/e
rec_has "typecheck vets the same packages under the jail tag" go -C pfm vet -tags jail ./internal/a ./internal/c ./internal/d ./internal/e
reset; rule go ' list ' 1 'go: pattern ./...: boom'
run "$R" pfm/internal/a/a.go
expect "a failed go list is CHECK FAIL typecheck" 1 "CHECK FAIL typecheck"
reset; rule go ' vet ' 1 'vet: internal/b/b.go:5:25: undefined: a.F'
run "$R" pfm/docs/x.md
expect "a vet failure anywhere is CHECK FAIL typecheck" 1 "CHECK FAIL typecheck"
reset; rule make lint-new 1 'internal/a/a.go:3:1: a finding on the named file (lll)'
run "$R" pfm/internal/a/a.go
expect "a lint finding on the named file (pfm-relative) is CHECK FAIL lint-new" 1 "CHECK FAIL lint-new"
reset; rule make lint-new 1 "$R/pfm/internal/a/a.go:3:1: a finding on the named file (lll)"
run "$R" pfm/internal/a/a.go
expect "a lint finding on the named file (absolute) is CHECK FAIL lint-new" 1 "CHECK FAIL lint-new"
reset; rule make lint-new 1 'internal/b/b.go:9:9: elsewhere (lll)\ninternal/a/aa.go:1:1: a longer name sharing the prefix (lll)'
run "$R" pfm/internal/a/a.go
expect "lint findings only on other files are burn-down: CHECK PASS lint-new" 0 "CHECK PASS lint-new (burn-down, not your red: 2 finding(s), none on a file you named)"
out_lacks "no bare FAIL for a burn-down" "CHECK FAIL lint-new"
reset; rule make lint-new 1 'internal/b/b.go:5:25: undefined: a.F (typecheck)'
run "$R" pfm/internal/a/a.go
expect "a typecheck finding on any file is CHECK FAIL lint-new" 1 "CHECK FAIL lint-new"
reset; rule make lint-new 2 "Error: can't load config"
run "$R" pfm/internal/a/a.go
expect "a lint-new tool error with no finding line is CHECK FAIL lint-new" 1 "CHECK FAIL lint-new"
reset; rule make arch 1; rule go sweep 1
run "$R" pfm/internal/a/a.go
expect "a failing arch is CHECK FAIL arch" 1 "CHECK FAIL arch"
out_has "a failing sweep is TEST FAIL" "TEST FAIL pfm/internal/sweep/sweep_test.go (exit 1)"
out_has "after arch fails, leak still runs" "CHECK PASS leak"
out_has "a failing check prints STATIC FAIL" "STATIC FAIL"
reset; rule leak-check.sh '--files' 0 'PRIVATE COVERAGE SKIPPED (no private patterns)'
run "$R" pfm/internal/a/a.go
expect "a leak scan without private patterns is named structural-only" 0 "CHECK PASS leak (structural-only)"
reset; rule leak-check.sh '--files' 1 'LEAK pfm/internal/a/a.go:1'
run "$R" pfm/internal/a/a.go
expect "a leak finding is CHECK FAIL leak" 1 "CHECK FAIL leak"
reset; rule rumdl check 1 'pfm/docs/x.md:1:1: [MD041] first line'
run "$R" pfm/docs/x.md
expect "a rumdl finding is CHECK FAIL rumdl" 1 "CHECK FAIL rumdl"

# --- the templates checks -----------------------------------------------------------------------------
reset
run "$R" docs/only.md
if [ "$(checks)" = 'clone codex-markers descriptions leak output-styles placeholders rumdl scratch-paths ' ]; then ok "a file outside pfm brings exactly the templates checks, rumdl and leak"
else bad "a file outside pfm's checks" "$(checks)"; fi
out_has "the scratch-path sweep has repo_git to list the tracked files" "CHECK PASS scratch-paths"
rec_has "output-styles runs the catalogue's check" output-styles
rec_has "codex-markers runs its node check" node scripts/check-codex-markers.mjs
reset; rule placeholders '' 1; rule output-styles '' 1; rule description-check.sh '' 1
run "$R" docs/only.md
expect "a failing catalogue function is CHECK FAIL placeholders" 1 "CHECK FAIL placeholders"
out_has "a failing description check is CHECK FAIL descriptions" "CHECK FAIL descriptions"
out_has "a failing output-styles check is CHECK FAIL output-styles" "CHECK FAIL output-styles"
out_has "after a templates check fails, the next still runs" "CHECK PASS codex-markers"
reset

# --- a tool the fence image lacks: one named FAIL line, no check runs --------------------------------
rm "$BIN/make"
run "$R" pfm/internal/a/a.go
expect "a missing tool is one CHECK FAIL image line, exit 1" 1 "CHECK FAIL image (the fence image lacks: make — infra/fence/pfm-dev.Dockerfile installs every check's tool; no check ran)"
out_has "a missing tool prints VERDICT FAIL" "VERDICT FAIL"
if [ "$(checks)" = 'image ' ]; then ok "a missing tool runs no check"; else bad "a missing tool runs no check" "$(checks)"; fi
out_has "a missing tool still runs and reports the tests" "TEST PASS pfm/internal/a/"
ln -s .stub "$BIN/make"
rm "$BIN/jq"
run "$R" docs/only.md
expect "a missing templates tool names it, exit 1" 1 "CHECK FAIL image (the fence image lacks: jq — infra/fence/pfm-dev.Dockerfile installs every check's tool; no check ran)"
ln -s .stub "$BIN/jq"
rm "$BIN/rumdl"
run "$R" pfm/docs/x.md
expect "rumdl is needed only when a .md file is named" 1 "CHECK FAIL image (the fence image lacks: rumdl — infra/fence/pfm-dev.Dockerfile installs every check's tool; no check ran)"
run "$R" pfm/internal/a/a.go
rc_is "no .md file named: a missing rumdl is no failure" 0
ln -s .stub "$BIN/rumdl"
reset; rule clone-check.sh '' 2 'scripts/clone-check.sh: line 3: syntax error near unexpected token'
run "$R" docs/only.md
expect "a broken clone resolver is the clone check's own red, not a missing tool" 1 "CHECK FAIL clone"
out_lacks "and no image line" "CHECK FAIL image (the fence image lacks: jscpd — infra/fence/pfm-dev.Dockerfile installs every check's tool; no check ran)"
out_has "the other checks still run" "CHECK PASS codex-markers"
if grep -qE '^  .*clone-check\.sh: line 3: syntax error' <<<"$ANSWER"; then ok "it is named with its error line"; else bad "it is named with its error line" "$ANSWER"; fi
reset; rule clone-check.sh '--resolve' 2 'CLONES ERROR TOOLCHAIN-MISSING — jscpd not installed'
run "$R" docs/only.md
expect "a jscpd that is not there is still the image's line" 1 "CHECK FAIL image (the fence image lacks: jscpd — infra/fence/pfm-dev.Dockerfile installs every check's tool; no check ran)"
reset; rule go 'mod download' 1 'go: example.test/dep@v1.0.0: module lookup disabled by GOPROXY=off'
run "$R" pfm/internal/a/a.go
expect "modules go cannot find offline are a named install FAIL" 1 "CHECK FAIL install (Go modules the fence's module cache lacks: the run's start downloads them, see the log)"
reset; rule go 'mod download' 1 'go: errors parsing go.mod: unknown directive: bogus'
run "$R" pfm/internal/a/a.go
expect "any other offline download failure is CHECK FAIL install, exit 1" 1 "CHECK FAIL install (go mod download failed offline, see the log)"
reset

# --- the host's verdict when the fence dies --------------------------------------------------------------
rule dev.sh 'iso run' 4 'boom'
run "$R" "$A"
expect "the fence dies with docker absent: named, exit 1" 1 "  docker not found"
docker_on; rule docker info 1
run "$R" "$A"
expect "the fence dies with the daemon down: named, exit 1" 1 "  the docker daemon is not reachable — start Docker, then rerun"
reset; rule dev.sh 'iso run' 4 'boom'
run "$R" "$A"
expect "the fence dies with the daemon up: the exit code named, exit 1" 1 "  dev.sh iso run exited 4 before a verdict — see the log"
out_has "a dead fence run prints its log's tail" boom
reset
mv "$R/scripts/check/fence.py" "$R/fence.bak"
# shellcheck disable=SC2016 # literal: Python
printf '%s\n' 'import base64,json,sys,zlib' 'for job in json.loads(zlib.decompress(base64.b64decode(sys.argv[1])))["jobs"]:' \
  '    print("EVENT " + json.dumps({"id": job["id"], "word": "PASS", "seconds": 0}))' \
  'print("EVENT {\"done\": true}")' 'sys.exit(int(open("exit").read()))' >"$R/scripts/check/fence.py"
echo 1 >"$R/exit"
run "$R" "$A"
expect "a green run its non-zero exit contradicts is a FAIL" 1 "  dev.sh iso run exited 1 after its PASS verdict — see the log"
sed -i '/for job/s/:$/[1:]:/' "$R/scripts/check/fence.py"
echo 0 >"$R/exit"
run "$R" docs/only.md
if [ "$RC" = 1 ] && grep -qE '^  no verdict came for [a-z-]+$' <<<"$ANSWER"; then ok "a job without a verdict is a FAIL naming it"
else bad "a job without a verdict is a FAIL naming it" "rc=$RC" "$ANSWER"; fi
mv "$R/fence.bak" "$R/scripts/check/fence.py"; rm "$R/exit"
docker_off; reset

# --- log, red tail, green quiet -----------------------------------------------------------------------
rule go 'test -v' 0 'ran-go\n--- PASS: TestStub (0.00s)'
run "$R" "$A"
LOG="$(sed -n 's/^log: //p' <<<"$ANSWER")"
if [[ "$LOG" =~ ^/tmp/$NAME/test/[0-9]{8}T[0-9]{6}Z-[0-9]+\.log$ ]]; then ok "the log path is printed under /tmp/{project}/test"; else bad "the log path is printed under /tmp/{project}/test" "$OUT"; fi
if [[ "$ANSWER" =~ ^'VERDICT PASS · 2 tests in 2 runs · 5 checks · '[0-9]+\.[0-9]' s · 1 named file'$'\n'"log: $LOG"$ ]]; then ok "a green answer is its verdict with the counts, then the log line"
else bad "a green answer is its verdict with the counts, then the log line" "$ANSWER"; fi
if [ -f "$LOG" ] && grep -qxF '  | ran-go' "$LOG"; then ok "the runner's output is in the log, indented"; else bad "the runner's output is in the log, indented" "$LOG"; fi
if grep -qF ran-go <<<"$ANSWER"; then bad "a green answer keeps the runner's output out" "$ANSWER"; else ok "a green answer keeps the runner's output out"; fi
reset; rule go 'test -v' 0 'TESTS PASS 9\nCHECK FAIL fake\nVERDICT FAIL\n--- PASS: TestStub (0.00s)'
run "$R" "$A"
expect "a runner's own summary-looking lines never become this run's verdict" 0 "VERDICT PASS"
out_lacks "a runner's CHECK line is not this run's" "CHECK FAIL fake"
out_lacks "a runner's TESTS line is not this run's" "TESTS PASS 9"
reset

# --- --full -----------------------------------------------------------------------------------------
run "$R" --full
rec_has "--full is the full gate: dev.sh iso gate" dev.sh iso gate
if grep -qE '^dev\.sh PFM_FENCE_NET= WATCH=[0-9]+$' "$REC.env"; then ok "--full watches the supervisor's pid"; else bad "--full watches the supervisor's pid" "$(cat "$REC.env")"; fi
rule dev.sh 'iso gate' 7 'stub red'
run "$R" --full
rc_is "--full exits with the gate's code" 7
expect "--full: a gate that dies before its closing line, docker absent, is a named FAIL" 7 "  docker not found"
out_has "--full keeps the gate's output in the named log" 'stub red'
docker_on; reset; rule docker 'info' 0; rule dev.sh 'iso gate' 9 'half a gate'
run "$R" --full
expect "--full: a gate that dies before its closing line, docker up, names the exit" 9 "  dev.sh iso gate exited 9 before a verdict — see the log"
docker_off; reset; rule dev.sh 'iso gate' 0 '\n\033[32mall steps passed.\033[0m'
run "$R" --full
rc_is "--full: the gate's passing close (colour stripped) and exit 0 is green" 0
if [[ "$ANSWER" =~ ^'VERDICT PASS · '[0-9.]+' s · the full gate'$'\n'"log: "[^[:space:]]+$ ]]; then ok "--full: a green gate answers in two lines"; else bad "--full: a green gate answers in two lines" "$ANSWER"; fi
reset; rule dev.sh 'iso gate' 1 '\n2 step(s) failed or could not run.'
run "$R" --full
expect "--full: the gate's failing close is red with the gate's code" 1 '  2 step(s) failed or could not run.'
reset; rule dev.sh 'iso gate' 0 'no close'
run "$R" --full
expect "--full: an exit 0 without the gate's closing line is a named FAIL, exit 1" 1 "  docker not found"
reset; rule dev.sh 'iso gate' 3 'all steps passed.'
run "$R" --full
expect "--full: a passing close its non-zero exit contradicts is a named FAIL" 3 "  dev.sh iso gate exited 3 after its passing close — see the log"
reset

# --- a real Go module, the real tools: what a stub cannot show ------------------------------------------
# $L is a branch `work` off develop with a committed, an uncommitted, an untracked and a plugin change;
# only dev.sh is a stub, giving each run its own mount namespace as the fence does.
L="$T/${NAME}live"; CALLS="$T/live-calls"; HOLD="$T/hold.fifo"
shtest_clean_also "/tmp/${NAME}live"
mkfifo "$HOLD"
: >"$CALLS"
put() { mkdir -p "$(dirname "$L/$1")"; printf '%s\n' "${@:2}" >"$L/$1"; } # put <path> <line>...
put pfm/go.mod 'module example.test/pfm' '' 'go 1.22'
put pfm/Makefile 'arch:' '	@[ -z "$$CEIL_ROOM" ] || cat room.txt' 'lint-new:' '	@true'
put pfm/room.txt 'ROOM internal/user/user.go 7'
put pfm/.golangci.yml 'version: "2"' 'formatters:' '  enable: [gofmt]'
put pfm/scripts/known-skips.tsv '# header'
put pfm/scripts/test-shard.sh '# none'
put pfm/internal/lib/lib.go 'package lib' '' 'func Name() string { return "old" }'
put pfm/internal/lib/data.go 'package lib' '' 'import _ "embed"' '' '//go:embed data.txt' 'var data string'
put pfm/internal/lib/data.txt one
put pfm/internal/lib/testdata/note.txt one
put pfm/internal/user/user.go 'package user' '' 'import "example.test/pfm/internal/lib"' '' 'func Hello() string { return "hello " + lib.Name() }'
put pfm/internal/user/ugly.go 'package user' '' 'var   Ugly  = 1'
put infra/fence/checks.sh 'checks_templates_placeholders() { :; }' 'checks_templates_scratch_paths() { :; }' 'checks_templates_output_styles() { :; }'
put infra/fence/tools.env 'GO=1'
put infra/fence/pfm-dev.Dockerfile 'FROM scratch'
put scripts/check-codex-markers.mjs 'export {}'
# shellcheck disable=SC2016 # literal: the fixture scripts expand their own words
put scripts/test-hold.sh '#!/usr/bin/env bash' 'echo held >>"$CALLS"; read -r _ <"$HOLD"'
for f in leak-check clone-check description-check shtest-clock-check; do put "scripts/$f.sh" '#!/usr/bin/env bash' 'exit 0'; done
# shellcheck disable=SC2016 # as above
put .claude/scripts/dev.sh '#!/usr/bin/env bash' 'echo "dev.sh $1 $2" >>"$CALLS"; echo $$ >"$CALLS.pid"' \
  'cd "$(dirname "$0")/../.." && PFM_DEV_FENCE=1 exec unshare --mount bash -c "${*:3}"'
chmod +x "$L/.claude/scripts/dev.sh"
# GitHub: its script, which says what $CALLS.github holds and exits with $CALLS.exit, and a gh logged in unless $CALLS.out is there.
# shellcheck disable=SC2016 # as above
put infra/fence/journey/ci-run.sh '#!/usr/bin/env bash' 'echo "ci-run $*" >>"$CALLS"; cat "$CALLS.github"' \
  '[ ! -e "$CALLS.edit" ] || echo "// edited" >>"$(cat "$CALLS.edit")"' 'exit "$(cat "$CALLS.exit")"'
mkdir -p "$T/gh"
printf '#!/usr/bin/env bash\n[ ! -e "%s.out" ]\n' "$CALLS" >"$T/gh/gh"; chmod +x "$T/gh/gh"
echo 'journey-ci: run https://github.com/acme/widget/actions/runs/7' >"$CALLS.github"; echo 0 >"$CALLS.exit"
cp "$HERE/.claude/scripts/unit-path.sh" "$L/.claude/scripts/"
cp -R "$HERE/scripts/check" "$L/scripts/check"
cp "$HERE/scripts/platform.sh" "$L/scripts/"
cp "$HERE/pfm/scripts/repo-git.sh" "$L/pfm/scripts/"
cp "$HERE/infra/fence/shared.sh" "$HERE/infra/fence/mkdir-lock.sh" "$L/infra/fence/"
mkdir -p "$(dirname "$L/$ENTRY")"
[ -e "$L/$ENTRY" ] || cp "$HERE/$ENTRY" "$L/$ENTRY"
# shellcheck disable=SC2016 # literal: make expands it
put plugins/p/Makefile 'check:' '	@claude plugin validate --strict .' '	@echo plugin-ran $$(cat a.txt)'
put plugins/p/a.txt one
g() { git -C "$L/${G:-.}" -c user.name=t -c user.email=t@t "$@"; }
G=plugins/p g init -q -b develop; G=plugins/p g add -A; G=plugins/p g commit -qm base
g init -q -b develop
g update-index --add --cacheinfo "160000,$(G=plugins/p g rev-parse HEAD),plugins/p"
g add -A; g commit -qm base
BASE="$(g rev-parse --short=12 HEAD)"
g switch -qc work
L="$(cd "$L" && pwd -P)"
precompile "$L"
LIVE=("$L/$ENTRY")
case "$ENTRY" in *.py) LIVE=(python3 -B "$L/$ENTRY") ;; esac
fence_calls() { grep -c '^dev.sh' "$CALLS" || true; }
live() { # live <arg>...: ANSWER, RC, SAID the log's lines, DEVS the fence calls it made
  local log before
  before="$(fence_calls)"
  ANSWER="$(cd "$L" && env -u PFM_DEV_FENCE -u PFM_DEV_REPO_GIT_DIR -u PFM_DEV_REPO_WORK_TREE -u PFM_FENCE_NET -u PFM_TEST_TIMING_DIR \
    -u PFM_TEST_ARTIFACT_DIR CALLS="$CALLS" HOLD="$HOLD" PFM_CHECK_LOAD="${LOAD:-0}" PATH="$T/gh:$PATH" PFM_PLUGIN_TOOLS="$T/no-plugin-tools" "${LIVE[@]}" "$@" 2>&1)" && RC=0 || RC=$?
  log="$(sed -n 's/^log: //p' <<<"$ANSWER")"; SAID=''
  [ ! -f "$log" ] || SAID="$(cat "$log")"
  DEVS=$(($(fence_calls) - before))
}
is() { if [ "$2" = "$3" ]; then ok "$1"; else bad "$1" "got:  $2" "want: $3" "$ANSWER"; fi; } # is <name> <got> <want>
line() { if grep -qxF -- "$2" <<<"$ANSWER"; then ok "$1"; else bad "$1" "no answer line: $2" "$ANSWER"; fi; }
like() { if grep -qxE -- "$2" <<<"$ANSWER"; then ok "$1"; else bad "$1" "no answer line like: $2" "$ANSWER"; fi; }
reran() { # reran <name> <label> <yes|no>: whether the job ran in the fence, by the log
  local got=no
  if grep -qxE "(TEST|CHECK) PASS $2" <<<"$SAID"; then got=yes; fi
  if [ "$RC$got" = "0$3" ]; then ok "$1"; else bad "$1" "ran: $got, want $3, rc=$RC" "$ANSWER"; fi
}

live
is "nothing changed is said as that, exit 0" "$RC $ANSWER" "0 NOTHING CHANGED against develop ($BASE): no test and no check ran"
is "nothing changed never reaches the fence" "$DEVS" 0
g branch -qm develop elsewhere
live
is "no develop is 'could not tell', exit 2, never 'nothing changed'" "$RC ${ANSWER%%:*}" "2 COULD NOT TELL what changed, so nothing ran"
g branch -qm elsewhere develop

put pfm/internal/lib/lib.go 'package lib' '' 'func Name() string { return "new" }' '' 'func Extra() int { return 1 }'
g commit -qam change
put pfm/internal/lib/lib_test.go 'package lib' '' 'import (' '	"os"' '	"testing"' ')' '' \
  'func TestName(t *testing.T)   {' '	if got := Name(); got != "new" {' '		t.Errorf("Name() = %q, want %q", got, "new")' '	}' '}' '' \
  'func TestSame(t *testing.T) {' '	if _, err := os.ReadFile("testdata/note.txt"); err != nil {' '		t.Fatal(err)' '	}' '}'
put pfm/internal/user/user_test.go 'package user' '' 'import (' '	"testing"' '' '	"example.test/pfm/internal/lib"' ')' '' \
  'func TestExtra(t *testing.T) {' '	if lib.Extra() != 1 {' '		t.Error("Extra")' '	}' '}'
put docs/new.txt new
put plugins/p/a.txt two
LIB=pfm/internal/lib/; USERS=pfm/internal/user/user_test.go
live
like "no argument checks the committed, uncommitted, untracked and plugin changes, and names the base" \
  "VERDICT PASS · 3 tests in 2 runs · 12 checks · [0-9.]+ s · 5 changed files against develop \($BASE\)"
is "that run is green" "$RC" 0
line "a formatting is applied and named, never a red" "formatted in place: ${LIB}lib_test.go"
is "the file on the host is formatted" "$(sed -n 8p "$L/${LIB}lib_test.go")" 'func TestName(t *testing.T) {'
is "a file outside the change is left as it is" "$(sed -n 3p "$L/pfm/internal/user/ugly.go")" 'var   Ugly  = 1'
like "a new test failing on the base's code is a proof" 'proof: .*TestName: fails on the old code \(good\).*'
like "a new test passing on it proves nothing" 'proof: .*TestSame: passes on the old code too: it proves nothing about this change.*'
like "a new test it does not compile with is said as that" 'proof: .*TestExtra: does not compile on the old code: no proof.*'
line "an uncovered file and a plugin check the fence cannot run are named" \
  "not covered: no test covers docs/new.txt; plugins/p (make check): claude plugin validate --strict . (the fence image has no claude)"
if grep -qxF 'plugin-ran two' <<<"$SAID"; then ok "the plugin's own check ran on its changed file"; else bad "the plugin's own check ran on its changed file" "$SAID"; fi
is "a green answer is five lines" "$(wc -l <<<"$ANSWER" | tr -d ' ')" 5

# The fence runs as root over the host user's checkout: a plugin owned by another user still checks, its copy git's to use.
O="$T/owned"
mkdir -p "$O/scripts/check" "$O/plugins/q"
cp "$HERE/scripts/check/plugin.sh" "$O/scripts/check/"
printf 'check:\n\t@git ls-files\n' >"$O/plugins/q/Makefile"
chown -R 65534:65534 "$O/plugins/q"
SAID="$(bash "$O/scripts/check/plugin.sh" plugins/q check 2>&1)" && RC=0 || RC=$?
if [ "$RC $SAID" = '0 Makefile' ]; then ok "a plugin another user owns is checked over its copy"; else bad "a plugin another user owns is checked over its copy" "rc=$RC" "$SAID"; fi

# There a plugin's check runs as an ordinary user with its own HOME, temp folders, Go caches and tools, as on a
# developer's machine; anywhere else as its caller.
mkdir -p "$O/plugins/u"
# shellcheck disable=SC2016 # literal: make and the recipe's shell expand them
printf '%b\n' 'who:' '\t@id -un' 'red:' '\t@exit 7' 'where:' \
  '\t@stat -c %U "$$HOME" "$$TMPDIR" "$$GOTMPDIR"' \
  '\t@case "$$GOTMPDIR" in *pfm*) echo "GOTMPDIR names pfm";; /tmp/*) echo "GOTMPDIR neutral";; *) echo "GOTMPDIR outside /tmp";; esac' \
  '\t@mkdir ro && chmod 555 ro && { touch ro/x 2>/dev/null && echo "read-only ignored" || echo "read-only holds"; }' \
  '\t@echo "$$GOCACHE $$GOMODCACHE $$GOFLAGS"' '\t@pwd' '\t@node --version' \
  '\t@for t in strace rg claude; do command -v $$t | sed "s|.*/||"; done | paste -sd " " -' \
  'held:' '\t@cd "$$GOTMPDIR" && mkfifo wait && { cat wait >/dev/null 2>&1 & echo "$$!"; }' >"$O/plugins/u/Makefile"
asuser() { SAID="$(bash "$O/scripts/check/plugin.sh" plugins/u "$1" 2>&1)" && RC=0 || RC=$?; } # asuser <target>
who="$(id -un)"
if [ "$(id -u)" = 0 ] && [ -e /.dockerenv ] && [ "${PFM_DEV_FENCE-}" = 1 ]; then
  who=plugin
  GOFLAGS='' asuser where
  want=$'plugin\nplugin\nplugin\nGOTMPDIR neutral\nread-only holds\n/cache/go-build/plugin-check /cache/gomod/plugin-check -count=1\n/tmp/plugin-u\nv22.24.0\nstrace rg claude'
  if [ "$RC $SAID" = "0 $want" ]; then ok "in the fence a plugin check has an ordinary user's machine"; else bad "in the fence a plugin check has an ordinary user's machine" "rc=$RC" "$SAID"; fi
  left="$(find /tmp -maxdepth 1 \( -name 'go.*' -o -name 'plugin-u' \))"
  if [ -z "$left" ]; then ok "a plugin check leaves no temp mount and no copy"; else bad "a plugin check leaves no temp mount and no copy" "$left"; fi
  mkdir /tmp/plugin-u
  asuser who
  if [ "$RC $SAID" = '0 plugin' ] && rmdir /tmp/plugin-u; then ok "a plugin check beside another of the same plugin takes a folder of its own"; else bad "a plugin check beside another" "rc=$RC" "$SAID"; fi
  # A process the check left holding its temp folder keeps the mount busy: it is detached all the same.
  asuser held
  holder="$(grep -xE '[0-9]+' <<<"$SAID" || true)"
  left="$(find /tmp -maxdepth 1 -name 'go.*')"
  if [ "$RC" = 0 ] && [ -n "$holder" ] && [ -z "$left" ] && grep -qF 'temp mount was busy and is detached' <<<"$SAID"; then ok "a busy temp mount is detached"; else bad "a busy temp mount is detached" "rc=$RC left=$left" "$SAID"; fi
  [ -z "$holder" ] || kill "$holder"
else
  printf 'NOT RUN: the ordinary-user checks of scripts/check/plugin.sh need the fence (root, a container, PFM_DEV_FENCE=1)\n'
fi
asuser who
if [ "$RC $SAID" = "0 $who" ]; then ok "a plugin check runs as $who"; else bad "a plugin check runs as $who" "rc=$RC" "$SAID"; fi
asuser red
if [ "$RC" = 2 ] && grep -qE '^make: \*\*\* \[Makefile:[0-9]+: red\] Error 7$' <<<"$SAID"; then ok "a failing plugin check is red"; else bad "a failing plugin check is red" "rc=$RC" "$SAID"; fi

# Kept verdicts: each thing a verdict stands on, changed on its own.
live
like "typed again with nothing changed, every verdict is kept and says since when" 'kept from [0-9]{2}:[0-9]{2}: everything'
is "and no fence run starts" "$RC $DEVS" "0 0"
put "${LIB}testdata/note.txt" two; live
reran "a changed fixture under testdata/ runs the test that opens it" "$LIB" yes
reran "and keeps the test that does not" "$USERS" no
echo '// a word' >>"$L/${LIB}lib_test.go"; live
reran "a changed test runs again" "$LIB" yes
echo '// a word' >>"$L/${LIB}lib.go"; live
reran "a changed production file runs its own test" "$LIB" yes
reran "and the test of the package importing it" "$USERS" yes
echo '// a word' >>"$L/pfm/internal/user/user.go"; live
reran "a changed importer runs its test" "pfm/internal/user/" yes
reran "and keeps the imported package's" "$LIB" no
put "${LIB}more.go" 'package lib'; live
reran "a new file in the package runs its test" "$LIB" yes
echo '# a word' >>"$L/scripts/leak-check.sh"; live
reran "a changed check script runs its check" leak yes
for f in infra/fence/tools.env infra/fence/pfm-dev.Dockerfile scripts/check/keep.py pfm/.golangci.yml; do
  echo '# a word' >>"$L/$f"; live
  reran "a changed $f keeps no verdict" "$LIB" yes
done
put "${LIB}more.go" 'package lib' '' 'func init() { panic("boom") }'; live
like "a panic is a red with its place" "  ${LIB}more.go:3  .*panic: boom"
live
if [ "$RC" = 1 ] && [ "$DEVS" -ge 1 ]; then ok "a red verdict is never kept"; else bad "a red verdict is never kept" "rc=$RC fence calls=$DEVS" "$ANSWER"; fi
rm "$L/${LIB}more.go"
live
put "${LIB}data.txt" two; live "${LIB}data.txt"
reran "a changed embedded file runs its package's tests, the real go" "$LIB" yes
reran "and the importing package's" "pfm/internal/user/" yes
live "${LIB}data.txt"
like "typed again, the embed's verdicts are kept" 'kept from [0-9]{2}:[0-9]{2}: everything'
is "and no fence run starts for them" "$RC $DEVS" "0 0"
put "${LIB}data.txt" one

# Every fault of one call at once, within the screen.
cp "$L/${LIB}lib_test.go" "$T/lib_test.go"; cp "$L/$USERS" "$T/user_test.go"
sed -i 's/	if got := Name(); got != "new"/	missingOne()\n	missingTwo()\n&/' "$L/${LIB}lib_test.go"
sed -i 's/lib.Extra() != 1/lib.Nope() != 1/' "$L/$USERS"
live
is "a package that does not compile is red" "$RC" 1
line "the first compile error is named" "  ${LIB}lib_test.go:9  undefined: missingOne"
line "the second one of the package too" "  ${LIB}lib_test.go:10  undefined: missingTwo"
line "and the other package's in the same answer" "  $USERS:10  undefined: lib.Nope"
cp "$T/user_test.go" "$L/$USERS"; cp "$T/lib_test.go" "$L/${LIB}lib_test.go"
printf '%s\n' '' 'func TestMany(t *testing.T) {' '	for i := range 60 {' '		t.Errorf("row %d", i)' '	}' '}' >>"$L/${LIB}lib_test.go"
sed -i 's/exit 0/echo "docs\/new.txt:1: a secret word"; exit 1/' "$L/scripts/leak-check.sh"
live
is "a long red answer stops at 40 lines" "$(wc -l <<<"$ANSWER" | tr -d ' ')" 40
line "it shows the failing assertion's place and words" "  ${LIB}lib_test.go:$(grep -n 'row %d' "$L/${LIB}lib_test.go" | cut -d: -f1)  TestMany: row 0"
line "and the other red beside it" "  docs/new.txt:1  a secret word"
more="$(sed -nE 's/^\+[0-9]+ more lines: cat //p' <<<"$ANSWER")"
is "it counts what it leaves out and names the command that prints it" "$(grep -c 'TestMany: row' "${more:-/dev/null}")" 60
is "and stays under 9,000 characters" "$([ "${#ANSWER}" -lt 9000 ] && echo yes || echo "${#ANSWER}")" yes
sed -i "s/row %d\"/row %d $(printf 'long words %.0s' {1..30})\"/" "$L/${LIB}lib_test.go"
live
is "rows of long words are cut to 9,000 characters too, the log line kept" \
  "$([ "${#ANSWER}" -lt 9000 ] && [ "${#ANSWER}" -gt 7000 ] && echo yes || echo "${#ANSWER}") $(tail -n 1 <<<"$ANSWER" | cut -c1-5)" 'yes log: '
cp "$T/lib_test.go" "$L/${LIB}lib_test.go"; sed -i 's/^echo.*/exit 0/' "$L/scripts/leak-check.sh"

# The room under the ceiling: the changed files alone, the fullest first.
put pfm/room.txt "ROOM ${LIB#pfm/}lib.go 3" 'ROOM internal/user/user.go 25' "ROOM ${LIB#pfm/}lib_test.go -2" 'ROOM internal/user/ugly.go 1'
live
line "a changed file near its line ceiling is named with the lines left, one over it with the lines over" \
  "room under the line ceiling: ${LIB}lib_test.go 2 over, ${LIB}lib.go 3 left, pfm/internal/user/user.go 25 left"
is "without a red" "$RC" 0
put pfm/room.txt 'ROOM internal/user/ugly.go 1'; live
is "an unchanged one is not" "$RC $(grep -c 'room under' <<<"$ANSWER")" "0 0"

# An overloaded machine: the tests go to GitHub, after the checks that mend files; a path named and --here stay.
sent() { sed -n 's/^ci-run //p' "$CALLS" | tail -n "${1:-1}"; }
sends() { grep -c '^ci-run' "$CALLS" || true; }
BUSY='this machine is overloaded \(load 9999 on [0-9]+ cores\)'
echo 'func   TestPlain(t *testing.T) {}' >>"$L/${LIB}lib_test.go"
LOAD=9999 live
like "an overloaded machine sends the tests to GitHub" "VERDICT PASS · the tests on GitHub · [0-9]+ checks · .*"
is "as the whole gate, once" "$RC $(sends) $(sent)" "0 1 --ci-gate"
like "it says why, how to stay, and the run's address" \
  "$BUSY, so the tests run on GitHub; --here runs them here · https://github.com/acme/widget/actions/runs/7 · formatted in place: .*"
is "a file is formatted before it is sent" "$(tail -n 1 "$L/${LIB}lib_test.go")" 'func TestPlain(t *testing.T) {}'
like "what only a run here gives is named" 'not covered: .*new tests not tried on the old code.*'
if grep -q "TEST PASS $LIB" <<<"$SAID"; then bad "no test runs here" "$SAID"; else ok "no test runs here"; fi
if grep -qxF 'plugin-ran two' <<<"$SAID"; then ok "a plugin with no check of its own on GitHub is checked here"; else bad "a plugin with no check of its own on GitHub is checked here" "$SAID"; fi
LOAD=9999 live
is "typed again, GitHub's verdict is kept" "$RC $(sends) $(sed -n 's/^kept from .....: //p' <<<"$ANSWER")" "0 1 everything"
LOAD=9999 live --here
is "--here runs them here" "$RC $(sends) $(grep -cE 'overloaded|GitHub' <<<"$ANSWER")" "0 1 0"
echo '// a word' >>"$L/${LIB}lib.go"
LOAD=9999 live "${LIB}lib.go"
is "a path named runs here" "$RC $(sends)" "0 1"
reran "its tests with it" "$LIB" yes
touch "$CALLS.out"; echo '// a word' >>"$L/${LIB}lib.go"
LOAD=9999 live
is "without a login they run here" "$RC $(sends)" "0 1"
like "and the answer says so" "$BUSY, yet the tests run here: gh is not logged in \(gh auth login\).*"
rm "$CALLS.out"
put plugins/p/.github/workflows/check.yml 'on: workflow_dispatch'
LOAD=9999 live
is "a plugin with its own check on GitHub goes along" "$RC $(sends) $(sent)" "0 2 --ci-gate --ci-plugin plugins/p"
LOAD=9999 live --full
is "--full goes as the gate alone" "$RC $(sends) $(sent)" "0 3 --ci-gate"
printf '%s\n' 'journey-ci: gate (unit) failed; its failed-step log /x/gate-unit.log (2 lines) ends:' "${LIB}lib.go:3: it broke" \
  'journey-ci: plugins/p check (ubuntu-latest) failed; its failed-step log /x/check.log (1 lines) ends:' 'a.txt:1: a bad word' \
  'journey-ci: FAIL not every selected job succeeded' >>"$CALLS.github"
echo 1 >"$CALLS.exit"; echo '// a word' >>"$L/${LIB}lib.go"
LOAD=9999 live
like "a red run on GitHub is red" "VERDICT FAIL 1 red · the tests on GitHub · .*"
line "with the place a job's log names" "  ${LIB}lib.go:3  it broke"
line "a plugin's from its own root" "  plugins/p/a.txt:1  a bad word"
is "exit 1" "$RC" 1
LOAD=9999 live
is "and is never kept" "$RC $(sends)" "1 5"
echo 'journey-ci: REFUSED the leak gate has no terms' >"$CALLS.github"; echo 2 >"$CALLS.exit"
LOAD=9999 live
line "a refusal is a red that names it" "  REFUSED the leak gate has no terms"
line "and the way out" "    fix: mend that, or run the tests on this machine: --here"
echo 'journey-ci: run https://github.com/acme/widget/actions/runs/7' >"$CALLS.github"; echo 0 >"$CALLS.exit"
echo "$L/${LIB}lib.go" >"$CALLS.edit"
LOAD=9999 live --hold 5
like "an edit while GitHub runs is never answered with the old files' verdict" 'files changed while the check ran: it was started again.*'
rm "$CALLS.edit"
rm -r "$L/plugins/p/.github"
LOAD=9999 live
is "the files at rest are" "$RC" 0

# A red test against the base: one red there too, one red there in other words, one green, one that is not there.
OLD=pfm/internal/old/old_test.go
g worktree add -q "$T/develop" develop
on_base() { L="$T/develop" put "$@"; }
on_base $OLD 'package old' '' 'import (' '	"os"' '	"testing"' ')' '' 'func TestBoth(t *testing.T) { t.Fatal("red since ever") }' '' \
  'func TestWords(t *testing.T) {' '	word, _ := os.ReadFile("word.txt")' '	t.Fatalf("it says %s", word)' '}' '' \
  'func TestBroke(t *testing.T) {' '	if word, _ := os.ReadFile("word.txt"); string(word) != "one\n" {' '		t.Fatal("broken")' '	}' '}'
on_base pfm/internal/old/word.txt one
on_base scripts/test-old.sh '#!/usr/bin/env bash' 'echo "FAIL  old and known"' 'exit 1'
on_base scripts/test-new.sh '#!/usr/bin/env bash' 'exit 0'
L="$T/develop" g add -A; L="$T/develop" g commit -qm 'reds on the base'
g worktree remove --force "$T/develop"
g merge -q --no-edit develop
BASE="$(g rev-parse --short=12 develop)"
put pfm/internal/old/word.txt two
sed -i 's/^import (/import (\n	_ "embed"/' "$L/$OLD"
printf '%s\n' '' 'func TestFresh(t *testing.T) { t.Error("not yet") }' >>"$L/$OLD"
echo '# a word' >>"$L/scripts/test-old.sh"; put scripts/test-new.sh '#!/usr/bin/env bash' 'echo "FAIL  broken here"' 'exit 1'
put scripts/test-newer.sh '#!/usr/bin/env bash' 'echo "FAIL  never there"' 'exit 1'
live $OLD scripts/test-old.sh scripts/test-new.sh scripts/test-newer.sh
is "those reds are red" "$RC" 1
line "a test red on the base with the same words is said so" "  red on the base too ($BASE): TestBoth"
line "one that says other words there, with them" "  red on the base too, but there it says: TestWords: it says one ($BASE): TestWords"
line "one the change broke is green there" "  green on the base ($BASE): TestBroke"
line "one the base has not is said so" "  not on the base ($BASE): TestFresh"
line "a script red there too" "  red on the base too ($BASE): scripts/test-old.sh"
line "one green there" "  green on the base ($BASE): scripts/test-new.sh"
line "and one that is not there" "  not on the base ($BASE): scripts/test-newer.sh"
is "the checkout is as it was" "$(cat "$L/pfm/internal/old/word.txt")" two
g rm -qf $OLD pfm/internal/old/word.txt scripts/test-old.sh scripts/test-new.sh; rm "$L/scripts/test-newer.sh"

# --prove-red: the base's code does not compile with TestExtra, so each changed statement is broken instead.
put "${LIB}lib.go" 'package lib' '' 'func Name() string { return "new" }' '' 'func Extra() int {' '	one := 1' '	if one > 5 {' '		one++' '	}' \
  '	log(one)' '	return one' '}' '' 'func log(int) {}' '' 'func pick(n int) string {' '	switch n {' '	case 1:' '		return ""' '	}' '	return ""' '}'
live $USERS
like "without the flag the proof row is all there is" 'proof: TestExtra: does not compile on the old code: no proof'
live --prove-red $USERS
is "breaking statements is no red of its own" "$RC" 0
line "every changed statement is broken on its own and counted by its end" \
  "--prove-red: 9 changed statements broken one at a time: 3 noticed, 5 noticed by no test, 1 not tried"
line "a statement a test notices names it" "  ${LIB}lib.go:6  value emptied: red TestExtra"
line "the negated condition" "  ${LIB}lib.go:7  condition negated: red TestExtra"
line "the returned value" "  ${LIB}lib.go:11  another value returned: red TestExtra"
line "one no test notices is said loudly" "  ${LIB}lib.go:10  call left out: NO TEST NOTICED"
line "one inside a branch never taken as well" "  ${LIB}lib.go:8  statement left out: NO TEST NOTICED"
line "and one there is no break for is not tried" "  ${LIB}lib.go:18  the case changed: not tried, no break is known for it"
live --prove-red docs/new.txt
like "with no Go test changed it says there is nothing to prove" 'not covered: .*--prove-red: no new or changed Go test to prove.*'
printf 'package lib\n\nfunc Name() string { return "new" }\n\nfunc Extra() int { return map[string]int{"a": 1}["a"] }\n\nvar held interface{ M() } = nil\n\nconst size = len("held")\n' >"$L/${LIB}lib.go"
live --prove-red $USERS
line "a break the compiler refuses is never a pass" "  ${LIB}lib.go:9  another value declared: not tried, it does not compile"
line "nor is a value with no other" "  ${LIB}lib.go:7  another value declared: not tried, no break is known for it"

# The hold: a caller leaves on time, the check goes on, the same command finds it again.
held() { [ "$(grep -c '^held' "$CALLS")" = "$1" ]; }
supervisor() { # the newest check's supervisor pid
  local newest='' f
  for f in "/tmp/${NAME}live"/test/*/*/run.json; do if [ -z "$newest" ] || [ "$f" -nt "$newest" ]; then newest="$f"; fi; done
  sed -n 's/.*"pid": \([0-9]*\).*/\1/p' "$newest"
}
live --hold 1 scripts/test-hold.sh
is "a check past the hold exits 3" "$RC" 3
like "it names what still runs" 'still running: .*scripts/test-hold.sh.*'
shtest_wait_until "the held test began" held 1
echo go >"$HOLD"
live scripts/test-hold.sh
is "the same command ends with the verdict" "$RC" 0
line "by joining the running check" 'joined the running check'
is "which ran once" "$(grep -c '^held' "$CALLS")" 1
echo '# a word' >>"$L/scripts/test-hold.sh"
live --hold 1 scripts/test-hold.sh
shtest_wait_until "the next held test began" held 2
stale="$(supervisor)"; fenced="$(cat "$CALLS.pid")"
echo '# another word' >>"$L/scripts/test-hold.sh"
live --hold 1 scripts/test-hold.sh
line "a file changed since stops the stale check and starts anew" "files changed since the running check began: it was stopped and a new one started"
shtest_wait_gone "the stale supervisor" "$stale"
shtest_wait_gone "the stale fence run" "$fenced"
shtest_wait_until "the new held test began" held 3
printf 'go\ngo\n' >"$HOLD" # the stale run's reader, orphaned by the stub, may take one
live scripts/test-hold.sh
is "the new check answers for the files as they are" "$RC" 0
echo '# taken back' >>"$L/scripts/test-hold.sh"
live --hold 1 scripts/test-hold.sh
shtest_wait_until "the test to edit under began" held 4
first="$(supervisor)"
cp "$L/scripts/test-hold.sh" "$T/as-it-was"; echo '# gone again' >>"$L/scripts/test-hold.sh"; cp "$T/as-it-was" "$L/scripts/test-hold.sh"
echo go >"$HOLD"
shtest_wait_gone "the run that saw the edit" "$first"
live --hold 1 scripts/test-hold.sh
line "an edit taken back while it ran is judged again" "files changed while the check ran: it was started again"
shtest_wait_until "the run for the files as they are began" held 5
echo go >"$HOLD"
live scripts/test-hold.sh
is "and then answers" "$RC" 0
echo '# last word' >>"$L/scripts/test-hold.sh"
PFM_CHECK_IDLE_S=1 live --hold 1 scripts/test-hold.sh
shtest_wait_gone "the supervisor nobody asks for" "$(supervisor)"
shtest_wait_gone "its fence run" "$(cat "$CALLS.pid")"
ok "a check nobody asks for ends, and its fence run with it"

# The pure doors of scripts/check, each on the input that once read wrong.
is "the doors read what the tools say" "$(cd "$HERE" && python3 -B - 2>&1 <<'PY'
"""The pure doors of scripts/check, each on the input that once read wrong: one line a case."""
import json, os, subprocess, sys, tempfile

sys.path.insert(0, "scripts/check")
import base, change, checks, gate, gotest, keep, plan, reds, shell

said = gotest.Output("""=== RUN   TestA
    a_test.go:3: first
--- FAIL: TestA (0.00s)
panic: boom
goroutine 1 [running]:
=== RUN   TestB
    b_test.go:7: second
--- FAIL: TestB (0.00s)
""", "pfm/x")
print("after a panic the next run's words:", [row["at"] for row in said.failures if row["at"]])

body = "func TestOne(t *testing.T) {\n\tif err := f(); err != nil { t.Fatal(err) }\n\tmore()\n}\nfunc TestTwo(t *testing.T) { t.Skip() }\n"
print("a one-line brace inside a test:", [text.count("\n") for text in plan.go_bodies(body).values()])

print("a second red without a frame:", [row["at"] for row in shell.places(
    "FAIL one\n" + "  File \"x/a.py\", line 3\n" + "FAIL two\n", "label")])

print("base words:", base.same(["got 3"], ["got 4"]).split(":")[0], "|",
      base.same(["waited 1.5s on pid 41"], ["waited 2s on pid 977"]), "|", base.same([], ["x"]).split(":")[0])


class Listed(gotest.Packages):
    def list(self, *flags):
        return 0, "m/a\t\t\nm/b\tm/a\t\nm/c\tm/b\t\nm/d\t\tm/c\nm/e\tm/d\t\n", ""


print("importers:", Listed().importers("m", ["pfm/a"])[0])

real = shell.run
shell.run = lambda *a, **k: (1, "a/x.go:1 one\nCHECK C1 FAIL first\na/y.go:2 two\nCHECK C2 FAIL second\nFIX mend\n", "")
job = {"files": []}
print("arch rows:", [(row["at"], row.get("fix", "")) for row in checks.arch(job)["found"]])
shell.run = real

keep.Kept.look = lambda self: setattr(self, "rules", "") or setattr(self, "everything", "")  # no repository in the fence
with tempfile.TemporaryDirectory() as temp:
    kept = keep.Kept(shell.ROOT, temp)
    with open(kept.path({"label": "x"}), "w", encoding="utf-8") as out:
        out.write("null")
    print("a kept file of the wrong shape:", kept.find({"label": "x"}))
    with open(os.path.join(temp, "gate.json"), "w", encoding="utf-8") as out:
        json.dump({"format": gate.FORMAT, "green": {"s": [{}]}, "proof": {}, "names": {}, "seconds": {}}, out)
    store = gate.Store(temp)
    print("a kept row lacking fields:", store.row["green"], bool(store.said))
    open(os.path.join(temp, "word"), "w").close()
    print("a folder that is no repository shows its files:", len(change.state(temp, "p")) > 2)
    print("a red step with no log:", reds.of(temp, ["templates.gate-tests"]))
PY
)" "$(cat <<'WANT'
after a panic the next run's words: ['pfm/x/a_test.go:3', 'pfm/x/b_test.go:7']
a one-line brace inside a test: [3, 0]
a second red without a frame: ['x/a.py:3', 'label']
base words: red on the base too, but there it says | red on the base too | not compared with the base
importers: ['pfm/a', 'pfm/b', 'pfm/c', 'pfm/d']
arch rows: [('', ''), ('pfm/a/x.go:1', ''), ('', 'mend'), ('pfm/a/y.go:2', '')]
a kept file of the wrong shape: None
a kept row lacking fields: {} True
a folder that is no repository shows its files: True
a red step with no log: ([], ['templates.gate-tests'])
WANT
)"

shtest_end
