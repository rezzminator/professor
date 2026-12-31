#!/usr/bin/env bash
# Fixture-driven tests for infra/fence/housekeeping.sh — its seven steps
# (containers, images, legacy-volumes, checkouts, build-cache, cache-budget,
# scratch), the sim volume name, the cache
# volume ensure, the caller-survival law under `set -euo pipefail`, the stamp's
# home, and the fence's label + volume contract in docker-compose.yml and
# pfm-dev.Dockerfile. docker is a stub, so no container, image or volume is
# ever touched.
#
#   bash infra/fence/tests/housekeeping_test.sh
#   HOUSEKEEPING_SUT=/tmp/old/housekeeping.sh bash …/housekeeping_test.sh   # red-first
#
# BROKEN STATE: a missing SUT exits 2 before any assertion; python3 without
# PyYAML fails the compose contract case by name, never skips it.
set -uo pipefail

FENCE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
SUT="${HOUSEKEEPING_SUT:-$FENCE/housekeeping.sh}"
SHTEST_TAG=fence-housekeeping-test
# shellcheck source=/dev/null
source "$FENCE/../../scripts/shtest.sh"
[ -f "$SUT" ] || { echo "housekeeping_test: no housekeeping.sh at $SUT" >&2; exit 2; }

# ── fixture repo ────────────────────────────────────────────────────────────
# A real git repo $FX (the SUT committed) with a linked worktree $SECOND:
# housekeeping records every checkout `git worktree list` names. The stamp dir comes from the main checkout's name (.hkfx-N →
# /tmp/hkfx-N/fence).
FXNAME="hkfx-$$"
FX="$T/.$FXNAME"
SECOND="$T/hkwt-$$"
mkdir -p "$FX/infra/fence"
cp "$SUT" "$FX/infra/fence/housekeeping.sh"
cp "$FENCE/shared.sh" "$FENCE/mkdir-lock.sh" "$FENCE/gate-history.sh" "$FX/infra/fence/"
(cd "$FX" && git init -q && git add -A && git -c user.email=t@t -c user.name=t commit -qm fixture && git worktree add -q "$SECOND" 2>/dev/null) ||
  { echo "housekeeping_test: the fixture repo could not be built" >&2; exit 2; }
HK="$FX/infra/fence/housekeeping.sh"

# ── docker stub ─────────────────────────────────────────────────────────────
# Listings come from files in $STUB_DIR (exited, running, created, volumes);
# a name listed in $STUB_DIR/inuse is refused by rm/volume rm the way the daemon refuses an object in use.
# STUB_DOWN=1: every call fails · STUB_PRUNE=ok|busy|fail · STUB_DF=ok|fail ·
# STUB_MB: the gocache size df reports ("" = none), STUB_GOMOD_MB the
# gomod size (default 10) · STUB_VOLUME=0: no such volume · STUB_BUILDER=ok|busy|fail|capfail
# (capfail: the size-limited prune alone fails) ·
# STUB_MB_AFTER: gocache size after a trim in place · STUB_TRIM=fail: the trim container fails ·
# $STUB_DIR/fenceimg: the local fence image `docker run` removes root-owned scratch with.
BIN="$T/bin"
mkdir -p "$BIN"
cat >"$BIN/docker-stub.bash" <<'STUB'
_stub_f() { [ -f "$S/$1" ] && printf '%s' "$(<"$S/$1")"; return 0; }
_stub_inuse() { [ -f "$S/inuse" ] && [[ $'\n'"$(<"$S/inuse")"$'\n' == *$'\n'"$1"$'\n'* ]]; }
docker() {
local -
set +eu +o pipefail
local IFS=$' \t\n'
local S="$STUB_DIR" all want a
printf '%s\n' "$*" >>"$STUB_DOCKER_LOG"
[ "${STUB_DOWN:-0}" = 1 ] && { echo "Cannot connect to the Docker daemon at unix:///var/run/docker.sock" >&2; return 1; }
case "$1" in
  ps) case "$*" in
    *status=exited*) _stub_f exited ;;
    *) _stub_f running ;;
  esac ;;
  inspect) _stub_f created ;;
  rm) for a in "${@:2}"; do [ "$a" = -f ] || ! _stub_inuse "$a" || { echo "Error response from daemon: conflict" >&2; return 1; }; done ;;
  image)
    case "$2" in
      prune)
        case "${STUB_PRUNE:-ok}" in
          ok) echo "Total reclaimed space: 0B" ;;
          busy) echo "Error response from daemon: a prune operation is already running" >&2; return 1 ;;
          *) echo "Error response from daemon: prune boom" >&2; return 1 ;;
        esac ;;
      ls)
        case "$*" in
          *label=pfm.fence=1*) _stub_f fenceimg ;;
        esac ;;
    esac ;;
  volume)
    case "$2" in
      ls) _stub_f volumes ;;
      inspect) [ "${STUB_VOLUME:-1}" = 1 ] || { echo "Error response from daemon: get $3: no such volume" >&2; return 1; } ;;
      rm) [ "${STUB_VOLUME:-1}" = 1 ] || { echo "Error response from daemon: get $3: no such volume" >&2; return 1; }
        if _stub_inuse "$3"; then echo "Error response from daemon: remove $3: volume is in use - [0bad]" >&2; return 1; fi ;;
      create) echo "$3" ;;
    esac ;;
  system)
    [ "${STUB_DF:-ok}" = ok ] || { echo "Error response from daemon: df boom" >&2; return 1; }
    [ -z "${STUB_MB:-}" ] || printf 'acme_pgdata\t9.5GB\npfm-dev-gocache\t%sMB\n' "$([ -f "$S/trimmed" ] && echo "${STUB_MB_AFTER:-$STUB_MB}" || echo "$STUB_MB")"
    printf 'pfm-dev-gomod\t%sMB\npfm-dev-lintcache\t10MB\n' "${STUB_GOMOD_MB:-10}"
    printf 'pfm-journey-gocache\t%sMB\n' "${STUB_JOURNEY_MB:-10}"
    printf 'pfm-journey-gomod\t9999MB\n' ;; # a volume no budget names, however large
  builder)
    case "${STUB_BUILDER:-ok}:$*" in
      ok:*until=*) echo "Total reclaimed space: 1.5GB" ;;
      ok:* | capfail:*until=*) printf 'ID\tRECLAIMABLE\tSIZE\tLAST ACCESSED\nabc\ttrue\t2.5GB\t1 hour ago\nTotal:\t2.5GB\n' ;;
      busy:*) echo "Error response from daemon: a prune operation is already running" >&2; return 1 ;;
      *) echo "Error response from daemon: builder boom" >&2; return 1 ;;
    esac ;;
  run) # a trim in place (`--entrypoint bash`) leaves a marker: df then reports STUB_MB_AFTER
    case "$*" in *"--entrypoint bash"*) [ "${STUB_TRIM:-ok}" = ok ] || { echo "trim boom" >&2; return 1; }; : >"$S/trimmed"
      # STUB_CACHE: a directory the container's own script then trims to nothing it may keep
      [ -z "${STUB_CACHE:-}" ] || { a="${!#}"; TARGET_KB=0 PATH="$S/trimbin:$PATH" bash -c "${a/cd \/c/cd $STUB_CACHE}"; return; }
      return 0 ;; esac
    # the pre-fix sizer (`docker run … alpine du -sm /c`) fails with the df probe
    case "$*" in *"--entrypoint rm"*)
      all="$*"; a="${all#*-v }"; a="${a%%:/reap*}"; want="${all##*/reap/}"
      chmod -R u+w "$a/$want" 2>/dev/null; /bin/rm -rf -- "${a:?}/$want"; return 0 ;;
    esac
    [ "${STUB_DF:-ok}" = ok ] || return 125
    case "$*" in *"du -sm"*) [ -z "${STUB_MB:-}" ] || printf '%s\t/c\n' "$STUB_MB" ;; esac ;;
