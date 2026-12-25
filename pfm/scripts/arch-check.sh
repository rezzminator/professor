#!/usr/bin/env bash
# pfm architecture ratchet — `make arch` (the `arch` check of .claude/scripts/test.sh and the full gate). Design and the
# meaning of every check: docs/dev/pfm-architecture.md § Checks.
#
# Every check prints exactly one line: CHECK <id> PASS|FAIL|ERROR <detail>.
#   PASS  = the enumerator ran and found nothing beyond the committed baseline
#   FAIL  = a violation the baseline does not list, or a count above its baseline
#   ERROR = the enumerator could not run (baseline missing, grep could not read,
#           nothing parsed where something must parse) — never PASS
# Exit status: 0 all PASS · 1 any FAIL · 2 any ERROR.
#
# Baselines live in pfm/.arch/ and only ever shrink. `--measure` locks in what a
# wave fixed and nothing else: with a baseline present it keeps only entries
# still violating and lowers counts to today's, never adding an entry or
# raising a count. A genuinely new exception is a hand edit to .arch/, visible
# in review. With no baseline, --measure writes today's tree as the first one;
# that is also the one sanctioned reset, for a ruled change to what a check
# counts (a lowered ceiling): delete that .arch/<name>.txt, run --measure, and
# record the ruling in .arch/exceptions.md.
#
# The checks are independent, so they run as concurrent background jobs and print
# in the order they always have: C1 … C8, C10 … C23, C25 … C36, then C24 (its own script). A job
# that ends without leaving its CHECK line is reported as ERROR for that check,
# never read as PASS.
set -uo pipefail
# The committed baselines are in byte order; sort, comm and grep must agree with
# them whatever locale the caller's shell carries.
export LC_ALL=C
PFM="${PFM:-$(cd "$(dirname "$0")/.." && pwd)}"
SCRIPTS="$(cd "$(dirname "$0")" && pwd)"
BASE="$PFM/.arch"
# A front door (C31) may be longer than the other files of its package.
CEIL_SRC="${CEIL_SRC:-240}"; CEIL_FRONT="${CEIL_FRONT:-400}"; CEIL_TEST="${CEIL_TEST:-1000}"
# A baselined over-ceiling file may carry CEIL_SLACK lines of move churn (an
# import line gained when a symbol it calls moved packages); logic growth fails.
CEIL_SLACK="${CEIL_SLACK:-5}"
MODE="${1:-check}"
case "$MODE" in check|--measure|--clock|--real-wait) ;; *)
  echo "usage: arch-check.sh [--measure | --clock [path...] | --real-wait [package...]]" >&2; exit 2 ;; esac
# --clock runs C36 alone, over the paths after it (all of its judged files when none); --real-wait runs
# C37 alone, over the packages after it (every package when none).
CLOCK_PATHS=()
case "$MODE" in --clock|--real-wait) shift; CLOCK_PATHS=("$@") ;; esac
rc=0
# say prints one CHECK line. In this shell it also raises rc, the exit status; a
# job's say cannot reach this rc, so the end of the script folds rc from the lines
# the jobs printed.
say() { printf 'CHECK %-22s %-7s %s\n' "$1" "$2" "$3"; case $2 in FAIL) [ "$rc" -lt 1 ] && rc=1 ;; ERROR) rc=2 ;; esac; }

cd "$PFM" || { say setup ERROR "cannot cd $PFM"; exit 2; }
# $L holds the file lists every check reads, written here once before any check
# starts; each check runs as a job with a scratch directory $T of its own under it.
L=$(mktemp -d) || { say setup ERROR "mktemp failed"; exit 2; }
trap 'rm -rf "$L"' EXIT
# shellcheck source=repo-git.sh
source "$SCRIPTS/repo-git.sh" || { say setup ERROR "cannot source $SCRIPTS/repo-git.sh"; exit 2; }
# The file lists include untracked files (a wave's new package exists before its
# commit) and exclude deleted ones (a wave's removed file is gone before its commit).
repo_git ls-files -co --exclude-standard '*.go' | while read -r f; do [ -f "$f" ] && echo "$f"; done | sort -u > "$L/all.list"
grep -v '_test\.go$' "$L/all.list" > "$L/src.list"
grep '_test\.go$' "$L/all.list" > "$L/test.list"
[ -s "$L/src.list" ] || { say setup ERROR "no Go sources listed under $PFM — the enumerator did not run"; exit 2; }
grep '^cmd/pfm/' "$L/src.list" > "$L/cmd.list"
# A package's front door is the file named for its package clause, {package}.go
# (main.go for package main): front.list holds "<dir> <front door>" per package
# directory, front.files the front doors that exist. C1 and C31 read them.
awk '/^package / { d = FILENAME; f = $2 ".go"; if (sub(/\/[^\/]*$/, "", d)) f = d "/" f; else d = "."; print d " " f; nextfile }' \
  $(cat "$L/src.list") | sort -u -k1,1 > "$L/front.list" || { say setup ERROR "awk could not read the package clauses"; exit 2; }
[ -s "$L/front.list" ] || { say setup ERROR "no package clause parsed under $PFM — the enumerator did not run"; exit 2; }
awk '{print $2}' "$L/front.list" | sort -u | comm -12 - "$L/src.list" > "$L/front.files"

# g <out> <list> <grep args...>: grep over a file list; returns 2 when grep could
# not read (rc ≥ 2), so an unreadable tree never passes as a clean one.
# An EMPTY list is never "clean": grep with no file operands would read stdin
# and hang the gate, so it is reported as an enumerator that could not run.
# -H keeps the file name on a one-file list, which count_by_file keys on (an -h
# the caller passes still wins: the later flag rules).
g() { local out=$1 list=$2; shift 2; [ -s "$list" ] || return 2; grep -H "$@" $(cat "$list") > "$out"; [ $? -le 1 ] || return 2; }

# stale_baseline <name> [root]: the baseline's Go-file keys (an optional `kind:`
# prefix stripped) whose file no longer exists — a ledger entry that names
# nothing. A deleted or renamed file must leave its baseline line (--measure
# prunes it), so a green run never passes over a ledger that points at a file
# that is gone. With a root, every key is a file path read under that root (C30
# names its shell files from the repo root).
stale_baseline() {
  if [ -n "${2:-}" ]; then
    awk '{print $1}' "$BASE/$1.txt" | while read -r f; do [ -e "$2/$f" ] || echo "$f"; done
    return
  fi
  awk '{k = $1; sub(/^[a-z0-9]+:/, "", k); if (k ~ /\.go$/) print k}' "$BASE/$1.txt" | while read -r f; do [ -e "$f" ] || echo "$f"; done
}

# ratchet <id> <name> <current>: set ratchet — FAIL on any line the baseline lacks.
ratchet() {
  local id=$1 name=$2 cur=$3
  sort -u "$cur" -o "$cur"
  if [ "$MODE" = --measure ]; then
    if ! mkdir -p "$BASE"; then
      say "$id" ERROR "could not create .arch directory for $name"
      return
    fi
    if [ -f "$BASE/$name.txt" ]; then
      if ! comm -12 "$BASE/$name.txt" "$cur" > "$T/measured" ||
         ! mv "$T/measured" "$BASE/$name.txt"; then
        say "$id" ERROR "could not update .arch/$name.txt"
        return
      fi
    elif ! cp "$cur" "$BASE/$name.txt"; then
      say "$id" ERROR "could not write .arch/$name.txt"
      return
    fi
    say "$id" MEASURE "$(wc -l < "$BASE/$name.txt" | tr -d ' ') entries -> .arch/$name.txt"; return
  fi
  [ -f "$BASE/$name.txt" ] || { say "$id" ERROR "baseline .arch/$name.txt missing — cannot tell new from old"; return; }
  local stale; stale=$(stale_baseline "$name")
  if [ -n "$stale" ]; then say "$id" FAIL "stale: $(echo "$stale" | tr '\n' ' ')— .arch/$name.txt names a file that no longer exists; run --measure"; return; fi
  local new gone
  new=$(comm -13 "$BASE/$name.txt" "$cur"); gone=$(comm -23 "$BASE/$name.txt" "$cur" | wc -l | tr -d ' ')
  if [ -n "$new" ]; then say "$id" FAIL "new: $(echo "$new" | tr '\n' ' ')"; return; fi
  local note=""; [ "$gone" -gt 0 ] && note="; $gone fixed — run --measure to lock the shrink"
  say "$id" PASS "$(wc -l < "$cur" | tr -d ' ') baselined, 0 new$note"
}

