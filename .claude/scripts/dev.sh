#!/usr/bin/env bash
set -euo pipefail

# dev.sh — the single entry point for building, testing, and inspecting this
# repo's projects. Agents call it directly.
#
# WHAT THIS SCRIPT REPORTS WHEN IT IS ITSELF BROKEN:
#   - a missing toolchain (go/node) is TOOLCHAIN-MISSING and exits non-zero.
#     It is NEVER reported as a pass or a skip: "we could not look" and "there is
#     nothing wrong" must not print the same word.
#   - a project with no dependencies installed is NOT-INSTALLED, not "clean".
#   - an unknown project or command exits 2 with usage — never a silent no-op
#     that a caller could read as success.
#   - every command's own exit status propagates; nothing is swallowed with `|| true`.

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
# Scratch artifacts live outside the working tree: /tmp/<project>/<purpose>,
# where <project> is the repo directory's basename with any leading dot stripped.
# A run never dirties the checkout, and every artifact path printed is absolute.
PROJECT_NAME="$(basename "$REPO_ROOT")"; PROJECT_NAME="${PROJECT_NAME#.}"
TMP_BASE="/tmp/$PROJECT_NAME"
cd "$REPO_ROOT"

PROJECTS=(templates pfm)

# project -> directory
proj_dir() {
  case "$1" in
    templates) echo "templates" ;;
    pfm)  echo "pfm" ;;
    *) return 1 ;;
  esac
}

# project -> the toolchain binaries that project's checks actually need. A tool
# absent from the SCOPE being reported is a warn, not a failure: `status pfm`
# must not fail on a missing node, and must still fail on a missing go.
proj_tools() {
  case "$1" in
    templates) echo "node go" ;;
    pfm)       echo "go" ;;
    *) return 1 ;;
  esac
}

RED=$'\033[31m'; GREEN=$'\033[32m'; YELLOW=$'\033[33m'; DIM=$'\033[2m'; OFF=$'\033[0m'
[[ -t 1 ]] || { RED=""; GREEN=""; YELLOW=""; DIM=""; OFF=""; }

ok()   { printf '%s  PASS%s  %s\n' "$GREEN" "$OFF" "$*"; }
bad()  { printf '%s  FAIL%s  %s\n' "$RED" "$OFF" "$*"; }
warn() { printf '%s  WARN%s  %s\n' "$YELLOW" "$OFF" "$*"; }
gap()  { printf '%s  GAP %s  %s\n' "$YELLOW" "$OFF" "$*"; }
info() { printf '%s        %s%s\n' "$DIM" "$*" "$OFF"; }
head_() { printf '\n%s──%s %s\n' "$DIM" "$OFF" "$*"; }

FAILURES=0
fail_step() { bad "$*"; FAILURES=$((FAILURES + 1)); }
# gap_step: a project the aggregate sweep never reached is a coverage gap, not
# an ordinary failure — "GAP" names that distinction so it cannot be misread
# as "a test broke" among a scroll of FAILs. Still non-zero: a skipped or
# filtered suite is a named gap in the report, never a pass.
gap_step() { gap "$*"; FAILURES=$((FAILURES + 1)); }

need_tool() { # need_tool <bin> <project>
  if ! command -v "$1" >/dev/null 2>&1; then
    fail_step "$2: TOOLCHAIN-MISSING — '$1' not on PATH; this project could not be checked"
    return 1
  fi
}

# iso_preflight: the host iso entry's docker, git and daemon checks, run before
# fence_config_init so auto profile detection never meets a missing Docker; each
# failure is TOOLCHAIN-MISSING, exit 1. The daemon check is the call's one
# `docker info` (infra/fence/shared.sh fence_daemon_probe), whose facts the profile reads.
iso_preflight() {
  need_tool docker iso || exit 1
  need_tool git iso || exit 1
  if ! fence_daemon_probe; then
    fail_step "iso: TOOLCHAIN-MISSING — the docker daemon is not reachable ('docker info' failed); start Docker and retry"
    exit 1
  fi
}

run() { # run <label> -- <cmd...>
  local label="$1"; shift
  [[ "${1:-}" == "--" ]] && shift
  info "\$ $*"
  if "$@"; then ok "$label"; else fail_step "$label (exit $?)"; fi
}

# repo_git: the one fence-aware git reader, shared with the arch ratchets.
# shellcheck source=../../pfm/scripts/repo-git.sh
source "$REPO_ROOT/pfm/scripts/repo-git.sh" || { echo "dev.sh: cannot source pfm/scripts/repo-git.sh" >&2; exit 2; }
# The fence config comes first on the entry paths, so the profile (auto: the
# Docker daemon's) picks every default before steps.sh or checks.sh fills one:
# iso always, test/e2e/all/gate inside the fence (the host's FENCE-ONLY refusal
# stands). status, build and install never query Docker.
case "${1:-status}" in
  iso|test|e2e|all|gate)
    if [[ "${1:-status}" == iso || -n "${PFM_DEV_FENCE:-}" ]]; then
      # shellcheck source=../../infra/fence/shared.sh
      source "$REPO_ROOT/infra/fence/shared.sh" || { echo "dev.sh: cannot source infra/fence/shared.sh" >&2; exit 2; }
      [[ "${1:-status}" != iso ]] || iso_preflight
      fence_config_init || { echo "dev.sh: the fence config is invalid — see the line above" >&2; exit 2; }
    fi ;;
