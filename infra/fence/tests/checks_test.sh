#!/usr/bin/env bash
set -uo pipefail
SHTEST_TAG=checks-test
source "$(dirname -- "${BASH_SOURCE[0]}")/../../../scripts/shtest.sh"
SUT="${CHECKS_SUT:-$(dirname -- "${BASH_SOURCE[0]}")/../checks.sh}"
source "$SUT"

REPO_ROOT="$(cd "$(dirname -- "${BASH_SOURCE[0]}")/../../.." && pwd)"
TMP_BASE="$T"
FAILURES=0

# A fence scratch directory disappears after the call. Every unregistered token
# must remain in the retained output, including those outside the top ten.
mkdir -p "$T/placeholder-fixture/templates" "$T/placeholder-fixture/docs" "$T/placeholder-tmp"
printf '{KNOWN}\n' > "$T/placeholder-fixture/docs/PLACEHOLDERS.md"
printf '{UNREGISTERED_%02d}\n' {1..12} > "$T/placeholder-fixture/templates/example.md"
(
  cd "$T/placeholder-fixture" || exit 1
  export PFM_DEV_FENCE=1 TMPDIR="$T/placeholder-tmp"
  head_() { :; }
  fail_step() { printf 'FAIL %s\n' "$*"; }
  info() { printf '%s\n' "$*"; }
  checks_templates_placeholders
) > "$T/placeholder-report" 2>&1
rm -rf "$T/placeholder-tmp"
missing=0
for token in $(printf '{UNREGISTERED_%02d}\n' {1..12}); do
  grep -Fq "$token" "$T/placeholder-report" || missing=$((missing + 1))
done
if [ "$missing" = 0 ] && grep -q '^FAIL 12 of 12' "$T/placeholder-report"; then
  ok 'all placeholder failures survive scratch cleanup in retained output'
else
  bad 'complete placeholder diagnostics after scratch cleanup' "missing $missing tokens" "$(cat "$T/placeholder-report")"
fi

shtest_unset_gate_env # run nested under the gate's own stepprof wrapper, the suite starts from none of its knobs
fence_config_values || exit 1
# Optional scheduler knobs must remain absent so the default step bound applies.
unset STEPS_BOUND_S STEPS_JOBS
cat > "$T/budgets.yml" <<'YAML'
tolerance: 1.25
fail_factor: 2
gate:
  all: unpinned
  pfm: 10
YAML

if out="$(gate_budget_verdict all 7.1 "$T/budgets.yml")" &&
  [ "$out" = 'budget: gate(all) unpinned — recorded, not judged: 8s' ]; then
  ok 'unpinned budget records rounded-up wall without judging'
else bad 'unpinned budget' "$out"; fi
if ! out="$(gate_budget_verdict templates 2 "$T/budgets.yml")" &&
  [[ "$out" == *'UNBUDGETED'* ]]; then
  ok 'missing target budget is red'
else bad 'missing budget' "$out"; fi
if out="$(gate_budget_verdict pfm 18 "$T/budgets.yml")" &&
  [[ "$out" == 'budget: ⚠ gate(pfm) — 18s over limit 12s; fail limit 24s (budget 10s ×1.25 ×2)' ]]; then
  ok 'wall at 1.5 times limit warns and passes'
else bad 'warning tier' "$out"; fi
if out="$(gate_budget_verdict pfm 25.2 "$T/budgets.yml")" &&
  [[ "$out" == 'budget: ⚠ gate(pfm) — 26s over the fail limit 24s (limit 12s ×2)' ]]; then
  ok 'wall at 2.1 times limit warns past the fail limit, rounded up, and passes'
else bad 'past the fail limit' "$out"; fi
if out="$(gate_budget_verdict pfm 12 "$T/budgets.yml")" &&
  [[ "$out" == *'12s within 12s (budget 10s ×1.25)'* ]]; then
  ok 'pinned budget accepts wall at tolerance'
else bad 'pinned within budget' "$out"; fi
if ! out="$(gate_budget_verdict pfm 1 "$T/no-budget.yml")" &&
  [[ "$out" == *"$T/no-budget.yml"* ]]; then
  ok 'unreadable budget names its path and is red'
else bad 'unreadable budget' "$out"; fi
if ! out="$(gate_budget_verdict pfm '' "$T/budgets.yml")" &&
  [[ "$out" == *'✗ gate(pfm) — no wall time read (got nothing); the gate table is missing or has no STEPS row'* ]]; then
  ok 'an unread wall is red, never 0s within budget, and names the STEPS row'
else bad 'unread wall' "$out"; fi

printf 'tolerance: abc\ngate:\n  pfm: 10\n' > "$T/bad-tolerance.yml"
if ! out="$(gate_budget_verdict pfm 1 "$T/bad-tolerance.yml")" &&
  [[ "$out" == *"invalid tolerance abc in $T/bad-tolerance.yml"* ]]; then
  ok 'a non-numeric tolerance is named, never judged as a limit of 0'
else bad 'invalid tolerance' "$out"; fi
printf 'tolerance: 1.25\ngate:\n  pfm: 10\n' > "$T/no-fail-factor.yml"
if ! out="$(gate_budget_verdict pfm 1 "$T/no-fail-factor.yml")" &&
  [[ "$out" == *"✗ gate(pfm) — no fail_factor in $T/no-fail-factor.yml"* ]]; then
  ok 'missing fail_factor is named and red'
else bad 'missing fail_factor' "$out"; fi
printf 'tolerance: 1.25\nfail_factor: abc\ngate:\n  pfm: 10\n' > "$T/bad-fail-factor.yml"
if ! out="$(gate_budget_verdict pfm 1 "$T/bad-fail-factor.yml")" &&
  [[ "$out" == *"✗ gate(pfm) — invalid fail_factor abc in $T/bad-fail-factor.yml"* ]]; then
  ok 'invalid fail_factor is named and red'
else bad 'invalid fail_factor' "$out"; fi

# BUDGET_VERDICT is a global of the call, so these run in this shell, not in $( ).
verdict_case() { # verdict_case <expected> <target> <wall> <budget file>
  local want="$1" got
  BUDGET_VERDICT=stale
  gate_budget_verdict "$2" "$3" "$4" >/dev/null; got="$BUDGET_VERDICT"
  if [ "$got" = "$want" ]; then ok "BUDGET_VERDICT $want for target $2 wall '$3' ($(basename "$4"))"; else bad "BUDGET_VERDICT $want" "got $got"; fi
}
verdict_case PASS pfm 12 "$T/budgets.yml"
verdict_case WARN pfm 18 "$T/budgets.yml"
verdict_case WARN pfm 25.2 "$T/budgets.yml"
verdict_case UNPINNED all 7.1 "$T/budgets.yml"
verdict_case ERROR pfm 1 "$T/no-budget.yml"
verdict_case ERROR pfm '' "$T/budgets.yml"
verdict_case ERROR templates 2 "$T/budgets.yml"
verdict_case ERROR pfm 1 "$T/bad-tolerance.yml"
verdict_case ERROR pfm 1 "$T/no-fail-factor.yml"
verdict_case ERROR pfm 1 "$T/bad-fail-factor.yml"
printf 'tolerance: 1.25\nfail_factor: 2\ngate:\n  pfm: abc\n' > "$T/bad-value.yml"
verdict_case ERROR pfm 1 "$T/bad-value.yml"

# attr_case <expected verdict> <expected rc> <wall> <word> <evidence> <expected line>: the 4th
# argument is test-contention.sh's `<WORD><TAB><evidence>` line; run in this shell for BUDGET_VERDICT.
attr_case() {
  local out rc
  BUDGET_VERDICT=stale
  gate_budget_verdict pfm "$3" "$T/budgets.yml" "$4"$'\t'"$5" >"$T/attr.out"; rc=$?
  out="$(cat "$T/attr.out")"
  if [ "$BUDGET_VERDICT" = "$1" ] && [ "$rc" = "$2" ] && [ "$out" = "$6" ]; then
    ok "attribution $4 at wall $3: BUDGET_VERDICT $1, rc $2, line as pinned"
  else bad "attribution $4 at wall $3" "verdict $BUDGET_VERDICT rc $rc" "$out"; fi
}
attr_case PASS 0 12 CODE 'spin ×1.0 (< ×1.5)' 'budget: ✓ gate(pfm) — 12s within 12s (budget 10s ×1.25)'
attr_case WARN 0 18 CODE 'tick-deficit -1% (≤ -5%)' \
  'budget: ⚠ gate(pfm) — 18s over limit 12s; fail limit 24s (budget 10s ×1.25 ×2) · attribution CODE (tick-deficit -1% (≤ -5%))'
attr_case WARN 0 25.2 CONTENTION 'cpu-psi 40% (≥ 20%)' \
  'budget: ⚠ gate(pfm) — 26s over the fail limit 24s (limit 12s ×2) · attribution CONTENTION (cpu-psi 40% (≥ 20%))'
attr_case WARN 0 25.2 CODE 'spin ×1.0 (< ×1.5)' \
  'budget: ⚠ gate(pfm) — 26s over the fail limit 24s (limit 12s ×2) · attribution CODE (spin ×1.0 (< ×1.5))'
attr_case WARN 0 25.2 'not measured' 'judge failed: test-contention: malformed header' \
  'budget: ⚠ gate(pfm) — 26s over the fail limit 24s (limit 12s ×2) · attribution not measured (judge failed: test-contention: malformed header)'

need_tool() { return 0; }
timing_run_dir() { mkdir -p "$1"; mktemp -d "$1/run.XXXXXX"; }
steps_reset() { : > "$T/registered"; : > "$T/heavy"; : > "$T/bounds"; }
steps_add() { printf '%s\n' "$1" >> "$T/registered"; printf '%s\n' "$*" >> "$T/registered.args"; }
steps_add_heavy() { steps_add "$@"; printf '%s\n' "$1" >> "$T/heavy"; }
steps_set_bound() { printf '%s %s\n' "$(tail -n 1 "$T/registered")" "$1" >> "$T/bounds"; }
# Stub scripts log to $STUB_EVENTS; wait_event waits, through the wait door, for a line that starts
# with one of its arguments (fixed strings, each naming one run's own directory).
export STUB_EVENTS="$T/events"
event_seen() { # event_seen <prefix>...: a line of $STUB_EVENTS starts with one of them
  local p
  for p in "$@"; do
    awk -v p="$p" 'index($0, p) == 1 {found = 1; exit} END {exit !found}' "$STUB_EVENTS" 2>/dev/null && return 0
  done
  return 1
}
wait_event() { shtest_wait_until "an event line starting with: $*" event_seen "$@"; }
event_words() { cut -d' ' -f1 "$STUB_EVENTS" | paste -sd' ' -; }
steps_run() {
  if [ "$REPO_ROOT" = "$T/fx" ]; then # a fixture run's TERM to its sampler comes only after the sampler logged
    wait_event "sampler-start run --out $1/resources.tsv" "sampler-failed run --out $1/resources.tsv"
    printf 'steps\n' >> "$STUB_EVENTS"
  fi
  printf '%s\n' "${STEPS_BOUND_S:-unset}" > "$T/bound.seen"
  cp "$1/gate.meta" "$T/meta.during" 2>/dev/null
  printf 'step\tverdict\tseconds\n' > "$1/gate.tsv"
  [ "${STUB_NO_STEPS:-0}" = 1 ] || printf 'STEPS\tPASS\t%s\n' "${STUB_WALL:-0.1}" >> "$1/gate.tsv"
  return "${STUB_STEPS_RC:-0}"
}
steps_jobs() { printf '6\n'; }
steps_heavy_jobs() { printf '2\n'; }
repo_git() {
  case "$1" in
    rev-parse) printf 'abcdef012345\n' ;;
    status) printf ' M a\n?? b\n M c\n' ;;
  esac
}
# graph_order <target>: the registration groups in start order — the test steps (longest first), the
# pfm static checks, the template checks, the pfm then the fence self-test suites, the fixtures.
graph_order() {
  awk -v target="$1" '
    {
      if ($0=="pfm.unit-proof" || $0=="pfm.e2e" || $0=="pfm.unit" || $0=="pfm.race") group=1
      else if ($0 ~ /^templates\.fence\./) group=5
      else if ($0 ~ /^templates\./) group=3
      else if ($0 ~ /^pfm\.self\./) group=4
      else if ($0 ~ /^fixture\./) group=6
      else if ($0 ~ /^pfm\./) group=2
      else exit 1
      if (group<previous || (target=="pfm" && (group==3 || group==5)) || (target=="templates" && group!=3 && group!=5)) exit 1
      previous=group
    }
  ' "$T/registered"
}
static_names() { { grep -Ev '^(pfm\.(unit-proof|e2e|unit|race)|pfm\.self\..*|templates\.fence\..*|fixture\..*)$' "$T/registered" || true; } | sort | paste -sd, -; }
pfm_static='pfm.lint-new,pfm.fmt-check,pfm.vet,pfm.vet-darwin,pfm.arch'
templates_static='templates.clone,templates.leak,templates.plugin-logs,templates.plugin-lab,templates.placeholders,templates.scratch-paths,templates.descriptions,templates.mirrors,templates.generated-agents,templates.harness-prompts,templates.release-check,templates.refresh-scope,templates.prompt-conflicts,templates.plugin-workflows,templates.plugin-prompts,templates.plugin-install,templates.worktree-script,templates.dev-report,templates.format-md,templates.theme-glyphs,templates.shtest-clock,templates.test-tests,templates.gate-tests,templates.unit-path-tests,templates.engine-sync-action-tests,templates.install-ping-tests,templates.skill-tests,templates.pfm-python-tests'
heavy_names='pfm.e2e,pfm.fmt-check,pfm.lint-new,pfm.race,pfm.unit,pfm.unit-proof,pfm.vet,pfm.vet-darwin'
if gate_run all >"$T/all.out" &&
  [ "$(grep -c '^templates\.leak$' "$T/registered")" -eq 1 ] &&
  [ "$(grep -c '^templates\.mirrors$' "$T/registered")" -eq 1 ] &&
  [ "$(grep -c '^pfm\.unit$' "$T/registered")" -eq 1 ] &&
  [ "$(grep -c '^pfm\.e2e$' "$T/registered")" -eq 1 ] &&
  [ "$(grep -c '^templates\.fence\.' "$T/registered")" -eq "$(find "$REPO_ROOT/infra/fence/tests" -name '*_test.sh' | wc -l | tr -d ' ')" ] &&
  [ "$(sed -n '1,10p' "$T/registered" | paste -sd, -)" = 'pfm.unit-proof,pfm.e2e,pfm.unit,pfm.race,pfm.lint-new,pfm.fmt-check,pfm.vet,pfm.vet-darwin,pfm.arch,templates.mirrors' ] &&
  [ "$(static_names)" = "$(printf '%s' "$pfm_static,$templates_static" | tr ',' '\n' | sort | paste -sd, -)" ] &&
  [ "$(sort "$T/heavy" | paste -sd, -)" = "$heavy_names" ] &&
  [ -z "$(sort "$T/registered" | uniq -d)" ] && graph_order all; then
  ok 'all registers its longest steps first and each step once'
else bad 'all registration' "$(cat "$T/all.out")" "$(cat "$T/registered")"; fi

if PFM_TEST_TIMING_DIR="$T/real-pfm" gate_run pfm >"$T/pfm.out" &&
  [ "$(sed -n '1,9p' "$T/registered" | paste -sd, -)" = 'pfm.unit-proof,pfm.e2e,pfm.unit,pfm.race,pfm.lint-new,pfm.fmt-check,pfm.vet,pfm.vet-darwin,pfm.arch' ] &&
  [ "$(static_names)" = "$(printf '%s' "$pfm_static" | tr ',' '\n' | sort | paste -sd, -)" ] &&
  [ "$(sort "$T/heavy" | paste -sd, -)" = "$heavy_names" ] &&
  graph_order pfm; then
  ok 'pfm graph registers its test steps first, longest first'
else bad 'pfm graph' "$(cat "$T/registered")"; fi
real_run="$(ls -d "$T/real-pfm"/run.* | head -1)"
if grep -Fxq "pfm.e2e checks_pfm_e2e $REPO_ROOT/pfm $real_run" "$T/registered.args"; then
  ok 'pfm.e2e is the profiled e2e wrapper, given the pfm dir and the run dir'
else bad 'pfm.e2e registration' "$(grep '^pfm.e2e' "$T/registered.args")"; fi
if grep -Fxq "pfm.race checks_pfm_race $REPO_ROOT/pfm $real_run" "$T/registered.args"; then
  ok 'pfm.race is the race step, given the pfm dir and the run dir'
else bad 'pfm.race registration' "$(grep '^pfm.race' "$T/registered.args")"; fi
if [ -s "$real_run/profile.tsv" ] && [ -f "$real_run/profile/INDEX.txt" ] && grep -Fq "PROFILE index $real_run/profile/INDEX.txt" "$T/pfm.out"; then
  ok 'the real profile-report.sh summary prints its PROFILE block and writes profile.tsv and profile/INDEX.txt'
else bad 'real summary' "$(cat "$T/pfm.out")"; fi

if gate_run templates >"$T/templates.out" &&
  [ "$(sed -n '1p' "$T/registered")" = templates.mirrors ] &&
  [ "$(static_names)" = "$(printf '%s' "$templates_static" | tr ',' '\n' | sort | paste -sd, -)" ] &&
  [ -e "$T/heavy" ] && [ ! -s "$T/heavy" ] &&
  graph_order templates; then
  ok 'templates graph registers its checks, mirrors first, then its self-test suites'
else bad 'templates graph' "$(cat "$T/registered")"; fi
for n in test gate unit-path; do
  if grep -Fxq "templates.$n-tests checks_templates_unit_script $n" "$T/registered.args"; then
    ok "$n suite is registered with its own name"
  else bad "$n suite registration" "$(grep 'checks_templates_unit_script' "$T/registered.args")"; fi
done

if grep -Fxq "templates.plugin-logs checks_templates_plugin_logs" "$T/registered.args"; then
  ok 'plugin-logs self-test is a named gate step'
