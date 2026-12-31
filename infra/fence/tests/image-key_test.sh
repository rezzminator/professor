#!/usr/bin/env bash
# Fixture-driven inputs-key tests. Docker is a sourced function, so these
# cases exercise the host library without starting an image or container.
set -uo pipefail

FENCE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
SUT="${IMAGE_KEY_SUT:-$FENCE/image-key.sh}"
SHTEST_TAG=fence-image-key-test
# shellcheck source=/dev/null
. "$FENCE/../../scripts/shtest.sh"
[ -f "$SUT" ] || { echo "image-key_test: no image-key.sh at $SUT" >&2; exit 2; }
# shellcheck source=/dev/null
. "$SUT"

compat_bash="${PFM_TEST_BASH32:-bash}"

CTX="$T/context"
COMPOSE="$T/docker-compose.yml"
printf 'services: {}\n' >"$COMPOSE"
reset_context() {
  rm -rf "$CTX"
  mkdir -p "$CTX/sub"
  printf 'FROM scratch\n' >"$CTX/pfm-dev.Dockerfile"
  printf 'first\n' >"$CTX/data"
  printf 'second\n' >"$CTX/other"
  chmod -x "$CTX/data"
  unset STUB_TARGET STUB_ARG STUB_REGISTRY STUB_UNKNOWN STUB_NO_IMAGE STUB_NO_CONTEXT STUB_CONFIG_FAIL STUB_IMAGE_FAIL DOCKER_DEFAULT_PLATFORM
}

docker() {
  case "$1 ${2:-}" in
    'compose -f')
      echo config >>"$T/config.calls"
      [ "${STUB_CONFIG_FAIL:-0}" = 0 ] || { echo 'fixture compose error' >&2; return 7; }
      local service="${@: -1}" target="${STUB_TARGET:-${@: -1}}"
      printf 'services:\n  %s:\n    build:\n' "$service"
      [ "${STUB_NO_CONTEXT:-0}" = 1 ] || printf '      context: %s\n' "$CTX"
      printf '      dockerfile: pfm-dev.Dockerfile\n      target: %s\n' "$target"
      [ -z "${STUB_ARG:-}" ] || printf '      args:\n        REVISION: %s\n' "$STUB_ARG"
      [ -z "${STUB_REGISTRY:-}" ] || printf '      args:\n        PFM_NPM_REGISTRY: %s\n' "$STUB_REGISTRY"
      printf '      labels:\n        pfm.fence.inputs: unkeyed\n'
      [ -z "${STUB_UNKNOWN:-}" ] || printf '      shm_size: 2gb\n'
      [ "${STUB_NO_IMAGE:-0}" = 1 ] || printf '    image: professor-%s\n' "$service" ;;
    'image inspect')
      [ "${STUB_IMAGE_FAIL:-0}" = 0 ] || { echo 'fixture image absent' >&2; return 1; }
      printf '%s\n' "${STUB_LABEL:-unkeyed}" ;;
  esac
}

reset_context
base="$(fence_image_key "$COMPOSE" pfm-dev)"
# Bash 3.2's command-substitution parser fails at runtime, even when `bash -n` passes.
export -f docker
compat_key="$(CTX="$CTX" "$compat_bash" -c 'source "$1"; fence_image_key "$2" pfm-dev' _ "$SUT" "$COMPOSE" 2>"$T/parser.err")"; parse_rc=$?
if [ "$parse_rc" = 0 ] && [ -n "$base" ] && [ "$compat_key" = "$base" ]; then
  ok "runtime parser with $compat_bash preserves the inputs key"
else bad "image-key runtime parser" "rc=$parse_rc key=$compat_key expected=$base" "$(cat "$T/parser.err")"; fi
export -n -f docker
STUB_LABEL="$base"
fence_image_prepare "$COMPOSE" pfm-dev 2>"$T/current.err"; rc=$?
if [ "$rc" -eq 0 ] && [ "$PFM_DEV_INPUTS_KEY" = "$base" ] && [ "${#FENCE_IMAGE_BUILD[@]}" -eq 0 ] &&
  grep -qx "fence image: professor-pfm-dev current (inputs ${base:0:12})" "$T/current.err"; then
  ok "current image exports its key"