esac
# The step runner and the check catalogue: the verify, test and gate rows live
# in infra/fence/checks.sh; gate runs them as concurrent steps (steps.sh).
# shellcheck source=../../infra/fence/steps.sh
source "$REPO_ROOT/infra/fence/steps.sh" || { echo "dev.sh: cannot source infra/fence/steps.sh" >&2; exit 2; }
# shellcheck source=../../infra/fence/checks.sh
source "$REPO_ROOT/infra/fence/checks.sh" || { echo "dev.sh: cannot source infra/fence/checks.sh" >&2; exit 2; }
# The last line of every run that made a timing run dir is `RUN DIR: <absolute host path>`
# (timing_run_report in infra/fence/checks.sh) — printed on exit, after the footer and, under
# iso, after the host's own lines (the gate-history ingest).
trap timing_run_report EXIT

# skip_gate <label> <go-test.json>: every skipped test must be named in
# pfm/scripts/known-skips.tsv (scripts/skip-check.sh). An unlisted skip is a
# GAP and non-zero; a skip list that could not be read is a FAIL, never a pass.
skip_gate() {
  local label="$1" rc=0
  bash "$REPO_ROOT/pfm/scripts/skip-check.sh" "$2" || rc=$?
  case "$rc" in
    0) ok "$label" ;;
    1) gap_step "$label — unlisted skipped test(s) named above" ;;
    *) fail_step "$label — the skips could not be read (exit $rc)" ;;
  esac
}

# timing_run_dir <base>: create <base> if absent and a fresh run.XXXXXX under
# it, mode 0755 whatever the umask — the fence writes as root under the bind
# mount and the host's non-root reader (`make -C pfm timing`) must still open it. Prints the run dir's absolute path. BROKEN STATE:
# a base or run dir that cannot be made is non-zero with a stderr line naming
# the base and prints no path, so a caller never runs a suite into nowhere.
timing_run_dir() {
  local base="$1" run abs
  if [[ ! -d "$base" ]]; then
    if ! mkdir -p "$base" 2>/dev/null || ! chmod 0755 "$base" 2>/dev/null; then
      echo "timing_run_dir: the timing base $base could not be created" >&2; return 1
    fi
  fi
  if ! run="$(mktemp -d "$base/run.XXXXXX" 2>/dev/null)"; then
    echo "timing_run_dir: no run directory could be created under $base" >&2; return 1
  fi
  if ! chmod 0755 "$run" || ! abs="$(cd "$run" && pwd)"; then
    echo "timing_run_dir: the run directory under $base could not be opened to readers ($run)" >&2; return 1
  fi
  printf '%s\n' "$abs"
}

# pfm_e2e_rows <pfm-dir> <timing-run-dir>: the one definition of the tagged e2e
# rows — `test` runs them after the unit rows, `e2e` runs them alone. Tagged
# Tier A has its own budget and artifact; its go test flags are the fence
# config's (fence_config_init, infra/fence/shared.sh), an empty
# PFM_FENCE_E2E_PARALLEL leaving -parallel to go's default.
pfm_e2e_rows() {
  local d="$1" timing_run="$2" knob
  for knob in PFM_FENCE_E2E_P PFM_FENCE_TEST_COUNT PFM_FENCE_E2E_TIMEOUT; do
    if [[ -z "${!knob:-}" ]]; then
      fail_step "pfm: e2e (tagged) — $knob is unset: fence_config_init (infra/fence/shared.sh) did not run"; return
    fi
  done
  local -a flags=(-p "$PFM_FENCE_E2E_P")
  [[ -z "${PFM_FENCE_E2E_PARALLEL:-}" ]] || flags+=(-parallel "$PFM_FENCE_E2E_PARALLEL")
  flags+=(-count="$PFM_FENCE_TEST_COUNT" -timeout "$PFM_FENCE_E2E_TIMEOUT")
  run "pfm: e2e (tagged)" -- checks_tracked_view bash -c '
    d="$1" out="$2"; shift 2
    go -C "$d" test -tags e2e "$@" -json ./e2e/... >"$out"
  ' _ "$d" "$timing_run/e2e.json" "${flags[@]}"
  go_test_report "$timing_run/e2e.json"
  skip_gate "pfm: skipped tests are all listed (e2e)" "$timing_run/e2e.json"
  run "pfm: e2e timing (budget)" -- bash "$d/scripts/test-timing.sh" \
    --check --suite e2e --out "$timing_run/e2e.tsv" "$timing_run/e2e.json"
}

# go_test_report <go-test.json>: the failure-biased read of a `go test -json`
# stream — the whole stream is megabytes of frames a caller cannot hold, so this
# prints one block per FAILING test (package, test name, that test's own output
# capped at GO_TEST_OUTPUT_LINES lines and GO_TEST_LINE_CHARS characters each —
# a single assertion that embeds a whole captured stdout is one 6 KB line, so a
# line count alone caps nothing), then packages that failed without a failing
# test, then the artifact's ABSOLUTE path on every path, pass or fail, so the
# caller never reconstructs it. What it reports when IT is broken: no jq is
# TOOLCHAIN-MISSING, an absent or empty stream is REPORT-UNREADABLE, and a
# stream holding no test event at all is NO TEST EVENTS (crash, kill, or build
# failure) — never an empty summary that reads the same as a green run.
# trim_line <chars>: cap each line, naming the cut so a truncated assertion is
# never mistaken for the whole message.
trim_line() {
  awk -v n="$1" '{ if (length($0) > n) print substr($0, 1, n) " …[line truncated, full text in the log]"; else print }'
}

