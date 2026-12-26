#!/usr/bin/env bash
# shellcheck disable=SC2030,SC2031,SC2046,SC2329 # each job has its own T; file lists split on purpose; checks run by name
# pfm architecture ratchet (`make arch`, the gate). What each check asserts: docs/dev/pfm-architecture.md § 6.
# One line per check, CHECK <id> PASS|FAIL|ERROR <detail>: FAIL is a violation or count above the baseline,
# ERROR an enumerator that could not look, never PASS. Exit 0 all PASS, 1 any FAIL, 2 any ERROR.
# Baselines (pfm/.arch/) only shrink: `--measure` keeps what still violates and lowers counts. With no
# baseline it writes today's tree: delete one to reseed it for a ruled change, recorded in .arch/exceptions.md.
# `--only C5,C23 [--measure]` runs those checks alone. Checks run concurrently and print in ALL's order.
set -uo pipefail
# The baselines are in byte order: sort, comm and grep must agree with them in any locale.
export LC_ALL=C
PFM="${PFM:-$(cd "$(dirname "$0")/.." && pwd)}"
SCRIPTS="$(cd "$(dirname "$0")" && pwd)"
BASE="$PFM/.arch"
# A front door (C31) may be longer than the other files of its package.
CEIL_SRC="${CEIL_SRC:-240}"; CEIL_FRONT="${CEIL_FRONT:-400}"; CEIL_TEST="${CEIL_TEST:-1000}"
# A baselined over-ceiling file may carry CEIL_SLACK lines of move churn (an
# import line gained when a symbol it calls moved packages); logic growth fails.
CEIL_SLACK="${CEIL_SLACK:-5}"
ALL="C1-ceiling-src C2-ceiling-test C3-cmd-budget C4-cmd-primitives C5-tmux-runner C6-atomic-write
C7-sql-open C8-negation-dirs C10-mcp-argv C11-db-names C12-claude-pointers C13-test-mirror C14-usage-parity
C15-internal-usage C16-env-outside-paths C17-dup-functions C18-engine-spellings C19-env-namespace C20-codex-home
C21-test-jail C22-host-doors C23-bare-log C25-testmain-jail C26-exec-write C27-identity-env C28-signal-door
C29-os-door C30-shell-platform C31-front-door C32-os-door-test C33-jail-tests C34-jail-tag C35-substring-tests
C36-clock-door C24-unwrapped-door"
usage() { echo "usage: arch-check.sh [[--only C1,C2...] [--measure] | --clock [path...] | --real-wait [package...]]" >&2; exit 2; }
ONLY=''
if [ "${1:-}" = --only ]; then
  ONLY=${2:-}; [ -n "${ONLY//[, ]/}" ] || usage; shift 2
  case "${1:-check}" in check|--measure) ;; *) usage ;; esac
fi
MODE="${1:-check}"
case "$MODE" in check|--measure|--clock|--real-wait) ;; *) usage ;; esac
# --clock runs C36 alone over the paths after it, --real-wait C37 over the packages (all when none).
CLOCK_PATHS=()
case "$MODE" in --clock|--real-wait) shift; CLOCK_PATHS=("$@") ;; esac
rc=0
# say prints one CHECK line; rc counts only in this shell, the jobs' lines are folded at the end.
say() { printf 'CHECK %-22s %-7s %s\n' "$1" "$2" "$3"; case $2 in FAIL) [ "$rc" -lt 1 ] && rc=1 ;; ERROR) rc=2 ;; esac; }

for o in ${ONLY//,/ }; do
  case " ${ALL//$'\n'/ } " in *" $o-"*) ;; *) say setup ERROR "--only names no check: $o"; exit 2 ;; esac