esac
return 0
}
STUB
cat >"$BIN/docker" <<'STUB_WRAPPER'
#!/usr/bin/env bash
. "${0%/*}/docker-stub.bash"
docker "$@"
STUB_WRAPPER
chmod +x "$BIN/docker"
# git passes through, except `worktree list` fails under STUB_GIT_FAIL=1.
cat >"$BIN/git" <<EOF
#!/usr/bin/env bash
case "\$*" in *"worktree list"*) [ "\${STUB_GIT_FAIL:-0}" = 1 ] && { echo "fatal: worktree list refused (fixture)" >&2; exit 128; } ;; esac
exec $(command -v git) "\$@"
EOF
chmod +x "$BIN/git"
export PATH="$BIN:$PATH"
export STUB_DOCKER_LOG="$T/docker.log" STUB_DIR="$T/stub" PFM_FENCE_STAMP_DIR="$T/stamp" PFM_FENCE_PROJECT_TMP="$T/ptmp" PFM_FENCE_GOCACHE_MB=100
. "$BIN/docker-stub.bash"
export -f docker _stub_f _stub_inuse
STAMP="$PFM_FENCE_STAMP_DIR/cache-budget.stamp"
MARK="$PFM_FENCE_STAMP_DIR/pfm-dev-gocache.over-budget"

# shellcheck source=/dev/null
. "$HK"

fresh() {
  rm -rf "$PFM_FENCE_STAMP_DIR" "$STUB_DIR" "$STUB_DOCKER_LOG"
  mkdir -p "$PFM_FENCE_STAMP_DIR" "$STUB_DIR"; : >"$STUB_DOCKER_LOG"
}
logged() { grep -qxF -- "$1" "$STUB_DOCKER_LOG"; }
warned() { grep -q "^WARN fence housekeeping: $1 failed: " "$T/err"; }
nowarn() { ! grep -q '^WARN' "$T/err"; }
hk() { fence_housekeeping "$@" >"$T/out" 2>"$T/err"; }
hk_run() { fence_housekeeping_after_run >"$T/out" 2>"$T/err"; }
iso_ago() { date -u -d "$1 seconds ago" +%Y-%m-%dT%H:%M:%S.123456789Z; }

# 1 — containers: only labelled listings feed a removal; exited go, running past
#     the age limit are forced out, younger ones and unparsable dates stay
fresh; touch "$STAMP"
printf 'e1\ne2\n' >"$STUB_DIR/exited"; printf 'c1\nc2\nc3\n' >"$STUB_DIR/running"
printf '/old-shell %s\n/young-run %s\n/odd garbage\n' "$(iso_ago $((7 * 3600)))" "$(iso_ago 600)" >"$STUB_DIR/created"
hk
if logged 'ps -a -q --filter label=pfm.fence=1 --filter status=exited' && logged 'ps -q --filter label=pfm.fence=1' &&
  logged 'rm e1 e2' && logged 'rm -f old-shell' && ! grep -q 'young-run\|odd' <<<"$(grep '^rm' "$STUB_DOCKER_LOG")" &&
  grep -q 'removed old-shell' "$T/err" && warned containers && grep -q "odd" "$T/err"; then
  ok "containers: labelled exited removed, labelled running > 6h forced out, younger and unparsable kept"
else bad "containers" "$(cat "$STUB_DOCKER_LOG")" "$(cat "$T/err")"; fi

# 2 — an invalid age limit warns and falls back to 6 hours; a running container
#     labelled pfm.fence.long-lived=1 (the shared fence container)
#     is never age-reaped, however old
fresh; touch "$STAMP"; printf 'c1\nc2\n' >"$STUB_DIR/running"
printf '/mid %s\n/shell %s 1\n' "$(iso_ago $((5 * 3600)))" "$(iso_ago $((30 * 3600)))" >"$STUB_DIR/created"
PFM_FENCE_CONTAINER_MAX_HOURS=6h hk; invalid_rc=$?
if [[ $invalid_rc != 0 ]] && grep -q "PFM_FENCE_CONTAINER_MAX_HOURS" "$T/err" && [[ ! -s "$STUB_DOCKER_LOG" ]]; then
  ok "containers: PFM_FENCE_CONTAINER_MAX_HOURS=6h is refused before cleanup"
else bad "containers max hours" "$(cat "$T/err")" "$(cat "$STUB_DOCKER_LOG")"; fi

# 3 — images: dangling images labelled pfm.fence=1 only, never -a; a concurrent
#     prune is not a WARN, any other failure is
fresh; touch "$STAMP"; hk
r1=0; logged 'image prune -f --filter label=pfm.fence=1' && ! grep -q 'image prune.* -a' "$STUB_DOCKER_LOG" && nowarn && r1=1
fresh; touch "$STAMP"; STUB_PRUNE=busy hk; r2=0; nowarn && r2=1
fresh; touch "$STAMP"; STUB_PRUNE=fail hk; r3=0; warned images && grep -q 'prune boom' "$T/err" && r3=1
if [ "$r1$r2$r3" = 111 ]; then ok "images: prune filters label=pfm.fence=1; a concurrent prune is silent, a failure warns"
else bad "images" "scoped=$r1 busy-silent=$r2 fail-warns=$r3" "$(cat "$T/err")"; fi

# 5 — legacy volumes: compose-prefixed caches; similar names and the host's
#     other stacks stay untouched.
fresh; touch "$STAMP"
printf '%s\n' fence_pfm-dev-gocache infra_pfm-dev-lintcache fence_pfm-dev-gomod pfm-dev-gocache pfm-dev-gomod \
  acme_pgdata shop_db tracing_clickhouse notes_data 3f2a9c0e1b7d4a5f8e6c2d1b0a9f8e7d6c5b4a3f2e1d0c9b8a7f6e5d4c3b2a1f \
  myfence_pfm-dev-gocache fence_pfm-devx fence_other >"$STUB_DIR/volumes"
