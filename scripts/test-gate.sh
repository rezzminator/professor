#!/usr/bin/env bash
# The full gate as .claude/scripts/test.sh --full follows it (scripts/check/gate.py), over a fixture
# repository whose dev.sh runs a gate of small steps through the real step runner (infra/fence/steps.sh).
# Which steps' verdicts stand after an edit and which run again, for each kind of key; a red never kept; an
# edit while the gate runs; a step and a gate that never end. The view itself is tracked-view_test.sh's.
#   bash scripts/test-gate.sh   (in the fence or on a GitHub-hosted runner, exit 2 anywhere else)
# BROKEN STATE: a follower that never answers is the wait door's hung-only limit, a red naming the wait.
set -euo pipefail
HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
SHTEST_TAG=test-gate
# shellcheck source=scripts/shtest.sh
source "$HERE/scripts/shtest.sh"
shtest_unset_gate_env
shtest_isolate_host
# shellcheck source=scripts/platform.sh
source "$HERE/scripts/platform.sh"
platform_in_fence || { echo 'test-gate: runs in the fence only: .claude/scripts/test.sh scripts/test-gate.sh' >&2; exit 2; }
# The fixture's dev.sh and the runs on the base's tree (scripts/check/base.py) each take a mount namespace.
shtest_as_root "${BASH_SOURCE[0]}" "$@"

L="$T/tgate$$"; CALLS="$T/calls"; HOLD="$T/hold.fifo"
S="/tmp/${L##*/}" # the fixture repository's scratch folder
shtest_clean_also "$S"
mkfifo "$HOLD"
: >"$CALLS"
put() { mkdir -p "$(dirname "$L/$1")"; printf '%s\n' "${@:2}" >"$L/$1"; } # put <path> <line>...
mkdir -p "$L/.claude/scripts" "$L/scripts" "$L/infra/fence/tests" "$L/pfm/scripts"
cp -R "$HERE/scripts/check" "$L/scripts/check"
cp "$HERE/scripts/platform.sh" "$L/scripts/"
cp "$HERE/.claude/scripts/test.sh" "$HERE/.claude/scripts/unit-path.sh" "$L/.claude/scripts/"
cp "$HERE"/infra/fence/{steps,stepprof,shared,mkdir-lock}.sh "$L/infra/fence/"
put scripts/check-codex-markers.mjs 'export {}'
put .gitignore /tmp/
put .rumdl.toml '[global]' 'cache-dir = "tmp/rumdl"' # as here: a cache beside the files would move the tree
put pfm/go.mod 'module example.test/pfm'
put pfm/scripts/a_test.sh '# a suite'
put infra/fence/tests/b_test.sh '# another'
put src/code.txt code
put src/code_test.txt test
put docs/word.txt word
put loose.txt loose
put infra/fence/gate-blind.tsv '# {step}	{view}	{git}	{blind paths}' \
  'fix\.code	whole	nogit	docs loose.txt src/*_test.txt pfm infra/fence/tests' 'fix\.git	whole	git	src docs loose.txt plugins'
