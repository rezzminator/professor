#!/usr/bin/env bash
# fmt-check.sh against a fake golangci-lint that logs the files it was handed.
set -uo pipefail

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)"
SHTEST_TAG=fmt-check-test
source "$ROOT/scripts/shtest.sh"

mkdir -p "$T/mod/a dir" "$T/mod/testdata" "$T/mod/vendor/v" "$T/mod/.hidden" "$T/cache"
cd "$T/mod" || exit 2
# The fake: `fmt --diff` names every handed file (every file, for ./...) holding BADFMT. LINT_SAYS and
# LINT_RC replace its answer; LINT_TOUCH is a file it changes while it runs.
cat > "$T/lint" <<'LINT'
#!/usr/bin/env bash
[[ "$1" != cache ]] || { [[ -z "${NO_CACHE_DIR:-}" ]] && echo "Dir: $CACHE_DIR"; exit 0; }
shift 2
printf '%s\n' "$*" >> "$CALLS"
[[ -z "${LINT_TOUCH:-}" ]] || echo '// touched' >> "$LINT_TOUCH"
if [[ -n "${LINT_RC:-}" ]]; then [[ -z "${LINT_SAYS:-}" ]] || echo "$LINT_SAYS"; exit "$LINT_RC"; fi
[[ "$1" != -c ]] || shift 2
[[ "$1" != ./... ]] || set -- *.go "a dir"/*.go
rc=0
for f in "$@"; do
  grep -q BADFMT "$f" || continue
  printf 'diff a/%s b/%s\n+fixed %s\n' "$f" "$f" "$f"
  rc=1
done
exit "$rc"
LINT
chmod +x "$T/lint"
printf 'module m\n' > go.mod
printf 'version: "2"\n' > .golangci.yml
printf 'package a\n' > a.go
printf 'package a // b\n' > b.go
printf 'package c\n' > "a dir/c d.go"
printf 'BADFMT\n' > testdata/x.go
printf 'BADFMT\n' > vendor/v/x.go
printf 'BADFMT\n' > .hidden/x.go

# run: one fmt-check; sets out, err, rc and calls (the formatter's argument lines).
run() {
  : > "$T/calls"
  CALLS="$T/calls" CACHE_DIR="$T/cache" GOLANGCI_LINT_CACHE="" bash "$ROOT/pfm/scripts/fmt-check.sh" "$T/lint" > "$T/out" 2> "$T/err"
  rc=$?
  out="$(cat "$T/out")" err="$(cat "$T/err")" calls="$(cat "$T/calls")"
}
# expect <name> <rc> <stdout> <calls>
expect() {
  if [[ "$rc" == "$2" && "$out" == "$3" && "$calls" == "$4" ]]; then ok "$1"; else
    bad "$1" "rc=$rc want $2; out=$out; calls=$calls want $4; err=$err"
  fi
}
list="$T/cache/pfm-fmt-clean"

run; expect 'no list: every file is checked' 0 'fmt: clean' ./...
listed="$(tail -n +2 "$list" | cut -c67- | LC_ALL=C sort | paste -sd'|' -)"
if [[ "$listed" == 'a dir/c d.go|a.go|b.go' ]]; then ok 'the list holds the files ./... walks'; else bad 'the list holds the files ./... walks' "$listed"; fi
run; expect 'nothing changed: the formatter is not run' 0 'fmt: clean' ''
echo '// more' >> testdata/x.go
run; expect 'a testdata edit is nothing to check' 0 'fmt: clean' ''
echo '// more' >> "a dir/c d.go"
run; expect 'one edited file alone is checked' 0 'fmt: clean' '-c .golangci.yml a dir/c d.go'
printf 'package a // new\n' > n.go
run; expect 'a new file alone is checked' 0 'fmt: clean' '-c .golangci.yml n.go'
mv n.go renamed.go
run; expect 'a renamed file is checked under its new path' 0 'fmt: clean' '-c .golangci.yml renamed.go'
rm renamed.go
run; expect 'a deleted file is nothing to check' 0 'fmt: clean' ''
if [[ "$(wc -l < "$list" | tr -d ' ')" == 4 ]]; then ok 'a deleted file leaves the list'; else bad 'a deleted file leaves the list' "$(cat "$list")"; fi

printf 'BADFMT\n' >> a.go
bad_out=$'UNFORMATTED — 1 file(s), run \'make fmt\' (first 20):\na.go\n--- first hunks:\ndiff a/a.go b/a.go\n+fixed a.go'
run; expect 'an unformatted edit fails, naming the file' 1 "$bad_out" '-c .golangci.yml a.go'
run; expect 'an unformatted file is never remembered' 1 "$bad_out" '-c .golangci.yml a.go'
printf 'package a\n' > a.go

for input in go.mod .golangci.yml "$T/lint"; do
  run
  echo '# changed' >> "$input"
  run; expect "a changed ${input##*/} checks every file" 0 'fmt: clean' ./...
done

for damage in 'truncated' 'appended' 'garbage'; do
  run
  case "$damage" in
    truncated) sed '$d' "$list" > "$list.x" && mv "$list.x" "$list" ;;
    appended) echo junk >> "$list" ;;
    garbage) printf '\0\1junk' > "$list" ;;
  esac
  run; expect "a $damage list checks every file" 0 'fmt: clean' ./...
done
rm -f "$list" && mkdir "$list"
run; expect 'an unreadable list checks every file' 0 'fmt: clean' ./...
if [[ "$err" == *'clean list not saved'* ]]; then ok 'a list that cannot be saved is named'; else bad 'a list that cannot be saved is named' "$err"; fi
rmdir "$list"
NO_CACHE_DIR=1 run; NO_CACHE_DIR=1 run; expect 'no cache directory: every file, every run' 0 'fmt: clean' ./...

failed=$'fmt-check: golangci-lint fmt did not run cleanly — NO file was checked:\n'
LINT_RC=3 LINT_SAYS='level=error boom' run; expect 'a formatter that failed exits 2' 2 "${failed}level=error boom" ./...
LINT_RC=1 run; expect 'a formatter that failed silently is never clean' 2 "${failed}golangci-lint exited 1 and printed nothing" ./...
LINT_RC=0 LINT_SAYS='level=warning odd' run; expect 'a formatter that warned is never clean' 2 "${failed}level=warning odd" ./...
if [[ ! -e "$list" ]]; then ok 'a failed run remembers nothing'; else bad 'a failed run remembers nothing' "$(cat "$list")"; fi

LINT_TOUCH=b.go run
run; expect 'a file that changed during the run is checked again' 0 'fmt: clean' '-c .golangci.yml b.go'

shtest_end
