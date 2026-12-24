#!/usr/bin/env bash
# test.sh — the one test command: the affected tests and the static checks of the paths you name, or
# the full gate.
#   .claude/scripts/test.sh <path>[::<selector>]...
#   .claude/scripts/test.sh --full
# A path is any file of the repository, pfm/ and every other unit in one call, resolved by the one
# resolver, .claude/scripts/unit-path.sh (cwd-relative, repository-relative, pfm-relative or absolute;
# a file deleted at HEAD drops silently and still brings its unit's checks). Each path brings its
# affected tests:
#   pfm/**/*_test.go          go test -v of its package (pfm/e2e/ with the e2e tag; a jail file, one
#                             whose //go:build line names jail unnegated, with the jail tag; any other
#                             untagged, the unit tier inside testjail's unit net), -count, -timeout, -p
#                             and -parallel (the last two only when set) from the fence config
#                             (PFM_FENCE_TEST_COUNT, PFM_FENCE_AFFECTED_*: infra/fence/shared.sh), -run the
#                             ::selector byte for byte, else every Test and Fuzz func of the file
#                             (TestMain excluded); a test file with none runs its whole package
#   pfm/**/*.go               its whole package: untagged (label pfm/{dir}/), then with the jail tag
#                             -run every Test and Fuzz func of its jail files but darwin-only ones
#                             (label pfm/{dir}/ (jail)) when it has one; the untagged run is left
#                             out when the package has jail files and no other test file
#   pfm/journey/*.go          go vet -tags journey of pfm/journey/... for Linux and GOOS=darwin, no
#                             selector, never a go test: the suite runs only on its own disposable
#                             machine (infra/fence/journey/run.sh); pfm/journey/harness/ tests as any package
#   pfm/scripts/*_test.sh     bash; pfm/scripts/x.sh brings pfm/scripts/x_test.sh when it exists
#   *.test.mjs                node --test (TAP); ::selector is --test-name-pattern; x.mjs brings x.test.mjs
#   *_test.py                 importing unittest: python3 -m unittest, its own directory as PYTHONPATH
#                             (the import root `python3 x_test.py` gives it), ::selector is -k; else a
#                             script-style test: python3 x_test.py, no selector, its `ok <case>` lines
#                             the proof; x.py brings x_test.py
#   scripts/test-*.py         python3, no selector; scripts/x.{sh,py} brings scripts/test-x.{sh,py}
#   *_test.sh, scripts/test-*.sh  bash, no selector; .claude/scripts/x.sh brings scripts/test-x.sh
#                             (dev.sh: scripts/test-dev-report.sh and infra/fence/tests/
#                             iso-housekeeping_test.sh, format-md.sh: scripts/test-format-md.sh on that
#                             copy, worktree.conf: scripts/test-worktree-local.sh,
#                             templates/project/scripts/worktree.conf: scripts/test-worktree.sh,
#                             templates/global/scripts/worktree.sh: both,
#                             templates/project/scripts/alloc-ports.sh: scripts/test-alloc-ports.sh);
#                             infra/fence/x.sh brings infra/fence/tests/x_test.sh;
#                             a sourced helper brings its users' tests: scripts/shtest.sh,
#                             scripts/stub-root.sh and scripts/worktree-verbs.sh every tracked test naming
#                             it, infra/fence/mkdir-lock.sh its own and the shared and gate-history
#                             tests, infra/fence/local-env.sh the fence-env and iso-housekeeping tests
# The rules hold under pfm/ as everywhere. Any other file brings no test, only checks, and is named on
# its own `TEST UNCOVERED <file>` line, a gap that does not fail the run. The checks, every one run
# even after one fails:
#   pfm paths      fmt (golangci-lint fmt --diff, named .go files), typecheck (go vet, untagged then
#                  -tags jail, of the named .go files' packages plus every module package importing
#                  one, test imports included; with no named .go file the whole module), lint-new (make lint-new LINT_PKGS=those packages:
#                  FAIL on a finding in a named file or any `(typecheck)` finding; others are burn-down),
#                  arch, launch-literals
#   any path       rumdl (named .md files), leak (named files)
#   other paths    clone, placeholders, scratch-paths, output-styles, descriptions, codex-markers
# Everything runs in the shared fence (dev.sh iso run, PFM_FENCE_NET=private: the run's own network
# namespace), in ONE run: tests in the order named, then the checks. Every tool is the fence image's
# (no host tool, no setup step); one it lacks is `CHECK FAIL image (the fence image lacks: …)` and no
# check runs. A runner that exits 0 without proving a test is red: a Go
# run with no `--- PASS` line, `[no tests to run]` or `[no test files]`, or a `--- SKIP` for a test
# pfm/scripts/known-skips.tsv does not list for that package (a subtest by its parent's row); a TAP
# run with `# pass 0`, only the file itself as the passing test, or `# skipped|todo N`; a unittest run
# with `Ran 0 tests`, `skipped=N`, or exit 5 `NO TESTS RAN`; a script-style Python test with no `ok `
# line. A shell test is judged by its exit code.
# Output: before the first Go test, `PROFILE <host path>`: the run directory under the fence's timing
# base, outliving the call, that every Go test process profiles into (PFM_TEST_ARTIFACT_DIR: summary.json,
# failure bundles), the newest 20 kept; `PROFILE NOT KEPT (…)` when it cannot be made. Then one
# `TEST <PASS|FAIL|NO-TEST-RAN|UNLISTED-SKIP|SKIPPED> …` line per test invocation, one
# `TEST UNCOVERED …` line per named file no test maps to, one
# `CHECK <PASS|FAIL|SKIP> …` line per check, then `TESTS …`, `STATIC …`, on red the log's last 40
# other lines, `VERDICT PASS|FAIL`, and last `log: <path>` — /tmp/{project}/test/{UTC}-{pid}.log holds
# the whole run, every runner's own output indented `  | ` so only this run's summary lines sit at
# column 0. Exit 0 PASS, 1 FAIL, 2 usage.
# --full is the full gate (dev.sh iso gate): pfm, templates, e2e and the fence self-tests as concurrent
# steps in one run, the STEPS line, RUN DIR, gate.tsv, the budget and the ledger row, streamed as it runs
# and kept in the log; then its `VERDICT PASS|FAIL` from the gate's closing line (`all steps passed.` or
# `N step(s) failed or could not run.`) and `log: <path>`, exit 0 PASS, else the gate's code (1 when it
# exited 0 without its closing line). It runs ONCE per worktree, right before its merge.
# BROKEN STATE: a missing unit-path.sh or dev.sh errors on source/exec; a usage or path problem exits 2
# with a named line and never reaches the fence; a fence run (tests or --full) that dies before its verdict prints
# `VERDICT FAIL (…)` naming why (docker absent, its daemon unreachable, or the run's exit code), never
# a pass, and so does a PASS verdict the run's non-zero exit contradicts; a test that ran nothing or skipped one is red, never green.
set -euo pipefail
ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)"
usage() { echo 'usage: test.sh <path>[::<selector>]... | test.sh --full' >&2; exit 2; }
# shellcheck source=.claude/scripts/unit-path.sh
source "$ROOT/.claude/scripts/unit-path.sh"
DEV="$ROOT/.claude/scripts/dev.sh"