# ratchet_counts <id> <name> <current> [slack] [root]: lines "<key> <count>" —
# FAIL on a key the baseline lacks or a count above the baseline's (+ slack). A
# count that shrank passes. A root makes every key a file under it for the stale
# check (stale_baseline).
ratchet_counts() {
  local id=$1 name=$2 cur=$3 slack=${4:-0} root=${5:-}
  sort -u "$cur" -o "$cur"
  if [ "$MODE" = --measure ]; then
    if ! mkdir -p "$BASE"; then
      say "$id" ERROR "could not create .arch directory for $name"
      return
    fi
    if [ -f "$BASE/$name.txt" ]; then
      if ! awk 'FILENAME==ARGV[1] {base[$1]=$2; next} ($1 in base) {print $1" "($2<base[$1] ? $2 : base[$1])}' "$BASE/$name.txt" "$cur" | sort -u > "$T/measured" ||
         ! mv "$T/measured" "$BASE/$name.txt"; then
        say "$id" ERROR "could not update .arch/$name.txt"
        return
      fi
    elif ! cp "$cur" "$BASE/$name.txt"; then
      say "$id" ERROR "could not write .arch/$name.txt"
      return
    fi
    say "$id" MEASURE "$(awk '{s+=$2} END {print s+0}' "$BASE/$name.txt") in $(wc -l < "$BASE/$name.txt" | tr -d ' ') keys -> .arch/$name.txt"; return
  fi
  [ -f "$BASE/$name.txt" ] || { say "$id" ERROR "baseline .arch/$name.txt missing — cannot tell new from old"; return; }
  local stale; stale=$(stale_baseline "$name" "$root")
  if [ -n "$stale" ]; then say "$id" FAIL "stale: $(echo "$stale" | tr '\n' ' ')— .arch/$name.txt names a file that no longer exists; run --measure"; return; fi
  local over
  over=$(awk -v slack="$slack" 'FILENAME==ARGV[1] {base[$1]=$2; next} !($1 in base) {print $1" (new "$2")"; next} $2>base[$1]+slack {print $1" ("base[$1]"->"$2")"}' "$BASE/$name.txt" "$cur")
  if [ -n "$over" ]; then sites "$over"; say "$id" FAIL "$(echo "$over" | tr '\n' ' ')"; return; fi
  local now was; now=$(awk '{s+=$2} END {print s+0}' "$cur"); was=$(awk '{s+=$2} END {print s+0}' "$BASE/$name.txt")
  local note=""; [ "$now" -lt "$was" ] && note="; baseline $was — run --measure to lock the shrink"
  say "$id" PASS "$now in $(wc -l < "$cur" | tr -d ' ') keys, none above baseline$note"
}

# sites <over>: every line the check matched in a file over its count, `{file}:{line}: {text}`, above the
# CHECK line, so a count names its places. A check that keeps no `grep -n` output prints none.
sites() {
  [ -s "$T/raw" ] || return 0
  awk 'FILENAME == ARGV[1] { f = $1; sub(/^[a-z0-9]+:/, "", f); want[f]; next }
    match($0, /^[^:]+:[0-9]+:/) { f = $0; sub(/:.*/, "", f); if (f in want) { t = substr($0, RLENGTH + 1); sub(/^[ \t]+/, "", t); print substr($0, 1, RLENGTH) " " t } }' \
    <(printf '%s\n' "$1") "$T/raw"
}

# count_by_file <raw grep -n output> → "<file> <count>"
count_by_file() { cut -d: -f1 "$1" | sort | uniq -c | awk '{print $2" "$1}'; }

# C1/C2 size ceilings: an over-ceiling file may not appear, and a listed one may
# not grow. A front door's ceiling is CEIL_FRONT, every other source's CEIL_SRC.
chk_C1() {
  wc -l $(cat "$L/src.list") | awk -v ceil="$CEIL_SRC" -v front="$CEIL_FRONT" '
    FILENAME == ARGV[1] { door[$1]; next }
    $2 != "total" && $1 > (($2 in door) ? front : ceil) + 0 { print $2" "$1 }' "$L/front.files" - > "$T/c1"
  ratchet_counts C1-ceiling-src ceiling-src "$T/c1" "$CEIL_SLACK"
}

chk_C2() {
  if [ -s "$L/test.list" ]; then
    wc -l $(cat "$L/test.list") | awk -v ceil="$CEIL_TEST" '$2 != "total" && $1 > ceil {print $2" "$1}' > "$T/c2"
  else
    : > "$T/c2"
  fi
  ratchet_counts C2-ceiling-test ceiling-test "$T/c2" "$CEIL_SLACK"
}

# room prints `ROOM <file> <lines left>` for each Go file within CEIL_ROOM lines of its ceiling, 0 at it and
# below 0 over it: what C1 and C2 leave a change to a file, a baselined one's count and slack included.
room() {
  { wc -l $(cat "$L/src.list") | sed 's/$/ src/'; [ ! -s "$L/test.list" ] || wc -l $(cat "$L/test.list") | sed 's/$/ test/'; } |
    awk -v src="$CEIL_SRC" -v front="$CEIL_FRONT" -v test="$CEIL_TEST" -v slack="$CEIL_SLACK" -v near="$CEIL_ROOM" '
      FILENAME != "-" { if (FILENAME == ARGV[1]) door[$1]; else base[$1] = $2 + slack; next }
      $2 == "total" { next }
      { limit = $3 == "test" ? test : ($2 in door) ? front : src
        if (($2 in base) && base[$2] > limit) limit = base[$2]
        if (limit - $1 <= near + 0) print "ROOM " $2 " " limit - $1 }
    ' "$L/front.files" "$BASE/ceiling-src.txt" "$BASE/ceiling-test.txt" -
}

# C3 cmd/pfm is dispatch: its non-test line total may not exceed .arch/cmd-budget.txt.
chk_C3() {
  n=$(xargs cat < "$L/cmd.list" | wc -l | tr -d ' ')
  if [ ! -s "$L/cmd.list" ]; then say C3-cmd-budget ERROR "no cmd/pfm sources listed — the enumerator did not run"
  elif [ "$MODE" = --measure ]; then
    if ! mkdir -p "$BASE"; then
      say C3-cmd-budget ERROR "could not create .arch directory for cmd-budget"
    else
      budget=""
      budget_ok=1
      if [ -f "$BASE/cmd-budget.txt" ]; then
        if ! budget=$(cat "$BASE/cmd-budget.txt"); then
          say C3-cmd-budget ERROR "could not read .arch/cmd-budget.txt"
          budget_ok=0
        elif [ "$budget" -lt "$n" ]; then
          n=$budget
        fi
      fi
      if [ "$budget_ok" -eq 1 ]; then
        if ! printf '%s\n' "$n" > "$BASE/cmd-budget.txt"; then
          say C3-cmd-budget ERROR "could not write .arch/cmd-budget.txt"
        else
          say C3-cmd-budget MEASURE "budget $n lines -> .arch/cmd-budget.txt"
        fi
      fi
    fi
  elif [ ! -f "$BASE/cmd-budget.txt" ]; then say C3-cmd-budget ERROR "baseline .arch/cmd-budget.txt missing"
  elif [ "$n" -gt "$(cat "$BASE/cmd-budget.txt")" ]; then say C3-cmd-budget FAIL "cmd/pfm = $n > budget $(cat "$BASE/cmd-budget.txt")"
  else say C3-cmd-budget PASS "cmd/pfm = $n <= budget $(cat "$BASE/cmd-budget.txt")"; fi
}

# C4 primitives inside cmd/pfm (exec, SQL, raw fs writes) — each belongs to a package.
chk_C4() {
  if [ ! -s "$L/cmd.list" ]; then say C4-cmd-primitives ERROR "no cmd/pfm sources listed — the enumerator did not run"
  elif g "$T/raw" "$L/cmd.list" -nE 'exec\.Command|sql\.Open\(|os\.(WriteFile|Rename)\('; then count_by_file "$T/raw" > "$T/c4"; ratchet_counts C4-cmd-primitives cmd-primitives "$T/c4"
  else say C4-cmd-primitives ERROR "grep could not read cmd/pfm sources"; fi
}

# C5 one tmux runner, one herdr runner: outside internal/tmux/ and
# internal/herdr/, a file that builds its own tmux or herdr invocation —
# resolves the binary itself (deps.Executable, LookPath), spells it as the head
# of an argv slice or hands it to a runner beside a flag, or assembles the -S
# socket argv itself.
chk_C5() {
  grep -vE '^internal/(tmux|herdr)/' "$L/src.list" > "$T/notmux.list"
  local bin='"(tmux|herdr)"'
  if g "$T/raw" "$T/notmux.list" -lE "deps\.Executable\($bin\)|[lL]ookPath\(($bin|pfmtmux\.Binary)\)|\[\]string\{($bin|pfmtmux\.Binary)|^[[:space:]]*pfmtmux\.Binary,\$|$bin, \"-|\[\]string\{\"-S\", "; then
    cp "$T/raw" "$T/c5"; ratchet C5-tmux-runner tmux-runners "$T/c5"
  else say C5-tmux-runner ERROR "grep could not read sources"; fi
}

