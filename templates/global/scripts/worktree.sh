#!/usr/bin/env bash
# worktree.sh — every project's flight worktrees and plain commits, one script for the whole machine.
#
# Interface, fixed: `pfm install` links this file to ~/.claude/scripts/worktree.sh, the one path pfm's
# git-guard (Claude) and engine guard (Codex) accept it under. Both leave it, every verb below, to a Claude
# or Codex main chat alone while all are unchanged from HEAD: this file in the Professor clone, the project's
# settings file, each script that names; sub-agents but Claude's gitter are denied. Every refusal exits non-zero
# with one stderr line: a red check is fixed and rerun, every other refusal goes to gitter, on Codex to the user.
# Exit 3 is no refusal: the commit or merge stands and only its push failed. Never commit again; gitter pushes.
#
#   ~/.claude/scripts/worktree.sh create <name> [base]        # base defaults to main-branch
#   ~/.claude/scripts/worktree.sh sync <name>                 # merge main-branch into the flight's branch
#   ~/.claude/scripts/worktree.sh land <name> [-m <msg>]      # check, fast-forward main-branch, then remove
#   ~/.claude/scripts/worktree.sh remove <name> [--delete-branch] [--discard]
#   ~/.claude/scripts/worktree.sh list [name]
#   ~/.claude/scripts/worktree.sh prune                       # remove orphaned worktree directories
#   ~/.claude/scripts/worktree.sh commit [--repo <dir>] [--dry-run] (-m <msg> | -F <file>) -- <path>...
#
# The project is the repository the current directory lies in, a submodule counting as its superproject's;
# ROOT is its main checkout, also from inside a worktree. <name> is the kebab-case flight name: branch
# {branch-prefix}/<name>, path .worktrees/<name>, one checkout of the whole repository.
#
# Settings: {ROOT}/.claude/scripts/worktree.conf, `key = value` lines, `#` comment lines. It is data, parsed
# here and never run; an unknown, repeated or malformed key is refused by name, and so is a file git does
# not track unchanged from HEAD.
#   main-branch = <branch>          every flight starts from it and lands on it; required unless worktrees = off
#   branch-prefix = <prefix>        default flight
#   protected-branch = <branch>     commit refuses on it
#   worktrees = on|off              default on; off leaves commit and the project's own verbs alone
#   discard = on|off                default off; on lets remove take --discard
#   push = on|off                   default on; off leaves every push to the user's order
#   check = <script>                must exit 0 before a commit and before a landing (below)
#   install = <dir> <command>       repeats, in order: a package manager and its arguments, or a script of
#                                   the project (a path with a /), run in the worktree's <dir>
#   env = <file>                    repeats: an env or secret file copied from ROOT into the worktree
#   ports = <script>                port allocator: `alloc <name>` prints {NAME}_PORT=N lines, kept in
#                                   the worktree's .env.ports; `free <name>`; `list`
#   env-port = <file> <KEY> <NAME_PORT>   repeats: in that env file, the port in KEY's value (a bare port,
#                                   host:port or a URL) becomes the allocated one
#   teardown = <dir> <target>       `make -C <dir> <target> PIPELINE=<name>` once a worktree is gone
#   residue = <dir>                 where a flight's working notes live, default tmp; `~/` is the home
#   verb = <name> <script>          repeats: a verb of the project's own, run with WORKTREE_SH (this script)
#                                   and WORKTREE_ROOT set
# Every <script> is a path inside the project, tracked and unchanged from HEAD in ROOT when it runs, never a
# command line. Without a settings file commit and list run on these defaults and every other verb refuses;
# a project that still has its own .claude/scripts/worktree.sh is refused whole, its proofs being its own.
#
# The check runs in the checkout being committed or landed as `<script> <branch> <path>...`: the branch the
# change goes to (main-branch for land) and the changed files, never for a submodule's own commit. Any
# other exit than 0 refuses, and so does a file that changed while it ran. land runs it on what would land,
# before it commits leftovers or moves main-branch.
#
# NO-SYMLINK LAW: a worktree never links its dependency directory to ROOT's. An install through the link
# empties ROOT's tree, and a build cache below it would be shared by every worktree. Each installs its own.
#
# create prints `Worktree ready: <dir>`, `Branch: <branch> (from <base> at <sha12>)` and the port lines, then
# one line per submodule its remote could not serve, also on stderr when it happens; the exit stays 0, so
# the caller greps `^WARN submodule `:
#   WARN submodule <path>: pinned <sha12> not fetchable from remote — initialised from local clone <main clone> (push it)
#   WARN submodule <path>: not initialised (<git's last error line>) — worktree created without it
# A create whose provisioning failed is resumed by the same create.
#
# sync prints one line: `Synced <branch> with <main-branch>: <n> commits`, or `<branch> is current with
# <main-branch>`.
#
# commit, sync and land push the branch they moved (land: main-branch), with every commit its remote still lacked,
# to the branch of the same name on its upstream's remote, else on origin; hooks run, nothing is forced. An HTTP(S)
# transfer stalled for two minutes fails, a remote's own silent check included; a pre-push hook has no limit. Last line:
#   Pushed: <branch> to <remote>/<branch> (<n> commits)
#   Not pushed: <reason>                 main or master, push = off, no remote; the exit code stays
#   Error: committed on <branch>, but the push failed: <reason>      on stderr, exit 3; merged for sync, landed
#                                        for land, which still closes the worktree
# A submodule commit the push would name goes first, by the same rules, from the submodule's checked-out branch
# (`Submodule pushed first: ...`); one that may not or cannot go holds its parent back, named in the reason.
# A flight's own branch deleted here is deleted on the remote too, only while the remote's main-branch holds
# what it holds: `Remote branch deleted: <remote>/<branch>`, or `Remote branch kept: ...` with the reason.
#
# commit records exactly the files named, hooks running, and leaves every other staged or changed file as
# it is. <dir> is the checkout the current directory lies in (the default), ROOT, a worktree under its
# .worktrees/, or a submodule checkout inside either; a <path> is literal, relative to <dir> or absolute
# inside it, one file or one submodule's gitlink, never a directory; both sides of a rename are named. An
# env file create provisions is refused in a worktree. It prints `Committed: <sha12> <subject> on <branch>`,
# the name-status lines, then `Left uncommitted: <n> paths` (what git status lists). A commit a hook widened
# or narrowed stands unpushed, with an Error line naming the difference and exit 1. --dry-run makes every
# refusal but the check's, and commits and pushes nothing.

set -euo pipefail
# The project comes from the current directory alone, never from a caller's or a hook's Git environment.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR GIT_OBJECT_DIRECTORY GIT_ALTERNATE_OBJECT_DIRECTORIES GIT_NAMESPACE GIT_PREFIX

SETTINGS=.claude/scripts/worktree.conf
OWN_SCRIPT=.claude/scripts/worktree.sh
ROOT="" HERE=""
MAIN_BRANCH="" BRANCH_PREFIX=flight PROTECTED_BRANCH="" WORKTREES=on DISCARD=off PUSH=on CHECK="" PORTS="" TEARDOWN="" RESIDUE=tmp
INSTALLS=() ENV_FILES=() ENV_PORTS=() VERBS=()

refuse() { echo "Error: ${1//$'\n'/ }; nothing done" >&2; exit 1; }

usage() {
  echo "Usage: $0 {create <name> [base]|sync <name>|land <name> [-m <msg>]|remove <name> [--delete-branch] [--discard]|list [name]|prune|commit [--repo <dir>] [--dry-run] (-m <msg>|-F <file>) -- <path>...}" >&2
  exit 2
}

# Set HERE to the checkout of the project the current directory lies in and ROOT to its main checkout.
find_project() {
  local super common
  HERE="$(git rev-parse --show-toplevel 2>/dev/null)" && [ -n "$HERE" ] || refuse "$PWD lies in no Git checkout"
  while super="$(git -C "$HERE" rev-parse --show-superproject-working-tree)" && [ -n "$super" ]; do HERE="$super"; done
  common="$(git -C "$HERE" rev-parse --path-format=absolute --git-common-dir)" || refuse "could not read the Git directory of $HERE"
  ROOT="${common%/*}"
  [[ "${common##*/}" == .git && -d "$ROOT" ]] || refuse "$HERE has no main checkout ($common)"
}

# committed_blob <path>: print the blob ROOT's HEAD holds at <path> when the regular file on disk has its bytes.
committed_blob() {
  local head
  [[ -f "$ROOT/$1" && ! -L "$ROOT/$1" ]] && head="$(git -C "$ROOT" rev-parse -q --verify "HEAD:$1")" &&
    [ "$(git -C "$ROOT" hash-object --no-filters -- "$1")" = "$head" ] && echo "$head"
}

# project_script <path>: print the absolute path of a script the settings name, refusing one git does not
# track unchanged from HEAD right now. Called as `script="$(project_script …)" || return 1`.
project_script() {
  committed_blob "$1" > /dev/null || refuse "$1 is not a file git tracks unchanged from HEAD in $ROOT"
  [ -x "$ROOT/$1" ] || refuse "$ROOT/$1 is not executable"
  echo "$ROOT/$1"
}

is_path() { [[ "$1" =~ ^[A-Za-z0-9._][A-Za-z0-9._/-]*$ && "/$1/" != */../* && "$1" != */ ]]; }
is_branch() { [[ "$1" =~ ^[A-Za-z0-9][A-Za-z0-9._/-]*$ && "$1" != *..* && "$1" != */ ]]; }