else bad 'plugin-logs gate registration' "$(cat "$T/registered.args")"; fi
if grep -Fxq "templates.plugin-lab checks_templates_plugin_lab" "$T/registered.args"; then
  ok 'plugin-lab self-tests are a named gate step'
else bad 'plugin-lab gate registration' "$(cat "$T/registered.args")"; fi

# Drive gate_run's actual discovery through the real step registry, stopping at
# its metadata boundary so no registered test, sampler or static command runs.
registry_probe() (
  local target="$1" rejected="$2" root="$3" capture="$4" i
  source "$REPO_ROOT/infra/fence/steps.sh" || exit 2
  eval "$(declare -f steps_add | sed '1s/steps_add/registry_real_steps_add/')"
  eval "$(declare -f steps_set_bound | sed '1s/steps_set_bound/registry_real_steps_set_bound/')"
  steps_add() {
    if [ "$1" = "$rejected" ]; then
      printf 'steps_add: fixture registration refused: %s\n' "$1" >&2
      return 1
    fi
    registry_real_steps_add "$@"
  }
  steps_set_bound() {
    if [ "$rejected" = fixture.bound ]; then
      printf 'steps_set_bound: fixture registration refused: fixture.bound\n' >&2
      return 1
    fi
    registry_real_steps_set_bound "$@"
  }
  REPO_ROOT="$root"
  fail_step() { printf 'FAILSTEP %s\n' "$*"; }
  gate_write_meta() {
    : >"$capture"
    for ((i = 0; i < ${#STEPS_NAMES[@]}; i++)); do
      printf '%s %s\n' "${STEPS_NAMES[i]}" "${STEPS_COMMANDS[i]% }" >>"$capture"
    done
    exit 0
  }
  gate_run "$target"
)
if registry_probe templates '' "$REPO_ROOT" "$T/real-registry" >"$T/real-registry.out" 2>&1 &&
  grep -Fxq "templates.fence.egress bash $REPO_ROOT/infra/fence/tests/egress_test.sh" "$T/real-registry" &&
  grep -Fxq "templates.fence.shared-run bash $REPO_ROOT/infra/fence/tests/shared-run_test.sh" "$T/real-registry" &&
  [ "$(grep -c '^templates\.fence\.' "$T/real-registry")" -eq "$(find "$REPO_ROOT/infra/fence/tests" -name '*_test.sh' | wc -l | tr -d ' ')" ]; then
  ok 'the actual gate enumerator registers the egress and shared-run suites under valid IDs and includes every fence suite'
else bad 'actual fence suite registration' "$(cat "$T/real-registry.out")" "$(cat "$T/real-registry" 2>/dev/null)"; fi
fence_dir="$REPO_ROOT/infra/fence/tests"
rm -f "$T/sliced-registry"
if PFM_GATE_ONLY='templates\.fence\.(egress|shared-run)' registry_probe templates '' "$REPO_ROOT" "$T/sliced-registry" >"$T/sliced-registry.out" 2>&1 &&
  [ "$(cat "$T/sliced-registry")" = "templates.fence.egress bash $fence_dir/egress_test.sh
templates.fence.shared-run bash $fence_dir/shared-run_test.sh" ]; then
  ok 'PFM_GATE_ONLY registers exactly the steps it names'
else bad 'PFM_GATE_ONLY slice' "$(cat "$T/sliced-registry.out")" "$(cat "$T/sliced-registry" 2>/dev/null)"; fi
rm -f "$T/sliced-registry"
if PFM_GATE_SKIP='templates\.fence\..*' registry_probe templates '' "$REPO_ROOT" "$T/sliced-registry" >"$T/sliced-registry.out" 2>&1 &&
  grep -q '^templates\.clone ' "$T/sliced-registry" && ! grep -q '^templates\.fence\.' "$T/sliced-registry"; then
  ok 'PFM_GATE_SKIP registers every step but the ones it names'
else bad 'PFM_GATE_SKIP slice' "$(cat "$T/sliced-registry.out")" "$(cat "$T/sliced-registry" 2>/dev/null)"; fi
for refusal in only skip; do
  rm -f "$T/sliced-registry"
  case "$refusal" in
    only) want='FAILSTEP gate: the filter matched no step: PFM_GATE_ONLY=no\.such\.step'
      PFM_GATE_ONLY='no\.such\.step' registry_probe templates '' "$REPO_ROOT" "$T/sliced-registry" >"$T/sliced-registry.out" 2>&1; rc=$? ;;
    skip) want='FAILSTEP gate: PFM_GATE_SKIP is not an extended regex: ('
      PFM_GATE_SKIP='(' registry_probe templates '' "$REPO_ROOT" "$T/sliced-registry" >"$T/sliced-registry.out" 2>&1; rc=$? ;;
  esac
  if [ "$rc" -ne 0 ] && grep -Fxq "$want" "$T/sliced-registry.out" && [ ! -e "$T/sliced-registry" ]; then
    ok "a $refusal filter that cannot slice refuses before any step runs"
  else bad "filter refusal $refusal" "expected '$want' (rc $rc)" "$(cat "$T/sliced-registry.out")"; fi
done
for rejected in pfm.unit pfm.self.arch-check templates.fence.steps \
  fixture.go-fail fixture.bound pfm.arch templates.clone templates.test-tests templates.gate-tests templates.engine-sync-action-tests; do
  rm -f "$T/refused-registry"
  if ! PFM_GATE_FIXTURES=1 registry_probe all "$rejected" "$REPO_ROOT" "$T/refused-registry" >"$T/refused-registry.out" 2>&1 &&
    grep -Fq "fixture registration refused: $rejected" "$T/refused-registry.out" && [ ! -e "$T/refused-registry" ]; then
    ok "a rejected $rejected registration stops gate construction before execution"
  else bad "ignored registration failure $rejected" "$(cat "$T/refused-registry.out")"; fi
done
for broken in collision invalid; do
  fixture="$T/registry-$broken"
  mkdir -p "$fixture/infra/fence/tests"
  : >"$fixture/infra/fence/tests/M_test.sh"
  case "$broken" in
    collision) : >"$fixture/infra/fence/tests/m_test.sh"; diagnostic='duplicate step name: templates.fence.m' ;;
    invalid) : >"$fixture/infra/fence/tests/bad+name_test.sh"; diagnostic='invalid step name or missing command: templates.fence.bad+name' ;;
  esac
  if ! registry_probe templates '' "$fixture" "$fixture/registered" >"$fixture/out" 2>&1 &&
    grep -Fq "$diagnostic" "$fixture/out" && [ ! -e "$fixture/registered" ]; then
    ok "discovered suite ID $broken is named and refuses an incomplete gate"
  else bad "discovered suite ID $broken" "$(cat "$fixture/out")"; fi
done

# pfm.unit is handed the pfm dir and the run dir; the mirrors build engine-sync instead.
if PFM_TEST_TIMING_DIR="$T/reuse" gate_run all >"$T/reuse.out"; then
  reuse_run="$(ls -d "$T/reuse"/run.* | head -1)"
  if grep -Fxq "pfm.unit checks_pfm_unit $REPO_ROOT/pfm $reuse_run" "$T/registered.args" &&
    grep -Fxq "templates.mirrors checks_templates_mirrors" "$T/registered.args" &&
    [ "$(static_names)" = "$(printf '%s' "$pfm_static,$templates_static" | tr ',' '\n' | sort | paste -sd, -)" ] && [ "$(sort "$T/heavy" | paste -sd, -)" = "$heavy_names" ]; then
    ok 'templates.mirrors is registered with no pfm and stays light; pfm.unit keeps its arguments'
  else bad 'kept pfm registration' "$(grep -E '^(pfm.unit|templates.mirrors) ' "$T/registered.args")"; fi
else bad 'gate_run all (kept pfm registration)' "$(cat "$T/reuse.out")"; fi
if [ -n "${reuse_run:-}" ] && [ "${TIMING_RUN_LAST:-}" = "$reuse_run" ]; then
  ok 'gate_run records the run dir it made for the RUN DIR line'
else bad 'gate_run run-dir record' "recorded: ${TIMING_RUN_LAST:-<none>}" "made: ${reuse_run:-<none>}"; fi

STUB_STEPS_RC=1
if ! gate_run all >"$T/red.out"; then
  ok 'red step makes gate_run red'
else bad 'red step was lost'; fi
unset STUB_STEPS_RC

# checks_gate_fixture, shell kinds: the real scripts under infra/fence/gate-fixtures, the real stepprof.sh.
info() { :; }
fail_step() { printf 'FAILSTEP %s\n' "$*"; FAILURES=$((FAILURES + 1)); }
FAILURES=0
checks_gate_fixture shell-fail "$T/fixture-run" >"$T/shell-fail.out" 2>&1
if [ "$FAILURES" -eq 1 ] && grep -Fxq 'FAILSTEP fixture: shell-fail red (expected)' "$T/shell-fail.out"; then
  ok 'fixture.shell-fail: the script dies and the step is red with its reason'
else bad 'shell-fail step' "failures $FAILURES" "$(cat "$T/shell-fail.out")"; fi
bash "$REPO_ROOT/infra/fence/stepprof.sh" "$T/sp-fail" fixture.shell-fail 30 -- bash "$REPO_ROOT/infra/fence/gate-fixtures/shell-fail.sh" >"$T/sp-fail.out" 2>&1; sp_rc=$?
first_err="$(grep -m1 '^ERR ' "$T/sp-fail/fixture.shell-fail.xtrace" 2>/dev/null)"
if [ "$sp_rc" -eq 1 ] && [[ "$first_err" =~ ^ERR\ rc=1\ [0-9.]+\ .*/shell-fail\.sh:[0-9]+\ innermost:\ false$ ]] &&
  grep -Eq '^  at .*/shell-fail\.sh:[0-9]+ middle$' "$T/sp-fail/fixture.shell-fail.xtrace"; then
  ok 'shell-fail.sh under stepprof: the first ERR record names shell-fail.sh, its line and the function, with the call stack'
else bad 'shell-fail ERR record' "rc $sp_rc" "$first_err" "$(cat "$T/sp-fail.out")"; fi
TMPDIR="$T" STEPPROF_GRACE_TICKS=5 bash "$REPO_ROOT/infra/fence/stepprof.sh" "$T/sp-hang" fixture.shell-hang 2 -- bash "$REPO_ROOT/infra/fence/gate-fixtures/shell-hang.sh" >"$T/sp-hang.out" 2>&1; sp_rc=$?
tree="$T/sp-hang/fixture.shell-hang.hang/tree.txt"
if [ "$sp_rc" -eq 124 ] && grep -Eq '^pid [0-9]+  state S cat  wchan wait_for_partner ' "$tree" &&
  grep -Eq "^  cmd: cat $T/gate-fixture-hang\.[A-Za-z0-9]{6}/fifo " "$tree" &&
  grep -Eq "^$T/gate-fixture-hang\.[A-Za-z0-9]{6}/fifo awaited by .*\(cat\)" "$tree"; then
  ok 'shell-hang.sh under a 2 s bound: the hang tree names cat in state S, wchan wait_for_partner, and the fifo it awaits'
else bad 'shell-hang tree' "rc $sp_rc" "$(cat "$tree" 2>&1)" "$(cat "$T/sp-hang.out")"; fi
if [ -z "$(find "$T" -maxdepth 1 -name 'gate-fixture-hang.*')" ]; then
  ok 'shell-hang.sh: the TERM at the bound removes its fifo directory'
else bad 'shell-hang cleanup' "$(find "$T" -maxdepth 1 -name 'gate-fixture-hang.*')"; fi

# gate_run against a fixture repo root, so the budget file it reads is the case's own.
mkdir -p "$T/fx/infra/fence/tests" "$T/fx/pfm/scripts"
: > "$T/fx/infra/fence/tests/a_test.sh"; : > "$T/fx/pfm/scripts/c_test.sh"
# The fixture's sampler, judge, report and load sampler: each logs to $STUB_EVENTS; a sampler
# logs its start only once its TERM trap is set, so a stop after it is always logged. One that
# cannot start ignores TERM, logs its -failed line, then exits 2: the gate's stop never decides its status.
# A started stub holds through the wait door and waits on that hold: bash's wait acts on a trapped TERM
# whenever it lands, where an untimed read could miss one landing just before it blocks.
wait_door="$REPO_ROOT/scripts/shtest-wait.sh"
{ printf '. %q\n' "$wait_door"; cat <<'SH'
if [ "${STUB_SAMPLER_FAIL:-0}" = 1 ]; then
  trap '' TERM
  printf 'sampler-failed %s\n' "$*" >> "$STUB_EVENTS"
  echo 'sampler: stub cannot start' >&2
  exit 2
fi
trap 'kill $(jobs -p) 2>/dev/null; printf "sampler-stop\n" >> "$STUB_EVENTS"; exit 0' TERM
printf 'epoch_s\n' > "$3"
printf 'sampler-start %s\n' "$*" >> "$STUB_EVENTS"
shtest_hold stub-sampler & hold=$!
wait "$hold"
SH
} > "$T/fx/infra/fence/sampler.sh"
cat > "$T/fx/pfm/scripts/test-contention.sh" <<'SH'
printf 'judge %s\n' "$*" >> "$STUB_EVENTS"
[ "${STUB_JUDGE_RC:-0}" = 0 ] || { echo 'test-contention: malformed header' >&2; exit "$STUB_JUDGE_RC"; }
printf '%s\t%s\n' "${STUB_JUDGE_WORD:-CODE}" "${STUB_JUDGE_EVIDENCE:-spin ×1.0 (< ×1.5)}"
SH
cat > "$T/fx/infra/fence/profile-report.sh" <<'SH'
printf 'report %s\n' "$*" >> "$STUB_EVENTS"
case "$1" in
  summary)
    printf 'summary-saw %s\n' "$(tail -1 "$2/gate.tsv" | cut -f1)" >> "$STUB_EVENTS"
    [ "${STUB_SUMMARY_RC:-0}" = 0 ] || exit "$STUB_SUMMARY_RC"
    printf 'PROFILE index %s/profile/INDEX.txt\n' "$2" ;;
  failures) [ -z "${STUB_FAILURES_OUT:-}" ] || printf '%s\n' "$STUB_FAILURES_OUT"; exit "${STUB_FAILURES_RC:-0}" ;;
esac
SH
cat > "$T/fx/pfm/scripts/test-kinds.sh" <<'SH'
printf 'kinds %s\n' "$*" >> "$STUB_EVENTS"
[ "${STUB_KINDS_RC:-0}" = 0 ] || { echo 'KINDS ERROR stub cannot look'; exit "$STUB_KINDS_RC"; }
echo 'KINDS unit 5 · real 1 · total 6'
SH
{ printf '. %q\n' "$wait_door"; cat <<'SH'
if [ "${STUB_LOAD_FAIL:-0}" = 1 ]; then
  trap '' TERM
  printf 'load-failed %s\n' "$*" >> "$STUB_EVENTS"
  echo 'test-shard: stub load record cannot open' >&2
  exit 2
fi
trap 'kill $(jobs -p) 2>/dev/null; printf "load-stop\n" >> "$STUB_EVENTS"; exit 0' TERM
printf 'load-start %s\n' "$*" >> "$STUB_EVENTS"
shtest_hold stub-load & hold=$!
wait "$hold"
SH
} > "$T/fx/pfm/scripts/test-shard.sh"
fx_budget() { printf 'tolerance: 1.25\nfail_factor: 2\ngate:\n  all: 198\n  pfm: unpinned\n  templates: abc\n' > "$T/fx/infra/fence/gate-budget.yml"; }
fx_case() { # fx_case <name> <target>: gate_run in $T/case-<name>; sets GATE_RC, GATE_OUT and RUN
  local saved="$REPO_ROOT"
  REPO_ROOT="$T/fx"; PFM_TEST_TIMING_DIR="$T/case-$1"; GATE_OUT="$T/case-$1.out"
  gate_run "$2" >"$GATE_OUT" 2>&1; GATE_RC=$?
  REPO_ROOT="$saved"; unset PFM_TEST_TIMING_DIR
  RUN="$(ls -d "$T/case-$1"/run.* | head -1)"
}
meta_get() { awk -F '\t' -v k="$1" '$1==k {print substr($0, length(k) + 2)}' "$2"; }

# The fixture steps (PFM_GATE_FIXTURES=1): five broken steps follow the self-test suites; every
# graph case above registers with the env unset and so holds none of them.
fixture_names='fixture.go-fail,fixture.go-hang,fixture.go-slow,fixture.shell-fail,fixture.shell-hang'
fixture_case() { # fixture_case <target> <the step registered before the fixtures>
  PFM_GATE_FIXTURES=1 fx_case "fixtures-$1" "$1"
  if [ "$(grep -B1 -A4 -m1 '^fixture\.' "$T/registered" | paste -sd, -)" = "$2,$fixture_names" ] &&
    [ "$(grep -c '^fixture\.' "$T/registered")" -eq 5 ] &&
    [ "$(cat "$T/bounds")" = "$(printf 'fixture.go-slow 45\nfixture.shell-hang 5')" ] &&
    grep -Fxq "fixture.go-slow checks_gate_fixture go-slow $RUN" "$T/registered.args" &&
    grep -Fxq "fixture.shell-fail checks_gate_fixture shell-fail $RUN" "$T/registered.args"; then
    ok "PFM_GATE_FIXTURES=1 ($1): the five fixture steps follow $2, carry their kind and run dir, and bound go-slow 45 and shell-hang 5"
  else bad "fixture registration ($1)" "$(cat "$T/registered")" "$(cat "$T/bounds")"; fi
}
fx_budget
fixture_case all templates.fence.a
fixture_case pfm pfm.self.c
fixture_case templates templates.fence.a

fx_budget
fx_case bound-all all
if [ "$GATE_RC" -eq 0 ] && [ "$(cat "$T/bound.seen")" = unset ] && [ "$(meta_get steps_bound_s "$RUN/gate.meta")" = 3600 ] && [ -z "${STEPS_BOUND_S+x}" ]; then
  ok 'STEPS_BOUND_S unset: the steps keep the default bound, never one derived from the wall budget'