# Each step says that it ran and what it saw; `held` waits for the test, `red` is red on a word in its file.
# shellcheck disable=SC2016 # literal: the fixture scripts expand their own words
put gate.sh '#!/usr/bin/env bash' 'set -uo pipefail' 'REPO_ROOT=$PWD' \
  'source infra/fence/steps.sh' \
  'checks_gate_view() { shift; "$@"; }' \
  'fail_step() { echo "  FAIL  $*"; FAILURES=$((FAILURES + 1)); }' \
  'code() { echo "ran code $(cat src/code.txt)" >>"$CALLS"; [ "$(cat src/code.txt)" != broken ] || fail_step "code is broken"; }' \
  'git_() { echo "ran git" >>"$CALLS"; }' \
  'whole() { echo "ran whole" >>"$CALLS"; if [ -e "$HOLDS" ]; then echo held >>"$CALLS"; : >"$HOLDS.held"; read -r _ <"$HOLD"; fi; }' \
  'mkdir -p "$RUNS"; run="$(mktemp -d "$RUNS/run.XXXXXX")"' \
  '[ ! -e "$HOLDS.before" ] || read -r _ <"$HOLD"' \
  'steps_reset; steps_add fix.code code; steps_add fix.git git_; steps_add fix.whole whole' \
  'suite() { bash pfm/scripts/a_test.sh || fail_step "a_test.sh is red"; }' \
  'proof() {' \
  '  echo "proof [${PFM_FENCE_GATE_PROOF_KEPT//github.com\/rezzminator\/professor\/pfm\/}]" >>"$CALLS"' \
  '  cp -R "$HOLDS.proof" "$run/unit-proof"; fail_step "d is red"' \
  '  if [ -e "$HOLDS.edit" ]; then rm "$HOLDS.edit"; echo edited >>docs/read.txt; fi' '}' \
  '[ ! -e "$HOLDS.proof" ] || steps_add pfm.unit-proof proof' \
  '[ ! -e "$HOLDS.suite" ] || steps_add pfm.self.a suite' \
  'if steps_run "$run"; then rc=0; else rc=1; fi' \
  '[ ! -e "$HOLDS.budget" ] || { printf "BUDGET\tERROR\t1\n" >>"$run/gate.tsv"; rc=1; }' \
  'echo "EGRESS ${EGRESS:-PASS} 0 DNS queries"' \
  'if [ "$rc" = 0 ]; then echo "all steps passed."; else echo "1 step(s) failed or could not run."; fi' \
  '[ "${EGRESS:-PASS}" = PASS ] || rc=1' '[ ! -e "$HOLDS.untimed" ] || rm "$run/gate.tsv"' 'exit "${EXITS:-$rc}"'
# shellcheck disable=SC2016 # as above
put .claude/scripts/dev.sh '#!/usr/bin/env bash' 'echo "dev.sh $*" >>"$CALLS"; echo $$ >"$CALLS.pid"' \
  'cd "$(dirname "$0")/../.."' '[ "$2" != gate ] || [ ! -e "$HOLDS.dead" ] || { echo noise; echo "scripts/platform.sh: line 3: syntax error near unexpected token"; exit 2; }' \
  '[ "$2" != gate ] || exec bash gate.sh' \
  'PFM_DEV_FENCE=1 exec unshare --mount bash -c "${*:3}"'
chmod +x "$L/.claude/scripts/dev.sh"
g() { git -C "$L" -c user.name=t -c user.email=t@t "$@"; }
g init -q -b develop; g add -A; g commit -qm base; g switch -qc work
# The entry point runs python3 -B, which would compile scripts/check anew in each of the many runs below: the
# fixture holds it compiled, hidden from git so no tree the check reads changes.
echo '__pycache__/' >>"$L/.git/info/exclude"; python3 -m compileall -q "$L/scripts/check" || exit 2
L="$(cd "$L" && pwd -P)"
export CALLS HOLD HOLDS="$T/holds" RUNS="$T/runs"

full() { # full <arg>...: ANSWER, RC, and RAN the steps this call ran
  : >"$CALLS"
  ANSWER="$(cd "$L" && env -u PFM_DEV_FENCE -u PFM_DEV_REPO_GIT_DIR -u PFM_DEV_REPO_WORK_TREE -u PFM_FENCE_NET \
    -u PFM_TEST_TIMING_DIR -u PFM_TEST_ARTIFACT_DIR PFM_CHECK_LOAD=0 .claude/scripts/test.sh --full "$@" 2>&1)" && RC=0 || RC=$?
  RAN="$(sed -n 's/^ran \([a-z]*\).*/\1/p' "$CALLS" | sort | paste -sd' ' -)"
}
is() { if [ "$2" = "$3" ]; then ok "$1"; else bad "$1" "got:  $2" "want: $3" "$ANSWER"; fi; } # is <name> <got> <want>
like() { if grep -qxE -- "$2" <<<"$ANSWER"; then ok "$1"; else bad "$1" "no answer line like: $2" "$ANSWER"; fi; }
# A hold ends on what the run has reached, never on the clock: the held step, and the step named, ended.
reach() { # reach [<step that has ended>]
  shtest_wait_until "the held step" test -e "$HOLDS.held"
  [ -z "${1:-}" ] || shtest_wait_until "$1 ended" grep -qs "\"step\": \"$1\", \"ended\"" "$S/test/tgate$$"-*/full/events.jsonl
  : >"$T/reached"
}
full_held() { rm -f "$HOLDS.held" "$T/reached"; reach "$@" & PFM_CHECK_HOLD_UNTIL="$T/reached" full --hold 1; wait "$!"; }
gates() { grep -c '^dev.sh iso gate' "$CALLS" || true; }
verdict() { like "$1" "VERDICT $2 · $3 of 3 gate steps kept · [0-9.]+ s · the full gate"; } # verdict <name> <word> <kept>

