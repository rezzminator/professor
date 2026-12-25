#!/usr/bin/env bash
# plugin.sh <plugins/x> <target>: one plugin's own Makefile check over a scratch copy of its checkout,
# where npm ci and a build may write; the fence's mount is read-only. The copy is a fresh git repository,
# as the Makefiles list files through git. The image has no claude CLI: a target reaching it goes on past
# `claude plugin validate`, and the last line names that gap.
# BROKEN STATE: exits with make's own code; a copy that cannot be made ends it under set -e.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.."
work="$(mktemp -d)"
tar -C "$1" --exclude=.git --exclude=node_modules -cf - . | tar -C "$work" --no-same-owner -xf -
unset PFM_DEV_REPO_GIT_DIR PFM_DEV_REPO_WORK_TREE GIT_DIR GIT_WORK_TREE
cd "$work"
git init -q
git add -A
git -c user.name=check -c user.email=check@localhost commit -qm copy
if ! command -v claude >/dev/null 2>&1; then
  mkdir .git/bin
  printf '#!/bin/sh\necho "$*" >>%q\n' "$work/.git/not-run" >.git/bin/claude
  chmod +x .git/bin/claude
  PATH="$work/.git/bin:$PATH"
fi
rc=0
CI=true make --no-print-directory "$2" || rc=$?
[ ! -s .git/not-run ] || echo "NOT RUN: claude $(sort -u .git/not-run | paste -sd ';' -) (the fence image has no claude)"
exit "$rc"