printf '%s\n' fence_pfm-dev-gomod >"$STUB_DIR/inuse"
hk
if [ "$(grep '^volume rm ' "$STUB_DOCKER_LOG" | sort)" = "$(printf 'volume rm %s\n' fence_pfm-dev-gocache fence_pfm-dev-gomod infra_pfm-dev-lintcache | sort)" ] &&
  grep -q 'removed legacy volume fence_pfm-dev-gocache' "$T/err" &&
  grep -q 'removed legacy volume infra_pfm-dev-lintcache' "$T/err" &&
  grep -q 'kept legacy volume fence_pfm-dev-gomod — a container still uses it' "$T/err" && nowarn; then
  ok "legacy volumes: compose-prefixed caches swept, mounted cache kept, similar names untouched"
else bad "legacy volumes" "$(grep '^volume' "$STUB_DOCKER_LOG")" "$(cat "$T/err")"; fi
: >"$STUB_DOCKER_LOG"; : >"$STUB_DIR/inuse"
printf '%s\n' fence_pfm-dev-gomod >"$STUB_DIR/volumes"
hk
if logged 'volume rm fence_pfm-dev-gomod' &&
  grep -q 'removed legacy volume fence_pfm-dev-gomod' "$T/err" && nowarn; then
  ok "legacy volumes: a mounted cache is retried and removed after its container releases it"
else bad "legacy volume retry" "$(grep '^volume' "$STUB_DOCKER_LOG")" "$(cat "$T/err")"; fi

# 6 — budget: over → the volume is removed (no file walk, no alpine), day stamped, an older mark cleared
fresh; touch "$MARK"; STUB_MB=250 hk
if logged 'volume rm pfm-dev-gocache' && [ -f "$STAMP" ] && [ ! -e "$MARK" ] && grep -q '250 MB > 100 MB' "$T/err" &&
  ! grep -q 'alpine\|find \|^run ' "$STUB_DOCKER_LOG" && nowarn; then
  ok "budget: over budget removes pfm-dev-gocache and stamps the day"
else bad "budget over" "$(cat "$STUB_DOCKER_LOG")" "$(cat "$T/err")"; fi

# 7 — budget: under → kept, day stamped
fresh; STUB_MB=40 hk
if ! grep -q '^volume rm pfm-dev-gocache' "$STUB_DOCKER_LOG" && [ -f "$STAMP" ] && nowarn; then ok "budget: under budget keeps the cache and stamps the day"
else bad "budget under" "$(cat "$STUB_DOCKER_LOG")" "$(cat "$T/err")"; fi

# 8 — budget: over but mounted → the daemon's refusal is a WARN naming size and reason, no stamp,
#     and the volume is marked for the next container start
fresh; printf 'pfm-dev-gocache\n' >"$STUB_DIR/inuse"; STUB_MB=250 hk
if warned cache-budget && grep -q '250 MB' "$T/err" && grep -q 'in use' "$T/err" && [ ! -f "$STAMP" ] && [ -f "$MARK" ]; then
  ok "budget: a mounted over-budget cache warns with its size and reason, is marked and retried"
else bad "budget mounted" "$(cat "$T/err")" "$(ls "$PFM_FENCE_STAMP_DIR")"; fi

# 8c — budget: a mounted gocache or lintcache is trimmed in place (budget 100 MB); an unfinished trim,
#      a failed one and a missing image keep the WARN and the mark; gomod is only marked
fresh; touch "$MARK"; printf 'pfm-dev-gocache\n' >"$STUB_DIR/inuse"; echo img1 >"$STUB_DIR/fenceimg"; STUB_MB=250 STUB_MB_AFTER=80 hk; r1=0
grep -q -- '--network none --label pfm.fence=1 .*-v pfm-dev-gocache:/c' "$STUB_DOCKER_LOG" && [ ! -e "$MARK" ] && [ -f "$STAMP" ] && nowarn &&
  grep -qxF 'fence housekeeping: trimmed pfm-dev-gocache in place, 250 MB -> 80 MB (budget 100 MB): a running fence container holds it' "$T/err" && r1=1
fresh; printf 'pfm-dev-gocache\n' >"$STUB_DIR/inuse"; echo img1 >"$STUB_DIR/fenceimg"; STUB_MB=250 STUB_MB_AFTER=130 hk; r2=0
warned cache-budget && grep -q 'trim in place left 130' "$T/err" && [ -f "$MARK" ] && [ ! -f "$STAMP" ] && r2=1
fresh; printf 'pfm-dev-gocache\n' >"$STUB_DIR/inuse"; echo img1 >"$STUB_DIR/fenceimg"; STUB_MB=250 STUB_TRIM=fail hk; r3=0
warned cache-budget && grep -q 'trim boom' "$T/err" && [ -f "$MARK" ] && [ ! -f "$STAMP" ] && r3=1
fresh; printf 'pfm-dev-gocache\n' >"$STUB_DIR/inuse"; STUB_MB=250 hk; r4=0
warned cache-budget && grep -q 'no local fence image' "$T/err" && [ -f "$MARK" ] && ! grep -q -- '--entrypoint bash' "$STUB_DOCKER_LOG" && r4=1
fresh; printf 'pfm-dev-gomod\n' >"$STUB_DIR/inuse"; echo img1 >"$STUB_DIR/fenceimg"; STUB_MB=40 STUB_GOMOD_MB=4500 hk; r5=0
warned cache-budget && [ -f "$PFM_FENCE_STAMP_DIR/pfm-dev-gomod.over-budget" ] && ! grep -q -- '--entrypoint bash' "$STUB_DOCKER_LOG" && r5=1
if [ "$r1$r2$r3$r4$r5" = 11111 ]; then ok "budget: a mounted gocache is trimmed in place and unmarked; a short, failed or imageless trim and a mounted gomod keep the WARN and the mark"
else bad "budget trim" "ok=$r1 short=$r2 fail=$r3 noimg=$r4 gomod=$r5" "$(cat "$STUB_DOCKER_LOG")" "$(cat "$T/err")"; fi