# ─── fence half ───────────────────────────────────────────────────────────────────────────────────
# test.sh --fence <units> <n> <invocation>×n <file>...: run inside the fence by the host half.
T_TOTAL=0; T_FAILED=0; S_FAIL=0
t_line() { # t_line <word> <label> [detail]
  echo "TEST $1 $2${3:+ $3}"
}
t_done() { # t_done <label> <rc>
  T_TOTAL=$((T_TOTAL + 1))
  if [ "$2" = 0 ]; then t_line PASS "$1"; else T_FAILED=$((T_FAILED + 1)); fi
}
t_none() { # t_none <file>: a named file no test maps to — a gap, never counted as a test
  t_line UNCOVERED "$1" '(no test file maps to it — its checks only)'
}
t_out() { # t_out <runner output>: into the log indented, so a nested run's TEST/CHECK/VERDICT lines
  # never read as this run's (the host takes only column-0 summary lines)
  [ -z "$1" ] || sed 's/^/  | /' <<<"$1"
}
P_ROOT='' P_KEPT=20
p_root() { # p_root: once, before the run's first Go test — PFM_TEST_ARTIFACT_DIR on a run directory under
  # the fence's timing base (PFM_TEST_TIMING_DIR, the host's PFM_TEST_TIMING_HOST), which outlives the
  # call, the newest P_KEPT kept; one column-0 PROFILE line names its host path
  [ -z "$P_ROOT" ] || return 0
  P_ROOT=none
  local base="${PFM_TEST_TIMING_DIR:-}" dir old
  if [ -z "$base" ]; then
    echo "PROFILE NOT KEPT (PFM_TEST_TIMING_DIR unset: a red Go test's bundle stays in this call's /tmp)"; return 0
  fi
  dir="$base/test-sh/$(date -u +%Y%m%dT%H%M%SZ)-$$"
  if ! mkdir -p "$dir"; then echo "PROFILE NOT KEPT ($dir could not be created: a red Go test's bundle stays in this call's /tmp)"; return 0; fi
  while IFS= read -r old; do rm -rf "${base:?}/test-sh/$old"; done < <(ls -1 "$base/test-sh" | sort -r | awk -v k="$P_KEPT" 'NR > k')
  P_ROOT="$dir"; export PFM_TEST_ARTIFACT_DIR="$dir"
  echo "PROFILE ${PFM_TEST_TIMING_HOST:-$base}/${dir#"$base"/}"
}
t_go() { # t_go <label> <import path> <command>...
  local label=$1 pkg=$2 out c=0 t cls skips=0 unlisted=0; shift 2
  p_root
  out="$("$@" 2>&1)" || c=$?
  t_out "$out"
  if [ "$c" = 0 ]; then
    while IFS= read -r t; do
      [ -n "$t" ] || continue
      skips=1
      cls="$(awk -F'\t' -v p="$pkg" -v t="$t" -v parent="${t%%/*}" '$1 == p && ($2 == t || $2 == parent) { print $3; exit }' pfm/scripts/known-skips.tsv 2>/dev/null)"
      if [ -z "$cls" ]; then t_line UNLISTED-SKIP "$t" "in $label"; unlisted=1; fi
    done < <(sed -n 's/^[[:space:]]*--- SKIP: \([^ ]*\).*/\1/p' <<<"$out")
    if [ "$skips" = 1 ] && [ ! -r pfm/scripts/known-skips.tsv ]; then
      echo "test.sh: pfm/scripts/known-skips.tsv unreadable — every skip counts as unlisted"
    fi
    if [ "$unlisted" = 1 ]; then c=1
    elif grep -qE '\[no tests to run\]|\[no test files\]' <<<"$out" || ! grep -qE '^[[:space:]]*--- PASS' <<<"$out"; then
      t_line NO-TEST-RAN "$label"; c=1
    fi
  else
    t_line FAIL "$label" "(exit $c)"
  fi
  t_done "$label" "$c"
}
t_sh() { # t_sh <label> <command>...: the exit code alone
  local label=$1 c=0; shift
  "$@" 2>&1 | sed 's/^/  | /'
  c="${PIPESTATUS[0]}"
  [ "$c" = 0 ] || t_line FAIL "$label" "(exit $c)"
  t_done "$label" "$c"
}
t_proof() { # t_proof <label> <tap|unittest|script> <command>...
  local label=$1 kind=$2 out c=0; shift 2
  out="$("$@" 2>&1)" || c=$?
  t_out "$out"
  if [ "$c" != 0 ]; then
    if [ "$kind" = unittest ] && [ "$c" = 5 ] && grep -Fxq 'NO TESTS RAN' <<<"$out"; then t_line NO-TEST-RAN "$label"; c=1
    else t_line FAIL "$label" "(exit $c)"; fi
  elif [ "$kind" = tap ]; then
    if ! grep -Eq '^# pass [1-9]' <<<"$out" || grep -Fxq "ok 1 - ${label%%::*}" <<<"$out"; then t_line NO-TEST-RAN "$label"; c=1
    elif grep -Eq '^# (skipped|todo) [1-9]' <<<"$out"; then t_line SKIPPED "$label"; c=1; fi
  elif [ "$kind" = script ]; then
    if ! grep -Eq '^ok ' <<<"$out"; then t_line NO-TEST-RAN "$label"; c=1; fi
  else
    if ! grep -Eq '^Ran [1-9][0-9]* tests?' <<<"$out"; then t_line NO-TEST-RAN "$label"; c=1
    elif grep -Eq 'skipped=[1-9]' <<<"$out"; then t_line SKIPPED "$label"; c=1; fi
  fi
  t_done "$label" "$c"
}

s_verdict() { # s_verdict <check> <rc> <output> [note]: the tool's output indented, then the CHECK line
  local l
  if [ -n "$3" ]; then while IFS= read -r l; do printf '  | %s\n' "$l"; done <<<"$3"; fi
  if [ "$2" = 0 ]; then echo "CHECK PASS $1${4:+ $4}"; else echo "CHECK FAIL $1"; S_FAIL=1; fi
}
s_check() { # s_check <name> <command>...
  local name="$1" out rc=0; shift
  out="$("$@" 2>&1)" || rc=$?
  s_verdict "$name" "$rc" "$out"
}
s_skip() { echo "CHECK SKIP $1 (no named file it applies to)"; }

static_pfm() { # static_pfm <file>...: pfm's checks over the named files
  local gofiles=() pkgs=() f g d out rc mod lrc listed namedips vetpkgs ip imps i p hit seen burn path named
  for f in "$@"; do case "$f" in pfm/*.go) gofiles+=("${f#pfm/}") ;; esac; done
  if [ "${#gofiles[@]}" = 0 ]; then
    s_skip fmt
  else
    rc=0; out="$(cd pfm && "$S_LINT" fmt --diff "${gofiles[@]}" 2>&1)" || rc=$?
    if [ -n "$out" ] && [ "$rc" = 0 ]; then rc=1; fi
    s_verdict fmt "$rc" "$out"
  fi
  for g in "${gofiles[@]+"${gofiles[@]}"}"; do
    d="$(dirname "$g")"; if [ "$d" = . ]; then d=.; else d="./$d"; fi
    case " ${pkgs[*]+"${pkgs[*]}"} " in *" $d "*) ;; *) pkgs+=("$d") ;; esac
  done
  if [ "${#pkgs[@]}" = 0 ]; then
    s_check typecheck bash -c 'go -C pfm vet ./... && go -C pfm vet -tags jail ./...'
  else
    mod="$(sed -n 's/^module[[:space:]]*//p' pfm/go.mod)"
    lrc=0; listed=
    if [ -z "$mod" ]; then lrc=1; listed='pfm/go.mod names no module path'
    else
      listed="$(go -C pfm list -tags jail -e -f '{{.ImportPath}}{{"\t"}}{{join .Imports " "}} {{join .TestImports " "}} {{join .XTestImports " "}}' ./... 2>&1)" || lrc=$?
    fi
    if [ "$lrc" != 0 ]; then
      s_verdict typecheck "$lrc" "go list (the importers of the named packages) failed — no package was vetted:
$listed"
    else
      namedips=" "; for p in "${pkgs[@]}"; do if [ "$p" = . ]; then namedips+="$mod "; else namedips+="$mod/${p#./} "; fi; done
      vetpkgs=("${pkgs[@]}")
      while IFS=$'\t' read -r ip imps; do
        for i in $imps; do
          case "$namedips" in *" $i "*)
            if [ "$ip" = "$mod" ]; then p=.; else p="./${ip#"$mod"/}"; fi
            case " ${vetpkgs[*]} " in *" $p "*) ;; *) vetpkgs+=("$p") ;; esac
            break ;;
          esac
        done
      done <<<"$listed"
      s_check typecheck bash -c 'go -C pfm vet "$@" && go -C pfm vet -tags jail "$@"' _ "${vetpkgs[@]}"
    fi
  fi
  if [ "${#gofiles[@]}" = 0 ]; then
    s_skip lint-new
  else
    rc=0
    out="$(make -C pfm --no-print-directory lint-new "LINT_PKGS=${pkgs[*]}" 2>&1)" || rc=$?
    hit=0; seen=0; burn=()
    while IFS= read -r l; do
      [[ "$l" =~ ^([^[:space:]:]+):[0-9]+(:[0-9]+)?:\  ]] || continue
      seen=$((seen + 1)); path="${BASH_REMATCH[1]}"
      if [[ "$l" =~ \(typecheck\)[[:space:]]*$ ]]; then hit=1; continue; fi
      path="${path#"$ROOT"/}"; path="${path#./}"; path="${path#pfm/}"
      named=0
      for g in "${gofiles[@]}"; do if [ "$path" = "$g" ]; then named=1; fi; done
      if [ "$named" = 1 ]; then hit=1; else burn+=("$l"); fi
    done <<<"$out"
    if [ "$rc" = 0 ]; then s_verdict lint-new 0 "$out"
    elif [ "$seen" = 0 ]; then s_verdict lint-new "$rc" "lint-new exited $rc with no finding line — a tool or config error, not a lint verdict:
