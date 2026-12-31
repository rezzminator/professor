#!/usr/bin/env bash
# run.sh — pfm's journey suite on a disposable Linux machine: builds the machine image once per input
# hash (machine.Dockerfile), fetches Go modules into the kept cache volumes, boots the machine with
# systemd and no network, prepares the owner (prepare.sh) and runs the suite inside it as the owner.
#   bash infra/fence/journey/run.sh [--keep] [go test flags…]     e.g. -run 'Journey/install/day/plain-pfm$'
#   bash infra/fence/journey/run.sh --ci-linux|--ci-mac|--ci-gate|--ci-plugin plugins/{name} ...
# A --ci flag boots no machine here: ci-run.sh runs the suite of that OS, the full gate or a plugin's own check on
# GitHub Actions over the checkout as it is on disk, from a temporary branch it pushes and deletes.
# Prints the go test output as it comes, then budget.sh's verdict on the tree's wall time, and ends with
# `RUN DIR: {path}`; exits with the suite's status, else the budget's.
# Every run, green or red, is profiled and its coverage of pfm's source measured (pfm/journey's TestMain
# writes steps.tsv, waits.tsv, summary.md and the coverage-* files into the artifacts, the raw counters in
# covdata/): the artifacts land in {tree}/tmp/journey/{run id}, `latest` linking the newest; the last
# KEEP_PROFILES runs stay there.
# Every container, directory and artifact is named for this run, so two runs never collide. The
# container goes on exit; the run dir goes on a pass, and stays on a failure or with --keep, the newest
# KEEP_RUN_DIRS of them.
# Kept across runs: the machine image (one: an older tag is removed when a new one is built), the build
# cache volume pfm-journey-gocache and the fence's own module cache pfm-dev-gomod, which of this script's
# containers only the fetch (step 2) writes: the machine mounts it read-only.
# BROKEN STATE: `journey: FAIL {stage}: {cause}` and a non-zero exit before the suite runs; a machine
# that does not boot prints systemd's state and its failed units.
set -euo pipefail
HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
ROOT="$(cd -- "$HERE/../../.." && pwd -P)"
for arg in "$@"; do case "$arg" in --ci-linux | --ci-mac | --ci-gate | --ci-plugin) exec bash "$HERE/ci-run.sh" "$@" ;; esac; done
# shellcheck source=scripts/platform.sh
. "$ROOT/scripts/platform.sh"
# shellcheck source=infra/fence/shared.sh
. "$ROOT/infra/fence/shared.sh"

KEEP=0
if [ "${1:-}" = --keep ]; then KEEP=1; shift; fi
RUN_ID="$(date -u +%Y%m%dT%H%M%SZ)-$$"
# The tree's git directory: a worktree shares the main checkout's, and the scratch root carries that checkout's name.
common="$(git -C "$ROOT" rev-parse --path-format=absolute --git-common-dir)" ||
  { echo "journey: FAIL setup: $ROOT is not a git checkout" >&2; exit 1; }
PROJECT="$(basename "$(dirname "$common")")"
RUNS="/tmp/${PROJECT#.}/journey"
RUN_DIR="$RUNS/$RUN_ID"
NAME="pfm-journey-$RUN_ID"
BOOT_SECS=90
OWNER_HOME=/home/tester
# The coverage counters while the machine runs, in its memory: Go writes the whole 0.8 MB meta-data file anew
# at the start of every instrumented process, thousands a run. cleanup copies them into the artifacts.
COVER_DIR=/coverage
PROFILES="$ROOT/tmp/journey"
KEEP_PROFILES=10
KEEP_RUN_DIRS=5
# The machine's memory, swap included: a whole run's builds and chats hold up to 1.1 GiB that cannot be reclaimed,
# from an empty build cache too; the rest of its peak is page cache.
MACHINE_MEM=4g
fail() { echo "journey: FAIL $*" >&2; exit 1; }
# stage prints how long the stage just finished took, from the previous mark.
mark=$SECONDS
stage() { echo "journey: $1 $((SECONDS - mark))s"; mark=$SECONDS; }

