#!/usr/bin/env bash
# catalogue.sh <function> [args...]: one check of the gate's catalogue (infra/fence/checks.sh) alone, over the
# checkout it lies in; exit 1 when it failed a step, or a file it needs could not be sourced.
set -euo pipefail
REPO_ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)"
export REPO_ROOT
TMP_BASE="$(mktemp -d)"
trap 'rm -rf "$TMP_BASE"' EXIT
FAILED=0
# What dev.sh defines for the catalogue's functions.
head_() { printf '\n-- %s\n' "$*"; }
ok() { printf '  PASS  %s\n' "$*"; }
info() { printf '        %s\n' "$*"; }
fail_step() { printf '  FAIL  %s\n' "$*"; FAILED=1; }
run() { local label="$1"; shift; [[ "${1:-}" != -- ]] || shift; if "$@"; then ok "$label"; else fail_step "$label (exit $?)"; fi; }
cd "$REPO_ROOT"
# shellcheck source=pfm/scripts/repo-git.sh
source "$REPO_ROOT/pfm/scripts/repo-git.sh"
# shellcheck source=infra/fence/checks.sh
source "$REPO_ROOT/infra/fence/checks.sh"
"$@"
exit "$FAILED"
