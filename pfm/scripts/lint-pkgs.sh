#!/usr/bin/env bash
# The packages `make lint-new` analyzes: those holding a Go file changed since the merge base with
# <base>, committed, uncommitted or untracked; a finding on a changed line can only be in one of them.
# Run in the module directory; git's environment (GIT_DIR, GIT_WORK_TREE) is the caller's.
#   bash scripts/lint-pkgs.sh <base>
# Prints the package directories on one line, nothing when no package changed. A base git cannot
# resolve prints ./..., so golangci-lint meets it and reports it itself.
set -euo pipefail
export LC_ALL=C
base="${1:?usage: lint-pkgs.sh <base>}"
# go list reports physical directories: a logical $PWD would match none of the pwd -P below.
cd -- "$(pwd -P)"
if ! merge_base="$(git merge-base "$base" HEAD)"; then
  echo "lint-pkgs: no merge base with $base — linting the whole module" >&2
  echo ./...
  exit 0
fi
# --relative and ls-files both answer for the module directory alone.
changed="$(git -c core.quotePath=false diff --name-only --no-renames --relative "$merge_base" -- '*.go')"
untracked="$(git -c core.quotePath=false ls-files --others --exclude-standard -- '*.go')"
dirs=()
while IFS= read -r dir; do
  # go list's ./... walks neither testdata nor a _ or . directory, and a deleted package has none left.
  case "/$dir/" in */testdata/* | */_* | */.[!./]*) continue ;; esac
  if [[ -n "$dir" && -d "$dir" ]]; then
    if [[ "$dir" == . ]]; then dirs+=(.); else dirs+=("./$dir"); fi
  fi
done < <(printf '%s\n%s\n' "$changed" "$untracked" | sed -n 's|^[^/]*\.go$|./&|; s|/[^/]*$||p' | sed 's|^\./||' | sort -u)
[[ ${#dirs[@]} -gt 0 ]] || exit 0
# A directory whose every file the build excludes (GOOS, a tag outside golangci's) is no package to
# golangci-lint, which fails on one; the tags are the ones its config lints under.
tags="$(sed -n 's/^ *build-tags: *\[\(.*\)\].*/\1/p' .golangci.yml | tr -d ' ')"
if [[ -z "$tags" ]]; then
  echo "lint-pkgs: no 'build-tags: [...]' line in .golangci.yml — linting the whole module" >&2
  echo ./...
  exit 0
fi
listed="$(go list -e -tags "$tags" -f '{{if or .GoFiles .CgoFiles .TestGoFiles .XTestGoFiles}}{{.Dir}}{{end}}' "${dirs[@]}")"
keep=()
for dir in "${dirs[@]}"; do
  full="$(cd "$dir" && pwd -P)"
  if grep -qxF -- "$full" <<<"$listed"; then keep+=("$dir"); fi
done
[[ ${#keep[@]} -eq 0 ]] || echo "${keep[*]}"
