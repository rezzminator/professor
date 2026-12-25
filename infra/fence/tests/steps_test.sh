#!/usr/bin/env bash
set -uo pipefail
SHTEST_TAG=steps-test
source "$(dirname -- "${BASH_SOURCE[0]}")/../../../scripts/shtest.sh"
SUT="${STEPS_SUT:-$(dirname -- "${BASH_SOURCE[0]}")/../steps.sh}"
shtest_unset_gate_env # run nested under the gate's own stepprof wrapper, the suite starts from none of its knobs

if out="$(bash -c 'source "$1"; source "$2"' _ "$SUT" "$(dirname "$SUT")/checks.sh" 2>&1)" && [ -z "$out" ]; then
  ok 'source both: silent and successful'
else bad 'source both' "$out"; fi
source "$SUT"
if declare -F stepprof_run >/dev/null; then ok 'sourcing steps.sh defines stepprof_run'; else bad 'stepprof_run not defined after sourcing'; fi

# scripts/shtest.sh: the gate knobs a suite inherits from the gate's stepprof wrapper go, BASH_ENV stays.
# The set follows .claude/scripts/dev.sh and infra/fence/shared.sh: every NAME they hand the fence as
# `-e NAME=` from the timing-artifact comment through the end of dev.sh's `for knob in` loop (or shared.sh's
# `# end of the gate knobs` line), plus that loop's words; the literal names are the ones neither injects
# (a run's own profiling, sampler and history knobs, and the live-run count shared-run.sh exports).
REPO_ROOT="$(cd "$(dirname -- "${BASH_SOURCE[0]}")/../../.." && pwd)"
SHTEST_SH="$REPO_ROOT/scripts/shtest.sh"
DEV_SH="$REPO_ROOT/.claude/scripts/dev.sh"
SHARED_SH="$REPO_ROOT/infra/fence/shared.sh"
literal_knobs='PFM_TEST_ARTIFACT_DIR PFM_TEST_PROFILE_PARENT PFM_TEST_DEADLINE_EPOCH STEPPROF_PSI_DIR SAMPLER_INTERVAL_S SAMPLER_SPIN_ITERS SAMPLER_CGROUP_DIR SAMPLER_PROC_DIR PFM_GATE_HISTORY_DIR PFM_FENCE_CONCURRENT'
dev_knobs() { # dev_knobs <file>...: the injected names in order, one per line; rc 1 when a file yields none
  local names f
  for f in "$@"; do
    dev_knobs_of "$f" >/dev/null || return 1
  done
  names="$(for f in "$@"; do dev_knobs_of "$f"; done | awk '!seen[$0]++')"
  printf '%s\n' "$names"
}
dev_knobs_of() { # dev_knobs_of <file>
  local names
  names="$(awk '
    /# Only generated timing artifacts are writable|# Profiling, step-scheduling and gate-slice knobs/ { on = 1 }
    on && /# end of the gate knobs/ { exit }
    on {
      line = $0
      while (match(line, /-e "?[A-Z][A-Z0-9_]*=/)) {
        name = substr(line, RSTART, RLENGTH); sub(/^-e "?/, "", name); sub(/=$/, "", name)
        print name; line = substr(line, RSTART + RLENGTH)
      }
      if (line ~ /for knob in /) {
        sub(/.*for knob in /, "", line); sub(/; do.*/, "", line)
        n = split(line, words, " "); for (i = 1; i <= n; i++) print words[i]
      }
    }
    on && /^[[:space:]]*done[[:space:]]*$/ { exit }
  ' "$1" 2>/dev/null | awk '!seen[$0]++')"
  [ -n "$names" ] || return 1
  printf '%s\n' "$names"
}
if derived_knobs="$(dev_knobs "$DEV_SH" "$SHARED_SH")"; then
  missing=''
  for n in PFM_TEST_TIMING_HOST PFM_TEST_RUN_NOTE PFM_FENCE_CPUS PFM_FENCE_HEARTBEAT_S PFM_FENCE_TEST_P TESTFLAGS STEPS_JOBS STEPS_HEAVY_JOBS STEPS_BOUND_S STEPPROF_TRACE STEPPROF_GRACE_TICKS PFM_TEST_PROFILE PFM_GATE_FIXTURES; do
    grep -qx "$n" <<<"$derived_knobs" || missing="$missing $n"
  done
  if [ -z "$missing" ]; then ok 'the knob set derived from dev.sh and shared.sh holds the timing host, run note, fence caps, TESTFLAGS and the for-knob names'
  else bad 'the knob set derived from dev.sh' "missing:$missing"; fi
else
  derived_knobs=''
  bad 'derived no knob from dev.sh or shared.sh' "$DEV_SH $SHARED_SH"
fi
schema_knobs="$(fence_config_schema | cut -d'|' -f1)"
gate_knobs="$(printf '%s\n' $derived_knobs $literal_knobs $schema_knobs | awk '!seen[$0]++' | paste -sd' ' -)"
if out="$(
  for n in $gate_knobs; do export "$n=inherited"; done
  export BASH_ENV="$T/bash_env"
  shtest_unset_gate_env
  for n in $gate_knobs; do [ -z "${!n+x}" ] || { echo "still set: $n"; exit 1; }; done
  [ "${BASH_ENV:-}" = "$T/bash_env" ] || { echo "BASH_ENV is now '${BASH_ENV:-}'"; exit 1; }
)"; then
  ok 'shtest_unset_gate_env clears every gate and profiler knob and keeps BASH_ENV'
else bad 'shtest_unset_gate_env' "$out"; fi

# a command forked and TERMed before its exec runs this shell's inherited EXIT trap: it must not remove $T
# (a TERM taken before the exec is lost to the exec'd program, so the forked program ends on its own: the wait is bounded)
( eval "$(trap -p EXIT)"; exit 0 )
for ((i = 0; i < 20; i++)); do env true & forked=$!; kill -TERM "$forked"; { wait "$forked"; } 2>/dev/null; done
if [ -d "$T" ] && [ "$(trap -p EXIT)" ]; then
  ok 'a child that runs the sourcing shell EXIT trap, TERMed at once or not, leaves the suite scratch'
else bad 'a forked child removed the suite scratch dir'; mkdir -p "$T"; fi

# shtest_clean_also: the owning shell's EXIT removes $T and the named paths; a forked child running the trap removes neither
X="$T/clean-also-foreign"
foreign_out="$(bash -c 'SHTEST_TAG=clean-foreign; source "$1"; mkdir -p "$2"; shtest_clean_also "$2"
  ( eval "$(trap -p EXIT)"; exit 0 )
  if [ -d "$T" ] && [ -d "$2" ]; then echo kept; else echo removed; fi; echo "$T"' _ "$SHTEST_SH" "$X")"
foreign_t="$(tail -1 <<<"$foreign_out")"
if [ "$(head -1 <<<"$foreign_out")" = kept ] && [ -n "$foreign_t" ] && [ ! -e "$foreign_t" ] && [ ! -e "$X" ]; then
  ok 'shtest_clean_also: a forked child running its trap leaves the scratch and the named path, the owner still removes both at exit'
else bad 'shtest_clean_also foreign PID' "$foreign_out" "path $X: $(ls -d "$X" 2>&1)"; rm -rf -- "$foreign_t" "$X"; fi

# shtest_isolate_host: HOME is $T/home and git reads no host config, hook or signing setting
mkdir -p "$T/iso-hooks"
printf '[commit]\n\tgpgsign = true\n[core]\n\thooksPath = %s\n' "$T/iso-hooks" > "$T/iso-gitconfig"
printf '#!/bin/sh\nexit 1\n' > "$T/iso-hooks/pre-commit"; chmod +x "$T/iso-hooks/pre-commit"
mkdir -p "$T/iso-template/hooks" && cp "$T/iso-hooks/pre-commit" "$T/iso-template/hooks/pre-commit"
for setup in config environment template; do
  if out="$( (
    case "$setup" in
      config)
        export GIT_CONFIG_GLOBAL="$T/iso-gitconfig"
        git init -q "$T/iso-control" && ! git -C "$T/iso-control" -c user.name=t -c user.email=t@t commit -q --allow-empty -m x 2>/dev/null ||
          { echo "the fixture git config does not make a commit fail"; exit 1; }
        ;;
      environment)
        export GIT_DIR="$T/iso-control/.git" GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0="$T/iso-hooks"
        ;;
      template) export GIT_TEMPLATE_DIR="$T/iso-template" ;;
    esac
    shtest_isolate_host
    [ "$HOME" = "$T/home" ] && [ -d "$HOME" ] || { echo "HOME is '$HOME' (want $T/home, a directory)"; exit 1; }
    git init -q "$T/iso-$setup-repo" && git -C "$T/iso-$setup-repo" -c user.name=t -c user.email=t@t commit -q --allow-empty -m "$setup" &&
      [ "$(git -C "$T/iso-$setup-repo" log --format=%s -1)" = "$setup" ]
  ) 2>&1 )"; then
    ok "$setup setup: the scratch home and fixture commit are isolated from the host"
  else bad "$setup setup: host isolation" "$out"; fi