done
cd "$PFM" || { say setup ERROR "cannot cd $PFM"; exit 2; }
# $L holds the file lists every check reads, written before any starts; each job has its own $T under it.
L=$(mktemp -d) || { say setup ERROR "mktemp failed"; exit 2; }
trap 'rm -rf "$L"' EXIT
# shellcheck source=repo-git.sh
source "$SCRIPTS/repo-git.sh" || { say setup ERROR "cannot source $SCRIPTS/repo-git.sh"; exit 2; }
# Untracked files are listed and deleted ones are not: a wave is judged before its commit.
repo_git ls-files -co --exclude-standard '*.go' | while read -r f; do [ -f "$f" ] && echo "$f"; done | sort -u > "$L/all.list"
grep -v '_test\.go$' "$L/all.list" > "$L/src.list"
grep '_test\.go$' "$L/all.list" > "$L/test.list"
[ -s "$L/src.list" ] || { say setup ERROR "no Go sources listed under $PFM — the enumerator did not run"; exit 2; }
grep '^cmd/pfm/' "$L/src.list" > "$L/cmd.list"
# A package's front door is the file named for its package clause, {package}.go (main.go for package main):
# front.list holds "<dir> <front door>" per package, front.files the doors that exist (C1, C31).
awk '/^package / { d = FILENAME; f = $2 ".go"; if (sub(/\/[^\/]*$/, "", d)) f = d "/" f; else d = "."; print d " " f; nextfile }' \
  $(cat "$L/src.list") | sort -u -k1,1 > "$L/front.list" || { say setup ERROR "awk could not read the package clauses"; exit 2; }
[ -s "$L/front.list" ] || { say setup ERROR "no package clause parsed under $PFM — the enumerator did not run"; exit 2; }
awk '{print $2}' "$L/front.list" | sort -u | comm -12 - "$L/src.list" > "$L/front.files"

# g <out> <list> <grep args...>: 2 when grep could not read, or on an empty list (grep would read stdin):
# never clean. -H keeps the file name count_by_file keys on.
g() { local out=$1 list=$2; shift 2; [ -s "$list" ] || return 2; grep -H "$@" $(cat "$list") > "$out"; [ $? -le 1 ] || return 2; }

# stale_baseline <name> [root]: the baseline's Go-file keys (a `kind:` prefix cut) naming no file; with a
# root, every key is a file under it (C30's shell files).
stale_baseline() {
  if [ -n "${2:-}" ]; then
    awk '{print $1}' "$BASE/$1.txt" | while read -r f; do [ -e "$2/$f" ] || echo "$f"; done
    return
  fi
  awk '{k = $1; sub(/^[a-z0-9]+:/, "", k); if (k ~ /\.go$/) print k}' "$BASE/$1.txt" | while read -r f; do [ -e "$f" ] || echo "$f"; done
}

# measured <id> <name> <current> <shrink command...>: --measure writes the baseline, shrunk when one exists.
measured() {
  local id=$1 name=$2 cur=$3; shift 3
  if ! mkdir -p "$BASE"; then say "$id" ERROR "could not create .arch directory for $name"; return 1; fi
  if [ -f "$BASE/$name.txt" ]; then
    if ! "$@" > "$T/measured" || ! mv "$T/measured" "$BASE/$name.txt"; then
      say "$id" ERROR "could not update .arch/$name.txt"; return 1
    fi
  elif ! cp "$cur" "$BASE/$name.txt"; then
    say "$id" ERROR "could not write .arch/$name.txt"; return 1
  fi
}
# comparable <id> <name> [root]: false, its line said, when there is no baseline or one names a gone file.
comparable() {
  local id=$1 name=$2 stale
  [ -f "$BASE/$name.txt" ] || { say "$id" ERROR "baseline .arch/$name.txt missing — cannot tell new from old"; return 1; }
  stale=$(stale_baseline "$name" "${3:-}")
  [ -z "$stale" ] && return
  say "$id" FAIL "stale: $(echo "$stale" | tr '\n' ' ')— .arch/$name.txt names a file that no longer exists; run --measure"
  return 1
}
# ratchet <id> <name> <current>: set ratchet — FAIL on any line the baseline lacks.
ratchet() {
  local id=$1 name=$2 cur=$3
  sort -u "$cur" -o "$cur"
  if [ "$MODE" = --measure ]; then
    measured "$id" "$name" "$cur" comm -12 "$BASE/$name.txt" "$cur" || return
    say "$id" MEASURE "$(wc -l < "$BASE/$name.txt" | tr -d ' ') entries -> .arch/$name.txt"; return
  fi
  comparable "$id" "$name" || return
  local new gone
  new=$(comm -13 "$BASE/$name.txt" "$cur"); gone=$(comm -23 "$BASE/$name.txt" "$cur" | wc -l | tr -d ' ')
  if [ -n "$new" ]; then say "$id" FAIL "new: $(echo "$new" | tr '\n' ' ')"; return; fi
  local note=""; [ "$gone" -gt 0 ] && note="; $gone fixed — run --measure to lock the shrink"
  say "$id" PASS "$(wc -l < "$cur" | tr -d ' ') baselined, 0 new$note"
}