go_test_report() {
  local json="$1" cap="${GO_TEST_OUTPUT_LINES:-25}" chars="${GO_TEST_LINE_CHARS:-400}" abs dir
  dir="$(cd "$(dirname "$json")" 2>/dev/null && pwd)" || dir="$(dirname "$json")"
  abs="$dir/$(basename "$json")"
  if ! command -v jq >/dev/null 2>&1; then
    fail_step "test report: TOOLCHAIN-MISSING — 'jq' not on PATH; the failure summary could not be built"
    info "log: $abs"; return
  fi
  if [[ ! -s "$json" ]]; then
    fail_step "test report: REPORT-UNREADABLE — $abs is absent or empty; the run left no stream to read"
    info "log: $abs"; return
  fi
  if [[ -z "$(jq -r 'select(.Test != null) | .Test' "$json" 2>/dev/null | head -1)" ]]; then
    fail_step "test report: NO TEST EVENTS — the stream holds no test event; the run crashed, was killed, or failed to build"
    jq -r 'select(.Action=="output") | .Output' "$json" 2>/dev/null \
      | grep -vE '^[[:space:]]*$' | tail -n "$cap" | trim_line "$chars" | sed 's/^/        /' || true
    info "log: $abs"; return
  fi
  local fails failed failpkgs pkg test body total n=0
  # One pass over the stream finds both kinds of failure; a green stream is read once more only by the probe above.
  fails="$(jq -r 'select(.Action=="fail") | if .Test != null then "T\t" + .Package + "\t" + .Test else "P\t" + .Package end' "$json")"
  failed="$(awk -F'\t' '$1=="T" { print $2 "\t" $3 }' <<< "$fails" | sort -u)"
  failpkgs="$(awk -F'\t' '$1=="P" { print $2 }' <<< "$fails" | sort -u)"
  if [[ -n "$failed" ]]; then
    while IFS=$'\t' read -r pkg test; do
      [[ -z "$pkg" ]] && continue
      n=$((n + 1))
      printf '  FAIL  %s %s\n' "$pkg" "$test"
      body="$(jq -r --arg p "$pkg" --arg t "$test" \
        'select(.Action=="output" and .Package==$p and .Test==$t) | .Output' "$json" \
        | grep -vE '^(=== (RUN|PAUSE|CONT)|( *)--- (PASS|FAIL|SKIP))|^[[:space:]]*$' || true)"
      if [[ -n "$body" ]]; then
        total=$(printf '%s\n' "$body" | wc -l | tr -d ' ')
        printf '%s\n' "$body" | head -n "$cap" | trim_line "$chars" | sed 's/^/        /' || true
        (( total > cap )) && printf '        (+%d more output line(s) in the log)\n' "$((total - cap))"
      fi
    done <<< "$failed"
  fi
  while read -r pkg; do
    [[ -z "$pkg" ]] && continue
    awk -F'\t' -v p="$pkg" '$1==p {found=1} END {exit !found}' <<< "$failed" && continue
    n=$((n + 1))
    printf '  FAIL  %s — the package failed with no failing test (build or setup error)\n' "$pkg"
    jq -r --arg p "$pkg" 'select(.Action=="output" and .Package==$p and .Test==null) | .Output' "$json" \
      | grep -vE '^(ok|FAIL|PASS)|^[[:space:]]*$' | head -n "$cap" | trim_line "$chars" | sed 's/^/        /' || true
  done <<< "$failpkgs"
  (( n > 0 )) && info "$n failing test(s)/package(s) summarised above, capped at $cap output line(s) each"
  info "log: $abs"
}

# ─── status ──────────────────────────────────────────────────────────────────

cmd_status() { # cmd_status [project|all]
  local target="${1:-all}"
  local scope=()
  if [[ "$target" == "all" ]]; then
    scope=("${PROJECTS[@]}")
  else
    proj_dir "$target" >/dev/null 2>&1 || { echo "unknown project: $target" >&2; usage; }
    scope=("$target")
  fi

  # git is repo-level (branch, tag, dirty count below), so it is required in
  # every scope; each targeted project adds the binaries its own checks run.
  local required=" git " p
  for p in "${scope[@]}"; do required+="$(proj_tools "$p") "; done

  head_ "toolchain — scope: $target"
  for t in go node git jq; do
    if command -v "$t" >/dev/null 2>&1; then
      ok "$t — $(command -v "$t")"
    elif [[ "$required" == *" $t "* ]]; then
      fail_step "$t — MISSING (TOOLCHAIN-MISSING; '$target' cannot be checked without it)"
    else
      warn "$t — MISSING (not required by the '$target' scope)"
    fi
  done

  head_ "projects"
  for p in "${scope[@]}"; do
    local d; d="$(proj_dir "$p")"
    if [[ ! -d "$d" ]]; then fail_step "$p — directory $d/ is MISSING"; continue; fi
    case "$p" in
      templates)
        ok "$p — $d/ ($(find "$d" -type f -not -name refresh-map.json | wc -l | tr -d ' ') shipped files, no build)" ;;
      pfm)
        ok "$p — $d/ (go $(sed -n 's/^go //p' "$d/go.mod" | head -1))" ;;
    esac
  done

  head_ "git"
  local dirty; dirty=$(repo_git status --porcelain | wc -l | tr -d ' ')
  info "branch $(repo_git rev-parse --abbrev-ref HEAD) @ $(repo_git rev-parse --short HEAD) — $dirty changed file(s)"
  info "version $(cat VERSION 2>/dev/null || echo '?') — newest tag $(repo_git describe --tags --abbrev=0 2>/dev/null || echo 'none')"

  head_ "install"
  for f in .professor/VERSION .professor/manifest.json CLAUDE.md AGENTS.md .claude/settings.json; do
    [[ -e "$f" ]] && ok "$f" || warn "$f — absent"
  done
}