else bad "current image" "rc=$rc" "$(cat "$T/current.err")"; fi

check_change() { # one manifest input changes while the old label stays put
  local scenario="$1" old new service=pfm-dev
  reset_context
  old="$(fence_image_key "$COMPOSE" pfm-dev)"
  case "$scenario" in
    file) printf 'changed\n' >"$CTX/data" ;;
    added) printf 'new\n' >"$CTX/sub/new" ;;
    executable) chmod +x "$CTX/data" ;;
    symlink) ln -s data "$CTX/link"; old="$(fence_image_key "$COMPOSE" pfm-dev)"; rm "$CTX/link"; ln -s other "$CTX/link" ;;
    dockerfile) printf 'FROM scratch\nRUN true\n' >"$CTX/pfm-dev.Dockerfile" ;;
    target) STUB_TARGET=pfm-sim ;;
    arg) STUB_ARG=new ;;
    registry) STUB_REGISTRY=https://npm.example.invalid ;;
    platform) DOCKER_DEFAULT_PLATFORM=linux/amd64 ;;
  esac
  new="$(fence_image_key "$COMPOSE" "$service")"
  STUB_LABEL="$old"
  fence_image_prepare "$COMPOSE" "$service" 2>"$T/$scenario.err"; rc=$?
  if [ "$rc" -eq 0 ] && [ "$new" != "$old" ] && [ "$PFM_DEV_INPUTS_KEY" = "$new" ] &&
    [ "${FENCE_IMAGE_BUILD[0]:-}" = --build ] &&
    grep -qx "fence image: professor-$service rebuilds — inputs ${old:0:12} -> ${new:0:12}" "$T/$scenario.err"; then
    ok "$scenario changes the inputs key and rebuilds"
  else bad "$scenario key" "rc=$rc old=$old new=$new" "$(cat "$T/$scenario.err")"; fi
}

for scenario in file added executable symlink dockerfile target arg registry platform; do check_change "$scenario"; done

# With a memo directory, the compose call is spared only while every input it was made from is the same: each
# change below gives the key the derivation without a memo gives, never the remembered one.
MEMO="$T/memo"; mkdir -p "$MEMO"
memo_key() { FENCE_IMAGE_MEMO_DIR="$MEMO" fence_image_key "$COMPOSE" pfm-dev; } # its compose calls: $T/config.calls
same_key() { # same_key <what> <memo's key> <compose calls wanted>: the memoised key against a fresh derivation
  local calls fresh; calls="$(wc -l <"$T/config.calls" | tr -d ' ')"; fresh="$(fence_image_key "$COMPOSE" pfm-dev)"
  if [ "$2" = "$fresh" ] && [ -n "$fresh" ] && [ "$calls" = "$3" ]; then ok "$1"; else bad "$1" "memo=$2 fresh=$fresh compose calls=$calls (want $3)"; fi
}
again() { local got; : >"$T/config.calls"; got="$(memo_key)"; same_key "$1" "$got" "$2"; } # again <what> <compose calls wanted>
reset_context; export PFM_T_ARG=
printf 'services: {}\n# $${PFM_T_ESCAPED} ${PFM_T_ARG:-} ${PFM_T_NEST:-$PFM_T_INNER}\n' >"$COMPOSE"
again 'the first derivation asks compose and writes the memo' 1
again 'the same inputs are remembered: no compose call' 0
printf 'changed\n' >"$CTX/data"; again 'a changed context file misses the memo' 1; again 'and is remembered anew' 0
chmod +x "$CTX/data"; again 'a changed mode misses the memo' 1
printf 'new\n' >"$CTX/sub/new"; again 'an added file misses the memo' 1
rm "$CTX/sub/new"; again 'a removed file misses the memo' 1
ln -s data "$CTX/link"; again 'an added symlink misses the memo' 1
rm "$CTX/link"; ln -s other "$CTX/link"; again 'a symlink pointed elsewhere misses the memo' 1
printf '# edited\n' >>"$COMPOSE"; again 'an edited compose file misses the memo' 1
cp "$COMPOSE" "$T/compose.kept"; printf '# inline: { file: base.yml }\n' >>"$COMPOSE"
again 'an inline file: reference asks compose' 1; again 'every time' 1
cp "$T/compose.kept" "$COMPOSE"; again 'and without it the memo still holds' 0
printf 'PFM_T_DOTENV=1\n' >"$T/.env"; again 'a new .env beside it misses the memo' 1
printf 'PFM_T_DOTENV=2\n' >"$T/.env"; again 'an edited .env misses the memo' 1
rm "$T/.env"; again 'a removed .env misses the memo' 1
for name in PFM_T_ARG PFM_T_NEST PFM_T_INNER DOCKER_DEFAULT_PLATFORM COMPOSE_PROFILES; do
  export "$name=v1"; STUB_ARG=v1; again "$name set misses the memo" 1; again "$name unchanged is remembered" 0
  export "$name="; STUB_ARG=; again "$name emptied misses the memo" 1
  unset "$name"; again "$name unset misses the memo" 1