# ratchet_counts <id> <name> <current> [slack] [root]: "<key> <count>" lines — FAIL on a new key or a count
# above the baseline's (+ slack).
shrunk_counts() { # <baseline> <current>: today's keys the baseline has, each at the lower count
  awk 'FILENAME==ARGV[1] {base[$1]=$2; next} ($1 in base) {print $1" "($2<base[$1] ? $2 : base[$1])}' "$1" "$2" | sort -u
}
total() { awk '{s+=$2} END {print s+0}' "$1"; }
ratchet_counts() {
  local id=$1 name=$2 cur=$3 slack=${4:-0} root=${5:-}
  sort -u "$cur" -o "$cur"
  if [ "$MODE" = --measure ]; then
    measured "$id" "$name" "$cur" shrunk_counts "$BASE/$name.txt" "$cur" || return
    say "$id" MEASURE "$(total "$BASE/$name.txt") in $(wc -l < "$BASE/$name.txt" | tr -d ' ') keys -> .arch/$name.txt"; return
  fi
  comparable "$id" "$name" "$root" || return
  local over
  over=$(awk -v slack="$slack" 'FILENAME==ARGV[1] {base[$1]=$2; next} !($1 in base) {print $1" (new "$2")"; next} $2>base[$1]+slack {print $1" ("base[$1]"->"$2")"}' "$BASE/$name.txt" "$cur")
  if [ -n "$over" ]; then sites "$over"; say "$id" FAIL "$(echo "$over" | tr '\n' ' ')"; return; fi
  local now was; now=$(total "$cur"); was=$(total "$BASE/$name.txt")
  local note=""; [ "$now" -lt "$was" ] && note="; baseline $was — run --measure to lock the shrink"
  say "$id" PASS "$now in $(wc -l < "$cur" | tr -d ' ') keys, none above baseline$note"
}

# sites <over>: the matched lines of each file over its count ($T/raw), above the CHECK line.
sites() {
  [ -s "$T/raw" ] || return 0
  awk 'FILENAME == ARGV[1] { f = $1; sub(/^[a-z0-9]+:/, "", f); want[f]; next }
    match($0, /^[^:]+:[0-9]+:/) { f = $0; sub(/:.*/, "", f); if (f in want) { t = substr($0, RLENGTH + 1); sub(/^[ \t]+/, "", t); print substr($0, 1, RLENGTH) " " t } }' \
    <(printf '%s\n' "$1") "$T/raw"
}

# count_by_file <raw grep -n output> → "<file> <count>"
count_by_file() { cut -d: -f1 "$1" | sort | uniq -c | awk '{print $2" "$1}'; }

# C1/C2 size ceilings: an over-ceiling file may not appear, and a listed one may not grow.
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

# room: `ROOM <file> <lines left>` for each Go file within CEIL_ROOM lines of its ceiling, below 0 over it,
# a baselined file's count and slack its ceiling.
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

# C3: cmd/pfm is dispatch, its line total within .arch/cmd-budget.txt.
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

