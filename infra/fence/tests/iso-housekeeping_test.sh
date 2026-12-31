#!/usr/bin/env bash
# Fixture-driven tests for `.claude/scripts/dev.sh iso`'s doors into the shared fence container:
# every action but sim enters the one container with `docker exec` of infra/fence/shared-run.sh
# (install alone, and run under PFM_FENCE_NET=shared, in the shared network; every other action and
# run by default in the run's own); a running container is entered with no
# housekeeping and no start; a missing one has its cache volumes ensured, is started once, and only
# then is housekeeping run, detached; a stale image is built before the start; the container's name
# and label carry the image key; iso gate is one exec of the egress recorder, then the ledger ingest,
# its status passed through, and refuses a target; a set knob is forwarded, an unset one left out;
# an unreachable daemon is TOOLCHAIN-MISSING before auto profile detection;
# iso sim keeps its own compose run with the caches ensured first and the sim key, and maps a
# nonempty PFM_FENCE_GOMAXPROCS to GOMAXPROCS (empty sets none). docker is a stub
# and dev.sh runs from a throwaway git repo, so nothing is built or run.
#
#   bash infra/fence/tests/iso-housekeeping_test.sh
#   DEV_SH_SUT=/tmp/new/dev.sh bash …/iso-housekeeping_test.sh   # a candidate dev.sh
#
# BROKEN STATE: a missing SUT exits 2 before any assertion.
set -uo pipefail

REPO="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../../.." && pwd -P)"
SUT="${DEV_SH_SUT:-$REPO/.claude/scripts/dev.sh}"
SHTEST_TAG=iso-housekeeping-test
# shellcheck source=/dev/null
source "$REPO/scripts/shtest.sh"
shtest_unset_gate_env
[ -f "$SUT" ] || { echo "iso-housekeeping_test: no dev.sh at $SUT" >&2; exit 2; }

FXNAME="isofx-$$"
R="$T/.$FXNAME"
shtest_clean_also "/tmp/$FXNAME"
mkdir -p "$R/.claude/scripts" "$R/pfm/scripts" "$R/infra/fence"
cp "$SUT" "$R/.claude/scripts/dev.sh"
cp "$REPO/pfm/scripts/repo-git.sh" "$R/pfm/scripts/"
cp "$REPO/infra/fence/housekeeping.sh" "$REPO/infra/fence/fence-env.sh" "$REPO/infra/fence/local-env.sh" "$REPO/infra/fence/image-key.sh" "$REPO/infra/fence/docker-compose.yml" \
  "$REPO/infra/fence/steps.sh" "$REPO/infra/fence/stepprof.sh" "$REPO/infra/fence/checks.sh" "$REPO/infra/fence/gate-history.sh" \
  "$REPO/infra/fence/shared.sh" "$REPO/infra/fence/shared-run.sh" "$REPO/infra/fence/mkdir-lock.sh" "$REPO/infra/fence/.dockerignore" \
  "$REPO/infra/fence/engine-sync.sh" "$REPO/infra/fence/tools.env" "$REPO/infra/fence/tools.sh" "$REPO/infra/fence/pinned-tools.sh" \
  "$REPO/infra/fence/go-runtime-patch.sh" "$REPO/infra/fence/go-runtime-patch.diff" "$R/infra/fence/"
cp -R "$REPO/infra/fence/jscpd" "$R/infra/fence/"
printf 'FROM scratch\n' >"$R/infra/fence/pfm-dev.Dockerfile"
# A fixture volume makes a hard-coded copy of today's list fail the order check.
sed -i 's/^\(FENCE_CACHE_VOLUMES="[^"]*\)"/\1 fixture-cache"/' "$R/infra/fence/housekeeping.sh"
(cd "$R" && git init -q && git add -A && git -c user.email=t@t -c user.name=t commit -qm fixture)

BIN="$T/bin"
mkdir -p "$BIN"
cat >"$BIN/docker" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"$STUB_DOCKER_LOG"
[[ "$1" != info || "${STUB_DAEMON:-1}" = 1 ]] || { echo "Cannot connect to the Docker daemon" >&2; exit 1; }
case "$1 ${2:-}" in
  "info --format") echo "${STUB_INFO:-linux|Docker Desktop|10|8267812044}" ;;
  "volume inspect") [ "${STUB_VOLUME:-1}" = 1 ] || { echo "Error response from daemon: no such volume" >&2; exit 1; } ;;
  "compose -f")
    if [[ "$*" == *' config '* ]]; then
      service=pfm-dev; [[ "$*" == *' config pfm-sim' ]] && service=pfm-sim
      cat <<EOF