# 8d — budget: the trim deletes by the mtime at the deletion, never the listing's: a file a build touches
#      between the two (the sort stand-in does it) stays, and so does one 90 minutes old, which Go may
#      have used without moving its mtime
fresh; printf 'pfm-dev-gocache\n' >"$STUB_DIR/inuse"; echo img1 >"$STUB_DIR/fenceimg"
mkdir -p "$STUB_DIR/cache/af" "$STUB_DIR/trimbin"
echo x >"$STUB_DIR/cache/af/old-d"; echo x >"$STUB_DIR/cache/af/used-d"; echo x >"$STUB_DIR/cache/af/recent-d"
touch -d '5 hours ago' "$STUB_DIR/cache/af/old-d" "$STUB_DIR/cache/af/used-d"; touch -d '90 minutes ago' "$STUB_DIR/cache/af/recent-d"
printf '#!/usr/bin/env bash\ntouch "%s"\nexec %s "$@"\n' "$STUB_DIR/cache/af/used-d" "$(command -v sort)" >"$STUB_DIR/trimbin/sort"
chmod +x "$STUB_DIR/trimbin/sort"
STUB_CACHE="$STUB_DIR/cache" STUB_MB=250 STUB_MB_AFTER=80 hk
left="$(cd "$STUB_DIR/cache/af" && printf '%s ' *)"
if [ "$left" = 'recent-d used-d ' ] && nowarn; then ok "budget: a trim beside a running build keeps what the build touched after the listing"
else bad "budget trim beside a build" "left=$left" "$(cat "$T/err")"; fi

# 8b — fence_cache_budget_pending, the container start's half: a marked volume nothing mounts
#      is removed and unmarked; a still-mounted one stays marked with a WARN; a gone one is
#      unmarked quietly; no mark, no docker call
pend() { fence_cache_budget_pending >"$T/out" 2>"$T/err"; }
fresh; touch "$MARK"; pend; r1=0
logged 'volume rm pfm-dev-gocache' && [ ! -e "$MARK" ] && grep -q 'removed pfm-dev-gocache' "$T/err" && nowarn && r1=1
fresh; touch "$MARK"; printf 'pfm-dev-gocache\n' >"$STUB_DIR/inuse"; pend; r2=0
[ -f "$MARK" ] && warned cache-budget && grep -q 'in use' "$T/err" && r2=1
fresh; touch "$MARK"; STUB_VOLUME=0 pend; r3=0; [ ! -e "$MARK" ] && nowarn && r3=1
fresh; pend; r4=0; [ ! -s "$STUB_DOCKER_LOG" ] && nowarn && r4=1
if [ "$r1$r2$r3$r4" = 1111 ]; then ok "budget: a container start removes a marked cache nothing mounts, keeps a mounted one marked, drops a gone one's mark"
else bad "budget pending" "free=$r1 mounted=$r2 gone=$r3 none=$r4" "$(cat "$STUB_DOCKER_LOG")" "$(cat "$T/err")"; fi

# 9 — budget: a fresh stamp skips the sizing entirely
fresh; touch "$STAMP"; STUB_MB=250 hk
if ! grep -q '^system df\|^volume inspect pfm-dev-gocache\|^volume rm pfm-dev-gocache' "$STUB_DOCKER_LOG"; then ok "budget: a fresh stamp skips the check"
else bad "budget stamp" "$(cat "$STUB_DOCKER_LOG")"; fi

# 9b — budget: the stamp is fresh for PFM_FENCE_BUDGET_MINUTES (default 120), not a day
fresh; touch -d "3 hours ago" "$STAMP"; STUB_MB=250 hk; r1=0; logged 'volume rm pfm-dev-gocache' && r1=1
fresh; touch -d "1 hour ago" "$STAMP"; STUB_MB=250 hk; r2=0; logged 'volume rm pfm-dev-gocache' || r2=1
fresh; touch -d "1 hour ago" "$STAMP"; PFM_FENCE_BUDGET_MINUTES=30 STUB_MB=250 hk; r3=0; logged 'volume rm pfm-dev-gocache' && r3=1
fresh; touch -d "3 hours ago" "$STAMP"; PFM_FENCE_BUDGET_MINUTES=2h STUB_MB=250 hk; invalid_rc=$?
r4=0; [[ $invalid_rc != 0 ]] && grep -q 'PFM_FENCE_BUDGET_MINUTES' "$T/err" && [[ ! -s "$STUB_DOCKER_LOG" ]] && r4=1
if [ "$r1$r2$r3$r4" = 1111 ]; then ok "budget: a 3 h old stamp re-sizes, a 1 h old one skips, PFM_FENCE_BUDGET_MINUTES overrides, an invalid one refuses all cleanup"
else bad "budget cadence" "3h=$r1 1h-skip=$r2 override=$r3 invalid=$r4" "$(cat "$STUB_DOCKER_LOG")" "$(cat "$T/err")"; fi

# 10 — budget: an unmeasurable size (df fails, or reports nothing) warns, never passes, no stamp
fresh; STUB_DF=fail STUB_MB=250 hk; r1=0; warned cache-budget && [ ! -f "$STAMP" ] && r1=1
fresh; STUB_MB='' hk; r2=0; warned cache-budget && [ ! -f "$STAMP" ] && r2=1
if [ "$r1$r2" = 11 ]; then ok "budget: an unmeasurable size warns and leaves no stamp"
else bad "budget unmeasurable" "df-fails=$r1 no-row=$r2" "$(cat "$T/err")"; fi

# 11 — budget: no volume yet → nothing sized, nothing removed, no WARN
fresh; STUB_VOLUME=0 STUB_MB=250 hk
if ! grep -q '^system df\|^volume rm pfm-dev-gocache' "$STUB_DOCKER_LOG" && nowarn; then ok "budget: an absent volume is a no-op"
else bad "budget absent" "$(cat "$STUB_DOCKER_LOG")" "$(cat "$T/err")"; fi

# 12 — budget: an invalid PFM_FENCE_GOCACHE_MB refuses all cleanup
fresh; PFM_FENCE_GOCACHE_MB=15G STUB_MB=250 hk; invalid_rc=$?
if [[ $invalid_rc != 0 ]] && grep -q 'PFM_FENCE_GOCACHE_MB' "$T/err" && [[ ! -s "$STUB_DOCKER_LOG" ]]; then
  ok "budget: PFM_FENCE_GOCACHE_MB=15G is refused without sizing or removal"
else bad "budget invalid" "$(cat "$T/err")" "$(cat "$STUB_DOCKER_LOG")"; fi

# 13 — F1: under the caller's set -euo pipefail, a failing size probe, a dead
#      daemon and an unwritable stamp dir each WARN and the caller survives
survives() { # label env… — runs housekeeping in a set -euo pipefail caller
  local label="$1" rc; shift
  fresh
  env "$@" bash -c 'set -euo pipefail; . "$1"; fence_housekeeping; echo SURVIVED' _ "$HK" >"$T/out" 2>"$T/err"
  rc=$?
  if [ "$rc" -eq 0 ] && [ "$(cat "$T/out")" = SURVIVED ] && grep -q '^WARN fence housekeeping: [a-z-]* failed: ' "$T/err"; then
    ok "set -euo pipefail caller survives: $label"
  else bad "set -euo pipefail caller survives: $label" "rc=$rc stdout=[$(cat "$T/out")]" "$(cat "$T/err")"; fi
}
survives "a failing size probe" STUB_DF=fail STUB_MB=250
survives "a dead docker daemon" STUB_DOWN=1
: >"$T/afile"
survives "an unwritable stamp dir" STUB_MB=40 PFM_FENCE_STAMP_DIR="$T/afile/sub"