done
export PFM_T_UNREAD=v1; again 'a variable the compose file never names is no input' 0; unset PFM_T_UNREAD
good="$(cat "$MEMO/image-key.pfm-dev")"
for broken in '' 'pfm.fence.image-memo v0' "${good/$'\n'????????/$'\n'zzzzzzzz}" "${good%?}"; do
  printf '%s' "$broken" >"$MEMO/image-key.pfm-dev"; again "a memo reading '${broken:0:24}…' (${#broken} of ${#good} bytes) is derived again" 1
done
rm "$MEMO/image-key.pfm-dev"; mkdir "$MEMO/image-key.pfm-dev"; again 'a memo that cannot be read is derived again' 1 2>/dev/null
rm -rf "$MEMO/image-key.pfm-dev"
cp "$COMPOSE" "$T/other-compose.yml"; again 'the memo is written once more' 1
: >"$T/config.calls"; FENCE_IMAGE_MEMO_DIR="$MEMO" fence_image_key "$T/other-compose.yml" pfm-dev >/dev/null
if [ "$(wc -l <"$T/config.calls" | tr -d ' ')" = 1 ]; then ok "another checkout's compose file never reads this one's memo"; else bad 'memo of another compose file' "$(cat "$T/config.calls")"; fi
again 'this one is written again' 1
for line in 'include:' '      file: base.yml' '    env_file: a.env' '  - env_file: a.env'; do
  printf 'services: {}\n%s\n' "$line" >"$COMPOSE"; again "a compose file with '$line' asks compose" 1; again "and '$line' is never remembered" 1
done
printf 'services: {}\n' >"$COMPOSE"; again 'a plain compose file is remembered' 1
export COMPOSE_ENV_FILES="$T/x.env"; again 'COMPOSE_ENV_FILES asks compose' 1; again 'and is never remembered' 1; unset COMPOSE_ENV_FILES
: >"$T/config.calls"; memo_key >/dev/null; : >"$T/config.calls"
rm "$CTX/pfm-dev.Dockerfile"
out="$(memo_key 2>&1)"; rc=$?
if [ "$rc" = 2 ] && [ "$out" = 'fence image: INPUTS-UNDERIVABLE pfm-dev: dockerfile not found: pfm-dev.Dockerfile' ]; then ok 'a memo never hides a missing input'; else bad 'missing input under a memo' "rc=$rc" "$out"; fi