full
is "the first gate runs every step" "$RC $RAN" "0 code git whole"
verdict "and keeps none" PASS 0
is "the passing answer is two lines" "$(wc -l <<<"$ANSWER" | tr -d ' ')" 2
full
is "typed again nothing runs, the gate is not even started" "$RC $RAN $(grep -c '^dev' "$CALLS")" "0  0"
verdict "and the answer counts what is kept" PASS 3

# One store for every worktree of the repository.
MAIN="$L"; A="$T/a"; B="$T/b"
g worktree add -q --detach "$A"; g worktree add -q --detach "$B"
L="$A" full
is "a linked worktree keeps the main checkout's step that sees no repository" "$RC $RAN" "0 git whole"
L="$B" full
is "a second worktree keeps the first one's verdicts, the gate not started" "$RC $RAN $(gates)" "0  0"
echo x >>"$B/src/code.txt"; L="$B" full
is "one byte a step reads differing runs it there" "$RC $RAN" "0 code whole"
L="$A" full
is "while the first worktree's verdicts stay" "$RC $RAN" "0 "
g -C "$B" checkout -q src/code.txt; L="$B" full
is "a break put back keeps the older green" "$RC $RAN" "0 "
PFM_SESSION_WORD=1 full
is "a variable the fence never reads keeps the verdicts" "$RC $RAN" "0 "
g worktree remove --force "$A"; g worktree remove --force "$B"; L="$MAIN"

# The store itself: two saves over one load, the age and the count of what is kept.
STORE="$(cd "$L" && python3 -B - "$T/store" 2>&1 <<'PY'
import sys
sys.path.insert(0, "scripts/check")
import gate
def row(key, when): return {"key": key, "at": "00:00", "when": when}
one, two = gate.Store(sys.argv[1]), gate.Store(sys.argv[1])
now = 4000000000  # a stamp no age rule reaches; 0 is one it always does
one.save({"a": ("1", row("1", now))}, {}, {}, {})
two.save({"b": ("1", row("1", now))}, {}, {}, {})
print(sorted(gate.Store(sys.argv[1]).row["green"]))
for number in range(2, 9):
    one.save({"a": (str(number), row(str(number), now))}, {}, {}, {})
one.save({"b": ("1", None), "c": ("1", row("1", 0))}, {}, {}, {})
print({step: [kept["key"] for kept in rows] for step, rows in gate.Store(sys.argv[1]).row["green"].items()})
PY
)"
is "two saves keep both; six keys a step, the newest; a red key and an old row leave" "$STORE" \
  "$(printf "%s\n%s" "['a', 'b']" "{'a': ['3', '4', '5', '6', '7', '8']}")"