$out"
    elif [ "$hit" = 1 ]; then s_verdict lint-new "$rc" "$out"
    else s_verdict lint-new 0 "$out" "(burn-down, not your red: ${#burn[@]} finding(s), none on a file you named)"; fi
  fi
  s_check arch make -C pfm --no-print-directory arch
  s_check launch-literals go -C pfm test ./internal/claudelaunch/ -run TestNoLaunchLiteralOutsideRegistry -count=1
}

# The catalogue shims infra/fence/checks.sh's functions call (dev.sh defines them for itself): a
# fail_step marks the check FAIL.
head_() { printf '\n-- %s\n' "$*"; }
ok() { printf '  PASS  %s\n' "$*"; }
info() { printf '        %s\n' "$*"; }
fail_step() { printf '  FAIL  %s\n' "$*"; echo x >>"$S_FAILMARK"; }
run() { local label="$1"; shift; [[ "${1:-}" == "--" ]] && shift; info "\$ $*"; if "$@"; then ok "$label"; else fail_step "$label (exit $?)"; fi; }
s_shim() { # s_shim <name> <catalogue function>: in a subshell, so a die is a FAIL, not this run's end
  local name="$1" fn="$2" rc=0 out
  : >"$S_FAILMARK"
  out="$( (set -e; "$fn") 2>&1)" || rc=$?
  [ ! -s "$S_FAILMARK" ] || rc=1
  s_verdict "$name" "$rc" "$out"
}