# install_program <word>: a package manager, or a script of the project; no other program is a setting's to run.
install_program() {
  case "$1" in
    npm|pnpm|yarn|bun|uv|poetry|pdm|pip|pip3|cargo|go|bundle|composer|mix|dotnet) ;;
    */*) is_path "$1" ;;
    *) return 1 ;;
  esac
}

# load_settings <verb>: parse the settings file, or stand on the defaults where the verb may.
load_settings() {
  local blob text line key value seen=" " at n=0 item
  local -a word
  if [[ ! -e "$ROOT/$SETTINGS" && ! -L "$ROOT/$SETTINGS" ]] && ! git -C "$ROOT" cat-file -e "HEAD:$SETTINGS" 2>/dev/null; then
    if [ -e "$ROOT/$OWN_SCRIPT" ] || git -C "$ROOT" cat-file -e "HEAD:$OWN_SCRIPT" 2>/dev/null; then
      refuse "$ROOT runs its own $OWN_SCRIPT until it has $SETTINGS"
    fi
    case "$1" in
      commit|list) return 0 ;;
      *) refuse "$1 needs this project's settings, and $ROOT has no $SETTINGS" ;;
    esac
  fi
  blob="$(committed_blob "$SETTINGS")" || refuse "$ROOT/$SETTINGS is not tracked and unchanged from HEAD"
  text="$(git -C "$ROOT" cat-file blob "$blob")" || refuse "could not read $ROOT/$SETTINGS"
  while IFS= read -r line; do
    n=$((n + 1)); at="$SETTINGS line $n"
    line="${line#"${line%%[![:space:]]*}"}"; line="${line%"${line##*[![:space:]]}"}"
    [[ -n "$line" && "$line" != '#'* ]] || continue
    [[ "$line" == *=* ]] || refuse "$at is no key = value: $line"
    key="${line%%=*}"; key="${key%"${key##*[![:space:]]}"}"
    value="${line#*=}"; value="${value#"${value%%[![:space:]]*}"}"
    case "$key" in
      install|env|env-port|verb) ;;
      main-branch|branch-prefix|protected-branch|worktrees|discard|push|check|ports|teardown|residue)
        [[ "$seen" != *" $key "* ]] || refuse "$at repeats $key"
        seen+="$key " ;;
      *) refuse "$at: unknown setting '$key'" ;;
    esac
    # No quoting, expansion or operator reaches a value: the words are split on blanks and nothing else.
    [[ "$value" =~ ^[A-Za-z0-9@%_+=:,./~\ -]+$ ]] || refuse "$at: $key takes plain words, not '$value'"
    read -r -a word <<< "$value"
    case "$key" in
      main-branch) is_branch "$value" || refuse "$at: $key is no branch name: $value"; MAIN_BRANCH="$value" ;;
      branch-prefix) is_branch "$value" || refuse "$at: $key is no branch name: $value"; BRANCH_PREFIX="$value" ;;
      protected-branch) is_branch "$value" || refuse "$at: $key is no branch name: $value"; PROTECTED_BRANCH="$value" ;;
      worktrees|discard|push)
        [[ "$value" == on || "$value" == off ]] || refuse "$at: $key is on or off, not '$value'"
        case "$key" in worktrees) WORKTREES="$value" ;; discard) DISCARD="$value" ;; push) PUSH="$value" ;; esac ;;
      check|ports)
        is_path "$value" || refuse "$at: $key names one script inside the project, never a command line: $value"
        if [[ "$key" == check ]]; then CHECK="$value"; else PORTS="$value"; fi ;;
      residue) is_path "${value#'~/'}" || refuse "$at: $key is no directory: $value"; RESIDUE="$value" ;;
      teardown)
        [[ ${#word[@]} -eq 2 ]] && is_path "${word[0]}" && [[ "${word[1]}" =~ ^[A-Za-z0-9][A-Za-z0-9._-]*$ ]] ||
          refuse "$at: $key takes a directory and a make target, not '$value'"
        TEARDOWN="$value" ;;
      env) is_path "$value" || refuse "$at: $key names one file inside the project, not '$value'"; ENV_FILES+=("$value") ;;
      env-port)
        [[ ${#word[@]} -eq 3 && "${word[1]}" =~ ^[A-Za-z_][A-Za-z0-9_]*$ && "${word[2]}" =~ ^[A-Z][A-Z0-9_]*_PORT$ ]] && is_path "${word[0]}" ||
          refuse "$at: $key takes an env file, a key and a {NAME}_PORT, not '$value'"
        ENV_PORTS+=("$value") ;;
      install)
        [[ ${#word[@]} -ge 2 ]] && is_path "${word[0]}" && install_program "${word[1]}" ||
          refuse "$at: $key takes a directory, then a package manager or a script of the project, not '$value'"
        INSTALLS+=("$value") ;;
      verb)
        [[ ${#word[@]} -eq 2 && "${word[0]}" =~ ^[a-z][a-z-]*$ ]] && is_path "${word[1]}" ||
          refuse "$at: $key takes a name and one script inside the project, not '$value'"
        case "${word[0]}" in create|sync|land|remove|list|prune|commit) refuse "$at: ${word[0]} is this script's own verb" ;; esac
        for item in "${VERBS[@]+"${VERBS[@]}"}"; do [[ "${item%% *}" != "${word[0]}" ]] || refuse "$at repeats the verb ${word[0]}"; done
        VERBS+=("$value") ;;
    esac
  done <<< "$text"
  [[ -n "$MAIN_BRANCH" || "$WORKTREES" == off ]] || refuse "$SETTINGS sets no main-branch"
  for item in "${ENV_PORTS[@]+"${ENV_PORTS[@]}"}"; do
    in_list "${item%% *}" "${ENV_FILES[@]+"${ENV_FILES[@]}"}" || refuse "$SETTINGS: env-port names ${item%% *}, which no env line copies"
    [ -n "$PORTS" ] || refuse "$SETTINGS: env-port needs ports"
  done
  # shellcheck disable=SC2088 # a literal ~/ of the settings file, expanded here
  case "$RESIDUE" in '~/'*) RESIDUE="$HOME/${RESIDUE#'~/'}" ;; *) RESIDUE="$ROOT/$RESIDUE" ;; esac
}

# is_flight <dir>: a directory that is the top of its own checkout, not a stray one inside ROOT's.
is_flight() {
  local top
  [ -d "$1" ] && top="$(git -C "$1" rev-parse --show-toplevel 2>/dev/null)" && [ "$top" = "$(cd "$1" && pwd -P)" ]
}

# content_sums <dir> <path>...: one line per file, to tell whether it changed while the check ran.
content_sums() {
  local dir="$1" p
  shift
  for p in "$@"; do
    if [[ -f "$dir/$p" ]]; then cksum < "$dir/$p"
    elif [[ -e "$dir/$p/.git" ]]; then git -C "$dir/$p" rev-parse HEAD
    else echo absent; fi
  done
}

# run_check <undone> <dir> <branch> <path>...: the project's check on that checkout; <undone> ends the refusal.
run_check() {
  local undone="$1" dir="$2" script rc=0
  shift 2
  script="$(project_script "$CHECK")" || return 1
  (cd "$dir" && exec "$script" "$@") < /dev/null || rc=$?
  [ "$rc" -eq 0 ] || { echo "Error: the check $CHECK did not pass (exit $rc, see above); $undone" >&2; return 1; }
}

# project_verb <verb> [<argument>...]: run the script a verb line names.
project_verb() {
  local item script
  for item in "${VERBS[@]+"${VERBS[@]}"}"; do
    [[ "${item%% *}" == "$1" ]] || continue
    script="$(project_script "${item#* }")" || exit 1
    WORKTREE_SH="$(cd "$(dirname "$0")" && pwd)/${0##*/}"; export WORKTREE_SH WORKTREE_ROOT="$ROOT"
    exec "$script" "${@:2}"
  done
  usage
}

# Tear down one flight's test stack through the project's make target; nothing without a teardown line.
nuke_flight_stack() {
  [ -n "$TEARDOWN" ] || return 0
  if ! make -C "$ROOT/${TEARDOWN%% *}" "${TEARDOWN#* }" PIPELINE="$1"; then
    echo "Error: flight stack teardown failed for $1" >&2
    return 1
  fi
}

# free_ports <name>: release the flight's allocation; nothing without a ports line.
free_ports() {
  local script
  [ -n "$PORTS" ] || return 0
  script="$(project_script "$PORTS")" && "$script" free "$1"
}

# Set PROVISIONED_ENV_FILES to every env file create provisions, relative to the worktree root.
provisioned_env_paths() {
  PROVISIONED_ENV_FILES=()
  [ -z "$PORTS" ] || PROVISIONED_ENV_FILES=(.env.ports)
  PROVISIONED_ENV_FILES+=("${ENV_FILES[@]+"${ENV_FILES[@]}"}")
}

# Set PROVISIONED_EXCLUDES to an exclude pathspec for each PROVISIONED_ENV_FILES path worktree $1 does not
# gitignore: `git add` exits 1 on a pathspec naming an ignored path, and git (status, add -A, stash -u)
# skips ignored paths anyway.
provisioned_env_excludes() {
  local path
  PROVISIONED_EXCLUDES=()
  for path in "${PROVISIONED_ENV_FILES[@]+"${PROVISIONED_ENV_FILES[@]}"}"; do
    git -C "$1" check-ignore -q -- "$path" || PROVISIONED_EXCLUDES+=(":(exclude,literal)$path")
  done
}