# C6 one atomic writer: outside internal/atomicfile/, a file naming an atomic-write
# helper or opening a scratch file itself (os.CreateTemp). The rename is NOT
# required: a scratch file that never reaches os.Rename is still a hand-rolled
# writer (headless/run had three such copies the old both-patterns rule missed).
chk_C6() {
  grep -v '^internal/atomicfile/' "$L/src.list" > "$T/noatomic.list"
  if g "$T/c6" "$T/noatomic.list" -lE '^func (writeAtomic|WriteAtomic|atomicWrite|AtomicWrite|writeFileAtomic|WriteFileAtomic)\(' &&
     g "$T/temps" "$T/noatomic.list" -l 'os\.CreateTemp('; then
    cat "$T/temps" >> "$T/c6"; ratchet C6-atomic-write atomic-writers "$T/c6"
  else say C6-atomic-write ERROR "grep could not read sources"; fi
}

# C7 one SQLite opener: sql.Open outside internal/sqlitedb/.
chk_C7() {
  grep -v '^internal/sqlitedb/' "$L/src.list" > "$T/nosql.list"
  if g "$T/raw" "$T/nosql.list" -nE 'sql\.Open\('; then count_by_file "$T/raw" > "$T/c7"; ratchet_counts C7-sql-open sql-openers "$T/c7"
  else say C7-sql-open ERROR "grep could not read sources"; fi
}

# C8 negation-named directories.
chk_C8() {
  if find internal cmd -type d \( -iname '*util*' -o -name helpers -o -name common -o -name misc -o -name shared \) > "$T/c8"; then ratchet C8-negation-dirs negation-dirs "$T/c8"
  else say C8-negation-dirs ERROR "find failed under internal/ cmd/"; fi
}

# C10 MCP reaches chat verbs through typed calls, never argv into package main,
# and reaches send and capture through internal/chat, never pfmcall directly: a
# call of a pfmcall function (pfmcall.New, a key check) is counted under the key
# pfmcall:<file>, beside the argv count under <file>.
chk_C10() {
  grep '^internal/mcpserv/' "$L/src.list" > "$T/mcp.list"
  if [ ! -s "$T/mcp.list" ]; then say C10-mcp-argv ERROR "no internal/mcpserv sources listed"
  elif g "$T/raw" "$T/mcp.list" -nE 'backend\.dispatch\(|cliAction\(' &&
       g "$T/call" "$T/mcp.list" -nE 'pfmcall\.[A-Z][A-Za-z0-9]*\('; then
    { count_by_file "$T/raw"; count_by_file "$T/call" | sed 's/^/pfmcall:/'; } > "$T/c10"; ratchet_counts C10-mcp-argv mcp-argv-calls "$T/c10"
  else say C10-mcp-argv ERROR "grep could not read internal/mcpserv"; fi
}

# C11 one name per database file: "fleet.db" spelled in Go source.
chk_C11() {
  if g "$T/raw" "$L/src.list" -n '"fleet\.db"'; then count_by_file "$T/raw" > "$T/c11"; ratchet_counts C11-db-names fleet-db-spellings "$T/c11"
  else say C11-db-names ERROR "grep could not read sources"; fi
}

# C12 pfm/CLAUDE.md cites only what exists: packages, *.md docs, PFM_* variables something reads.
chk_C12() {
  if [ ! -f CLAUDE.md ]; then say C12-claude-pointers ERROR "pfm/CLAUDE.md missing"
  else
    : > "$T/c12"
    for p in $(grep -oE '^\| `[a-z/]+/`' CLAUDE.md | tr -d '|` '; grep -oE '`[a-z/]+/`' CLAUDE.md | grep -vE '^`(cmd|internal|testdata|e2e)' | tr -d '`'); do
      # A generated directory the repo root's .gitignore names (`/tmp/`) resolves before any build made it.
      [ -d "internal/$p" ] || [ -d "$p" ] || [ -d "../$p" ] \
        || grep -qxE "/?${p%/}/?" ../.gitignore 2>/dev/null || echo "$p" >> "$T/c12"
    done
    for f in $(grep -oE '`?[A-Z][A-Z_]+\.md`?' CLAUDE.md | tr -d '`' | sort -u); do [ -e "$f" ] || [ -e "../$f" ] || echo "$f" >> "$T/c12"; done
    # A PFM_* name counts as read only when production code uses it beyond
    # declaring it: the literal on a line that is not `name = "PFM_X"`, or the
    # declared constant's name on some other line. A constant only tests set is
    # a dead knob, not a read.
    grep -hE '"PFM_[A-Z_]+"' $(cat "$L/src.list") > "$T/uses-all" || true
    grep -oE '^[[:space:]]*(const[[:space:]]+)?[A-Za-z_][A-Za-z0-9_]*' "$T/uses-all" | awk '{print $NF}' | sort -u > "$T/use-names"
    : > "$T/name-uses"
    if [ -s "$T/use-names" ]; then
      grep -hwE "$(paste -sd '|' "$T/use-names")" $(cat "$L/src.list") > "$T/name-uses" || true
    fi
    grep -oE 'PFM_[A-Z_]+' CLAUDE.md | sort -u > "$T/vars"
    awk '
      FILENAME == ARGV[1] { vars[++count]=$0; next }
      FILENAME == ARGV[2] {
        for (i=1; i<=count; i++) {
          v=vars[i]
          if (index($0, "\"" v "\"") == 0) continue
          decl="^[[:space:]]*(const[[:space:]]+)?[A-Za-z_][A-Za-z0-9_]*[[:space:]]*(string[[:space:]]*)?=[[:space:]]*\"" v "\""
          if ($0 !~ decl) { read[v]=1; continue }
          match($0, /^[[:space:]]*(const[[:space:]]+)?[A-Za-z_][A-Za-z0-9_]*/)
          name=substr($0, RSTART, RLENGTH)
          sub(/^.*[[:space:]]/, "", name)
          names[v SUBSEP name]=1
        }
        next
      }
      {
        for (key in names) {
          split(key, parts, SUBSEP)
          v=parts[1]; name=parts[2]
          if (index($0, "\"" v "\"") == 0 && $0 ~ ("(^|[^[:alnum:]_])" name "([^[:alnum:]_]|$)")) read[v]=1
        }
      }
      END { for (i=1; i<=count; i++) { v=vars[i]; if (!read[v]) print v } }
    ' "$T/vars" "$T/uses-all" "$T/name-uses" >> "$T/c12"
    ratchet C12-claude-pointers claude-dangling "$T/c12"
  fi
}

# C13 tests mirror sources: every x.go has x_test.go, or x_jail_test.go when every test of it is real.
chk_C13() {
  while read -r s; do [ -e "${s%.go}_test.go" ] || [ -e "${s%.go}_jail_test.go" ] || echo "$s"; done < "$L/src.list" > "$T/c13"
  ratchet C13-test-mirror untested-sources "$T/c13"
}

# C14 every dispatched top-level command appears in usage (structural once a command table lands).
chk_C14() {
  cases=$(awk '/^func run\(/,/^}/' cmd/pfm/main.go | grep -oE 'case "[a-z-]+"' | grep -oE '"[a-z-]+"' | tr -d '"' | grep -vE '^(help|version|internal)$')
  if [ -z "$cases" ]; then say C14-usage-parity ERROR "no case labels parsed from cmd/pfm/main.go run()"
  else
    usage="$(awk '/^func printUsage/,/^}/' cmd/pfm/main.go)"
    : > "$T/c14"; for c in $cases; do grep -qE "\"  $c " <<<"$usage" || echo "$c" >> "$T/c14"; done
    ratchet C14-usage-parity usage-missing "$T/c14"
  fi
}

# C15 every `pfm internal` entry appears in its usage line (structural once hooks.Table lands).
chk_C15() {
  iv=$(awk '/^func runInternalEntry\(/,/^}/' cmd/pfm/main.go | grep -oE 'args\[0\] (==|!=) "[a-z-]+"' | grep -oE '"[a-z-]+"' | tr -d '"' | sort -u)
  line=$(grep -oE 'usage: pfm internal [a-z-]+(\|[a-z-]+)+' cmd/pfm/main.go | head -1)
  if [ -z "$iv" ]; then say C15-internal-usage ERROR "no entries parsed from cmd/pfm/main.go runInternalEntry()"
  elif [ -z "$line" ]; then say C15-internal-usage ERROR "no multi-entry 'usage: pfm internal a|b' line in cmd/pfm/main.go"
  else
    : > "$T/c15"; for v in $iv; do grep -qE "(^|[ |])$v([|]|$)" <<<"$line" || echo "$v" >> "$T/c15"; done
    ratchet C15-internal-usage internal-usage-missing "$T/c15"
  fi
}