for n in $(seq 1 24); do
  (cd "$L" && python3 -B -c 'import sys; sys.path.insert(0, "scripts/check"); import gate
gate.Store(sys.argv[1]).save({sys.argv[2]: ("k", {"key": "k", "at": "00:00", "when": 4000000000})}, {}, {}, {})' "$T/many" "s$n") &
done
wait
is "24 saves at once lose none" "$(python3 -B -c 'import json,sys; print(len(json.load(open(sys.argv[1]))["green"]))' "$T/many/gate.json" 2>&1)" 24

# The kinds of key, each input changed on its own: what runs again, the rest kept.
echo more >>"$L/src/code.txt"; full
is "an edit runs the step that sees it and the one that stands on everything" "$RC $RAN" "0 code whole"
verdict "and keeps the step blind to it" PASS 1
echo more >>"$L/src/code_test.txt"; full
is "a file a pattern blinds both to runs only the step that stands on everything" "$RC $RAN" "0 whole"
chmod +x "$L/src/code.txt"; full
is "a mode is read too" "$RC $RAN" "0 code whole"
echo more >"$L/src/new.txt"; full
is "so is a new file beside" "$RC $RAN" "0 code whole"
g add -A; g commit -qm more; full
is "a commit of the same bytes moves the steps that read git" "$RC $RAN" "0 git whole"
for ref in refs/tags/v1 refs/remotes/origin/main; do
  g update-ref $ref HEAD; full
  is "so does $ref" "$RC $RAN" "0 git whole"
done
g update-ref refs/heads/other HEAD; g update-ref refs/heads/develop HEAD; full
is "another flight's branch and a moved develop move nothing" "$RC $RAN" "0 "
g update-ref refs/heads/develop HEAD~1
echo '# more' >>"$L/pfm/scripts/a_test.sh"; full
is "a suite the gate registers counts where it is seen" "$RC $RAN" "0 git whole"
echo '# new' >"$L/pfm/scripts/c_test.sh"; full
is "a new suite is a new step: the gate is asked, its own steps kept" "$RC $RAN $(gates)" "0 git whole 1"
git init -q "$L/plugins/x"; put plugins/x/word.txt one
in_plugin() { git -C "$L/plugins/x" -c user.name=t -c user.email=t@t "$@"; }
in_plugin add -A; in_plugin commit -qm one; g -c advice.addEmbeddedRepo=false add plugins/x; full
is "a new plugin is read by its bytes and by its pin" "$RC $RAN" "0 code git whole"
echo two >"$L/plugins/x/word.txt"; full
is "an edit in a plugin runs the steps that see it" "$RC $RAN" "0 code whole"
in_plugin commit -qam two; full
is "so does its commit" "$RC $RAN" "0 code whole"
for f in infra/fence/gate-blind.tsv infra/fence/steps.sh scripts/check/tree.py pfm/go.mod; do
  echo '# a word' >>"$L/$f"; full
  is "a changed $f keeps no verdict" "$RC $RAN" "0 code git whole"
done
PFM_FENCE_CPUS=5 full
is "a fence knob keeps no verdict" "$RC $RAN" "0 code git whole"

# The scripts that choose the files a step judges are in that step's key, by this repository's own table.
is "the steps that check changed files see the scripts that choose them" "$(cd "$HERE" && python3 -B - 2>&1 <<'PY'
import os, sys
sys.path.insert(0, "scripts/check")
import blind
for step, *paths in (("pfm.fmt-check", "pfm/scripts/fmt-check.sh", "scripts/platform.sh"), ("pfm.lint-new", "pfm/scripts/lint-pkgs.sh")):
    row = blind.row_of(blind.table("."), step)
    print(step, row.git, *("hidden" if row.hides(path) else "seen" if os.path.exists(path) else "gone" for path in paths))
PY
)" "$(printf '%s\n' 'pfm.fmt-check nogit seen seen' 'pfm.lint-new git seen')"

# A red, and a run nobody can trust.
echo broken >"$L/src/code.txt"; full
is "a red step is red with the gate's code, the step blind to it kept" "$RC $RAN" "1 code whole"
like "named with its words" "  fix.code: FAIL  code is broken"
full
is "a red is never kept: it runs again, alone" "$RC $RAN" "1 code"
verdict "beside the kept green ones" "FAIL 1 red" 2
echo fine >"$L/src/code.txt"; full
is "its fix runs it, and what stands on everything" "$RC $RAN" "0 code whole"
echo finer >"$L/src/code.txt"; EGRESS=FAIL full
is "a gate whose network was not proven is red" "$RC" 1
full
is "and keeps nothing of its run" "$RC $RAN" "0 code whole"
echo fineness >"$L/src/code.txt"; EXITS=7 full
is "a failing exit after a passing close is red, with that exit" "$RC" 7
full
is "and none of its greens stands" "$RC $RAN" "0 code whole"
echo finery >"$L/src/code.txt"; : >"$HOLDS.untimed"; full; rm "$HOLDS.untimed"; full
is "a run whose timing table cannot be read keeps nothing" "$RC $RAN" "0 code whole"
echo finest >"$L/src/code.txt"; : >"$HOLDS.budget"; full
is "a red no step explains is red" "$RC" 1
rm "$HOLDS.budget"; full
is "and keeps nothing either" "$RC $RAN" "0 code whole"
echo broken >"$L/src/code.txt"; echo budget >"$L/docs/word.txt"; : >"$HOLDS.budget"; full; rm "$HOLDS.budget"; full
is "nor does a run whose budget could not be judged, its red step aside" "$RC $RAN" "1 code whole"