static_files() { # static_files <file>...: rumdl over the named .md files, leak over every named file
  local md=() f rc out note
  for f in "$@"; do case "$f" in *.md) md+=("$f") ;; esac; done
  if [ "${#md[@]}" = 0 ]; then s_skip rumdl
  else s_check rumdl rumdl check --output-format concise "${md[@]}"; fi
  if [ "$#" = 0 ]; then s_skip leak
  else
    rc=0; out="$(bash scripts/leak-check.sh --files "$@" 2>&1)" || rc=$?
    note=; if grep -q 'PRIVATE COVERAGE SKIPPED' <<<"$out"; then note='(structural-only)'; fi
    s_verdict leak "$rc" "$out" "$note"
  fi
}

static_templates() { # the templates unit's unit-wide checks
  s_check clone bash scripts/clone-check.sh
  REPO_ROOT="$ROOT"; TMP_BASE="$S_SCRATCH"
  # repo_git: the catalogue's git, the run's mounted Git directory (dev.sh sources it for itself).
  # shellcheck source=pfm/scripts/repo-git.sh
  if out="$(source "$ROOT/pfm/scripts/repo-git.sh" 2>&1 && source "$ROOT/infra/fence/checks.sh" 2>&1)" &&
    source "$ROOT/pfm/scripts/repo-git.sh" && source "$ROOT/infra/fence/checks.sh"; then
    s_shim placeholders checks_templates_placeholders
    s_shim scratch-paths checks_templates_scratch_paths
    s_shim output-styles checks_templates_output_styles
  else
    s_verdict placeholders 1 "pfm/scripts/repo-git.sh or infra/fence/checks.sh could not be sourced: $out"
    s_verdict scratch-paths 1 "pfm/scripts/repo-git.sh or infra/fence/checks.sh could not be sourced"
    s_verdict output-styles 1 "pfm/scripts/repo-git.sh or infra/fence/checks.sh could not be sourced"
  fi
  s_check descriptions bash scripts/description-check.sh
  s_check codex-markers node scripts/check-codex-markers.mjs
}

missing_tools() { # missing_tools <units> <has md> <has go>: one name per line
  local t
  S_LINT=
  case ",$1," in *,pfm,*)
    for t in go make; do command -v "$t" >/dev/null 2>&1 || echo "$t"; done
    if [ "$3" = 1 ]; then
      S_LINT="$(command -v golangci-lint || true)"
      [ -n "$S_LINT" ] || echo golangci-lint
    fi ;;
  esac
  case ",$1," in *,templates,*)
    for t in node python3 jq git; do command -v "$t" >/dev/null 2>&1 || echo "$t"; done
    if command -v python3 >/dev/null 2>&1 && ! python3 -c 'import yaml' >/dev/null 2>&1; then echo PyYAML; fi
    bash scripts/clone-check.sh --resolve >/dev/null 2>&1 || echo jscpd ;;
  esac
  if [ "$2" = 1 ]; then command -v rumdl >/dev/null 2>&1 || echo rumdl; fi
}