# past_newest DIR KEEP prints the run directories in DIR past its newest KEEP (run ids start with their UTC
# time, so they sort by age).
past_newest() {
  find "$1" -mindepth 1 -maxdepth 1 -type d -name '[0-9]*' | LC_ALL=C sort |
    awk -v keep="$2" '{ old[NR] = $0 } END { for (i = 1; i <= NR - keep; i++) print old[i] }'
}

# prune_run_dirs removes the run dirs past the newest KEEP_RUN_DIRS, never one whose run still goes: a run id
# ends in its run.sh's pid, and a killed run.sh leaves its machine up over its run dir. When either cannot be
# asked, nothing is removed. What an interrupted run left owned by the machine goes through the machine image.
prune_run_dirs() {
  local old up
  if ! ps -p "$$" >/dev/null 2>&1 || ! up="$(docker ps --format '{{.Names}}')"; then
    echo "journey: warning: cleanup: cannot tell which runs still go (ps or docker ps failed): no old run dir is removed" >&2
    return 0
  fi
  past_newest "$RUNS" "$KEEP_RUN_DIRS" | while IFS= read -r old; do
    ! ps -p "${old##*-}" >/dev/null 2>&1 || continue
    case $'\n'"$up"$'\n' in *$'\n'"pfm-journey-${old##*/}"$'\n'*) continue ;; esac
    rm -rf "$old" 2>/dev/null ||
      docker run --rm --network none --entrypoint rm -v "$RUNS:/runs" "$IMAGE" -rf "/runs/${old##*/}" </dev/null ||
      echo "journey: warning: cleanup: cannot remove the old run dir $old (above)" >&2
  done
}

# publish copies the run's artifacts into the tree's ignored tmp folder, links them as latest and
# removes the profiles past the newest KEEP_PROFILES. A step that fails prints its own line and leaves the run's status alone.
publish() {
  [ -n "$(ls -A "$RUN_DIR/artifacts" 2>/dev/null)" ] || return 0
  if ! { mkdir -p "$PROFILES" && cp -R "$RUN_DIR/artifacts" "$PROFILES/$RUN_ID" && ln -sfn "$RUN_ID" "$PROFILES/latest"; }; then
    echo "journey: warning: cleanup: cannot publish the artifacts into $PROFILES/$RUN_ID (above)" >&2
    return 0
  fi
  if [ -f "$PROFILES/$RUN_ID/summary.md" ]; then
    echo "journey: profile $PROFILES/$RUN_ID/summary.md"
  else
    echo "journey: profile $PROFILES/$RUN_ID holds no summary.md: the suite ended before its TestMain wrote one (above)"
  fi
  past_newest "$PROFILES" "$KEEP_PROFILES" | while IFS= read -r old; do
    rm -rf "$old" || echo "journey: warning: cleanup: cannot remove the old profile $old (above)" >&2
  done
}