# Edits while the gate runs.
held() { [ "$(grep -c '^held' "$CALLS")" = "$1" ]; }
echo 1 >"$L/src/code.txt"; : >"$HOLDS"; full_held fix.code
is "a gate past the hold exits 3" "$RC" 3
like "it names the step that runs, with its age" 'still running: fix\.whole [0-9]+ s'
like "and how far it is" 'RUNNING after [0-9]+ s, no red so far · 1 of 2 gate steps done, 1 kept · the full gate'
rm "$HOLDS"; echo 2 >"$L/docs/word.txt"
echo go >"$HOLD"
full
is "an edit the running gate cannot stand on is judged for the tree as it is" "$RC $RAN" "0 whole"
like "and the answer says which steps saw both trees" '.*files changed while the gate ran, so these ran again: fix\.whole'
verdict "the step blind to the edit kept from the run before it" PASS 2
: >"$HOLDS"; echo 3 >"$L/docs/word.txt"; full_held
is "a gate held on a step the next edit makes worthless" "$RC" 3
rm "$HOLDS"; echo 4 >"$L/src/code.txt"; full
is "is not waited for: the step is stopped, and the verdict is the present tree's" "$RC $RAN" "0 code whole"
: >"$HOLDS"; echo 5 >"$L/docs/word.txt"; full_held
is "an edit taken back while a step runs" "$RC" 3
cp "$L/loose.txt" "$T/loose"; echo changed >"$L/loose.txt"; cp "$T/loose" "$L/loose.txt"
rm "$HOLDS"; echo go >"$HOLD"
full
is "is no verdict: the step runs again" "$RC $RAN" "0 whole"
like "and still counts as seen by it" '.*files changed while the gate ran, so these ran again: fix\.whole'

# What never ends.
: >"$HOLDS"; echo 6 >"$L/docs/word.txt"; PFM_CHECK_HANG_S=1 full
is "a step that never ends is a red" "$RC" 1
like "with its name" '  /.*/steps/fix\.whole\.hang/tree\.txt  fix\.whole never ended: stopped after [0-9]+ s'
rm "$HOLDS"; full
is "and is not kept" "$RC $RAN" "0 whole"
: >"$HOLDS.before"; echo 7 >"$L/docs/word.txt"; PFM_CHECK_HANG_S=1 full
like "a gate that hangs outside its steps is named as that" '  the gate never ended: silent for [0-9]+ s before its first step'
is "red, and its run ended" "$RC" 1
shtest_wait_gone "the hung gate" "$(cat "$CALLS.pid")"
rm "$HOLDS.before"

# A gate's reds against the base: a suite runs again there, a step that is none is named.
: >"$HOLDS.suite"; put pfm/scripts/a_test.sh '# a suite' 'echo "FAIL  the suite broke"; exit 1'; echo broken >"$L/src/code.txt"; full
is "a red suite and a red step are red" "$RC" 1
like "both counted" "VERDICT FAIL 2 red · 0 of 4 gate steps kept · [0-9.]+ s · the full gate"
like "the suite's red is compared with the base" "  green on the base \($(g rev-parse --short=12 develop)\): pfm\.self\.a"
like "the step that cannot run alone is named" 'not covered: .*not run again on the base: fix\.code'
rm "$HOLDS.suite"

# pfm.unit-proof's Go packages, each on what it read: a passes and reads docs/read.txt, f passes and is built
# of g, d is red in one of its two runs, b skips a test, c read a path without a name, e reached outside, g was
# killed before its verdict. The proof's own programs are listed as the gate lists them.
M=github.com/rezzminator/professor/pfm; P="$HOLDS.proof"; mkdir -p "$P/reads" "$P/reach"
for p in a b c d e f g; do
  put "pfm/$p/$p.go" "package $p"
  printf '{"ImportPath": "%s", "Dir": "/seen/pfm/%s"}\n' "$M/$p" "$p" >>"$P/built.json"
  printf '{"ImportPath": "%s.test", "Deps": ["%s"%s]}\n' "$M/$p" "$M/$p" "$([ $p != f ] || echo ", \"$M/g\"")" >>"$P/built.json"
  [ $p != b ] || echo "{\"Action\":\"skip\",\"Package\":\"$M/b\",\"Test\":\"TestB\"}" >>"$P/tests.json"
  [ $p != d ] || echo "{\"Action\":\"fail\",\"Package\":\"$M/d\"}" >>"$P/tests.json"
  [ $p = g ] || echo "{\"Action\":\"pass\",\"Package\":\"$M/$p\"}" >>"$P/tests.json"
  echo "pfm/$p/$p.go" >"$P/reads/$p.tsv"; : >"$P/reach/$p.tsv"