# ─── per-project actions ─────────────────────────────────────────────────────

# node_test_suite LABEL TAP FILE... — runs node's test runner into TAP and
# names every way it can fail to prove anything: a missing file, a red or
# unrunnable suite, zero passing tests, a skipped or todo test.
# NODE_TEST_SHARDS={n} runs the files as n processes at once, process i with
# NODE_TEST_SHARD={i}/{n}: scripts/node-test-helpers.mjs then registers every
# n-th top-level test, so a suite whose tests block on child processes no
# longer runs them one at a time. TAP holds every shard's stream, in order;
# only a suite importing `test` from that helper is split.
node_test_suite() {
  local label="$1" tap="$2"
  shift 2
  local file shards="${NODE_TEST_SHARDS:-1}" shard pid rc=0 pids=()
  for file in "$@"; do
    if [[ ! -f "$file" ]]; then
      fail_step "$label tests NOT RUN — $file is missing; the suite was never executed"
      return
    fi
  done
  # Concurrent gate steps share the tap directory; no step may rely on another creating it.
  if ! mkdir -p "$(dirname "$tap")"; then
    fail_step "$label tests NOT RUN — the TAP directory for $tap could not be created"
    return
  fi
  if [[ ! "$shards" =~ ^[1-9][0-9]*$ ]]; then
    fail_step "$label tests NOT RUN — NODE_TEST_SHARDS must be a positive integer: $shards"
    return
  fi
  if (( shards == 1 )); then
    node --test --test-reporter=tap "$@" >"$tap" 2>&1 || rc=$?
  else
    for ((shard = 1; shard <= shards; shard++)); do
      NODE_TEST_SHARD="$shard/$shards" node --test --test-reporter=tap "$@" >"$tap.$shard" 2>&1 &
      pids+=("$!")
    done
    for pid in "${pids[@]}"; do wait "$pid" || rc=$?; done
    for ((shard = 1; shard <= shards; shard++)); do
      printf '# shard %s/%s\n' "$shard" "$shards"
      cat "$tap.$shard"
      rm -f "$tap.$shard"
    done >"$tap"
  fi
  # Every stream reports its own `# pass`: one with none ran nothing, whatever the others ran.
  if (( rc != 0 )); then
    cat "$tap"
    fail_step "$label tests FAILED — a test regressed, or node could not run the suite (see output)"
  elif ! awk -v want="$shards" '/^# pass /{ if ($3 > 0) found++ } END{ exit found != want }' "$tap"; then
    cat "$tap"
    fail_step "$label tests NOT RUN — the suite reported zero passing tests; a green exit with no test is not a pass"
  elif ! awk '/^# (skipped|todo) /{ if ($3 > 0) bad=1 } END{ exit bad }' "$tap"; then
    cat "$tap"
    fail_step "$label tests SKIPPED — a skipped or todo test is a named gap, never a pass"
  else
    ok "$label tests hold ($(awk '/^# pass /{n += $3} END{print n}' "$tap") passing)"
  fi
}

act_templates() { # the shipped product: mechanical gates, no build
  local action="$1"
  case "$action" in
    install|build|typecheck|cover|e2e) info "templates: no $action step (markdown + shell)" ;;
    verify|test|all)
      # The rows: checks_templates in infra/fence/checks.sh.
      checks_templates
      ;;
    *) return 0 ;;
  esac
}