# C16 PFM_* environment reads stay inside internal/paths — spelled as a literal
# or through any constant that holds a "PFM_*" name (paths.EnvHome, a local
# fooEnv), since a read through a name is still a read.
chk_C16() {
  grep -v '^internal/paths/' "$L/src.list" > "$T/nopaths.list"
  if g "$T/decl" "$L/src.list" -ohE '\b[A-Za-z_][A-Za-z0-9_]*[[:space:]]*(string[[:space:]]*)?=[[:space:]]*"PFM_[A-Z0-9_]+"'; then
    names=$(grep -oE '^[A-Za-z_][A-Za-z0-9_]*' "$T/decl" | sort -u | paste -sd'|' -)
    envread='(Getenv|LookupEnv)\("PFM_'; [ -n "$names" ] && envread="$envread|(Getenv|LookupEnv)\\(([A-Za-z_]+\\.)?($names)\\)"
    if g "$T/raw" "$T/nopaths.list" -nE "$envread"; then count_by_file "$T/raw" > "$T/c16"; ratchet_counts C16-env-outside-paths env-outside-paths "$T/c16"
    else say C16-env-outside-paths ERROR "grep could not read sources"; fi
  else say C16-env-outside-paths ERROR "grep could not read the PFM_* name declarations"; fi
}

# C17 one free function per name: the same unexported free-function name in two
# files is a twin waiting to diverge (clipRunes x5, isLive/IsLive with opposite
# answers). Case-folded so IsLive and isLive collide. Methods are excluded (a
# String() per type is the language), as are _linux/_darwin pairs, which define
# one identifier twice BY DESIGN (pfm/CLAUDE.md § one binary, two kernels).
chk_C17() {
  grep -vE '_(linux|darwin)\.go$' "$L/src.list" > "$T/nokernel.list"
  if g "$T/raw" "$T/nokernel.list" -nE '^func [A-Za-z_][A-Za-z0-9_]*\('; then
    awk -F: '{ match($3, /^func [A-Za-z_][A-Za-z0-9_]*/); n=tolower(substr($3, 6, RLENGTH-5)); if (n!="main" && n!="init") print n" "$1 }' "$T/raw" \
      | sort -u | awk '{files[$1]=files[$1]" "$2; c[$1]++} END {for (n in c) if (c[n]>1) print n":"files[n]}' | sort > "$T/c17"
    ratchet C17-dup-functions dup-functions "$T/c17"
  else say C17-dup-functions ERROR "grep could not read function declarations"; fi
}

# C18 one spelling per engine: OpenCode is the brand; Opencode / Oc* / oc* are
# drift, and GPT is an undeclared synonym for Codex. Count per file, only shrinks.
chk_C18() {
  if g "$T/raw" "$L/all.list" -nE 'Opencode|\b[oO]c[A-Z][A-Za-z]+|GPT'; then count_by_file "$T/raw" > "$T/c18"; ratchet_counts C18-engine-spellings engine-spellings "$T/c18"
  else say C18-engine-spellings ERROR "grep could not read sources"; fi
}

# C19 one environment namespace: CHAT_*, CC_* reads are pfm's own
# variables under a foreign prefix — a `grep PFM_` never finds them.
chk_C19() {
  if g "$T/raw" "$L/src.list" -nE '(Getenv|LookupEnv)\("(CHAT|CC)_'; then count_by_file "$T/raw" > "$T/c19"; ratchet_counts C19-env-namespace env-namespace "$T/c19"
  else say C19-env-namespace ERROR "grep could not read sources"; fi
}

# C20 one name for ~/.codex: CodexHome. codexRoot / CodexRoot / AccountHome
# name the same directory in 43 files a `grep CodexHome` misses.
chk_C20() {
  if g "$T/raw" "$L/src.list" -nE '\b[cC]odexRoot\b|\bAccountHome\b'; then count_by_file "$T/raw" > "$T/c20"; ratchet_counts C20-codex-home codex-home "$T/c20"
  else say C20-codex-home ERROR "grep could not read sources"; fi
}

# C21 one test jail: a test that hand-rolls its scratch root with
# os.MkdirTemp("/tmp", ...) instead of testjail.ShortRoot has its own copy of
# the jail, and the six copies already disagree on the DB path.
chk_C21() {
  grep -v '^internal/testjail/' "$L/test.list" > "$T/nojail.list"
  if g "$T/raw" "$T/nojail.list" -n 'os\.MkdirTemp("/tmp"'; then count_by_file "$T/raw" > "$T/c21"; ratchet_counts C21-test-jail test-jail-copies "$T/c21"
  else say C21-test-jail ERROR "grep could not read tests"; fi
}

# C22 host doors stay inside their four seam packages: a bare os.Getenv/
# LookupEnv/UserHomeDir/user.Current/exec.Command/exec.CommandContext/
# exec.LookPath/time.Now/Sleep/After/NewTimer/NewTicker/Tick/net.Dial/
# net.Listen in non-test code outside internal/{clock,deps,paths,tmux} is a
# door the unit-test law (§ Three seams item 4) has not seamed yet; the baseline
# only shrinks as later batches migrate a package onto clock.Clock,
# deps.Runner, tmux.Fake or paths.Env. internal/mockengine + cmd/mock-engine
# are the fifth seam: the mock IS a host (exec, env, files, clock) — the thing
# the other four fake — so its doors are its purpose, not a leak to migrate.
# internal/testwait is the tests' wait door (C36): the one place a test's wait
# reaches the real clock, under its hung-only limit.
chk_C22() {
  grep -vE '^(internal/(clock|deps|paths|tmux|mockengine|testwait)|cmd/mock-engine)/' "$L/src.list" > "$T/noseam.list"
  if g "$T/raw" "$T/noseam.list" -nE 'os\.Getenv|LookupEnv|UserHomeDir|user\.Current|exec\.Command|exec\.CommandContext|exec\.LookPath|time\.Now|time\.Sleep|time\.After|time\.NewTimer|time\.NewTicker|time\.Tick|net\.Dial|net\.Listen'; then
    count_by_file "$T/raw" > "$T/c22"; ratchet_counts C22-host-doors host-doors "$T/c22"
  else say C22-host-doors ERROR "grep could not read sources"; fi
}

# C23 one activity log: a bare log.Print*/log.Fatal* or a hand-rolled
# fmt.Fprint*(os.Stderr in non-test code writes where nothing can read it back
# — no level, no fields, no destination a field report or a lane beat can
# attach. internal/obs IS the destination and cmd/pfm's stderr IS a verb's user-facing
# output, so both are outside the count; every other package moves onto
# obs.Logger/obs.Span as part B migrates it, and this baseline only shrinks.
chk_C23() {
  grep -vE '^(internal/obs/|cmd/pfm/)' "$L/src.list" > "$T/noobs.list"
  if g "$T/raw" "$T/noobs.list" -nHE '\blog\.(Print|Fatal)|fmt\.Fprint[a-zA-Z]*\(os\.Stderr'; then
    count_by_file "$T/raw" > "$T/c23"; ratchet_counts C23-bare-log bare-log "$T/c23"
  else say C23-bare-log ERROR "grep could not read sources"; fi
}

# C25 one test jail per test process: a package with tests whose TestMain does
# not reach testjail.Run (or RunInJail) runs its tests against the real HOME and the live fleet
# database, and its profile row is never written. A package is judged by the
# directory of its _test.go files (testdata trees are fixtures, not packages);
# internal/testjail IS the jail, so its TestMain calls Run(m) unqualified.
chk_C25() {
  grep -vE '(^|/)testdata/' "$L/test.list" > "$T/judged.list"
  if [ ! -s "$T/judged.list" ]; then
    say C25-testmain-jail PASS "0 test packages"
    return
  fi
  # One grep per question over every judged file, then the decision per directory
  # on the file lists: a directory is jailed when one of its files both defines
  # TestMain and calls the jail. The jail's own package (the directory
  # internal/testjail, not the trees under it) calls Run unqualified.
  grep -vE '^internal/testjail/[^/]+$' "$T/judged.list" > "$T/other.list"
  grep -E '^internal/testjail/[^/]+$' "$T/judged.list" > "$T/self.list"
  c25_err=0
  g "$T/mains" "$T/judged.list" -l 'func TestMain(' || c25_err=1
  : > "$T/calls"
  if [ -s "$T/other.list" ]; then
    g "$T/calls" "$T/other.list" -lE 'testjail\.Run(InJail)?\(' || c25_err=1
  fi
  if [ -s "$T/self.list" ]; then
    if g "$T/selfcalls" "$T/self.list" -lE '(^|[^[:alnum:]_.])Run(InJail)?\('; then cat "$T/selfcalls" >> "$T/calls"; else c25_err=1; fi
  fi
  if [ "$c25_err" -eq 1 ]; then say C25-testmain-jail ERROR "grep could not read tests"; return; fi
  sort -u "$T/mains" > "$T/mains.sorted"
  sort -u "$T/calls" > "$T/calls.sorted"
  comm -12 "$T/mains.sorted" "$T/calls.sorted" | sed 's|/[^/]*$||' | sort -u > "$T/jailed.dirs"
  sed 's|/[^/]*$||' "$T/judged.list" | sort -u > "$T/dirs"
  comm -23 "$T/dirs" "$T/jailed.dirs" > "$T/c25"
  ratchet C25-testmain-jail testmain-jail "$T/c25"
}