# 14 — the stamp lives in /tmp/{project}/fence/, {project} = the main checkout's
#      name minus a leading dot, from the checkout and from a linked worktree
fresh; rm -rf "/tmp/$FXNAME"
env -u PFM_FENCE_STAMP_DIR -u PFM_FENCE_PROJECT_TMP STUB_MB=40 bash -c '. "$1"; fence_housekeeping' _ "$HK" 2>"$T/err"
r1=0; [ -f "/tmp/$FXNAME/fence/cache-budget.stamp" ] && r1=1
rm -rf "/tmp/$FXNAME" "/tmp/hkwt-$$"
env -u PFM_FENCE_STAMP_DIR -u PFM_FENCE_PROJECT_TMP STUB_MB=40 bash -c '. "$1"; fence_housekeeping' _ "$SECOND/infra/fence/housekeeping.sh" 2>>"$T/err"
r2=0; [ -f "/tmp/$FXNAME/fence/cache-budget.stamp" ] && [ ! -e "/tmp/hkwt-$$/fence" ] && r2=1
rm -rf "/tmp/$FXNAME" "/tmp/hkwt-$$"
if [ "$r1$r2" = 11 ]; then ok "stamp: /tmp/{project}/fence/ from the checkout and from a linked worktree"
else bad "stamp home" "checkout=$r1 worktree=$r2" "$(cat "$T/err")"; fi

# 15 — fence_volumes_ensure: one inspect when all three exist, a create each when
#      not, and a dead daemon never fails a set -euo pipefail caller
fresh; fence_volumes_ensure 2>"$T/err"
r1=0; logged 'volume inspect pfm-dev-gocache pfm-dev-gomod pfm-dev-lintcache' && ! grep -q '^volume create' "$STUB_DOCKER_LOG" && r1=1
fresh; STUB_VOLUME=0 fence_volumes_ensure 2>"$T/err"
r2=0; logged 'volume create pfm-dev-gocache' && logged 'volume create pfm-dev-gomod' && logged 'volume create pfm-dev-lintcache' && r2=1
fresh; STUB_DOWN=1 bash -c 'set -euo pipefail; . "$1"; fence_volumes_ensure; echo SURVIVED' _ "$HK" >"$T/out" 2>"$T/err"
r3=0; [ "$(cat "$T/out")" = SURVIVED ] && warned volumes && r3=1
if [ "$r1$r2$r3" = 111 ]; then ok "volumes: ensured with one inspect, created when absent, a dead daemon warns"
else bad "volumes ensure" "present=$r1 absent=$r2 down=$r3" "$(cat "$STUB_DOCKER_LOG")" "$(cat "$T/err")"; fi

# 16 — contract: compose's caches are external and bare-named, its service is
#      labelled, and the Dockerfile's base stage labels every fence image
if python3 - "$FENCE/docker-compose.yml" <<'PY' 2>"$T/err"; then
import sys, yaml
c = yaml.safe_load(open(sys.argv[1]))
vols = c["volumes"]
assert sorted(vols) == ["pfm-dev-gocache", "pfm-dev-gomod", "pfm-dev-lintcache"], vols
for k, v in vols.items():
    assert v.get("external") is True and v.get("name") == k, (k, v)
assert str(c["services"]["pfm-dev"]["labels"]["pfm.fence"]) == "1", c["services"]["pfm-dev"].get("labels")
assert "labels" not in c["services"]["pfm-sim"] and c["services"]["pfm-sim"]["extends"]["service"] == "pfm-dev"
assert "pfm-dev-lintcache:/root/.cache/golangci-lint" in c["services"]["pfm-dev"]["volumes"]
PY
  ok "compose: three external bare-named caches, including shared lint cache"
else bad "compose contract" "$(cat "$T/err")"; fi
if awk '/^FROM .* AS pfm-base/ { b = 1; next } /^FROM / { b = 0 } b && /^LABEL pfm\.fence=1$/ { f = 1 } END { exit !f }' "$FENCE/pfm-dev.Dockerfile"; then
  ok "Dockerfile: LABEL pfm.fence=1 in the base stage, so every builder's image carries it"
else bad "Dockerfile label" "$(grep -n 'LABEL\|^FROM' "$FENCE/pfm-dev.Dockerfile")"; fi
# The plugins' scripts/gate.sh run shellcheck pinned to one release: the base stage installs that release, checksum-verified, or every plugin gate that lints shell goes red in the fence.
sc_image=$(sed -n 's/^SHELLCHECK_VERSION=//p' "$FENCE/pinned-tools.sh")
sc_gate="$FENCE/../../plugins/gpt-gateway/scripts/gate.sh"
if [ -f "$sc_gate" ]; then sc_pin=$(sed -n 's/^SHELLCHECK_VERSION=//p' "$sc_gate"); sc_from="gpt-gateway's pin"; else sc_pin=$sc_image; sc_from="gpt-gateway not checked out, its pin not compared"; fi
if [ -n "$sc_image" ] && [ "$sc_image" = "$sc_pin" ] && awk '/^FROM .* AS pfm-base/ { b = 1; next } /^FROM / { b = 0 } b && /pinned-tools\.sh \/usr\/local .*shellcheck/ { i = 1 } END { exit !i }' "$FENCE/pfm-dev.Dockerfile"; then
  ok "Dockerfile: the base stage installs shellcheck $sc_image through pinned-tools.sh, checksum-verified ($sc_from)"
else bad "Dockerfile shellcheck" "$(grep -n 'pinned-tools\|shellcheck' "$FENCE/pfm-dev.Dockerfile")"; fi

# 17 — checkouts: only sim volumes recorded by this clone can be removed.
#      A mounted volume retains its ledger row for the next run.
SIM_GONE="$T/hksimgone-$$"; SIM_BUSY="$T/hksimbusy-$$"
git -C "$FX" worktree add -q "$SIM_GONE" 2>/dev/null
git -C "$FX" worktree add -q "$SIM_BUSY" 2>/dev/null
FXK="$(fence_sim_volume "$FX")"; SK="$(fence_sim_volume "$SECOND")"
GONEK="$(fence_sim_volume "$SIM_GONE")"; BUSYK="$(fence_sim_volume "$SIM_BUSY")"
GONEROW="$SIM_GONE"$'\t'"$(_fence_hk_scratch_root "$SIM_GONE")"$'\t'"$GONEK"
BUSYROW="$SIM_BUSY"$'\t'"$(_fence_hk_scratch_root "$SIM_BUSY")"$'\t'"$BUSYK"
fresh; touch "$STAMP"
printf '%s\n' "$FXK" "$SK" "$GONEK" "$BUSYK" >"$STUB_DIR/volumes"; hk
if grep -qxF "$GONEROW" "$PFM_FENCE_STAMP_DIR/checkouts" && grep -qxF "$BUSYROW" "$PFM_FENCE_STAMP_DIR/checkouts" &&
  ! grep -q '^volume rm' "$STUB_DOCKER_LOG" && nowarn; then
  ok "checkouts: live checkout paths, scratch roots and sim volumes are recorded together"