else bad 'default step bound' "seen $(cat "$T/bound.seen")" "$(cat "$GATE_OUT")"; fi
STEPS_BOUND_S=30 fx_case bound-caller all
if [ "$GATE_RC" -eq 0 ] && [ "$(cat "$T/bound.seen")" = 30 ] && ! grep -q 'step bound' "$GATE_OUT" &&
  [ "$(meta_get steps_bound_s "$RUN/gate.meta")" = 30 ]; then
  ok 'a caller-set STEPS_BOUND_S is kept and printed nowhere'
else bad 'caller bound' "seen $(cat "$T/bound.seen")" "$(cat "$GATE_OUT")"; fi

rm "$T/fx/infra/fence/gate-budget.yml"
fx_case bound-nofile all
if [ "$(tail -1 "$RUN/gate.tsv")" = "$(printf 'BUDGET\tERROR\t1')" ] && [ "$GATE_RC" -ne 0 ]; then
  ok 'an unreadable budget file is a BUDGET ERROR row and a red gate'
else bad 'BUDGET ERROR row' "$(cat "$RUN/gate.tsv")"; fi

fx_budget
fx_case row-pass all
if [ "$GATE_RC" -eq 0 ] && [ "$(cat "$RUN/gate.tsv")" = "$(printf 'step\tverdict\tseconds\nSTEPS\tPASS\t0.1\nBUDGET\tPASS\t1')" ]; then
  ok 'gate.tsv gains BUDGET PASS with the wall rounded up after the STEPS row'
else bad 'BUDGET PASS row' "$(cat "$RUN/gate.tsv")"; fi
fx_case row-unpinned pfm
if [ "$GATE_RC" -eq 0 ] && [ "$(tail -1 "$RUN/gate.tsv")" = "$(printf 'BUDGET\tUNPINNED\t1')" ]; then ok 'BUDGET UNPINNED row'; else bad 'BUDGET UNPINNED row' "$(cat "$RUN/gate.tsv")"; fi
STUB_WALL=300 fx_case row-warn all
if [ "$GATE_RC" -eq 0 ] && [ "$(tail -1 "$RUN/gate.tsv")" = "$(printf 'BUDGET\tWARN\t300')" ]; then ok 'BUDGET WARN row, gate still green'; else bad 'BUDGET WARN row' "$(cat "$RUN/gate.tsv")"; fi
STUB_WALL=500.2 fx_case row-over all
if [ "$GATE_RC" -eq 0 ] && [ "$(tail -1 "$RUN/gate.tsv")" = "$(printf 'BUDGET\tWARN\t501')" ]; then ok 'past the fail limit: a WARN row, gate still green'; else bad 'BUDGET WARN past the fail limit' "$(cat "$RUN/gate.tsv")"; fi
STUB_NO_STEPS=1 fx_case row-nosteps all
if [ "$GATE_RC" -ne 0 ] && grep -q 'no wall time read (got nothing); the gate table is missing or has no STEPS row' "$GATE_OUT" &&
  [ "$(tail -1 "$RUN/gate.tsv")" = "$(printf 'BUDGET\tERROR\tNA')" ]; then
  ok 'gate.tsv without a STEPS row: the red line names STEPS and BUDGET is ERROR NA'
else bad 'no STEPS row' "$(cat "$GATE_OUT")" "$(cat "$RUN/gate.tsv")"; fi
STUB_STEPS_RC=1 fx_case row-stepsred all
if [ "$GATE_RC" -ne 0 ] && [ "$(tail -1 "$RUN/gate.tsv")" = "$(printf 'BUDGET\tPASS\t1')" ]; then
  ok 'red steps: the BUDGET row still records its own verdict'
else bad 'red steps with a budget row' "$(cat "$RUN/gate.tsv")"; fi

PFM_FENCE_PIDS=4096 PFM_FENCE_CONCURRENT=3 PFM_GATE_FIXTURES=1 fx_case meta all
ts='^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$'
if [ "$(cut -f1 "$RUN/gate.meta" | paste -sd, -)" = 'target,commit,dirty_files,started,finished,fixtures,steps_bound_s,steps_jobs,steps_heavy_jobs,profile,cpus,mem,cpuset,gomaxprocs,pids,concurrent_runs' ] &&
  [ "$(meta_get pids "$RUN/gate.meta")" = 4096 ] &&
  [ "$(meta_get concurrent_runs "$RUN/gate.meta")" = 3 ] &&
  [ "$(meta_get target "$RUN/gate.meta")" = all ] && [ "$(meta_get commit "$RUN/gate.meta")" = abcdef012345 ] &&
  [ "$(meta_get dirty_files "$RUN/gate.meta")" = 3 ] && [ "$(meta_get fixtures "$RUN/gate.meta")" = 1 ] &&
  [ "$(meta_get steps_bound_s "$RUN/gate.meta")" = 3600 ] && [ "$(meta_get steps_jobs "$RUN/gate.meta")" = 6 ] &&
  [ "$(meta_get steps_heavy_jobs "$RUN/gate.meta")" = 2 ] &&
  [[ "$(meta_get started "$RUN/gate.meta")" =~ $ts ]] && [[ "$(meta_get finished "$RUN/gate.meta")" =~ $ts ]]; then
  ok 'gate.meta records what ran: target, commit, dirty files, UTC start and finish, fixtures, bound, job caps, concurrent runs'
else bad 'gate.meta' "$(cat "$RUN/gate.meta")"; fi
if [ "$(meta_get finished "$T/meta.during")" = 'NA running' ] && [ "$(meta_get started "$T/meta.during")" = "$(meta_get started "$RUN/gate.meta")" ]; then
  ok 'gate.meta exists before the steps run, finished NA running'
else bad 'gate.meta during the run' "$(cat "$T/meta.during")"; fi
fx_case meta-plain all
if [ "$(meta_get fixtures "$RUN/gate.meta")" = 0 ]; then ok 'fixtures is 0 without PFM_GATE_FIXTURES=1'; else bad 'fixtures 0' "$(cat "$RUN/gate.meta")"; fi
if [ "$(meta_get concurrent_runs "$RUN/gate.meta")" = 'NA not in the shared fence' ]; then ok 'concurrent_runs is NA, named, outside the shared fence'; else bad 'concurrent_runs NA' "$(cat "$RUN/gate.meta")"; fi
if (
    eval "orig_$(declare -f gate_budget_verdict)"
    gate_budget_verdict() { cp "$PFM_TEST_TIMING_DIR"/run.*/gate.meta "$T/meta.at-budget"; orig_gate_budget_verdict "$@"; }
    fx_case meta-order all
    cp "$RUN/gate.meta" "$T/meta.final"
  ) && [ "$(meta_get finished "$T/meta.at-budget")" = 'NA running' ] && [[ "$(meta_get finished "$T/meta.final")" =~ $ts ]]; then
  ok 'finished is written after the budget verdict'
else bad 'gate.meta finished order' "$(cat "$T/meta.at-budget")"; fi
repo_git_good="$(declare -f repo_git)"
repo_git() { printf 'fatal: not a git repository\n' >&2; return 128; }
fx_case meta-nogit all
eval "$repo_git_good"
if [ "$(meta_get commit "$RUN/gate.meta")" = 'NA git rev-parse failed: fatal: not a git repository' ] &&
  [ "$(meta_get dirty_files "$RUN/gate.meta")" = 'NA git status failed: fatal: not a git repository' ]; then
  ok 'unreadable git state is NA with its reason, never a made-up commit'
else bad 'gate.meta without git' "$(cat "$RUN/gate.meta")"; fi

# The resource sampler spans steps_run and stops before the judge; the summary follows BUDGET.
fx_budget
: > "$STUB_EVENTS"
fx_case order all
if [ "$GATE_RC" -eq 0 ] && [ "$(event_words)" = 'sampler-start steps sampler-stop judge report summary-saw kinds' ] &&
  grep -Fxq "kinds $T/fx/pfm" "$STUB_EVENTS" &&
  [ "$(tail -n 1 "$GATE_OUT")" = 'KINDS unit 5 · real 1 · total 6' ] &&
  grep -Fxq "sampler-start run --out $RUN/resources.tsv --parent $$" "$STUB_EVENTS" &&
  grep -Fxq "judge window --resources $RUN/resources.tsv" "$STUB_EVENTS" &&
  grep -Fxq "report summary $RUN" "$STUB_EVENTS" && grep -Fxq 'summary-saw BUDGET' "$STUB_EVENTS" &&
  grep -Fxq "PROFILE index $RUN/profile/INDEX.txt" "$GATE_OUT"; then
  ok 'gate_run: sampler started before the steps and stopped right after; judge, BUDGET, the PROFILE summary, then the KINDS line'
else bad 'gate_run sampler/judge/summary order' "rc $GATE_RC, this shell $$" "$(cat "$STUB_EVENTS")" "$(cat "$GATE_OUT")"; fi
if grep -Fxq 'budget: ✓ gate(all) — 1s within 247s (budget 198s ×1.25)' "$GATE_OUT"; then
  ok 'a wall within its limit keeps the budget line as it was, no attribution'
else bad 'within-limit line' "$(cat "$GATE_OUT")"; fi

STUB_WALL=300 fx_case attr-warn all
if [ "$GATE_RC" -eq 0 ] && grep -Fxq 'budget: ⚠ gate(all) — 300s over limit 247s; fail limit 494s (budget 198s ×1.25 ×2) · attribution CODE (spin ×1.0 (< ×1.5))' "$GATE_OUT"; then
  ok 'gate_run: an over-limit wall carries the judge attribution'
else bad 'gate_run attribution on warn' "$(cat "$GATE_OUT")"; fi
export STUB_JUDGE_WORD=CONTENTION STUB_JUDGE_EVIDENCE='tick-deficit -15.5% (≤ -5%)'
STUB_WALL=500.2 fx_case attr-contention all
unset STUB_JUDGE_WORD STUB_JUDGE_EVIDENCE
if [ "$GATE_RC" -eq 0 ] && [ "$(tail -1 "$RUN/gate.tsv")" = "$(printf 'BUDGET\tWARN\t501')" ] &&
  grep -Fxq 'budget: ⚠ gate(all) — 501s over the fail limit 494s (limit 247s ×2) · attribution CONTENTION (tick-deficit -15.5% (≤ -5%))' "$GATE_OUT"; then
  ok 'gate_run: past the fail limit the WARN row carries the judge attribution'
else bad 'gate_run attribution past the fail limit' "$(cat "$GATE_OUT")" "$(cat "$RUN/gate.tsv")"; fi
export STUB_JUDGE_RC=2
STUB_WALL=500.2 fx_case attr-judge-failed all
unset STUB_JUDGE_RC
if [ "$GATE_RC" -eq 0 ] && [ "$(tail -1 "$RUN/gate.tsv")" = "$(printf 'BUDGET\tWARN\t501')" ] &&
  grep -Fxq 'budget: ⚠ gate(all) — 501s over the fail limit 494s (limit 247s ×2) · attribution not measured (judge failed: test-contention: malformed header)' "$GATE_OUT"; then
  ok 'gate_run: a judge that fails is named not measured'
else bad 'gate_run judge failure' "$(cat "$GATE_OUT")" "$(cat "$RUN/gate.tsv")"; fi

export STUB_SAMPLER_FAIL=1
fx_case sampler-fail all
unset STUB_SAMPLER_FAIL
if [ "$GATE_RC" -eq 0 ] && grep -Fxq 'PROFILE resources NOT RECORDED — sampler.sh exit 2 (its stderr above)' "$GATE_OUT" &&
  [ "$(tail -1 "$RUN/gate.tsv")" = "$(printf 'BUDGET\tPASS\t1')" ]; then
  ok 'a sampler that cannot start is named and the gate goes on'
else bad 'sampler start failure' "$(cat "$GATE_OUT")"; fi
if (
    bad() { printf 'RED %s\n' "$*"; }
    export STUB_SUMMARY_RC=3
    fx_case summary-fail all
    [ "$GATE_RC" -eq 0 ] && grep -Fq "RED PROFILE summary FAILED — profile-report.sh summary exit 3" "$GATE_OUT"
  ); then
  ok 'a summary that fails is one red line naming its exit, the gate verdict unchanged'
else bad 'summary failure' "$(cat "$T/case-summary-fail.out")"; fi

export STUB_KINDS_RC=2
fx_case kinds-fail pfm
unset STUB_KINDS_RC
if [ "$GATE_RC" -eq 0 ] && [ "$(tail -n 2 "$GATE_OUT")" = "$(printf 'KINDS ERROR stub cannot look\nPROFILE kinds NOT RECORDED — test-kinds.sh exit 2 (its line above)')" ]; then
  ok 'a count that cannot be read is named under its ERROR line, the gate verdict unchanged'
else bad 'kinds failure' "$(cat "$GATE_OUT")"; fi
: > "$STUB_EVENTS"
fx_case kinds-templates templates
if ! grep -q '^kinds' "$STUB_EVENTS" && grep -q '^report summary' "$STUB_EVENTS"; then
  ok 'a templates-only gate counts no pfm tests, its summary still printed'
else bad 'kinds on a templates gate' "$(cat "$STUB_EVENTS")"; fi

gate_budget_verdict() { printf 'budget: forced red\n'; return 1; }
PFM_TEST_TIMING_DIR="$T/case-forced"
# Red for the budget's reason only: an early return elsewhere in gate_run is red too, and leaves no gate.tsv.
if ! gate_run all >"$T/gate-budget-red.out" && grep -Fxq 'budget: forced red' "$T/gate-budget-red.out"; then
  ok 'red budget makes gate_run red'
else bad 'gate_run lost red budget, or went red before its budget verdict' "$(cat "$T/gate-budget-red.out")"; fi
forced_tsv="$(ls -d "$PFM_TEST_TIMING_DIR"/run.* | head -1)/gate.tsv"
unset PFM_TEST_TIMING_DIR
if [ "$(tail -1 "$forced_tsv" | cut -f1,2)" = "$(printf 'BUDGET\tERROR')" ]; then
  ok 'a verdict function that never says its verdict is a BUDGET ERROR row'
else bad 'BUDGET row without a verdict' "$(cat "$forced_tsv")" "$(ls -A "${forced_tsv%/gate.tsv}")" "$(cat "$T/gate-budget-red.out")"; fi

PFM_TEST_TIMING_DIR="$T/history"
mkdir -p "$PFM_TEST_TIMING_DIR"/{run.old,run.new,run.invalid,run.current}
printf '%s\n' '{"Test":"TestOld","Action":"pass"}' > "$PFM_TEST_TIMING_DIR/run.old/unit.json"
printf '%s\n' '{"Test":"TestNew","Action":"pass"}' > "$PFM_TEST_TIMING_DIR/run.new/unit.json"
printf '%s\n' '{"Action":"pass"}' > "$PFM_TEST_TIMING_DIR/run.invalid/unit.json"
touch -t 202001010000 "$PFM_TEST_TIMING_DIR/run.old/unit.json"
touch -t 202101010000 "$PFM_TEST_TIMING_DIR/run.new/unit.json"
touch -t 202201010000 "$PFM_TEST_TIMING_DIR/run.invalid/unit.json"
make() { printf '%s\n' '-race'; }
run() { printf '%s %s\n' "${PFM_TEST_ARTIFACT_DIR:-unset}" "$*" >> "$T/unit.calls"; }
go_test_report() {
  printf 'go_test_report %s\n' "$1" >> "$STUB_EVENTS"
  [ "${STUB_REPORT_FAILS:-0}" = 0 ] || FAILURES=$((FAILURES + 1))
}
skip_gate() { :; }
REPO_ROOT="$T/fx"
cur="$PFM_TEST_TIMING_DIR/run.current"
: > "$STUB_EVENTS"
export STUB_FAILURES_OUT="  PROFILE github.com/rezzminator/professor/pfm/internal/pricing: $cur/profile/internal_pricing.42/exit/DIAGNOSIS.txt"
checks_pfm_unit "$T/fx/pfm" "$cur" >"$T/unit.out"
unset STUB_FAILURES_OUT
if grep -Fq "test-shard.sh run --out $cur/unit.json --history $PFM_TEST_TIMING_DIR/run.new/unit.json --jail -- -tags jail -race" "$T/unit.calls"; then
  ok 'unit row uses sharder with newest usable history and TESTFLAGS'
else bad 'unit row or history selection' "$(cat "$T/unit.calls")"; fi
if grep -Fq "$cur/profile pfm: go test -- checks_tracked_view bash $T/fx/pfm/scripts/test-shard.sh run --out" "$T/unit.calls" && [ -z "${PFM_TEST_ARTIFACT_DIR+x}" ]; then
  ok 'the unit sharder runs with PFM_TEST_ARTIFACT_DIR=<run>/profile, scoped to the row'
else bad 'unit artifact dir' "$(cat "$T/unit.calls")"; fi
if [ "$(cat "$STUB_EVENTS")" = "$(printf 'go_test_report %s\nreport failures %s %s' "$cur/unit.json" "$cur/unit.json" "$cur/profile")" ] &&
  grep -Fxq "  PROFILE github.com/rezzminator/professor/pfm/internal/pricing: $cur/profile/internal_pricing.42/exit/DIAGNOSIS.txt" "$T/unit.out"; then
  ok 'a failing unit package gets its profile pointer right after the go_test_report block'
else bad 'unit failure pointer' "$(cat "$STUB_EVENTS")" "$(cat "$T/unit.out")"; fi
STUB_REPORT_FAILS=1 checks_pfm_unit "$T/fx/pfm" "$cur" >"$T/unit-noevents.out"
if grep -Fxq "  PROFILE index $cur/profile/" "$T/unit-noevents.out"; then
  ok 'a failed unit run whose stream names no failing package still points at the profile root'
else bad 'unit index pointer' "$(cat "$T/unit-noevents.out")"; fi
export STUB_FAILURES_RC=2
checks_pfm_unit "$T/fx/pfm" "$cur" >"$T/unit-report-failed.out"
unset STUB_FAILURES_RC
if grep -Fxq '  PROFILE failures NOT REPORTED — profile-report.sh failures exit 2' "$T/unit-report-failed.out" &&
  grep -Fxq "  PROFILE index $cur/profile/" "$T/unit-report-failed.out"; then
  ok 'a failures report that cannot be built is named and still points at the profile root'