act_pfm() {
  local action="$1" d; d="$(proj_dir pfm)"
  need_tool go pfm || return 0
  # fmt-check, lint-new and cover run through pfm/Makefile.
  need_tool make pfm || return 0
  case "$action" in
    install) run "pfm: go mod download" -- go -C "$d" mod download ;;
    build)
      run "pfm: go build" -- go -C "$d" build ./...
      # Reproducible build: ./cmd/pfm compiled twice for the environment's
      # GOOS/GOARCH with every input pinned (no cgo, no GOFLAGS, trimmed paths,
      # no VCS stamp — the fence's linked-worktree .git names a host path) must
      # hash identically. BROKEN STATE: no sha256 tool is TOOLCHAIN-MISSING and
      # red, never a pass; a failed build or scratch dir is red naming the label.
      local goos goarch label build_dir h1 h2 n
      goos="$(go env GOOS)"; goarch="$(go env GOARCH)"
      label="pfm: reproducible build ($goos/$goarch)"
      # Sourced here, not at the top: only this step needs the door, and fixtures copy dev.sh alone.
      . "$REPO_ROOT/scripts/platform.sh" || { fail_step "$label — cannot source $REPO_ROOT/scripts/platform.sh"; return; }
      # Probe the tool before building: the door returns 127 when neither sha256 tool exists.
      if ! platform_sha256 /dev/null >/dev/null; then fail_step "$label — TOOLCHAIN-MISSING: neither $(platform_sha256_tools nor) on PATH; the builds could not be compared"; return; fi
      if ! mkdir -p "$TMP_BASE/build" || ! build_dir="$(mktemp -d "$TMP_BASE/build/repro.XXXXXX")"; then
        fail_step "$label — no scratch directory could be created under $TMP_BASE/build"; return
      fi
      info "\$ CGO_ENABLED=0 go -C $d build -trimpath -buildvcs=false -ldflags \"-X main.version=verify\" -o $build_dir/pfm.{1,2} ./cmd/pfm"
      for n in 1 2; do
        env -u GOFLAGS CGO_ENABLED=0 go -C "$d" build -trimpath -buildvcs=false \
          -ldflags "-X main.version=verify" -o "$build_dir/pfm.$n" ./cmd/pfm || break
      done
      if [[ ! -f "$build_dir/pfm.1" || ! -f "$build_dir/pfm.2" ]]; then
        fail_step "$label — go build ./cmd/pfm failed (see output)"
      else
        h1="$(platform_sha256 "$build_dir/pfm.1" | awk '{print $1}')"
        h2="$(platform_sha256 "$build_dir/pfm.2" | awk '{print $1}')"
        if [[ -n "$h1" && "$h1" == "$h2" ]]; then
          ok "$label — sha256 = $h1"
        else
          fail_step "$label — the two builds differ: sha256 ${h1:-<unreadable>} vs ${h2:-<unreadable>}"
        fi
      fi
      rm -rf "$build_dir" ;;
    typecheck) run "pfm: go vet" -- bash -c 'go -C "$1" vet ./... && go -C "$1" vet -tags jail ./...' _ "$d" ;;
    verify) checks_pfm_verify "$d" ;;
    # The rows (the jail tests sharded by pfm/scripts/test-shard.sh, the unit tests by
    # pfm/scripts/unit-proof.sh, then the e2e rows):
    # checks_pfm_test in infra/fence/checks.sh.
    test) checks_pfm_test "$d" ;;
    # The tagged e2e suite alone, in its own timing run dir — the same rows
    # `test` runs after the unit suite (pfm_e2e_rows).
    e2e)
      local timing_base timing_run
      timing_base="${PFM_TEST_TIMING_DIR:-$TMP_BASE/timing}"
      if ! timing_run="$(timing_run_dir "$timing_base")"; then
        fail_step "pfm: timing run directory could not be created under $timing_base"; return
      fi
      timing_run_note "$timing_run"
      pfm_e2e_rows "$d" "$timing_run" ;;
    # Cross-package unit coverage merged with any e2e GOCOVERDIR run, thresholded
    # by pfm/.testcoverage.yml (a ratchet: measured, raised, never lowered).
    # COVER_DIR is where the profiles land — the fence sets it to container HOME
    # because the worktree mount is read-only.
    cover)   run "pfm: coverage (go-test-coverage)" -- make -C "$d" --no-print-directory cover ;;
    all)     act_pfm build; act_pfm verify; act_pfm test ;;
  esac
}

dispatch() { # dispatch <project> <action>
  case "$1" in
    templates) act_templates "$2" ;;
    pfm)  act_pfm "$2" ;;
  esac
}

# ─── iso — the container fence ───────────────────────────────────────────────
# Runs a command inside the ONE shared pfm-dev container (infra/fence/shared.sh) with THIS
# checkout — the worktree this script belongs to — at /worktree, read-only: every call is a
# `docker exec` with its own pid and mount namespaces, its own HOME, /tmp, /var/tmp and /dev/shm,
# removed at the end (infra/fence/shared-run.sh), and its own network namespace (loopback only, so a
# fixed test port never collides), except `install`, which fetches from outside, the interactive
# `iso shell`, and `iso run` under PFM_FENCE_NET=shared, which share the container's network. Files are edited
# on the host; the container only builds and tests. `iso sim` alone keeps a container of its own
# per call (docker compose run of the pfm-sim image: Chrome, a per-worktree harvester volume).
# First output line is the fence proof (container hostname + HOME + /worktree + run id).
# BROKEN STATE: docker missing, its DAEMON unreachable, or the compose file
# missing = TOOLCHAIN-MISSING and a non-zero exit — never a host fallback; a run
# that cannot print its fence proof did not run inside the fence. The daemon is
# probed explicitly (iso_preflight, before the fence config): an installed `docker` binary with nothing behind it is the
# common failure, and it must be named as TOOLCHAIN-MISSING here rather than
# surfacing later as an opaque connect error.
# sim_volume — this worktree's harvester volume for `iso sim`, named by
# infra/fence/housekeeping.sh's fence_sim_volume (sourced in cmd_iso), whose
# checkouts step removes it once the worktree is gone.
sim_volume() { fence_sim_volume "$REPO_ROOT"; }

# fence_config_load <caller>: runs fence_config_init from a sourced
# infra/fence/shared.sh; a shared.sh without it is TOOLCHAIN-MISSING, an
# invalid knob the init's own line — both exit 1, never a run on unset flags.
fence_config_load() {
  if ! declare -F fence_config_init >/dev/null; then
    fail_step "$1: TOOLCHAIN-MISSING — infra/fence/shared.sh defines no fence_config_init"; exit 1
  fi
  fence_config_init || { fail_step "$1: the fence config is invalid — see the line above"; exit 1; }
}

