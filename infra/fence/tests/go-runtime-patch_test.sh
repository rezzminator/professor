#!/usr/bin/env bash
# infra/fence/go-runtime-patch.sh: one case per outcome over a GOROOT fixture under $T — a Go 1.27.1-shaped
# traceback.go gains PR 83102's guard; one already holding it fails with the delete message; one whose
# context differs fails naming the file and version, left as it was; a missing GOROOT is a usage error.
#   bash infra/fence/tests/go-runtime-patch_test.sh
set -uo pipefail

FENCE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
SUT="${GO_RUNTIME_PATCH_SUT:-$FENCE/go-runtime-patch.sh}"
SHTEST_TAG=fence-go-runtime-patch-test
# shellcheck source=/dev/null
. "$FENCE/../../scripts/shtest.sh"
[ -f "$SUT" ] || { echo "go-runtime-patch_test: no go-runtime-patch.sh at $SUT" >&2; exit 2; }
cp "$FENCE/go-runtime-patch.diff" "$T/" 2>/dev/null || true
[ "$SUT" = "$FENCE/go-runtime-patch.sh" ] || cp "$SUT" "$T/go-runtime-patch.sh"
[ "$SUT" = "$FENCE/go-runtime-patch.sh" ] || SUT="$T/go-runtime-patch.sh"

# The tail of Go 1.27.1's tracebackHexdump, around the line the hunk anchors on.
before() {
  cat <<'EOF'
	// And don't go outside the stack bounds.
	if lo < stk.lo {
		lo = stk.lo
	}
	if hi > stk.hi {
		hi = stk.hi
	}

	// Print the hex dump.
	print("stack: frame={sp:", hex(frame.sp), ", fp:", hex(frame.fp), "} stack=[", hex(stk.lo), ",", hex(stk.hi), ")\n")
EOF
}
after() {
  cat <<'EOF'
	hexdumpWords(lo, hi-lo, func(p uintptr, m hexdumpMarker) {
		if p == frame.fp {
			m.start()
			println("FP")
		}
	})
}
EOF
}
guard() {
  cat <<'EOF'
	if hi <= lo {
		// The frame is not on stk, so there is nothing to dump.
		// This happens, for example, when a signal arrives while
		// the goroutine is running on the system stack without
		// having switched g, as in racecall, msancall, and asancall.
		return
	}
EOF
}
goroot() { # goroot <name> <traceback.go content>: a GOROOT fixture at $T/<name> holding Go 1.27.1
  mkdir -p "$T/$1/src/runtime"
  printf 'go1.27.1\ntime 2026-08-28T16:20:06Z\n' >"$T/$1/VERSION"
  printf '%s\n' "$2" >"$T/$1/src/runtime/traceback.go"
}
run_sut() { OUT="$(bash "$SUT" "$@" 2>"$T/err")"; RC=$?; ERR="$(cat "$T/err")"; }

unpatched="$(before; after)"
patched="$(before; guard; after)"

goroot fresh "$unpatched"
run_sut "$T/fresh"
want_out="go-runtime-patch: patched $T/fresh/src/runtime/traceback.go (Go 1.27.1) with golang/go PR 83102"
if [ "$RC" = 0 ] && [ "$OUT" = "$want_out" ] && [ "$(cat "$T/fresh/src/runtime/traceback.go")" = "$patched" ]; then
  ok 'a Go 1.27.1 traceback.go gains the guard right after the stack print line'
else bad 'fresh GOROOT' "rc=$RC (want 0)" "out=$OUT" "want=$want_out" "err=$ERR" \
  "$(diff <(printf '%s\n' "$patched") "$T/fresh/src/runtime/traceback.go")"; fi

goroot upstream "$patched"
run_sut "$T/upstream"
want_err="go-runtime-patch: Go 1.27.1 carries golang/go PR 83102 upstream ($T/upstream/src/runtime/traceback.go already holds its guard): delete infra/fence/go-runtime-patch.diff, infra/fence/go-runtime-patch.sh and every call of the script (infra/fence/pfm-dev.Dockerfile, infra/fence/journey/machine.Dockerfile and run.sh, .github/workflows/*.yml)"
if [ "$RC" = 1 ] && [ "$ERR" = "$want_err" ] && [ -z "$OUT" ] && [ "$(cat "$T/upstream/src/runtime/traceback.go")" = "$patched" ]; then
  ok 'a GOROOT already holding the guard fails, telling the upgrade to delete the patch and its calls'
else bad 'upstream GOROOT' "rc=$RC (want 1)" "err=$ERR" "want=$want_err" "out=$OUT"; fi

moved="${unpatched/print(\"stack: frame=\{sp:\"/print(\"stack: frame=\{SP:\"}"
goroot moved "$moved"
run_sut "$T/moved"
want_first="go-runtime-patch: the golang/go PR 83102 hunk does not apply to $T/moved/src/runtime/traceback.go (Go 1.27.1); git apply says:"
if [ "$RC" = 1 ] && [ "${ERR%%$'\n'*}" = "$want_first" ] && [ "$ERR" != "$want_first" ] && [ -z "$OUT" ] &&
  [ "$moved" != "$unpatched" ] && [ "$(cat "$T/moved/src/runtime/traceback.go")" = "$moved" ]; then
  ok 'a traceback.go whose context differs fails naming the file and Go version, git'"'"'s reason after, and stays as it was'
else bad 'mismatched context' "rc=$RC (want 1)" "err=$ERR" "want first line=$want_first" "out=$OUT"; fi

run_sut "$T/absent"
want_err="go-runtime-patch: no GOROOT directory at $T/absent"
if [ "$RC" = 2 ] && [ "$ERR" = "$want_err" ]; then ok 'a missing GOROOT is a usage error naming the path'
else bad 'missing GOROOT' "rc=$RC (want 2)" "err=$ERR" "want=$want_err"; fi

shtest_end