else bad "checkouts record ownership" "$(cat "$PFM_FENCE_STAMP_DIR/checkouts")" "$(cat "$T/err")"; fi
cp "$PFM_FENCE_STAMP_DIR/checkouts" "$T/sim-ledger"
git -C "$FX" worktree remove --force "$SIM_GONE"
git -C "$FX" worktree remove --force "$SIM_BUSY"
fresh; touch "$STAMP"; cp "$T/sim-ledger" "$PFM_FENCE_STAMP_DIR/checkouts"
printf '%s\n' "$FXK" "$SK" "$GONEK" "$BUSYK" pfm-sim-harvest-other-clone-123 acme_pgdata pfm-dev-gomod >"$STUB_DIR/volumes"
printf '%s\n' "$BUSYK" >"$STUB_DIR/inuse"; hk
if ! logged 'volume rm pfm-sim-harvest-other-clone-123' &&
  [ "$(grep '^volume rm ' "$STUB_DOCKER_LOG" | sort | tr '\n' ' ')" = "$(printf 'volume rm %s\n' "$GONEK" "$BUSYK" | sort | tr '\n' ' ')" ] &&
  grep -q "removed $GONEK — its checkout is gone" "$T/err" && grep -q "kept $BUSYK" "$T/err" && nowarn; then
  ok "checkouts: another clone's unrecorded sim volume stays; a recorded gone volume goes; a mounted one stays"
else bad "checkouts sim ownership" "$(grep '^volume' "$STUB_DOCKER_LOG")" "$(cat "$T/err")"; fi
if grep -qxF "$BUSYROW" "$PFM_FENCE_STAMP_DIR/checkouts" && ! grep -qxF "$GONEROW" "$PFM_FENCE_STAMP_DIR/checkouts"; then
  ok "checkouts: a mounted gone checkout's sim volume retains its ownership record"
else bad "checkouts sim retry ledger" "$(cat "$PFM_FENCE_STAMP_DIR/checkouts")"; fi
cp "$PFM_FENCE_STAMP_DIR/checkouts" "$T/sim-ledger"
fresh; touch "$STAMP"; cp "$T/sim-ledger" "$PFM_FENCE_STAMP_DIR/checkouts"
printf '%s\n' "$BUSYK" >"$STUB_DIR/volumes"; hk
if logged "volume rm $BUSYK" && ! grep -qxF "$BUSYROW" "$PFM_FENCE_STAMP_DIR/checkouts" && nowarn; then
  ok "checkouts: an unmounted recorded sim volume is retried and its completed row dropped"
else bad "checkouts sim retry" "$(cat "$T/err")"; fi

# 18 — checkouts: a gone checkout loses only stale timing/build
#      directories; young purpose directories, other content and unrecorded
#      roots stay. An empty root can be removed and its row retired.
THIRD="$T/hk3-$$"; R3="/tmp/hk3-$$"; STRAY="/tmp/hkstray-$$"
shtest_clean_also "$R3" "$STRAY"
git -C "$FX" worktree add -q "$THIRD" 2>/dev/null
V3="$(fence_sim_volume "$THIRD")"; ROW3="$THIRD"$'\t'"$R3"$'\t'"$V3"
fresh; touch "$STAMP"; mkdir -p "$R3/timing/run.x" "$STRAY/timing" "$PFM_FENCE_PROJECT_TMP/review"; hk
cp "$PFM_FENCE_STAMP_DIR/checkouts" "$T/scratch-ledger"
git -C "$FX" worktree remove --force "$THIRD"
printf 'another owner\n' >"$R3/keep"
mkdir -p "$R3/build"; : >"$R3/build/f"
find "$R3/build" "$STRAY" -exec touch -d '2 days ago' {} +
fresh; touch "$STAMP"; cp "$T/scratch-ledger" "$PFM_FENCE_STAMP_DIR/checkouts"; hk
if [ -d "$R3/timing/run.x" ] && [ "$(cat "$R3/keep" 2>/dev/null)" = 'another owner' ] &&
  [ -d "$STRAY/timing" ] && [ -d "$PFM_FENCE_PROJECT_TMP/review" ] && nowarn; then
  ok "checkouts: gone checkout keeps young timing and non-purpose content; an unrecorded root stays"
else bad "checkouts scratch preservation" "$(cat "$T/err")"; fi
if [ ! -e "$R3/build" ] &&
  grep -q "removed $R3/build, freed" "$T/err" &&
  grep -qxF "$ROW3" "$PFM_FENCE_STAMP_DIR/checkouts"; then
  ok "checkouts: only stale build is removed; a nonempty root retains its ledger row"
else bad "checkouts purpose cleanup" "$(cat "$T/err")"; fi
mkdir -p "$R3/timing/run.x"; printf 'another owner\n' >"$R3/keep"
find "$R3/timing" -exec touch -d '2 days ago' {} +
fresh; touch "$STAMP"; cp "$T/scratch-ledger" "$PFM_FENCE_STAMP_DIR/checkouts"; hk
if [ ! -e "$R3/timing" ] && [ -f "$R3/keep" ] && grep -q "removed $R3/timing, freed" "$T/err" &&
  grep -qxF "$ROW3" "$PFM_FENCE_STAMP_DIR/checkouts" && nowarn; then
  ok "checkouts: stale timing is removed while non-purpose content and its ledger row stay"
else bad "checkouts stale timing" "$(cat "$T/err")"; fi
rm -f "$R3/keep"; mkdir -p "$R3"
fresh; touch "$STAMP"; cp "$T/scratch-ledger" "$PFM_FENCE_STAMP_DIR/checkouts"; hk
if [ ! -e "$R3" ] && ! grep -qxF "$ROW3" "$PFM_FENCE_STAMP_DIR/checkouts" && grep -q "removed $R3.*freed 0 MB" "$T/err" && nowarn; then
  ok "checkouts: an empty gone scratch root is removed and its completed ledger row dropped"
else bad "checkouts empty root" "$(cat "$T/err")"; fi
fresh; touch "$STAMP"; printf '%s\n' pfm-sim-harvest-other-clone-123 >"$STUB_DIR/volumes"; STUB_GIT_FAIL=1 hk
if ! grep -q '^volume rm' "$STUB_DOCKER_LOG" && warned checkouts && warned scratch; then
  ok "checkouts: a failed worktree listing removes nothing and warns"