services:
  $service:
    build:
      context: $STUB_CONTEXT
      dockerfile: pfm-dev.Dockerfile
      target: $service
      labels:
        pfm.fence.inputs: unkeyed
    image: professor-$service
EOF
    elif [[ "$*" == *' run '* || "$*" == *' build '* ]]; then
      printf 'KEY %s\n' "${PFM_DEV_INPUTS_KEY:-unset}" >>"$STUB_DOCKER_LOG"
      # a build labels the plain tag with the key it was given
      [[ "$*" != *' build '* ]] || printf '%s\n' "${PFM_DEV_INPUTS_KEY:-unset}" >"$STUB_BUILT"
      exit "${STUB_RUN_RC:-0}"
    fi ;;
  "image inspect") # the plain tag's label: the last build's key, else STUB_LABEL; no k- tag exists
    label="$(cat "$STUB_BUILT" 2>/dev/null)"; label="${label:-${STUB_LABEL:-unkeyed}}"
    case "${*: -1}" in *:k-*) exit 1 ;; esac
    if [[ "$*" == *'{{.Id}}'* ]]; then printf 'sha256:stub %s\n' "$label"; else printf '%s\n' "$label"; fi ;;
  "inspect -f") [ -n "${STUB_RUNNING:-}" ] || exit 1; echo 'true 6000000000 5368709120 |5368709120|4096' ;;
  "run -d") echo cid ;;
  "exec -i"|"exec -it") exit "${STUB_RUN_RC:-0}" ;;
esac
exit 0
STUB
chmod +x "$BIN/docker"
export PATH="$BIN:$PATH" STUB_DOCKER_LOG="$T/docker.log" STUB_BUILT="$T/image.built" STUB_CONTEXT="$R/infra/fence" PFM_FENCE_STAMP_DIR="$T/stamp"
export PFM_GATE_HISTORY_DIR="$T/ledger"