else bad 'failures report error' "$(cat "$T/unit-report-failed.out")"; fi

# checks_pfm_unit_timing: the step that ends last judges both streams; alone, it judges its own and names the tests
# it did not judge. A red half is its own step's to report.
timing_case() { # timing_case <label> <step> <the other step's marker or absent> <own failures> <streams, --out and all> <gap line or empty>
  local rd="$T/timing-run" other=pfm.unit
  [ "$2" != pfm.unit ] || other=pfm.unit-proof
  rm -rf "$rd"; mkdir -p "$rd"; : > "$T/unit.calls"
  [ "$3" = absent ] || printf '%s\n' "$3" > "$rd/timing.$other"
  (info() { printf '%s\n' "$*"; }; FAILURES="$4"; checks_pfm_unit_timing "$T/fx/pfm" "$rd" "$2" 0) > "$T/timing.out" 2>&1
  local call="${PFM_TEST_ARTIFACT_DIR:-unset} pfm: test timing (budget) -- bash $T/fx/pfm/scripts/test-timing.sh --check --suite unit --resources $rd/resources.tsv ${5//@/$rd}"
  if [ "$(cat "$T/unit.calls")" = "$call" ] && [ "$(cat "$T/timing.out")" = "$6" ] &&
    [ "$(cat "$rd/timing.$2")" = "$([ "$4" = 0 ] && echo green || echo red)" ]; then ok "unit timing: $1"
  else bad "unit timing: $1" "$(cat "$T/unit.calls")" "$(cat "$T/timing.out")" "$(cat "$rd/timing.$2")"; fi
}
unended='has not ended. Ending last it judges both; left out of this run, it leaves them unrun'
timing_case 'the jail step ends last' pfm.unit green 0 '--out @/unit.tsv @/unit.json @/unit-proof/tests.json' ''
timing_case 'the proof ends last' pfm.unit-proof green 0 '--out @/unit.tsv @/unit.json @/unit-proof/tests.json' ''
timing_case 'the jail step alone' pfm.unit absent 0 '--partial --out @/unit-jail.tsv @/unit.json' \
  "TIMING GAP the unit tests are not judged here: pfm.unit-proof $unended"
timing_case 'the proof alone holds every package' pfm.unit-proof absent 0 '--out @/unit-proof.tsv @/unit-proof/tests.json' \
  "TIMING GAP the jail tests are not judged here: pfm.unit $unended"
timing_case 'a red other half is not reported again' pfm.unit red 0 '--partial --out @/unit-jail.tsv @/unit.json' \
  'TIMING GAP the unit tests are not judged here: pfm.unit-proof is red and says why'
timing_case 'its own red is left for the other to see' pfm.unit-proof absent 2 '--out @/unit-proof.tsv @/unit-proof/tests.json' \
  "TIMING GAP the jail tests are not judged here: pfm.unit $unended"
timing_case 'a proof whose every package is kept ran none' pfm.unit kept 0 '--partial --out @/unit-jail.tsv @/unit.json' \
  'TIMING GAP the unit tests are not judged here: pfm.unit-proof ran none, every package is kept'
PFM_FENCE_GATE_PROOF_KEPT=x timing_case 'both streams beside kept packages are a part of the suite' pfm.unit green 0 \
  '--partial --out @/unit.tsv @/unit.json @/unit-proof/tests.json' ''
PFM_FENCE_GATE_PROOF_KEPT=x timing_case 'so is the proof alone' pfm.unit-proof absent 0 '--partial --out @/unit-proof.tsv @/unit-proof/tests.json' \
  "TIMING GAP the jail tests are not judged here: pfm.unit $unended"

# checks_pfm_unit_proof: a proof that traced one execve of /usr/bin/git and failed a test fails the step with its
# verdict, prints the reach row and hands the stream to the report, the pointers, the skip gate and the timing.
mkdir -p "$T/up/pfm/scripts" "$T/up/run"
cat > "$T/up/pfm/scripts/unit-proof.sh" <<'STUB'
out="$2"; mkdir -p "$out"
echo "flags $UNIT_PROOF_TESTFLAGS" > "$out/flags"
if [ "${STUB_PROOF_BLIND:-0}" = 1 ]; then echo 'UNIT-PROOF ERROR the jail tests could not be listed: exit 1: x'; exit 2; fi
[ "${STUB_PROOF_STREAM:-1}" = 0 ] || echo '{}' > "$out/tests.json"
if [ "${STUB_PROOF_GIVEN:-0}" = 1 ]; then shift 2; echo "UNIT-PROOF GIVEN $*"; exit 0; fi
if [ "${STUB_PROOF_PASS:-0}" = 1 ]; then echo 'UNIT-PROOF PASS · tests 3 pass 0 fail 0 skip · reach 0 rows'; exit 0; fi
printf 'internal/x\texec\tgit status\t1\texecve("/usr/bin/git", ["git", "status"], 0x0 /* 3 vars */) = 0\n' > "$out/reach.tsv"
echo 'git status ×1 (internal/x)'
echo '--- FAIL internal/x TestReach'
echo '    reach_test.go:7: want 1, got 2'
echo 'UNIT-PROOF FAIL · tests 3 pass 0 fail 0 skip · reach 1 rows (1 exec · 0 read · 0 write · 0 socket · 0 tripwire)'
exit 1
STUB
up_case() { (FAILURES=0; head_() { :; }; info() { printf '%s\n' "$*"; }; ok() { printf 'OK %s\n' "$*"; }
  fail_step() { printf 'FAILSTEP %s\n' "$*"; FAILURES=$((FAILURES + 1)); }
  checks_load_sampled() { : > "$1"; echo '  PROFILE unit-proof.load sampled'; shift; "$@"; }
  skip_gate() { printf 'skips %s\n' "$2"; }
  checks_pfm_unit_timing() { printf 'timing %s\n' "$*"; }
  checks_pfm_unit_proof "$T/up/pfm" "$T/up/run"; echo "FAILURES=$FAILURES") > "$T/up.out" 2>&1; }
up_judged() { # the stream reached its four readers, the load sample beside it, and the run's index holds the proof's profiles
  [ "$(cat "$STUB_EVENTS")" = "$(printf 'go_test_report %s\nreport failures %s %s' "$T/up/run/unit-proof/tests.json" "$T/up/run/unit-proof/tests.json" "$T/up/run/unit-proof/profile")" ] &&
    grep -Fxq "skips $T/up/run/unit-proof/tests.json" "$T/up.out" && grep -Fxq "timing $T/up/pfm $T/up/run pfm.unit-proof 0" "$T/up.out" &&
    grep -Fxq '  PROFILE unit-proof.load sampled' "$T/up.out" && [ -e "$T/up/run/unit-proof/tests.load" ] &&
    [ "$(readlink "$T/up/run/profile/unit-proof")" = ../unit-proof/profile ] &&
    [ "$(cat "$T/up/run/unit-proof/flags")" = "flags -race -count=$PFM_FENCE_TEST_COUNT" ]
}
: > "$STUB_EVENTS"
up_case
if grep -Fxq "$(printf 'internal/x\texec\tgit status\t1')" "$T/up.out" &&
  grep -Fxq "FAILSTEP pfm: unit proof exit 1 — UNIT-PROOF FAIL · tests 3 pass 0 fail 0 skip · reach 1 rows (1 exec · 0 read · 0 write · 0 socket · 0 tripwire) (log $T/up/run/unit-proof.log)" "$T/up.out" &&
  ! grep -q -e '^--- FAIL ' -e '^    reach_test' "$T/up.out" && up_judged &&
  grep -Fxq 'FAILURES=1' "$T/up.out"; then
  ok 'pfm.unit-proof: a traced exec of git fails the step with the verdict and prints exec git, the failing test left to the one report'
else bad 'pfm.unit-proof, exec git' "$(cat "$T/up.out")"; fi
: > "$STUB_EVENTS"
STUB_PROOF_PASS=1 up_case
if grep -Fxq 'OK pfm: unit proof — UNIT-PROOF PASS · tests 3 pass 0 fail 0 skip · reach 0 rows' "$T/up.out" && up_judged && grep -Fxq 'FAILURES=0' "$T/up.out"; then
  ok 'pfm.unit-proof: a PASS verdict is one ok line, its stream judged as a red one is'
else bad 'pfm.unit-proof, pass' "$(cat "$T/up.out")"; fi
for blind in 'STUB_PROOF_BLIND=1|pfm: unit proof exit 2 — UNIT-PROOF ERROR the jail tests could not be listed: exit 1: x (log @/unit-proof.log)' \
  'STUB_PROOF_PASS=1 STUB_PROOF_STREAM=0|pfm: unit proof — it passed and left no @/unit-proof/tests.json'; do
  rm -rf "$T/up/run"; mkdir "$T/up/run"; : > "$STUB_EVENTS"
  (export ${blind%%|*}; up_case)
  line="FAILSTEP ${blind#*|}"
  if grep -Fxq "${line//@/$T/up/run}" "$T/up.out" && grep -Fxq 'FAILURES=1' "$T/up.out" && [ ! -s "$STUB_EVENTS" ] && ! grep -q '^timing ' "$T/up.out" &&
    [ "$(cat "$T/up/run/timing.pfm.unit-proof" 2>/dev/null)" = red ]; then
    ok "pfm.unit-proof: no stream (${blind%%|*}) is one red line, never a pass"
  else bad "pfm.unit-proof, ${blind%%|*}" "$(cat "$T/up.out")"; fi
done

# Packages scripts/check holds a verdict of are left out by whole name and the rest judged as a part of the suite;
# with all of them left out the proof does not start. A followed gate lists what the jail-tagged binaries are built of.
mkdir -p "$T/up/bin"
cat > "$T/up/bin/go" <<'STUB'
#!/usr/bin/env bash
echo 'go: downloading x.test/dep v1.0.0' >&2
[ "${STUB_LIST_RC:-0}" = 0 ] || { echo 'no go.mod' >&2; exit 1; }
case "$*" in *-json=*) echo "$*" ;; *) printf '%s\n' x.test/pfm x.test/pfm/internal/a x.test/pfm/internal/ab ;; esac
STUB
chmod +x "$T/up/bin/go"
proof_kept() { # proof_kept <label> <kept> <the step's lines, | between> <its marker or absent>
  rm -rf "$T/up/run"; mkdir "$T/up/run"
  (export PATH="$T/up/bin:$PATH" PFM_FENCE_GATE_PROOF_KEPT="$2" PFM_FENCE_GATE_FOLLOW=1 STUB_PROOF_GIVEN=1; up_case)
  local got; got="$(grep -E '^(OK|FAILSTEP|timing|FAILURES)' "$T/up.out" | paste -sd'|' -) $(cat "$T/up/run/timing.pfm.unit-proof" 2>/dev/null || echo absent)"
  if [ "$got" = "${3//@/$T/up/run} $4" ]; then ok "pfm.unit-proof: $1"; else bad "pfm.unit-proof: $1" "want: ${3//@/$T/up/run} $4" "got:  $got"; fi
}
proof_kept 'a kept package is left out by its whole name' 'x.test/pfm x.test/pfm/internal/a' \
  "OK pfm: unit proof — UNIT-PROOF GIVEN x.test/pfm/internal/ab|timing $T/up/pfm @ pfm.unit-proof 0|FAILURES=0" absent
eq_built="-C $T/up/pfm list -e -tags jail -test -deps -json=ImportPath,Dir,Deps,EmbedFiles,TestEmbedFiles,XTestEmbedFiles ./..."
if [ "$(cat "$T/up/run/unit-proof/built.json")" = "$eq_built" ]; then ok 'pfm.unit-proof: a followed gate lists what every jail-tagged test binary is built of'
else bad 'pfm.unit-proof, built.json' "want: $eq_built" "got:  $(cat "$T/up/run/unit-proof/built.json")"; fi
proof_kept 'every package kept leaves nothing to run' 'x.test/pfm x.test/pfm/internal/a x.test/pfm/internal/ab' \
  'OK pfm: unit proof — every package kept|FAILURES=0' kept
STUB_LIST_RC=1 proof_kept 'a package list go cannot give is red, never everything kept' x.test/pfm \
  'FAILSTEP pfm: unit proof NOT RUN — go list failed: no go.mod|FAILURES=1' red

# A followed gate's step runs as its row in gate-blind.tsv says; the view itself is tracked-view_test.sh's.
mkdir -p "$T/gv/infra/fence" "$T/gv/scripts/check"
printf '%s\n' '# a	whole	git	x' 'whole\..*	whole	nogit	docs' 'inside	inside	git	docs' > "$T/gv/infra/fence/gate-blind.tsv"
printf 'echo "view $*"\n' > "$T/gv/infra/fence/tracked-view.sh"
got="$(REPO_ROOT="$T/gv"; a_step() { echo "function $* in ${TRACKED_VIEW_STEP:-no view}"; }
  checks_gate_view whole.x bash f 'a b'; checks_gate_view whole.x a_step 1; checks_gate_view inside a_step 2; checks_gate_view other a_step 3)"
want="view --step whole.x $T/gv -- bash f a b
view --step whole.x $T/gv -- bash $T/gv/scripts/check/catalogue.sh a_step 1
function 2 in inside
function 3 in no view"
if [ "$got" = "$want" ]; then ok 'gate view: a command whole in the view, a function through the catalogue, a step with its own view, one without a row'
else bad 'gate view' "want: $want" "got:  $got"; fi

# checks_gate_fixture, Go kinds: the fixture package run through a stubbed go, then the shared report
# and the failure pointers on the stream it wrote.
go() {
  printf 'go %s | PFM_PROFILE_FIXTURE=%s ARTIFACT=%s\n' "$*" "${PFM_PROFILE_FIXTURE-unset}" "${PFM_TEST_ARTIFACT_DIR-unset}" >> "$T/go.calls"
  printf '{"Action":"fail","Package":"stub"}\n'
  return "${STUB_GO_RC:-1}"
}
fixture_go_case() { # fixture_go_case <step kind> <PFM_PROFILE_FIXTURE> <-timeout>
  local rd="$T/fixture-run-$1" json="$T/fixture-run-$1/fixture-$1.json" root="$T/fixture-run-$1/profile/fixture-$1"
  mkdir -p "$rd"; : > "$STUB_EVENTS"; : > "$T/go.calls"; FAILURES=0
  export STUB_FAILURES_OUT="  PROFILE github.com/rezzminator/professor/pfm/internal/testjail/testdata/profilefixture: $root/internal_testjail_testdata_profilefixture.9/exit/DIAGNOSIS.txt"
  checks_gate_fixture "$1" "$rd" >"$T/fixture-$1.out" 2>&1
  unset STUB_FAILURES_OUT
  if [ "$(cat "$T/go.calls")" = "go -C $T/fx/pfm test -count=1 -json -timeout $3 ./internal/testjail/testdata/profilefixture/ | PFM_PROFILE_FIXTURE=$2 ARTIFACT=$root" ] &&
    [ "$(cat "$json")" = '{"Action":"fail","Package":"stub"}' ] && [ "$FAILURES" -eq 1 ] &&
    [ "$(cat "$STUB_EVENTS")" = "$(printf 'go_test_report %s\nreport failures %s %s' "$json" "$json" "$root")" ] &&
    [ "$(grep -v '^  PROFILE ' "$T/fixture-$1.out")" = "FAILSTEP fixture: go $2 red (expected)" ] &&
    grep -Fxq "  PROFILE github.com/rezzminator/professor/pfm/internal/testjail/testdata/profilefixture: $root/internal_testjail_testdata_profilefixture.9/exit/DIAGNOSIS.txt" "$T/fixture-$1.out" &&
    [ -z "${PFM_PROFILE_FIXTURE+x}${PFM_TEST_ARTIFACT_DIR+x}" ]; then
    ok "fixture.$1: go test -timeout $3 on the profile fixture in mode $2 profiling into profile/fixture-$1, its stream kept in the run dir, red, then the report and the failure pointers over that root"
  else bad "fixture.$1" "$(cat "$T/go.calls")" "$(cat "$STUB_EVENTS")" "$(cat "$T/fixture-$1.out")"; fi
}
fixture_go_case go-fail fail 2m
fixture_go_case go-hang hang 20s
fixture_go_case go-slow slow 5m
checks_gate_fixture no-such-kind "$T/fixture-run" >"$T/fixture-unknown.out" 2>&1
if grep -Fxq "FAILSTEP fixture: unknown kind 'no-such-kind'" "$T/fixture-unknown.out"; then
  ok 'an unknown fixture kind is a named red step, never a silent pass'
else bad 'unknown fixture kind' "$(cat "$T/fixture-unknown.out")"; fi

# checks_pfm_e2e: the dev.sh rows (stubbed) run inside the e2e.load span with the artifact dir.
pfm_e2e_rows() {
  wait_event "load-start sample --out $2/e2e.load" "load-failed sample --out $2/e2e.load"
  printf 'rows %s %s %s\n' "$1" "$2" "${PFM_TEST_ARTIFACT_DIR:-unset}" >> "$STUB_EVENTS"
}
: > "$STUB_EVENTS"
export STUB_FAILURES_OUT="  PROFILE github.com/rezzminator/professor/pfm/e2e: no bundle — $cur/profile/e2e.7/summary.json (event exit, exit 1)"
checks_pfm_e2e "$T/fx/pfm" "$cur" >"$T/e2e.out"
unset STUB_FAILURES_OUT
if [ "$(event_words)" = 'load-start rows load-stop report' ] &&
  grep -Fxq "load-start sample --out $cur/e2e.load" "$STUB_EVENTS" &&
  grep -Fxq "rows $T/fx/pfm $cur $cur/profile" "$STUB_EVENTS" &&
  grep -Fxq "report failures $cur/e2e.json $cur/profile" "$STUB_EVENTS" &&
  grep -Fxq "  PROFILE github.com/rezzminator/professor/pfm/e2e: no bundle — $cur/profile/e2e.7/summary.json (event exit, exit 1)" "$T/e2e.out"; then
  ok 'e2e: load sampled over the rows, profiled into <run>/profile, failure pointers for e2e.json'