cmd_iso() { # cmd_iso <action> [project | command…]
  local action="${1:-}" target="${2:-pfm}"
  local compose="$REPO_ROOT/infra/fence/docker-compose.yml"
  if [[ ! -f "$compose" ]]; then
    fail_step "iso: TOOLCHAIN-MISSING — $compose not found"; exit 1
  fi
  case "$action" in
    shell|install|build|typecheck|verify|test|e2e|cover|all|status|gate|run|sim|sim-reset) ;;
    *) echo "usage: dev.sh iso {install|build|typecheck|verify|test|cover|all|status|e2e|shell} [project] | iso gate | iso {run|sim} <command…> | iso sim-reset" >&2; exit 2 ;;
  esac
  if [[ "$action" == gate && $# -gt 1 ]]; then
    echo "usage: dev.sh iso gate — the full gate runs pfm and templates together, once, right before the merge (.claude/scripts/test.sh --full)" >&2; exit 2
  fi
  # The fence config stands: the entry above ran iso_preflight and fence_config_init (infra/fence/shared.sh).
  # infra/fence/housekeeping.sh: fence_volumes_ensure (the cache volumes) and
  # fence_sim_volume; housekeeping itself runs detached when a shared container
  # starts (infra/fence/shared.sh), never on the per-call path.
  . "$REPO_ROOT/infra/fence/housekeeping.sh"

  # The fence mount contract (PFM_DEV_WORKTREE / PFM_DEV_GIT_COMMON /
  # PFM_DEV_GIT_DIR_REL) is resolved once, in infra/fence/fence-env.sh; shared.sh
  # and docker-compose.yml read its exports, so they never drift.
  local git_common
  ROOT="$REPO_ROOT" FENCE_CALLER="iso" . "$REPO_ROOT/infra/fence/fence-env.sh"
  git_common="$PFM_DEV_GIT_COMMON"
  # The leak denylist is untracked and lives only in the main checkout, so a
  # linked worktree's mount never carries it; the run gets a copy (LEAK_TERMS
  # wins). Without one the in-fence leak gate fails loudly — never a fake pass.
  local terms="${LEAK_TERMS:-$(dirname "$git_common")/scripts/leak-terms.txt}"
  local proof='echo "fence: container=$(hostname) HOME=$HOME work=$(pwd) run=${PFM_FENCE_RUN_ID:-none}"'
  local service=pfm-dev
  [[ "$action" != sim ]] || service=pfm-sim
  if [[ "$action" != sim-reset ]]; then
    fence_shared_init || { fail_step "iso: the shared fence could not be resolved — see the line above"; exit 1; }
    FENCE_IMAGE_MEMO_DIR="$FENCE_SH_HOST/$FENCE_SH_WT"
    # infra/fence/image-key.sh: a service image is built only when the key of its
    # build inputs differs from the pfm.fence.inputs label the image carries.
    . "$REPO_ROOT/infra/fence/image-key.sh"
    fence_image_prepare "$compose" "$service" || { fail_step "iso: the $service image could not be keyed — see the line above"; exit 1; }
  fi
  local -a extra=()
  # Profiling, step-scheduling and gate-slice knobs reach the fence when the caller set them, TESTFLAGS too.
  if [[ -n "${TESTFLAGS+x}" ]]; then extra+=(-e "TESTFLAGS=$TESTFLAGS"); fi
  local knob
  for knob in STEPS_JOBS STEPS_HEAVY_JOBS STEPS_BOUND_S STEPPROF_TRACE STEPPROF_GRACE_TICKS PFM_TEST_PROFILE PFM_GATE_FIXTURES PFM_GATE_ONLY PFM_GATE_SKIP; do
    if [[ -n "${!knob+x}" ]]; then extra+=(-e "$knob=${!knob}"); fi
  done
  # Every exported PFM_FENCE_* knob reaches the fence, except the per-run names
  # shared.sh and shared-run.sh set themselves and the caller's host pids; the
  # shared container's runs take the profile and caps shared.sh hands them, the
  # effective ones under a CAPS CONFLICT, never the caller's.
  local name
  local -a knob_env=() knob_env_shared=()
  while IFS= read -r name; do
    case "$name" in PFM_FENCE_RUN_ID|PFM_FENCE_WATCH_PIDS|PFM_FENCE_CONCURRENT) continue ;; esac
    knob_env+=(-e "$name=${!name}")
    case "$name" in PFM_FENCE_PROFILE|PFM_FENCE_CPUS|PFM_FENCE_MEM|PFM_FENCE_PIDS|PFM_FENCE_CPUSET|PFM_FENCE_HEARTBEAT_S|PFM_FENCE_TEST_P) ;;
      *) knob_env_shared+=(-e "$name=${!name}") ;; esac
  done < <(compgen -e PFM_FENCE_ || true)

  case "$action" in
    sim)
      # The real-simulation fence: `run` on the pfm-sim service — Google Chrome
      # (headless only), and pfm plus harvester built from their source checkouts with the
      # harvester's browser rung on (infra/fence/sim-entry.sh prints its own
      # `sim:` proof line or BOOTSTRAP-FAILED). The harvester state persists in
      # a volume keyed by this worktree's path, so a second run skips
      # provisioning and two worktrees never share a sidecar.
      local cmd="${*:2}"
      [[ -z "$cmd" ]] && { echo "usage: dev.sh iso sim <command…>" >&2; exit 2; }
      fence_volumes_ensure
      [[ ! -f "$terms" ]] || extra+=(-v "$terms:/pfm-leak-terms.txt:ro" -e LEAK_TERMS=/pfm-leak-terms.txt)
      mkdir -p "$TMP_BASE/timing"
      extra+=(${knob_env[@]+"${knob_env[@]}"} -e COVER_DIR=/root/cover -v "$TMP_BASE/timing:/pfm-timing" -e PFM_TEST_TIMING_DIR=/pfm-timing
        -e "PFM_TEST_TIMING_HOST=$TMP_BASE/timing" -v "$(sim_volume):/root/.local/state/harvester")
      # sim-entry.sh runs go directly, so the knob maps to GOMAXPROCS here, as shared.sh does for exec; empty leaves it unset.
      [[ -z "${PFM_FENCE_GOMAXPROCS:-}" ]] || extra+=(-e "GOMAXPROCS=$PFM_FENCE_GOMAXPROCS")
      docker compose -f "$compose" run --rm ${FENCE_IMAGE_BUILD[@]+"${FENCE_IMAGE_BUILD[@]}"} "${extra[@]}" pfm-sim bash -c "$proof; $cmd"
      return ;;
    sim-reset)
      # Drops this worktree's harvester volume (several GB of provisioned
      # sidecars); the next `iso sim` provisions from scratch. An absent volume
      # is reported as absent, a failed removal fails.
      local volume; volume="$(sim_volume)"
      if ! docker volume inspect "$volume" >/dev/null 2>&1; then
        info "iso sim-reset: $volume does not exist — nothing to drop"; return 0
      fi
      docker volume rm "$volume" >/dev/null || { fail_step "iso sim-reset: could not drop $volume (in use by a running sim?)"; exit 1; }
      ok "iso sim-reset: dropped $volume"; return ;;
  esac

  # Every other action: the shared container (infra/fence/shared.sh, sourced above).
  FENCE_SH_COMPOSE="$compose"
  FENCE_SH_TERMS="$terms"
  # The worktree mount is read-only; coverage profiles land in the run's own HOME.
  FENCE_SH_ENV=(-e COVER_DIR=/root/cover ${extra[@]+"${extra[@]}"} ${knob_env_shared[@]+"${knob_env_shared[@]}"})
  # PFM_TEST_TIMING_HOST maps the fence's /pfm-timing back to its host path; the fence writes
  # the run dir's host path to the note PFM_TEST_RUN_NOTE, and this script's EXIT trap prints
  # it as the last line.
  local timing_host="$FENCE_SH_HOST/$FENCE_SH_WT/timing"
  TIMING_RUN_NOTE="$(mktemp "$timing_host/.run-note.XXXXXX")" \
    || { fail_step "iso: the run-dir note could not be created under $timing_host"; exit 1; }
  case "$action" in
    shell)
      fence_shared_exec tty "$proof; exec zsh -i" ;;
    install)
      fence_shared_exec shared "$proof; ./.claude/scripts/dev.sh $action $target" ;;
    build|typecheck|status|verify|test|e2e|cover|all)
      fence_shared_exec private "$proof; ./.claude/scripts/dev.sh $action $target" ;;
    gate)
      # The flight gate: pfm and templates rows as concurrent steps in ONE run, the
      # per-step table in the run dir under /pfm-timing. The whole gate runs under
      # the egress recorder inside the run's own network namespace, so its verdict
      # sees this run's packets alone; the verdict is the last line.
      local gate_rc=0
      fence_shared_exec private "$proof; bash infra/fence/egress.sh run ./.claude/scripts/dev.sh gate all" || gate_rc=$?
      # The permanent ledger lives on the host: append this run (and any real
      # gate run not yet recorded).
      bash "$REPO_ROOT/infra/fence/gate-history.sh" ingest "$timing_host" --host-load-now \
        || echo "gate-history: LEDGER-NOT-WRITTEN — ingest exited $? (the gate verdict above stands)" >&2
      return "$gate_rc" ;;
    run)
      # An arbitrary command inside the fence, from the worktree root — for the
      # probes the fixed rows do not cover (`go test -json ./cmd/pfm`, a single
      # package, `make -C pfm lint`). Exit status is the command's own.
      # Its own network namespace by default; PFM_FENCE_NET=shared opts into the container's network
      # for a command that fetches from outside.
      local cmd="${*:2}" net="$PFM_FENCE_NET"
      [[ -z "$cmd" ]] && { echo "usage: dev.sh iso run <command…>" >&2; exit 2; }
      fence_shared_exec "$net" "$proof; $cmd" ;;
  esac
}