# C26 one executable writer in tests: a test that writes a file with an exec
# bit and then runs it races every fork of its process — a child forked while
# the file is open for writing keeps the write descriptor until its own exec
# closes it, and the run fails with ETXTBSY ("text file busy"). Every such write
# goes through testjail.WriteExecutable, which holds syscall.ForkLock's read
# side. Judged: every _test.go and every file of internal/testjail. Flagged: an
# os.WriteFile (a call spanning lines included) whose mode is a literal with the
# owner-exec bit, or not a literal at all (a mode the caller passes may carry
# one). Exempt: a write inside a function that takes syscall.ForkLock.RLock() —
# the helper itself and its twins in the packages testjail imports (deps,
# config), which cannot import it back.
chk_C26() {
  { cat "$L/test.list"; grep '^internal/testjail/' "$L/src.list"; } | sort -u > "$T/judged.list"
  [ -s "$T/judged.list" ] || { say C26-exec-write ERROR "no test files listed — the enumerator did not run"; return; }
  # A character scanner, not a line grep: it follows a call across lines and
  # skips parentheses and commas inside strings, runes and raw strings.
  # shellcheck disable=SC2016 # the awk program is single-quoted on purpose
  if ! awk '
    function judge(  m, d, v) {
      m = arg; if (m !~ /[^ \t]/) m = last
      gsub(/^[ \t]+|[ \t]+$/, "", m)
      if (locked) return
      if (m ~ /^0[oO]?[0-7_]+$/) { d = m; sub(/^0[oO]?/, "", d); gsub(/_/, "", d)
        if (length(d) >= 3 && substr(d, length(d) - 2, 1) ~ /[1357]/) print FILENAME ":" start; return }
      if (m ~ /^[1-9][0-9_]*$/) { v = m; gsub(/_/, "", v); if (int(v / 64) % 2 == 1) print FILENAME ":" start; return }
      print FILENAME ":" start
    }
    FNR == 1 { incall = 0; inraw = 0; locked = 0 }
    /^func / { locked = 0 }
    {
      line = $0; n = length(line); i = 1; instr = 0
      if (!inraw && index(line, "syscall.ForkLock.RLock()")) locked = 1
      # Outside a call and a raw string, a line with neither a backquote nor the call changes no state.
      if (!inraw && !incall && !index(line, "`") && !index(line, "os.WriteFile(")) next
      while (i <= n) {
        c = substr(line, i, 1)
        if (inraw) { if (c == "`") inraw = 0; if (incall) arg = arg c; i++; continue }
        if (instr) {
          if (c == "\\") { if (incall) arg = arg substr(line, i, 2); i += 2; continue }
          if (c == q) instr = 0
          if (incall) arg = arg c; i++; continue
        }
        if (c == "/" && substr(line, i + 1, 1) == "/") break
        if (c == "\"" || c == "\047") { instr = 1; q = c; if (incall) arg = arg c; i++; continue }
        if (c == "`") { inraw = 1; if (incall) arg = arg c; i++; continue }
        if (!incall) {
          if (substr(line, i, 13) == "os.WriteFile(" && (i == 1 || substr(line, i - 1, 1) !~ /[A-Za-z0-9_.]/)) {
            incall = 1; depth = 1; arg = ""; last = ""; start = FNR; i += 13; continue
          }
          i++; continue
        }
        if (c == "(" || c == "[" || c == "{") depth++
        else if (c == ")" || c == "]" || c == "}") { depth--; if (depth == 0) { judge(); incall = 0; i++; continue } }
        else if (c == "," && depth == 1) { if (arg ~ /[^ \t]/) last = arg; arg = ""; i++; continue }
        arg = arg c; i++
      }
      if (incall) arg = arg " "
    }
  ' $(cat "$T/judged.list") > "$T/c26"; then
    say C26-exec-write ERROR "awk could not read the test files"; return
  fi
  ratchet C26-exec-write exec-writes "$T/c26"
}

# C27 identity is read in one place: TMUX, TMUX_PANE, HERDR_SOCKET_PATH,
# HERDR_PANE_ID, CLAUDE_CODE_SESSION_ID, CODEX_THREAD_ID and CHAT_SENDER_* are
# read through internal/resolve (EnvironmentOf, CallerEnvironment,
# ProcessEnvironment), whose snapshot names its subject: this process or another
# one. A read is a getter (Get, getenv, env, environ[…]) handed the literal or any
# constant that holds one of those names; a write (EnvironmentWith, "TMUX=") is
# no read. Count per file, only shrinks.
chk_C27() {
  local names='TMUX|TMUX_PANE|HERDR_SOCKET_PATH|HERDR_PANE_ID|CLAUDE_CODE_SESSION_ID|CODEX_THREAD_ID|CHAT_SENDER_[A-Z0-9_]+'
  grep -vE '^internal/(resolve|paths)/' "$L/src.list" > "$T/noresolve.list"
  if g "$T/decl" "$L/src.list" -ohE "\b[A-Za-z_][A-Za-z0-9_]*[[:space:]]*(string[[:space:]]*)?=[[:space:]]*\"($names)\""; then
    local consts arg; consts=$(grep -oE '^[A-Za-z_][A-Za-z0-9_]*' "$T/decl" | sort -u | paste -sd'|' -)
    arg="\"($names)\""; [ -n "$consts" ] && arg="($arg|([A-Za-z_]+\.)?($consts))"
    if g "$T/raw" "$T/noresolve.list" -nE "([gG]et|[eE]nv|[eE]nviron|[eE]nvironment)[[:space:]]*[([][[:space:]]*$arg[[:space:]]*[])]"; then
      count_by_file "$T/raw" > "$T/c27"; ratchet_counts C27-identity-env identity-env "$T/c27"
    else say C27-identity-env ERROR "grep could not read sources"; fi
  else say C27-identity-env ERROR "grep could not read the identity name declarations"; fi
}

# C28 one signal door: a pid is signalled only through internal/gather's door
# (signal.go, signal_linux.go, signal_darwin.go), which re-reads the process's
# start time, uid and argv before it sends, and pidalive.go's signal-0 probe.
# Elsewhere a kill primitive (syscall or unix Kill, Killpg, Tgkill, Tkill,
# PidfdSendSignal, a call or a function value), an *os.Process signalled
# (.Process.Signal/.Kill) or obtained (os.FindProcess, os.StartProcess, an
# *os.Process type, a variable holding cmd.Process) is counted per file. The
# baseline holds only own-child sites, each with its reason in
# .arch/exceptions.md. Count per file, only shrinks.
chk_C28() {
  grep -vE '^internal/gather/(signal|signal_linux|signal_darwin|pidalive)\.go$' "$L/src.list" > "$T/nodoor.list"
  local primitive='\b(syscall|unix)\.(Kill|Killpg|Tgkill|Tkill|PidfdSendSignal)\b'
  local process='\.Process\.(Signal|Kill)\(|\bos\.(FindProcess|StartProcess)\(|\*os\.Process\b|=[[:space:]]*[A-Za-z_][A-Za-z0-9_.]*\.Process[[:space:]]*$'
  if g "$T/raw" "$T/nodoor.list" -nE "$primitive|$process"; then
    count_by_file "$T/raw" > "$T/c28"; ratchet_counts C28-signal-door signal-door "$T/c28"
  else say C28-signal-door ERROR "grep could not read sources"; fi
}

# C29 and C32 share the OS door's parts. The doors are
# internal/{deps,servicemanager,gather,paths,atomicfile}; internal/mockengine,
# internal/hostfixture and cmd/mock-engine build fake proc trees and scripted
# platform commands, so they are skipped too. OS_NAME_READ reads or compares the
# OS name; OS_PROC_LIVE names the live /proc or cgroup tree.
OS_DOOR_EXEMPT='^internal/(deps|servicemanager|gather|paths|atomicfile|mockengine|hostfixture)/|^cmd/mock-engine/'
OS_NAME_READ='\bruntime\.GOOS\b|(==|!=)[[:space:]]*"(darwin|linux)"|"(darwin|linux)"[[:space:]]*(==|!=)|case[[:space:]]+"(darwin|linux)"'
OS_PROC_LIVE='"/proc\b|"/sys/fs/cgroup|\bpaths\.(SystemProcRoot|ProcRootOr)\b'

# os_door_names <id>: sets names to the one-OS commands, every
# internal/deps/registry.go Name whose Platforms list holds exactly one element,
# joined by |, so the list never drifts from the registry; says ERROR and
# returns 1 when it cannot. It runs in the caller's shell, never in $(…), so its
# ERROR line reaches the job's output.
os_door_names() {
  local registry=internal/deps/registry.go
  # A missing registry is this ERROR alone: awk's own complaint on stderr would
  # interleave with another check's line in the shared output.
  [ -r "$registry" ] || { say "$1" ERROR "could not read $registry"; return 1; }
  if ! names=$(awk '
      /^[[:space:]]*Name:[[:space:]]*"/ { n = $0; sub(/^[^"]*"/, "", n); sub(/".*/, "", n); next }
      /^[[:space:]]*Name:/ { n = ""; next }
      /Platforms:/ && n != "" { p = $0; sub(/.*\{/, "", p); sub(/\}.*/, "", p); if (p !~ /,/ && p ~ /[^[:space:]]/) print n; n = "" }
    ' "$registry" 2>/dev/null | paste -sd'|' -); then
    say "$1" ERROR "could not read $registry"; return 1
  fi
  [ -n "$names" ] || { say "$1" ERROR "no one-platform command derived from $registry — the enumerator did not run"; return 1; }
}

