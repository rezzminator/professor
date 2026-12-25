#!/usr/bin/env bash
# pfm/scripts/lint-pkgs.sh, the package selection behind `make lint-new`, over a fixture repository, and the
# make target itself with a golangci-lint stub recording its argv. Real git and go; nothing is linted.
#   bash pfm/scripts/lint-pkgs_test.sh
# BROKEN STATE: a missing lint-pkgs.sh exits 2 naming it.
set -uo pipefail
PFM="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
SUT="$PFM/scripts/lint-pkgs.sh"
# shellcheck disable=SC2034 # read by shtest.sh
SHTEST_TAG=lint-pkgs-test
# shellcheck source=/dev/null
. "$PFM/../scripts/shtest.sh"
[ -f "$SUT" ] || { echo "lint-pkgs_test: no lint-pkgs.sh at $SUT" >&2; exit 2; }
shtest_isolate_host
unset LINT_PKGS MAKEFLAGS MFLAGS MAKELEVEL PFM_DEV_REPO_GIT_DIR

R="$T/repo"; M="$R/pfm"
git_() { git -C "$R" -c user.name=fixture -c user.email=fixture.invalid "$@"; }
put() { mkdir -p "$(dirname "$M/$1")" && printf '%s\n' "${@:2}" >"$M/$1"; }
mkdir -p "$M/scripts" && git_ init -q && cp "$PFM/Makefile" "$M/Makefile" && cp "$SUT" "$M/scripts/lint-pkgs.sh" ||
  { echo "lint-pkgs_test: cannot build the fixture" >&2; exit 2; }
put go.mod 'module fixture' '' 'go 1.22'
put .golangci.yml 'run:' '  build-tags: [e2e, journey, jail]'
for p in committed edited staged untouched gone testonly otheros nested/inner; do put "internal/$p/a.go" 'package a'; done
put root.go 'package fixture'
git_ add -A && git_ commit -qm base && git_ tag base || { echo "lint-pkgs_test: cannot commit the base" >&2; exit 2; }

select_() { (cd "$M" && bash scripts/lint-pkgs.sh "${1:-base}" 2>"$T/err"); }
expect() { # expect <label> <want stdout> [base]
  local got rc
  got="$(select_ "${3:-base}")"; rc=$?
  if [ "$rc" = 0 ] && [ "$got" = "$2" ]; then ok "$1"; else bad "$1" "rc=$rc got=[$got] want=[$2]" "$(cat "$T/err")"; fi
}

expect "an unchanged tree selects nothing" ""
put README.md text
put internal/committed/testdata/sample.go 'package sample'
expect "a changed non-Go file and a testdata Go file select nothing" ""

put internal/committed/a.go 'package a' 'var B = 1'
git_ add -A && git_ commit -qm change
put internal/edited/a.go 'package a' 'var B = 1'
put internal/staged/a.go 'package a' 'var B = 1'; git_ add pfm/internal/staged/a.go
put internal/fresh/a.go 'package a'
put internal/testonly/a_test.go '//go:build jail' '' 'package a'
put internal/otheros/a_windows.go 'package a'; rm "$M/internal/otheros/a.go"
rm "$M/internal/gone/a.go"
put root.go 'package fixture' 'var B = 1'
want='. ./internal/committed ./internal/edited ./internal/fresh ./internal/staged ./internal/testonly'
expect "committed, uncommitted, staged, untracked and tagged test files each select their package; a deleted package and one GOOS excludes do not" "$want"
printf 'package sample\n' >"$R/outside.go"
expect "a Go file outside the module selects nothing" "$want"
expect "an unresolvable base selects the whole module, so golangci-lint reports it as it did" "./..." no-such-ref

cp "$M/.golangci.yml" "$T/golangci.kept"
sed 's/^ *build-tags:.*/  build-tags:/' "$T/golangci.kept" >"$M/.golangci.yml"
expect "build tags it cannot read select the whole module" "./..."
cp "$T/golangci.kept" "$M/.golangci.yml"

LINT_STUB="$T/golangci-lint"
printf '#!/bin/sh\necho "$*" >>"%s"\n' "$T/lint.argv" >"$LINT_STUB"; chmod +x "$LINT_STUB"
lint_new() { : >"$T/lint.argv"; make -C "$M" --no-print-directory lint-new "LINT=$LINT_STUB" LINT_BASE=base "$@" >"$T/make.out" 2>&1; }
argv() { cat "$T/lint.argv"; }

lint_new; rc=$?
if [ "$rc" = 0 ] && [ "$(argv)" = "run --new-from-merge-base=base $want" ]; then ok "lint-new lints the changed packages"; else bad "lint-new selection" "rc=$rc argv=[$(argv)]" "$(cat "$T/make.out")"; fi
lint_new "LINT_PKGS=./internal/untouched"; rc=$?
if [ "$rc" = 0 ] && [ "$(argv)" = "run --new-from-merge-base=base ./internal/untouched" ]; then ok "the caller's LINT_PKGS wins"; else bad "LINT_PKGS" "rc=$rc argv=[$(argv)]" "$(cat "$T/make.out")"; fi
mv "$M/scripts/lint-pkgs.sh" "$T/lint-pkgs.kept"; printf 'exit 3\n' >"$M/scripts/lint-pkgs.sh"
lint_new; rc=$?
if [ "$rc" != 0 ] && [ -z "$(argv)" ]; then ok "a failing selection fails lint-new"; else bad "failing selection" "rc=$rc argv=[$(argv)]" "$(cat "$T/make.out")"; fi
mv "$T/lint-pkgs.kept" "$M/scripts/lint-pkgs.sh"
git_ add -A && git_ commit -qm all && git_ tag -f base >/dev/null
lint_new; rc=$?
if [ "$rc" = 0 ] && [ -z "$(argv)" ] && grep -qx 'lint-new: no Go file changed since base — nothing to lint' "$T/make.out"; then ok "no changed Go file passes in one line, unlinted"; else bad "nothing changed" "rc=$rc argv=[$(argv)]" "$(cat "$T/make.out")"; fi

shtest_end