# The counted checks: matches of one pattern per file, the list's paths matching <skip> left out.
# counted <id> <baseline> <list> <skip|''> <what an unreadable grep names> <pattern>
counted() {
  local id=$1 name=$2 list=$3 skip=$4 what=$5 re=$6
  if [ -n "$skip" ]; then grep -vE "$skip" "$list" > "$T/judged.list"; list="$T/judged.list"; fi
  if g "$T/raw" "$list" -nE "$re"; then count_by_file "$T/raw" > "$T/counts"; ratchet_counts "$id" "$name" "$T/counts"
  else say "$id" ERROR "grep could not read $what"; fi
}
# C4: primitives in cmd/pfm (exec, SQL, raw fs writes) belong to packages.
chk_C4() {
  [ -s "$L/cmd.list" ] || { say C4-cmd-primitives ERROR "no cmd/pfms listed — the enumerator did not run"; return; }
  counted C4-cmd-primitives cmd-primitives "$L/cmd.list" '' 'cmd/pfm sources' 'exec\.Command|sql\.Open\(|os\.(WriteFile|Rename)\('
}
# C7 one SQLite opener. C11 one name per database file.
chk_C7() { counted C7-sql-open sql-openers "$L/src.list" '^internal/sqlitedb/' sources 'sql\.Open\('; }
chk_C11() { counted C11-db-names fleet-db-spellings "$L/src.list" '' sources '"fleet\.db"'; }
# C18 one spelling per engine: OpenCode, never Opencode or oc*; Codex, never GPT.
chk_C18() { counted C18-engine-spellings engine-spellings "$L/all.list" '' sources 'Opencode|\b[oO]c[A-Z][A-Za-z]+|GPT'; }
# C19 one environment namespace: a CHAT_* or CC_* read is pfm's own variable under a foreign prefix.
chk_C19() { counted C19-env-namespace env-namespace "$L/src.list" '' sources '(Getenv|LookupEnv)\("(CHAT|CC)_'; }
# C20 one name for ~/.codex: CodexHome.
chk_C20() { counted C20-codex-home codex-home "$L/src.list" '' sources '\b[cC]odexRoot\b|\bAccountHome\b'; }
# C21 one test jail: testjail.ShortRoot, never a hand-rolled /tmp scratch root.
chk_C21() { counted C21-test-jail test-jail-copies "$L/test.list" '^internal/testjail/' tests 'os\.MkdirTemp\("/tmp"'; }
# C22 host doors stay in their seam packages. mockengine and cmd/mock-engine ARE a host, so their doors are
# their purpose; testwait is the one place a test's wait reaches the real clock (C36).
chk_C22() {
  counted C22-host-doors host-doors "$L/src.list" '^(internal/(clock|deps|paths|tmux|mockengine|testwait)|cmd/mock-engine)/' sources \
    'os\.Getenv|LookupEnv|UserHomeDir|user\.Current|exec\.Command|exec\.CommandContext|exec\.LookPath|time\.Now|time\.Sleep|time\.After|time\.NewTimer|time\.NewTicker|time\.Tick|net\.Dial|net\.Listen'
}
# C23 one activity log: a bare log.Print*/Fatal* or fmt.Fprint*(os.Stderr is read back by nobody. internal/obs
# IS the destination and cmd/pfm's stderr IS a verb's output.
chk_C23() {
  counted C23-bare-log bare-log "$L/src.list" '^(internal/obs/|cmd/pfm/)' sources '\blog\.(Print|Fatal)|fmt\.Fprint[a-zA-Z]*\(os\.Stderr'
}
# C28 one signal door: a pid is signalled only through internal/gather, which re-reads its identity first.
# Counted: a kill primitive, an *os.Process signalled, obtained or held.
chk_C28() {
  local primitive='\b(syscall|unix)\.(Kill|Killpg|Tgkill|Tkill|PidfdSendSignal)\b'
  local process='\.Process\.(Signal|Kill)\(|\bos\.(FindProcess|StartProcess)\(|\*os\.Process\b|=[[:space:]]*[A-Za-z_][A-Za-z0-9_.]*\.Process[[:space:]]*$'
  counted C28-signal-door signal-door "$L/src.list" '^internal/gather/(signal|signal_linux|signal_darwin|pidalive)\.go$' sources "$primitive|$process"
}

# C5 one tmux and one herdr runner: a file outside internal/tmux and internal/herdr that resolves the binary,
# spells it as an argv head or beside a flag, or assembles the -S socket argv.
chk_C5() {
  grep -vE '^internal/(tmux|herdr)/' "$L/src.list" > "$T/notmux.list"
  local bin='"(tmux|herdr)"'
  if g "$T/raw" "$T/notmux.list" -lE "deps\.Executable\($bin\)|[lL]ookPath\(($bin|pfmtmux\.Binary)\)|\[\]string\{($bin|pfmtmux\.Binary)|^[[:space:]]*pfmtmux\.Binary,\$|$bin, \"-|\[\]string\{\"-S\", "; then
    cp "$T/raw" "$T/c5"; ratchet C5-tmux-runner tmux-runners "$T/c5"
  else say C5-tmux-runner ERROR "grep could not read sources"; fi
}

# C6 one atomic writer: an atomic-write helper or os.CreateTemp outside internal/atomicfile, rename or not.
chk_C6() {
  grep -v '^internal/atomicfile/' "$L/src.list" > "$T/noatomic.list"
  if g "$T/c6" "$T/noatomic.list" -lE '^func (writeAtomic|WriteAtomic|atomicWrite|AtomicWrite|writeFileAtomic|WriteFileAtomic)\(' &&
     g "$T/temps" "$T/noatomic.list" -l 'os\.CreateTemp('; then
    cat "$T/temps" >> "$T/c6"; ratchet C6-atomic-write atomic-writers "$T/c6"
  else say C6-atomic-write ERROR "grep could not read sources"; fi
}