usage() {
  cat >&2 <<EOF
usage: dev.sh <command> [project]

commands:
  status [project]       toolchain, projects, git, install state (default);
                         a project narrows the scope to that project's toolchain
  install                fetch dependencies
  build                  compile
  typecheck              vet / tsc --noEmit
  verify                 pre-test gates (pfm: go vet, fmt-check, lint-new, architecture ratchet;
                         templates: clone ratchet, leak + token gates) — fence only
  test                   run the test suite (pfm: unit rows, then the e2e rows) — fence only
  cover                  pfm coverage: unit + e2e profiles merged, thresholded (.testcoverage.yml) — fence only
  all                    verify + build + test for the project — fence only
  gate [project]         verify + test rows as concurrent steps in one run, a per-step
                         table (step · verdict · seconds) in the timing dir — fence only
  iso <cmd> [project]    run any command above — plus e2e | shell — inside the ONE
                         shared pfm-dev fence container (infra/fence/shared.sh): a
                         docker exec per call, worktree at /worktree, its own
                         namespaces, HOME and /tmp
  iso gate               the full gate: pfm and templates as concurrent steps in ONE
                         run, the per-step table, the gate wall budget, the ledger row
                         (.claude/scripts/test.sh --full)
  iso run <command…>     any command in the fence from the worktree root
  iso sim <command…>     run a command in the real-simulation fence: Google Chrome,
                         an X display, pfm installed from the worktree, browser rung on
  iso sim-reset          drop this worktree's sim harvester volume

projects: ${PROJECTS[*]} | all (default)

fence knobs: fence_config_init (infra/fence/shared.sh) owns every PFM_FENCE_* name,
its default and its validation; iso and the in-fence test, e2e, all and gate paths
run it first, and an invalid value exits non-zero before any run. Among them:
  PFM_FENCE_PROFILE      desktop | native | auto (auto reads the Docker daemon's OS and
                         resources, never the hostname); native overrides five desktop
                         defaults: PFM_FENCE_CPUS 20 (desktop 6), PFM_FENCE_MEM 24g
                         (5g), PFM_FENCE_PIDS 8192 (4096), PFM_FENCE_TEST_P 6 (desktop
                         empty, sized from the CPUs) and STEPS_HEAVY_JOBS 4 (2); every
                         other knob is shared
  PFM_FENCE_CPUS         the container's CPU cap; 0 sets no quota
  PFM_FENCE_CPUSET       the container's pinned CPUs; empty leaves it unpinned
  PFM_FENCE_MEM          the container's memory cap, memory + swap
  PFM_FENCE_PIDS         the container's process limit, threads counted; 0 sets none
  PFM_FENCE_GOMAXPROCS   GOMAXPROCS in the fence; empty leaves it unset (Go follows the CPUs)
  PFM_FENCE_TEST_P       go test package concurrency, -p (empty: the CPU cap)
  PFM_FENCE_E2E_P, PFM_FENCE_E2E_PARALLEL, PFM_FENCE_TEST_COUNT, PFM_FENCE_E2E_TIMEOUT
                         the tagged e2e rows' -p, -parallel (empty: go's default),
                         -count and -timeout
  PFM_FENCE_IDLE_S       a container with no live run exits after this long
  PFM_FENCE_HEARTBEAT_S  a run whose caller stops beating this long is killed
  PFM_FENCE_NET          iso run's network: private (loopback only) or shared