# cleanup hands the artifacts the machine's owner wrote back to whoever runs this script, from inside the
# machine as root (the owner's uid need not be the caller's, as on CI's runner), then removes what this
# run made. A cleanup step that fails prints its own line; the suite's status stays the exit status.
cleanup() {
  local rc=$?
  set +e
  # The machine's pfm logs travel with its results: the owner's log roots (pfm's paths.LogRoot: the clone
  # its install recorded, the default clone once the uninstall took the record, and the state fallback)
  # into logs/tester/{clone|state}/, and crosschat's state folder, its database and logs, into
  # logs/tester/crosschat/. No other home: the tree's mount path can put the host's own under /home.
  if docker container inspect "$NAME" >/dev/null 2>&1 && ! docker exec -u 0 "$NAME" bash -c '
    home=$1
    repo=$(cat "$home/.local/share/pfm/install/source-repo" 2>/dev/null) || repo="$home/.professor"
    status=0 # a root that cannot be copied leaves the later ones still to be copied
    for pair in "clone:$repo/tmp/logs/pfm" "state:$home/.local/state/pfm/log" \
      "crosschat:$home/.local/state/crosschat"; do
      to="/artifacts/logs/${home##*/}/${pair%%:*}"
      [ ! -d "${pair#*:}" ] || { mkdir -p "$to" && cp -R "${pair#*:}/." "$to/"; } || status=1
    done
    exit "$status"' _ "$OWNER_HOME"; then
    echo "journey: warning: cleanup: cannot copy the machine's pfm logs and crosschat state into $RUN_DIR/artifacts/logs (above)" >&2
  fi
  if docker container inspect "$NAME" >/dev/null 2>&1 && ! docker exec -u 0 "$NAME" bash -c '
    [ -z "$(ls -A "$1")" ] || cp -R "$1" /artifacts/covdata' _ "$COVER_DIR"; then
    echo "journey: warning: cleanup: cannot copy the coverage counters into $RUN_DIR/artifacts/covdata (above)" >&2
  fi
  if docker container inspect "$NAME" >/dev/null 2>&1 &&
    ! docker exec -u 0 "$NAME" chown -R "$(id -u):$(id -g)" /artifacts; then
    echo "journey: warning: cleanup: cannot hand $RUN_DIR/artifacts back to uid $(id -u) (above)" >&2
  fi
  publish
  docker rm -f "$NAME" "$NAME-fetch" >/dev/null 2>&1
  rm -rf "$RUN_DIR/image" || echo "journey: warning: cleanup: cannot remove $RUN_DIR/image (above)" >&2
  if [ "$rc" -eq 0 ] && [ "$KEEP" -eq 0 ] && ! rm -rf "$RUN_DIR"; then
    echo "journey: warning: cleanup: cannot remove $RUN_DIR (above)" >&2
  fi
  prune_run_dirs
  echo "RUN DIR: $RUN_DIR"
  exit "$rc"
}
mkdir -p "$RUN_DIR/image" "$RUN_DIR/artifacts" || fail "setup: cannot create $RUN_DIR"
trap cleanup EXIT
# The suite writes its artifacts as the owner (uid 1000), whoever runs this script.
chmod 0777 "$RUN_DIR/artifacts"

IMAGE="" # prune_run_dirs' way in, once step 1 named it

# 1. The machine image, tagged by a hash of everything it is built from.
GO_VERSION="$(sed -n 's/^go //p' "$ROOT/pfm/go.mod")"
GO_ARCH="$(platform_arch)"
[ -n "$GO_VERSION" ] && [ "$GO_ARCH" != unknown ] ||
  fail "image: go version '$GO_VERSION' or architecture '$GO_ARCH' unreadable"
cp "$HERE/machine.Dockerfile" "$ROOT/infra/fence/pinned-tools.sh" "$ROOT/infra/fence/go-runtime-patch.sh" \
  "$ROOT/infra/fence/go-runtime-patch.diff" "$RUN_DIR/image/"
hash="$(
  cd "$RUN_DIR/image" &&
    { printf '%s\n' "$GO_VERSION" "$GO_ARCH"; find . -type f | LC_ALL=C sort | while IFS= read -r f; do platform_sha256 "$f"; done; } |
    platform_sha256 | cut -c1-16
)" || fail "image: cannot hash the inputs"
IMAGE="pfm-journey-machine:$hash"
if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
  echo "journey: building $IMAGE"
  docker build -q -f "$RUN_DIR/image/machine.Dockerfile" \
    --build-arg "GO_VERSION=$GO_VERSION" --build-arg "GO_ARCH=$GO_ARCH" -t "$IMAGE" "$RUN_DIR/image" >/dev/null ||
    fail "image: docker build of $IMAGE failed (above)"
  docker images --format '{{.Repository}}:{{.Tag}}' pfm-journey-machine | { grep -vxF "$IMAGE" || true; } |
    xargs -r docker rmi >/dev/null ||
    echo "journey: warning: an older pfm-journey-machine image could not be removed (above); remove it once nothing uses it" >&2
fi
stage "image $IMAGE"

