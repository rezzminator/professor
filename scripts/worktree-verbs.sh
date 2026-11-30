#!/usr/bin/env bash
# Sourced by the worktree.sh suites after scripts/shtest.sh: the two verb sets that must agree —
# the ones a worktree.sh header declares (its `#   .claude/scripts/worktree.sh <verb> …` lines) and
# the ones its top-level `case "${1:-…}"` dispatches. The header is the interface the main chat reads;
# drift misleads it.
#   worktree_verbs_agree <worktree.sh>  → 0 when both sets are equal and non-empty
# BROKEN STATE: an unreadable file or an empty set returns 2 and WORKTREE_VERBS_REPORT names it, never
# a match; a disagreement returns 1 with both sets in WORKTREE_VERBS_REPORT.
worktree_header_verbs() {
  awk '!/^#/ { exit } match($0, /^#   (\.\/)?\.claude\/scripts\/worktree\.sh [a-z]+/) {
    n = split(substr($0, RSTART, RLENGTH), word, " "); print word[n] }' "$1" | sort -u | tr '\n' ' '
}
worktree_case_verbs() {
  awk '/^case "\$\{1:-/ { on = 1; next } on && /^esac/ { exit } on && /^  [a-z][a-z|]*\)/ {
    sub(/^  /, ""); sub(/\).*/, ""); n = split($0, verb, "|"); for (i = 1; i <= n; i++) print verb[i] }' "$1" |
    sort -u | tr '\n' ' '
}
worktree_verbs_agree() {
  local script="$1" header cases
  [[ -r "$script" ]] || { WORKTREE_VERBS_REPORT="unreadable: $script"; return 2; }
  header="$(worktree_header_verbs "$script")" cases="$(worktree_case_verbs "$script")"
  WORKTREE_VERBS_REPORT="header($script)={$header} case={$cases}"
  [[ -n "$header" && -n "$cases" ]] || { WORKTREE_VERBS_REPORT="empty set: $WORKTREE_VERBS_REPORT"; return 2; }
  [[ "$header" == "$cases" ]] || return 1
}