# A .dockerignore allow-list (`*`, then `!path` lines) is the build context docker sends: the key
# covers .dockerignore and the allowed paths alone, so an edit to any other file under the context
# (a check script beside the Dockerfile) neither rebuilds the image nor forks the shared container.
reset_context
printf '*\n!pfm-dev.Dockerfile\n!data\n' >"$CTX/.dockerignore"
allow_base="$(fence_image_key "$COMPOSE" pfm-dev)"
printf 'changed\n' >"$CTX/other"
allow_other="$(fence_image_key "$COMPOSE" pfm-dev)"
printf 'changed\n' >"$CTX/data"
allow_data="$(fence_image_key "$COMPOSE" pfm-dev)"
printf '*\n!pfm-dev.Dockerfile\n!data\n!other\n' >"$CTX/.dockerignore"
allow_list="$(fence_image_key "$COMPOSE" pfm-dev)"
if [ -n "$allow_base" ] && [ "$allow_other" = "$allow_base" ] && [ "$allow_data" != "$allow_base" ] && [ "$allow_list" != "$allow_data" ]; then
  ok "a .dockerignore allow-list keys only the paths it lets through"
else bad "dockerignore allow-list" "base=$allow_base other=$allow_other data=$allow_data list=$allow_list"; fi
printf '*.md\n' >"$CTX/.dockerignore"
fence_image_key "$COMPOSE" pfm-dev >/dev/null 2>"$T/ignore.err"; rc=$?
if [ "$rc" -eq 2 ] && grep -q 'INPUTS-UNDERIVABLE pfm-dev: .dockerignore' "$T/ignore.err"; then
  ok "a .dockerignore that is no allow-list is underivable, never guessed"
else bad "dockerignore form" "rc=$rc" "$(cat "$T/ignore.err")"; fi

reset_context
dev_key="$(fence_image_key "$COMPOSE" pfm-dev)"
sim_key="$(fence_image_key "$COMPOSE" pfm-sim)"
if [ "$dev_key" != "$sim_key" ]; then ok "dev and sim services have distinct keys"
else bad "dev and sim keys" "$dev_key"; fi

reset_context
STUB_IMAGE_FAIL=1
fence_image_prepare "$COMPOSE" pfm-dev 2>"$T/no-image.err"; rc=$?
if [ "$rc" -eq 0 ] && [ "${FENCE_IMAGE_BUILD[0]:-}" = --build ] &&
  grep -q 'rebuilds — fixture image absent' "$T/no-image.err"; then
  ok "image inspect failure rebuilds and reports docker's first line"
else bad "no image" "rc=$rc" "$(cat "$T/no-image.err")"; fi

for failure in STUB_CONFIG_FAIL STUB_UNKNOWN STUB_NO_IMAGE STUB_NO_CONTEXT; do
  reset_context
  printf -v "$failure" 1
  fence_image_prepare "$COMPOSE" pfm-dev 2>"$T/$failure.err"; rc=$?
  case "$failure" in
    STUB_CONFIG_FAIL) reason='fixture compose error' ;;
    STUB_UNKNOWN) reason='unsupported build field shm_size' ;;
    STUB_NO_IMAGE) reason='missing image' ;;
    STUB_NO_CONTEXT) reason='missing build.context' ;;
  esac
  if [ "$rc" -eq 2 ] && grep -q "INPUTS-UNDERIVABLE pfm-dev: $reason" "$T/$failure.err" &&
    [ -z "${PFM_DEV_INPUTS_KEY+x}" ] && [ -z "${FENCE_IMAGE_BUILD+x}" ]; then
    ok "$failure reports underivable inputs"
  else bad "$failure" "rc=$rc" "$(cat "$T/$failure.err")"; fi
done

# Exercise the tools-install RUN itself without installing tools or using the network.
install_run="$(awk '/^RUN / { run=$0; while (run ~ /\\$/ && getline) run=run "\n" $0; if (run ~ /TOOLS_BIN=/) { sub(/^RUN /, "", run); print run; exit } }' "$FENCE/pfm-dev.Dockerfile")"
printf '#!/usr/bin/env bash\nprintf "registry=%%s\\n" "${NPM_CONFIG_REGISTRY-}"\n' >"$T/tools.sh"
install_run="${install_run//\/opt\/pfm-tools\/tools.sh/$T/tools.sh}"
install_run="${install_run//\/root\//$T/root/}" # its cache clean-up never touches this machine's root
for registry in '' https://npm.example.invalid; do
  install_out="$(unset NPM_CONFIG_REGISTRY; export PFM_NPM_REGISTRY="$registry"; bash -ec "$install_run" 2>&1)"; rc=$?
  if [ "$rc" = 0 ] && [ "$install_out" = "registry=$registry" ]; then ok "tools install uses optional registry '$registry'"
  else bad "tools install registry '$registry'" "rc=$rc" "$install_out"; fi