else bad 'e2e wrapper' "$(cat "$STUB_EVENTS")" "$(cat "$T/e2e.out")"; fi
: > "$STUB_EVENTS"
export STUB_LOAD_FAIL=1
checks_pfm_e2e "$T/fx/pfm" "$cur" >"$T/e2e-noload.out" 2>&1
unset STUB_LOAD_FAIL
if grep -q '^rows ' "$STUB_EVENTS" && grep -Eq '^  PROFILE e2e.load NOT RECORDED — test-shard.sh sample exit 2 \(its stderr above\)$' "$T/e2e-noload.out"; then
  ok 'a load sampler that cannot start is one line, and the e2e rows still run'
else bad 'e2e load failure' "$(cat "$STUB_EVENTS")" "$(cat "$T/e2e-noload.out")"; fi

# checks_pfm_race: the named race tests under cgo's -race, their stream kept in the run dir and
# profiled into its own root <run>/profile/race (never pfm.unit's processes of the same packages), then a pass event demanded of every named test: a renamed, skipped or
# unbuilt test is a red step naming it, never a green "no tests to run".
race_pass() { printf '{"Action":"pass","Package":"github.com/rezzminator/professor/pfm/%s","Test":"%s"}\n' "$1" "$2"; }
# The cases read the list checks.sh holds, so a test joining it changes no case here; the guarded suites
# must be on it (the wrong-package and missing cases below name them).
race_all="$CHECKS_PFM_RACE_TESTS"
race_n="$(wc -l <<< "$race_all" | tr -d ' ')"
race_regex="^($(cut -d' ' -f2 <<< "$race_all" | paste -sd'|' -))\$"
race_pkgs="$(cut -d' ' -f1 <<< "$race_all" | sort -u | sed 's|.*|./&/|' | paste -sd' ' -)"
race_case() { # race_case <label> <expected FAILSTEP line or empty> <stream: "pkg test" pass lines, or ABSENT>
  local label="$1" want="$2" stream="$3" rd="$T/race-run" pkg test want_failures=0
  [ -z "$want" ] || want_failures=1
  rm -rf "$rd"; mkdir -p "$rd"; : > "$STUB_EVENTS"; : > "$T/unit.calls"; FAILURES=0
  if [ "$stream" != ABSENT ]; then
    while read -r pkg test; do race_pass "$pkg" "$test"; done <<< "$stream" > "$rd/race.json"
  fi
  checks_pfm_race "$T/fx/pfm" "$rd" >"$T/race.out" 2>&1
  if grep -Fq "$rd/profile/race pfm: go test -race (race regressions) -- checks_tracked_view bash -c" "$T/unit.calls" &&
    grep -Fq 'CGO_ENABLED=1 go -C "$1" test -race -count="$PFM_FENCE_TEST_COUNT" -json -timeout "$PFM_FENCE_RACE_TIMEOUT" -run "$2" "${@:4}" > "$3"' "$T/unit.calls" &&
    grep -Fq "_ $T/fx/pfm $race_regex $rd/race.json $race_pkgs" "$T/unit.calls" &&
    [ "$(cat "$STUB_EVENTS")" = "$(printf 'go_test_report %s\nreport failures %s %s' "$rd/race.json" "$rd/race.json" "$rd/profile/race")" ] &&
    [ "$(grep -v '^  PROFILE ' "$T/race.out")" = "$want" ] && [ -z "${PFM_TEST_ARTIFACT_DIR+x}" ] &&
    [ "$FAILURES" -eq "$want_failures" ]; then
    ok "pfm.race: $label"
  else bad "pfm.race: $label" "$(cat "$T/unit.calls")" "$(cat "$STUB_EVENTS")" "$(cat "$T/race.out")" "FAILURES=$FAILURES"; fi
}
race_case 'every named test passed under -race with cgo on: green' '' "$race_all"
race_case 'a named test with no pass event (skipped, renamed, never built) is red by name' \
  "FAILSTEP pfm: race — 1 of $race_n named test(s) never passed: internal/installer TestClaudeMCPLockProtectsSlowBackup" \
  "$(grep -v TestClaudeMCPLockProtectsSlowBackup <<< "$race_all")"
race_case 'a pass in the wrong package does not stand in for the named one' \
  "FAILSTEP pfm: race — 1 of $race_n named test(s) never passed: internal/installer TestMCPWritePreservesAnEditDuringBackup" \
  "$(sed 's|^internal/installer TestMCPWritePreservesAnEditDuringBackup$|internal/store TestMCPWritePreservesAnEditDuringBackup|' <<< "$race_all")"
race_case 'no stream at all: every named test is named as never passed' \
  "FAILSTEP pfm: race — $race_n of $race_n named test(s) never passed: $(paste -sd, - <<< "$race_all" | sed 's/,/, /g')" ABSENT
# No C compiler (an image built without gcc): the step is red as a missing toolchain and runs no go test,
# never a "never passed" list that reads like a renamed suite.
: > "$STUB_EVENTS"; : > "$T/unit.calls"; : > "$T/need.calls"; FAILURES=0
(
  need_tool() { printf '%s\n' "$*" >> "$T/need.calls"; [ "$1" != gcc ] || { fail_step "$2: TOOLCHAIN-MISSING — '$1' not on PATH"; return 1; }; }
  checks_pfm_race "$T/fx/pfm" "$T/race-run" >"$T/race-nogcc.out" 2>&1
  printf 'FAILURES=%s\n' "$FAILURES" >> "$T/race-nogcc.out"
)
if grep -Fxq 'gcc pfm' "$T/need.calls" && [ ! -s "$T/unit.calls" ] && [ ! -s "$STUB_EVENTS" ] &&
  [ "$(cat "$T/race-nogcc.out")" = "$(printf "FAILSTEP pfm: TOOLCHAIN-MISSING — 'gcc' not on PATH\nFAILURES=1")" ]; then
  ok 'pfm.race: no C compiler is a missing toolchain by name, and no go test runs'
else bad 'pfm.race: no gcc' "$(cat "$T/need.calls")" "$(cat "$T/unit.calls")" "$(cat "$STUB_EVENTS")" "$(cat "$T/race-nogcc.out")"; fi

# checks_pfm_test (iso test pfm): unit and e2e profiled into the one run dir it makes.
: > "$STUB_EVENTS"; : > "$T/unit.calls"
(
  checks_pfm_unit_proof() { printf 'proof %s\n' "$*" >> "$STUB_EVENTS"; }
  PFM_TEST_TIMING_DIR="$T/serial" checks_pfm_test "$T/fx/pfm" >"$T/serial.out"
  printf '%s\n' "$TIMING_RUN_LAST" > "$T/serial.last"
)
TIMING_RUN_LAST="$(cat "$T/serial.last")"
serial_run="$(ls -d "$T/serial"/run.* | head -1)"
if grep -Fq "$serial_run/profile pfm: go test -- checks_tracked_view bash $T/fx/pfm/scripts/test-shard.sh run --out $serial_run/unit.json" "$T/unit.calls" &&
  grep -Fxq "rows $T/fx/pfm $serial_run $serial_run/profile" "$STUB_EVENTS" &&
  grep -Fxq "proof $T/fx/pfm $serial_run -race" "$STUB_EVENTS"; then
  ok 'iso test pfm runs the jail, unit and e2e tests, profiled into its run dir'
else bad 'serial test rows' "$(cat "$T/unit.calls")" "$(cat "$STUB_EVENTS")"; fi
if [ "${TIMING_RUN_LAST:-}" = "$serial_run" ]; then
  ok 'checks_pfm_test records the run dir it made for the RUN DIR line'
else bad 'checks_pfm_test run-dir record' "recorded: ${TIMING_RUN_LAST:-<none>}" "made: $serial_run"; fi

export MIRROR_CALLS="$T/mirror.calls"

mkdir -p "$REPO_ROOT/templates/global"
printf '%s\n' '{"version":1,"codex":{"modelMap":{"smart":"fixture-model"}}}' > "$REPO_ROOT/templates/global/engine-sync.json"
# checks_templates_mirrors_generate and _opencode: engine-sync, built from the mounted source onto
# $TMP_BASE/engine-sync/engine-sync, checks and builds the mirrors; a failed build is its own red line.
cat > "$T/es-stub" <<'SH'
#!/bin/sh
printf '%s\n' "$*" >> "$MIRROR_CALLS"
es_home="$HOME"; es_prev=""
for es_arg; do [ "$es_prev" != --home ] || es_home="$es_arg"; es_prev="$es_arg"; done
if [ -f "$es_home/.claude/engine-sync.json" ]; then
  cat "$es_home/.claude/engine-sync.json" > "$MIRROR_CALLS.policy"
