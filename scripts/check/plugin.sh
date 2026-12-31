#!/usr/bin/env bash
# plugin.sh <plugins/x> <target>: one plugin's own Makefile check over a scratch copy of its checkout,
# where npm ci and a build may write; the fence's mount is read-only. The copy is a fresh git repository,
# as the Makefiles list files through git.
# In the fence (its root, in a container) the check runs as on a developer's machine: as the image's ordinary
# user `plugin`, with a HOME and temp folders of its own, GOTMPDIR a folder of the run's disk mounted under
# /tmp at a path that names no project, Go caches of its own reading what the fence already downloaded, the newer Node and claude CLI of
# /opt/plugin-tools (PFM_PLUGIN_TOOLS names another folder), and, where the plugin's ci.yml installs
# engine-sync, one built from the source the fence mounts (infra/fence/engine-sync.sh), not ci.yml's pin.
# There the copy is /tmp/plugin-<x>, the same path in every run (each has a /tmp of its own): Go keys what it
# compiled by its folder, so only a fixed one is compiled once. Taken by a check beside it, a random one.
# -count=1 keeps Go from answering with an earlier run's test result.
# Anywhere else it runs as its caller. Without a claude CLI, a target reaching it goes on past
# `claude plugin validate`, and the last line names that gap.
# BROKEN STATE: exits with make's own code; a copy, user, mount or engine-sync that cannot be made ends it
# under set -e or with a BROKEN line, never as a pass.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.."
root="$PWD"

check_copy() { # check_copy <target> [<repository root>]: in the copy, as whoever runs this shell
  local rc=0
  git init -q
  git add -A
  git -c user.name=check -c user.email=check@localhost commit -qm copy
  if [ "$(id -un)" = plugin ] && grep -qs ENGINE_SYNC_REF .github/workflows/ci.yml; then
    # shellcheck source=infra/fence/engine-sync.sh
    . "$2/infra/fence/engine-sync.sh"
    engine_sync_build "$HOME/.local/bin/engine-sync"
  fi
  if ! command -v claude >/dev/null 2>&1; then
    mkdir .git/bin
    printf '#!/bin/sh\necho "$*" >>%q\n' "$PWD/.git/not-run" >.git/bin/claude
    chmod +x .git/bin/claude
    PATH="$PWD/.git/bin:$PATH"
  fi
  CI=true make --no-print-directory "$1" || rc=$?
  [ ! -s .git/not-run ] || echo "NOT RUN: claude $(sort -u .git/not-run | paste -sd ';' -) (the fence image has no claude)"
  return "$rc"
}

fenced=''
if [ "${PFM_DEV_FENCE-}" = 1 ] && [ "$(id -u)" = 0 ] && [ -e /.dockerenv ]; then fenced=1; fi
scratch="$(mktemp -d)" disk='' gotmp='' copy=''
cleanup() {
  if [ -n "$gotmp" ]; then
    # A process the check left behind holds the mount busy: it is detached all the same, and said.
    umount "$gotmp" 2>/dev/null || { echo "plugin.sh: the check's temp mount was busy and is detached" >&2; umount -l "$gotmp"; }
    rmdir "$gotmp" && rm -rf "$disk"
  fi
  rm -rf "$scratch" ${copy:+"$copy"}
}
trap cleanup EXIT
mkdir "$scratch/home" "$scratch/tmp"
fixed="/tmp/plugin-$(basename -- "$1")"
if [ -n "$fenced" ] && mkdir "$fixed" 2>/dev/null; then copy="$fixed"; else copy="$scratch/copy"; mkdir "$copy"; fi
tar -C "$1" --exclude=.git --exclude=node_modules -cf - . | tar -C "$copy" --no-same-owner -xf -
unset PFM_DEV_REPO_GIT_DIR PFM_DEV_REPO_WORK_TREE GIT_DIR GIT_WORK_TREE

if [ -z "$fenced" ]; then
  cd "$copy"
  check_copy "$2"
  exit
fi

id plugin >/dev/null 2>&1 || { echo "plugin.sh: BROKEN — the fence image has no user plugin (infra/fence/pfm-dev.Dockerfile)" >&2; exit 2; }
work_tmp="$scratch/tmp"
if [ -d "${GOTMPDIR-}" ]; then
  # The run's disk is root's alone: the user reaches its own folder of it through a mount that names no
  # project, under /tmp, where a plugin's test expects what Go's t.TempDir() makes.
  disk="$(mktemp -d "$GOTMPDIR/plugin.XXXXXX")"
  gotmp="$(mktemp -d /tmp/go.XXXXXX)"
  mount --bind "$disk" "$gotmp"
  chown plugin:plugin "$gotmp"
  work_tmp="$gotmp"
fi
chown -R plugin:plugin "$scratch" "$copy"
# Caches apart from root's: what this user writes, root reads, and no root-made folder refuses it.
mkdir -p /cache/go-build/plugin-check /cache/gomod/plugin-check
chown plugin:plugin /cache/go-build/plugin-check /cache/gomod/plugin-check
path="$(tr : '\n' <<<"$PATH" | grep -v '^/root/' | paste -sd: -)"
cd "$copy"
# shellcheck disable=SC2016 # literal: the inner shell expands "$@"
setpriv --reuid plugin --regid plugin --init-groups env -u BASH_ENV -u XDG_CONFIG_HOME -u XDG_CACHE_HOME -u CLAUDE_CONFIG_DIR \
  HOME="$scratch/home" USER=plugin LOGNAME=plugin TMPDIR="$scratch/tmp" GOTMPDIR="$work_tmp" \
  GOCACHE=/cache/go-build/plugin-check GOMODCACHE=/cache/gomod/plugin-check GOFLAGS="${GOFLAGS:+$GOFLAGS }-count=1" \
  GOPROXY="file:///cache/gomod/cache/download,${GOPROXY:-https://proxy.golang.org,direct}" \
  PATH="${PFM_PLUGIN_TOOLS:-/opt/plugin-tools}/bin:$scratch/home/.local/bin:$path" \
  bash -c "set -euo pipefail; $(declare -f check_copy); check_copy \"\$@\"" plugin.sh "$2" "$root"