done

# shtest_clean_also called twice removes the paths of both calls
X1="$T/clean-twice-a" X2="$T/clean-twice-b"
twice_t="$(bash -c 'SHTEST_TAG=clean-twice; source "$1"; mkdir -p "$2" "$3"; shtest_clean_also "$2"; shtest_clean_also "$3"; echo "$T"' _ "$SHTEST_SH" "$X1" "$X2")"
if [ -n "$twice_t" ] && [ ! -e "$twice_t" ] && [ ! -e "$X1" ] && [ ! -e "$X2" ]; then
  ok 'shtest_clean_also: a second call adds its paths, the first call'"'"'s are still removed'
else bad 'shtest_clean_also twice' "first $X1: $(ls -d "$X1" 2>&1)" "second $X2: $(ls -d "$X2" 2>&1)"; rm -rf -- "$twice_t" "$X1" "$X2"; fi

# the two unit-script suites source shtest.sh and call shtest_isolate_host; all three files set no EXIT trap of their own
for f in test-test test-unit-path stub-root; do
  suite="$REPO_ROOT/scripts/$f.sh"
  if [ "$f" = stub-root ]; then
    if [ "$(grep -cE "^[[:space:]]*trap +['\"]" "$suite")" = 0 ]; then ok "$f.sh sets no EXIT trap of its own"
    else bad "$f.sh sets its own trap" "$(grep -nE "^[[:space:]]*trap +['\"]" "$suite")"; fi
  elif grep -q 'shtest\.sh"$' "$suite" && grep -qx shtest_isolate_host "$suite" && [ "$(grep -cE "^[[:space:]]*trap +['\"]" "$suite")" = 0 ]; then
    ok "$f.sh sources shtest.sh, isolates the host and sets no EXIT trap of its own"
  else bad "$f.sh isolation or own trap" "$(grep -n 'shtest' "$suite")" "$(grep -nE "^[[:space:]]*trap +['\"]" "$suite")"; fi
done

# a suite whose EXIT trap is empty when its probe runs FAILs the probe, never PASSes it: each suite's head through its
# probe runs against a shtest.sh whose shtest_clean_also leaves no trap
for f in test-test; do
  d="$T/probe-$f"; mkdir -p "$d/scripts" "$d/tmp"
  ln -s "$REPO_ROOT/.claude" "$d/.claude"
  printf 'source %q\nshtest_clean_also() { trap - EXIT; }\n' "$SHTEST_SH" > "$d/scripts/shtest.sh"
  sed '/^shtest_probe_trap_guard /q' "$REPO_ROOT/scripts/$f.sh" > "$d/scripts/$f.sh"
  printf 'shtest_end\n' >> "$d/scripts/$f.sh"
  TMPDIR="$d/tmp" bash "$d/scripts/$f.sh" "$REPO_ROOT/.claude/scripts/${f#test-}.sh" > "$d/out" 2>&1
  if grep -Eq '^FAIL[[:space:]]+trap:' "$d/out" && ! grep -q '^PASS  trap:' "$d/out"; then
    ok "$f.sh: an empty EXIT trap fails the probe case, never passes it"
  else bad "$f.sh probe on an empty EXIT trap" "$(cat "$d/out")"; fi
done

# Steps that hold until the scheduler waits: before each wait, STEPS_BEFORE_WAIT=steps_before_wait waits
# until every running step has written its start line, then writes one wait line; a held step ends at the
# first wait line after its start. Each run's events file ($steps_events) is then the order of the starts
# and ends, every step launched before a wait started before it, and no step ends on its own early.
steps_events=""
steps_started() { local n; for n; do grep -qx "$n start" "$steps_events" 2>/dev/null || return 1; done; } # steps_started <name>…
steps_before_wait() {
  shtest_wait_until "the running steps $* write their start" steps_started "$@" && echo '- wait' >> "$steps_events"
}
steps_waits() { grep -cx -- '- wait' "$steps_events"; }
steps_waited_past() { [ "$(steps_waits)" -gt "$1" ]; } # steps_waited_past <waits>: a wait line came after
held_step() { # held_step <name>: starts, holds until the scheduler next waits, ends
  local waits
  waits="$(steps_waits)"
  printf '%s start\n' "$1" >> "$steps_events"
  shtest_wait_until "the scheduler waits after $1 starts" steps_waited_past "$waits"
  printf '%s end\n' "$1" >> "$steps_events"
}
steps_most_running() { awk '$2=="start" {n++} $2=="end" {n--} n>max {max=n} END {print max+0}' "$steps_events"; }
# shellcheck disable=SC2034 # STEPS_BEFORE_WAIT is read by steps_run
steps_hold() { steps_events="$1"; : > "$steps_events"; STEPS_BEFORE_WAIT=steps_before_wait; } # steps_hold <events file>
steps_unhold() { unset STEPS_BEFORE_WAIT; }
steps_reset
for n in 1 2 3 4 5 6; do steps_add "s$n" held_step "s$n"; done
STEPS_JOBS=2
steps_hold "$T/events"
if steps_run "$T/concurrent" >"$T/concurrent.out" && [ "$(grep -c ' start$' "$T/events")" -eq 6 ] &&
  [ "$(steps_most_running)" -le 2 ]; then
  ok 'six steps respect two concurrent jobs'
else bad 'concurrency bound' "$(cat "$T/concurrent.out")" "$T/events: $(paste -sd' ' "$T/events")"; fi
steps_unhold

emits() { echo stdout; echo stderr >&2; }
steps_reset; steps_add output emits
if steps_run "$T/logs" >"$T/logs.out" && grep -qx stdout "$T/logs/steps/output.log" && grep -qx stderr "$T/logs/steps/output.log"; then
  ok 'stdout and stderr share the step log'
else bad 'per-step log'; fi

steps_reset
steps_add c true; steps_add a true; steps_add b true
if steps_run "$T/table" >"$T/table.out" &&
  [ "$(cut -f1 "$T/table/gate.tsv" | paste -sd, -)" = 'step,c,a,b,STEPS' ] &&
  [ "$(head -1 "$T/table/gate.tsv")" = "$(printf 'step\tverdict\tseconds')" ] &&
  awk -F '\t' 'NR>1 {if(NF!=3 || $3 !~ /^[0-9]+\.[0-9]$/) exit 1} END{if(NR!=5)exit 1}' "$T/table/gate.tsv" &&
  cmp -s "$T/table/gate.tsv" "$T/table.out"; then
  ok 'table preserves registration order and prints one-decimal seconds'
else bad 'table shape or output'; fi
if grep -q "$(printf '^c\tPASS\t')" "$T/table/gate.tsv"; then ok 'zero exit and zero FAILURES pass'; else bad 'pass verdict'; fi

warn_step() { printf 'GATE-WARN 2 timing warning(s): package-a, SUITE(unit)\n'; }
steps_reset; steps_add warned warn_step
if steps_run "$T/warn" >"$T/warn.out" &&
  grep -q "$(printf '^warned\tPASS\t')" "$T/warn/gate.tsv" &&
  grep -Fxq "WARN warned: GATE-WARN 2 timing warning(s): package-a, SUITE(unit) — $T/warn/steps/warned.log" "$T/warn.out"; then
  ok 'PASS step surfaces its generic GATE-WARN with the log path'
else bad 'PASS warning surface' "$(cat "$T/warn.out")"; fi

exit_three() { return 3; }
steps_reset; steps_add broken exit_three
if ! steps_run "$T/exit" >"$T/exit.out" && grep -q "$(printf '^broken\tFAIL\t')" "$T/exit/gate.tsv" &&
  grep -q "$T/exit/steps/broken.log" "$T/exit.out"; then
  ok 'non-zero exit fails and prints its log path'
else bad 'exit failure'; fi

fail_step() { FAILURES=$((FAILURES + 1)); }
counted_failure() { fail_step; return 0; }
steps_reset; steps_add counted counted_failure
if ! steps_run "$T/count" >"$T/count.out" && grep -q "$(printf '^counted\tFAIL\t')" "$T/count/gate.tsv"; then
  ok 'FAILURES makes a zero exit red'
else bad 'FAILURES failure'; fi
if [ "$(cat "$T/count/steps/counted.failures")" = 1 ] && grep -q "$(printf '^counted\tFAIL\t')" "$T/count.out" &&
  grep -q "$(printf '^STEPS\tFAIL\t')" "$T/count/gate.tsv"; then
  ok 'the profiled step still writes its FAILURES count, and the STEPS row goes FAIL'
else bad 'FAILURES count file or STEPS row' "$(cat "$T/count.out")"; fi

steps_reset; steps_add absent no-such-cmd
if ! steps_run "$T/missing" >"$T/missing.out" && grep -q "$(printf '^absent\tNOT-RUN\t')" "$T/missing/gate.tsv"; then
  ok 'missing command is NOT-RUN'
else bad 'missing command'; fi

steps_reset; steps_add blocked true
mkdir -p "$T/unwritable/steps/blocked.log"
if ! steps_run "$T/unwritable" >"$T/unwritable.out" 2>"$T/unwritable.err" &&
  grep -q "$(printf '^blocked\tNOT-RUN\t')" "$T/unwritable/gate.tsv"; then
  ok 'unwritable step log is NOT-RUN with a table'
else bad 'unwritable step log'; fi

for sig in TERM KILL; do
  signalled() { kill -s "$sig" "$BASHPID"; }
  steps_reset; steps_add signal signalled
  if ! steps_run "$T/signal-$sig" >"$T/signal-$sig.out" 2>&1 && grep -q "$(printf '^signal\tNOT-RUN\t')" "$T/signal-$sig/gate.tsv"; then
    ok "$sig makes a step NOT-RUN"
  else bad "$sig verdict"; fi
done

cat > "$T/signal-program.sh" <<'EOF'
trap 'printf "trapped\n"' "$1"
kill -s "$1" "$BASHPID"
printf 'survived\n'
EOF
signal_runner='source "$1"; steps_reset; steps_add signal bash "$3" "$4"; steps_run "$2"'
for sig in INT QUIT; do
  run="$T/program-$sig"
  if env --default-signal=INT,QUIT bash -c "$signal_runner" _ "$SUT" "$run" "$T/signal-program.sh" "$sig" >"$run.out" 2>&1 &&
    grep -qx trapped "$run/steps/signal.log" && grep -q "$(printf '^signal\tPASS\t')" "$run/gate.tsv"; then
    ok "$sig reaches a step's program"
  else bad "$sig program disposition" "$(cat "$run.out")"; fi
done

for sig in INT QUIT; do
  run="$T/program-ignored-$sig"
  if env --ignore-signal=INT,QUIT bash -c "$signal_runner" _ "$SUT" "$run" "$T/signal-program.sh" "$sig" >"$run.out" 2>&1 &&
    grep -qx survived "$run/steps/signal.log" && ! grep -q trapped "$run/steps/signal.log" &&
    grep -q "$(printf '^signal\tPASS\t')" "$run/gate.tsv"; then
    ok "runner ignores $sig in a step program"
  else bad "ignored $sig program disposition" "$(cat "$run.out")"; fi
done

ends_step_shell() { exit 0; }
steps_reset; steps_add ended ends_step_shell
if ! steps_run "$T/step-exit" >"$T/step-exit.out" && grep -q "$(printf '^ended\tFAIL\t')" "$T/step-exit/gate.tsv"; then
  ok 'a step shell exit without a count fails closed'
else bad 'step shell exit verdict'; fi

steps_reset; steps_add first exit_three; steps_add second true
if bash -euo pipefail -c 'source "$1"; steps_reset; steps_add first false; steps_add second true; steps_run "$2"' _ "$SUT" "$T/strict" >"$T/strict.out" 2>&1; then
  bad 'strict caller should receive a red return'
elif grep -q "$(printf '^second\tPASS\t')" "$T/strict/gate.tsv" && grep -q "$(printf '^first\tFAIL\t')" "$T/strict/gate.tsv"; then
  ok 'strict caller gets full table and red return'
else bad 'strict caller did not finish all steps' "$(cat "$T/strict.out")"; fi

steps_reset
if ! steps_add 'A B' true 2>"$T/name.err" && grep -q 'A B' "$T/name.err" && [ "${#STEPS_NAMES[@]}" -eq 0 ]; then
  ok 'bad name refused without registration'
else bad 'bad name'; fi
steps_add same true
if ! steps_add same true 2>"$T/name.err" && grep -q same "$T/name.err" && [ "${#STEPS_NAMES[@]}" -eq 1 ]; then
  ok 'duplicate name refused without registration'
else bad 'duplicate name'; fi

await_step() { # await_step <name> <other>: ends once <other> has ended
  printf '%s start\n' "$1" >> "$steps_events"
  shtest_wait_until "step $2 ends before step $1" grep -qx "$2 end" "$steps_events"
  printf '%s end\n' "$1" >> "$steps_events"
}
steps_reset
# a ends only after d, registered last, has ended: d must start while a runs, and the table keeps a first.
steps_add a await_step a d; steps_add b held_step b
steps_add c held_step c; steps_add d held_step d
STEPS_JOBS=4
steps_hold "$T/timed.events"
if steps_run "$T/table" >"$T/table.out" &&
  [ "$(cut -f1 "$T/table/gate.tsv" | paste -sd, -)" = 'step,a,b,c,d,STEPS' ] &&
  cmp -s "$T/table/gate.tsv" "$T/table.out" &&
  awk '$1=="a" && $2=="end" {a=NR} $1=="d" && $2=="end" {d=NR} END {exit !(a>0 && d>0 && d<a)}' "$T/timed.events"; then
  ok 'the table keeps registration order whatever order the steps end in'
else bad 'table order' "$(cat "$T/table.out")" "$T/timed.events: $(paste -sd' ' "$T/timed.events")"; fi

steps_reset
for n in 1 2 3 4 5 6; do steps_add_heavy "h$n" held_step "h$n"; done
STEPS_JOBS=6; STEPS_HEAVY_JOBS=2
steps_hold "$T/heavy.events"
if steps_run "$T/heavy" >"$T/heavy.out" &&
  [ "$(grep -c ' start$' "$T/heavy.events")" -eq 6 ] &&
  [ "$(steps_most_running)" -le 2 ]; then
  ok 'six heavy steps respect two heavy slots'
else bad 'heavy concurrency bound' "$(cat "$T/heavy.out")" "$T/heavy.events: $(paste -sd' ' "$T/heavy.events")"; fi

steps_reset
steps_add_heavy h1 held_step h1
steps_add_heavy h2 held_step h2
steps_add_heavy h3 held_step h3
steps_add light held_step light
STEPS_JOBS=3; STEPS_HEAVY_JOBS=2
steps_hold "$T/timed.events"
if steps_run "$T/overtake" >"$T/overtake.out" &&
  awk '$1=="light" && $2=="start" {light=NR} $1=="h3" && $2=="start" {h3=NR} END {exit !(light>0 && h3>light)}' "$T/timed.events"; then
  ok 'light step overtakes a heavy step waiting for its slot'
else bad 'light overtake' "$T/timed.events: $(paste -sd' ' "$T/timed.events")"; fi

steps_reset
for n in 1 2 3 4; do steps_add_heavy "default$n" held_step "default$n"; done
unset STEPS_JOBS STEPS_HEAVY_JOBS
steps_hold "$T/heavy.events"
printf 'max 100000\n' > "$T/cpu.max.unlimited"
if STEPS_CPU_MAX_FILE="$T/cpu.max.unlimited" steps_run "$T/heavy-default" >"$T/heavy-default.out" &&
  [ "$(steps_most_running)" -eq 2 ] &&
  [ "$(STEPS_CPU_MAX_FILE="$T/cpu.max.unlimited" steps_jobs)" = "$(nproc)" ]; then
  ok 'default heavy cap is two and default jobs follows CPU count'
else bad 'default heavy cap or jobs' "$T/heavy.events: $(paste -sd' ' "$T/heavy.events")"; fi
steps_unhold

# Inside the shared fence the container's CPU quota is the machine: the default jobs follow cgroup
# cpu.max (quota / period, rounded up); an unreadable file falls back to the CPU count.
printf '250000 100000\n' > "$T/cpu.max.capped"
printf '600000 100000\n' > "$T/cpu.max.six"
got_capped="$(STEPS_CPU_MAX_FILE="$T/cpu.max.capped" steps_jobs)"
got_six="$(STEPS_CPU_MAX_FILE="$T/cpu.max.six" steps_jobs)"
got_none="$(STEPS_CPU_MAX_FILE="$T/no-such-cpu.max" steps_jobs)"
got_set="$(STEPS_JOBS=5 STEPS_CPU_MAX_FILE="$T/cpu.max.capped" steps_jobs)"
if [ "$got_capped" = 3 ] && [ "$got_six" = 6 ] && [ "$got_none" = "$(nproc)" ] && [ "$got_set" = 5 ]; then
  ok 'default jobs follow the cgroup CPU quota, rounded up; STEPS_JOBS wins; no quota file is the CPU count'
else bad 'jobs from cpu.max' "capped=$got_capped six=$got_six none=$got_none set=$got_set nproc=$(nproc)"; fi

# pfm/Makefile: go test package concurrency follows the cap — PFM_FENCE_TEST_P, else the container's
# cgroup quota rounded up, else 6 — never a fixed -p 6.
MK_DIR="$REPO_ROOT/pfm"
cap_now="$(awk '$1 != "max" && $2 > 0 { q = $1 / $2; p = int(q); if (p < q) p++; print p }' /sys/fs/cgroup/cpu.max 2>/dev/null)"
mk_set="$(env -u TESTFLAGS PFM_FENCE_TEST_P=3 make -s -C "$MK_DIR" --no-print-directory testflags 2>&1)"
mk_def="$(env -u TESTFLAGS -u PFM_FENCE_TEST_P make -s -C "$MK_DIR" --no-print-directory testflags 2>&1)"
if [ "$mk_set" = '-p 3 -parallel 4' ] && [ "$mk_def" = "-p ${cap_now:-6} -parallel 4" ]; then
  ok "pfm/Makefile TESTFLAGS: -p follows PFM_FENCE_TEST_P, else the CPU quota (${cap_now:-none}, else 6)"
else bad 'Makefile -p' "set=$mk_set default=$mk_def cap=${cap_now:-none}"; fi

steps_reset; steps_add valid true
STEPS_HEAVY_JOBS=0
if ! steps_run "$T/bad-heavy-cap" >"$T/bad-heavy-cap.out" 2>"$T/bad-heavy-cap.err" &&
  [ "$(cat "$T/bad-heavy-cap.err")" = 'steps_run: STEPS_HEAVY_JOBS must be a positive integer: 0' ]; then
  ok 'invalid heavy cap fails before scheduling'
else bad 'invalid heavy cap'; fi
unset STEPS_HEAVY_JOBS

steps_reset; steps_add known true
if ! steps_add_heavy 'A B' true 2>"$T/heavy-name.err" && grep -q 'A B' "$T/heavy-name.err" &&
  [ "${STEPS_NAMES[*]}" = known ]; then
  ok 'heavy step refuses invalid name'
else bad 'heavy invalid name'; fi
if ! steps_add_heavy known true 2>"$T/heavy-name.err" && grep -q known "$T/heavy-name.err" &&
  [ "${STEPS_NAMES[*]}" = known ]; then
  ok 'heavy step refuses duplicate name'
else bad 'heavy duplicate name'; fi

prof_keys='step,ended,rc,bound_s,start_epoch,finish_epoch,wall_s,children_cpu,cpu_s,trace,err_records'
prof_get() { awk -F '\t' -v k="$2" '$1==k {print $2; exit}' "$1"; }
if [ "$(head -11 "$T/table/steps/c.prof.tsv" | cut -f1 | paste -sd, -)" = "$prof_keys" ] &&
  [ "$(prof_get "$T/table/steps/c.prof.tsv" step)" = c ] && [ "$(prof_get "$T/table/steps/c.prof.tsv" ended)" = exit ] &&
  [ "$(prof_get "$T/table/steps/c.prof.tsv" rc)" = 0 ] && [ "$(prof_get "$T/table/steps/c.prof.tsv" bound_s)" = 3600 ] &&
  [ -f "$T/table/steps/a.prof.tsv" ] && [ -f "$T/table/steps/b.prof.tsv" ]; then
  ok 'every step leaves prof.tsv with the contract keys, default bound 3600'
else bad 'prof.tsv shape' "$(cat "$T/table/steps/c.prof.tsv" 2>&1)"; fi

# stepprof_run is replaced by a runner that writes no profile: the step ran, so its verdict stays PASS
# and the missing profile is named after the table.
if (
    stepprof_run() { shift 4; "$@"; }
    steps_reset; steps_add ghost true
    steps_run "$T/profile-missing" >"$T/profile-missing.out" 2>&1
  ) && grep -q "$(printf '^ghost\tPASS\t')" "$T/profile-missing/gate.tsv" &&
  [ "$(tail -1 "$T/profile-missing.out")" = "PROFILE-MISSING ghost — $T/profile-missing/steps/ghost.prof.tsv" ] &&
  [ "$(grep -c '^PROFILE-MISSING' "$T/profile-missing.out")" -eq 1 ]; then
  ok 'a launched step with no prof.tsv is named after the table, its verdict untouched'
else bad 'PROFILE-MISSING line' "$(cat "$T/profile-missing.out")"; fi

hang_step() { ( shtest_hold hang-step ); } # never ends: the bound kills it
steps_reset
steps_add hang hang_step; steps_set_bound 1
steps_add fine true
if STEPPROF_GRACE_TICKS=2 steps_run "$T/timeout" >"$T/timeout.out" 2>&1; then
  bad 'a step past its bound must make steps_run red' "$(cat "$T/timeout.out")"
elif grep -q "$(printf '^hang\tTIMEOUT\t')" "$T/timeout/gate.tsv" && grep -q "$(printf '^fine\tPASS\t')" "$T/timeout/gate.tsv" &&
  grep -q "$(printf '^STEPS\tFAIL\t')" "$T/timeout/gate.tsv" &&
  [ "$(prof_get "$T/timeout/steps/hang.prof.tsv" ended)" = timeout ] && [ "$(prof_get "$T/timeout/steps/hang.prof.tsv" bound_s)" = 1 ] &&
  [ "$(prof_get "$T/timeout/steps/fine.prof.tsv" bound_s)" = 3600 ] && [ -s "$T/timeout/steps/hang.hang/tree.txt" ] &&
  grep -Fxq "$(printf 'hang\tTIMEOUT\t%s\t%s/steps/hang.log\t%s/steps/hang.hang/tree.txt' "$(grep '^hang' "$T/timeout/gate.tsv" | cut -f3)" "$T/timeout" "$T/timeout")" "$T/timeout.out"; then
  ok 'a step past its bound is TIMEOUT with its log and hang tree in the table; others keep the default bound'
else bad 'TIMEOUT verdict' "$(cat "$T/timeout.out")"; fi

# A followed gate says what it does, and a file in its directory stops a running step or keeps one from starting.
seen_args() { shift; "$@"; }
followed="$( REPO_ROOT="$T/followed"; PFM_FENCE_GATE_FOLLOW=tmp/f STEPPROF_GRACE_TICKS=2 STEPS_JOBS=2
  mkdir -p "$REPO_ROOT/tmp/f" && : > "$REPO_ROOT/tmp/f/late"
  checks_gate_view() { echo "view of $1"; seen_args "$@"; }
  stop_hang() { : > "$REPO_ROOT/tmp/f/hang"; }
  steps_reset; steps_add hang hang_step; steps_add stopper stop_hang; steps_add late true
  steps_run "$REPO_ROOT/run" > "$T/followed.out"; echo "rc $?"; grep '^STEP ' "$T/followed.out" | sed 's/ [0-9.]*$//')"
want="rc 1
STEP RUN $T/followed/run
STEP LIST hang stopper late
STEP START hang
STEP START stopper
STEP END stopper PASS
STEP END late STOPPED
STEP END hang STOPPED"
if [ "$followed" = "$want" ] && [ "$(prof_get "$T/followed/run/steps/hang.prof.tsv" ended)" = stopped ] &&
  [ -s "$T/followed/run/steps/hang.hang/tree.txt" ] && grep -Fxq 'view of stopper' "$T/followed/run/steps/stopper.log"; then
  ok 'a followed gate names its steps, their starts and ends, runs each in its view, and stops the ones asked to stop'
else bad 'followed gate' "want: $want" "got:  $followed"; fi

# Each way a step does not run or is stopped makes the run red and lands in the table by itself.
while read -r path step want_verdict; do
  got="$( REPO_ROOT="$T/$path"; PFM_FENCE_GATE_FOLLOW=tmp/f
    mkdir -p "$REPO_ROOT/tmp/f"
    checks_gate_view() { seen_args "$@"; }
    [ "$path" != unstarted ] || : > "$REPO_ROOT/tmp/f/$step"
    steps_reset; steps_add "$step" "$([ "$path" = missing ] && echo no_such_command || echo true)"; steps_add clean true
    steps_run "$REPO_ROOT/run" > "$T/$path.out" 2>&1; echo "$? $(grep "^STEP END $step " "$T/$path.out") $(grep "^$step" "$REPO_ROOT/run/gate.tsv" | cut -f2)")"
  if [ "$got" = "1 STEP END $step $want_verdict 0.0 $want_verdict" ]; then ok "a $path step alone is $want_verdict, said and red"
  else bad "a $path step alone" "want: 1 STEP END $step $want_verdict 0.0 $want_verdict" "got:  $got"; fi
done <<'PATHS'
unstarted late STOPPED
missing gone NOT-RUN
PATHS

exit_124() { return 124; }
steps_reset; steps_add own124 exit_124
if ! steps_run "$T/exit124" >"$T/exit124.out" 2>&1 && grep -q "$(printf '^own124\tFAIL\t')" "$T/exit124/gate.tsv" &&
  [ "$(prof_get "$T/exit124/steps/own124.prof.tsv" ended)" = exit ] && [ "$(prof_get "$T/exit124/steps/own124.prof.tsv" rc)" = 124 ]; then
  ok 'a step that returns 124 on its own is FAIL, never TIMEOUT'
else bad 'own exit 124' "$(cat "$T/exit124.out")"; fi

err_step() { false; return 3; }
steps_reset; steps_add erring err_step; steps_add clean true
if ! steps_run "$T/err" >"$T/err.out" 2>&1 && [ "$(prof_get "$T/err/steps/erring.prof.tsv" err_records)" -gt 0 ] &&
  grep -q '^ERR ' "$T/err/steps/erring.xtrace" &&
  grep -Fxq "$(printf 'erring\tFAIL\t%s\t%s/steps/erring.log\t%s/steps/erring.xtrace' "$(grep '^erring' "$T/err/gate.tsv" | cut -f3)" "$T/err" "$T/err")" "$T/err.out" &&
  [ "$(grep -c 'xtrace' "$T/err.out")" -eq 1 ]; then
  ok 'a failed step with ERR records prints its xtrace path; a clean one prints none'
else bad 'ERR records pointer' "$(cat "$T/err.out")"; fi

steps_reset; steps_add one true
if ! steps_set_bound abc 2>"$T/bound.err" && [ "$(cat "$T/bound.err")" = 'steps_set_bound: bound must be a positive integer: abc' ] &&
  ! steps_set_bound 0 2>/dev/null && ! steps_set_bound 1.5 2>/dev/null && ! steps_set_bound -3 2>/dev/null && ! steps_set_bound '' 2>/dev/null &&
  [ -z "${STEPS_BOUND[0]}" ]; then
  ok 'a bound that is not a positive integer is refused on stderr and changes nothing'
else bad 'steps_set_bound validation' "$(cat "$T/bound.err")"; fi
steps_reset
if ! steps_set_bound 5 2>"$T/bound.err" && grep -q 'no step registered' "$T/bound.err"; then
  ok 'steps_set_bound with no step registered is refused'
else bad 'steps_set_bound before steps_add'; fi
steps_reset; steps_add first true; steps_set_bound 5; steps_add second true
if steps_run "$T/bounds" >"$T/bounds.out" 2>&1 && [ "$(prof_get "$T/bounds/steps/first.prof.tsv" bound_s)" = 5 ] &&
  [ "$(prof_get "$T/bounds/steps/second.prof.tsv" bound_s)" = 3600 ]; then
  ok 'steps_set_bound sets the last-registered step only'
else bad 'per-step bound' "$(cat "$T/bounds.out")"; fi

steps_reset; steps_add first true
if STEPS_BOUND_S=30 steps_run "$T/caller-bound" >"$T/caller-bound.out" 2>&1 && [ "$(prof_get "$T/caller-bound/steps/first.prof.tsv" bound_s)" = 30 ]; then
  ok 'STEPS_BOUND_S is the default per-step bound'
else bad 'STEPS_BOUND_S default' "$(cat "$T/caller-bound.out")"; fi
for v in 0 abc 1.5; do
  rm -rf "$T/bad-bound"
  if ! STEPS_BOUND_S="$v" steps_run "$T/bad-bound" >"$T/bad-bound.out" 2>"$T/bad-bound.err" &&
    [ "$(cat "$T/bad-bound.err")" = "steps_run: STEPS_BOUND_S must be a positive integer: $v" ] && [ ! -e "$T/bad-bound/gate.tsv" ]; then
    ok "invalid STEPS_BOUND_S '$v' fails before any step starts"
  else bad "invalid STEPS_BOUND_S $v" "$(cat "$T/bad-bound.err")"; fi
done

mkdir -p "$T/noprof"
cp "$SUT" "$T/noprof/steps.sh"
out="$(bash -c 'source "$1"' _ "$T/noprof/steps.sh" 2>&1)"; rc=$?
if [ "$rc" -eq 1 ] && [ "$out" = "steps.sh: cannot source $T/noprof/stepprof.sh" ]; then
  ok 'steps.sh without stepprof.sh beside it names the missing file and fails'
else bad 'missing stepprof.sh' "rc=$rc $out"; fi

# PFM_GATE_ONLY / PFM_GATE_SKIP register a slice: whole-name matches only, the heavy flag kept, a
# bound aimed at a filtered step dropped with it.
steps_reset
PFM_GATE_ONLY='keep|keep-heavy|keep-not|drop' PFM_GATE_SKIP='keep-not'
steps_add keep true; steps_add keepx true; steps_add drop true; steps_set_bound 9
steps_add_heavy keep-heavy true; steps_add keep-not true; steps_set_bound 7; steps_add_heavy drop-heavy true
unset PFM_GATE_ONLY PFM_GATE_SKIP
got="$(printf '%s|' "${STEPS_NAMES[*]}" "${STEPS_HEAVY[*]}" "$(printf '%s,' "${STEPS_BOUND[@]}")")"
if [ "$got" = 'keep drop keep-heavy|0 0 1|,9,,|' ]; then ok 'the gate filter registers whole-name matches, keeps heavy flags and drops bounds aimed at filtered steps'
else bad 'gate filter slice' "expected 'keep drop keep-heavy|0 0 1|,9,,|' got '$got'"; fi

# Public knobs change scheduling and Go concurrency without changing the Makefile.
out="$(env -u TESTFLAGS PFM_FENCE_TEST_P=2 PFM_FENCE_TEST_PARALLEL=7 make -s -C "$MK_DIR" --no-print-directory testflags 2>&1)"; rc=$?
if [[ $rc == 0 && "$out" == '-p 2 -parallel 7' ]]; then ok 'Go package and in-package parallelism are independently configurable'; else bad 'Go concurrency override' "$out"; fi
out="$(env -u TESTFLAGS PFM_FENCE_TEST_PARALLEL=0 make -s -C "$MK_DIR" --no-print-directory testflags 2>&1)"; rc=$?
if [[ $rc != 0 && "$out" == *'PFM_FENCE_TEST_PARALLEL'* ]]; then ok 'invalid Go parallelism refuses make before any test'; else bad 'invalid Go parallelism' "$out"; fi

out="$(unset PFM_FENCE_STEP_DEFAULT_S STEPS_BOUND_S; steps_bound)"; rc=$?
if [[ $rc == 0 && "$out" == "$(_fence_config_default PFM_FENCE_STEP_DEFAULT_S)" ]]; then ok 'step bound rederives its registered default after environment cleanup'; else bad 'step bound after cleanup' "$out"; fi
out="$(PFM_FENCE_TEST_PARALLEL=0 make -s -C "$MK_DIR" --no-print-directory help 2>&1)"; rc=$?
if [[ $rc == 0 && "$out" == *'pfm targets'* ]]; then ok 'non-test make targets do not resolve test-only configuration'; else bad 'non-test make configuration' "$out"; fi
out="$(env -u TESTFLAGS make -s -C "$MK_DIR" --no-print-directory testflags PFM_FENCE_TEST_P=3 PFM_FENCE_TEST_PARALLEL=7 2>&1)"; rc=$?
if [[ $rc == 0 && "$out" == '-p 3 -parallel 7' ]]; then ok 'explicit make concurrency variables reach validation and flags'; else bad 'make variable concurrency' "$out"; fi

shtest_end