# os_door_split <id> <list> <what>: the list's files outside the doors, split into
# $T/tagged.list, those selected by OS (an _{os}.go or _{os}_test.go name, or a
# //go:build line naming an OS), and $T/untagged.list; says ERROR and returns 1
# when it cannot read them.
os_door_split() {
  grep -vE "$OS_DOOR_EXEMPT" "$2" > "$T/nodoor.list"
  [ -s "$T/nodoor.list" ] || { say "$1" ERROR "no $3 outside the doors listed — the enumerator did not run"; return 1; }
  # A //go:build line counts only before the package clause, where Go reads it.
  if ! awk '
      FNR == 1 && FILENAME ~ /_(linux|darwin|other|bsd|unix|windows)(_test)?\.go$/ { print FILENAME; nextfile }
      /^package / { nextfile }
      /^\/\/go:build/ { if ($0 ~ /(^|[^A-Za-z0-9_])(linux|darwin|windows|freebsd|openbsd|netbsd|dragonfly|solaris|unix|bsd)([^A-Za-z0-9_]|$)/) print FILENAME; nextfile }
    ' $(cat "$T/nodoor.list") > "$T/tagged.raw"; then
    say "$1" ERROR "awk could not read the build constraints"; return 1
  fi
  sort -u "$T/tagged.raw" > "$T/tagged.list"
  comm -23 "$T/nodoor.list" "$T/tagged.list" > "$T/untagged.list"
}

# C29 one door per OS operation: an OS difference lives inside its door. Outside
# the doors, in an untagged production file, a line that reads or compares the OS
# name, reads /proc or a cgroup (a proc file named as a path component included),
# or names a one-OS command counts. A file selected by OS counts 1. Count per
# file, only shrinks; each baselined entry carries its reason in
# .arch/exceptions.md.
chk_C29() {
  local names; os_door_names C29-os-door || return
  os_door_split C29-os-door "$L/src.list" "production sources" || return
  local proc='Join\(.*,[[:space:]]*"(stat|statm|status|cmdline|environ|exe|fd|fdinfo|cgroup|meminfo|loadavg|uptime|mountinfo)"\)|"net",[[:space:]]*"unix"'
  if g "$T/raw" "$T/untagged.list" -nE "$OS_NAME_READ|$OS_PROC_LIVE|$proc|\"($names)\""; then
    { count_by_file "$T/raw"; awk '{print $1" 1"}' "$T/tagged.list"; } > "$T/c29"; ratchet_counts C29-os-door os-door "$T/c29"
  else say C29-os-door ERROR "grep could not read sources"; fi
}

# C32 the OS door in test code: C29's rule over every _test.go file, the
# journey's and e2e's included, with the same doors and fake builders skipped
# (internal/testjail is not: it builds no fake proc tree, and its own OS reads
# sit in its OS-selected profile_ and pty_ files). A test builds fake proc trees
# by component name and scripts one-OS commands into a fake runner, so neither
# counts; a line that reads or compares the OS name, names the live /proc or
# cgroup tree, or execs a one-OS command does. A file selected by OS does not
# count. Count per file, only shrinks; each baselined entry carries its reason
# in .arch/exceptions.md.
chk_C32() {
  local names; os_door_names C32-os-door-test || return
  os_door_split C32-os-door-test "$L/test.list" "test files" || return
  local exec="exec\.Command(Context)?\(([A-Za-z_.]+,[[:space:]]*)?\"($names)\""
  if g "$T/raw" "$T/untagged.list" -nE "$OS_NAME_READ|$OS_PROC_LIVE|$exec"; then
    count_by_file "$T/raw" > "$T/c32"; ratchet_counts C32-os-door-test os-door-test "$T/c32"
  else say C32-os-door-test ERROR "grep could not read test files"; fi
}