done
for p in internal/testjail/unitproof scripts/jailtests; do
  put "pfm/$p/main.go" 'package main'
  printf '{"ImportPath": "%s", "Dir": "/seen/pfm/%s"}\n{"ImportPath": "%s.test", "Deps": ["%s"]}\n' "$M/$p" "$p" "$M/$p" "$M/$p" >>"$P/built.json"
done
printf '%s\n' docs/read.txt docs/none.txt >>"$P/reads/a.tsv"; echo '?' >>"$P/reads/c.tsv"; echo exec >"$P/reach/e.tsv"
put docs/read.txt read
proofs() { full; is "$1" "$(grep '^proof' "$CALLS" | paste -sd' ' -)" "$2"; } # proofs <name> <what each run was told is kept>
proofs "the first proof keeps no package" 'proof []'
echo 8 >"$L/docs/word.txt"
proofs "then those that passed whole, named and inside, and never the red one" 'proof [a f]'
cp "$L/docs/read.txt" "$T/read"; echo more >>"$L/docs/read.txt"; proofs "a file a package read runs it again" 'proof [f]'
cp "$T/read" "$L/docs/read.txt"; proofs "put back, its older verdict stands" 'proof [a f]'
echo more >>"$L/docs/read.txt"
echo here >"$L/docs/none.txt"; proofs "one it looked for in vain as well" 'proof [f]'
echo '// more' >>"$L/pfm/a/a.go"; proofs "its own source as well" 'proof [f]'
echo '// more' >>"$L/pfm/g/g.go"; proofs "the source of a package it is built of as well" 'proof [a]'
for p in internal/testjail/unitproof scripts/jailtests; do
  echo '// more' >>"$L/pfm/$p/main.go"; proofs "the source of $p, which judges them, runs them all" 'proof []'
done
echo '# more' >>"$L/.gitignore"; proofs "what judges them runs them all" 'proof []'
echo '// again' >>"$L/pfm/a/a.go"; : >"$HOLDS.edit"
proofs "one whose file changed while it ran is not kept for the run after" 'proof [f] proof [f]'
rm -r "$P"

# A dev.sh that ends before any step: the answer carries its own words.
echo fine >"$L/src/code.txt"
: >"$HOLDS.dead"; echo dead >"$L/docs/word.txt"; full
like "a dev.sh that died is named with its exit" '  .*docker not found|  dev\.sh iso gate exited 2 before a verdict.*'
like "and with the error line it printed" '  scripts/platform\.sh: line 3: syntax error near unexpected token'
rm "$HOLDS.dead"; full

# A store that cannot be read keeps nothing, and says so.
for said in '{' '{"green": {}}'; do
  for f in "$S/test/tgate$$"-*/kept/gate.json; do printf '%s' "$said" >"$f"; done
  full
  is "a store holding $said runs everything" "$RC $RAN" "0 code git whole"
  like "and says it in one line" '.*kept gate verdicts at .*gate\.json cannot be read, so none is kept.*'
done

# The static checks no gate step runs, over the branch's changed files.
printf 'no heading\n' >"$L/docs/bad.md"; full
is "a Markdown finding beside a green gate is red" "$RC" 1
like "under its check" 'CHECK FAIL rumdl'
like "with its place" '  docs/bad\.md:1  \[MD041\].*'
printf '# Title\n\n\n\ntext\n' >"$L/docs/bad.md"; full
is "what the formatter can fix is written, never a red" "$RC $(wc -l <"$L/docs/bad.md" | tr -d ' ')" "0 3"
like "and named" '.*formatted in place: docs/bad\.md.*'
full
is "typed again nothing runs" "$RC $(grep -c '^dev' "$CALLS")" "0 0"
like "the checks kept like a narrow run's" '.*kept from [0-9:]+: .*rumdl.*'

shtest_end