# C8 negation-named directories.
chk_C8() {
  if find internal cmd -type d \( -iname '*util*' -o -name helpers -o -name common -o -name misc -o -name shared \) > "$T/c8"; then ratchet C8-negation-dirs negation-dirs "$T/c8"
  else say C8-negation-dirs ERROR "find failed under internal/ cmd/"; fi
}

# C10 MCP reaches chat verbs through internal/chat: an argv call into main counts under <file>, a pfmcall
# call under pfmcall:<file>.
chk_C10() {
  grep '^internal/mcpserv/' "$L/src.list" > "$T/mcp.list"
  if [ ! -s "$T/mcp.list" ]; then say C10-mcp-argv ERROR "no internal/mcpserv sources listed"
  elif g "$T/raw" "$T/mcp.list" -nE 'backend\.dispatch\(|cliAction\(' &&
       g "$T/call" "$T/mcp.list" -nE 'pfmcall\.[A-Z][A-Za-z0-9]*\('; then
    { count_by_file "$T/raw"; count_by_file "$T/call" | sed 's/^/pfmcall:/'; } > "$T/c10"; ratchet_counts C10-mcp-argv mcp-argv-calls "$T/c10"
  else say C10-mcp-argv ERROR "grep could not read internal/mcpserv"; fi
}

# C12 pfm/CLAUDE.md cites only what exists: packages, *.md docs, PFM_* variables production reads.
chk_C12() {
  if [ ! -f CLAUDE.md ]; then say C12-claude-pointers ERROR "pfm/CLAUDE.md missing"
  else
    : > "$T/c12"
    # shellcheck disable=SC2016 # literal backticks
    for p in $(grep -oE '^\| `[a-z/]+/`' CLAUDE.md | tr -d '|` '; grep -oE '`[a-z/]+/`' CLAUDE.md | grep -vE '^`(cmd|internal|testdata|e2e)' | tr -d '`'); do
      # A generated directory the repo root's .gitignore names (`/tmp/`) resolves before any build made it.
      [ -d "internal/$p" ] || [ -d "$p" ] || [ -d "../$p" ] \
        || grep -qxE "/?${p%/}/?" ../.gitignore 2>/dev/null || echo "$p" >> "$T/c12"
    done
    # shellcheck disable=SC2016 # literal backticks
    for f in $(grep -oE '`?[A-Z][A-Z_]+\.md`?' CLAUDE.md | tr -d '`' | sort -u); do [ -e "$f" ] || [ -e "../$f" ] || echo "$f" >> "$T/c12"; done
    # A PFM_* name counts as read only when production code uses it beyond
    # declaring it: the literal on a line that is not `name = "PFM_X"`, or the
    # declared constant's name on some other line. A constant only tests set is
    # a dead knob, not a read.
    grep -hE '"PFM_[A-Z_]+"' $(cat "$L/src.list") > "$T/uses-all" || true
    grep -oE '^[[:space:]]*(const[[:space:]]+)?[A-Za-z_][A-Za-z0-9_]*' "$T/uses-all" | awk '{print $NF}' | sort -u > "$T/use-names"
    : > "$T/name-uses"
    if [ -s "$T/use-names" ]; then
      grep -hwF -f "$T/use-names" $(cat "$L/src.list") > "$T/name-uses" || true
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
          names[v SUBSEP name]=name; owner[v SUBSEP name]=v
        }
        next
      }
      {
        for (key in names) {
          v=owner[key]; name=names[key]
          if (v in read || !index($0, name)) continue
          if (index($0, "\"" v "\"") == 0 && $0 ~ ("(^|[^[:alnum:]_])" name "([^[:alnum:]_]|$)")) read[v]=1
        }
      }
      END { for (i=1; i<=count; i++) { v=vars[i]; if (!read[v]) print v } }
    ' "$T/vars" "$T/uses-all" "$T/name-uses" >> "$T/c12"
    ratchet C12-claude-pointers claude-dangling "$T/c12"
  fi
}

# C13 tests mirror sources: x.go has x_test.go, or x_jail_test.go when every test of it is real.
chk_C13() {
  while read -r s; do [ -e "${s%.go}_test.go" ] || [ -e "${s%.go}_jail_test.go" ] || echo "$s"; done < "$L/src.list" > "$T/c13"
  ratchet C13-test-mirror untested-sources "$T/c13"
}

