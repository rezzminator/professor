#!/usr/bin/env bash
# Tests of scripts/unit-proof.sh, the launcher of the unit proof's tool, on a go of this suite's own: the tool
# is built from the script's own module, gets the module and the script's arguments, and its exit status is the
# script's; a tool that does not build is UNIT-PROOF ERROR, exit 2; the build's directory is gone afterwards.
# The proof itself is tested in pfm/internal/testjail/unitproof.
#   bash pfm/scripts/unit-proof_test.sh
set -uo pipefail

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
SUT="${SUT:-$ROOT/scripts/unit-proof.sh}"
SHTEST_TAG=pfm-unit-proof-test
# shellcheck source=/dev/null
source "$ROOT/../scripts/shtest.sh"
eq() { if [ "$2" = "$3" ]; then ok "$1"; else bad "$1" "expected: $2" "actual:   $3"; fi; }

# The go: it notes its arguments and where it was told to put the tool, then writes one that prints its own
# arguments and exits 3, or fails as $GO_FAILS says.
mkdir -p "$T/bin" "$T/tmp"
cat > "$T/bin/go" <<'EOF'
#!/bin/bash
printf '%s\n' "$1 $2 $3 $4 $5 -- ${*:7}" > "$GO_LOG"
if [ -n "${GO_FAILS:-}" ]; then echo "$GO_FAILS" >&2; exit 1; fi
printf '#!/bin/bash\nprintf "<%%s>" "$@"; echo\necho complaint >&2\nexit 3\n' > "$6"
chmod 0755 "$6"
EOF
chmod 0755 "$T/bin/go"
# launch <argument…>: the script on that go, its output in $T/out and $T/err; its exit status.
launch() { PATH="$T/bin:$PATH" TMPDIR="$T/tmp" GO_LOG="$T/go.log" bash "$SUT" "$@" > "$T/out" 2> "$T/err"; }

launch --out '/x y' ./internal/index; rc=$?
eq 'the tool is built from this module, without asking git' \
  "-C $ROOT build -buildvcs=false -o -- ./internal/testjail/unitproof" "$(cat "$T/go.log")"
eq 'the tool gets the module and every argument as it is, and its answer and exit status are the script'"'"'s' \
  "3|<run><$ROOT><--out></x y><./internal/index>|complaint" "$rc|$(cat "$T/out")|$(cat "$T/err")"
eq 'the build leaves nothing behind' '' "$(ls -A "$T/tmp")"
GO_FAILS='x.go:1: broken' launch; rc=$?
eq 'a tool that does not build is an error, exit 2, go'"'"'s own words on stderr' \
  "2|UNIT-PROOF ERROR the tool $ROOT/internal/testjail/unitproof does not build|x.go:1: broken" \
  "$rc|$(tail -n 1 "$T/out")|$(cat "$T/err")"
eq 'a failed build leaves nothing behind either' '' "$(ls -A "$T/tmp")"

shtest_end