# rewrite_port <env file> <key> <port>: put <port> in the value of <key>, a bare port, host:port or a URL.
# A key that is absent or carries no port fails: left alone it would pin the flight to the shared stack.
rewrite_port() {
  local text
  text="$(awk -v key="$2" -v port="$3" '
    index($0, key "=") != 1 { print; next }
    {
      value = substr($0, length(key) + 2)
      if (value ~ /^["\047]?[0-9]+["\047]?$/) { sub(/[0-9]+/, port, value); print key "=" value; done = 1; next }
      head = ""; rest = value
      if ((i = index(rest, "://")) > 0) { head = substr(rest, 1, i + 2); rest = substr(rest, i + 3) }
      end = match(rest, /[\/?#]/) ? RSTART - 1 : length(rest)
      host = substr(rest, 1, end); tail = substr(rest, end + 1)
      if (match(host, /["\047]$/)) { tail = substr(host, RSTART) tail; host = substr(host, 1, RSTART - 1) }
      if (!match(host, /:[0-9]+$/)) { bad = 1; exit }
      print key "=" head substr(host, 1, RSTART) port tail; done = 1
    }
    END { if (bad || !done) exit 3 }' "$1")" || return 1
  printf '%s\n' "$text" > "$1"
}

# The marker of a worktree whose provisioning has not finished lives in its private
# Git directory: invisible to `git status`, and removed with the worktree.
provision_marker() {
  local gitdir
  if ! gitdir="$(git -C "$1" rev-parse --absolute-git-dir)"; then
    echo "Error: could not locate the Git directory of $1" >&2
    return 1
  fi
  echo "${gitdir}/provisioning-incomplete"
}

# Snapshot final provisioned bytes in the private Git directory, not the checkout.
# Git's read-only object hash needs no extra tool and --no-filters hashes the actual bytes.
# On success PROVISIONED_ENV_FILES is the list whose snapshots were recorded or verified.
provisioned_env_hashes() {
  local mode="$1" tree="$2" marker hashes action=inspect path key digest saved
  [ "$mode" != record ] || action=record
  marker="$(provision_marker "$tree")" || return 1
  hashes="${marker%/*}/provisioned-env-hashes"
  provisioned_env_paths
  local error="Error: could not $action provisioned env hashes for $tree"
  if [[ -L "$hashes" || ( -e "$hashes" && ! -d "$hashes" ) ]]; then
    echo "$error: invalid metadata directory $hashes" >&2; return 1
  fi
  if [ "$mode" = record ]; then
    if ! mkdir -p "$hashes" || ! rm -f "$hashes/complete"; then
      echo "$error: cannot prepare $hashes; provisioning remains incomplete" >&2; return 1
    fi
  else
    if [ -e "$marker" ]; then
      echo "$error: provisioning remains incomplete; back up env files and verify worktree/submodule work is expendable, then use remove ${tree##*/} --discard (discards worktree changes and stack volumes); nothing torn down" >&2; return 1
    fi
    if [ ! -d "$hashes" ]; then
      # A manually added, artifact-free worktree needs no snapshot. Legacy artifacts
      # are unknown bytes, never silently blessed by remove or by an already-ready create.
      for path in "${PROVISIONED_ENV_FILES[@]+"${PROVISIONED_ENV_FILES[@]}"}"; do
        if [[ -e "$tree/$path" || -L "$tree/$path" ]]; then
          echo "$error: missing metadata for $path; back up env files and verify worktree/submodule work is expendable, then use remove ${tree##*/} --discard (discards worktree changes and stack volumes); nothing torn down" >&2; return 1
        fi
      done
      PROVISIONED_ENV_FILES=(); return 0
    fi
    if [[ ! -f "$hashes/complete" || -L "$hashes/complete" ]] || ! saved="$(cat "$hashes/complete")" || [ "$saved" != v1 ]; then
      echo "$error: incomplete or invalid metadata $hashes; nothing torn down" >&2; return 1
    fi
  fi
  for path in "${PROVISIONED_ENV_FILES[@]+"${PROVISIONED_ENV_FILES[@]}"}"; do
    if [[ "$path" = /* || "$path" = .. || "$path" = ../* || "$path" = */../* || "$path" = */.. ]]; then
      echo "$error: invalid relative env path $path" >&2; return 1
    fi
    if ! key="$(printf '%s' "$path" | git -C "$tree" hash-object --stdin)"; then
      echo "$error: cannot hash path $path" >&2; return 1
    fi
    if [[ -L "$tree/$path" || ( -e "$tree/$path" && ! -f "$tree/$path" ) ]]; then
      if [ "$mode" = record ]; then echo "$error: $path is not a regular file" >&2
      else echo "Error: dirty worktree refused; provisioned file changed type: $path; gitter decides on discarding it: $tree" >&2; fi
      return 1
    fi
    digest=absent
    if [ -f "$tree/$path" ] && ! digest="$(git -C "$tree" hash-object --no-filters -- "$tree/$path")"; then
      echo "$error: cannot hash file $path" >&2; return 1
    fi
    if [ "$mode" = record ]; then
      if [[ -L "$hashes/$key" ]] || ! printf '%s\n' "$digest" > "$hashes/$key"; then
        echo "$error: cannot write snapshot for $path" >&2; return 1
      fi
    else
      if [[ ! -f "$hashes/$key" || -L "$hashes/$key" ]] || ! saved="$(cat "$hashes/$key")" || [[ ! "$saved" =~ ^([0-9a-f]{40}|[0-9a-f]{64}|absent)$ ]]; then
        echo "$error: missing, unreadable or invalid snapshot for $path; nothing torn down" >&2; return 1
      fi
      if [ "$saved" != "$digest" ]; then
        echo "Error: dirty worktree refused; provisioned bytes changed: $path; gitter decides on discarding it: $tree" >&2; return 1
      fi
    fi
  done
  if [ "$mode" = record ] && ! printf 'v1\n' > "$hashes/complete"; then
    echo "$error: cannot finish metadata $hashes; provisioning remains incomplete" >&2; return 1
  fi
  return 0
}

# init_submodules <worktree>: populate every submodule .gitmodules lists, recursively, and never fail
# the create. A gitlink its remote cannot serve inits from the main checkout's clone instead
# (init_from_main_clone); one neither serves stays empty and joins UNINITIALISED_SUBMODULES. Either
# fallback adds one WARN line to SUBMODULE_WARNINGS, printed on stderr at once and after the summary.
SUBMODULE_WARNINGS=()
UNINITIALISED_SUBMODULES=()
submodule_warn() { SUBMODULE_WARNINGS+=("$1"); echo "$1" >&2; }
init_submodules() {
  local wt="$1" entries key path name pin err
  [ -f "$wt/.gitmodules" ] || return 0
  if ! entries="$(git -C "$wt" config -f .gitmodules --get-regexp '^submodule\..*\.path$')"; then
    submodule_warn "WARN submodule .gitmodules: not initialised (unreadable) — worktree created without any submodule"
    return 0
  fi
  while read -r key path <&3; do
    name="${key#submodule.}"; name="${name%.path}"
    # A create cut short between dropping and naming a submodule's origin left it none: resumed here.
    err="$(git -C "$wt" submodule update --init --recursive -- "$path" 2>&1 >/dev/null)" && { submodule_origin "$wt" "$path"; continue; }
    printf '%s\n' "$err" >&2
    pin="$(git -C "$wt" rev-parse --short=12 "HEAD:$path" 2>/dev/null || echo unknown)"
    if [ ! -e "$ROOT/$path/.git" ]; then
      err="no local clone at $ROOT/$path; ${err##*$'\n'}"
    elif err="$(init_from_main_clone "$wt" "$name" "$path" 2>&1 >/dev/null)"; then
      submodule_warn "WARN submodule $path: pinned $pin not fetchable from remote — initialised from local clone $ROOT/$path (push it)"
      continue
    else
      printf '%s\n' "$err" >&2
    fi
    err="${err##*$'\n'}"
    UNINITIALISED_SUBMODULES+=("$path")
    submodule_warn "WARN submodule $path: not initialised (${err:-git gave no reason}) — worktree created without it"
  done 3<<< "$entries"
}

# submodule_origin <worktree> <path>: give a submodule with no remote its main clone's origin, if that has one.
submodule_origin() {
  local url
  # A submodule git skipped (update = none) has no checkout: git in that directory is the parent's.
  [ -e "$1/$2/.git" ] && [ -z "$(git -C "$1/$2" remote)" ] && [ -e "$ROOT/$2/.git" ] && url="$(git -C "$ROOT/$2" config remote.origin.url)" || return 0
  git -C "$1/$2" remote add origin "$url"
}

# init_from_main_clone <worktree> <name> <path>: populate one submodule from the main checkout's clone.
# A remote clone that landed without the gitlink keeps its remote and fetches the clone's HEAD and
# branches; with no clone, the submodule clones from the main checkout's, which hands over every object, and
# then takes that clone's own origin: a push to the main checkout's copy would reach no remote.
init_from_main_clone() {
  if [ -e "$1/$3/.git" ]; then
    git -C "$1/$3" fetch -q "$ROOT/$3" HEAD 'refs/heads/*:refs/remotes/main-checkout/*' &&
      git -C "$1" submodule update --recursive -- "$3"
  else
    git -C "$1" -c protocol.file.allow=always -c "submodule.$2.url=$ROOT/$3" submodule update --init --recursive -- "$3" || return 1
    git -C "$1/$3" remote remove origin || return 1
    submodule_origin "$1" "$3"
  fi
}

# uninitialised <path>: whether <path> lies in a submodule init_submodules left empty; its WARN line names it.
uninitialised() {
  local sub
  for sub in "${UNINITIALISED_SUBMODULES[@]+"${UNINITIALISED_SUBMODULES[@]}"}"; do [[ "$1/" != "$sub/"* ]] || return 0; done
  return 1
}

cmd_create() {
  local name="$1" base="${2:-$MAIN_BRANCH}"
  local branch="${BRANCH_PREFIX}/${name}" worktree_dir="${ROOT}/.worktrees/${name}"
  local marker sha from="" item path script ports="" port
  local -a word

  if is_flight "$worktree_dir" && marker="$(provision_marker "$worktree_dir")" && [ -e "$marker" ]; then
    # Ready only once provisioning finished: an earlier failed or interrupted create resumes here.
    echo "Resuming incomplete provisioning: $worktree_dir"
  else
    if git -C "$ROOT" show-ref --verify -q "refs/heads/${branch}"; then
      echo "Error: branch $branch already exists; nothing created" >&2; return 1
    fi
    if [[ -e "$worktree_dir" || -L "$worktree_dir" ]]; then
      echo "Error: path $worktree_dir already exists; nothing created" >&2; return 1
    fi
    if ! sha="$(git -C "$ROOT" rev-parse --verify -q "${base}^{commit}")"; then
      echo "Error: base $base is not a commit; nothing created" >&2; return 1
    fi
    # umask 022 in this subshell only: a 077 caller's 600/700 tree is unreadable to a container running as
    # another uid that bind-mounts its files; the env files written below keep the caller's umask.
    if ! (umask 022 && git -C "$ROOT" worktree add -q -b "$branch" "$worktree_dir" "$sha"); then
      echo "Error: git worktree add failed (see git above): $worktree_dir" >&2; return 1
    fi
    marker="$(provision_marker "$worktree_dir")" || return 1
    if ! : > "$marker"; then
      echo "Error: could not mark provisioning incomplete; partial worktree: $worktree_dir" >&2; return 1
    fi
    from=" (from $base at ${sha:0:12})"
  fi

  init_submodules "$worktree_dir"

  # Before the install: `git worktree add` checks out tracked files only, and a project's own bootstrap may
  # fail without its env file.
  for path in "${ENV_FILES[@]+"${ENV_FILES[@]}"}"; do
    [ -f "$ROOT/$path" ] && ! uninitialised "$path" || continue
    if [ -L "$worktree_dir/$path" ] || ! cp "$ROOT/$path" "$worktree_dir/$path"; then
      echo "Error: could not copy env file $path; partial worktree: $worktree_dir" >&2; return 1
    fi
  done
  for item in "${INSTALLS[@]+"${INSTALLS[@]}"}"; do
    read -r -a word <<< "$item"
    ! uninitialised "${word[0]}" || continue
    case "${word[1]}" in */*) script="$(project_script "${word[1]}")" || return 1; word[1]="$script" ;; esac
    if ! (cd "$worktree_dir/${word[0]}" && exec "${word[@]:1}") < /dev/null; then
      echo "Error: dependency installation failed for ${word[0]} (${item#* }); partial worktree: $worktree_dir" >&2; return 1
    fi
  done

  if [ -n "$PORTS" ]; then
    script="$(project_script "$PORTS")" || return 1
    if ! ports="$("$script" alloc "$name")"; then
      echo "Error: port allocation failed for $name (see above); partial worktree: $worktree_dir" >&2; return 1
    fi
    {
      echo "# Auto-generated by worktree.sh — unique ports for flight: ${name}"
      echo "# One {NAME}_PORT per name $PORTS declares"
      echo "$ports"
    } > "${worktree_dir}/.env.ports"
  fi
  for item in "${ENV_PORTS[@]+"${ENV_PORTS[@]}"}"; do
    read -r -a word <<< "$item"
    [ -f "$ROOT/${word[0]}" ] && ! uninitialised "${word[0]}" || continue
    port="$(sed -n "s/^${word[2]}=\([0-9][0-9]*\)\$/\1/p" "$worktree_dir/.env.ports")"
    if [ -z "$port" ] || ! rewrite_port "$worktree_dir/${word[0]}" "${word[1]}" "$port"; then
      echo "Error: could not put ${word[2]} in ${word[1]} of ${word[0]} (no such port, key or port in its value); partial worktree: $worktree_dir" >&2; return 1
    fi
  done

  provisioned_env_hashes record "$worktree_dir" || return 1
  if ! rm -f "$marker"; then
    echo "Error: could not clear the provisioning marker $marker; partial worktree: $worktree_dir" >&2
    return 1
  fi
  echo "Worktree ready: $worktree_dir"
  echo "Branch: $branch$from"
  [ -z "$ports" ] || echo "$ports"
  (( ${#SUBMODULE_WARNINGS[@]} == 0 )) || printf '%s\n' "${SUBMODULE_WARNINGS[@]}"
}

# ask_remote <dir> <git arguments>...: the one way a verb pushes or asks a remote what it holds, no password prompt.
# An HTTP(S) transfer under 1000 bytes a second for two minutes ends as a failure; the bound runs only while git
# transfers, so never against a pre-push hook, and SSH keeps the user's own settings.
ask_remote() {
  GIT_TERMINAL_PROMPT=0 git -c http.lowSpeedLimit=1000 -c http.lowSpeedTime=120 -C "$@" < /dev/null
}

# push_remote <dir> <branch>: print the remote <branch> goes to, its upstream's or origin; status 1 prints why none serves.
push_remote() {
  local name url
  name="$(git -C "$1" config "branch.$2.remote" 2>/dev/null)" || name=""
  [[ -n "$name" && "$name" != . ]] || name=origin
  if ! url="$(git -C "$1" remote get-url --push "$name" 2>/dev/null)"; then echo "$1 has no remote named $name"; return 1; fi
  # A submodule once cloned from the main checkout's copy: what lands there has reached no remote.
  [[ "$url/" != "$ROOT/"* ]] || { echo "$name of $1 is the main checkout's copy, $url"; return 1; }
  echo "$name"
}

# pushed_pins <dir> <branch> <remote>: one `<sha> <path>` line per gitlink a commit the remote lacks would carry, newest first.
pushed_pins() {
  git -C "$1" -c core.quotePath=false -c log.showRoot=true log --format= --raw --no-abbrev --no-renames -m \
    --ignore-submodules=none "refs/heads/$2" --not --remotes="$3" |
    awk -F'\t' '$1 ~ /^:[0-7]+ 160000 / { split($1, f, " "); if (!seen[f[4], $2]++) print f[4], $2 }'
}

# pin_tracked <clone> <sha>: whether a branch last seen on the clone's remote holds the commit.
pin_tracked() {
  local head remote
  head="$(git -C "$1" symbolic-ref -q --short HEAD)" || head=""
  remote="$(push_remote "$1" "$head")" &&
    [ -n "$(git -C "$1" for-each-ref --count=1 --contains "$2" "refs/remotes/$remote" 2>/dev/null)" ]
}

# pin_served <clone> <sha>: ask the remote itself, never a tracking ref it may have dropped or rewritten since: a
# branch holding the commit, or a ref on it, a tag's too.
pin_served() {
  local head remote
  head="$(git -C "$1" symbolic-ref -q --short HEAD)" || head=""
  remote="$(push_remote "$1" "$head")" || return 1
  if ask_remote "$1" fetch -q --prune --no-tags --no-recurse-submodules "$remote" >&2 && pin_tracked "$1" "$2"; then return 0; fi
  ask_remote "$1" ls-remote "$remote" | awk -v sha="$2" '$1 == sha { found = 1 } END { exit !found }'
}

# push_pin <path> <clone> <other clone> <sha>: bring a submodule commit to its remote unless it is there, pushing the
# branch checked out in the clone that holds it. On status 1 PUSH_STATE and PUSH_NOTE say why the parent stays.
push_pin() {
  local path="$1" sha="$4" clone head other state="" note="no checkout here has it on a branch"
  local -a clones=()
  # A directory never populated is its parent's checkout to git.
  [ ! -e "$2/.git" ] || clones+=("$2")
  [[ "$3" == "$2" || ! -e "$3/.git" ]] || clones+=("$3")
  for clone in "${clones[@]+"${clones[@]}"}"; do pin_served "$clone" "$sha" && return 0; done
  for clone in "${clones[@]+"${clones[@]}"}"; do
    head="$(git -C "$clone" symbolic-ref -q --short HEAD)" && git -C "$clone" merge-base --is-ancestor "$sha" HEAD 2>/dev/null || continue
    other="$2"; [[ "$clone" != "$2" ]] || other="$3"
    push_branch "$clone" "$head" "$other"
    if [[ "$PUSH_STATE" == pushed ]]; then echo "Submodule pushed first: $path, $PUSH_NOTE"; return 0; fi
    [[ "$state" == failed ]] || { state="$PUSH_STATE"; note="$PUSH_NOTE"; }
  done
  PUSH_STATE="${state:-failed}" PUSH_NOTE="submodule $path at ${sha:0:12} is not on its remote: $note"
  return 1
}

# push_branch <dir> <branch> <other dir>: push <branch> of the repository at <dir>, the one way a verb pushes;
# <other dir> is the other checkout of it whose submodules may hold a commit to push first. Its status is always 0,
# since the commit stands: PUSH_STATE is pushed, held (a push only the user orders) or failed (one that was due),
# PUSH_NOTE the words for it.
PUSH_STATE="" PUSH_NOTE=""
push_branch() {
  local dir="$1" branch="$2" other="$3" ref="refs/heads/$2" remotes remote pins pin path n log row range rc=0
  local -a upstream=()
  PUSH_STATE=held
  [[ "$PUSH" == on ]] || { PUSH_NOTE="push = off in $SETTINGS"; return 0; }
  # The push writes the branch's own name on the remote, so this one test judges both.
  case "$branch" in main|master) PUSH_NOTE="$branch goes out only on the user's order"; return 0 ;; esac
  if ! remotes="$(git -C "$dir" remote)"; then PUSH_STATE=failed PUSH_NOTE="could not read the remotes of $dir"; return 0; fi
  [ -n "$remotes" ] || { PUSH_NOTE="$dir has no remote"; return 0; }
  PUSH_STATE=failed
  if ! remote="$(push_remote "$dir" "$branch")"; then PUSH_NOTE="$remote"; return 0; fi
  if ! pins="$(pushed_pins "$dir" "$branch" "$remote")" || ! n="$(git -C "$dir" rev-list --count "$ref" --not --remotes="$remote")"; then
    PUSH_NOTE="could not list the commits $remote lacks"; return 0
  fi
  while read -r pin path <&3; do
    [ -z "$pin" ] || push_pin "$path" "$dir/$path" "$other/$path" "$pin" || return 0
  done 3<<< "$pins"
  PUSH_STATE=failed
  if ! git -C "$dir" config "branch.$branch.merge" > /dev/null || ! git -C "$dir" show-ref --verify -q "refs/remotes/$remote/$branch"; then
    upstream=(--set-upstream)
  fi
  # A file, never $( ): a hook's background child would hold the pipe open.
  log="$(mktemp)" || { PUSH_NOTE="no temporary file for git's output"; return 0; }
  # Neither a configured followTags nor a recursive submodule push widens it.
  ask_remote "$dir" push --porcelain --no-follow-tags --recurse-submodules=no "${upstream[@]+"${upstream[@]}"}" \
    "$remote" "$ref:$ref" > "$log" 2>&1 || rc=$?
  row="$(awk -F'\t' -v refs="$ref:$ref" '$2 == refs { print $1 "\t" $3 }' "$log")"
  # What the hooks and the remote said, without git's own report.
  awk -F'\t' -v refs="$ref:$ref" '$2 != refs && !/^(To |Done$|branch .* set up to track |hint: |error: failed to push some refs )/' "$log" > "$log.said" || :
  cat "$log.said" >&2
  if [ "$rc" -eq 0 ]; then
    case "$row" in
      $' \t'*) range="${row#*$'\t'}"; n="$(git -C "$dir" rev-list --count "$range")" || n='?' ;;
      =*) n=0 ;;
    esac
    PUSH_STATE=pushed PUSH_NOTE="$branch to $remote/$branch ($n commits)"
  else
    case "$row" in
      *'fetch first'*|*non-fast-forward*) PUSH_NOTE="$remote/$branch holds commits $branch lacks" ;;
      *) PUSH_NOTE="$(awk -v row="${row#*$'\t'}" '/^fatal: / && fatal == "" { fatal = $0 } NF { last = $0 }
           END { print fatal != "" ? fatal : row != "" ? row : last }' "$log.said")"
         PUSH_NOTE="${PUSH_NOTE:-git gave no reason (exit $rc)}" ;;
    esac
  fi
  rm -f "$log" "$log.said"
}

# push_report <committed|merged|landed> <branch>: the last line of a verb that moved <branch>; status 3 when the
# push was due and failed.
push_report() {
  case "$PUSH_STATE" in
    pushed) echo "Pushed: $PUSH_NOTE" ;;
    held) echo "Not pushed: $PUSH_NOTE" ;;
    failed) echo "Error: $1 on $2, but the push failed: $PUSH_NOTE" >&2; return 3 ;;
  esac
}

# drop_remote_branch <remote> <branch>: delete a landed flight's branch on the remote while the remote's
# main-branch holds the very commit it stands on, a lease on that commit.
drop_remote_branch() {
  local at="$1/$2" rows sha ref held="" landed=""
  [[ "$PUSH" == on ]] || { echo "Remote branch kept: $at (push = off in $SETTINGS)"; return 0; }
  [[ "$PUSH_STATE" != failed ]] || { echo "Remote branch kept: $at ($MAIN_BRANCH is not pushed)"; return 0; }
  if ! rows="$(ask_remote "$ROOT" ls-remote "$1" "refs/heads/$2" "refs/heads/$MAIN_BRANCH")"; then
    echo "Error: could not ask $1 for its branches (see git above); remote branch kept: $at" >&2; return 1
  fi
  while read -r sha ref; do
    case "$ref" in "refs/heads/$2") held="$sha" ;; "refs/heads/$MAIN_BRANCH") landed="$sha" ;; esac
  done <<< "$rows"
  [ -n "$held" ] || return 0
  if [ -z "$landed" ] || ! git -C "$ROOT" merge-base --is-ancestor "$held" "$landed" 2>/dev/null; then
    echo "Remote branch kept: $at (its ${held:0:12} is not proven to be in $1/$MAIN_BRANCH)"; return 0
  fi
  if ! ask_remote "$ROOT" push -q --no-follow-tags --recurse-submodules=no "--force-with-lease=refs/heads/$2:$held" "$1" ":refs/heads/$2" >&2; then
    echo "Error: deleting $at failed (see git above); remote branch kept" >&2; return 1
  fi
  echo "Remote branch deleted: $at"
}

# Remove a clean worktree. --force is passed only once the worktree is proven clean and every submodule in
# it holds no work its private Git directory alone keeps: its status clean or only staged deletions (a
# half-populated checkout), no stash, and every local commit on a remote branch, a tag or in ROOT's copy.
cmd_remove() {
  local name="$1"
  shift
  local delete_branch="" discard="" status unsafe gitdir head remote="" rc=0
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --delete-branch) delete_branch=1 ;;
      --discard)
        [[ "$DISCARD" == on ]] || { echo "Error: --discard is off in this project, discarding is gitter's; nothing removed" >&2; return 2; }
        discard=1 ;;
      *) echo "Error: unknown removal option: $1; nothing removed" >&2; return 2 ;;
    esac
    shift
  done
  local branch="${BRANCH_PREFIX}/${name}" worktree_dir="${ROOT}/.worktrees/${name}"

  if [ -d "$worktree_dir" ]; then
    if ! is_flight "$worktree_dir" || ! gitdir="$(git -C "$worktree_dir" rev-parse --absolute-git-dir)"; then
      echo "Error: $worktree_dir is no worktree (prune clears a leftover directory); nothing removed" >&2; return 1
    fi
    if [ -e "$gitdir/locked" ]; then
      echo "Error: worktree is locked ($(cat "$gitdir/locked")); its keeper unlocks it; nothing removed: $worktree_dir" >&2; return 1
    fi
    # It may sit on another branch than its name's: read it while the worktree exists.
    if head="$(git -C "$worktree_dir" symbolic-ref -q --short HEAD)" && [ "$head" != "$MAIN_BRANCH" ]; then branch="$head"; fi
    if [[ -z "$discard" ]]; then
      # Exclude only recorded bytes still matching, including gitignored env files; later edits refuse
      # removal before Git status or any teardown.
      provisioned_env_hashes check "$worktree_dir" || return 1
      provisioned_env_excludes "$worktree_dir"
      if ! status="$(git -C "$worktree_dir" status --porcelain --untracked-files=all \
        -- . "${PROVISIONED_EXCLUDES[@]+"${PROVISIONED_EXCLUDES[@]}"}")"; then
        echo "Error: could not inspect worktree; nothing removed: $worktree_dir" >&2; return 1
      fi
      if [[ -n "$status" ]]; then
        echo "Error: dirty worktree refused; gitter decides on discarding it; nothing removed: $worktree_dir" >&2; return 1
      fi
      # shellcheck disable=SC2016 # expanded by each submodule's shell, not this one
      if ! unsafe="$(env MAIN_CHECKOUT="$ROOT" git -C "$worktree_dir" submodule foreach --quiet --recursive '
          s="$(git status --porcelain --untracked-files=all)" || exit 1
          if [ -n "$(printf "%s\n" "$s" | grep -v "^D  " | grep -v "^\$")" ]; then echo "$displaypath (uncommitted)"; fi
          if git rev-parse -q --verify refs/stash >/dev/null; then echo "$displaypath (stash)"; fi
          commits="$(git rev-list HEAD --branches --not --remotes --tags)" || exit 1
          for c in $commits; do
            git -C "$MAIN_CHECKOUT/$displaypath" cat-file -e "$c^{commit}" 2>/dev/null && continue
            echo "$displaypath (commit $c on no remote branch)"; break
          done')"; then
        echo "Error: could not inspect submodule state; nothing removed: $worktree_dir" >&2; return 1
      fi
      if [[ -n "$unsafe" ]]; then
        echo "Error: submodule work only this worktree holds: ${unsafe//$'\n'/, }; nothing removed: $worktree_dir" >&2; return 1
      fi
    fi
    if ! git -C "$ROOT" worktree remove --force "$worktree_dir"; then
      echo "Error: worktree removal failed; nothing removed: $worktree_dir" >&2; return 1
    fi
    echo "Worktree removed: $worktree_dir"
  else
    echo "No worktree found: $worktree_dir"
  fi

  # The worktree is gone by now: a refused deletion (an unmerged branch) is reported non-zero after the
  # ports and the stack are cleaned, never instead of cleaning them.
  if [ -z "$delete_branch" ]; then
    echo "Branch kept: $branch (pass --delete-branch to delete)"
  else
    # Only a flight's own branch, once pushed, is this script's to delete on the remote; read before its settings go.
    if [[ "$branch" == "${BRANCH_PREFIX}/${name}" ]] && remote="$(push_remote "$ROOT" "$branch")"; then
      git -C "$ROOT" show-ref --verify -q "refs/remotes/$remote/$branch" ||
        [ "$(git -C "$ROOT" config "branch.$branch.merge")" = "refs/heads/$branch" ] || remote=""
    else
      remote=""
    fi
    # Judged by what the main checkout holds: `branch -d` would judge a pushed branch by its upstream, which
    # holds an unlanded one and lacks a landed one's last commits.
    if git -C "$ROOT" merge-base --is-ancestor "refs/heads/$branch" HEAD && git -C "$ROOT" branch -q -D "$branch"; then
      echo "Branch deleted: $branch"
      [ -z "$remote" ] || drop_remote_branch "$remote" "$branch" || rc=1
    else
      echo "Error: branch deletion failed (unmerged?), branch kept: $branch" >&2; rc=1
    fi
  fi
  free_ports "$name" || rc=1
  nuke_flight_stack "$name" || rc=1
  if [ "$rc" -ne 0 ]; then
    echo "Error: cleanup of $name finished with failures (see above)" >&2
    return "$rc"
  fi
  echo "Flight cleaned up: $name"
}

# A worktree's uncommitted changes, submodule content included; extra arguments are pathspecs to exclude.
land_status() {
  git -C "$1" status --porcelain --untracked-files=all --ignore-submodules=none -- . "${@:2}"
}

# gitlink_rows <worktree>: one `<pin> <path>` line per submodule whose checkout differs from its
# gitlink at HEAD (the full pin sha; ignore = dirty overridden); a submodule never populated has no row.
gitlink_rows() {
  local rows meta path
  rows="$(git -C "$1" -c core.quotePath=false diff-index --raw --no-abbrev --ignore-submodules=none HEAD)" || return 1
  while IFS=$'\t' read -r meta path; do
    [[ "$meta" == ':160000 160000 '* ]] || continue
    meta="${meta#:160000 160000 }"; printf '%s %s\n' "${meta%% *}" "$path"
  done <<< "$rows"
}

# pin_guard <worktree> <branch> [<path>...]: refuse in one stderr line when a submodule's checkout is
# behind its pin at HEAD, since staging it would roll the pin back: any submodule's for land, the named
# paths' for commit. A checkout ahead of or diverged from its pin is the flight's own work and passes;
# an ancestry check that cannot run refuses.
pin_guard() {
  local wt="$1" branch="$2" undone="nothing committed" rows pin path sha rc
  shift 2
  [[ $# -gt 0 ]] || undone="nothing landed"
  if ! rows="$(gitlink_rows "$wt")"; then
    echo "Error: could not compare the submodule checkouts in $wt with their pins on $branch; $undone" >&2; return 1
  fi
  while read -r pin path <&3; do
    [ -n "$pin" ] || continue
    [[ $# -eq 0 ]] || in_list "$path" "$@" || continue
    if [ ! -e "$wt/$path/.git" ] || ! sha="$(git -C "$wt/$path" rev-parse -q --verify HEAD)"; then
      echo "Error: could not read the checkout of $path in $wt; $undone" >&2; return 1
    fi
    [ "$sha" != "$pin" ] || continue
    rc=0; git -C "$wt/$path" merge-base --is-ancestor "$sha" "$pin" 2>/dev/null || rc=$?
    # A merge fetches nothing into the worktree's copy, so the pin may be missing there: ask the
    # main checkout's clone.
    if (( rc > 1 )) && [ -e "$ROOT/$path/.git" ]; then
      rc=0; git -C "$ROOT/$path" merge-base --is-ancestor "$sha" "$pin" 2>/dev/null || rc=$?
    fi
    case "$rc" in
      0) echo "Error: $path is checked out at ${sha:0:12}, behind its pin ${pin:0:12} on $branch; committing it would roll the pin back — run git -C $wt submodule update -- $path; $undone" >&2
         return 1 ;;
      1) ;;
      *) echo "Error: could not tell whether $path at ${sha:0:12} is behind its pin ${pin:0:12} on $branch (object missing?); $undone" >&2
         return 1 ;;
    esac
  done 3<<< "$rows"
}

# land_ready <name> <branch>: ROOT is on main-branch and <branch> holds all of it, so a fast-forward can land it.
land_ready() {
  local cur rc=0
  if ! cur="$(git -C "$ROOT" symbolic-ref -q --short HEAD)" || [ "$cur" != "$MAIN_BRANCH" ]; then
    echo "Error: the main checkout is on ${cur:-a detached HEAD}, not $MAIN_BRANCH; nothing landed" >&2; return 1
  fi
  git -C "$ROOT" merge-base --is-ancestor "$MAIN_BRANCH" "$2" || rc=$?
  case "$rc" in
    0) ;;
    1) echo "Error: $MAIN_BRANCH has commits $2 lacks; run sync $1 first; $2 keeps its commits; nothing landed" >&2
       return 1 ;;
    *) echo "Error: could not compare $MAIN_BRANCH with $2; nothing landed" >&2; return 1 ;;
  esac
}

# land_check <worktree>: the project's check on everything the worktree would land, leftovers included.
land_check() {
  local wt="$1" p was
  local -a paths=()
  while IFS= read -r -d '' p; do paths+=("$p"); done < <(
    git -C "$wt" diff --name-only -z --no-renames --ignore-submodules=dirty "$MAIN_BRANCH" -- . "${PROVISIONED_EXCLUDES[@]+"${PROVISIONED_EXCLUDES[@]}"}" &&
      git -C "$wt" ls-files -z --others --exclude-standard -- . "${PROVISIONED_EXCLUDES[@]+"${PROVISIONED_EXCLUDES[@]}"}" && printf '/whole\0')
  # A marker no relative path can be proves both lists were read to their end.
  if [[ ${#paths[@]} -eq 0 || "${paths[${#paths[@]}-1]}" != /whole ]]; then
    echo "Error: could not list what $wt would land (see git above); nothing landed" >&2; return 1
  fi
  unset "paths[${#paths[@]}-1]"
  [[ ${#paths[@]} -gt 0 ]] || return 0
  was="$(land_state "$wt" "${paths[@]}")"
  run_check "nothing landed" "$wt" "$MAIN_BRANCH" "${paths[@]}" || return 1
  if [ "$(land_state "$wt" "${paths[@]}")" != "$was" ]; then
    echo "Error: $wt changed while the check ran; nothing landed" >&2; return 1
  fi
}

# land_state <worktree> <path>...: its commit, its status and the content of the files named.
land_state() {
  git -C "$1" rev-parse HEAD
  land_status "$1" "${PROVISIONED_EXCLUDES[@]+"${PROVISIONED_EXCLUDES[@]}"}"
  content_sums "$@"
}

# Land a flight: run the project's check on what would land, commit its leftover work when -m names a
# message, fast-forward main-branch in the main checkout to its branch, then remove the worktree and delete
# the branch, main-branch pushed in between while the worktree's submodules still hold what it may have to push
# first. Anything but a fast-forward is refused, the branch keeping its commits: `sync` brings it up to
# main-branch. A submodule checkout behind its pin is refused before anything is staged (pin_guard).
cmd_land() {
  local name="$1"
  shift
  local msg=""
  while [[ $# -gt 0 ]]; do
    case "$1" in
      -m)
        if [[ $# -lt 2 ]]; then echo "Error: -m needs a message; nothing landed" >&2; return 2; fi
        msg="$2"; shift ;;
      *) echo "Error: unknown land option: $1; nothing landed" >&2; return 2 ;;
    esac
    shift
  done
  local branch="${BRANCH_PREFIX}/${name}" worktree_dir="${ROOT}/.worktrees/${name}"
  local head status was rc=0
  if ! is_flight "$worktree_dir"; then
    echo "Error: no worktree at $worktree_dir; nothing landed" >&2; return 1
  fi
  if ! head="$(git -C "$worktree_dir" symbolic-ref -q --short HEAD)" || [ "$head" != "$branch" ]; then
    echo "Error: $worktree_dir is on ${head:-a detached HEAD}, not its own branch $branch; nothing landed" >&2; return 1
  fi
  if git -C "$worktree_dir" rev-parse -q --verify MERGE_HEAD >/dev/null; then
    echo "Error: a merge is in progress in $worktree_dir (MERGE_HEAD); nothing landed" >&2; return 1
  fi
  # The env files create provisioned hold this worktree's ports: never committed, never dirt.
  provisioned_env_paths
  provisioned_env_excludes "$worktree_dir"
  if ! status="$(land_status "$worktree_dir" "${PROVISIONED_EXCLUDES[@]+"${PROVISIONED_EXCLUDES[@]}"}")"; then
    echo "Error: could not inspect $worktree_dir; nothing landed" >&2; return 1
  fi
  if [[ -n "$status" ]]; then
    if [[ -z "$msg" ]]; then
      echo "Error: $worktree_dir has uncommitted changes; pass -m <message> to commit them; nothing landed" >&2; return 1
    fi
    pin_guard "$worktree_dir" "$branch" || return 1
  fi
  land_ready "$name" "$branch" || return 1
  if [ -n "$CHECK" ]; then
    land_check "$worktree_dir" || return 1
    land_ready "$name" "$branch" || return 1
  fi
  if [[ -n "$status" ]]; then
    if ! git -C "$worktree_dir" add -A -- . "${PROVISIONED_EXCLUDES[@]+"${PROVISIONED_EXCLUDES[@]}"}"; then
      echo "Error: could not stage the changes in $worktree_dir; nothing landed" >&2; return 1
    fi
    if ! git -C "$worktree_dir" diff --cached --quiet && ! git -C "$worktree_dir" commit -q -m "$msg"; then
      echo "Error: commit failed in $worktree_dir (its changes stay staged); nothing landed" >&2; return 1
    fi
    # git add stages no edit inside a submodule: what is left is work the commit could not take.
    if ! status="$(land_status "$worktree_dir" "${PROVISIONED_EXCLUDES[@]+"${PROVISIONED_EXCLUDES[@]}"}")"; then
      echo "Error: could not inspect $worktree_dir after the commit; nothing landed" >&2; return 1
    fi
    if [[ -n "$status" ]]; then
      echo "Error: $worktree_dir is still dirty after the commit (work inside a submodule?): ${status//$'\n'/, }; nothing landed" >&2
      return 1
    fi
  fi
  was="$(git -C "$ROOT" rev-parse -q --verify HEAD)" || was=""
  if ! git -C "$ROOT" merge --ff-only -q "$branch"; then
    echo "Error: fast-forward of $MAIN_BRANCH to $branch refused (see git above); nothing landed" >&2; return 1
  fi
  echo "Landed: $branch on $MAIN_BRANCH"
  [ "$(git -C "$ROOT" rev-parse -q --verify HEAD)" = "$was" ] || push_branch "$ROOT" "$MAIN_BRANCH" "$worktree_dir"
  land_close "$name" "$branch" "$worktree_dir" || rc=1
  push_report landed "$MAIN_BRANCH" || rc=$?
  return "$rc"
}

# land_close <name> <branch> <worktree>: remove a landed flight's worktree and branch, or keep a locked one.
land_close() {
  local name="$1" branch="$2" worktree_dir="$3" gitdir
  if ! gitdir="$(git -C "$worktree_dir" rev-parse --absolute-git-dir)"; then
    echo "Error: $branch landed on $MAIN_BRANCH, but its worktree's Git directory is unreadable; worktree kept: $worktree_dir" >&2
    return 1
  fi
  if [ -e "$gitdir/locked" ]; then
    echo "Worktree kept (locked): $worktree_dir — $(cat "$gitdir/locked")"
    echo "Branch kept: $branch"
    return 0
  fi
  if ! cmd_remove "$name" --delete-branch; then
    echo "Error: $branch landed on $MAIN_BRANCH, but closing its worktree failed (see above)" >&2; return 1
  fi
}

# sync_unstash <worktree> <stash sha>: pop the stash sync pushed, found by its sha, since every worktree
# shares one stash list. On failure SYNC_STASH names the entry still holding the work.
SYNC_STASH=""
sync_unstash() {
  local ref
  ref="$(git -C "$1" stash list --format='%gd %H' | awk -v h="$2" '$2 == h { print $1; exit }')"
  SYNC_STASH="${ref:-the stash} (${2:0:12})"
  [ -n "$ref" ] && git -C "$1" stash pop -q "$ref" >&2
}

# follow_pins <worktree> <pre-merge commit>: a merge moves a gitlink, never its checkout. Bring each
# submodule still clean at its pre-merge pin to the merged one; a submodule with commits or edits of
# its own stays as it is. Prints the submodules left behind their pin, comma-separated, or nothing.
follow_pins() {
  local wt="$1" pre="$2" rows pin path sha st lagging=""
  if ! rows="$(gitlink_rows "$wt")"; then echo "the submodule checkouts (unreadable)"; return 0; fi
  while read -r pin path <&3; do
    [[ -n "$pin" && -e "$wt/$path/.git" ]] || continue
    sha="$(git -C "$wt/$path" rev-parse -q --verify HEAD)" || continue
    [ "$sha" = "$(git -C "$wt" rev-parse -q --verify "$pre:$path")" ] || continue
    if ! st="$(git -C "$wt/$path" status --porcelain --untracked-files=all)"; then
      lagging+=", $path (status unreadable)"; continue
    fi
    [ -z "$st" ] || continue
    git -C "$wt" submodule --quiet update --recursive -- "$path" >&2 || init_from_main_clone "$wt" "" "$path" >&2 || lagging+=", $path at ${sha:0:12} behind its pin ${pin:0:12}"
  done 3<<< "$rows"
  printf '%s' "${lagging#, }"
}

# Sync a flight: merge MAIN_BRANCH into its branch, never a rebase, its uncommitted and untracked
# work stashed around the merge, the env files create provisioned left in place and each clean
# submodule brought to its merged pin, then push the branch. A conflict aborts the merge and restores the work, the branch
# unchanged.
cmd_sync() {
  local name="$1"
  local branch="${BRANCH_PREFIX}/${name}"
  local worktree_dir="${ROOT}/.worktrees/${name}"
  local head n status old pre lagging stash="" conflicts rc=0
  if ! is_flight "$worktree_dir"; then
    echo "Error: no worktree at $worktree_dir; nothing synced" >&2; return 1
  fi
  if ! head="$(git -C "$worktree_dir" symbolic-ref -q --short HEAD)" || [ "$head" != "$branch" ]; then
    echo "Error: $worktree_dir is on ${head:-a detached HEAD}, not its own branch $branch; nothing synced" >&2; return 1
  fi
  if git -C "$worktree_dir" rev-parse -q --verify MERGE_HEAD >/dev/null; then
    echo "Error: a merge is in progress in $worktree_dir (MERGE_HEAD); nothing synced" >&2; return 1
  fi
  if ! n="$(git -C "$worktree_dir" rev-list --count "${branch}..${MAIN_BRANCH}")"; then
    echo "Error: could not compare $branch with $MAIN_BRANCH; nothing synced" >&2; return 1
  fi
  if [ "$n" -eq 0 ]; then
    echo "$branch is current with $MAIN_BRANCH"; return 0
  fi
  if ! pre="$(git -C "$worktree_dir" rev-parse -q --verify HEAD)"; then
    echo "Error: could not read the tip of $branch; nothing synced" >&2; return 1
  fi
  provisioned_env_paths
  provisioned_env_excludes "$worktree_dir"
  if ! status="$(land_status "$worktree_dir" "${PROVISIONED_EXCLUDES[@]+"${PROVISIONED_EXCLUDES[@]}"}")"; then
    echo "Error: could not inspect $worktree_dir; nothing synced" >&2; return 1
  fi
  if [[ -n "$status" ]]; then
    old="$(git -C "$worktree_dir" rev-parse -q --verify refs/stash)" || old=""
    if ! git -C "$worktree_dir" stash push -q --include-untracked -m "worktree.sh sync $name" \
      -- . "${PROVISIONED_EXCLUDES[@]+"${PROVISIONED_EXCLUDES[@]}"}" >&2; then
      echo "Error: could not stash the uncommitted work in $worktree_dir (see git above); nothing synced" >&2; return 1
    fi
    stash="$(git -C "$worktree_dir" rev-parse -q --verify refs/stash)" || stash=""
    [ "$stash" != "$old" ] || stash=""
    # stash takes no edit inside a submodule: what is left would ride into the merge.
    if ! status="$(land_status "$worktree_dir" "${PROVISIONED_EXCLUDES[@]+"${PROVISIONED_EXCLUDES[@]}"}")" || [[ -n "$status" ]]; then
      if [ -n "$stash" ] && ! sync_unstash "$worktree_dir" "$stash"; then
        echo "Error: $worktree_dir is still dirty after the stash (work inside a submodule?), and restoring the stashed work conflicted: it stays in $SYNC_STASH; nothing synced" >&2; return 1
      fi
      echo "Error: $worktree_dir is still dirty after the stash (work inside a submodule?): ${status//$'\n'/, }; nothing synced" >&2; return 1
    fi
  fi
  if ! git -C "$worktree_dir" merge -q --no-edit "$MAIN_BRANCH" >&2; then
    if ! git -C "$worktree_dir" rev-parse -q --verify MERGE_HEAD >/dev/null; then
      conflicts="merge refused (see git above)"
    else
      conflicts="$(git -C "$worktree_dir" diff --name-only --diff-filter=U)"
      conflicts="conflicts in ${conflicts//$'\n'/, }"
      if ! git -C "$worktree_dir" merge --abort >&2; then
        echo "Error: merging $MAIN_BRANCH into $branch: $conflicts, and merge --abort failed${stash:+; the uncommitted work stays in stash ${stash:0:12}}: $worktree_dir" >&2
        return 1
      fi
    fi
    if [ -n "$stash" ] && ! sync_unstash "$worktree_dir" "$stash"; then
      echo "Error: merging $MAIN_BRANCH into $branch: $conflicts, $branch unchanged; restoring the stashed work conflicted: it stays in $SYNC_STASH; nothing synced" >&2
      return 1
    fi
    echo "Error: merging $MAIN_BRANCH into $branch: $conflicts; $branch unchanged; nothing synced" >&2
    return 1
  fi
  lagging="$(follow_pins "$worktree_dir" "$pre")"
  if [ -n "$stash" ] && ! sync_unstash "$worktree_dir" "$stash"; then
    echo "Error: $branch synced with $MAIN_BRANCH ($n commits), but restoring the stashed work conflicted: it stays in $SYNC_STASH, markers left in $worktree_dir${lagging:+; behind their pin: $lagging}" >&2
    rc=1
  elif [ -n "$lagging" ]; then
    echo "Error: $branch synced with $MAIN_BRANCH ($n commits), but not every submodule followed its pin: $lagging (see git above) — run git -C $worktree_dir submodule update" >&2
    rc=1
  else
    echo "Synced $branch with $MAIN_BRANCH: $n commits"
  fi
  push_branch "$worktree_dir" "$branch" "$ROOT"
  push_report merged "$branch" || rc=$?
  return "$rc"
}

cmd_prune() {
  # Remove ORPHANED worktree directories: present on disk but not a registered
  # git worktree AND with no residue dir ({residue}/{name}/,
  # where a flight keeps its reviews, ports and logs). Registered-but-inactive
  # worktrees are reported, never auto-removed (may hold uncommitted work).
  if ! git -C "$ROOT" worktree prune; then
    echo "Error: worktree record pruning failed; no directories removed" >&2
    return 1
  fi

  # NUL-delimited porcelain preserves complete paths, including spaces/newlines.
  # A failed or empty enumeration is unknown registration, never an orphan list.
  local registered_file record path canonical
  local -a registered=()
  registered_file="$(mktemp)" || return 1
  if ! git -C "$ROOT" worktree list --porcelain -z > "$registered_file"; then
    rm -f "$registered_file"
    echo "Error: could not enumerate worktree registration; no directories removed" >&2
    return 1
  fi
  while IFS= read -r -d '' record; do
    case "$record" in
      'worktree '*)
        path="${record#worktree }"
        if [[ "$path" != /* ]] || ! canonical="$(cd "$path" && pwd -P)"; then
          rm -f "$registered_file"
          echo "Error: unresolved worktree registration: $path; no directories removed" >&2
          return 1
        fi
        registered+=("$canonical") ;;
    esac
  done < "$registered_file"
  rm -f "$registered_file"
  if [[ ${#registered[@]} -eq 0 ]]; then
    echo "Error: empty worktree registration enumeration; no directories removed" >&2
    return 1
  fi

  local pruned=0 failed=0
  local -a nuke_failed=()
  for d in "${ROOT}/.worktrees"/*/; do
    [ -d "$d" ] || continue
    local name
    name="$(basename "$d")"
    [[ "$name" == .* ]] && continue

    if [[ -L "${d%/}" ]]; then
      echo "SKIP: $name (symlink; registration unknown)"
      continue
    fi
    canonical="$(cd "$d" && pwd -P)" || return 1
    local is_registered=0
    for path in "${registered[@]}"; do
      [[ "$canonical" != "$path" ]] || is_registered=1
    done
    if (( is_registered )); then
      # Registered worktree with no active flight → possible abandon. Report only.
      [ -d "${RESIDUE}/${name}" ] || echo "REGISTERED-NO-DOCS: $name (registered worktree, no residue dir ${RESIDUE}/${name}/ — inspect; not auto-removed)"
      continue
    fi

    # A foreign/stale Git checkout is not proven safe to recursively delete.
    if [[ -e "$d/.git" || -L "$d/.git" ]]; then
      echo "SKIP: $name (Git metadata present; registration unknown)"
      continue
    fi
    # Unregistered leftover directory
    if [ -d "${RESIDUE}/${name}" ]; then
      echo "SKIP: $name (unregistered but has residue dir ${RESIDUE}/${name}/ — inspect manually)"
      continue
    fi

    # Release the allocation BEFORE deleting: a failed release keeps the directory,
    # so the next prune retries it instead of stranding the allocation.
    if ! free_ports "$name"; then
      echo "Error: port allocation release failed for $name; directory kept: $d" >&2
      failed=$((failed + 1))
      continue
    fi
    rm -rf "$d"
    # The directory is gone, so a failed teardown is named at the end, never allowed to end the loop.
    nuke_flight_stack "$name" || nuke_failed+=("$name")
    echo "PRUNED: $name (orphaned worktree dir)"
    pruned=$((pruned + 1))
  done
  echo "Prune complete: $pruned orphaned worktree(s) removed."
  local rc=0
  if (( failed )); then
    echo "Error: $failed orphaned worktree(s) kept: port allocation release failed" >&2
    rc=1
  fi
  if (( ${#nuke_failed[@]} )); then
    local names
    printf -v names '%s, ' "${nuke_failed[@]}"
    echo "Error: stack teardown failed for ${#nuke_failed[@]} pruned worktree(s): ${names%, }" >&2
    rc=1
  fi
  return "$rc"
}

cmd_list() {
  local name="${1:-}" worktree_dir script
  if [ -z "$name" ]; then
    git -C "$ROOT" worktree list
  else
    worktree_dir="${ROOT}/.worktrees/${name}"
    if [ ! -d "$worktree_dir" ]; then
      echo "No worktree for flight: $name"
      return 0
    fi
    echo "=== Flight: $name ==="
    echo "  Branch: $(git -C "$worktree_dir" symbolic-ref -q --short HEAD || echo 'a detached HEAD')"
    echo "  Path: $worktree_dir"
    if [ -f "$worktree_dir/.env.ports" ]; then
      echo "  Ports:"
      sed -n 's/^\([A-Z][A-Z0-9_]*_PORT=.*\)/    \1/p' "$worktree_dir/.env.ports"
    fi
  fi
  [ -n "$PORTS" ] || return 0
  script="$(project_script "$PORTS")" || return 1
  echo ""
  echo "=== Port Allocations ==="
  "$script" list
}

commit_refuse() { echo "Error: ${1//$'\n'/ }; nothing committed" >&2; exit 1; }

# in_list <word> [<item>...]: whether an item is exactly the word.
in_list() {
  local want="$1" item
  shift
  for item in "$@"; do [[ "$item" != "$want" ]] || return 0; done
  return 1
}

# commit_is_ours <dir>: the main checkout, or a linked worktree of it under .worktrees/.
commit_is_ours() {
  local root; root="$(cd "$ROOT" && pwd -P)"
  [[ "$1" == "$root" ]] || { [[ "$1" == "$root/.worktrees/"* ]] &&
    [ "$(git -C "$1" rev-parse --path-format=absolute --git-common-dir)" = "$(git -C "$ROOT" rev-parse --path-format=absolute --git-common-dir)" ]; }
}

# commit_dir <dir>: set COMMIT_DIR to the checkout's physical path and COMMIT_TREE to the one of ours that
# is it or holds it as a submodule; any other directory is refused.
COMMIT_DIR=""
COMMIT_TREE=""
commit_dir() {
  if ! COMMIT_DIR="$(CDPATH='' cd -- "$1" 2>/dev/null && pwd -P)" ||
    [ "$(git -C "$COMMIT_DIR" rev-parse --show-toplevel 2>/dev/null)" != "$COMMIT_DIR" ]; then
    commit_refuse "$1 is not the top of a checkout"
  fi
  COMMIT_TREE="$COMMIT_DIR"
  while ! commit_is_ours "$COMMIT_TREE"; do
    COMMIT_TREE="$(git -C "$COMMIT_TREE" rev-parse --show-superproject-working-tree)" && [ -n "$COMMIT_TREE" ] ||
      commit_refuse "$1 is neither the main checkout, a worktree under .worktrees/ nor a submodule inside one"
  done
}

# commit_unblocked <dir>: refuse while a merge, rebase or cherry-pick is in progress there.
commit_unblocked() {
  local dir="$1" state
  for state in MERGE_HEAD CHERRY_PICK_HEAD REVERT_HEAD rebase-merge rebase-apply sequencer; do
    [ ! -e "$(git -C "$dir" rev-parse --path-format=absolute --git-path "$state")" ] ||
      commit_refuse "a merge, rebase or cherry-pick is in progress in $dir ($state)"
  done
}

# commit_path <dir> <path>: set COMMIT_PATH to the path relative to <dir>, `.` and `..` resolved by name.
COMMIT_PATH=""
commit_path() {
  local dir="$1" given="$2" head tail rest part abs=""
  if [[ "$given" == /* ]]; then
    # Its deepest existing directory made physical, as <dir> is.
    head="${given%/*}"; tail="${given##*/}"
    while [ ! -d "${head:-/}" ]; do tail="${head##*/}/$tail"; head="${head%/*}"; done
    rest="$(cd "${head:-/}" && pwd -P)/$tail/"
  else
    rest="$dir/$given/"
  fi
  while [ -n "$rest" ]; do
    part="${rest%%/*}"; rest="${rest#*/}"
    case "$part" in
      ''|.) ;;
      ..) abs="${abs%/*}" ;;
      *) abs+="/$part" ;;
    esac
  done
  [[ -n "$given" && "$abs" != "$dir" ]] || commit_refuse "path '$given' names the whole checkout; name each file"
  [[ "$abs" == "$dir"/* ]] || commit_refuse "path '$given' lies outside $dir"
  COMMIT_PATH="${abs#"$dir"/}"
}

# commit_undo: the EXIT trap while new files sit in the index as intent-to-add; a refused or killed
# commit takes them out again.
COMMIT_NEW=()
commit_undo() {
  local p
  for p in "${COMMIT_NEW[@]}"; do
    git -C "$COMMIT_DIR" cat-file -e "HEAD:$p" 2>/dev/null || git -C "$COMMIT_DIR" update-index --force-remove -- "$p" ||
      echo "Error: could not take $p out of the index of $COMMIT_DIR again" >&2
  done
}

# Commit exactly the files named, then push the branch. Pathspecs are spelled :(top,literal), never --literal-pathspecs, which
# git exports to the hooks.
cmd_commit() {
  local repo="$HERE" msg="" have_msg="" dry_run="" dir branch old sums p spec row name imode hmode parent top gitdirs out sha extra="" missing=""
  local -a paths=() specs=() new_specs=() links=() provisioned=() names held=()
  while [[ $# -gt 0 && "$1" != -- ]]; do
    case "$1" in
      --dry-run) dry_run=1; shift; continue ;;
      --repo|-m|-F) [[ $# -ge 2 && "$2" != -- ]] || commit_refuse "$1 needs a value" ;;
      *) commit_refuse "unknown commit option: $1 (paths follow --)" ;;
    esac
    if [[ "$1" == --repo ]]; then
      repo="$2"
    else
      [ -z "$have_msg" ] || commit_refuse "one message only, -m or -F"
      have_msg=1; msg="$2"
      [[ "$1" == -m ]] || msg="$(cat -- "$2")" || commit_refuse "could not read the message file $2"
    fi
    shift 2
  done
  [[ $# -ge 2 ]] || commit_refuse "no path named after --"
  shift
  [[ "$msg" == *[![:space:]]* ]] || commit_refuse "empty message"
  if grep -qiE '^[[:space:]]*co-authored-by[[:space:]]*:' <<< "$msg"; then
    commit_refuse "the message carries a Co-Authored-By line"
  fi
  if grep -qiE '(claude\.ai/(code/session|chat/|share/)|chatgpt\.com/(c|codex|share)/)' <<< "$msg"; then
    commit_refuse "the message carries a session URL"
  fi
  commit_dir "$repo"; dir="$COMMIT_DIR"
  commit_unblocked "$dir"
  branch="$(git -C "$dir" symbolic-ref -q --short HEAD)" || commit_refuse "$dir is on a detached HEAD"
  [[ -z "$PROTECTED_BRANCH" || "$branch" != "$PROTECTED_BRANCH" ]] || commit_refuse "$dir is on $branch, which this project protects (protected-branch)"
  old="$(git -C "$dir" rev-parse -q --verify HEAD)" || commit_refuse "$branch in $dir has no commit yet"
  # The env files create provisioned hold a worktree's own ports; the main checkout's are the project's.
  gitdirs="$(git -C "$COMMIT_TREE" rev-parse --path-format=absolute --git-dir --git-common-dir)" ||
    commit_refuse "could not read the Git directory of $COMMIT_TREE"
  if [[ "${gitdirs%%$'\n'*}" != "${gitdirs#*$'\n'}" ]]; then
    provisioned_env_paths; provisioned=("${PROVISIONED_ENV_FILES[@]+"${PROVISIONED_ENV_FILES[@]}"}")
  fi
  local -a read_git=(git --no-optional-locks -C "$dir")
  for p in "$@"; do
    commit_path "$dir" "$p"; p="$COMMIT_PATH"
    ! in_list "$p" "${paths[@]+"${paths[@]}"}" || continue
    name="$dir/$p"
    if in_list "${name#"$COMMIT_TREE"/}" "${provisioned[@]+"${provisioned[@]}"}"; then
      commit_refuse "$p is an env file this script provisions into a worktree, never committed from one"
    fi
    parent="$(dirname -- "$dir/$p")"
    if [ -d "$parent" ]; then
      top="$(git -C "$parent" rev-parse --show-toplevel 2>/dev/null)" || top="no checkout"
      [ "$top" = "$dir" ] || commit_refuse "$p lies in another checkout ($top); name it with --repo"
    fi
    spec=":(top,literal)$p"; imode=""; hmode=""; names=()
    while IFS= read -r -d '' row; do
      [[ "${row#*$'\t'}" != "$p" ]] || imode="${row%% *}"
    done < <("${read_git[@]}" ls-files -s -z -- "$spec")
    IFS= read -r -d '' row < <("${read_git[@]}" ls-tree -z HEAD -- "$spec") && hmode="${row%% *}"
    if [[ -n "$hmode" && "$hmode" != 040000 && -z "$imode" ]] && [[ -e "$dir/$p" || -L "$dir/$p" ]]; then
      commit_refuse "$p is staged as deleted while it still lies on disk, which is gitter's"
    fi
    if [[ -d "$dir/$p" && ! -L "$dir/$p" && "$imode" != 160000 ]]; then
      commit_refuse "$p is a directory; name each file"
    fi
    while IFS= read -r -d '' name; do names+=("$name"); done < <(
      "${read_git[@]}" diff --name-only -z --no-renames --ignore-submodules=dirty HEAD -- "$spec"
      "${read_git[@]}" ls-files -z --others --exclude-standard -- "$spec")
    [[ ${#names[@]} -gt 0 ]] || commit_refuse "$p has no change to commit (unchanged, missing or ignored; a path is literal, never a glob)"
    for name in "${names[@]}"; do
      [ "$name" = "$p" ] || commit_refuse "$p is a directory holding $name; name each file"
    done
    paths+=("$p"); specs+=("$spec")
    [[ -n "$imode" || -n "$hmode" ]] || { COMMIT_NEW+=("$p"); new_specs+=("$spec"); }
    [[ "$imode" != 160000 || ! -d "$dir/$p" ]] || links+=("$p")
  done
  [[ ${#links[@]} -eq 0 ]] || pin_guard "$dir" "$branch" "${links[@]}" || return 1

  if [ -n "$dry_run" ]; then echo "Would commit: ${#paths[@]} paths on $branch"; return 0; fi
  if [ -n "$CHECK" ] && commit_is_ours "$dir"; then
    sums="$(content_sums "$dir" "${paths[@]}")"
    run_check "nothing committed" "$dir" "$branch" "${paths[@]}" || return 1
    commit_unblocked "$dir"
    [ "$(git -C "$dir" symbolic-ref -q --short HEAD)" = "$branch" ] || commit_refuse "$dir left $branch while the check ran"
    [ "$(content_sums "$dir" "${paths[@]}")" = "$sums" ] || commit_refuse "a named file changed while the check ran"
    old="$(git -C "$dir" rev-parse -q --verify HEAD)" || commit_refuse "could not read HEAD of $dir"
  fi

  # git commit takes a path only once the index or HEAD knows it.
  if [[ ${#new_specs[@]} -gt 0 ]]; then
    trap commit_undo EXIT
    git -C "$dir" add -N -- "${new_specs[@]}" || commit_refuse "git could not take up the new files (see git above)"
  fi
  if ! out="$(git -C "$dir" commit --only -F - -- "${specs[@]}" <<< "$msg")"; then
    [ -z "$out" ] || printf '%s\n' "$out" >&2
    if [ "$(git -C "$dir" rev-parse HEAD)" != "$old" ]; then
      echo "Error: git commit failed, yet $branch moved from ${old:0:12}, not pushed; read its log" >&2; return 1
    fi
    commit_refuse "git commit refused (see above)"
  fi
  trap - EXIT
  # The commit git named, not HEAD: another chat may have committed since.
  if ! [[ "$out" =~ ^\[[^\ ]+\ ([0-9a-f]+)\] ]] || ! sha="$(git -C "$dir" rev-parse -q --verify "${BASH_REMATCH[1]}^{commit}")"; then
    echo "Error: committed on $branch, but git named no commit to prove, so it is not pushed: ${out%%$'\n'*}" >&2; return 1
  fi
  if ! git -C "$dir" merge-base --is-ancestor "$sha" "refs/heads/$branch"; then
    echo "Error: committed ${sha:0:12}, but not on $branch (the checkout switched branches), so it is not pushed" >&2; return 1
  fi
  echo "Committed: ${sha:0:12} $(git -C "$dir" log -1 --format=%s "$sha") on $branch"
  git -C "$dir" -c core.quotePath=false diff-tree -r --no-commit-id --no-renames --ignore-submodules=none --name-status "$sha"
  echo "Left uncommitted: $(( $("${read_git[@]}" status --porcelain --no-renames --untracked-files=all | wc -l) )) paths"
  while IFS= read -r -d '' name; do
    held+=("$name")
    in_list "$name" "${paths[@]}" || extra+=", $name"
  done < <(git -C "$dir" diff-tree -r -z --no-commit-id --no-renames --ignore-submodules=none --name-only "$sha")
  for name in "${paths[@]}"; do in_list "$name" "${held[@]+"${held[@]}"}" || missing+=", $name"; done
  if [[ -n "$extra$missing" ]]; then
    echo "Error: ${sha:0:12} does not hold exactly the named paths (a hook?):${extra:+ unnamed ${extra#, }}${missing:+ missing ${missing#, }}; the commit stands on $branch, not pushed" >&2
    return 1
  fi
  push_branch "$dir" "$branch" "$ROOT${dir#"$COMMIT_TREE"}"
  push_report committed "$branch"
}

[[ $# -gt 0 ]] || usage
# A name never leaves .worktrees/ nor spells an option.
case "$1" in
  create|sync|land|remove|list)
    if [[ $# -ge 2 && ! "$2" =~ ^[a-z0-9][a-z0-9._-]*$ ]]; then
      echo "Error: invalid flight name: $2 (kebab-case); nothing done" >&2; exit 2
    fi ;;
esac
find_project
load_settings "$1"
case "$1" in
  create|sync|land|remove|list|prune)
    [[ "$WORKTREES" == on ]] || refuse "$1 is off in this repository: work lands in its one checkout, never a worktree" ;;
esac
case "${1:-}" in
  create) [[ $# -ge 2 && $# -le 3 ]] || usage; cmd_create "$2" "${3:-}" ;;
  sync)   [[ $# -eq 2 ]] || usage; cmd_sync "$2" ;;
  land)   [[ $# -ge 2 ]] || usage; cmd_land "$2" "${@:3}" ;;
  remove) [[ $# -ge 2 ]] || usage; cmd_remove "$2" "${@:3}" ;;
  list)   [[ $# -le 2 ]] || usage; cmd_list "${2:-}" ;;
  prune)  [[ $# -eq 1 ]] || usage; cmd_prune ;;
  commit) cmd_commit "${@:2}" ;;
  *)      project_verb "$@" ;;
esac