# C14 every dispatched top-level command appears in usage.
chk_C14() {
  cases=$(awk '/^func run\(/,/^}/' cmd/pfm/main.go | grep -oE 'case "[a-z-]+"' | grep -oE '"[a-z-]+"' | tr -d '"' | grep -vE '^(help|version|internal)$')
  if [ -z "$cases" ]; then say C14-usage-parity ERROR "no case labels parsed from cmd/pfm/main.go run()"
  else
    usage="$(awk '/^func printUsage/,/^}/' cmd/pfm/main.go)"
    : > "$T/c14"; for c in $cases; do grep -qE "\"  $c " <<<"$usage" || echo "$c" >> "$T/c14"; done
    ratchet C14-usage-parity usage-missing "$T/c14"
  fi
}

# C15 every `pfm internal` entry appears in its usage line.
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

# C16 PFM_* reads stay in internal/paths, spelled as a literal or through a constant holding the name.
chk_C16() {
  grep -v '^internal/paths/' "$L/src.list" > "$T/nopaths.list"
  if g "$T/decl" "$L/src.list" -ohE '\b[A-Za-z_][A-Za-z0-9_]*[[:space:]]*(string[[:space:]]*)?=[[:space:]]*"PFM_[A-Z0-9_]+"'; then
    names=$(grep -oE '^[A-Za-z_][A-Za-z0-9_]*' "$T/decl" | sort -u | paste -sd'|' -)
    envread='(Getenv|LookupEnv)\("PFM_'; [ -n "$names" ] && envread="$envread|(Getenv|LookupEnv)\\(([A-Za-z_]+\\.)?($names)\\)"
    if g "$T/raw" "$T/nopaths.list" -nE "$envread"; then count_by_file "$T/raw" > "$T/c16"; ratchet_counts C16-env-outside-paths env-outside-paths "$T/c16"
    else say C16-env-outside-paths ERROR "grep could not read sources"; fi
  else say C16-env-outside-paths ERROR "grep could not read the PFM_* name declarations"; fi
}

# C17 one free function per name, case-folded (methods and _linux/_darwin twins excluded): a twin in a
# second file diverges.
chk_C17() {
  grep -vE '_(linux|darwin)\.go$' "$L/src.list" > "$T/nokernel.list"
  if g "$T/raw" "$T/nokernel.list" -nE '^func [A-Za-z_][A-Za-z0-9_]*\('; then
    awk -F: '{ match($3, /^func [A-Za-z_][A-Za-z0-9_]*/); n=tolower(substr($3, 6, RLENGTH-5)); if (n!="main" && n!="init") print n" "$1 }' "$T/raw" \
      | sort -u | awk '{files[$1]=files[$1]" "$2; c[$1]++} END {for (n in c) if (c[n]>1) print n":"files[n]}' | sort > "$T/c17"
    ratchet C17-dup-functions dup-functions "$T/c17"
  else say C17-dup-functions ERROR "grep could not read function declarations"; fi
}

# C25 every package with tests has a TestMain reaching testjail.Run or RunInJail, else they run against the
# real HOME and fleet database. testdata trees are fixtures.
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

# C26 one executable writer in tests: a fork while such a file is open for writing fails its run with "text
# file busy", so it goes through testjail.WriteExecutable (holds syscall.ForkLock). Flagged, in _test.go and
# internal/testjail: an os.WriteFile whose mode is a literal with the owner-exec bit or no literal, outside a
# function taking ForkLock.RLock() (the helper and its twins in packages testjail imports).
chk_C26() {
  { cat "$L/test.list"; grep '^internal/testjail/' "$L/src.list"; } | sort -u > "$T/judged.list"
  [ -s "$T/judged.list" ] || { say C26-exec-write ERROR "no test files listed — the enumerator did not run"; return; }
  # A character scanner, not a line grep: it follows a call across lines and
  # skips parentheses and commas inside strings, runes and raw strings. Only a
  # file naming the call can report, so only those are scanned.
  local hit; hit=$(grep -lF 'os.WriteFile(' $(cat "$T/judged.list"))
  [ $? -le 1 ] || { say C26-exec-write ERROR "awk could not read the test files"; return; }
  : > "$T/c26"
  # shellcheck disable=SC2016,SC2086 # the awk program is single-quoted and $hit a file list, both on purpose
  if [ -n "$hit" ] && ! awk '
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
  ' $hit > "$T/c26"; then
    say C26-exec-write ERROR "awk could not read the test files"; return
  fi
  ratchet C26-exec-write exec-writes "$T/c26"
}