go_affected() { # go_affected <go test arg>...: go test -v of pfm under the fence config's affected-test flags
  local -a flags=(-count="$PFM_FENCE_TEST_COUNT" -timeout "$PFM_FENCE_AFFECTED_TIMEOUT")
  [ -z "${PFM_FENCE_AFFECTED_P:-}" ] || flags+=(-p "$PFM_FENCE_AFFECTED_P")
  [ -z "${PFM_FENCE_AFFECTED_PARALLEL:-}" ] || flags+=(-parallel "$PFM_FENCE_AFFECTED_PARALLEL")
  go -C pfm test -v "${flags[@]}" "$@"
}
go_journey_vet() { # the journey suite compiled under its tag for Linux and macOS; the fence has no
  # systemd, so it never runs here
  go -C pfm vet -tags journey ./journey/... && GOOS=darwin go -C pfm vet -tags journey ./journey/...
}

fence_half() {
  local units="$1" n="$2" inv i files f has_md=0 has_go=0 missing="" tool inst_out inst_rc=0 knob
  shift 2
  cd "$ROOT"
  # The fence config's defaults and validation, no Docker: go_affected reads it. A refusal runs no test.
  # shellcheck source=../../infra/fence/shared.sh
  if ! . "$ROOT/infra/fence/shared.sh" || ! fence_config_values; then
    echo 'CHECK FAIL config (fence_config_values in infra/fence/shared.sh refused the fence config or could not load — see the log; no test ran)'
    echo 'VERDICT FAIL'; return 1
  fi
  for knob in PFM_FENCE_TEST_COUNT PFM_FENCE_AFFECTED_TIMEOUT; do
    if [ -z "${!knob:-}" ]; then
      echo "CHECK FAIL config ($knob has no default: fence_config_schema in infra/fence/shared.sh lacks it; no test ran)"
      echo 'VERDICT FAIL'; return 1
    fi
  done
  for ((i = 0; i < n; i++)); do
    inv="$1"; shift
    eval "$inv"
  done
  files=("$@")
  if [ "$T_TOTAL" = 0 ]; then echo 'TESTS NONE (no test file covers the named paths)'
  elif [ "$T_FAILED" = 0 ]; then echo "TESTS PASS $T_TOTAL"
  else echo "TESTS FAIL $T_FAILED of $T_TOTAL"; fi
  for f in "${files[@]+"${files[@]}"}"; do
    case "$f" in *.md) has_md=1 ;; esac
    case "$f" in pfm/*.go) has_go=1 ;; esac
  done
  S_SCRATCH="$(mktemp -d "${TMPDIR:-/tmp}/test-sh.XXXXXX")" && [ -n "$S_SCRATCH" ] ||
    { echo "test.sh: the scratch directory could not be created under ${TMPDIR:-/tmp}" >&2; exit 1; }
  S_FAILMARK="$S_SCRATCH/failmark"
  missing_tools "$units" "$has_md" "$has_go" >"$S_SCRATCH/missing" # in this shell: it sets S_LINT
  while IFS= read -r tool; do [ -z "$tool" ] || missing+="${missing:+, }$tool"; done <"$S_SCRATCH/missing"
  case ",$units," in *,pfm,*)
    if command -v go >/dev/null 2>&1; then
      inst_out="$(GOPROXY=off go -C pfm mod download 2>&1)" || inst_rc=$?
      if [ -n "$inst_out" ]; then while IFS= read -r l; do printf '  | %s\n' "$l"; done <<<"$inst_out"; fi
    fi ;;
  esac
  if [ -n "$missing" ]; then
    echo "CHECK FAIL image (the fence image lacks: $missing — infra/fence/pfm-dev.Dockerfile installs every check's tool; no check ran)"
    S_FAIL=1
  elif [ "$inst_rc" != 0 ]; then
    if grep -q 'module lookup disabled by GOPROXY=off' <<<"$inst_out"; then
      echo "CHECK FAIL install (Go modules the fence's module cache lacks — the run's start downloads them; see the log)"
    else echo 'CHECK FAIL install (go mod download failed offline — see the log)'; fi
    S_FAIL=1
  else
    case ",$units," in *,pfm,*) static_pfm "${files[@]+"${files[@]}"}" ;; esac
    static_files "${files[@]+"${files[@]}"}"
    case ",$units," in *,templates,*) static_templates ;; esac
  fi
  rm -rf "$S_SCRATCH"
  if [ "$S_FAIL" = 1 ]; then echo 'STATIC FAIL'; else echo 'STATIC PASS'; fi
  if [ "$T_FAILED" != 0 ] || [ "$S_FAIL" = 1 ]; then echo 'VERDICT FAIL'; return 1; fi
  echo 'VERDICT PASS'
}

if [ "${1:-}" = --fence ]; then
  # shellcheck source=scripts/platform.sh
  . "$ROOT/scripts/platform.sh" || { echo "test.sh: cannot source $ROOT/scripts/platform.sh" >&2; exit 2; }
  platform_in_fence || { echo 'test.sh: --fence runs inside the fence only' >&2; exit 2; }
  shift
  rc=0; fence_half "$@" || rc=$?
  exit "$rc"
fi

# ─── host half ────────────────────────────────────────────────────────────────────────────────────
[ "$#" -gt 0 ] || usage
fence_dead() { # fence_dead <what> <rc>: the verdict of a fence run that printed none, its cause named
  if ! command -v docker >/dev/null 2>&1; then echo 'VERDICT FAIL (fence: docker not found)'
  elif ! docker info >/dev/null 2>&1; then echo 'VERDICT FAIL (fence: the docker daemon is not reachable — start Docker, then rerun)'
  else echo "VERDICT FAIL (fence: $1 exited $2 before a verdict — see the log)"; fi
}
if [ "$1" = --full ]; then
  [ "$#" = 1 ] || usage
  unit_log test || { echo "test.sh: the log directory could not be created" >&2; exit 1; }
  rc=0
  PFM_FENCE_WATCH_PIDS="$$${PFM_FENCE_WATCH_PIDS:+ $PFM_FENCE_WATCH_PIDS}" "$DEV" iso gate 2>&1 | tee "$UNIT_LOG" || rc=$?
  # The gate's closing line, colour codes stripped; the last one wins.
  closing="$(sed $'s/\033\\[[0-9;]*m//g' "$UNIT_LOG" | grep -E '^(all steps passed\.|[0-9]+ step\(s\) failed or could not run\.)$' | tail -n 1 || true)"
  case "$closing" in
    'all steps passed.')
      if [ "$rc" = 0 ]; then verdict='VERDICT PASS'
      else verdict="VERDICT FAIL (fence: dev.sh iso gate exited $rc after its passing close — see the log)"; fi ;;
    '') verdict="$(fence_dead 'dev.sh iso gate' "$rc")" ;;
    *) verdict='VERDICT FAIL' ;;
  esac
  echo "$verdict"
  echo "log: $UNIT_LOG"
  [ "$verdict" != 'VERDICT PASS' ] || exit 0
  [ "$rc" = 0 ] && exit 1
  exit "$rc"
fi
for arg in "$@"; do
  case "$arg" in --*) usage ;; esac
  case "${arg%%::*}" in *[\*\?\[]*) usage ;; esac
  if [[ "$arg" == *::* && -z "${arg#*::}" ]]; then usage; fi
done
unit_paths test any "$@"

INVS=(); FILES=(); UNITS=""
add_unit() { case ",$UNITS," in *",$1,"*) ;; *) UNITS="${UNITS:+$UNITS,}$1" ;; esac; }
add_inv() { # add_inv <word>...: one invocation, its words quoted; a repeat is dropped
  local s
  printf -v s '%q ' "$@"; add_raw "${s% }"
}
add_raw() { # add_raw <invocation string>: sets MAPPED, even for a repeat
  local e
  MAPPED=1
  for e in "${INVS[@]+"${INVS[@]}"}"; do [ "$e" != "$1" ] || return 0; done
  INVS+=("$1")
}
pfm_module="$(sed -n 's/^module[[:space:]][[:space:]]*//p' "$ROOT/pfm/go.mod" 2>/dev/null | head -1)"
go_pkg_inv() { # go_pkg_inv <label> <pfm-relative dir> <unit|jail> [-run selector]: one go test of a package
  local label="$1" dir="$2" tier="$3" pkg pkgpath tags=()
  shift 3
  [ -n "$pfm_module" ] || { echo "test.sh: pfm/go.mod names no module" >&2; exit 2; }
  pkg="./"; [ -z "$dir" ] || pkg="./$dir/"
  pkgpath="$pfm_module"; [ -z "$dir" ] || pkgpath="$pfm_module/$dir"
  case "$dir" in
    e2e | e2e/*) tags=(-tags e2e) ;;
    journey)
      case "$label" in *::*) echo "test.sh: $label: the journey suite takes no selector (it is only vetted)" >&2; usage ;; esac
      add_inv t_sh "$label" go_journey_vet; return ;;
    *) [ "$tier" = unit ] || tags=(-tags jail) ;;
  esac
  add_inv t_go "$label" "$pkgpath" go_affected ${tags[@]+"${tags[@]}"} "$pkg" "$@"
}
go_tier() { # go_tier <repository-relative _test.go>: jail when its //go:build line names jail unnegated, else unit
  if sed -n '/^\/\/go:build /{p;q;}' "$ROOT/$1" | grep -qE '(^|[^!A-Za-z0-9_])jail([^A-Za-z0-9_]|$)'; then echo jail; else echo unit; fi
}
go_funcs() { # go_funcs <repository-relative _test.go>: its Test and Fuzz funcs, TestMain excluded, one per line
  grep -oE '^func ((Test|Fuzz)[A-Za-z0-9_]*)\(' "$ROOT/$1" | sed 's/^func //; s/($//' | grep -vx TestMain || true
}
go_whole_pkg() { # go_whole_pkg <pfm-relative dir>: the unit tier untagged, then its jail files' funcs under the jail tag
  local dir="$1" f fn unit=0 sel='' label="pfm/$1${1:+/}"
  for f in "$ROOT/pfm/$dir${dir:+/}"*_test.go; do
    [ -f "$f" ] || continue
    f="${f#"$ROOT"/}"
    if [ "$(go_tier "$f")" = unit ]; then unit=1; continue; fi
    case "$f" in *_darwin_test.go) continue ;; esac
    sed -n '/^\/\/go:build /{p;q;}' "$ROOT/$f" | grep -q darwin && continue
    while IFS= read -r fn; do [ -z "$fn" ] || sel+="$fn|"; done < <(go_funcs "$f")
  done
  case "$dir" in e2e | e2e/* | journey) go_pkg_inv "$label" "$dir" unit; return ;; esac
  if [ "$unit" = 1 ] || [ -z "$sel" ]; then go_pkg_inv "$label" "$dir" unit; fi
  [ -z "$sel" ] || go_pkg_inv "$label (jail)" "$dir" jail -run "^(${sel%|})\$"
}
sut_rows() { # sut_rows <test file>: the scripts a SUT-taking test runs against, one per line
  case "$1" in
    scripts/test-format-md.sh) printf '%s\n' templates/project/scripts/format-md.sh .claude/scripts/format-md.sh ;;
    scripts/test-dev-report.sh) printf '%s\n' .claude/scripts/dev.sh ;;
  esac
}
shell_test() { # shell_test <test file> [the one SUT]: a shell test, through its SUT rows
  local s rows
  rows="$(sut_rows "$1")"
  if [ -z "$rows" ]; then add_inv t_sh "$1" bash "$1"; return; fi
  while IFS= read -r s; do
    [ -z "${2:-}" ] || [ "$s" = "$2" ] || continue
    # The script under test as an absolute path in the fence: "$PWD" expands there, after the cd.
    add_raw "$(printf '%q ' t_sh "$1 $s" bash "$1")\"\$PWD\"/$(printf '%q' "$s")"
  done <<<"$rows"
}
py_inv() { # py_inv <test file> <has selector 0|1> <selector>: unittest when the file imports it, the
  # file's directory its import root; else the script-style test runs whole
  local f="$1" has="$2" sel="$3" dir=.
  # `import unittest`, `import os, unittest`, `from unittest import …`, `import unittest.mock`
  if ! grep -qE '^[[:space:]]*(from[[:space:]]+|import[[:space:]]+([A-Za-z_][A-Za-z0-9_.]*([[:space:]]+as[[:space:]]+[A-Za-z_][A-Za-z0-9_]*)?[[:space:]]*,[[:space:]]*)*)unittest([[:space:].,]|$)' "$ROOT/$f"; then
    no_sel "$f" "$has" "script-style Python test (no unittest import; it runs whole)"
    add_inv t_proof "$f" script python3 "$f"; return
  fi
  case "$f" in */*) dir="${f%/*}" ;; esac
  if [ "$has" = 1 ]; then add_inv t_proof "$f::$sel" unittest env "PYTHONPATH=$dir" python3 -m unittest "$f" -k "$sel"
  else add_inv t_proof "$f" unittest env "PYTHONPATH=$dir" python3 -m unittest "$f"; fi
}
rel_path() { # rel_path <repository-relative dir> <repository-relative path>: the path as seen from the dir
  local from="$1" to="$2" up=
  while [ -n "$from" ] && [[ "$to" != "$from"/* ]]; do
    up+=../
    case "$from" in */*) from="${from%/*}" ;; *) from= ;; esac
  done
  printf '%s%s' "$up" "${to#"$from"/}"
}
no_sel() { [ "$2" = 0 ] || { echo "test.sh: $1: a $3 takes no selector" >&2; usage; }; }
derive() { # derive <repository-relative path> <has selector 0|1> <selector>
  local f="$1" has="$2" sel="$3" dir base names fn sib tier ld lds
  case "$f" in
    pfm/*_test.go)
      dir="${f%/*}"; dir="${dir#pfm}"; dir="${dir#/}"
      tier="$(go_tier "$f")"
      if [ "$has" = 1 ]; then go_pkg_inv "$f::$sel" "$dir" "$tier" -run "$sel"; return; fi
      names=()
      while IFS= read -r fn; do [ -z "$fn" ] || names+=("$fn"); done < <(go_funcs "$f")
      if [ "${#names[@]}" = 0 ]; then go_whole_pkg "$dir"; return; fi
      sel='^('; for fn in "${names[@]}"; do sel+="$fn|"; done; sel="${sel%|})\$"
      go_pkg_inv "$f" "$dir" "$tier" -run "$sel" ;;
    pfm/*.go)
      no_sel "$f" "$has" "non-test Go file (its whole package runs)"
      dir="${f%/*}"; dir="${dir#pfm}"; dir="${dir#/}"
      go_whole_pkg "$dir" ;;
    pfm/scripts/*_test.sh) no_sel "$f" "$has" "shell test"; add_inv t_sh "$f" bash "$f" ;;
    pfm/scripts/*.sh)
      no_sel "$f" "$has" "script (its test runs)"; sib="${f%.sh}_test.sh"
      [ ! -f "$ROOT/$sib" ] || add_inv t_sh "$sib" bash "$sib" ;;
    *.test.mjs)
      if [ "$has" = 1 ]; then add_inv t_proof "$f::$sel" tap node --test --test-reporter=tap "--test-name-pattern=$sel" "$f"
      else add_inv t_proof "$f" tap node --test --test-reporter=tap "$f"; fi ;;
    *_test.py) py_inv "$f" "$has" "$sel" ;;
    scripts/test-*.py) no_sel "$f" "$has" "scripts/test-*.py"; add_inv t_proof "$f" unittest python3 "$f" ;;
    *_test.sh | scripts/test-*.sh) no_sel "$f" "$has" "shell test"; shell_test "$f" ;;
    *)
      [ "$has" = 0 ] || { echo "test.sh: $f::$sel: only a test file takes a selector" >&2; usage; }
      base="${f##*/}"
      case "$f" in
        .claude/scripts/test.sh) shell_test scripts/test-test.sh ;;
        .claude/scripts/dev.sh)
          shell_test scripts/test-dev-report.sh .claude/scripts/dev.sh
          [ ! -f "$ROOT/infra/fence/tests/iso-housekeeping_test.sh" ] || shell_test infra/fence/tests/iso-housekeeping_test.sh ;;
        scripts/shtest.sh | scripts/shtest-wait.sh | scripts/stub-root.sh | scripts/worktree-verbs.sh)
          # The wait door also comes through each tracked non-test shell file sourcing it: a test naming
          # that loader, by its path or relative to the test's own directory, runs too.
          lds=()
          if [ "$f" = scripts/shtest-wait.sh ]; then
            while IFS= read -r ld; do
              case "$ld" in *_test.sh | scripts/test-*.sh | "$f") ;; *) lds+=("$ld") ;; esac
            done < <(git -C "$ROOT" grep -lE -- '^[[:space:]]*(source|\.)[[:space:]].*shtest-wait\.sh' -- '*.sh')
          fi
          while IFS= read -r sib; do
            { [ -n "$sib" ] && [ "$sib" != "$f" ] && [ -f "$ROOT/$sib" ]; } || continue
            if grep -qF -- "$f" "$ROOT/$sib"; then shell_test "$sib"; continue; fi
            dir="${sib%/*}"; [ "$dir" != "$sib" ] || dir=
            for ld in "${lds[@]+"${lds[@]}"}"; do
              if grep -qF -e "$ld" -e "$(rel_path "$dir" "$ld")" "$ROOT/$sib"; then shell_test "$sib"; break; fi
            done
          done < <(git -C "$ROOT" ls-files -- '*_test.sh' 'scripts/test-*.sh') ;;
        infra/fence/local-env.sh)
          for sib in infra/fence/tests/fence-env_test.sh infra/fence/tests/iso-housekeeping_test.sh; do
            [ ! -f "$ROOT/$sib" ] || shell_test "$sib"
          done ;;
        infra/fence/mkdir-lock.sh)
          for sib in infra/fence/tests/mkdir-lock_test.sh infra/fence/tests/shared_test.sh \
            infra/fence/tests/gate-history_test.sh; do
            [ ! -f "$ROOT/$sib" ] || shell_test "$sib"
          done ;;
        .claude/scripts/format-md.sh | templates/project/scripts/format-md.sh) shell_test scripts/test-format-md.sh "$f" ;;
        .claude/scripts/worktree.conf) shell_test scripts/test-worktree-local.sh ;;
        templates/project/scripts/worktree.conf) shell_test scripts/test-worktree.sh ;;
        templates/global/scripts/worktree.sh) shell_test scripts/test-worktree.sh; shell_test scripts/test-worktree-local.sh ;;
        templates/project/scripts/alloc-ports.sh) shell_test scripts/test-alloc-ports.sh ;;
        .claude/scripts/*.sh | scripts/*.sh | scripts/*.py)
          for sib in "scripts/test-${base%.*}.sh" "scripts/test-${base%.*}.py"; do
            [ -f "$ROOT/$sib" ] || continue
            case "$sib" in *.py) add_inv t_proof "$sib" unittest python3 "$sib" ;; *) shell_test "$sib" ;; esac
          done ;;
        infra/fence/*.sh)
          sib="infra/fence/tests/${base%.sh}_test.sh"; [ ! -f "$ROOT/$sib" ] || shell_test "$sib" ;;
        *.mjs) sib="${f%.mjs}.test.mjs"; [ ! -f "$ROOT/$sib" ] || add_inv t_proof "$sib" tap node --test --test-reporter=tap "$sib" ;;
        *.py) sib="${f%.py}_test.py"; [ ! -f "$ROOT/$sib" ] || py_inv "$sib" 0 '' ;;
      esac ;;
  esac
}
for p in "${UNIT_PATHS[@]+"${UNIT_PATHS[@]}"}"; do
  f="${p%%::*}"; sel=; has=0
  if [[ "$p" == *::* ]]; then has=1; sel="${p#*::}"; fi
  FILES+=("$f")
  case "$f" in pfm/*) add_unit pfm ;; *) add_unit templates ;; esac
  MAPPED=0
  derive "$f" "$has" "$sel"
  [ "$MAPPED" = 1 ] || add_inv t_none "$f"
done
for d in "${UNIT_DROPPED[@]+"${UNIT_DROPPED[@]}"}"; do
  case "$d" in pfm/*) add_unit pfm ;; *) add_unit templates ;; esac
done

cmd="$(printf '%q ' ./.claude/scripts/test.sh --fence "$UNITS" "${#INVS[@]}" ${INVS[@]+"${INVS[@]}"} ${FILES[@]+"${FILES[@]}"})"
unit_log test || { echo "test.sh: the log directory could not be created" >&2; exit 1; }
rc=0
PFM_FENCE_NET=private PFM_FENCE_WATCH_PIDS="$$${PFM_FENCE_WATCH_PIDS:+ $PFM_FENCE_WATCH_PIDS}" \
  "$DEV" iso run "$cmd" >"$UNIT_LOG" 2>&1 || rc=$?
# Only column-0 lines are this run's summary: every runner's own output sits indented (t_out).
grep -E '^(TEST|CHECK|TESTS|STATIC|PROFILE) ' "$UNIT_LOG" || true
verdict="$(grep -E '^VERDICT (PASS|FAIL)$' "$UNIT_LOG" | tail -n 1 || true)"
if [ -z "$verdict" ]; then
  verdict="$(fence_dead 'dev.sh iso run' "$rc")"
elif [ "$verdict" = 'VERDICT PASS' ] && [ "$rc" != 0 ]; then
  verdict="VERDICT FAIL (fence: dev.sh iso run exited $rc after its PASS verdict — see the log)"
fi
# On red, the log's last 40 lines past the summary lines already printed above.
if [ "$verdict" != 'VERDICT PASS' ]; then grep -vE '^(TEST|CHECK|TESTS|STATIC|PROFILE|VERDICT) ' "$UNIT_LOG" | tail -n 40 || true; fi
echo "$verdict"
echo "log: $UNIT_LOG"
case "$verdict" in
  'VERDICT PASS') exit 0 ;;
  *) exit 1 ;;
esac