else bad "checkouts listing failure" "$(cat "$T/err")"; fi
# 18b — checkouts: fence/shared/<name> of a gone worktree goes once a day old (its timing
#       ingested first, a failed ingest keeps it); live names, young dirs and
#       a failed listing keep theirs; .runs/<id> goes by the same age.
SH="$PFM_FENCE_STAMP_DIR/shared"; LIVEWT="$(basename "$SECOND")"; LEDGER="$T/ghist/$(basename "$FX" | sed 's/^\.//')/ledger.tsv"
export PFM_GATE_HISTORY_DIR="$T/ghist"
shared_fixture() {
  fresh; touch "$STAMP"
  mkdir -p "$SH/deadold/timing/run.1" "$SH/$LIVEWT/timing" "$SH/deadyoung/timing" "$SH/.runs/oldrun" "$SH/.runs/liverun"
  : >"$SH/deadold/key"; : >"$SH/$LIVEWT/key"; : >"$SH/.runs/oldrun/pid"
  find "$SH/deadold" "$SH/$LIVEWT" "$SH/.runs/oldrun" -exec touch -d '2 days ago' {} +
}
shared_fixture; hk
if [ ! -e "$SH/deadold" ] && grep -q "removed $SH/deadold, freed" "$T/err" && [ -f "$LEDGER" ] &&
  [ -d "$SH/$LIVEWT/timing" ] && [ -d "$SH/deadyoung/timing" ] && nowarn; then
  ok "checkouts: a gone worktree's old shared dir is ingested and removed; live and young ones stay"
else bad "checkouts shared dead" "$(cat "$T/err")"; fi
if [ ! -e "$SH/.runs/oldrun" ] && grep -q "removed $SH/.runs/oldrun, freed" "$T/err" && [ -d "$SH/.runs/liverun" ]; then
  ok "checkouts: an old .runs entry is removed, a young one kept"
else bad "checkouts shared runs" "$(cat "$T/err")"; fi
shared_fixture; PFM_GATE_HISTORY_DIR="$T/ghist-file"; : >"$PFM_GATE_HISTORY_DIR"; hk
if [ -d "$SH/deadold/timing/run.1" ] && warned checkouts && grep -q "kept $SH/deadold — gate-history ingest" "$T/err"; then
  ok "checkouts: a failed ingest keeps the gone worktree's shared dir and warns"
else bad "checkouts shared ingest failure" "$(cat "$T/err")"; fi
export PFM_GATE_HISTORY_DIR="$T/ghist"
shared_fixture; STUB_GIT_FAIL=1 hk
if [ -d "$SH/deadold" ] && [ -d "$SH/.runs/oldrun" ] && warned checkouts; then
  ok "checkouts: a failed worktree listing removes no shared dir"
else bad "checkouts shared listing failure" "$(cat "$T/err")"; fi
VICTIM="$T/victim"; DOTROOT="/tmp/.hkdot-$$"; mkdir -p "$VICTIM/keep" "$DOTROOT" "$R3/timing"
shtest_clean_also "$DOTROOT"
fresh; touch "$STAMP"
printf '%s\n' "$VICTIM" "$DOTROOT" "$R3" "$THIRD"$'\t'"$R3"$'\t'pfm-sim-harvest-other-clone-123 "$ROW3"$'\t'extra >"$PFM_FENCE_STAMP_DIR/checkouts"
printf '%s\n' pfm-sim-harvest-other-clone-123 >"$STUB_DIR/volumes"; hk
if [ -d "$VICTIM/keep" ] && [ -d "$DOTROOT" ] && [ -d "$R3/timing" ] && warned checkouts &&
  [ "$(grep -c 'ledger line.*dropped, nothing removed' "$T/err")" = 5 ] && ! grep -q '^volume rm' "$STUB_DOCKER_LOG" &&
  ! grep -qF "$R3" "$PFM_FENCE_STAMP_DIR/checkouts"; then
  ok "checkouts: malformed, legacy and mismatched ownership rows are dropped with WARN; no state is removed"
else bad "checkouts ledger validation" "$(cat "$T/err")" "$(cat "$PFM_FENCE_STAMP_DIR/checkouts")"; fi
rm -rf "$VICTIM" "$DOTROOT" "$R3" "$STRAY"

# 19 — scratch: an entry untouched for 7 days goes, a young one stays, a young
#      dir is walked one level; fence/ and tmp/tools are kept; a tree the host
#      cannot remove goes through a local fence image
old() { mkdir -p "$1"; : >"$1/f"; touch -d '10 days ago' "$1/f" "$1"; }
fresh; touch "$STAMP"; P="$PFM_FENCE_PROJECT_TMP"; rm -rf "$P" "$FX/tmp"
old "$P/oldpurpose"; mkdir -p "$P/young"; : >"$P/young/f"
old "$P/timing/run.old"; mkdir -p "$P/timing/run.new"; : >"$P/timing/run.new/f"
old "$P/fence"; old "$FX/tmp/tools"; old "$FX/tmp/qa-old"
hk
if [ ! -e "$P/oldpurpose" ] && [ ! -e "$P/timing/run.old" ] && [ ! -e "$FX/tmp/qa-old" ] &&
  [ -d "$P/young" ] && [ -d "$P/timing/run.new" ] && [ -d "$P/fence" ] && [ -d "$FX/tmp/tools" ] &&
  grep -q "removed $P/oldpurpose, freed [0-9]* MB" "$T/err" && nowarn; then
  ok "scratch: 7-day-old entries and runs removed with their size; young entries, fence/ and tmp/tools kept"
else bad "scratch age" "$(cd "$T" && find ptmp "$FX/tmp" 2>/dev/null | head -20)" "$(cat "$T/err")"; fi
fresh; touch "$STAMP"; old "$P/rootowned"
cat >"$BIN/rm" <<'EOF'
#!/usr/bin/env bash
case "$*" in *rootowned*) echo "rm: cannot remove 'rootowned/f': Permission denied" >&2; exit 1 ;; esac
exec /bin/rm "$@"
EOF
chmod +x "$BIN/rm"; hash -r; printf 'img1\n' >"$STUB_DIR/fenceimg"; hk
r1=0; [ ! -e "$P/rootowned" ] && grep -q -- '--entrypoint rm img1 -rf -- /reap/rootowned' "$STUB_DOCKER_LOG" && nowarn && r1=1
fresh; touch "$STAMP"; old "$P/rootowned"; hk
r2=0; [ -d "$P/rootowned" ] && warned scratch && grep -q 'no local fence image' "$T/err" && r2=1
/bin/rm -f "$BIN/rm"; hash -r; /bin/rm -rf "$P/rootowned"
REALFIND="$(command -v find)"; fresh; touch "$STAMP"; old "$P/unreadable"
printf '#!/usr/bin/env bash\ncase "$1" in *unreadable*) echo "find: $1/sub: Permission denied" >&2; exit 1 ;; esac\nexec %s "$@"\n' "$REALFIND" >"$BIN/find"
chmod +x "$BIN/find"; hash -r; hk
r3=0; [ -d "$P/unreadable" ] && warned scratch && grep -q "$P/unreadable" "$T/err" && r3=1
/bin/rm -f "$BIN/find"; hash -r; /bin/rm -rf "$P/unreadable"
if [ "$r1$r2$r3" = 111 ]; then ok "scratch: a root-owned tree goes through a local fence image; with none it is kept and warns; one find cannot read whole is kept and warns"
else bad "scratch root-owned" "via-image=$r1 no-image-warns=$r2 unreadable-kept=$r3" "$(cat "$STUB_DOCKER_LOG")" "$(cat "$T/err")"; fi