# C27 identity (TMUX, the pane, socket, session and sender names) is read only through internal/resolve: a
# getter handed the literal or a constant holding one. A write is no read.
chk_C27() {
  local names='TMUX|TMUX_PANE|HERDR_SOCKET_PATH|HERDR_PANE_ID|CLAUDE_CODE_SESSION_ID|CODEX_THREAD_ID|CHAT_SENDER_[A-Z0-9_]+'
  grep -vE '^internal/(resolve|paths)/' "$L/src.list" > "$T/noresolve.list"
  if g "$T/decl" "$L/src.list" -ohE "\b[A-Za-z_][A-Za-z0-9_]*[[:space:]]*(string[[:space:]]*)?=[[:space:]]*\"($names)\""; then
    local consts arg; consts=$(grep -oE '^[A-Za-z_][A-Za-z0-9_]*' "$T/decl" | sort -u | paste -sd'|' -)
    arg="\"($names)\""; [ -n "$consts" ] && arg="($arg|([A-Za-z_]+\.)?($consts))"
    if g "$T/raw" "$T/noresolve.list" -nE "([gG]et|[eE]nv|[eE]nviron|[eE]nvironment)[[:space:]]*[([][[:space:]]*${arg}[[:space:]]*[])]"; then
      count_by_file "$T/raw" > "$T/c27"; ratchet_counts C27-identity-env identity-env "$T/c27"
    else say C27-identity-env ERROR "grep could not read sources"; fi
  else say C27-identity-env ERROR "grep could not read the identity name declarations"; fi
}

# C29 and C32 share the OS door's parts: the doors, and the fake builders, are skipped. OS_NAME_READ reads or
# compares the OS name; OS_PROC_LIVE names the live /proc or cgroup tree.
OS_DOOR_EXEMPT='^internal/(deps|servicemanager|gather|paths|atomicfile|mockengine|hostfixture)/|^cmd/mock-engine/'
OS_NAME_READ='\bruntime\.GOOS\b|(==|!=)[[:space:]]*"(darwin|linux)"|"(darwin|linux)"[[:space:]]*(==|!=)|case[[:space:]]+"(darwin|linux)"'
OS_PROC_LIVE='"/proc\b|"/sys/fs/cgroup|\bpaths\.(SystemProcRoot|ProcRootOr)\b'

# os_door_names <id>: sets names to the one-OS commands of internal/deps/registry.go (one Platforms entry);
# its ERROR line, when it cannot, must reach the job's output, so never call it in $(…).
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

# os_door_split <id> <list> <what>: the files outside the doors, split into $T/tagged.list (an _{os} name or
# a //go:build naming an OS) and $T/untagged.list.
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

# C29 one door per OS operation: in an untagged production file a line reading the OS name, /proc, a cgroup
# or a one-OS command counts; an OS-selected file counts 1.
chk_C29() {
  local names; os_door_names C29-os-door || return
  os_door_split C29-os-door "$L/src.list" "production sources" || return
  local proc='Join\(.*,[[:space:]]*"(stat|statm|status|cmdline|environ|exe|fd|fdinfo|cgroup|meminfo|loadavg|uptime|mountinfo)"\)|"net",[[:space:]]*"unix"'
  if g "$T/raw" "$T/untagged.list" -nE "$OS_NAME_READ|$OS_PROC_LIVE|$proc|\"($names)\""; then
    { count_by_file "$T/raw"; awk '{print $1" 1"}' "$T/tagged.list"; } > "$T/c29"; ratchet_counts C29-os-door os-door "$T/c29"
  else say C29-os-door ERROR "grep could not read sources"; fi
}

# C32 C29's rule over test files. Fake proc trees built by component name and commands scripted into a fake
# runner count nowhere, nor does an OS-selected file.
chk_C32() {
  local names; os_door_names C32-os-door-test || return
  os_door_split C32-os-door-test "$L/test.list" "test files" || return
  local exec="exec\.Command(Context)?\(([A-Za-z_.]+,[[:space:]]*)?\"($names)\""
  if g "$T/raw" "$T/untagged.list" -nE "$OS_NAME_READ|$OS_PROC_LIVE|$exec"; then
    count_by_file "$T/raw" > "$T/c32"; ratchet_counts C32-os-door-test os-door-test "$T/c32"
  else say C32-os-door-test ERROR "grep could not read test files"; fi
}

# C33 a jail file's real-test count (scripts/test-kinds.sh) only falls from .arch/jail-tests.txt, and each
# has a `- C33` reason `{file}` ({count}) in .arch/exceptions.md at least as high as its row.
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

