#!/usr/bin/env bash
# Sourced by the fence's host-side callers. The image label is the freshness
# record; a different builder cannot leave a matching record by accident.
#
#   fence_image_key <compose file> <service>      # prints the inputs key
#   fence_image_prepare <compose file> <service>  # exports PFM_DEV_INPUTS_KEY, sets FENCE_IMAGE_BUILD
#
# FENCE_IMAGE_MEMO_DIR, when set, holds <dir>/image-key.<service>, the last derivation: the key and image
# name `docker compose config` led to, and every input they came from: each context file's hash, mode and
# path, and the hashes of the compose file, the .env beside it and the environment it reads. One sha256
# process re-reads all of them each call; only an exact match spares the compose call. A changed input, a
# memo that cannot be read or an odd line in it recomputes, and a compose file that names other files
# (include, extends file, env_file) or COMPOSE_ENV_FILES is never memoised.
# shortcut: a docker compose upgrade that renders the build block differently keeps the memoised key until
# another input changes; put its version in _fence_image_env's text if two checkouts ever disagree over it.

_fence_image_error() {
  printf 'fence image: INPUTS-UNDERIVABLE %s: %s\n' "$1" "$2" >&2
  return 2
}

# _fence_image_env <compose file>: _FENCE_IMAGE_ENV, the environment `docker compose config` reads (every
# variable the file names, each COMPOSE_* and DOCKER_*), and _FENCE_IMAGE_TEXT, the text of the compose file and its .env.
_fence_image_env() {
  local rest name names='' pattern='\$\{?([A-Za-z_][A-Za-z0-9_]*)'
  _FENCE_IMAGE_TEXT="$(<"$1")"
  [ ! -e "${1%/*}/.env" ] || _FENCE_IMAGE_TEXT+=$'\n'"$(<"${1%/*}/.env")"
  rest="$_FENCE_IMAGE_TEXT"
  while [[ "$rest" =~ $pattern ]]; do
    names+=" ${BASH_REMATCH[1]}"; rest="${rest#*"${BASH_REMATCH[0]}"}"
  done
  _FENCE_IMAGE_ENV=''
  for name in $names ${!COMPOSE_@} ${!DOCKER_@}; do
    [ "$name" != PFM_DEV_INPUTS_KEY ] || continue # the key itself: config runs with it empty
    if [ -n "${!name+x}" ]; then printf -v rest '%s=%q' "$name" "${!name}"; else rest="$name unset"; fi
    _FENCE_IMAGE_ENV+="$rest"$'\n'
  done
}

# _fence_image_inputs <compose file> <service> <context>: every input's hash, from one sha256 process:
# _FENCE_IMAGE_ENTRIES, the context's "path<TAB>record" lines as the key's manifest takes them, and
# _FENCE_IMAGE_CONFIG, the hashes of the compose file, its .env and _FENCE_IMAGE_ENV. Sets _FENCE_IMAGE_SHA.
_fence_image_inputs() {
  local compose="$1" service="$2" context="$3" found execs hashes path hash mode i=0
  local -a files=() config=("$compose")
  if command -v sha256sum >/dev/null 2>&1; then _FENCE_IMAGE_SHA=(sha256sum)
  elif command -v shasum >/dev/null 2>&1; then _FENCE_IMAGE_SHA=(shasum -a 256)
  else _fence_image_error "$service" 'TOOLCHAIN-MISSING — neither sha256sum nor shasum'; return 2; fi

  # A .dockerignore allow-list — `*`, then one `!path` per line — is the context docker sends: only
  # .dockerignore and the allowed paths are inputs. Any other .dockerignore form is refused, never
  # guessed (docker's own pattern rules are not re-implemented here).
  local -a roots=(.)
  if [ -f "$context/.dockerignore" ]; then
    roots=(.dockerignore)
    local seen_star=0 entry
    while IFS= read -r entry || [ -n "$entry" ]; do
      case "$entry" in
        '' | '#'*) continue ;;
        '*') [ "$seen_star" = 0 ] || { _fence_image_error "$service" '.dockerignore repeats *'; return 2; }; seen_star=1 ;;
        '!'*)
          entry="${entry#!}"; entry="${entry%/}"
          case "$entry" in
            '' | /* | *..* | *[\*\?\[]*) _fence_image_error "$service" ".dockerignore entry is no plain path: !$entry"; return 2 ;;
          esac
          [ "$seen_star" = 1 ] || { _fence_image_error "$service" '.dockerignore must start with *'; return 2; }
          [ -e "$context/$entry" ] || { _fence_image_error "$service" ".dockerignore allows a missing path: $entry"; return 2; }
          roots+=("$entry") ;;
        *) _fence_image_error "$service" ".dockerignore is not an allow-list (\`*\` then \`!path\` lines): $entry"; return 2 ;;
      esac
    done <"$context/.dockerignore"
    [ "$seen_star" = 1 ] || { _fence_image_error "$service" '.dockerignore must start with *'; return 2; }
  fi
  if ! found="$(cd "$context" && find "${roots[@]}" -print)" || ! execs="$(cd "$context" && find "${roots[@]}" -type f -perm -u+x -print)"; then
    _fence_image_error "$service" 'context listing failed'; return 2
  fi
  execs=$'\n'"$execs"$'\n'
  _FENCE_IMAGE_ENTRIES=''
  while IFS= read -r path; do
    if [ -L "$context/$path" ]; then _FENCE_IMAGE_ENTRIES+="${path#./}"$'\t'"l ${path#./} $(readlink "$context/$path")"$'\n'
    elif [ -d "$context/$path" ]; then _FENCE_IMAGE_ENTRIES+="${path#./}"$'\t'"d ${path#./}"$'\n'
    elif [ -f "$context/$path" ]; then files+=("$path")
    elif [ ! -e "$context/$path" ]; then _fence_image_error "$service" "unreadable context file: ${path#./}"; return 2
    fi
  done <<<"$found"
  [ ! -e "${compose%/*}/.env" ] || config+=("${compose%/*}/.env")
  if ! hashes="$(cd "$context" && "${_FENCE_IMAGE_SHA[@]}" ${files[@]+"${files[@]}"} "${config[@]}" - <<<"$_FENCE_IMAGE_ENV")"; then
    _fence_image_error "$service" 'context file hashing failed'; return 2
  fi
  _FENCE_IMAGE_CONFIG=''
  while IFS= read -r hash; do
    hash="${hash%% *}"
    [[ "$hash" =~ ^[0-9a-f]{64}$ ]] || { _fence_image_error "$service" "unreadable context file: ${files[i]:-$compose}"; return 2; }
    if [ "$i" -lt "${#files[@]}" ]; then
      path="${files[i]}"; mode='-'
      case "$execs" in *$'\n'"$path"$'\n'*) mode=x ;; esac
      _FENCE_IMAGE_ENTRIES+="${path#./}"$'\t'"f ${path#./} $hash $mode"$'\n'
    else _FENCE_IMAGE_CONFIG+="$hash"$'\n'; fi
    i=$((i + 1))
  done <<<"$hashes"
  [ "$i" -eq $((${#files[@]} + ${#config[@]} + 1)) ] || { _fence_image_error "$service" 'context file hashing failed'; return 2; }
}

# _fence_image_recall <memo> <compose file> <service>: the key and name of a memo whose every input is unchanged, else 1.
_fence_image_recall() {
  local head='' key='' name='' context='' inputs=''
  { IFS= read -r head && IFS= read -r key && IFS= read -r name && IFS= read -r context; IFS= read -r -d '' inputs; } 2>/dev/null <"$1"
  [[ "$head" == "pfm.fence.image-memo v1 $2" && "$key" =~ ^[0-9a-f]{64}$ && -n "$name" && -d "$context" ]] || return 1
  _fence_image_inputs "$2" "$3" "$context" 2>/dev/null || return 1
  [ "$inputs" = "$_FENCE_IMAGE_ENTRIES$_FENCE_IMAGE_CONFIG" ] || return 1
  _FENCE_IMAGE_KEY="$key"; _FENCE_IMAGE_NAME="$name"
}

_fence_image_derive() { # <compose-file> <service>; sets key and image name
  local compose="$1" service="$2" config block line field context dockerfile
  local tree dockerfile_hash key_output memo='' text other='([{,]|^|'$'\n'')[[:space:]]*(-[[:space:]]*)?(include|file|env_file):'

  [[ "$compose" == /* ]] || compose="$PWD/$compose"
  _fence_image_env "$compose"
  text="$_FENCE_IMAGE_TEXT"
  if [[ -n "${FENCE_IMAGE_MEMO_DIR:-}" && -z "${COMPOSE_ENV_FILES:-}" && ! "$text" =~ $other ]]; then
    memo="$FENCE_IMAGE_MEMO_DIR/image-key.$service"
    if [ -r "$memo" ] && _fence_image_recall "$memo" "$compose" "$service"; then return 0; fi
  fi
  if ! config="$(PFM_DEV_INPUTS_KEY= docker compose -f "$compose" config "$service" 2>&1)"; then
    _fence_image_error "$service" "$config"; return 2
  fi
  _FENCE_IMAGE_NAME="$(sed -n 's/^    image: //p' <<<"$config" | head -1)"
  [ -n "$_FENCE_IMAGE_NAME" ] || { _fence_image_error "$service" 'missing image'; return 2; }
  block="$(awk '/^    build:$/ { inside=1; print; next } inside && /^    [^ ]/ { exit } inside { print }' <<<"$config")"
  context="$(sed -n 's/^      context: //p' <<<"$block" | head -1)"
  [ -n "$context" ] || { _fence_image_error "$service" 'missing build.context'; return 2; }
  while IFS= read -r line; do
    case "$line" in
      '      '[a-zA-Z]*:*)
        field="${line#      }"; field="${field%%:*}"
        case "$field" in context|dockerfile|target|args|labels) ;; *) _fence_image_error "$service" "unsupported build field $field"; return 2 ;; esac ;;
    esac
  done <<<"$block"
  dockerfile="$(sed -n 's/^      dockerfile: //p' <<<"$block" | head -1)"
  [ -n "$dockerfile" ] || { _fence_image_error "$service" 'missing build.dockerfile'; return 2; }
  [ -d "$context" ] || { _fence_image_error "$service" "context not found: $context"; return 2; }
  [ -f "$context/$dockerfile" ] || { _fence_image_error "$service" "dockerfile not found: $dockerfile"; return 2; }
  _fence_image_inputs "$compose" "$service" "$context" || return 2
  tree=$'\n'"$_FENCE_IMAGE_ENTRIES"
  dockerfile_hash="${tree#*$'\n'"$dockerfile"$'\t'"f $dockerfile "}"
  [ "$dockerfile_hash" != "$tree" ] || { _fence_image_error "$service" "dockerfile not in context: $dockerfile"; return 2; }
  dockerfile_hash="${dockerfile_hash%% *}"
  tree="$(printf '%s' "$_FENCE_IMAGE_ENTRIES" | LC_ALL=C sort -t $'\t' -k1,1 | cut -f2-)"
  if ! key_output="$(
    { printf 'pfm.fence.inputs v1\nservice %s\n' "$service"
      while IFS= read -r line; do case "$line" in ('      context: '*) ;; (*) printf '%s\n' "$line" ;; esac; done <<<"$block"
      printf 'platform %s\ndockerfile %s\n%s\n' "${DOCKER_DEFAULT_PLATFORM:-}" "$dockerfile_hash" "$tree"
    } | "${_FENCE_IMAGE_SHA[@]}"
  )"; then
    _fence_image_error "$service" 'manifest hashing failed'; return 2
  fi
  _FENCE_IMAGE_KEY="${key_output%% *}"
  [[ "$_FENCE_IMAGE_KEY" =~ ^[0-9a-f]{64}$ ]] || { _fence_image_error "$service" 'invalid sha256 result'; return 2; }
  [ -n "$memo" ] || return 0
  # A compose file or .env edited while compose read it is not what the hashes above cover: no memo then.
  _fence_image_env "$compose"
  [ "$text" = "$_FENCE_IMAGE_TEXT" ] || return 0
  { printf '%s\n' "pfm.fence.image-memo v1 $compose" "$_FENCE_IMAGE_KEY" "$_FENCE_IMAGE_NAME" "$context" &&
    printf '%s' "$_FENCE_IMAGE_ENTRIES$_FENCE_IMAGE_CONFIG"; } 2>/dev/null >"$memo.$$" && mv -f "$memo.$$" "$memo" 2>/dev/null ||
    echo "WARN fence image: $memo could not be written — the next call derives the key again" >&2
}

fence_image_key() {
  _fence_image_derive "$1" "$2" || return 2
  printf '%s\n' "$_FENCE_IMAGE_KEY"
}

fence_image_prepare() {
  local label error_line inspect=(image inspect --format '{{index .Config.Labels "pfm.fence.inputs"}}')
  unset PFM_DEV_INPUTS_KEY FENCE_IMAGE_BUILD
  _fence_image_derive "$1" "$2" || return 2
  export PFM_DEV_INPUTS_KEY="$_FENCE_IMAGE_KEY"
  FENCE_IMAGE_BUILD=()
  if label="$(GOGC=off GOMAXPROCS=1 docker "${inspect[@]}" "$_FENCE_IMAGE_NAME" 2>/dev/null)"; then
    if [ "$label" = "$_FENCE_IMAGE_KEY" ]; then
      printf 'fence image: %s current (inputs %s)\n' "$_FENCE_IMAGE_NAME" "${_FENCE_IMAGE_KEY:0:12}" >&2
      return 0
    fi
    [ -n "$label" ] && [ "$label" != '<no value>' ] || label=unkeyed
    FENCE_IMAGE_BUILD=(--build)
    printf 'fence image: %s rebuilds — inputs %s -> %s\n' "$_FENCE_IMAGE_NAME" "${label:0:12}" "${_FENCE_IMAGE_KEY:0:12}" >&2
  else
    error_line="$(docker "${inspect[@]}" "$_FENCE_IMAGE_NAME" 2>&1 >/dev/null)" # docker's reason, asked for only when it failed
    FENCE_IMAGE_BUILD=(--build)
    printf 'fence image: %s rebuilds — %s\n' "$_FENCE_IMAGE_NAME" "${error_line%%$'\n'*}" >&2
  fi
}