# 20 — build cache: at most daily, last-use age 168 h, then at most 4000 MB by default; a
#      concurrent prune is silent, a failure of either warns and leaves no stamp
BSTAMP="$PFM_FENCE_STAMP_DIR/build-cache.stamp"
fresh; touch "$STAMP"; hk
r1=0; logged 'builder prune -f --filter until=168h' && [ -f "$BSTAMP" ] && grep -q 'removed build cache unused for 168h — 1.5GB' "$T/err" && nowarn && r1=1
logged 'builder prune -f --max-used-space 4000MB' && grep -q 'removed build cache over 4000 MB — 2.5GB' "$T/err" || r1=0
hk; r2=0; [ "$(grep -c '^builder prune' "$STUB_DOCKER_LOG")" = 2 ] && r2=1
fresh; touch "$STAMP"; STUB_BUILDER=fail hk; r3=0; warned build-cache && [ ! -f "$BSTAMP" ] && r3=1
fresh; touch "$STAMP"; STUB_BUILDER=busy hk; r4=0; nowarn && r4=1
fresh; touch "$STAMP"; PFM_FENCE_BUILDCACHE_HOURS=1w hk; invalid_rc=$?; r5=0; [[ $invalid_rc != 0 ]] && grep -q PFM_FENCE_BUILDCACHE_HOURS "$T/err" && [[ ! -s "$STUB_DOCKER_LOG" ]] && r5=1
fresh; touch "$STAMP"; STUB_BUILDER=capfail hk; r6=0; warned build-cache && [ ! -f "$BSTAMP" ] && r6=1
fresh; touch "$STAMP"; PFM_FENCE_BUILDCACHE_MB=900 hk; r7=0; logged 'builder prune -f --max-used-space 900MB' && r7=1
fresh; touch "$STAMP"; PFM_FENCE_BUILDCACHE_MB=4GB hk; invalid_rc=$?; r8=0; [[ $invalid_rc != 0 ]] && grep -q PFM_FENCE_BUILDCACHE_MB "$T/err" && [[ ! -s "$STUB_DOCKER_LOG" ]] && r8=1
if [ "$r1$r2$r3$r4$r5$r6$r7$r8" = 11111111 ]; then ok "build cache: daily prune of cache unused for 168h, then down to 4000 MB; busy silent, either failure warns unstamped, invalid values refuse cleanup"
else bad "build cache" "prune=$r1 daily=$r2 fail=$r3 busy=$r4 invalid=$r5 cap-fail=$r6 cap-override=$r7 cap-invalid=$r8" "$(cat "$STUB_DOCKER_LOG")" "$(cat "$T/err")"; fi

# 21 — cache budget: every shared volume has one; gomod over its 4000 MB goes,
#      the journey Go cache over the shared gocache budget (100 MB here) goes,
#      gocache under it stays, from one df call
fresh; STUB_MB=40 STUB_GOMOD_MB=4500 STUB_JOURNEY_MB=150 hk
if logged 'volume rm pfm-dev-gomod' && logged 'volume rm pfm-journey-gocache' && ! grep -q '^volume rm pfm-dev-gocache' "$STUB_DOCKER_LOG" &&
  [ "$(grep -c '^system df' "$STUB_DOCKER_LOG")" = 1 ] && grep -q 'removed pfm-dev-gomod, 4500 MB > 4000 MB budget, freed 4500 MB' "$T/err" &&
  grep -q 'removed pfm-journey-gocache, 150 MB > 100 MB budget, freed 150 MB' "$T/err" && [ -f "$STAMP" ] && nowarn; then
  ok "cache budget: gomod over 4000 MB and journey gocache over 100 MB removed, gocache under budget kept, one sizing call"
else bad "cache budget all volumes" "$(cat "$STUB_DOCKER_LOG")" "$(cat "$T/err")"; fi

# 22 — the end of a run checks the growing caches, and only them: a cache a running container
#      holds is trimmed in place; one try per interval, whatever its outcome
TRIED="$PFM_FENCE_STAMP_DIR/cache-budget.tried"
fresh; printf 'pfm-dev-gocache\n' >"$STUB_DIR/inuse"; printf 'img1\n' >"$STUB_DIR/fenceimg"; STUB_MB=250 STUB_MB_AFTER=70 hk_run
r1=0; grep -q 'trimmed pfm-dev-gocache in place, 250 MB -> 70 MB' "$T/err" && grep -q '^builder prune' "$STUB_DOCKER_LOG" && [ -f "$STAMP" ] && nowarn && r1=1
r2=0; grep -q '^ps\|^rm\|^image prune\|^volume ls' "$STUB_DOCKER_LOG" || r2=1
: >"$STUB_DOCKER_LOG"; STUB_MB=250 hk_run; r3=0; [ ! -s "$STUB_DOCKER_LOG" ] && r3=1
fresh; STUB_DF=fail STUB_MB=250 hk_run; r4=0; warned cache-budget && [ ! -f "$STAMP" ] && r4=1
: >"$STUB_DOCKER_LOG"; STUB_MB=250 hk_run; [ ! -s "$STUB_DOCKER_LOG" ] || r4=0
touch -d '3 hours ago' "$TRIED"; STUB_MB=250 hk_run; r5=0; logged 'volume rm pfm-dev-gocache' && r5=1
fresh; STUB_DF=fail STUB_MB=250 hk; : >"$STUB_DOCKER_LOG"; STUB_MB=250 hk_run; r6=0; [ ! -s "$STUB_DOCKER_LOG" ] && r6=1
if [ "$r1$r2$r3$r4$r5$r6" = 111111 ]; then ok "run end: an over-budget cache in use is trimmed in place, no container or image touched; one try per interval, a failed one repeated after it"
else bad "run end" "trim=$r1 only-caches=$r2 fresh=$r3 failed-try-waits=$r4 retries=$r5 start-counts=$r6" "$(cat "$STUB_DOCKER_LOG")" "$(cat "$T/err")"; fi

shtest_end