# C34 a jail file without a leading `jail` build term runs real-resource tests in the unit tier. No baseline.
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

# C30 one shell door per OS operation: outside scripts/platform.sh a non-comment line naming a platform probe
# or one-OS tool counts. Shell tests stub those tools and this script names them: neither is read.
chk_C30() {
  if ! (cd .. && shopt -s nullglob && for f in scripts/*.sh .claude/scripts/*.sh pfm/scripts/*.sh pfm/Makefile; do if [ -f "$f" ]; then echo "$f"; fi; done) > "$T/shell.raw"; then
    say C30-shell-platform ERROR "could not list the shell sources under $PFM/.."; return
  fi
  grep -vE '(^|/)[^/]*_test\.sh$|(^|/)test-[^/]*\.sh$|^scripts/platform\.sh$|^pfm/scripts/arch-check\.sh$' "$T/shell.raw" | sort -u > "$T/shell.list"
  # shellcheck disable=SC2016 # the pattern is literal
  local pattern='\buname\b|\$OSTYPE|\bDarwin\b|\bsha256sum\b|\bshasum\b|\bstat[[:space:]]+-[cf]\b|\bnproc\b|\bgetconf\b|\bsysctl\b|\blaunchctl\b|\bsystemctl\b|\bjournalctl\b|\bpgrep\b|\bpkill\b'
  if (cd .. && g "$T/raw" "$T/shell.list" -nE "$pattern"); then
    grep -vE '^[^:]+:[0-9]+:[[:space:]]*#' "$T/raw" > "$T/code"
    count_by_file "$T/code" > "$T/c30"; ratchet_counts C30-shell-platform shell-platform "$T/c30" 0 ..
  else say C30-shell-platform ERROR "no shell sources listed under $PFM/.., or grep could not read them"; fi
}

# C31 every package's front door opens with the `// Package` doc, its menu naming every other non-test file:
# 1 for a missing door or doc plus 1 per unnamed file.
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

# C35 exact assertions: a test whose every value check is a substring or regexp match (scripts/testassert)
# joins .arch/substring-tests.txt or FAILs.
chk_C35() {
  if ! { grep -v '\(^\|/\)testdata/' "$L/all.list" || [ $? = 1 ]; } |
    GOGC=off GOMEMLIMIT=2GiB go -C "$SCRIPTS/.." run ./scripts/testassert -root "$PFM" > "$T/c35" 2> "$T/c35.err"; then
    say C35-substring-tests ERROR "testassert could not look: $(head -n 1 "$T/c35.err")"; return
  fi
  ratchet C35-substring-tests substring-tests "$T/c35"
}

# C24 is its own script; the status file hands its exit status to the maximum below.
chk_C24() { bash "$PFM/scripts/arch-c24.sh" "$MODE"; echo $? > "$L/jobs/C24.status"; }

# C36 clock door: no test waits on or bounds by the real clock except through internal/testwait.
# scripts/testclock judges every _test.go, test-support package and testdata/ fixture script; no baseline or
# exception. `--clock [path...]` judges only the paths given, relative to pfm/.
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
  if ! GOGC=off GOMEMLIMIT=2GiB go -C "$SCRIPTS/.." run ./scripts/testclock -root "$PFM" < "$T/judged" > "$T/c36" 2> "$T/c36.err"; then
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

# C37 real-wait tripwire: `--real-wait [package...]` runs the unit tier with PFM_TEST_REAL_WAIT set;
# testjail.Run writes each real wait and a `checked {package}` line. A package variable copying clock.Real
# escapes the swap, so each is a row too. A tested package leaving no `checked` line is an ERROR. Not a job.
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

# A job killed before its CHECK line leaves no output. Baselines are one per check, so --measure jobs never collide.
mkdir -p "$L/jobs" || { say setup ERROR "cannot create $L/jobs"; exit 2; }
IDS=(); PIDS=()
job() { # job <CHECK id>: run chk_<the id up to its first dash> in the background
  local id=$1
  ( T="$L/jobs/$id.d"; mkdir -p "$T" || exit 3; "chk_${id%%-*}"; exit 0 ) > "$L/jobs/$id.out" &
  IDS+=("$id"); PIDS+=("$!")
}
for id in $ALL; do
  [ -n "$ONLY" ] && [[ ",$ONLY," != *",${id%%-*},"* ]] && continue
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

# Print in start order, folding rc from the printed lines; a job without a CHECK line of its own id is an
# ERROR, whatever else it printed.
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
exit "$rc"