done

# The apt-mirror RUN rewrites every Ubuntu archive, security and ports URI in the deb822 and legacy
# sources (ports onto the mirror's -ports twin), and leaves them untouched when the mirror is empty; run as a POSIX shell, as Docker does.
apt_run="$(awk '/^RUN / { run=$0; while (run ~ /\\$/ && getline) run=run "\n" $0; if (run ~ /PFM_APT_MIRROR/) { sub(/^RUN /, "", run); print run; exit } }' "$FENCE/pfm-dev.Dockerfile")"
apt_run="${apt_run//\/etc\/apt\//$T/apt/}"
sources=$'Types: deb\nURIs: http://archive.ubuntu.com/ubuntu/\nSuites: noble\n\nTypes: deb\nURIs: http://security.ubuntu.com/ubuntu/\nSuites: noble-security\n\nTypes: deb\nURIs: http://ports.ubuntu.com/ubuntu-ports\nSuites: noble-updates'
legacy=$'deb http://archive.ubuntu.com/ubuntu focal main\ndeb [arch=amd64] https://dl.google.com/linux/chrome/deb/ stable main'
for mirror in '' https://apt.example.invalid/ubuntu https://apt.example.invalid/ubuntu/; do
  mkdir -p "$T/apt/sources.list.d"; printf '%s\n' "$sources" >"$T/apt/sources.list.d/ubuntu.sources"; printf '%s\n' "$legacy" >"$T/apt/sources.list"
  apt_out="$(export PFM_APT_MIRROR="$mirror"; sh -ec "$apt_run" 2>&1)"; rc=$?
  if [ -z "$mirror" ]; then want_src="$sources" want_leg="$legacy"
  else want_src="${sources//http:\/\/archive.ubuntu.com\/ubuntu\//${mirror%/}/}"; want_src="${want_src//http:\/\/security.ubuntu.com\/ubuntu\//${mirror%/}/}"; want_src="${want_src//http:\/\/ports.ubuntu.com\/ubuntu-ports/${mirror%/}-ports/}"
    want_leg="${legacy//http:\/\/archive.ubuntu.com\/ubuntu/${mirror%/}/}"; fi
  if [ "$rc" = 0 ] && [ -z "$apt_out" ] && [ "$(cat "$T/apt/sources.list.d/ubuntu.sources")" = "$want_src" ] && [ "$(cat "$T/apt/sources.list")" = "$want_leg" ]; then ok "apt sources use optional mirror '$mirror'"
  else bad "apt sources mirror '$mirror'" "rc=$rc" "$apt_out" "$(cat "$T/apt/sources.list.d/ubuntu.sources")" "$(cat "$T/apt/sources.list")"; fi
done

# A base image with only the legacy file (no *.sources) still builds: the last glob miss is no failure.
rm -f "$T/apt/sources.list.d/ubuntu.sources"; printf '%s\n' "$legacy" >"$T/apt/sources.list"
apt_out="$(export PFM_APT_MIRROR=https://apt.example.invalid/ubuntu; sh -ec "$apt_run" 2>&1)"; rc=$?
if [ "$rc" = 0 ] && [ -z "$apt_out" ] && [ "$(cat "$T/apt/sources.list")" = "${legacy//http:\/\/archive.ubuntu.com\/ubuntu/https://apt.example.invalid/ubuntu/}" ]; then ok "apt mirror rewrites a legacy-only sources.list and succeeds"
else bad "apt mirror legacy-only" "rc=$rc" "$apt_out" "$(cat "$T/apt/sources.list")"; fi