# The tree under test, mounted read-only at its own path, with its git directory when it is a worktree.
mounts=(-v "$ROOT:$ROOT:ro")
case "$common" in "$ROOT"/*) ;; *) mounts+=(-v "$common:$common:ro") ;; esac
modules="pfm-dev-gomod:$OWNER_HOME/go/pkg/mod"
owner=(-u 1000:1000 -e "HOME=$OWNER_HOME" -e USER=tester -e LOGNAME=tester -e SHELL=/usr/bin/zsh -e LANG=C.UTF-8
  -e "PATH=$OWNER_HOME/.local/bin:/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin" -e GOTOOLCHAIN=local)

# 2. Go modules, with the network, into the fence's module cache, whose files are root's.
docker run --rm --name "$NAME-fetch" "${mounts[@]}" -v "$modules" "${owner[@]}" -u 0:0 "$IMAGE" bash -c \
  'go -C "$1/pfm" mod download && go -C "$1/plugins/engine-sync" mod download && go -C "$1/plugins/crosschat" mod download' _ "$ROOT" ||
  fail "modules: go mod download failed (above)"
stage modules

# 3. The machine: systemd as PID 1, no network.
docker run -d --name "$NAME" --hostname journey --network none \
  --cgroupns=private --security-opt writable-cgroups=true --tmpfs /run --tmpfs /run/lock -e container=docker \
  --memory "$MACHINE_MEM" --memory-swap "$MACHINE_MEM" --tmpfs "$COVER_DIR:uid=1000,gid=1000,mode=0777" \
  "${mounts[@]}" -v "$modules:ro" -v "pfm-journey-gocache:$OWNER_HOME/.cache/go-build" \
  -v "$RUN_DIR/artifacts:/artifacts" "$IMAGE" >/dev/null || fail "boot: docker run failed (above)"
deadline=$((SECONDS + BOOT_SECS))
while :; do
  read -r state user < <(docker exec "$NAME" bash -c \
    's="$(systemctl is-system-running 2>/dev/null)" u="$(systemctl is-active user@1000.service 2>/dev/null)"
    printf "%s %s\n" "${s:-unreachable}" "${u:-unknown}"' 2>/dev/null || echo "unreachable unknown")
  [ "$state" = running ] && [ "$user" = active ] && break
  if [ "$state" = degraded ] || [ "$SECONDS" -ge "$deadline" ]; then
    docker exec "$NAME" systemctl --failed --no-legend 2>&1 | head -n 20 >&2 || true
    fail "boot: systemd '$state', user@1000.service '$user' (bound ${BOOT_SECS}s)"
  fi
  sleep 0.5 # POLL-STEP: systemd's own state, bounded by BOOT_SECS
done
stage boot

# Every build here is compiled as the fence compiles pfm's own packages (shared.sh), and with -trimpath,
# which the install's own command line passes: one compile of the standard library and the dependencies
# then serves all of them, and no cache entry names the checkout it came from.
session=("${owner[@]}" -e "GOFLAGS=-trimpath ${FENCE_SH_GOFLAGS#-buildvcs=false }" -e XDG_RUNTIME_DIR=/run/user/1000 -e DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus
  -e PFM_DEV_FENCE=1 -e GOPROXY=off -e "GOCOVERDIR=$COVER_DIR" -w "$ROOT")

# 4. The owner's machine: fake engines, Herdr, the snapshot INSTALL.md clones.
docker exec "${session[@]}" "$NAME" \
  bash "$HERE/prepare.sh" "$ROOT" || fail "prepare: prepare.sh failed (above)"
stage prepare

# 5. The suite, as the owner. Its vet is the full gate's (checks.sh, the pfm vet steps) and, for a change to it,
# test.sh's (go_journey_vet).
rc=0
docker exec "${session[@]}" -e JOURNEY_ARTIFACTS=/artifacts "$NAME" \
  go -C "$ROOT/pfm" test -tags journey -vet=off -count=1 -v -timeout 60m ./journey/ "$@" || rc=$?
stage suite

# 6. The tree's time budget, judged here from the steps.tsv it recorded, never inside the test.
budget=0
bash "$HERE/budget.sh" "$RUN_DIR/artifacts" || budget=$?
exit "$((rc != 0 ? rc : budget))"