A caller whose caps differ from the running container's while another run is live
leaves them unchanged, prints CAPS CONFLICT and runs under the effective caps, which
the run records.

Every project that cannot be checked reports TOOLCHAIN-MISSING or NOT-INSTALLED
and exits non-zero. A skipped check is never a pass.
EOF
  exit 2
}

CMD="${1:-status}"
TARGET="${2:-all}"

# A suite never runs on the host: its tests spawn tmux sessions, git repos and
# processes against whatever machine they run on. The fence sets
# PFM_DEV_FENCE=1 (infra/fence/docker-compose.yml, infra/fence/shared.sh) inside a
# container (/.dockerenv): an exported variable alone never passes. A
# GitHub-hosted runner (GITHUB_ACTIONS=true, RUNNER_ENVIRONMENT=github-hosted)
# passes too: it is a throwaway machine, so ci.yml runs the gate on it natively.
# Everywhere else the suite runs in the fence instead. scripts/platform.sh
# (platform_in_fence) is the rule; pfm/internal/testjail/fence.go (admitted) applies it to Go.
case "$CMD" in
  test|e2e|cover|all|verify|gate)
    # shellcheck source=../../scripts/platform.sh
    . "$REPO_ROOT/scripts/platform.sh" || { echo "dev.sh: cannot source $REPO_ROOT/scripts/platform.sh" >&2; exit 2; }
    if ! platform_in_fence; then
      echo "FENCE-ONLY: dev.sh $CMD never runs on the host — running: dev.sh iso $CMD ${2:-}" >&2
      exec bash "${BASH_SOURCE[0]}" iso "$CMD" ${2:+"$2"}
    fi ;;
esac

case "$CMD" in
  status) cmd_status "$TARGET" ;;
  install|build|test|e2e|typecheck|verify|cover|all)
    if [[ "$CMD" == test || "$CMD" == e2e || "$CMD" == all ]]; then
      . "$REPO_ROOT/infra/fence/shared.sh"; fence_config_load "dev.sh $CMD"
    fi
    if [[ "$TARGET" == "all" ]]; then
      for p in "${PROJECTS[@]}"; do head_ "$p :: $CMD"; dispatch "$p" "$CMD"; done
    else
      proj_dir "$TARGET" >/dev/null 2>&1 || { echo "unknown project: $TARGET" >&2; usage; }
      head_ "$TARGET :: $CMD"
      dispatch "$TARGET" "$CMD"
    fi ;;
  iso) cmd_iso "${@:2}" ;;
  gate)
    . "$REPO_ROOT/infra/fence/shared.sh"; fence_config_load "dev.sh gate"
    case "$TARGET" in
      pfm|templates|all) gate_run "$TARGET" || FAILURES=$((FAILURES + 1)) ;;
      *) echo "unknown gate target: $TARGET" >&2; usage ;;
    esac ;;
  -h|--help|help) usage ;;
  *) echo "unknown command: $CMD" >&2; usage ;;
esac

if (( FAILURES > 0 )); then
  printf '\n%s%d step(s) failed or could not run.%s\n' "$RED" "$FAILURES" "$OFF"
  exit 1
fi
printf '\n%sall steps passed.%s\n' "$GREEN" "$OFF"