# The extra-CA RUN writes one .crt per certificate in PFM_EXTRA_CA_PEM_B64 (text outside a certificate
# dropped) and runs update-ca-certificates; empty writes nothing and runs nothing. A POSIX shell, as Docker runs it.
ca_run="$(awk '/^RUN / { run=$0; while (run ~ /\\$/ && getline) run=run "\n" $0; if (run ~ /PFM_EXTRA_CA_PEM_B64/) { sub(/^RUN /, "", run); print run; exit } }' "$FENCE/pfm-dev.Dockerfile")"
ca_run="${ca_run//\/usr\/local\/share\/ca-certificates\//$T/ca/}"
mkdir -p "$T/ca-bin"
printf '#!/bin/sh\necho update-ca-certificates ran\n' >"$T/ca-bin/update-ca-certificates"; chmod +x "$T/ca-bin/update-ca-certificates"
ca_pem=$'# invented\n-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\nbetween\n-----BEGIN CERTIFICATE-----\nBBBB\n-----END CERTIFICATE-----'
for b64 in '' "$(printf '%s\n' "$ca_pem" | base64 | tr -d '\n')"; do
  rm -f "$T"/ca/*.crt; mkdir -p "$T/ca"
  ca_out="$(export PFM_EXTRA_CA_PEM_B64="$b64" PATH="$T/ca-bin:$PATH"; sh -ec "$ca_run" 2>&1)"; rc=$?
  if [ -z "$b64" ]; then
    if [ "$rc" = 0 ] && [ -z "$ca_out" ] && [ -z "$(ls "$T/ca")" ]; then ok 'an empty extra CA adds no certificate'
    else bad 'empty extra CA' "rc=$rc" "$ca_out" "$(ls "$T/ca")"; fi
  elif [ "$rc" = 0 ] && [ "$ca_out" = 'update-ca-certificates ran' ] && [ "$(ls "$T/ca")" = $'pfm-extra-ca-1.crt\npfm-extra-ca-2.crt' ] &&
    [ "$(cat "$T/ca/pfm-extra-ca-1.crt")" = $'-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----' ] &&
    [ "$(cat "$T/ca/pfm-extra-ca-2.crt")" = $'-----BEGIN CERTIFICATE-----\nBBBB\n-----END CERTIFICATE-----' ]; then
    ok 'an extra CA bundle lands as one .crt per certificate and updates the store'
  else bad 'extra CA bundle' "rc=$rc" "$ca_out" "$(ls "$T/ca")"; fi
done

# Supplemental real Compose resolution is offline; callers supply a standalone binary.
if [ -n "${PFM_TEST_COMPOSE_BIN:-}" ]; then
  unset -f docker
  docker() { shift; "$PFM_TEST_COMPOSE_BIN" "$@"; }
  export PFM_DEV_WORKTREE="$FENCE/../.." PFM_DEV_GIT_COMMON="$T" PFM_DEV_ENGINE_SYNC_SRC="$T"
  export PFM_DEV_GIT_DIR_REL=. PFM_FENCE_COMPOSE_MEM=1g PFM_FENCE_SIM_SHM=1g
  for service in pfm-dev pfm-sim; do
    unset PFM_NPM_REGISTRY
    config="$(docker compose -f "$FENCE/docker-compose.yml" config "$service" 2>&1)"; rc=$?
    plain="$(fence_image_key "$FENCE/docker-compose.yml" "$service")"
    export PFM_NPM_REGISTRY=https://npm.example.invalid
    custom="$(docker compose -f "$FENCE/docker-compose.yml" config "$service" 2>&1)"; custom_rc=$?
    mirror="$(fence_image_key "$FENCE/docker-compose.yml" "$service")"
    if [ "$rc" = 0 ] && [ "$custom_rc" = 0 ] && grep -q 'PFM_NPM_REGISTRY: ""' <<<"$config" &&
      grep -q 'PFM_NPM_REGISTRY: https://npm.example.invalid' <<<"$custom" && [ -n "$plain" ] && [ -n "$mirror" ] && [ "$plain" != "$mirror" ]; then
      ok "real Compose $service inherits empty/custom registry and keys differ"
    else bad "real Compose $service registry" "$config" "$custom" "keys=$plain/$mirror"; fi
  done
fi

shtest_end