else printf 'missing\n' > "$MIRROR_CALLS.policy"; fi
case "$1" in
  check) [ "${STUB_ES_CHECK_RC:-0}" -eq 0 ] || echo "STALE AGENTS.md"; exit "${STUB_ES_CHECK_RC:-0}" ;;
  build) exit "${STUB_ES_BUILD_RC:-0}" ;;
  global) # renders each name in STUB_ES_RENDER into the --home it is given, as the real binary does
    while [ $# -gt 0 ]; do [ "$1" = --home ] && home="$2"; [ "$1" = --source-repo ] && srcrepo="$2"; shift; done
    printf 'HOME=%s XDG_CONFIG_HOME=%s XDG_STATE_HOME=%s XDG_DATA_HOME=%s ENGINE_SYNC_HOME=%s ENGINE_SYNC_STATE=%s CODEX_HOME=%s\n' \
      "$HOME" "${XDG_CONFIG_HOME-unset}" "${XDG_STATE_HOME-unset}" "${XDG_DATA_HOME-unset}" \
      "${ENGINE_SYNC_HOME-unset}" "${ENGINE_SYNC_STATE-unset}" "${CODEX_HOME-unset}" > "$MIRROR_CALLS.env"
    if [ -f "$home/.claude/engine-sync.json" ]; then
      cat "$home/.claude/engine-sync.json" > "$MIRROR_CALLS.policy"
    else printf 'missing\n' > "$MIRROR_CALLS.policy"; fi
    if [ "${STUB_ES_GLOBAL_RC:-0}" -ne 0 ]; then
      echo 'engine-sync global: beta-max.md: variant "beta-max" from beta.md: "replace" text "ghost" occurs 0 times in the body, want exactly 1'
      exit "$STUB_ES_GLOBAL_RC"
    fi
    mkdir -p "$home/.claude/agents" "$home/.codex/agents"
    if [ "${STUB_ES_DRIFT:-0}" -ne 0 ]; then # exit 0 with a named drift: the check must still go red
      echo 'SECTION-DRIFT beta-max: beta.md § Budget changed since pinned (pin sha256:a, now sha256:b) — review the override, then run engine-sync variants pin beta-max'
    fi
    if [ "${STUB_ES_UNKNOWN:-0}" -ne 0 ]; then # exit 0 with the OpenCode renderer's warning for a server it cannot grant
      for tool in mcp__handoff-compaction__handoff_compaction mcp__handoff-compaction__handoff_compaction mcp__nosuch__x; do
        echo "skip    unknown MCP server in tool $tool in $home/agents/beta.md — no configured or project .mcp.json server serves it; it stays denied"
      done
    fi
    if [ "${STUB_ES_UNMAPPED:-0}" -ne 0 ]; then # exit 0 with the OpenCode renderer's warning for a model alias its modelMap lacks
      echo "warn    unmapped OpenCode model alias \"claude-sonnet-5-5\" in $home/agents/beta.md — model omitted"
    fi
    for f in "$srcrepo"/templates/global/agents/*.md; do # a source naming a server no policy serves warns, as the real renderer does
      [ -f "$f" ] || continue
      for tool in $(grep -o 'mcp__nosuch__[a-z_]*' "$f"); do
        echo "skip    unknown MCP server in tool $tool in $f — no configured or project .mcp.json server serves it; it stays denied"
      done
    done
    for n in $STUB_ES_RENDER; do
      printf 'x\n' > "$home/gen-$n.md"; printf 'x\n' > "$home/.codex/agents/$n.toml"; ln -s "$home/gen-$n.md" "$home/.claude/agents/$n.md"
    done
    for n in $STUB_ES_CLAUDE_ONLY; do # a derived agent whose engines block turns Codex off: a Claude link and no Codex role
      printf -- '---\nengines:\n  codex: false\n---\n' > "$home/gen-$n.md"; ln -s "$home/gen-$n.md" "$home/.claude/agents/$n.md"
    done ;;
  *) exit "${STUB_ES_OPENCODE_RC:-0}" ;;
esac
SH
chmod +x "$T/es-stub"
es_bin="$TMP_BASE/engine-sync/engine-sync"
es_case() { # es_case <function> [VAR=value…]: run it with engine_sync_build stubbed; output in $T/es.out
  local fn="$1"; shift
  : > "$MIRROR_CALLS"; : > "$T/es-build.calls"; : > "$T/es-stage.calls"; : > "$MIRROR_CALLS.policy"; FAILURES=0
  rm -rf "$TMP_BASE/engine-sync/mirror-tree" "$TMP_BASE/engine-sync/mirror-tree.built" "$es_bin" "$es_bin.ok"
  (
    unset PFM_DEV_REPO_GIT_DIR PFM_DEV_REPO_WORK_TREE # the fence's own tree must never answer for the fixture's git
    [ $# -eq 0 ] || export "$@"
    engine_sync_build() {
      printf 'engine_sync_build %s\n' "$*" >> "$T/es-build.calls"
      [ "${STUB_ES_BIN_RC:-0}" -eq 0 ] || { echo 'engine-sync: source unavailable: fixture' >&2; return 1; }
      mkdir -p "$(dirname "$1")" && cp "$T/es-stub" "$1"
    }
    checks_mirror_tree_stage() { # the staging has its own test below; here it only names the tree
      printf 'stage %s\n' "$1" >> "$T/es-stage.calls"
      [ "${STUB_ES_STAGE_RC:-0}" -eq 0 ] || { echo 'mirror tree: fixture could not stage' >&2; return 1; }
      mkdir -p "$1"
    }
    # Every mirror gate but the generation reads the tree it built: ready unless a case says otherwise.
    if [ "$fn" != checks_templates_mirrors_generate ] && [ -z "${MIRROR_UNBUILT:-}" ]; then
      mkdir -p "$(checks_mirror_tree)" && : > "$(checks_mirror_tree).built"
    fi
    "$fn"
    echo "FAILURES=$FAILURES"
  ) >"$T/es.out" 2>&1
}
es_case checks_templates_mirrors_generate
if [ "$(cat "$MIRROR_CALLS")" = "build $TMP_BASE/engine-sync/mirror-tree" ] && [ "$(cat "$T/es-build.calls")" = "engine_sync_build $es_bin" ] &&
  [ "$(cat "$T/es-stage.calls")" = "stage $TMP_BASE/engine-sync/mirror-tree" ] && [ -f "$TMP_BASE/engine-sync/mirror-tree.built" ] &&
  cmp -s "$REPO_ROOT/templates/global/engine-sync.json" "$MIRROR_CALLS.policy" &&
  grep -Fq 'engine mirrors generated from the tree under test' "$T/es.out" && grep -Fxq 'FAILURES=0' "$T/es.out"; then
  ok 'mirror generation stages the tree under test and builds both mirrors there with the engine-sync it built and the tree'"'"'s policy'
else bad 'mirror generation, current' "$(cat "$T/es-build.calls")" "$(cat "$MIRROR_CALLS")" "$(cat "$T/es.out")"; fi
es_case checks_templates_mirrors_generate STUB_ES_BUILD_RC=1
if [ "$(cat "$MIRROR_CALLS")" = "build $TMP_BASE/engine-sync/mirror-tree" ] && [ ! -e "$TMP_BASE/engine-sync/mirror-tree.built" ] &&
  grep -Fq 'mirror generation FAILED (engine-sync build exit 1)' "$T/es.out" && grep -Fq 'no mirror gate below is a verdict on the tree' "$T/es.out" &&
  grep -Fxq 'FAILURES=1' "$T/es.out"; then
  ok 'a tree whose mirrors do not build is one red step, and no later mirror gate reads a half-built tree'
else bad 'mirror generation, build failure' "$(cat "$MIRROR_CALLS")" "$(cat "$T/es.out")"; fi
es_case checks_templates_mirrors_generate STUB_ES_STAGE_RC=1
if [ ! -s "$MIRROR_CALLS" ] && [ ! -e "$TMP_BASE/engine-sync/mirror-tree.built" ] &&
  grep -Fq 'mirror generation could not run — the tree under test could not be staged' "$T/es.out" && grep -Fxq 'FAILURES=1' "$T/es.out"; then
  ok 'a tree that cannot be staged is named, and engine-sync builds nothing'
else bad 'mirror generation, staging failure' "$(cat "$MIRROR_CALLS")" "$(cat "$T/es.out")"; fi
# The staging itself: the tree under test is copied as it is — tracked, deleted-tracked and untracked
# files — and nothing a host build left in it (the stale mirrors) or a submodule's checkout comes along.
stage_repo="$T/stage-repo"; rm -rf "$stage_repo"; mkdir -p "$stage_repo/src" "$stage_repo/.codex/agents"
(
  cd "$stage_repo" || exit 1
  git init -q . && git -c user.name=t -c user.email=t@example.invalid commit -q --allow-empty -m base
  printf '/AGENTS.md\n.codex/agents/\n' > .gitignore
  printf 'kept\n' > src/tracked.txt; printf 'gone\n' > src/deleted.txt
  git add .gitignore src && git -c user.name=t -c user.email=t@example.invalid commit -q -m files
  git update-index --add --cacheinfo 160000,"$(git rev-parse HEAD)",sub
  rm src/deleted.txt; printf 'new\n' > src/untracked.txt
  mkdir -p sub && printf 'foreign\n' > sub/inside.txt
  printf 'stale host mirror\n' > AGENTS.md; printf 'stale\n' > .codex/agents/old.toml
) >/dev/null 2>&1
stage_out="$T/stage.out"; stage_dest="$T/stage-dest"
if ( REPO_ROOT="$stage_repo"; unset PFM_DEV_REPO_GIT_DIR PFM_DEV_REPO_WORK_TREE; checks_mirror_tree_stage "$stage_dest" ) >"$stage_out" 2>&1 &&
  [ "$(cat "$stage_dest/src/tracked.txt")" = kept ] && [ "$(cat "$stage_dest/src/untracked.txt")" = new ] &&
  [ ! -e "$stage_dest/src/deleted.txt" ] && [ ! -e "$stage_dest/AGENTS.md" ] && [ ! -e "$stage_dest/.codex/agents/old.toml" ] &&
  [ ! -e "$stage_dest/sub" ] && git -C "$stage_dest" ls-files | grep -Fxq src/untracked.txt; then
  ok 'the mirror tree holds the tree under test as it is: untracked files in, stale host mirrors and submodule checkouts out'
else bad 'mirror tree staging' "$(cat "$stage_out")" "$(find "$stage_dest" -not -path '*/.git/*' 2>&1)"; fi
es_case checks_templates_mirrors_generate STUB_ES_BIN_RC=1
if [ ! -s "$MIRROR_CALLS" ] && grep -Fxq 'engine-sync: source unavailable: fixture' "$T/es.out" &&
  grep -Fxq 'FAILSTEP mirror generation could not run — the engine-sync binary could not be built (see above); no mirror gate below is a verdict on the tree' "$T/es.out" &&
  grep -Fxq 'FAILURES=1' "$T/es.out"; then
  ok 'an engine-sync binary that cannot be built is named, and no mirror command runs'
else bad 'mirror generation, no binary' "$(cat "$MIRROR_CALLS")" "$(cat "$T/es.out")"; fi
mv "$REPO_ROOT/templates/global/engine-sync.json" "$T/saved-policy.json"
es_case checks_templates_mirrors_generate
if [ ! -s "$MIRROR_CALLS" ] &&
  grep -Fq 'mirror generation could not run — the machine policy could not be staged' "$T/es.out" && grep -Fxq 'FAILURES=1' "$T/es.out"; then
  ok 'mirror generation reports an unreadable machine policy before checking mirrors'
else bad 'mirror generation, unreadable policy' "$(cat "$MIRROR_CALLS")" "$(cat "$T/es.out")"; fi
mv "$T/saved-policy.json" "$REPO_ROOT/templates/global/engine-sync.json"
roster_case() {
  es_case roster_probe "$@"
}
roster_probe() {
  node() {
    printf '%s %s %s\n' "${ENGINE_SYNC_BIN:-unset}" "${HOME:-unset}" "$*" > "$T/roster.calls"
    if [ -f "$HOME/.claude/engine-sync.json" ]; then
      cp "$HOME/.claude/engine-sync.json" "$T/roster.policy" || return 1
    else printf 'unstaged\n' > "$T/roster.policy"; fi
    return "${STUB_ROSTER_RC:-0}"
  }
  node_test_suite() { printf '%s shards=%s\n' "$*" "${NODE_TEST_SHARDS:-unset}" > "$T/roster.tests"; }
  checks_templates_mirrors_roster
}
: > "$T/roster.calls"; : > "$T/roster.tests"
roster_case
if [ "$(cat "$T/roster.calls")" = "$es_bin $TMP_BASE/engine-sync/mirror-home scripts/check-agent-roster.mjs" ] &&
  cmp -s "$REPO_ROOT/templates/global/engine-sync.json" "$T/roster.policy" &&
  [ "$(cat "$T/roster.tests")" = "generated agent rosters $TMP_BASE/templates/agent-roster.tap scripts/check-agent-roster.test.mjs shards=8" ] && grep -Fxq 'FAILURES=0' "$T/es.out"; then
  ok 'roster uses the mirror compiler and staged mirror-home machine policy and runs its regression suite as eight shards'
else bad 'roster effective config handoff' "$(cat "$T/roster.calls")" "$(cat "$T/roster.tests")" "$(cat "$T/es.out")"; fi
roster_case STUB_ROSTER_RC=2
if grep -Fq 'FAILSTEP agent roster ERROR' "$T/es.out" && grep -Fxq 'FAILURES=1' "$T/es.out"; then
  ok 'roster config ERROR remains distinct from a roster mismatch at the gate'
else bad 'roster config error' "$(cat "$T/es.out")"; fi
roster_case MIRROR_UNBUILT=1
if grep -Fq 'FAILSTEP agent roster NOT GENERATED — the mirrors were not generated from the tree under test' "$T/es.out" && grep -Fxq 'FAILURES=1' "$T/es.out"; then
  ok 'roster without a generated mirror tree is NOT GENERATED, and reads no host mirror'
else bad 'roster without a mirror tree' "$(cat "$T/es.out")"; fi
es_case checks_templates_mirrors_opencode MIRROR_UNBUILT=1
if [ ! -s "$MIRROR_CALLS" ] && grep -Fxq 'FAILSTEP opencode mirror NOT CHECKED — the mirrors were not generated from the tree under test (see the generation step above)' "$T/es.out" && grep -Fxq 'FAILURES=1' "$T/es.out"; then
  ok 'the opencode check without a generated mirror tree is NOT CHECKED, never a pass'
else bad 'opencode without a mirror tree' "$(cat "$MIRROR_CALLS")" "$(cat "$T/es.out")"; fi
roster_case STUB_ROSTER_RC=3
if grep -Fq 'FAILSTEP agent roster NOT GENERATED' "$T/es.out" && grep -Fxq 'FAILURES=1' "$T/es.out"; then
  ok 'roster on absent mirrors is NOT GENERATED, never a missing source role'
else bad 'roster not generated' "$(cat "$T/es.out")"; fi
for roster_state in '4|GAP install|inventory toolchain gap' '5|SOURCE REJECTED|inventory source rejection'; do
  IFS='|' read -r roster_rc roster_label roster_reason <<<"$roster_state"
  roster_case "STUB_ROSTER_RC=$roster_rc"
  if grep -Fq "FAILSTEP agent roster $roster_label" "$T/es.out" && grep -Fxq 'FAILURES=1' "$T/es.out"; then
    ok "roster $roster_reason has its own gate classification"
  else bad "roster $roster_reason" "$(cat "$T/es.out")"; fi
done
mv "$REPO_ROOT/templates/global/engine-sync.json" "$T/saved-roster-policy.json"
roster_case
if grep -Fq 'FAILSTEP agent roster ERROR' "$T/es.out" && grep -Fxq 'FAILURES=1' "$T/es.out"; then
  ok 'roster reports policy staging failure as ERROR'
else bad 'roster policy staging error' "$(cat "$T/es.out")"; fi
mv "$T/saved-roster-policy.json" "$REPO_ROOT/templates/global/engine-sync.json"
# checks_templates_generated_agents: every machine agent-file declaration is rendered by the
# engine-sync it built into a jail home; a render error, a short count and an unbuilt binary are each one red step.
mkdir -p "$REPO_ROOT/templates/global/agents"
git -C "$REPO_ROOT" init -q # the step asks git which files are ignored; untracked fixture files are ones git would track
ga_sources() {
  mkdir -p "$REPO_ROOT/templates/global/agents"
  for n in alpha-pro beta-max gamma-lite; do
    printf -- '---\nname: %s\nfrom: %s\n---\n' "$n" "${n%-*}" > "$REPO_ROOT/templates/global/agents/$n.md"
  done
  mkdir -p "$REPO_ROOT/templates/global/agents/shared"
  printf -- '---\nmodel: smart\n---\n' > "$REPO_ROOT/templates/global/agents/shared/base.md"
}
ga_sources
# The fixture owns its scanner; the real compiler remains stubbed at its boundary.
mkdir -p "$REPO_ROOT/scripts"
if [ -f "${SUT%/*}/../../scripts/agent-source-inventory.py" ]; then
  cp "${SUT%/*}/../../scripts/agent-source-inventory.py" "$REPO_ROOT/scripts/agent-source-inventory.py"
fi
# pfm's agent inventory fixture, as the tree under test would track it.
ga_fixture() {
  mkdir -p "$REPO_ROOT/pfm/internal/testjail/testdata"
  (cd "$REPO_ROOT" && python3 -I scripts/agent-source-inventory.py templates/global/agents) \
    > "$REPO_ROOT/pfm/internal/testjail/testdata/global-agents.json"
}
ga_fixture
ga_names='alpha-pro beta-max gamma-lite'
ga_count=3
ga_jailed() { [ -z "$(ls -A "$TMP_BASE/engine-sync" | grep '^generated-agents\.')" ]; } # no jail left under $TMP_BASE
es_case checks_templates_generated_agents "STUB_ES_RENDER=$ga_names" HOME=/real-home XDG_CONFIG_HOME=/real-home/.config \
  XDG_STATE_HOME=/real-home/.local/state XDG_DATA_HOME=/real-home/.local/share ENGINE_SYNC_HOME=/real-home/es \
  ENGINE_SYNC_STATE=/real-home/es-state CODEX_HOME=/real-home/.codex
if [ "$(wc -l < "$MIRROR_CALLS" | tr -d ' ')" -eq 1 ] && [ "$(cat "$T/es-build.calls")" = "engine_sync_build $es_bin" ] &&
  [[ "$(cat "$MIRROR_CALLS")" == "global --home $TMP_BASE/engine-sync/generated-agents."*"/home --source-repo $TMP_BASE/engine-sync/generated-agents."*"/src --claude-config-dir $TMP_BASE/engine-sync/generated-agents."*"/home/.claude --codex-home $TMP_BASE/engine-sync/generated-agents."*"/home/.codex --capability gpt-agents" ]] &&
  [[ "$(cat "$MIRROR_CALLS.env")" == "HOME=$TMP_BASE/engine-sync/generated-agents."*"/home XDG_CONFIG_HOME=unset XDG_STATE_HOME=unset XDG_DATA_HOME=unset ENGINE_SYNC_HOME=unset ENGINE_SYNC_STATE=unset CODEX_HOME=unset" ]] &&
  grep -Fq "all $ga_count generated agent(s) render through engine-sync into a jail home" "$T/es.out" && grep -Fxq 'FAILURES=0' "$T/es.out" &&
  cmp -s "$MIRROR_CALLS.policy" "$REPO_ROOT/templates/global/engine-sync.json" && ga_jailed; then
  ok "generated agents: every declaration renders into a jail home that no caller's HOME, XDG, engine-sync or Codex variable reaches, the count is named, the jail is removed ($ga_count)"
else bad 'generated agents, rendered' "$(cat "$MIRROR_CALLS")" "$(cat "$MIRROR_CALLS.env")" "$(cat "$T/es.out")"; fi
cp "$REPO_ROOT/pfm/internal/testjail/testdata/global-agents.json" "$T/global-agents.json"
printf '[]\n' > "$REPO_ROOT/pfm/internal/testjail/testdata/global-agents.json"
es_case checks_templates_generated_agents "STUB_ES_RENDER=$ga_names"
if grep -Fxq 'FAILSTEP agent inventory fixture is stale: python3 -I scripts/agent-source-inventory.py templates/global/agents > pfm/internal/testjail/testdata/global-agents.json' "$T/es.out" &&
  grep -Fq "all $ga_count generated agent(s) render through engine-sync into a jail home" "$T/es.out" &&
  grep -Fxq 'FAILURES=1' "$T/es.out" && ga_jailed; then
  ok 'an agent inventory fixture that differs from a fresh inventory is one red line naming its regeneration, the render still judged'
else bad 'generated agents, stale inventory fixture' "$(cat "$T/es.out")"; fi
cp "$T/global-agents.json" "$REPO_ROOT/pfm/internal/testjail/testdata/global-agents.json"
es_case checks_templates_generated_agents STUB_ES_GLOBAL_RC=1
if grep -Fq 'variant "beta-max" from beta.md' "$T/es.out" &&
  grep -Fq 'FAILSTEP generated agents FAILED to render (engine-sync global exit 1; declaration named in the error: beta-max)' "$T/es.out" &&
  grep -Fxq 'FAILURES=1' "$T/es.out" && ga_jailed; then
  ok 'a render error is one red step that names the declaration, and the jail is removed'
else bad 'generated agents, render error' "$(cat "$T/es.out")"; fi
short="${ga_names#* }"
es_case checks_templates_generated_agents "STUB_ES_RENDER=$short"
if grep -Fq "FAILSTEP generated agents: $((ga_count - 1)) of $ga_count declaration(s) rendered — missing: ${ga_names%% *}" "$T/es.out" &&
  grep -Fxq 'FAILURES=1' "$T/es.out" && ga_jailed; then
  ok 'a rendered count short of the declared count is red and names the missing declaration, and the jail is removed'
else bad 'generated agents, short count' "$(cat "$T/es.out")"; fi
es_case checks_templates_generated_agents "STUB_ES_RENDER="
if grep -Fq "FAILSTEP generated agents: 0 of $ga_count declaration(s) rendered — missing: " "$T/es.out" && grep -Fxq 'FAILURES=1' "$T/es.out"; then
  ok 'an engine-sync that renders nothing is red, never clean'
else bad 'generated agents, none rendered' "$(cat "$T/es.out")"; fi
es_case checks_templates_generated_agents "STUB_ES_RENDER=${ga_names% *}" STUB_ES_CLAUDE_ONLY="${ga_names##* }"
if grep -Fq "all $ga_count generated agent(s) render through engine-sync into a jail home" "$T/es.out" && grep -Fxq 'FAILURES=0' "$T/es.out" && ga_jailed; then
  ok 'a derived agent whose engines block turns Codex off renders as a Claude link alone'
else bad 'generated agents, Claude-only declaration' "$(cat "$T/es.out")"; fi
es_case checks_templates_generated_agents "STUB_ES_RENDER=$ga_names" STUB_ES_DRIFT=1
if grep -Fq 'SECTION-DRIFT beta-max' "$T/es.out" &&
  grep -Fq 'FAILSTEP generated agents FAILED to render (engine-sync global exit 1; declaration named in the error: beta-max)' "$T/es.out" &&
  grep -Fxq 'FAILURES=1' "$T/es.out" && ga_jailed; then
  ok 'a SECTION-DRIFT is red and names the declaration even when engine-sync exits 0'
else bad 'generated agents, drift' "$(cat "$T/es.out")"; fi
es_case checks_templates_generated_agents "STUB_ES_RENDER=$ga_names" STUB_ES_UNKNOWN=1
if grep -Eq '^ *2 skip    unknown MCP server in tool mcp__handoff-compaction__handoff_compaction in ' "$T/es.out" &&
  grep -Fq 'FAILSTEP generated agents: engine-sync dropped MCP tools from OpenCode twins (2 distinct' "$T/es.out" &&
  ! grep -Fq 'generated agents FAILED to render' "$T/es.out" && grep -Fxq 'FAILURES=1' "$T/es.out" && ga_jailed; then
  ok 'an unknown-MCP-server warning from an exit-0 render is red and names each server and its count, never a clean render'
else bad 'generated agents, unknown MCP server' "$(cat "$T/es.out")"; fi
es_case checks_templates_generated_agents "STUB_ES_RENDER=$ga_names" STUB_ES_UNMAPPED=1
if grep -Fq 'unmapped OpenCode model alias "claude-sonnet-5-5" in ' "$T/es.out" &&
  grep -Fq 'FAILSTEP generated agents: engine-sync omitted the model of an OpenCode twin (1 distinct' "$T/es.out" &&
  ! grep -Fq 'generated agents FAILED to render' "$T/es.out" && grep -Fxq 'FAILURES=1' "$T/es.out" && ga_jailed; then
  ok 'an unmapped-model-alias warning from an exit-0 render is red and names the alias, never a clean render'
else bad 'generated agents, unmapped model alias' "$(cat "$T/es.out")"; fi
es_case checks_templates_generated_agents STUB_ES_BIN_RC=1
if [ ! -s "$MIRROR_CALLS" ] &&
  grep -Fxq 'FAILSTEP generated agents NOT RENDERED — the engine-sync binary could not be built (see above)' "$T/es.out" &&
  grep -Fxq 'FAILURES=1' "$T/es.out"; then
  ok 'generated agents without an engine-sync binary are NOT RENDERED, never a pass'
else bad 'generated agents, no binary' "$(cat "$MIRROR_CALLS")" "$(cat "$T/es.out")"; fi
ga_dir="$REPO_ROOT/templates/global/agents"
for ga_state in missing unparseable empty invalid; do
  rm -rf "$ga_dir"
  case "$ga_state" in
    missing) ga_want="FAILSTEP generated agents NOT RENDERED — $ga_dir is missing, so nothing was looked up" ;;
    unparseable) mkdir -p "$ga_dir"; printf -- '---\nfrom: [\n---\n' > "$ga_dir/broken.md"; ga_want='FAILSTEP generated agents NOT RENDERED — agent sources do not parse: ' ;;
    empty) mkdir -p "$ga_dir"; ga_fixture; ga_want='FAILSTEP generated agents NOT RENDERED — agent sources hold no agent, so nothing could render' ;;
    invalid) mkdir -p "$ga_dir"; printf -- '---\nfrom: []\n---\n' > "$ga_dir/broken.md"; ga_want='FAILSTEP generated agents NOT RENDERED — agent sources do not parse: ' ;;
  esac
  es_case checks_templates_generated_agents "STUB_ES_RENDER=$ga_names"
  if [ ! -s "$MIRROR_CALLS" ] && grep -Fq "$ga_want" "$T/es.out" && grep -Fxq 'FAILURES=1' "$T/es.out" && ga_jailed; then
    ok "agent sources ($ga_state) are NOT RENDERED, red, with engine-sync never run"
  else bad "generated agents, $ga_state source" "$(cat "$MIRROR_CALLS")" "$(cat "$T/es.out")"; fi
done
# Agents without one declaration still render: the twins' warnings and an orphan render are judged.
rm -rf "$ga_dir"; mkdir -p "$ga_dir"; printf -- '---\nname: solo\n---\n' > "$ga_dir/solo.md"; ga_fixture
es_case checks_templates_generated_agents STUB_ES_RENDER=
if [ -s "$MIRROR_CALLS" ] && grep -Fq 'the agent sources carry no declaration' "$T/es.out" && grep -Fxq 'FAILURES=0' "$T/es.out" && ga_jailed; then
  ok 'agent sources with no declaration render and pass'
else bad 'generated agents, no declaration' "$(cat "$MIRROR_CALLS")" "$(cat "$T/es.out")"; fi
es_case checks_templates_generated_agents STUB_ES_RENDER= STUB_ES_UNMAPPED=1
if grep -Fq 'FAILSTEP generated agents: engine-sync omitted the model' "$T/es.out" && grep -Fxq 'FAILURES=1' "$T/es.out" && ga_jailed; then
  ok 'an unmapped model alias is red without a declaration too'
else bad 'generated agents, no declaration, unmapped alias' "$(cat "$T/es.out")"; fi
rm -rf "$ga_dir"; ga_sources; ga_fixture
# Preserve the inventory producer's exit status and visible error class independently.
cp "$REPO_ROOT/scripts/agent-source-inventory.py" "$T/generated-inventory.py"
for ga_failure in \
  '1|agent-source-inventory: REJECTED — fixture source rejection|agent sources do not parse: ' \
  '2|agent-source-inventory: ERROR — fixture lookup failure|agent source lookup failed (exit 2): ' \
  '3|GAP install (agent source inventory is missing: PyYAML)|' \
  '1|agent-source-inventory: ERROR — inconsistent status|agent source lookup failed (exit 1): '; do
  IFS='|' read -r ga_rc ga_error ga_label <<<"$ga_failure"
  printf 'import sys\nprint(%s, file=sys.stderr)\nsys.exit(%s)\n' "\"$ga_error\"" "$ga_rc" > "$REPO_ROOT/scripts/agent-source-inventory.py"
  es_case checks_templates_generated_agents "STUB_ES_RENDER=$ga_names"
  if grep -Fxq "FAILSTEP generated agents NOT RENDERED — $ga_label$ga_error" "$T/es.out" &&
    grep -Fxq 'FAILURES=1' "$T/es.out"; then
    ok "generated agent inventory status $ga_rc retains its failure class"
  else bad "generated agent inventory status $ga_rc failure class" "$(cat "$T/es.out")"; fi
done
cp "$T/generated-inventory.py" "$REPO_ROOT/scripts/agent-source-inventory.py"
ga_without_python() { need_tool() { [ "$1" != python3 ]; }; checks_templates_generated_agents; }
es_case ga_without_python "STUB_ES_RENDER=$ga_names"
if [ ! -s "$MIRROR_CALLS" ] && [ ! -s "$T/es-build.calls" ] &&
  grep -Fxq 'FAILSTEP generated agents NOT RENDERED — the toolchain is missing' "$T/es.out" && grep -Fxq 'FAILURES=1' "$T/es.out"; then
  ok 'generated agents without python3 are NOT RENDERED, nothing built or run'
else bad 'generated agents, no python3' "$(cat "$T/es-build.calls")" "$(cat "$T/es.out")"; fi
es_case checks_templates_mirrors_opencode
want="$(printf '%s\n%s' \
  "opencode check $TMP_BASE/engine-sync/mirror-tree --home $TMP_BASE/engine-sync/opencode-verify-home" \
  "opencode doctor $TMP_BASE/engine-sync/mirror-tree --home $TMP_BASE/engine-sync/opencode-verify-home")"
if [ "$(cat "$MIRROR_CALLS")" = "$want" ] && [ "$(cat "$T/es-build.calls")" = "engine_sync_build $es_bin" ] &&
  cmp -s "$REPO_ROOT/templates/global/engine-sync.json" "$MIRROR_CALLS.policy" &&
  grep -Fq 'opencode mirror parseable and current against the tree under test' "$T/es.out" && grep -Fxq 'FAILURES=0' "$T/es.out"; then
  ok 'the opencode mirror is checked and doctored by the engine-sync it built, under its own scratch home'
else bad 'opencode mirror' "$(cat "$T/es-build.calls")" "$(cat "$MIRROR_CALLS")" "$(cat "$T/es.out")"; fi
es_case checks_templates_mirrors_opencode STUB_ES_OPENCODE_RC=1
if grep -Fxq "FAILSTEP opencode mirror FAILED — the mirror generated from the tree under test does not check (see above)" "$T/es.out" && grep -Fxq 'FAILURES=1' "$T/es.out"; then
  ok 'a failing opencode check names the tree'"'"'s own mirror, not the host'"'"'s'
else bad 'opencode mirror failure' "$(cat "$MIRROR_CALLS")" "$(cat "$T/es.out")"; fi
es_case checks_templates_mirrors_opencode STUB_ES_BIN_RC=1
if [ ! -s "$MIRROR_CALLS" ] &&
  grep -Fxq 'FAILSTEP opencode mirror NOT CHECKED — the engine-sync binary could not be built (see above)' "$T/es.out" &&
  grep -Fxq 'FAILURES=1' "$T/es.out"; then
  ok 'an opencode check without an engine-sync binary is NOT CHECKED, never a pass'
else bad 'opencode mirror, no binary' "$(cat "$MIRROR_CALLS")" "$(cat "$T/es.out")"; fi

# checks_templates_unit_script: one suite of .claude/scripts under its own label; a red suite is run's FAIL, so its status passes through.
out="$( ( run() { shift 2; printf 'run [%s]\n' "$*"; }; head_() { printf 'head [%s]\n' "$*"; }; REPO_ROOT=/repo; checks_templates_unit_script unit-path ) 2>&1 )"
if grep -Fxq 'run [bash /repo/scripts/test-unit-path.sh]' <<<"$out"; then
  ok 'the unit-path suite runs through bash'
else bad 'checks_templates_unit_script run' "$out"; fi
out="$( ( run() { return 3; }; head_() { :; }; REPO_ROOT=/repo; checks_templates_unit_script test; echo "rc=$?" ) 2>&1 )"
if [ "$out" = 'rc=3' ]; then ok "checks_templates_unit_script returns run's status, a red suite is not swallowed"
else bad 'checks_templates_unit_script red suite' "$out"; fi

# checks_templates (CI's iso test templates) calls each of the two unit-script suites once.
out="$( (
  for f in $(declare -F | awk '{print $3}' | grep '^checks_templates_'); do
    case "$f" in checks_templates_steps|checks_templates_step_serial) continue ;; esac
    eval "$f() { printf '%s%s\\n' '$f' \"\${*:+ \$*}\"; }"
  done
  checks_templates
) 2>&1 )"
for n in test gate unit-path; do
  if [ "$(grep -Fxc "checks_templates_unit_script $n" <<<"$out")" -eq 1 ]; then
    ok "the serial list calls the $n suite once"
  else bad "the serial list calls the $n suite once" "$out"; fi
done

# The RUN DIR line (dev.sh's EXIT trap, so it is the output's last line): the run dir this invocation
# made, by its HOST path — inside the fence /pfm-timing is the bind of PFM_TEST_TIMING_HOST.
run_report() { # run_report <TIMING_RUN_LAST> <PFM_TEST_TIMING_HOST> <PFM_TEST_RUN_NOTE> <TIMING_RUN_NOTE>
  TIMING_RUN_LAST="$1" PFM_TEST_TIMING_DIR=/pfm-timing PFM_TEST_TIMING_HOST="$2" PFM_TEST_RUN_NOTE="$3" TIMING_RUN_NOTE="$4" \
    timing_run_report 2>&1
}
out="$(run_report /pfm-timing/run.abc123 /tmp/gate-tip/timing '' '')"
if [ "$out" = 'RUN DIR: /tmp/gate-tip/timing/run.abc123' ]; then
  ok 'RUN DIR names the host path when PFM_TEST_TIMING_HOST is set'
else bad 'RUN DIR host path' "$out"; fi
out="$(run_report /pfm-timing/run.abc123 '' '' '')"
if [ "$out" = 'RUN DIR: /pfm-timing/run.abc123' ]; then
  ok 'RUN DIR names the run dir as made when PFM_TEST_TIMING_HOST is unset (a host run)'
else bad 'RUN DIR without host' "$out"; fi
out="$(run_report '' /tmp/gate-tip/timing '' '')"
if [ -z "$out" ]; then
  ok 'no run dir made, no RUN DIR line'
else bad 'RUN DIR with no run dir' "$out"; fi
rm -f "$T/run-note"
out="$(run_report /pfm-timing/run.abc123 /tmp/gate-tip/timing "$T/run-note" '')"
if [ -z "$out" ] && [ "$(cat "$T/run-note" 2>/dev/null)" = /tmp/gate-tip/timing/run.abc123 ]; then
  ok 'under dev.sh iso the fence hands the host path to the note and leaves the line to the host'
else bad 'RUN DIR note write' "stdout: $out" "note: $(cat "$T/run-note" 2>&1)"; fi
out="$(run_report '' '' '' "$T/run-note")"
if [ "$out" = 'RUN DIR: /tmp/gate-tip/timing/run.abc123' ] && [ ! -e "$T/run-note" ]; then
  ok 'the host prints the note it was handed as the RUN DIR line and removes the note'
else bad 'RUN DIR note read' "$out" "$(ls -l "$T/run-note" 2>&1)"; fi
: > "$T/run-note"
out="$(run_report '' '' '' "$T/run-note")"
if [ -z "$out" ] && [ ! -e "$T/run-note" ]; then
  ok 'an empty note (the fence made no run dir) prints nothing and is removed'
else bad 'RUN DIR empty note' "$out" "$(ls -l "$T/run-note" 2>&1)"; fi
out="$(run_report /pfm-timing/run.abc123 /tmp/gate-tip/timing "$T/no-such-dir/run-note" '')"
if [ "$(printf '%s\n' "$out" | tail -1)" = 'RUN DIR: /tmp/gate-tip/timing/run.abc123' ] && [[ "$out" == *"$T/no-such-dir/run-note could not be written"* ]]; then
  ok 'a note that cannot be written is named and the fence prints the line itself'
else bad 'RUN DIR unwritable note' "$out"; fi

# checks_templates_leak: a submodule's gitlink is another repository, counted as such, never scanned and never a deleted path.
leak_repo="$T/leak-submodule"
mkdir -p "$leak_repo/scripts" "$leak_repo/plugins/demo"
printf 'clean\n' > "$leak_repo/kept.md"
printf 'other repository\n' > "$leak_repo/plugins/demo/file.md"
cat > "$leak_repo/scripts/leak-check.sh" <<'STUB'
#!/usr/bin/env bash
shift; printf '%s\n' "$@" >> "$LEAK_FILES_OUT"
[ -z "${LEAK_STUB_NOTE:-}" ] || printf '%s\n' "$LEAK_STUB_NOTE" >&2
STUB
chmod +x "$leak_repo/scripts/leak-check.sh"
git -C "$leak_repo" init -q &&
  git -C "$leak_repo" add kept.md scripts/leak-check.sh &&
  git -C "$leak_repo" update-index --add --cacheinfo 160000,1111111111111111111111111111111111111111,plugins/demo &&
  git -C "$leak_repo" -c user.name=fixture -c user.email=fixture.invalid commit -qm fixture ||
  bad 'leak submodule fixture' 'git could not build the fixture repository'
leak_gate() {
  : > "$T/leak-files"
  (
    cd "$leak_repo" || exit 1
    repo_git() { git "$@"; }; run() { :; }; head_() { :; }; info() { :; }
    ok() { printf 'ok [%s]\n' "$*"; }; fail_step() { printf 'fail [%s]\n' "$*"; }
    TMP_BASE="$T/leak-tmp" LEAK_FILES_OUT="$T/leak-files" checks_templates_leak
  ) 2>&1
}
leak_clean='ok [leak-check clean (2 file(s): the whole tracked tree plus 0 changed, 0 deleted path(s) skipped, 1 submodule(s) left to their own repository'"'"'s gate)]'
leak_scanned="$(printf 'kept.md\nscripts/leak-check.sh')"
out="$(leak_gate)"
if [ "$out" = "$leak_clean" ] && [ "$(cat "$T/leak-files" 2>&1)" = "$leak_scanned" ]; then
  ok 'the leak gate scans the tracked files and counts a submodule as its own repository, not a deleted path'
else bad 'leak gate submodule' "$out" "$(cat "$T/leak-files" 2>&1)"; fi
# F6: a scan run under the explicit `!structural-only` policy applied no private denylist; its row says so,
# and the denylist row's text stays as it was.
leak_structural_note='leak-check: PRIVATE COVERAGE SKIPPED — explicit structural-only policy; scanning 4 structural pattern(s)'
out="$(LEAK_STUB_NOTE="$leak_structural_note" leak_gate)"
if [[ "$out" == *'ok [leak-check clean (STRUCTURAL-ONLY: the private denylist was NOT applied — 2 file(s):'* && "$out" != *"$leak_clean"* ]]; then
  ok 'F6: the leak row names a structural-only scan, distinct from the denylist row'
else bad 'F6: structural-only leak row' "$out"; fi
# The same plugin once it holds commits its gitlink lacks: status names the gitlink as changed, still neither scanned nor deleted.
git -C "$leak_repo/plugins/demo" init -q &&
  git -C "$leak_repo/plugins/demo" add file.md &&
  git -C "$leak_repo/plugins/demo" -c user.name=fixture -c user.email=fixture.invalid commit -qm plugin ||
  bad 'leak submodule commits fixture' 'git could not commit inside the fixture plugin'
status="$(git -C "$leak_repo" status --porcelain 2>&1)"
out="$(leak_gate)"
if [ "$status" = ' M plugins/demo' ] && [ "$out" = "$leak_clean" ] && [ "$(cat "$T/leak-files" 2>&1)" = "$leak_scanned" ]; then
  ok 'a submodule with new commits is a changed gitlink, never a changed file or a deleted path'
else bad 'leak gate submodule with new commits' "$status" "$out" "$(cat "$T/leak-files" 2>&1)"; fi

# F7: the generated-marker row carries the script's own count line, so a run that examined nothing reads as one.
marker_repo="$T/marker-row"
mkdir -p "$marker_repo/scripts"
marker_gate() { # marker_gate <script body>
  printf '%s\n' "$1" > "$marker_repo/scripts/check-codex-markers.mjs"
  (
    cd "$marker_repo" || exit 1
    head_() { :; }; node_test_suite() { :; }
    ok() { printf 'ok [%s]\n' "$*"; }; fail_step() { printf 'fail [%s]\n' "$*"; }
    checks_mirror_tree() { echo "$marker_repo"; }; checks_mirror_tree_ready() { return 0; }
    checks_templates_mirrors_marker
  ) 2>&1
}
out="$(marker_gate 'console.log("codex marker claim OK — 0 marked file(s) (0 tracked, 0 generated mirror), 0 orphans");')"
if [[ "$out" == *'ok [every marked file has a live source; every tracked symlink a tracked target — codex marker claim OK — 0 marked file(s) (0 tracked, 0 generated mirror), 0 orphans]'* ]]; then
  ok 'F7: the marker row shows how many marked files the script examined'
else bad 'F7: marker row count' "$out"; fi
out="$(marker_gate 'console.error("FAIL ORPHAN x"); process.exit(1);')"
if [[ "$out" == *'FAIL ORPHAN x'* && "$out" == *'fail [codex marker claim FAILED'* && "$out" != *'ok ['* ]]; then
  ok 'F7: a failing marker script fails the row and its output is shown'
else bad 'F7: marker row failure' "$out"; fi

# A sampler still bootstrapping may not yet honor TERM. Its emitted header
# is the existing readiness door: real sampler.sh emits it once it holds every stop.
# The stub stays in its bootstrap (TERM ignored) until the gate is seen polling for the header (a sleep
# of its readiness wait under the driver); a stop sent during the bootstrap is lost and hangs the driver.
mkdir -p "$T/boot"
cat > "$T/boot/sampler.sh" <<'SH'
trap '' TERM
printf started > "$1/started"
. "$3"
gate_polls() { pgrep -P "$PPID" -x sleep > /dev/null; }
shtest_wait_until "the gate polls the bootstrapping sampler's readiness" gate_polls
# The first stop is lost, as a trapping bash can lose one: the second ends it.
trap 'if [ -f "$1/lost" ]; then printf stopped > "$1/stopped"; exit 0; fi; : > "$1/lost"' TERM
printf 'epoch_s\n' > "$1/resources.tsv"
exec {boot_fd}<> <(:)
while :; do read -r -u "$boot_fd" _; done
SH
cat > "$T/boot/driver.sh" <<'SH'
source "$1"
. "$3"
bash "$2/sampler.sh" "$2" "$3" &
pid=$!
trap 'kill -KILL "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true' EXIT
shtest_wait_until "the stub sampler starts" test -f "$2/started" || exit 2
gate_resources_stop "$pid" "$2"
[[ -f "$2/stopped" && -s "$2/resources.tsv" ]] || exit 3
# One that ignores every stop is killed and said so, its record judged missing.
bash -c 'trap "" TERM; . "$1"; : > "$2/deaf"; shtest_hold deaf-sampler' _ "$3" "$2" &
pid=$!
shtest_wait_until "the deaf sampler ignores TERM" test -f "$2/deaf" || exit 2
PFM_FENCE_SAMPLER_READY_TICKS=1
[[ "$(gate_resources_stop "$pid" "$2" 2>/dev/null)" == *'PROFILE resources: sampler.sh ignored every stop and was killed'* ]]
SH
bash "$T/boot/driver.sh" "$SUT" "$T/boot" "$(dirname -- "${BASH_SOURCE[0]}")/../../../scripts/shtest-wait.sh" > "$T/boot/out" 2>&1 &
boot_driver=$!
if shtest_wait_gone "the boot driver ends" "$boot_driver"; then wait "$boot_driver"; boot_rc=$?; else boot_rc=hung; kill -TERM "$boot_driver" 2>/dev/null; fi
if [ "$boot_rc" = 0 ]; then
  ok 'sampler stop waits for the readiness header, asks again after a lost stop and kills a deaf sampler'
else
  bad 'sampler stop waits for the readiness header, asks again after a lost stop and kills a deaf sampler' "rc=$boot_rc" "$(cat "$T/boot/out")"
fi
# A tracked templates/generated/agents file no fresh render produces (an
# orphan, or a render the sources moved past) is a red step naming it; the
# hand-written templates/generated/README.md beside agents/ is never compared.
mkdir -p "$REPO_ROOT/templates/generated/agents"
printf -- '---\nname: ghost\n---\n' > "$REPO_ROOT/templates/generated/agents/ghost.md"
printf -- '# templates/generated\n' > "$REPO_ROOT/templates/generated/README.md"
es_case checks_templates_generated_agents "STUB_ES_RENDER=$ga_names"
if grep -Fq 'ghost.md' "$T/es.out" && ! grep -Fq 'README.md' "$T/es.out" &&
  grep -Fq 'FAILSTEP generated agents: tracked templates/generated/agents differs from a fresh render — run pfm install and commit templates/generated/agents' "$T/es.out" &&
  grep -Fxq 'FAILURES=1' "$T/es.out" && ga_jailed; then
  ok "generated agents: a tracked generated agent no fresh render produces is red and named, the README beside agents/ never"
else
  bad "generated agents, tracked generated drift" "$(cat "$T/es.out")"
fi
rm -rf "$REPO_ROOT/templates/generated"
# A gitignored local-only agent is never judged: its declaration, its unknown MCP tool and its
# generated twin reach neither the render, the warnings nor the stale comparison.
printf 'templates/global/agents/local-*.md\ntemplates/generated/agents/local-*.md\n' > "$REPO_ROOT/.gitignore"
printf -- '---\nname: local-pro\nfrom: local\ntools: Read, mcp__nosuch__x\n---\n' > "$REPO_ROOT/templates/global/agents/local-pro.md"
mkdir -p "$REPO_ROOT/templates/generated/agents"
printf -- '---\nname: local-pro\n---\n' > "$REPO_ROOT/templates/generated/agents/local-pro.md"
es_case checks_templates_generated_agents "STUB_ES_RENDER=$ga_names local-pro"
if grep -Fq "all $ga_count generated agent(s) render through engine-sync into a jail home" "$T/es.out" &&
  ! grep -Fq 'local-pro' "$T/es.out" && ! grep -Fq 'unknown MCP server' "$T/es.out" && grep -Fxq 'FAILURES=0' "$T/es.out" && ga_jailed; then
  ok 'generated agents: a gitignored local-only agent and its generated twin are never declared, rendered or compared'
else bad 'generated agents, gitignored local agent' "$(cat "$T/es.out")"; fi
# The same filter keeps every file git would track in the comparison.
printf -- '---\nname: ghost\n---\n' > "$REPO_ROOT/templates/generated/agents/ghost.md"
es_case checks_templates_generated_agents "STUB_ES_RENDER=$ga_names"
if grep -Fq "Only in $REPO_ROOT/templates/generated/agents: ghost.md" "$T/es.out" && ! grep -Fq 'local-pro' "$T/es.out" &&
  grep -Fq 'FAILSTEP generated agents: tracked templates/generated/agents differs from a fresh render' "$T/es.out" &&
  grep -Fxq 'FAILURES=1' "$T/es.out" && ga_jailed; then
  ok 'generated agents: beside an ignored twin, an unignored orphan is still red and named at its repository path'
else bad 'generated agents, orphan beside an ignored twin' "$(cat "$T/es.out")"; fi
# A git that cannot list the ignored files is red: never a judgment of everything or of nothing.
es_case checks_templates_generated_agents "STUB_ES_RENDER=$ga_names" PFM_DEV_REPO_GIT_DIR="$T/no-such-git" PFM_DEV_REPO_WORK_TREE="$REPO_ROOT"
if [ ! -s "$MIRROR_CALLS" ] && grep -Fq 'FAILSTEP generated agents NOT RENDERED — git could not list the ignored files under templates/' "$T/es.out" &&
  grep -Fxq 'FAILURES=1' "$T/es.out" && ga_jailed; then
  ok 'generated agents: a failed git listing of ignored files is NOT RENDERED, red, with engine-sync never run'
else bad 'generated agents, git listing failure' "$(cat "$MIRROR_CALLS")" "$(cat "$T/es.out")"; fi
rm -rf "$REPO_ROOT/templates/generated" "$REPO_ROOT/.git" && rm -f "$REPO_ROOT/.gitignore" "$REPO_ROOT/templates/global/agents/local-pro.md"
# checks_templates_harness_prompts: the fleet prompts the tree under test composes equal the tracked
# pfm/harness-prompts/generated; a stale, missing or orphan file is one red line naming each, and a
# composer that cannot be built or run, or composes no engine, is a red line of its own.
hp_tracked="$REPO_ROOT/pfm/harness-prompts/generated"
[ ! -e "$hp_tracked" ] || mv "$hp_tracked" "$T/hp-saved" # the tree's own files come back at the end
cat > "$T/hp-composer" <<'SH'
#!/usr/bin/env bash
# The fixture composer: per engine STUB_HP_ENGINES names, a file "{engine} prompt" and its "composed" line.
printf 'compose %s\n' "$*" >> "$HP_CALLS"
[ "${STUB_HP_RC:-0}" -eq 0 ] || { echo 'harness-prompts-compose: read share/head.md: fixture' >&2; exit "$STUB_HP_RC"; }
mkdir -p "$2/pfm/harness-prompts/generated" || exit 1
for e in ${STUB_HP_ENGINES-claude codex opencode}; do
  printf '%s prompt\n' "$e" > "$2/pfm/harness-prompts/generated/$e.md" && echo "composed $2/pfm/harness-prompts/generated/$e.md"
done
SH
chmod +x "$T/hp-composer"
export HP_CALLS="$T/hp.calls"
hp_case() { # hp_case <function> [VAR=value…]: run it with the composer build stubbed; output in $T/hp.out
  local fn="$1"; shift
  : > "$HP_CALLS"; FAILURES=0
  (
    [ $# -eq 0 ] || export "$@"
    ok() { printf 'OK %s\n' "$*"; } # the step's green line, kept apart from this suite's own count
    checks_harness_prompts_composer_build() {
      [ "${STUB_HP_BUILD_RC:-0}" -eq 0 ] || { echo 'cmd/harness-prompts-compose: fixture compile error' >&2; return 1; }
      cp "$T/hp-composer" "$1"
    }
    "$fn"
    echo "FAILURES=$FAILURES"
  ) >"$T/hp.out" 2>&1
}
hp_jailed() { [ -z "$(ls -A "$TMP_BASE/harness-prompts" 2>/dev/null)" ]; } # no scratch left under $TMP_BASE
hp_plant() { rm -rf "$hp_tracked" && mkdir -p "$hp_tracked" && for e in claude codex opencode; do printf '%s prompt\n' "$e" > "$hp_tracked/$e.md"; done; }
hp_fix='— recompose from the checkout root (go -C pfm run ./cmd/harness-prompts-compose "$PWD" "$PWD"), then commit pfm/harness-prompts/generated'
hp_plant
hp_case checks_templates_harness_prompts
if [[ "$(cat "$HP_CALLS")" == "compose $REPO_ROOT $TMP_BASE/harness-prompts/compose."*"/out" ]] &&
  grep -Fxq 'OK fleet prompts: all 3 tracked file(s) under pfm/harness-prompts/generated equal a fresh composition (claude.md, codex.md, opencode.md)' "$T/hp.out" &&
  grep -Fxq 'FAILURES=0' "$T/hp.out" && hp_jailed; then
  ok 'fleet prompts: tracked files equal to a fresh composition of the tree under test are green, each named, the scratch removed'
else bad 'fleet prompts, current' "$(cat "$HP_CALLS")" "$(cat "$T/hp.out")"; fi
for hp_row in \
  'stale|printf "edited by hand\n" > "$hp_tracked/codex.md"|(stale: codex.md)' \
  'missing|rm -f "$hp_tracked/opencode.md"|(missing: opencode.md)' \
  'orphan|printf "x\n" > "$hp_tracked/gemini.md"|(orphan: gemini.md)' \
  'every kind|printf "edited\n" > "$hp_tracked/claude.md"; rm -f "$hp_tracked/codex.md"; printf "x\n" > "$hp_tracked/.retired.md"|(stale: claude.md; missing: codex.md; orphan: .retired.md)' \
  'no directory|rm -rf "$hp_tracked"|(missing: claude.md, codex.md, opencode.md)'; do
  IFS='|' read -r hp_state hp_setup hp_want <<<"$hp_row"
  hp_plant && eval "$hp_setup"
  hp_case checks_templates_harness_prompts
  if grep -Fxq "FAILSTEP fleet prompts: pfm/harness-prompts/generated differs from a fresh composition $hp_want $hp_fix" "$T/hp.out" &&
    grep -Fxq 'FAILURES=1' "$T/hp.out" && hp_jailed; then
    ok "fleet prompts ($hp_state): one red line naming each file, with the fix"
  else bad "fleet prompts, $hp_state" "expected: FAILSTEP … $hp_want $hp_fix" "$(cat "$T/hp.out")"; fi
done
hp_plant && printf 'edited by hand\n' > "$hp_tracked/codex.md"
hp_case checks_templates_harness_prompts
if grep -Fxq -- '-edited by hand' "$T/hp.out" && grep -Fxq -- '+codex prompt' "$T/hp.out"; then
  ok 'fleet prompts: a stale file prints its diff against the fresh composition'
else bad 'fleet prompts, stale diff' "$(cat "$T/hp.out")"; fi
hp_plant
hp_without_go() { need_tool() { [ "$1" != go ]; }; checks_templates_harness_prompts; }
for hp_row in \
  "build|checks_templates_harness_prompts|STUB_HP_BUILD_RC=1|FAILSTEP fleet prompts NOT COMPOSED — the composer could not be built from pfm/cmd/harness-prompts-compose (see above)" \
  "run|checks_templates_harness_prompts|STUB_HP_RC=3|FAILSTEP fleet prompts NOT COMPOSED — the composer failed (exit 3, see above)" \
  "zero engines|checks_templates_harness_prompts|STUB_HP_ENGINES=|FAILSTEP fleet prompts NOT COMPOSED — the composer composed no engine's prompt, so nothing was compared" \
  "no go|hp_without_go|STUB_HP_UNUSED=1|FAILSTEP fleet prompts NOT COMPOSED — the go toolchain is missing"; do
  IFS='|' read -r hp_state hp_fn hp_env hp_want <<<"$hp_row"
  hp_case "$hp_fn" "$hp_env"
  if grep -Fxq "$hp_want" "$T/hp.out" && grep -Fxq 'FAILURES=1' "$T/hp.out" && ! grep -Fq 'OK fleet prompts' "$T/hp.out" && hp_jailed; then
    ok "fleet prompts ($hp_state): the step's broken state is its own red line, never clean"
  else bad "fleet prompts, broken $hp_state" "expected: $hp_want" "$(cat "$T/hp.out")"; fi
done
rm -rf "$hp_tracked"
[ ! -e "$T/hp-saved" ] || mv "$T/hp-saved" "$hp_tracked"

# skill_unittest_sharded: the skill suites run in parallel shards; any red shard, a skip or no test stays visible.
mkdir -p "$T/shard/pkg"
cat > "$T/shard/pkg/a_test.py" <<'PY'
import unittest
class A(unittest.TestCase):
    def test_1(self): pass
    def test_2(self): pass
    def test_3(self): pass
PY
cat > "$T/shard/pkg/b_test.py" <<'PY'
import unittest
class B(unittest.TestCase):
    def test_1(self): pass
    def test_2(self): pass
PY
cat > "$T/shard/pkg/red_test.py" <<'PY'
import unittest
class R(unittest.TestCase):
    def test_ok(self): pass
    def test_red(self): self.fail("planted red")
PY
cat > "$T/shard/pkg/skip_test.py" <<'PY'
import unittest
class S(unittest.TestCase):
    def test_ok(self): pass
    @unittest.skip("planted skip")
    def test_skip(self): pass
PY
printf '' > "$T/shard/pkg/empty_test.py"
if (cd "$T/shard" && SKILL_TEST_SHARDS=3 skill_unittest_sharded "$T/shard/green.out" pkg/a_test.py pkg/b_test.py) &&
  [ "$(grep -c '^SHARD ' "$T/shard/green.out")" -eq 3 ] && grep -Fxq 'Ran 5 tests' "$T/shard/green.out" &&
  [ "$(tail -1 "$T/shard/green.out")" = OK ]; then
  ok 'skill shards: 5 tests over 3 shards aggregate to Ran 5 tests, OK'
else bad 'skill shards green' "$(cat "$T/shard/green.out" 2>&1)"; fi
if ! (cd "$T/shard" && SKILL_TEST_SHARDS=2 skill_unittest_sharded "$T/shard/red.out" pkg/a_test.py pkg/red_test.py) &&
  grep -Fq 'planted red' "$T/shard/red.out" && [[ "$(tail -1 "$T/shard/red.out")" == 'FAILED (shards='* ]]; then
  ok 'skill shards: one red test makes the run non-zero, FAILED, with its trace'
else bad 'skill shards red' "$(cat "$T/shard/red.out" 2>&1)"; fi
if (cd "$T/shard" && skill_unittest_sharded "$T/shard/skip.out" pkg/skip_test.py) &&
  grep -Eq 'skipped=[1-9]' "$T/shard/skip.out"; then
  ok 'skill shards: a skipped test still reads skipped=N for the step to refuse'
else bad 'skill shards skip' "$(cat "$T/shard/skip.out" 2>&1)"; fi
if ! (cd "$T/shard" && skill_unittest_sharded "$T/shard/none.out" pkg/empty_test.py) &&
  grep -Fxq 'Ran 0 tests' "$T/shard/none.out"; then
  ok 'skill shards: a file with no test is Ran 0 tests and non-zero'
else bad 'skill shards none' "$(cat "$T/shard/none.out" 2>&1)"; fi
if ! (cd "$T/shard" && skill_unittest_sharded "$T/shard/missing.out" pkg/nope_test.py) &&
  ! grep -Fxq OK "$T/shard/missing.out"; then
  ok 'skill shards: an unimportable test file is red, never OK'
else bad 'skill shards missing' "$(cat "$T/shard/missing.out" 2>&1)"; fi

# checks_python_suite over the same files: only a suite that ran and passed is a green row.
while IFS='|' read -r files want; do
  rm -rf -- "${T:?}/shard/suite"
  mkdir -p "$T/shard/suite"
  for f in $files; do cp "$T/shard/pkg/$f" "$T/shard/suite/$f"; done
  got="$(cd "$T/shard" && TMP_BASE="$T/shard" && head_() { :; } && ok() { echo "ok $*"; } && fail_step() { echo "red $*"; } &&
    checks_python_suite 'planted suite' suite | grep -E '^(ok|red) ')"
  if [ "$got" = "$want" ]; then ok "python suite of '${files:-no file}' reads: ${want%% *}"
  else bad "python suite of '${files:-no file}'" "$got" "$want"; fi
done <<'ROWS'
a_test.py b_test.py|ok planted suite tests hold (Ran 5 tests)
a_test.py red_test.py|red planted suite tests FAILED — a behaviour regressed, or python3 could not run the suite (see output)
skip_test.py|red planted suite tests SKIPPED — a skipped test is a named gap, never a pass
empty_test.py|red planted suite tests NOT RUN — unittest ran zero tests; a green exit with no test is not a pass
|red planted suite tests NOT RUN — suite/ holds no *_test.py
ROWS

# checks_templates_output_styles: an outputStyle key, a style directory, an unreadable settings file
# or an unreadable git listing is red; only a tree with none of them passes.
os_repo="$T/output-styles"
mkdir -p "$os_repo/.claude" "$os_repo/templates/project"
printf '{"hooks":{}}\n' > "$os_repo/.claude/settings.json"
printf '{}\n' > "$os_repo/templates/project/settings.json"
git -C "$os_repo" init -q && git -C "$os_repo" add -A &&
  git -C "$os_repo" -c user.name=fixture -c user.email=fixture.invalid commit -qm fixture ||
  bad 'output-styles fixture' 'git could not build the fixture repository'
output_styles_gate() {
  (
    cd "$os_repo" || exit 1
    repo_git() { git "$@"; }; head_() { :; }
    ok() { printf 'ok [%s]\n' "$*"; }; fail_step() { printf 'fail [%s]\n' "$*"; }
    checks_templates_output_styles
  ) 2>&1
}
out="$(output_styles_gate)"
if [ "$out" = 'ok [no output style is tracked, on disk, or set in a settings file]' ]; then
  ok 'output styles: a tree with no style and no outputStyle key passes'
else bad 'output styles clean' "$out"; fi
printf '{"outputStyle":"Explanatory"}\n' > "$os_repo/templates/project/settings.json"
out="$(output_styles_gate)"
if [ "$out" = 'fail [templates/project/settings.json sets outputStyle — output styles are retired and every launch pins default]' ]; then
  ok 'output styles: a planted outputStyle key is red, naming its file'
else bad 'output styles planted key' "$out"; fi
printf '{}\n' > "$os_repo/templates/project/settings.json"
mkdir -p "$os_repo/.claude/output-styles" && printf 'x\n' > "$os_repo/.claude/output-styles/s.md"
git -C "$os_repo" add -A
out="$(output_styles_gate)"
if [[ "$out" == *'fail [tracked .claude/output-styles/ exists'* && "$out" == *'fail [.claude/output-styles exists on disk'* && "$out" != *'ok ['* ]]; then
  ok 'output styles: a tracked style directory is red, tracked and on disk'
else bad 'output styles directory' "$out"; fi
git -C "$os_repo" rm -rq --cached .claude/output-styles && rm -r "$os_repo/.claude/output-styles"
printf 'not json\n' > "$os_repo/.claude/settings.json"
out="$(output_styles_gate)"
if [[ "$out" == 'fail [.claude/settings.json could not be read as a JSON object (jq exit '*') — its outputStyle NOT CHECKED]' ]]; then
  ok 'output styles: an unreadable settings file is NOT CHECKED, never clean'
else bad 'output styles unreadable settings' "$out"; fi
out="$(cd "$os_repo" && repo_git() { return 128; }; head_() { :; }; ok() { printf 'ok [%s]\n' "$*"; }
  fail_step() { printf 'fail [%s]\n' "$*"; }; checks_templates_output_styles 2>&1)"
if [ "$out" = 'fail [output styles NOT CHECKED — the tracked-file list could not be read from git]' ]; then
  ok 'output styles: an unreadable git listing is NOT CHECKED, never clean'
else bad 'output styles git failure' "$out"; fi

shtest_end
