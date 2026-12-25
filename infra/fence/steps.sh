#!/usr/bin/env bash
# Sourced by dev.sh. Registration is ordered; each command runs in its own shell,
# under the step profiler (stepprof.sh), bounded by its own or the default bound.

steps_profiler="$(dirname -- "${BASH_SOURCE[0]}")/stepprof.sh"
if [[ ! -r "$steps_profiler" ]]; then
  printf 'steps.sh: cannot source %s\n' "$steps_profiler" >&2
  return 1
fi
# shellcheck source=stepprof.sh
source "$steps_profiler" || { printf 'steps.sh: cannot source %s\n' "$steps_profiler" >&2; return 1; }
unset steps_profiler
# Central defaults; invalid supplied configuration never falls back.
. "$(dirname -- "${BASH_SOURCE[0]}")/shared.sh" || return 1
fence_config_values || return 1


steps_reset() {
  STEPS_LAST_FILTERED=0
  STEPS_NAMES=()
  STEPS_COMMANDS=()
  STEPS_HEAVY=()
  STEPS_BOUND=()
}

steps_add() { # steps_add <name> <command> [args...]
  local name="${1:-}" old quoted
  if [[ ! "$name" =~ ^[a-z0-9._-]+$ ]] || (( $# < 2 )); then
    printf 'steps_add: invalid step name or missing command: %s\n' "$name" >&2
    return 1
  fi
  for old in "${STEPS_NAMES[@]:-}"; do
    if [[ "$old" == "$name" ]]; then
      printf 'steps_add: duplicate step name: %s\n' "$name" >&2
      return 1
    fi
  done
  # PFM_GATE_ONLY / PFM_GATE_SKIP (extended regexes, matched whole) register a slice of the
  # list: one CI job per slice, the steps no ONLY slice claims landing in the SKIP job.
  STEPS_LAST_FILTERED=1
  if [[ -n "${PFM_GATE_ONLY:-}" && ! "$name" =~ ^(${PFM_GATE_ONLY})$ ]]; then return 0; fi
  if [[ -n "${PFM_GATE_SKIP:-}" && "$name" =~ ^(${PFM_GATE_SKIP})$ ]]; then return 0; fi
  STEPS_LAST_FILTERED=0
  shift
  printf -v quoted '%q ' "$@"
  STEPS_NAMES+=("$name")
  STEPS_COMMANDS+=("$quoted")
  STEPS_HEAVY+=(0)
  STEPS_BOUND+=("")
}

steps_add_heavy() { # steps_add_heavy <name> <command> [args...]
  steps_add "$@" || return 1
  (( STEPS_LAST_FILTERED == 0 )) || return 0
  STEPS_HEAVY[$((${#STEPS_HEAVY[@]} - 1))]=1
}

steps_set_bound() { # steps_set_bound <seconds>: the bound of the step registered last
  if [[ ! "${1:-}" =~ ^[1-9][0-9]*$ ]]; then
    printf 'steps_set_bound: bound must be a positive integer: %s\n' "${1:-}" >&2
    return 1
  fi
  (( ${STEPS_LAST_FILTERED:-0} == 0 )) || return 0 # the step it bounds was filtered out
  if (( ${#STEPS_NAMES[@]} == 0 )); then
    printf 'steps_set_bound: no step registered\n' >&2
    return 1
  fi
  STEPS_BOUND[$((${#STEPS_BOUND[@]} - 1))]="$1"
}

steps_seconds() { # start and end as EPOCHREALTIME values
  awk -v a="$1" -v b="$2" 'BEGIN { d=b-a; if (d<0) d=0; printf "%.1f", d }'
}

steps_jobs() {
  local jobs="${STEPS_JOBS:-}"
  # Inside the shared fence the container's CPU quota is the machine (nproc reports every core
  # of the VM): the default follows the cap, rounded up.
  if [[ -z "$jobs" ]]; then
    jobs="$(awk '$1 != "max" && $2 > 0 { q = $1 / $2; p = int(q); if (p < q) p++; print p }' "${STEPS_CPU_MAX_FILE:-/sys/fs/cgroup/cpu.max}" 2>/dev/null)" || jobs=""
    [[ "$jobs" =~ ^[1-9][0-9]*$ ]] || jobs=""
  fi
  if [[ -z "$jobs" ]]; then
    jobs="$(nproc 2>/dev/null)" || jobs=""
    [[ "$jobs" =~ ^[1-9][0-9]*$ ]] || jobs="$(getconf _NPROCESSORS_ONLN 2>/dev/null)" || jobs=""
    [[ "$jobs" =~ ^[1-9][0-9]*$ ]] || { echo "steps_run: CPU concurrency detection failed; set STEPS_JOBS" >&2; return 1; }
  fi
  if [[ ! "$jobs" =~ ^[1-9][0-9]*$ ]]; then
    printf 'steps_run: STEPS_JOBS must be a positive integer: %s\n' "$jobs" >&2
    return 1
  fi
  printf '%s\n' "$jobs"
}

steps_heavy_jobs() {
  local jobs="${STEPS_HEAVY_JOBS-$(_fence_config_default STEPS_HEAVY_JOBS)}"
  if [[ ! "$jobs" =~ ^[1-9][0-9]*$ ]]; then
    printf 'steps_run: STEPS_HEAVY_JOBS must be a positive integer: %s\n' "$jobs" >&2
    return 1
  fi
  printf '%s\n' "$jobs"
}

steps_bound() { # the default per-step bound in seconds
  local bound="${STEPS_BOUND_S:-${PFM_FENCE_STEP_DEFAULT_S-$(_fence_config_default PFM_FENCE_STEP_DEFAULT_S)}}"
  if [[ ! "$bound" =~ ^[1-9][0-9]*$ ]]; then
    printf 'steps_run: STEPS_BOUND_S must be a positive integer: %s\n' "$bound" >&2
    return 1
  fi
  printf '%s\n' "$bound"
}

# A gate that is followed (PFM_FENCE_GATE_FOLLOW, a directory under the checkout's tmp/ that scripts/check
# watches and writes from outside the fence): steps_run says what it does on lines of their own, `STEP RUN {run
# directory, as the host names it}`, `STEP LIST {name}…`, `STEP START {name}`, `STEP END {name} {verdict}
# {seconds}`, and a file {directory}/{step} stops that step, or keeps it from starting, with the verdict STOPPED.
steps_say() { [[ -z "${PFM_FENCE_GATE_FOLLOW:-}" ]] || printf 'STEP %s\n' "$*"; }
steps_stop_file() { [[ -z "${PFM_FENCE_GATE_FOLLOW:-}" ]] || printf '%s/%s/%s\n' "$REPO_ROOT" "$PFM_FENCE_GATE_FOLLOW" "$1"; }

steps_body() { # steps_body <meta> <command...>: the step's body, inside stepprof_run's own background job
  local _meta="$1" _rc
  shift
  set +e
  FAILURES=0
  "$@"
  _rc=$?
  printf '%s\n' "$FAILURES" > "$_meta"
  return "$_rc"
}

steps_prof_field() { # steps_prof_field <prof.tsv> <key>: the value, nothing when the file or the key is absent
  awk -F '\t' -v key="$2" '$1==key {print $2; exit}' "$1" 2>/dev/null
}

steps_run() { # steps_run <run-dir>
  local run="$1" jobs heavy_jobs default_bound bound i n="${#STEPS_NAMES[@]}" active=0 heavy_active=0 completed=0 red=0 first="" last=""
  local name log meta prof stop command start finish elapsed pid rc failures done_pid row pick ended records
  local -a verdict=() seconds=() pids=() starts=() started=() launched=() running=()
  local -A pid_index=()
  jobs="$(steps_jobs)" || return 1
  heavy_jobs="$(steps_heavy_jobs)" || return 1
  default_bound="$(steps_bound)" || return 1
  if ! mkdir -p "$run/steps"; then
    printf 'steps_run: cannot create step logs under %s\n' "$run" >&2
    return 1
  fi
  if declare -F timing_run_host_path >/dev/null; then steps_say RUN "$(timing_run_host_path "$run")"; else steps_say RUN "$run"; fi
  steps_say LIST "${STEPS_NAMES[@]}"
  while (( completed < n )); do
    while (( active < jobs )); do
      pick=-1
      for (( i=0; i<n; i++ )); do
        [[ "${started[$i]:-}" ]] && continue
        if (( ${STEPS_HEAVY[$i]} == 0 || heavy_active < heavy_jobs )); then
          pick=$i
          break
        fi
      done
      (( pick >= 0 )) || break
      i=$pick
      started[$i]=1
      name="${STEPS_NAMES[$i]}"; log="$run/steps/$name.log"; meta="$run/steps/$name.failures"
      start="$EPOCHREALTIME"
      [[ -n "$first" ]] || first="$start"
      stop="$(steps_stop_file "$name")"
      if [[ -n "$stop" && -e "$stop" ]]; then
        verdict[$i]=STOPPED; seconds[$i]=0.0; red=1
        completed=$((completed + 1))
        steps_say END "$name" STOPPED 0.0
      elif ! : > "$log"; then
        printf 'steps_run: log not writable: %s\n' "$log" >&2
        verdict[$i]=NOT-RUN; seconds[$i]=0.0; red=1
        completed=$((completed + 1))
        steps_say END "$name" NOT-RUN 0.0
      else
        eval "set -- ${STEPS_COMMANDS[$i]}"
        command="$1"
        if ! type "$command" >/dev/null 2>&1; then
          printf 'steps_run: command not found: %s\n' "$command" > "$log"
          verdict[$i]=NOT-RUN; seconds[$i]=0.0; red=1
          completed=$((completed + 1))
          steps_say END "$name" NOT-RUN 0.0
        else
          bound="${STEPS_BOUND[$i]:-$default_bound}"
          steps_say START "$name"
          [[ -z "$stop" ]] || set -- checks_gate_view "$name" "$@"
          ( STEPPROF_STOP_FILE="$stop" stepprof_run "$run/steps" "$name" "$bound" -- steps_body "$meta" "$@" > "$log" 2>&1 ) &
          pid=$!
          launched[$i]=1
          pids+=("$pid"); starts[$i]="$start"; pid_index[$pid]="$i"
          active=$((active + 1))
          if (( ${STEPS_HEAVY[$i]} )); then heavy_active=$((heavy_active + 1)); fi
        fi
      fi
      last="$EPOCHREALTIME"
    done
    if (( active > 0 )); then
      done_pid=""
      # STEPS_BEFORE_WAIT: a test's seam, a command run with the running steps' names before each wait
      if [[ -n "${STEPS_BEFORE_WAIT:-}" ]]; then
        running=()
        for pid in "${pids[@]}"; do running+=("${STEPS_NAMES[${pid_index[$pid]}]}"); done
        "$STEPS_BEFORE_WAIT" "${running[@]}" || return 1
      fi
      if wait -n -p done_pid "${pids[@]}" 2>/dev/null; then rc=0; else rc=$?; fi
      if [[ -z "${done_pid:-}" ]]; then
        # Bash may have reaped a child before wait -n sees it; wait by PID
        # still returns that child's status.
        done_pid="${pids[0]}"
        if wait "$done_pid"; then rc=0; else rc=$?; fi
      fi
      row="${pid_index[$done_pid]}"
      finish="$EPOCHREALTIME"; last="$finish"
      elapsed="$(steps_seconds "${starts[$row]}" "$finish")"
      seconds[$row]="$elapsed"
      failures="$(cat "$run/steps/${STEPS_NAMES[$row]}.failures" 2>/dev/null)" || failures=""
      ended="$(steps_prof_field "$run/steps/${STEPS_NAMES[$row]}.prof.tsv" ended)"
      if [[ "$ended" == timeout ]]; then verdict[$row]=TIMEOUT; red=1
      elif [[ "$ended" == stopped ]]; then verdict[$row]=STOPPED; red=1
      elif (( rc > 128 )); then verdict[$row]=NOT-RUN; red=1
      elif (( rc != 0 )) || [[ ! "$failures" =~ ^[0-9]+$ ]] || (( failures > 0 )); then verdict[$row]=FAIL; red=1
      else verdict[$row]=PASS
      fi
      steps_say END "${STEPS_NAMES[$row]}" "${verdict[$row]}" "$elapsed"
      local -a remaining=()
      for pid in "${pids[@]}"; do [[ "$pid" == "$done_pid" ]] || remaining+=("$pid"); done
      pids=("${remaining[@]}")
      active=$((active - 1))
      if (( ${STEPS_HEAVY[$row]} )); then heavy_active=$((heavy_active - 1)); fi
      completed=$((completed + 1))
    fi
  done
  [[ -n "$first" ]] || first="$EPOCHREALTIME"
  [[ -n "$last" ]] || last="$first"
  if ! {
    printf 'step\tverdict\tseconds\n'
    for (( i=0; i<n; i++ )); do
      printf '%s\t%s\t%s\n' "${STEPS_NAMES[$i]}" "${verdict[$i]}" "${seconds[$i]}"
    done
    if (( red )); then row=FAIL; else row=PASS; fi
    printf 'STEPS\t%s\t%s\n' "$row" "$(steps_seconds "$first" "$last")"
  } > "$run/gate.tsv"; then
    printf 'steps_run: cannot write table: %s/gate.tsv\n' "$run" >&2
    return 1
  fi
  printf 'step\tverdict\tseconds\n'
  for (( i=0; i<n; i++ )); do
    printf '%s\t%s\t%s' "${STEPS_NAMES[$i]}" "${verdict[$i]}" "${seconds[$i]}"
    name="${STEPS_NAMES[$i]}"
    if [[ "${verdict[$i]}" != PASS ]]; then
      printf '\t%s/steps/%s.log' "$run" "$name"
      [[ "${verdict[$i]}" != TIMEOUT ]] || printf '\t%s/steps/%s.hang/tree.txt' "$run" "$name"
      records="$(steps_prof_field "$run/steps/$name.prof.tsv" err_records)"
      if [[ "$records" =~ ^[0-9]+$ ]] && (( records > 0 )); then printf '\t%s/steps/%s.xtrace' "$run" "$name"; fi
    fi
    printf '\n'
  done
  if (( red )); then row=FAIL; else row=PASS; fi
  printf 'STEPS\t%s\t%s\n' "$row" "$(steps_seconds "$first" "$last")"
  for (( i=0; i<n; i++ )); do
    [[ -n "${launched[$i]:-}" ]] || continue
    prof="$run/steps/${STEPS_NAMES[$i]}.prof.tsv"
    [[ -f "$prof" ]] || printf 'PROFILE-MISSING %s — %s\n' "${STEPS_NAMES[$i]}" "$prof"
  done
  for (( i=0; i<n; i++ )); do
    [[ "${verdict[$i]}" == PASS ]] || continue
    log="$run/steps/${STEPS_NAMES[$i]}.log"
    while IFS= read -r warning; do
      printf 'WARN %s: %s — %s\n' "${STEPS_NAMES[$i]}" "$warning" "$log"
    done < <(grep '^GATE-WARN ' "$log" || true)
  done
  (( red == 0 ))
}