# C33 jail tests: scripts/test-kinds.sh names every test of a jail file real. A jail file's real-test
# count may only fall from .arch/jail-tests.txt, and every jail file is named in a `- C33` line of
# .arch/exceptions.md as `{file}` ({count}) with a count at least its baseline row's: raising a row
# takes its reason's count with it. A real test is kept until a fake or the journey can play it. FAIL
# names the file and its count over the baseline, or the jail file whose reason is missing.
chk_C33() {
  if ! bash "$SCRIPTS/test-kinds.sh" --list "$PFM" > "$T/kinds"; then
    say C33-jail-tests ERROR "test-kinds.sh could not look: $(head -n 1 "$T/kinds")"; return
  fi
  awk -F '\t' '$1 == "real" {n[($2 == "." ? "" : $2 "/") $3]++} END {for (f in n) print f " " n[f]}' "$T/kinds" > "$T/c33-files"
  local files verdict=""
  files=$( (T="$T/f"; mkdir -p "$T" && ratchet_counts C33-jail-tests jail-tests "$T/../c33-files") )
  case $(awk '{print $3}' <<<"$files") in
    ERROR) say C33-jail-tests ERROR "$(c33_detail "$files")"; return ;;
    FAIL) verdict=$(c33_detail "$files") ;;
  esac
  if [ "$MODE" = --measure ]; then
    say C33-jail-tests MEASURE "$(c33_detail "$files")"; return
  fi
  local unreasoned
  # shellcheck disable=SC2016 # the awk program is single-quoted on purpose
  unreasoned=$(awk 'FILENAME == ARGV[1] {
      if ($0 !~ /^- C33 /) next
      line = $0
      while (match(line, /`[^`]+` \([0-9]+\)/)) {
        item = substr(line, RSTART, RLENGTH); line = substr(line, RSTART + RLENGTH)
        file = item; sub(/^`/, "", file); sub(/`.*/, "", file)
        count = item; sub(/.*\(/, "", count); sub(/\)$/, "", count)
        reason[file] = count + 0
      }
      next
    }
    !($1 in reason) || reason[$1] < $2 + 0 {print $1}' "$BASE/exceptions.md" "$BASE/jail-tests.txt") ||
    { say C33-jail-tests ERROR "awk could not read .arch/exceptions.md or .arch/jail-tests.txt"; return; }
  if [ -n "$unreasoned" ]; then
    verdict="${verdict:+$verdict; }no C33 reason in .arch/exceptions.md for $(echo "$unreasoned" | tr '\n' ' ' | sed 's/ $//')"
  fi
  if [ -n "$verdict" ]; then say C33-jail-tests FAIL "$verdict"; return; fi
  say C33-jail-tests PASS "$(c33_detail "$files")"
}

# C34 every jail file carries the jail build tag: a `{name}_jail_test.go` or `{name}_jail_{os}_test.go`
# whose `//go:build` line does not open with the `jail` term (`//go:build jail`, `//go:build jail && linux`)
# compiles into a plain `go test ./...`, the unit tier, and runs a real-resource test on whatever
# machine started it. No baseline: FAIL names every untagged jail file.
chk_C34() {
  grep -E '_jail(_(linux|darwin))?_test\.go$' "$L/test.list" > "$T/jail.list"
  if [ ! -s "$T/jail.list" ]; then say C34-jail-tag PASS "0 jail files"; return; fi
  : > "$T/tagged"
  g "$T/tagged" "$T/jail.list" -lE '^//go:build jail( && .+)?$'
  [ $? -le 1 ] || { say C34-jail-tag ERROR "grep could not read the jail files"; return; }
  local untagged
  untagged=$(sort -u "$T/tagged" | comm -23 "$T/jail.list" -)
  if [ -n "$untagged" ]; then
    say C34-jail-tag FAIL "no leading \`//go:build jail\` line: $(echo "$untagged" | tr '\n' ' ' | sed 's/ $//')"; return
  fi
  say C34-jail-tag PASS "$(wc -l < "$T/jail.list" | tr -d ' ') jail files tagged"
}

# c33_detail <CHECK line>: the line's detail, its id and verdict cut.
c33_detail() { sed -E 's/^CHECK +[^ ]+ +[A-Z]+ +//; s/ +$//' <<<"$1"; }

# C30 one shell door per OS operation: scripts/platform.sh is the door, and a
# non-comment line elsewhere in scripts/, .claude/scripts/, pfm/scripts/ or
# pfm/Makefile that branches on the OS name or names a one-OS or GNU/BSD-split
# tool counts. Tests (_test.sh, test-*.sh) stub those tools, and this script
# names them, so neither is read. Files are named from the repo root. Count per
# file, only shrinks; each baselined entry carries its reason in
# .arch/exceptions.md.
chk_C30() {
  if ! (cd .. && shopt -s nullglob && for f in scripts/*.sh .claude/scripts/*.sh pfm/scripts/*.sh pfm/Makefile; do if [ -f "$f" ]; then echo "$f"; fi; done) > "$T/shell.raw"; then
    say C30-shell-platform ERROR "could not list the shell sources under $PFM/.."; return
  fi
  grep -vE '(^|/)[^/]*_test\.sh$|(^|/)test-[^/]*\.sh$|^scripts/platform\.sh$|^pfm/scripts/arch-check\.sh$' "$T/shell.raw" | sort -u > "$T/shell.list"
  local pattern='\buname\b|\$OSTYPE|\bDarwin\b|\bsha256sum\b|\bshasum\b|\bstat[[:space:]]+-[cf]\b|\bnproc\b|\bgetconf\b|\bsysctl\b|\blaunchctl\b|\bsystemctl\b|\bjournalctl\b|\bpgrep\b|\bpkill\b'
  if (cd .. && g "$T/raw" "$T/shell.list" -nE "$pattern"); then
    grep -vE '^[^:]+:[0-9]+:[[:space:]]*#' "$T/raw" > "$T/code"
    count_by_file "$T/code" > "$T/c30"; ratchet_counts C30-shell-platform shell-platform "$T/c30" 0 ..
  else say C30-shell-platform ERROR "no shell sources listed under $PFM/.., or grep could not read them"; fi
}

# C31 every package has a front door whose menu names its files: the front door
# ($L/front.list) opens with the `// Package` doc comment, the comment block
# directly above its package clause, and that block names every other non-test
# file of the package by its base name. Counted per package directory: 1 when
# the front door is missing or has no package doc, plus 1 per file its menu does
# not name, so a baselined package that gains an unnamed file grows its count
# and FAILs. It holds the package-doc rule (formerly C9) too: no doc counts 1.
chk_C31() {
  # shellcheck disable=SC2016 # the awk program is single-quoted on purpose
  if ! awk '
      # named: text names the file name as a whole word, not inside a longer one.
      function named(text, name,   i) {
        while ((i = index(text, name)) > 0) {
          if (substr(text, i - 1, 1) !~ /[A-Za-z0-9_.\/-]/ && substr(text, i + length(name), 1) !~ /[A-Za-z0-9_]/) return 1
          text = substr(text, i + 1)
        }
        return 0
      }
      FILENAME == ARGV[1] { front[$1] = $2; isfront[$2]; next }
      FILENAME == ARGV[2] {
        if ($0 in isfront) next
        d = $0; b = $0; if (!sub(/\/[^\/]*$/, "", d)) d = "."; sub(/.*\//, "", b)
        others[d] = others[d] SUBSEP b; next
      }
      FNR == 1 { block = "" }
      /^\/\// { block = block "\n" $0; next }
      /^package / { doc[FILENAME] = block; nextfile }
      { block = "" }
      END {
        for (d in front) {
          text = doc[front[d]]; n = (text ~ /^\n\/\/ Package /) ? 0 : 1
          c = split(others[d], files, SUBSEP)
          for (i = 1; i <= c; i++) if (files[i] != "" && !named(text, files[i])) n++
          if (n) print d " " n
        }
      }
    ' "$L/front.list" "$L/src.list" $(cat "$L/front.files") > "$T/c31"; then
    say C31-front-door ERROR "awk could not read the front doors"; return
  fi
  ratchet_counts C31-front-door front-door "$T/c31"
}

# C35 exact assertions: scripts/testassert reads every test function with go/parser and classes it by
# its checks, through the helpers it calls; a test whose every value check is a substring or regexp
# match (strings/bytes Contains, HasPrefix, HasSuffix, Index…, a regexp Match/Find) is substring-only
# (the flights testing rule: assert the exact value). The set only shrinks: a substring-only test, `{file} {Func}`,
# that .arch/substring-tests.txt lacks FAILs naming it. ERROR when testassert cannot parse a file or
# the Go toolchain cannot run it.
chk_C35() {
  if ! { grep -v '\(^\|/\)testdata/' "$L/all.list" || [ $? = 1 ]; } |
    go -C "$SCRIPTS/.." run ./scripts/testassert -root "$PFM" > "$T/c35" 2> "$T/c35.err"; then
    say C35-substring-tests ERROR "testassert could not look: $(head -n 1 "$T/c35.err")"; return
  fi
  ratchet C35-substring-tests substring-tests "$T/c35"
}

# C24 lives in its own script; its exit status (0 PASS · 1 FAIL · 2 ERROR) joins the
# maximum below, and the status file is how the job hands it over.
chk_C24() { bash "$PFM/scripts/arch-c24.sh" "$MODE"; echo $? > "$L/jobs/C24.status"; }

# C36 clock door (timing-free-tests): no test waits on, or bounds by, the real clock except through the
# wait door internal/testwait. scripts/testclock reads the judged files with go/parser and lists every
# banned spelling (its header names the doors); the door's own file is never judged, and there is no
# baseline, allowlist or exception: any finding FAILs, one `{file}:{line} door {n} {spelling}` line
# each above the CHECK line. Judged: every _test.go, every Go file of the test-support packages (a
# package directory named {x}test included), and
# every fixture script under a testdata/ directory. ERROR when testclock cannot read a file or the Go
# toolchain cannot run it, or a named path judges nothing. The full run judges the whole set;
# `arch-check.sh --clock [path...]` runs it alone over the named paths, relative to pfm/ (a pfm/
# prefix is dropped), each a file or a directory (`.` the whole judged set).
CLOCK_SUPPORT='^((internal/(mockengine|hostfixture|testjail)|cmd/mock-engine|journey/harness)/|internal/([a-z]+/)*[a-z]+test/)'
chk_C36() {
  { cat "$L/test.list"; grep -E "$CLOCK_SUPPORT" "$L/src.list"
    repo_git ls-files -co --exclude-standard | { grep -E '(^|/)testdata/' || [ $? = 1 ]; } | { grep -v '\.go$' || [ $? = 1 ]; }
  } | sort -u > "$T/judged" || { say C36-clock-door ERROR "could not list the judged files"; return; }
  local want=() p
  if [ "${#CLOCK_PATHS[@]}" -gt 0 ]; then
    for p in "${CLOCK_PATHS[@]}"; do
      p=${p#./}; p=${p%/}; [ "$p" = pfm ] && p=.; p=${p#pfm/}
      [ "$p" = . ] || [ -z "$p" ] && { want=(); break; }  # the tree itself: the whole judged set
      want+=("$p")
    done
  fi
  if [ "${#want[@]}" -gt 0 ]; then
    awk 'NR == FNR {want[$0]; next} {for (p in want) if ($0 == p || index($0, p "/") == 1) {print; next}}' \
      <(printf '%s\n' "${want[@]}") "$T/judged" > "$T/named"
    [ -s "$T/named" ] || { say C36-clock-door ERROR "no judged file under: ${CLOCK_PATHS[*]}"; return; }
    mv "$T/named" "$T/judged"
  fi
  if ! go -C "$SCRIPTS/.." run ./scripts/testclock -root "$PFM" < "$T/judged" > "$T/c36" 2> "$T/c36.err"; then
    say C36-clock-door ERROR "testclock could not look: $(head -n 1 "$T/c36.err")"; return
  fi
  local files sites; files=$(wc -l < "$T/judged" | tr -d ' '); sites=$(wc -l < "$T/c36" | tr -d ' ')
  if [ "$sites" -gt 0 ]; then
    cat "$T/c36"
    say C36-clock-door FAIL "$sites real-clock sites in $(cut -d: -f1 "$T/c36" | sort -u | wc -l | tr -d ' ') of $files files"
    return
  fi
  say C36-clock-door PASS "$files files, 0 real-clock sites"
}
if [ "$MODE" = --clock ]; then
  T="$L/c36.d"; mkdir -p "$T" || { say C36-clock-door ERROR "cannot create $T"; exit 2; }
  chk_C36; exit $rc
fi

# C37 real-wait tripwire (timing-free-tests door 13): in the unit tier no production code waits on the
# real clock. It runs `go test -count=1` (untagged: the unit tier alone) over the named packages with
# PFM_TEST_REAL_WAIT naming a report directory; testjail.Run (internal/testjail/realwait.go) then fails
# a binary whose code slept, or made a timer or ticker, on clock.Real, and writes its rows and a closing
# `checked {package}` line there. A package variable copying clock.Real at start-up is out of the swap's
# reach, so each one in a named package is a row too, `{package} (init-copy) {site}`. Every row prints as `{package} {Test} {site}` above the CHECK line:
# FAIL on any row; ERROR when go cannot list the packages, or a package with tests left no `checked`
# line (it did not build, died, or its TestMain skipped testjail.Run), naming each, and each such package
# whose tests failed prints its first error line above it as `{package} {line}`; PASS otherwise. A
# test's other failures are not this check's verdict. No baseline, allowlist or exception. Not in the job
# list below: it runs through `arch-check.sh --real-wait [package...]`, packages as `go list` patterns
# relative to pfm/ (a pfm/ prefix is dropped; internal/chat, internal/..., `.` for every package).
chk_C37() {
  local pkgs=() p
  for p in "${CLOCK_PATHS[@]}"; do
    p=${p#./}; p=${p%/}; [ "$p" = pfm ] && p=.; p=${p#pfm/}
    if [ "$p" = . ] || [ -z "$p" ]; then pkgs+=(./...); else pkgs+=("./$p"); fi
  done
  [ "${#pkgs[@]}" -gt 0 ] || pkgs=(./...)
  if ! go -C "$PFM" list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.Dir}}{{end}}' "${pkgs[@]}" \
    > "$T/dirs" 2> "$T/list.err"; then
    say C37-real-wait ERROR "go list could not list ${pkgs[*]}: $(head -n 1 "$T/list.err")"; return
  fi
  local root; root=$(cd "$PFM" && pwd -P)
  { grep -v '^$' "$T/dirs" || [ $? = 1 ]; } | while read -r d; do
    d=$(cd "$d" && pwd -P); echo "${d#"$root"/}"
  done | sort -u > "$T/want"
  [ -s "$T/want" ] || { say C37-real-wait ERROR "no package with tests under: ${pkgs[*]}"; return; }
  mkdir -p "$T/report" || { say C37-real-wait ERROR "cannot create $T/report"; return; }
  PFM_TEST_REAL_WAIT="$T/report" go -C "$PFM" test -count=1 "${pkgs[@]}" > "$T/test.out" 2>&1
  local missing=() rows="$T/rows" pkg file; : > "$rows"
  while read -r pkg; do
    file="$T/report/${pkg//\//_}.txt"
    if grep -Fxq "checked $pkg" "$file" 2> /dev/null; then grep -v '^checked ' "$file" >> "$rows"
    else missing+=("$pkg"); fi
  done < "$T/want"
  # A package variable that copies clock.Real when the binary starts keeps the real clock past the swap
  # testjail.Run makes, so its waits never reach the tripwire: each such copy is a row of its own.
  while read -r pkg; do
    for file in "$PFM/$pkg"/*.go; do
      case "$file" in *_test.go|*"/*.go") continue ;; esac
      awk -v pkg="$pkg" -v rel="$pkg/${file##*/}" '
        /^var \(/ { block = 1; next }
        block && /^\)/ { block = 0; next }
        (block && /^\t[A-Za-z_][A-Za-z0-9_]*( [A-Za-z_.]+)? *= *clock\.Real *(\/\/.*)?$/) ||
          /^var [A-Za-z_][A-Za-z0-9_]*( [A-Za-z_.]+)? *= *clock\.Real *(\/\/.*)?$/ { print pkg " (init-copy) " rel ":" FNR }
      ' "$file" >> "$rows" || { say C37-real-wait ERROR "could not read $file"; return; }
    done
  done < "$T/want"
  sort -o "$rows" "$rows"
  cat "$rows"
  local n total waits; n=$(wc -l < "$rows" | tr -d ' '); total=$(wc -l < "$T/want" | tr -d ' ')
  waits=$(cut -d' ' -f1 "$rows" | sort -u | wc -l | tr -d ' ')
  if [ "${#missing[@]}" -gt 0 ]; then
    # Why a package left no report: the first error line of its block in the go test output.
    local module; module=$(go -C "$PFM" list -m 2> /dev/null)
    awk -F'\t' -v module="$module/" -v missing="${missing[*]}" '
      BEGIN { n = split(missing, names, " "); for (i = 1; i <= n; i++) want[module names[i]] = names[i] }
      /^(ok  |FAIL|\?   )\t/ { p = $2; sub(/ .*/, "", p); if ((p in want) && first != "") print want[p] " " first; first = ""; next }
      first == "" && (/^[[:space:]]*[^[:space:]]+\.go:[0-9]+:/ || /^panic: /) { first = $0; sub(/^[[:space:]]+/, "", first) }
    ' "$T/test.out"
    say C37-real-wait ERROR "${#missing[@]} of $total packages could not be looked at (no report): ${missing[*]}"
  elif [ "$n" -gt 0 ]; then
    say C37-real-wait FAIL "$n real waits in $waits of $total packages"
  else
    say C37-real-wait PASS "$total packages, 0 real waits"
  fi
}
if [ "$MODE" = --real-wait ]; then
  T="$L/c37.d"; mkdir -p "$T" || { say C37-real-wait ERROR "cannot create $T"; exit 2; }
  chk_C37; exit $rc
fi

# Start every check; $L/jobs/<id>.out is a job's stdout, and a job that is killed
# or fails before its CHECK line leaves none. Baselines are one file per check, so
# a --measure job writes only its own.
mkdir -p "$L/jobs" || { say setup ERROR "cannot create $L/jobs"; exit 2; }
IDS=(); PIDS=()
job() { # job <CHECK id>: run chk_<the id up to its first dash> in the background
  local id=$1
  ( T="$L/jobs/$id.d"; mkdir -p "$T" || exit 3; "chk_${id%%-*}"; exit 0 ) > "$L/jobs/$id.out" &
  IDS+=("$id"); PIDS+=("$!")
}
for id in C1-ceiling-src C2-ceiling-test C3-cmd-budget C4-cmd-primitives C5-tmux-runner \
  C6-atomic-write C7-sql-open C8-negation-dirs C10-mcp-argv C11-db-names \
  C12-claude-pointers C13-test-mirror C14-usage-parity C15-internal-usage \
  C16-env-outside-paths C17-dup-functions C18-engine-spellings C19-env-namespace \
  C20-codex-home C21-test-jail C22-host-doors C23-bare-log C25-testmain-jail C26-exec-write C27-identity-env \
  C28-signal-door C29-os-door C30-shell-platform C31-front-door C32-os-door-test C33-jail-tests C34-jail-tag C35-substring-tests C36-clock-door \
  C24-unwrapped-door; do
  job "$id"
done

# fix_for <CHECK id>: the way out of a FAIL, one `FIX` line under its CHECK line.
fix_for() {
  local fix
  case ${1%%-*} in
    C1) fix="split the file: $CEIL_SRC lines, a front door $CEIL_FRONT" ;;
    C2) fix="split the test file: $CEIL_TEST lines" ;;
    C3|C4) fix='move the logic out of cmd/pfm into its internal package' ;;
    C5) fix='call internal/tmux or internal/herdr' ;;
    C6) fix='write through internal/atomicfile' ;;
    C7) fix='open through internal/sqlitedb' ;;
    C8) fix='name the directory for what it holds' ;;
    C13) fix='add {file}_test.go beside the source' ;;
    C16) fix='read the variable in internal/paths' ;;
    C17) fix='call the function that exists, or name this one for what differs' ;;
    C21) fix='use testjail.ShortRoot' ;;
    C22) fix='go through internal/clock, deps, paths or tmux' ;;
    C23) fix='log through internal/obs' ;;
    C25) fix='TestMain: os.Exit(testjail.Run(m))' ;;
    C26) fix='write it with testjail.WriteExecutable' ;;
    C27) fix='read it through internal/resolve' ;;
    C28) fix="signal through internal/gather's door" ;;
    C29|C32) fix='move the OS difference into its door (internal/gather, deps, servicemanager, paths, atomicfile)' ;;
    C30) fix='go through scripts/platform.sh' ;;
    C31) fix="name each file in the package's front-door comment ({package}.go)" ;;
    C34) fix='open the file with //go:build jail' ;;
    C35) fix='assert the exact value, not a substring' ;;
    C36) fix='wait through internal/testwait, time on a clock.Fake' ;;
    *) return 0 ;;
  esac
  printf 'FIX %s\n' "$fix"
}

