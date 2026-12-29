#!/usr/bin/env bash
# fmt-check.sh <golangci-lint> — `make fmt-check`, run in pfm/: fail naming every unformatted file.
# Exit 0 `fmt: clean`, 1 unformatted files, 2 the formatter did not run cleanly.
#
# REMEMBERED CLEAN FILES: golines re-parses every file of `fmt --diff ./...`, so a run hands the formatter
# only the files not yet proven clean. A file's formatting depends on its bytes and path, the golangci-lint
# binary, .golangci.yml, go.mod and this script: the list is keyed by the last four and holds one
# "{sha256}  {path}" line per file, written only after a run that exited 0 and printed nothing, for the
# files unchanged across that run. It lives in golangci-lint's own cache directory and keeps one key's list
# of existing files. No list, an unreadable or altered one, or another key: `./...`, every file.
# The files hashed are the ones `./...` walks: vendor, testdata, node_modules and dot directories skipped;
# generated files and the config's exclusions stay the formatter's to skip, named or walked.
set -euo pipefail

lint="${1:?usage: fmt-check.sh <golangci-lint>}"
self="${BASH_SOURCE[0]}"
# shellcheck source=scripts/platform.sh
. "${self%/*}/../../scripts/platform.sh"

scratch="$(mktemp -d)" || { echo "fmt-check: golangci-lint fmt did not run cleanly — NO file was checked: mktemp failed" >&2; exit 2; }
trap 'rm -rf -- "$scratch"' EXIT

# walk <name> [find test...]: NUL-separated paths under ./ that `golangci-lint fmt ./...` would reach.
walk() {
  local name="$1"
  shift
  find . \( -type d \( -name vendor -o -name testdata -o -name node_modules -o -name '.?*' \) -prune \) \
    -o \( ! -type d -name "$name" "$@" -print0 \)
}

# hash_files <out> <name>: "{sha256}  {path}" of every walked file of that name; fails when any file could
# not be listed or hashed, or a name needs escaping (a newline or a backslash).
hash_files() {
  local f
  local -a paths=()
  walk "$2" > "$scratch/walk" || return 1
  while IFS= read -r -d '' f; do
    paths+=("${f#./}")
  done < "$scratch/walk"
  : > "$1"
  (( ${#paths[@]} == 0 )) && return 0
  platform_sha256 -- "${paths[@]}" > "$1" || return 1
  # shellcheck disable=SC1003 # the pattern is one escaped backslash at line start: a sha256sum line for a name needing escape
  ! grep -q '^\\' "$1"
}

digest() { platform_sha256 | cut -c1-64; }

# key: one digest over the inputs every file's verdict shares.
key() {
  hash_files "$scratch/mods" go.mod || return 1
  [[ -s "$scratch/mods" ]] || return 1
  { platform_sha256 "$lint" "$self" .golangci.yml | cut -c1-64 && cat "$scratch/mods"; } > "$scratch/shared" || return 1
  digest < "$scratch/shared"
}

cache_dir="${GOLANGCI_LINT_CACHE:-}"
[[ -n "$cache_dir" ]] || cache_dir="$("$lint" cache status 2>/dev/null | sed -n 's/^Dir: //p')" || cache_dir=""
list="${cache_dir:+$cache_dir/pfm-fmt-clean}"

shared_key=""
: > "$scratch/stamp"
if [[ -n "$list" ]] && shared_key="$(key 2>/dev/null)" && hash_files "$scratch/now" '*.go' 2>/dev/null; then :; else shared_key=""; fi

# known: the listed lines, only when the header names this key and the digest of the lines under it.
: > "$scratch/known"
if [[ -n "$shared_key" && -f "$list" ]] && tail -n +2 "$list" > "$scratch/body" 2>/dev/null &&
  [[ "$(head -n 1 "$list" 2>/dev/null)" == "$shared_key $(digest < "$scratch/body")" ]]; then
  cp "$scratch/body" "$scratch/known"
fi

args=(./...)
check=1
if [[ -s "$scratch/known" ]]; then
  # A lookup that fails leaves `./...`.
  if awk 'FILENAME == ARGV[1] { known[$0] = 1; next } !($0 in known)' "$scratch/known" "$scratch/now" > "$scratch/unknown"; then
    args=(-c .golangci.yml)
    while IFS= read -r line; do
      args+=("${line:66}")
    done < "$scratch/unknown"
    [[ -s "$scratch/unknown" ]] || check=0
  fi
fi

diff="" rc=0
if (( check )); then
  diff="$("$lint" fmt --diff "${args[@]}" 2>&1)" || rc=$?
fi
files="$(printf '%s\n' "$diff" | grep '^diff ' | awk '{print $NF}' | sed 's|^b/||' | sort -u || true)"
if [[ -n "$files" ]]; then
  echo "UNFORMATTED — $(printf '%s\n' "$files" | wc -l | tr -d ' ') file(s), run 'make fmt' (first 20):"
  printf '%s\n' "$files" | sed -n '1,20p'
  echo "--- first hunks:"
  printf '%s\n' "$diff" | grep -E '^(diff|[-+][^-+])' | sed -n '1,30p'
  exit 1
elif [[ -n "$diff" || "$rc" -ne 0 ]]; then
  echo "fmt-check: golangci-lint fmt did not run cleanly — NO file was checked:"
  if [[ -n "$diff" ]]; then printf '%s\n' "$diff" | tail -5; else echo "golangci-lint exited $rc and printed nothing"; fi
  exit 2
fi

# Proven clean: every file hashed before the run and unchanged after it. A list that cannot be saved costs
# the next run its shortcut, never its verdict.
if [[ -n "$shared_key" && "$(key 2>/dev/null)" == "$shared_key" ]]; then
  # A file written since the run began may hold its first bytes again after the formatter read others.
  if walk '*.go' -cnewer "$scratch/stamp" > "$scratch/touched" && tr '\0' '\n' < "$scratch/touched" | sed 's|^\./||' > "$scratch/written" &&
    hash_files "$scratch/after" '*.go' 2>/dev/null &&
    awk 'FILENAME == ARGV[1] { written[$0] = 1; next } FILENAME == ARGV[2] { after[$0] = 1; next } ($0 in after) && !(substr($0, 67) in written)' "$scratch/written" "$scratch/after" "$scratch/now" > "$scratch/body" &&
    mkdir -p "$cache_dir" && new="$(mktemp "$list.XXXXXX")"; then
    if { echo "$shared_key $(digest < "$scratch/body")" && cat "$scratch/body"; } > "$new" && [[ ! -d "$list" ]] && mv -f "$new" "$list"; then :; else
      rm -f -- "$new"
      echo "fmt-check: clean list not saved ($list): the next run checks every file" >&2
    fi
  else
    echo "fmt-check: clean list not saved ($list): the next run checks every file" >&2
  fi
fi
echo "fmt: clean"