iso() { : >"$STUB_DOCKER_LOG"; rm -f "$STUB_BUILT"; OUT="$(bash "$R/.claude/scripts/dev.sh" iso "$@" 2>&1)"; RC=$?; }
line_of() { grep -n -- "$1" "$STUB_DOCKER_LOG" | head -1 | cut -d: -f1; }
ensured_before() { # ensured_before <docker line regexp>
  local e c volumes
  volumes="$(sed -n 's/^FENCE_CACHE_VOLUMES="\([^"]*\)"/\1/p' "$R/infra/fence/housekeeping.sh")"
  e="$(line_of "^volume inspect $volumes\$")"; c="$(line_of "$1")"
  [ -n "$e" ] && [ -n "$c" ] && [ "$e" -lt "$c" ]
}
exec_mode() { sed -n 's|^exec -i.*/shared-run\.sh run [^ ]* \([a-z]*\) .*|\1|p' "$STUB_DOCKER_LOG" | head -1; }
wait_housekept() { # the detached housekeeping writes `image prune` once it ran
  shtest_wait_until 'the detached housekeeping logs image prune' grep -q '^image prune' "$STUB_DOCKER_LOG"
}

# --- a running container: entered, never started, no housekeeping ---------------------------------------
export STUB_RUNNING=1
mkdir -p "$T/stamp"; : >"$T/stamp/cache-budget.stamp" # the caches were sized just now: a run's end checks nothing
for a in status "run true"; do
  # shellcheck disable=SC2086
  iso $a
  if [ "$RC" -eq 0 ] && grep -q '^exec -i ' "$STUB_DOCKER_LOG" && ! grep -q '^run -d' "$STUB_DOCKER_LOG" && ! grep -q '^image prune' "$STUB_DOCKER_LOG"; then
    ok "iso $a: a running shared container is entered with docker exec — no start, no housekeeping"
  else bad "iso $a" "rc=$RC" "$OUT" "$(cat "$STUB_DOCKER_LOG")"; fi
done
# A warm call asks docker four things: the one probe, the image's label, the container's state, the run. The
# compose file is read again only when an input of the image key changed.
calls() { sed -n 's/^\(info\|image inspect\|inspect\|compose\|exec\) .*/\1/p' "$STUB_DOCKER_LOG" | tr '\n' ' '; }
PFM_FENCE_PROFILE=auto iso run true
if [ "$RC" -eq 0 ] && [ "$(calls)" = 'info image inspect inspect exec ' ] && [ "$(wc -l <"$STUB_DOCKER_LOG" | tr -d ' ')" = 4 ]; then ok "a warm call under the auto profile makes four docker calls, one of them docker info"
else bad "docker calls of a warm iso run" "rc=$RC $(calls)" "$OUT" "$(cat "$STUB_DOCKER_LOG")"; fi
rm "$T/stamp/cache-budget.stamp"
iso run true
shtest_wait_until "the run's end sizes the caches" grep -q '^system df' "$STUB_DOCKER_LOG"
if grep -q '^system df' "$STUB_DOCKER_LOG" && ! grep -q '^image prune' "$STUB_DOCKER_LOG"; then ok "a run in a running container sizes the caches once their last check is old"
else bad "run-end cache checks" "$OUT" "$(cat "$STUB_DOCKER_LOG")"; fi
: >"$T/stamp/cache-budget.stamp"
PFM_NPM_REGISTRY=https://npm.example.invalid iso run true
if [ "$(calls)" = 'info compose image inspect inspect exec ' ]; then ok "a changed build variable asks compose again"; else bad "compose after a changed build variable" "$(calls)"; fi
# install alone fetches from outside, so it alone shares the container's network; every other action, and
# `iso run` unless PFM_FENCE_NET=shared opts in, gets its own namespace: a fixed loopback port never collides.
iso install
if [ "$(exec_mode)" = shared ]; then ok "iso install runs in the shared network"; else bad "iso install network" "$(exec_mode)" "$(cat "$STUB_DOCKER_LOG")"; fi
for a in status build typecheck verify test e2e cover all gate "run true"; do
  # shellcheck disable=SC2086
  iso $a
  if [ "$(exec_mode)" = private ]; then ok "iso $a runs in its own network namespace"; else bad "iso $a network" "$(exec_mode)" "$(cat "$STUB_DOCKER_LOG")"; fi
done
PFM_FENCE_NET=shared iso run true
if [ "$(exec_mode)" = shared ]; then ok "iso run under PFM_FENCE_NET=shared runs in the shared network"; else bad "iso run shared" "$(cat "$STUB_DOCKER_LOG")"; fi
PFM_FENCE_NET=bogus iso run true
if [ "$RC" -ne 0 ] && grep -qF "iso: PFM_FENCE_NET must be network (got 'bogus')" <<<"$OUT"; then ok "a bad PFM_FENCE_NET is refused by name before exec"; else bad "bad PFM_FENCE_NET" "rc=$RC" "$OUT"; fi

# steps.sh sources stepprof.sh from its own directory: a fixture without it dies at dev.sh's source line.
iso status
if [ "$RC" -eq 0 ] && ! grep -q 'cannot source' <<<"$OUT"; then ok "dev.sh sources steps.sh with the stepprof.sh the fixture holds"
else bad "dev.sh sources steps.sh" "rc=$RC" "$OUT"; fi

# --- iso gate -----------------------------------------------------------------------------------------
iso gate
if [ "$RC" -eq 0 ] && [ "$(grep -c '^exec -i ' "$STUB_DOCKER_LOG")" -eq 1 ] \
  && grep -q '^exec -i .*bash -c .*bash infra/fence/egress\.sh run \./\.claude/scripts/dev\.sh gate all$' "$STUB_DOCKER_LOG" \
  && grep -q '^gate-history:' <<<"$OUT"; then
  ok "iso gate: one exec of the egress recorder, then the ledger ingest"
else bad "iso gate" "rc=$RC" "$OUT" "$(cat "$STUB_DOCKER_LOG")"; fi
export STUB_RUN_RC=3
iso gate
unset STUB_RUN_RC
if [ "$RC" -eq 3 ] && grep -q '^gate-history:' <<<"$OUT"; then
  ok "iso gate red: the ledger ingest still runs and dev.sh exits with the gate's own status"
else bad "iso gate red" "rc=$RC (want 3)" "$OUT"; fi
iso gate pfm
if [ "$RC" -eq 2 ] && grep -qF 'usage: dev.sh iso gate — the full gate runs pfm and templates together' <<<"$OUT" && ! grep -q '^exec' "$STUB_DOCKER_LOG"; then
  ok "iso gate refuses a target, exit 2, before any exec"
else bad "iso gate pfm" "rc=$RC" "$OUT"; fi

# --- knobs -------------------------------------------------------------------------------------------------
export STEPS_HEAVY_JOBS=3
unset PFM_TEST_PROFILE
iso run true
unset STEPS_HEAVY_JOBS
if [ "$RC" -eq 0 ] && grep -q -- '-e STEPS_HEAVY_JOBS=3 ' "$STUB_DOCKER_LOG" && ! grep -q 'PFM_TEST_PROFILE' "$STUB_DOCKER_LOG"; then
  ok "iso forwards a set profiling knob and leaves an unset one out"
else bad "iso knobs" "rc=$RC" "$OUT" "$(cat "$STUB_DOCKER_LOG")"; fi
PFM_FENCE_TEST_P=3 iso run true
if grep -q -- '-e PFM_FENCE_TEST_P=3 ' "$STUB_DOCKER_LOG"; then ok "PFM_FENCE_TEST_P reaches the run"; else bad "PFM_FENCE_TEST_P" "$(cat "$STUB_DOCKER_LOG")"; fi
# PFM_GOPROXY is runtime only and per run: a container already running when infra/fence/.env
# changes still hands each run the caller's current proxy.
printf 'PFM_GOPROXY=https://go.example.invalid/api/go,direct\n' >"$R/infra/fence/.env"
(unset PFM_GOPROXY; iso run true; printf '%s\n' "$RC" >"$T/goproxy.rc")
rm -f "$R/infra/fence/.env"
if [ "$(cat "$T/goproxy.rc")" = 0 ] && grep -q -- '^exec -i .*-e GOPROXY=https://go\.example\.invalid/api/go,direct ' "$STUB_DOCKER_LOG"; then
  ok "infra/fence/.env's PFM_GOPROXY reaches a running container's run as GOPROXY"
else bad "PFM_GOPROXY per run" "$(cat "$T/goproxy.rc")" "$(cat "$STUB_DOCKER_LOG")"; fi
PFM_FENCE_CPUS=two iso run true
if [ "$RC" -ne 0 ] && grep -qF 'iso: PFM_FENCE_CPUS must be cpu' <<<"$OUT" && ! grep -q '^exec' "$STUB_DOCKER_LOG"; then
  ok "a bad PFM_FENCE_CPUS is refused before any exec"
else bad "bad PFM_FENCE_CPUS" "rc=$RC" "$OUT"; fi
STUB_DAEMON=0 PFM_FENCE_PROFILE=auto iso status
if [ "$RC" -eq 1 ] && grep -qF "iso: TOOLCHAIN-MISSING — the docker daemon is not reachable" <<<"$OUT" \
  && ! grep -q 'fence config is invalid\|detection failed' <<<"$OUT" && ! grep -q '^compose\|^exec' "$STUB_DOCKER_LOG"; then
  ok "an unreachable daemon under the auto profile is TOOLCHAIN-MISSING, exit 1, before the fence config"
else bad "unreachable daemon, auto profile" "rc=$RC (want 1)" "$OUT" "$(cat "$STUB_DOCKER_LOG")"; fi

# --- no container: caches, start, then housekeeping detached ------------------------------------------------
unset STUB_RUNNING
# shellcheck source=/dev/null
. "$R/infra/fence/image-key.sh"
dev_key="$(fence_image_key "$R/infra/fence/docker-compose.yml" pfm-dev)"
iso run true
if [ "$RC" -eq 0 ] && ensured_before '^run -d' && grep -q '^compose .* build pfm-dev' "$STUB_DOCKER_LOG" \
  && [ "$(line_of '^compose .* build pfm-dev')" -lt "$(line_of '^run -d')" ] && grep -qx "KEY $dev_key" "$STUB_DOCKER_LOG" \
  && grep -q 'rebuilds — inputs ' <<<"$OUT"; then
  ok "no container, a stale image: the caches ensured, the image built with its key, then the container started"
else bad "iso run, no container, stale image" "rc=$RC" "$OUT" "$(cat "$STUB_DOCKER_LOG")"; fi
if grep -q "^run -d .*--name pfm-fence-[0-9a-f]\{12\}-${dev_key:0:12} .*--label pfm.fence.inputs=$dev_key " "$STUB_DOCKER_LOG"; then
  ok "the container's name and label carry the image key"
else bad "container key" "$(grep '^run -d' "$STUB_DOCKER_LOG")"; fi
if wait_housekept && [ "$(line_of '^run -d')" -lt "$(line_of '^image prune')" ]; then ok "housekeeping runs once the container started, detached"
else bad "detached housekeeping" "$(cat "$STUB_DOCKER_LOG")"; fi
export STUB_LABEL="$dev_key"
iso run true
unset STUB_LABEL
if [ "$RC" -eq 0 ] && grep -q "fence image: professor-pfm-dev current (inputs ${dev_key:0:12})" <<<"$OUT" && ! grep -q '^compose .* build' "$STUB_DOCKER_LOG"; then
  ok "a current image is not rebuilt"
else bad "iso run current image" "rc=$RC" "$OUT" "$(cat "$STUB_DOCKER_LOG")"; fi
STUB_VOLUME=0 iso status
if [ "$RC" -eq 0 ] && grep -qx 'volume create pfm-dev-gocache' "$STUB_DOCKER_LOG" && grep -qx 'volume create pfm-dev-lintcache' "$STUB_DOCKER_LOG" && grep -qx 'volume create fixture-cache' "$STUB_DOCKER_LOG"; then
  ok "absent caches are created before the container starts"
else bad "caches created" "rc=$RC" "$(cat "$STUB_DOCKER_LOG")"; fi

# --- sim keeps its own compose run -----------------------------------------------------------------------
sim_key="$(fence_image_key "$R/infra/fence/docker-compose.yml" pfm-sim)"
sim_host="/tmp/$FXNAME/fence/shared/$FXNAME"
rm -rf "$sim_host"; : >"$sim_host"
iso sim true
if [ "$RC" -eq 1 ] && [[ "$OUT" == *"iso: /tmp/$FXNAME/fence/shared could not be created"*"iso: the shared fence could not be resolved"* ]] && ! grep -q '^compose' "$STUB_DOCKER_LOG"; then
  ok "iso sim: a host directory that cannot be created stops the call before any compose run"
else bad "iso sim without its host directory" "rc=$RC" "$OUT" "$(cat "$STUB_DOCKER_LOG")"; fi
rm -f "$sim_host"
iso sim true
if [ -d "$sim_host/timing" ]; then ok "iso sim creates the shared timing directory"; else bad "iso sim timing directory" "$(ls -la "$sim_host" 2>&1)"; fi
if [ "$RC" -eq 0 ] && grep -qx "KEY $sim_key" "$STUB_DOCKER_LOG" && ensured_before '^compose .* run ' && ! grep -q '^exec' "$STUB_DOCKER_LOG"; then
  ok "iso sim: its own compose run with the sim-stage key, the caches ensured first"
else bad "iso sim" "rc=$RC" "$OUT" "$(cat "$STUB_DOCKER_LOG")"; fi
PFM_FENCE_GOMAXPROCS=3 iso sim true
if [ "$RC" -eq 0 ] && grep -q '^compose .* run .*-e GOMAXPROCS=3 ' "$STUB_DOCKER_LOG"; then
  ok "iso sim maps PFM_FENCE_GOMAXPROCS=3 to GOMAXPROCS=3"
else bad "iso sim GOMAXPROCS" "rc=$RC" "$OUT" "$(cat "$STUB_DOCKER_LOG")"; fi
PFM_FENCE_GOMAXPROCS= iso sim true
if [ "$RC" -eq 0 ] && grep -q '^compose .* run ' "$STUB_DOCKER_LOG" && ! grep -q -- '-e GOMAXPROCS=' "$STUB_DOCKER_LOG"; then
  ok "iso sim under an empty PFM_FENCE_GOMAXPROCS leaves GOMAXPROCS unset"
else bad "iso sim empty GOMAXPROCS" "rc=$RC" "$OUT" "$(cat "$STUB_DOCKER_LOG")"; fi

# One native-column edit must affect the real auto entry before steps/checks fill defaults.
cp "$R/infra/fence/shared.sh" "$T/schema.original"
sed -i 's/^PFM_FENCE_CPUS|.*/PFM_FENCE_CPUS|6|cpu|8/' "$R/infra/fence/shared.sh"
unset STUB_RUNNING
for profile_case in native desktop override; do
  case "$profile_case" in
    native) PFM_FENCE_PROFILE=auto STUB_INFO='linux|Ubuntu Linux|23|126701535232' iso run true; want=8 ;;
    desktop) PFM_FENCE_PROFILE=auto STUB_INFO='linux|Docker Desktop|10|8267812044' iso run true; want=6 ;;
    override) PFM_FENCE_PROFILE=native PFM_FENCE_CPUS=6 iso run true; want=6 ;;
  esac
  if [[ $RC == 0 ]] && grep -q -- "--cpus $want " "$STUB_DOCKER_LOG" && grep -q -- "-e PFM_FENCE_CPUS=$want " "$STUB_DOCKER_LOG"; then
    ok "one native-default edit: $profile_case entry uses cpus=$want before source-time defaults"
  else bad "one native-default edit: $profile_case entry" "rc=$RC $OUT" "$(cat "$STUB_DOCKER_LOG")"; fi
done
cp "$T/schema.original" "$R/infra/fence/shared.sh"

shtest_end