# Print in the order the jobs were started, folding rc from the printed lines
# (FAIL 1, ERROR 2, the maximum). A job whose output holds no CHECK line of its own
# id is an ERROR for that check, whatever else it printed.
for i in "${!IDS[@]}"; do
  id=${IDS[$i]}; out="$L/jobs/$id.out"
  wait "${PIDS[$i]}"; job_status=$?
  if awk -v id="$id" '$1 == "CHECK" && $2 == id && ($3 == "PASS" || $3 == "FAIL" || $3 == "ERROR" || $3 == "MEASURE") {found=1} END {exit !found}' "$out"; then
    cat "$out"
    awk '$1 == "CHECK" && $3 == "ERROR" {e=1} $1 == "CHECK" && $3 == "FAIL" {f=1} END {exit (e ? 2 : (f ? 1 : 0))}' "$out"; line_rc=$?
    [ "$line_rc" -ne 1 ] || fix_for "$id"
    [ "$line_rc" -gt "$rc" ] && rc=$line_rc
  else
    say "$id" ERROR "check job ended (status $job_status) without leaving its CHECK line"
  fi
done
[ -z "${CEIL_ROOM:-}" ] || room || { say setup ERROR "the room under the line ceilings could not be read"; rc=2; }
if [ -f "$L/jobs/C24.status" ]; then read -r c24 < "$L/jobs/C24.status"; [ "$c24" -gt "$rc" ] && rc=$c24; fi
exit $rc
