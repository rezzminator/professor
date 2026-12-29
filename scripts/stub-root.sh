#!/usr/bin/env bash
# The stub fake root scripts/test-test.sh builds: sourced after scripts/shtest.sh with NAME set. Builds
# $R (a fake repository named $NAME, so its logs land under /tmp/$NAME, removed at exit by
# shtest_clean_also), $BIN (tool stubs that record argv to $REC and exit as $RULES says), and a stub
# .claude/scripts/dev.sh that records its argv and PFM_FENCE_NET to $REC.env (go its GOFLAGS, GOPROXY and PFM_TEST_ARTIFACT_DIR,
# python3 its PYTHONPATH, there too; a python3 call on scripts/check/ runs the real one, unrecorded) and whose `iso run` executes its command string with
# PFM_DEV_FENCE=1. A `go test -v` call no rule matched prints one
# `--- PASS` line, as a real run of a test does; a matching rule prints only its own output. The
# cleanup is shtest_clean_also, which keeps shtest.sh's PID guard: a command forked from the suite and
# TERMed before its exec never deletes the suite's scratch.
# BROKEN STATE: an unset NAME, T or SHTEST_PID stops the sourcing suite under set -u before any assertion.
R="$T/$NAME"
BIN="$T/bin"
REAL_PYTHON3="$(command -v python3)"
export REAL_PYTHON3
REC="$T/rec"
RULES="$T/rules"
STUBLIB="$T/stublib.sh"
shtest_clean_also "/tmp/$NAME"
mkdir -p "$BIN" "$R/.claude/scripts"
: >"$REC"; : >"$REC.env"; : >"$RULES"

# --- stubs: every tool the SUT calls records its argv to $REC and exits as $RULES tells it ---------
cat >"$STUBLIB" <<'EOF'
stub_record() { # one write a line: the tools run side by side
  local row="$1" word; shift
  for word in "$@"; do printf -v word ' %q' "$word"; row+="$word"; done
  printf '%s\n' "$row" >>"$REC"
}
stub_rule() { # sets RULE_RC and RULE_MATCHED; prints the matching rule's output
  local name="$1" joined t sub rc out; shift; joined="$*"
  RULE_RC=0; RULE_MATCHED=0
  [ -f "$RULES" ] || return 0
  while IFS=$'\001' read -r t sub rc out; do
    [ "$t" = "$name" ] || continue
    case "$joined" in *"$sub"*)
      RULE_RC="$rc"; RULE_MATCHED=1; [ -z "$out" ] || printf '%b\n' "$out"; return 0 ;;
    esac
  done <"$RULES"
}
EOF
{ printf '#!%s\n' "$BASH"; cat <<'EOF'; } >"$BIN/.stub"
source "$STUBLIB"
n="${0##*/}"
# The command under test is itself Python (scripts/check/): its own files run for real, unrecorded.
if [ "$n" = python3 ]; then case "$*" in *scripts/check/*.py*) exec "$REAL_PYTHON3" "$@" ;; esac; fi
stub_record "$n" "$@"
[ "$n" != go ] || printf 'GOFLAGS=%s GOPROXY=%s ARTIFACT=%s %s\n' "${GOFLAGS-}" "${GOPROXY-}" "${PFM_TEST_ARTIFACT_DIR-}" "$*" >>"$REC.env"
[ "$n" != python3 ] || printf 'python3 PYTHONPATH=%s %s\n' "${PYTHONPATH-}" "$*" >>"$REC.env"
stub_rule "$n" "$@"
# A formatter with nothing to fix gives back what it reads.
case "$n $*" in 'rumdl fmt '* | 'golangci-lint fmt --stdin') [ "$RULE_MATCHED" = 1 ] || cat ;; esac
if [ "$n" = go ] && [ "$RULE_MATCHED" = 0 ]; then
  case " $* " in *' test -v '*) echo '--- PASS: TestStub (0.00s)' ;; esac
fi
exit "$RULE_RC"
EOF
{ printf '#!%s\n' "$BASH"; cat <<'EOF'; } >"$R/.claude/scripts/dev.sh"
source "$STUBLIB"
stub_record dev.sh "$@"
printf 'dev.sh PFM_FENCE_NET=%s WATCH=%s\n' "${PFM_FENCE_NET-}" "${PFM_FENCE_WATCH_PIDS-}" >>"$REC.env"
stub_rule dev.sh "$@"
if [ "$RULE_MATCHED" = 1 ]; then exit "$RULE_RC"; fi
if [ "${1:-} ${2:-}" = "iso run" ]; then
  cd "$(dirname "$0")/../.." && PFM_DEV_FENCE=1 exec bash -c "${*:3}"
fi
echo "stub dev.sh: $*"
EOF
chmod +x "$BIN/.stub" "$R/.claude/scripts/dev.sh"
