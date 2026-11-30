#!/usr/bin/env bash
# Applies go-runtime-patch.diff, golang/go PR 83102's runtime guard (https://github.com/golang/go/pull/83102),
# to the Go toolchain at <GOROOT>, until a Go release carries it: the fence image, the journey machine
# image and every setup-go step of .github/workflows/*.yml call it.
#   bash infra/fence/go-runtime-patch.sh <GOROOT>
# BROKEN STATE, each a named line and exit 1: the hunk does not apply (the file and Go version named,
# git's reason after); the GOROOT already carries the guard (the Go upgrade that ships it must delete
# this patch and every call of this script in the same change). A missing GOROOT, traceback.go or
# patch exits 2.
set -euo pipefail

PATCH="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)/go-runtime-patch.diff"
fail() { printf 'go-runtime-patch: %s\n' "$1" >&2; exit "${2:-1}"; }

[ $# -eq 1 ] && [ -n "$1" ] || fail 'usage: go-runtime-patch.sh <GOROOT>' 2
[ -d "$1" ] || fail "no GOROOT directory at $1" 2
GOROOT_DIR="$(cd -- "$1" && pwd -P)"
FILE="$GOROOT_DIR/src/runtime/traceback.go"
[ -f "$PATCH" ] || fail "no patch at $PATCH" 2
[ -f "$FILE" ] || fail "no $FILE to patch" 2
VERSION="unknown (no $GOROOT_DIR/VERSION)"
if [ -f "$GOROOT_DIR/VERSION" ]; then IFS= read -r VERSION <"$GOROOT_DIR/VERSION" || true; VERSION="${VERSION#go}"; fi

# git apply as a plain patch tool: the ceiling keeps it from treating a repository above GOROOT as its own.
go_runtime_patch_apply() { (cd "$GOROOT_DIR" && GIT_CEILING_DIRECTORIES="${GOROOT_DIR%/*}" git apply -p1 "$@" "$PATCH" 2>&1); }

if grep -qF 'if hi <= lo {' "$FILE" || go_runtime_patch_apply --reverse --check >/dev/null; then
  fail "Go $VERSION carries golang/go PR 83102 upstream ($FILE already holds its guard): delete infra/fence/go-runtime-patch.diff, infra/fence/go-runtime-patch.sh and every call of the script (infra/fence/pfm-dev.Dockerfile, infra/fence/journey/machine.Dockerfile and run.sh, .github/workflows/*.yml)"
fi
if ! reason="$(go_runtime_patch_apply --check)"; then
  fail "the golang/go PR 83102 hunk does not apply to $FILE (Go $VERSION); git apply says:"$'\n'"$reason"
fi
reason="$(go_runtime_patch_apply)" || fail "applying golang/go PR 83102 to $FILE (Go $VERSION) failed after its dry run passed; git apply says:"$'\n'"$reason"
printf 'go-runtime-patch: patched %s (Go %s) with golang/go PR 83102\n' "$FILE" "$VERSION"
