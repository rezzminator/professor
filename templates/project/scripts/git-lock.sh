#!/usr/bin/env bash
# git-lock.sh — advisory lock guarding the trunk against two gitter operations
# racing a merge/push. macOS-safe (mkdir is atomic; no flock binary on darwin).
# The lock is held by the directory existing between `acquire` and `release`,
# across the independent Bash invocations a single gitter agent runs. A holder
# older than STALE_AFTER is presumed crashed and reclaimed. The lock lives in the
# main checkout's .worktrees/, found from git's common dir, so every worktree and
# every cwd takes the same lock; a checkout whose common dir git cannot read exits 1
# naming it, no lock taken or released.
set -euo pipefail

SCRIPT_CHECKOUT_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
if ! GIT_COMMON_DIR="$(git -C "$SCRIPT_CHECKOUT_ROOT" rev-parse --path-format=absolute --git-common-dir)"; then
  echo "git-lock: cannot read the git common dir of $SCRIPT_CHECKOUT_ROOT; no lock taken or released" >&2
  exit 1
fi
LOCKDIR="$(dirname "$GIT_COMMON_DIR")/.worktrees/.git-merge.lock"
INFOFILE="$LOCKDIR/holder"
STALE_AFTER=1800 # 30 min — longer than any real merge; backstop for a crashed holder

cmd="${1:-}"
holder="${2:-unknown}"

acquire() {
  mkdir -p "$(dirname "$LOCKDIR")"
  local waited=0
  while ! mkdir "$LOCKDIR" 2>/dev/null; do
    local age
    age=$(( $(date +%s) - $(stat -c %Y "$LOCKDIR" 2>/dev/null || stat -f %m "$LOCKDIR" 2>/dev/null || date +%s) ))
    if [ "$age" -gt "$STALE_AFTER" ]; then
      echo "git-lock: clearing stale lock (age ${age}s, was '$(cat "$INFOFILE" 2>/dev/null || echo unknown)')" >&2
      rm -rf "$LOCKDIR"
      continue
    fi
    waited=$((waited + 1))
    if [ "$waited" -ge 60 ]; then
      echo "git-lock: busy — held by '$(cat "$INFOFILE" 2>/dev/null || echo unknown)' (age ${age}s). Retry shortly." >&2
      exit 1
    fi
    sleep 1
  done
  echo "$holder @ $(date -Iseconds)" >"$INFOFILE"
  echo "git-lock: acquired by $holder"
}

release() {
  rm -rf "$LOCKDIR"
  echo "git-lock: released"
}

case "$cmd" in
acquire) acquire ;;
release) release ;;
*)
  echo "usage: git-lock.sh {acquire|release} [holder-label]" >&2
  exit 2
  ;;
esac
