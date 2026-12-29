#!/usr/bin/env bash
set -uo pipefail

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
SHTEST_TAG=leak-check-test
source "$ROOT/scripts/shtest.sh"
mkdir -p "$T/bin" "$T/fault" "$T/repo/.githooks" "$T/repo/fixtures/ignore"

cat > "$T/terms" <<'EOF'
syntheticsecret
account-4
!ignore-path fixtures/ignore/*
!ignore-token syntheticsecret-public
!identity t@t
EOF
cat > "$T/bin/git" <<'EOF'
#!/usr/bin/env bash
if [[ "$*" == 'rev-parse --show-toplevel' ]]; then
  printf '%s\n' "$TEST_REPO"
elif [[ "${1:-}" == 'cat-file' ]]; then
  printf 'commit\n'
elif [[ "${1:-}" == 'rev-list' ]]; then
  if [[ "${GIT_ENUM_FAIL:-}" == 1 ]]; then echo 'synthetic enumeration failure' >&2; exit 3; fi
  printf 'fixture-commit\n'
elif [[ "${1:-}" == 'diff' || "${1:-}" == 'diff-tree' ]]; then
  cat "$GIT_DIFF_FILE"
elif [[ "${1:-}" == 'log' ]]; then
  printf 'author t <t@t>\nt@t\ncommitter t <t@t>\nt@t\nfixture message\n'
else
  exit 3
fi
EOF
# The grep and perl stubs sit apart: only a run that injects a fault or counts processes pays their extra shell.
cat > "$T/fault/grep" <<'EOF'
#!/usr/bin/env bash
[[ -z "${CALLS:-}" ]] || echo grep >> "$CALLS"
if [[ -n "${GREP_FAIL_STDIN:-}${GREP_MISS_STDIN:-}" && "$*" == *syntheticsecret* ]]; then
  input=$(cat)
  if [[ -n "$input" && -n "${GREP_FAIL_STDIN:-}" && " $* " == *" $GREP_FAIL_STDIN "* ]]; then exit 2; fi
  if [[ -n "$input" && -n "${GREP_MISS_STDIN:-}" && " $* " == *" $GREP_MISS_STDIN "* ]]; then exit 1; fi
  exec /usr/bin/grep "$@" <<<"$input"
fi
for arg in "$@"; do
  if [[ -n "${GREP_FAIL_FILE:-}" && "$arg" == "$GREP_FAIL_FILE" ]]; then
    exit 2
  fi
  if [[ -n "${GREP_FAIL_SUFFIX:-}" && "$arg" == *"$GREP_FAIL_SUFFIX" ]]; then
    exit 2
  fi
  if [[ -n "${GREP_MISS_SUFFIX:-}" && "$arg" == *"$GREP_MISS_SUFFIX" ]]; then
    exit 1
  fi
done
# GREP_NOFOLD_LOCALE names a caller locale whose -i misses a case pair, as GNU grep 3.11 does on a real host:
# GREP_NOFOLD_SCOPE=ascii stands for tr_TR.UTF-8 (I and i are no pair), nonascii for zh_CN.GB18030 (a two-byte
# letter reads as one character, but É and é are no pair). Under it -i is dropped from every grep whose
# arguments are all ASCII (ascii) or hold a non-ASCII byte (nonascii).
if [[ -n "${GREP_NOFOLD_LOCALE:-}" && "${LC_ALL:-}" == "$GREP_NOFOLD_LOCALE" ]]; then
  nonascii=0
  for arg in "$@"; do
    if printf '%s' "$arg" | LC_ALL=C /usr/bin/grep -q '[^ -~]'; then nonascii=1; fi
  done
  if [[ "$GREP_NOFOLD_SCOPE" == ascii && "$nonascii" == 0 || "$GREP_NOFOLD_SCOPE" == nonascii && "$nonascii" == 1 ]]; then
    args=()
    for arg in "$@"; do
      [[ "$arg" =~ ^-[A-Za-z]+$ ]] && arg="${arg//i/}"
      [[ "$arg" == - ]] || args+=("$arg")
    done
    set -- "${args[@]}"
  fi
fi
if [[ -n "${GREP_FORCE_C:-}" ]]; then
  LC_ALL=C exec /usr/bin/grep "$@"
fi
exec /usr/bin/grep "$@"
EOF
# The perl stub breaks the escape decoder alone (the one program that calls utf8::encode): PERL_FAIL_DECODER=1
# fails every run of it, PERL_FAIL_BATCH=1 only the --files pass over whole files, PERL_FAIL_STDIN=<text> only a
# run whose stdin holds that text.
cat > "$T/fault/perl" <<EOF
#!/usr/bin/env bash
real=$(printf '%q' "$(command -v perl)")
EOF
cat >> "$T/fault/perl" <<'EOF'
[[ -z "${CALLS:-}" ]] || echo perl >> "$CALLS"
if [[ "$*" == *utf8::encode* ]]; then
  [[ -z "${PERL_FAIL_DECODER:-}" ]] || exit 5
  [[ -z "${PERL_FAIL_BATCH:-}" || "$*" != *'$dir/$name'* ]] || exit 5
  if [[ -n "${PERL_FAIL_STDIN:-}" && "$*" != *'$dir/$name'* ]]; then
    input=$(cat)
    [[ "$input" != *"$PERL_FAIL_STDIN"* ]] || exit 5
    exec "$real" "$@" <<<"$input"
  fi
fi
exec "$real" "$@"
EOF
chmod +x "$T/bin/git" "$T/fault/grep" "$T/fault/perl"

# leak_run <leak-check args>: LC_ALL=C.UTF-8 is the fence image's own locale (LEAK_LC_ALL names another
# caller locale), and stdin is /dev/null so a grep that reads a file name as an option fails instead of hanging.
# TERMS names a second terms file; GREP_FAIL_FILE and GREP_FAIL_SUFFIX drive the grep stub (GREP_MISS_SUFFIX and
# GREP_MISS_STDIN make it answer "no match" where GREP_FAIL_SUFFIX and GREP_FAIL_STDIN fail it), and GREP_FORCE_C
# makes the stub run every grep under LC_ALL=C (no UTF-8 locale reaches it); GREP_NOFOLD_LOCALE and
# GREP_NOFOLD_SCOPE make it drop -i under one caller locale.
leak_run() {
  local terms="${TERMS:-$T/terms}" path="$T/bin:$PATH"
  [[ -z "${CALLS:-}${GREP_FAIL_FILE:-}${GREP_FAIL_SUFFIX:-}${GREP_FAIL_STDIN:-}${GREP_MISS_SUFFIX:-}${GREP_MISS_STDIN:-}${GREP_FORCE_C:-}${GREP_NOFOLD_LOCALE:-}${PERL_FAIL_DECODER:-}${PERL_FAIL_BATCH:-}${PERL_FAIL_STDIN:-}" ]] || path="$T/fault:$path"
  env -u PFM_DEV_REPO_GIT_DIR -u PFM_DEV_REPO_WORK_TREE \
    TEST_REPO="$T/repo" GREP_FAIL_FILE="${GREP_FAIL_FILE:-}" GREP_FAIL_SUFFIX="${GREP_FAIL_SUFFIX:-}" \
    GREP_FAIL_STDIN="${GREP_FAIL_STDIN:-}" GREP_MISS_SUFFIX="${GREP_MISS_SUFFIX:-}" GREP_MISS_STDIN="${GREP_MISS_STDIN:-}" GREP_FORCE_C="${GREP_FORCE_C:-}" GREP_NOFOLD_LOCALE="${GREP_NOFOLD_LOCALE:-}" GREP_NOFOLD_SCOPE="${GREP_NOFOLD_SCOPE:-}" \
    GIT_ENUM_FAIL="${GIT_ENUM_FAIL:-}" GIT_DIFF_FILE="$T/diff" LEAK_TERMS="$terms" LC_ALL="${LEAK_LC_ALL:-C.UTF-8}" \
    PATH="$path" \
    bash "$ROOT/scripts/leak-check.sh" "$@" > "$T/out" 2> "$T/err" < /dev/null
  rc=$?
  out="$(cat "$T/out")"
  err="$(cat "$T/err")"
}
run_check() { leak_run --files "$@"; }
run_range() { leak_run --range A B; }

printf 'ordinary fixture 1\n' > "$T/repo/clean-1.txt"

printf 'syntheticsecret\n' > "$T/repo/hit.txt"
printf 'syntheticsecret again\n' > "$T/repo/hit-two.txt"
run_check hit-two.txt hit.txt
if [[ "$rc" -eq 1 && "$out" == $'LEAK hit-two.txt: syntheticsecret again\nLEAK hit.txt: syntheticsecret' && "$err" == *'leak-check: FAILED — 2 leak line(s)'* ]]; then
  ok 'hits preserve input order, exact lines, and failure count'
else
  bad 'hits preserve input order, exact lines, and failure count' "rc=$rc; out=$out; err=$err"
fi

printf '/%s/test\n' home > "$T/repo/benign.txt"
run_check benign.txt
if [[ "$rc" -eq 0 && "$out" == 'leak-check: clean' && "$err" == *'1 benign-token line(s) suppressed'* ]]; then
  ok 'benign token is suppressed and counted'
else
  bad 'benign token is suppressed and counted' "rc=$rc; out=$out; err=$err"
fi

printf 'syntheticsecret-public\nsyntheticsecret-public syntheticsecret\n' > "$T/repo/ignored.txt"
run_check ignored.txt
if [[ "$rc" -eq 1 && "$out" == 'LEAK ignored.txt: syntheticsecret-public syntheticsecret' && "$err" == *'1 benign-token line(s) suppressed'* ]]; then
  ok 'ignore token suppresses its own substring but keeps a separate hit'
else
  bad 'ignore token suppresses its own substring but keeps a separate hit' "rc=$rc; out=$out; err=$err"
fi

mkdir -p "$T/repo/.opencode"
printf 'syntheticsecret\n' > "$T/repo/LICENSE"
printf 'syntheticsecret\n' > "$T/repo/.opencode/LICENSE"
printf 'syntheticsecret\n' > "$T/repo/.githooks/guard"
printf 'syntheticsecret\n' > "$T/repo/fixtures/ignore/skip.txt"
run_check LICENSE .opencode/LICENSE .githooks/guard fixtures/ignore/skip.txt clean-1.txt
if [[ "$rc" -eq 1 && "$out" == 'LEAK .githooks/guard: syntheticsecret' && "$err" == *'scanned 2 file(s) (3 excluded by design, 0 not a regular file)'* ]]; then
  ok 'F14: required public licenses stay excluded while hooks are scanned in files mode'
else
  bad 'F14: required public licenses stay excluded while hooks are scanned in files mode' "rc=$rc; out=$out; err=$err"
fi

mkdir -p "$T/repo/docs/img"
printf 'syntheticsecret\n' > "$T/repo/docs/img/card.webp"
printf 'syntheticsecret\n' > "$T/repo/docs/img/shot.PNG"
run_check docs/img/card.webp docs/img/shot.PNG clean-1.txt
if [[ "$rc" -eq 0 && "$out" == 'leak-check: clean' && "$err" == *'scanned 1 file(s) (2 excluded by design, 0 not a regular file)'* ]]; then
  ok 'raster images are excluded by design in files mode, any extension case'
else
  bad 'raster images are excluded by design in files mode, any extension case' "rc=$rc; out=$out; err=$err"
fi

# An image's extension matches in any case, under any name, trailing newlines aside; the configured path
# ignore stays case-sensitive, and an extension inside a name excludes nothing.
mkdir -p "$T/repo/Fixtures/Ignore"
spaced=$'docs/img/a b \303\251\nc.JpEg'
trailing=$'docs/img/t.AVIF\n\n'
printf 'syntheticsecret\n' > "$T/repo/$spaced"
printf 'syntheticsecret\n' > "$T/repo/$trailing"
printf 'syntheticsecret\n' > "$T/repo/docs/img/png.txt"
printf 'syntheticsecret\n' > "$T/repo/Fixtures/Ignore/kept.txt"
run_check "$spaced" "$trailing" docs/img/png.txt Fixtures/Ignore/kept.txt
if [[ "$rc" -eq 1 && "$out" == $'LEAK docs/img/png.txt: syntheticsecret\nLEAK Fixtures/Ignore/kept.txt: syntheticsecret' && "$err" == *'scanned 2 file(s) (2 excluded by design, 0 not a regular file)'* ]]; then
  ok 'exclusion by extension ignores case and trailing newlines, a path ignore does not ignore case'
else
  bad 'exclusion by extension ignores case and trailing newlines, a path ignore does not ignore case' "rc=$rc; out=$out; err=$err"
fi

# ---- one --files run starts a fixed number of processes -----------------------
mkdir -p "$T/count"
for tool in tr sed; do
  # shellcheck disable=SC2016 # the stub's own variables
  printf '#!/usr/bin/env bash\n[[ -z "${CALLS:-}" ]] || echo %s >> "$CALLS"\nexec %q "$@"\n' "$tool" "$(command -v "$tool")" > "$T/count/$tool"
  chmod +x "$T/count/$tool"
done
# counted_run <copies>: each copy adds a plain hit, an escaped hit, a NUL hit, a benign line with an escape
# and an image; prints how many tr, sed, grep and perl processes the scan started.
counted_run() {
  local i names=()
  for (( i = 0; i < $1; i++ )); do
    printf 'syntheticsecret\n' > "$T/repo/n-$i.txt"
    printf '\\u0073yntheticsecret\n/%s/test \\x41\n' home > "$T/repo/n-$i.esc"
    printf 'a\0syntheticsecret\n' > "$T/repo/n-$i.nul"
    names+=("n-$i.txt" "n-$i.esc" "n-$i.nul" "n-$i.png")
  done
  : > "$T/calls"
  CALLS="$T/calls" PATH="$T/count:$PATH" run_check "${names[@]}"
  wc -l < "$T/calls" | tr -d ' '
}
one="$(counted_run 1)"
many="$(counted_run 9)"
counted_run 9 > /dev/null
if [[ "$one" -gt 0 && "$one" == "$many" && "$(grep -c '^LEAK ' "$T/out")" == 27 && "$(cat "$T/err")" == *'9 benign-token line(s) suppressed'* ]]; then
  ok 'the process count of a --files scan does not grow with its files or hits'
else
  bad 'the process count of a --files scan does not grow with its files or hits' "1 copy: $one; 9 copies: $many; out=$(cat "$T/out"); err=$(cat "$T/err")"
fi

run_check missing.txt hit.txt
if [[ "$rc" -eq 1 && "$out" == 'LEAK hit.txt: syntheticsecret' && "$err" == *'NOT-SCANNED missing.txt: not a regular file (deleted or misnamed) — examined by nothing, counted as clean by nothing'* ]]; then
  ok 'missing path is named while a regular file is scanned'
else
  bad 'missing path is named while a regular file is scanned' "rc=$rc; out=$out; err=$err"
fi

run_check missing.txt
if [[ "$rc" -eq 1 && "$out" == 'SCAN-ERROR: --files named 1 path(s), 0 excluded by design, and every one of the remaining 1 was NOT a regular file — nothing was examined, refusing to report clean' ]]; then
  ok 'an all-missing input refuses a clean verdict'
else
  bad 'an all-missing input refuses a clean verdict' "rc=$rc; out=$out; err=$err"
fi

printf 'ordinary fixture\n' > "$T/repo/bad.txt"
GREP_FAIL_FILE=bad.txt run_check hit.txt bad.txt
if [[ "$rc" -eq 1 && "$out" == $'LEAK hit.txt: syntheticsecret\nSCAN-ERROR bad.txt: leak-check could NOT read this file (grep rc=2) — treated as FAILURE, never as clean' ]]; then
  ok 'unreadable file is named once and other hits survive'
else
  bad 'unreadable file is named once and other hits survive' "rc=$rc; out=$out; err=$err"
fi

run_check clean-1.txt
if [[ "$rc" -eq 0 && "$out" == 'leak-check: clean' && "$err" == *'scanned 1 file(s) (0 excluded by design, 0 not a regular file)'* ]]; then
  ok 'clean input preserves the verdict and count'
else
  bad 'clean input preserves the verdict and count' "rc=$rc; out=$out; err=$err"
fi

printf 'syntheticsecret: detail\n' > "$T/repo/odd:name.txt"
run_check odd:name.txt
if [[ "$rc" -eq 1 && "$out" == 'LEAK odd:name.txt: syntheticsecret: detail' ]]; then
  ok 'a colon in the file name survives the hit parser'
else
  bad 'a colon in the file name survives the hit parser' "rc=$rc; out=$out; err=$err"
fi

# ---- binary and undecodable files are scanned as text -------------------------
# The suite is itself leak-scanned, so the address and the home path are assembled here.
printf 'caf\351 syntheticsecret\n' > "$T/repo/latin1.txt"
run_check latin1.txt
if [[ "$rc" -eq 1 && "$out" == "LEAK latin1.txt: caf"$'\xe9'" syntheticsecret" ]]; then
  ok 'an undecodable file is scanned and its hit keeps the raw byte'
else
  bad 'an undecodable file is scanned and its hit keeps the raw byte' "rc=$rc; out=$out; err=$err"
fi

printf 'head\0syntheticsecret\n' > "$T/repo/nul.bin"
run_check nul.bin hit.txt
first="${out%%$'\n'*}"
second="${out#*$'\n'}"
if [[ "$rc" -eq 1 && "$first" == $'LEAK nul.bin: head\357\277\275syntheticsecret' && "$second" == 'LEAK hit.txt: syntheticsecret' ]]; then
  ok 'a binary file beside a text hit keeps both hit lines paired with their files'
else
  bad 'a binary file beside a text hit keeps both hit lines paired with their files' "rc=$rc; out=$out; err=$err"
fi

# A NUL-bearing file whose hit line holds an undecodable byte before the term: macOS's BSD grep finds it in
# the file (NUL input reads as bytes) and missed it in the NUL-free judged line, a hit counted as suppressed.
printf 'head\0\nx\227 syntheticsecret\n' > "$T/repo/nul-undecodable.bin"
run_check nul-undecodable.bin
if [[ "$rc" -eq 1 && "$out" == "LEAK nul-undecodable.bin: x"$'\x97'" syntheticsecret" && "$err" == *'; 0 benign-token line(s) suppressed'* ]]; then
  ok 'a hit after an undecodable byte in a NUL-bearing file is reported, never suppressed'
else
  bad 'a hit after an undecodable byte in a NUL-bearing file is reported, never suppressed' "rc=$rc; out=$out; err=$err"
fi

gm_addr="$(printf 'someone@%s.com' gmail)"
printf '%s\n' "$gm_addr" > "$T/repo/gm.txt"
run_check gm.txt
if [[ "$rc" -eq 1 && "$out" == "LEAK gm.txt: $gm_addr" && "$err" == *'+ 4 structural pattern(s)'* ]]; then
  ok 'a personal mailbox is a structural hit'
else
  bad 'a personal mailbox is a structural hit' "rc=$rc; out=$out; err=$err"
fi

# ---- a terms file the gate cannot compile is refused in both modes ------------
printf 'diff --git a/r.txt b/r.txt\n--- a/r.txt\n+++ b/r.txt\n@@ -0,0 +1 @@\n+syntheticsecret\n' > "$T/diff"
printf 'syntheticsecret\n!ignore-token bad#token\n' > "$T/terms-token"
for mode in files range; do
  case "$mode" in
    files) TERMS="$T/terms-token" run_check hit.txt ;;
    range) TERMS="$T/terms-token" run_range ;;
  esac
  if [[ "$rc" -eq 1 && -z "$out" && "$err" == *"$T/terms-token"* && "$err" == *'bad#token'* ]]; then
    ok "an unusable ignore token refuses a --$mode scan"
  else
    bad "an unusable ignore token refuses a --$mode scan" "rc=$rc; out=$out; err=$err"
  fi
done

printf 'syntheticsecret\n!ignore-token bad#token\n!ignore-path fixtures/ignore/*\n' > "$T/terms-order"
TERMS="$T/terms-order" run_check hit.txt
if [[ "$rc" -eq 1 && "$err" == *'1 configured path ignore(s)'* && "$err" == *"$T/terms-order"* ]]; then
  ok 'the configured path ignore notice prints beside a refusal'
else
  bad 'the configured path ignore notice prints beside a refusal' "rc=$rc; out=$out; err=$err"
fi

printf 'syntheticsecret\nbad(\n' > "$T/terms-bad"
for mode in files range; do
  case "$mode" in
    files) TERMS="$T/terms-bad" run_check hit.txt ;;
    range) TERMS="$T/terms-bad" run_range ;;
  esac
  if [[ "$rc" -eq 1 && -z "$out" && "$err" == *"$T/terms-bad"* ]]; then
    ok "an uncompilable term refuses a --$mode scan"
  else
    bad "an uncompilable term refuses a --$mode scan" "rc=$rc; out=$out; err=$err"
  fi
done

# ---- every judging failure names its source file ------------------------------
printf 'syntheticsecret one\nsyntheticsecret two\n' > "$T/repo/multi.txt"
GREP_FAIL_SUFFIX=.normalized run_check hit.txt multi.txt
if [[ "$rc" -eq 1 && "$(wc -l <<<"$out")" -eq 2 && "$out" != *"$T"* ]] &&
  grep -q '^SCAN-ERROR hit\.txt:' <<<"$out" && grep -q '^SCAN-ERROR multi\.txt:' <<<"$out"; then
  ok 'a judging failure names each source file once, never a temp path'
else
  bad 'a judging failure names each source file once, never a temp path' "rc=$rc; out=$out; err=$err"
fi

# A judge that loses a match although nothing was removed from the line never judged it: SCAN-ERROR, not a suppression.
printf 'diff --git a/r.txt b/r.txt\n--- a/r.txt\n+++ b/r.txt\n@@ -0,0 +1 @@\n+syntheticsecret\n' > "$T/diff"
for mode in files range; do
  case "$mode" in
    files) GREP_MISS_SUFFIX=.normalized run_check hit.txt
      expected='SCAN-ERROR hit.txt: matched line lost its match with nothing removed from it (the matcher disagrees with itself) — refusing clean' ;;
    range) GREP_MISS_STDIN=-qiE run_range
      expected='SCAN-ERROR r.txt: matched line could not be judged (rc=2) — refusing clean' ;;
  esac
  # --files names its suppression count on every run, --range only when it is not zero.
  if [[ "$rc" -eq 1 && "$out" == "$expected" && "$err" != *' 1 benign'* ]]; then
    ok "$mode: a judge that loses a match with nothing removed refuses clean"
  else
    bad "$mode: a judge that loses a match with nothing removed refuses clean" "rc=$rc; out=$out; err=$err"
  fi
done

# A term anchored at the line's end still hits once the judge strips the benign tokens.
printf 'syntheticsecret$\n!identity t@t\n' > "$T/terms-anchor"
printf 'x syntheticsecret\n' > "$T/repo/anchored.txt"
printf 'diff --git a/r.txt b/r.txt\n--- a/r.txt\n+++ b/r.txt\n@@ -0,0 +1 @@\n+x syntheticsecret\n' > "$T/diff"
for mode in files range; do
  case "$mode" in
    files) TERMS="$T/terms-anchor" run_check anchored.txt; expected='LEAK anchored.txt: x syntheticsecret' ;;
    range) TERMS="$T/terms-anchor" run_range; expected='LEAK r.txt: x syntheticsecret' ;;
  esac
  if [[ "$rc" -eq 1 && "$out" == "$expected" && "$err" != *' 1 benign'* ]]; then
    ok "$mode: a term anchored at the line end hits"
  else
    bad "$mode: a term anchored at the line end hits" "rc=$rc; out=$out; err=$err"
  fi
done

printf 'syntheticsecret\n' > "$T/repo/-i"
GREP_FAIL_FILE=bad.txt run_check bad.txt -i
if [[ "$rc" -eq 1 ]] && grep -q '^SCAN-ERROR bad\.txt:' <<<"$out" && grep -Fxq 'LEAK -i: syntheticsecret' <<<"$out"; then
  ok 'an option-shaped file name is read as a file by the per-file fallback'
else
  bad 'an option-shaped file name is read as a file by the per-file fallback' "rc=$rc; out=$out; err=$err"
fi

# ---- a term matches multibyte letters under a UTF-8 locale ---------------------
# Every fixture is written as octal escapes so this suite stays ASCII: \303\251 is the lowercase
# e-acute, \303\211 its capital, \303\266 the lowercase o-umlaut, \303\226 the capital one.
printf 'syntheticsecret\njos\303\251\n\303\251t\303\251\n!identity t@t\n' > "$T/terms-utf8"

printf 'JOS\303\211 here\n' > "$T/repo/upper.txt"
printf 'head\0\nJOS\303\211 here\n' > "$T/repo/upper-nul.bin"
upper_text="$(printf 'JOS\303\211 here')"
printf '\303\211T\303\251\n' > "$T/repo/mixed.txt"
mixed_text="$(printf '\303\211T\303\251')"
printf 'diff --git a/r.txt b/r.txt\n--- a/r.txt\n+++ b/r.txt\n@@ -0,0 +1 @@\n+JOS\303\211 here\n' > "$T/diff"
for form in upper-files upper-nul-files mixed-files upper-range; do
  case "$form" in
    upper-files) TERMS="$T/terms-utf8" run_check upper.txt; expected="LEAK upper.txt: $upper_text" ;;
    upper-nul-files) TERMS="$T/terms-utf8" run_check upper-nul.bin; expected="LEAK upper-nul.bin: $upper_text" ;;
    mixed-files) TERMS="$T/terms-utf8" run_check mixed.txt; expected="LEAK mixed.txt: $mixed_text" ;;
    upper-range) TERMS="$T/terms-utf8" run_range; expected="LEAK r.txt: $upper_text" ;;
  esac
  if [[ "$rc" -eq 1 && "$out" == "$expected" ]]; then
    ok "$form: a non-ASCII case form hits once"
  else
    bad "$form: a non-ASCII case form hits once" "rc=$rc; out=$out; err=$err"
  fi
done

printf 'syntheticsecret\nkn.del\n' > "$T/terms-dot"
printf 'syntheticsecret\nkn[\303\266o]del\n!identity t@t\n' > "$T/terms-bracket"
printf 'Kn\303\226del here\n' > "$T/repo/kn.txt"
kn_text="$(printf 'Kn\303\226del here')"

printf 'diff --git a/r.txt b/r.txt\n--- a/r.txt\n+++ b/r.txt\n@@ -0,0 +1 @@\n+Kn\303\226del here\n' > "$T/diff"
for pattern_mode in dot-files bracket-files bracket-range; do
  case "$pattern_mode" in
    dot-files) TERMS="$T/terms-dot" run_check kn.txt; expected="LEAK kn.txt: $kn_text" ;;
    bracket-files) TERMS="$T/terms-bracket" run_check kn.txt; expected="LEAK kn.txt: $kn_text" ;;
    bracket-range) TERMS="$T/terms-bracket" run_range; expected="LEAK r.txt: $kn_text" ;;
  esac
  if [[ "$rc" -eq 1 && "$out" == "$expected" ]]; then
    ok "$pattern_mode: a pattern matches a multibyte letter"
  else
    bad "$pattern_mode: a pattern matches a multibyte letter" "rc=$rc; out=$out; err=$err"
  fi
done

LEAK_LC_ALL=C TERMS="$T/terms-dot" run_check kn.txt
if [[ "$rc" -eq 1 && "$out" == "LEAK kn.txt: $kn_text" ]]; then
  ok 'a caller under the C locale still matches multibyte letters'
else
  bad 'a caller under the C locale still matches multibyte letters' "rc=$rc; out=$out; err=$err"
fi

GREP_FORCE_C=1 run_check hit.txt
if [[ "$rc" -eq 1 && -z "$out" && "$err" == *'no UTF-8 locale'* ]]; then
  ok 'no UTF-8 locale for grep refuses the scan'
else
  bad 'no UTF-8 locale for grep refuses the scan' "rc=$rc; out=$out; err=$err"
fi

# A caller's UTF-8-reading locale whose -i misses a case pair is passed over for C.UTF-8 (the stub's C.utf8
# stands for it): tr_TR.UTF-8 folds no ASCII I/i, zh_CN.GB18030 reads a two-byte letter as one character
# but folds no É/é.
printf 'SYNTHETICSECRET here\n' > "$T/repo/upper-ascii.txt"
for scope in ascii nonascii; do
  case "$scope" in
    ascii) file=upper-ascii.txt; terms_file="$T/terms"; expected='LEAK upper-ascii.txt: SYNTHETICSECRET here' ;;
    nonascii) file=upper.txt; terms_file="$T/terms-utf8"; expected="LEAK upper.txt: $upper_text" ;;
  esac
  GREP_NOFOLD_LOCALE=C.utf8 GREP_NOFOLD_SCOPE="$scope" LEAK_LC_ALL=C.utf8 TERMS="$terms_file" run_check "$file"
  if [[ "$rc" -eq 1 && "$out" == "$expected" ]]; then
    ok "$scope: a caller locale that folds no case pair is passed over and the term hits once"
  else
    bad "$scope: a caller locale that folds no case pair is passed over and the term hits once" "rc=$rc; out=$out; err=$err"
  fi
done

printf 'diff --git a/r.txt b/r.txt\n--- a/r.txt\n+++ b/r.txt\n@@ -0,0 +1 @@\n+caf\351 syntheticsecret\n' > "$T/diff"
run_range
if [[ "$rc" -eq 1 && "$out" == "LEAK r.txt: caf"$'\xe9'" syntheticsecret" ]]; then
  ok 'an undecodable line in a --range diff is scanned and its hit reported'
else
  bad 'an undecodable line in a --range diff is scanned and its hit reported' "rc=$rc; out=$out; err=$err"
fi

# ---- a pushed binary file is scanned as text ----------------------------------
# A real repository, as the pre-push hook sees it: git diffs a NUL-byte file as
# "Binary files … differ" unless told to treat it as text, and that line holds no hit.
pushed="$T/pushed"
shtest_isolate_host
pgit() { git -C "$pushed" -c user.name=t -c user.email=t@t -c commit.gpgsign=false -c core.hooksPath=/dev/null "$@"; }
git init -q "$pushed" && printf 'ordinary\n' > "$pushed/base.txt" && pgit add base.txt && pgit commit -q -m base
printf 'head\0syntheticsecret\n' > "$pushed/blob.bin"
pgit add blob.bin && pgit commit -q -m blob
# pushed_range: leak-check --range over the pushed repository's last commit, as the pre-push hook runs it.
pushed_range() {
  out="$(PFM_DEV_REPO_GIT_DIR="$pushed/.git" PFM_DEV_REPO_WORK_TREE="$pushed" LEAK_TERMS="$T/terms" LC_ALL=C.UTF-8 \
    bash "$ROOT/scripts/leak-check.sh" --range HEAD~1 HEAD 2> "$T/err" < /dev/null)"
  rc=$?
  err="$(cat "$T/err")"
}
pushed_range
if [[ "$rc" -eq 1 && "$out" == 'LEAK blob.bin: '*syntheticsecret* && "$out" != *$'\n'* ]]; then
  ok 'a NUL-byte file in a pushed range is scanned and its hit reported'
else
  bad 'a NUL-byte file in a pushed range is scanned and its hit reported' "rc=$rc; out=$out; err=$err"
fi

# An added line that starts with "++" reaches the -U0 diff as "+++ …", the shape of a file header. Inside a
# hunk it is content: it is judged, and the lines after it stay credited to their own file.
printf '++ syntheticsecret\nordinary\n' > "$pushed/plus.txt"
pgit add plus.txt && pgit commit -q -m plus
pushed_range
if [[ "$rc" -eq 1 && "$out" == 'LEAK plus.txt: ++ syntheticsecret' ]]; then
  ok 'an added line starting with "++" in a pushed range is judged as content, never read as a file header'
else
  bad 'an added line starting with "++" in a pushed range is judged as content, never read as a file header' "rc=$rc; out=$out; err=$err"
fi

# Runtime matcher/judge failures are distinct from no match or suppression.
printf 'diff --git a/r.txt b/r.txt\n--- a/r.txt\n+++ b/r.txt\n@@ -0,0 +1 @@\n+syntheticsecret\n' > "$T/diff"
for mode in staged range; do
  for stage in -niE -qiE; do
    if [[ "$mode" == staged ]]; then GREP_FAIL_STDIN="$stage" leak_run
    else GREP_FAIL_STDIN="$stage" run_range; fi
    if [[ "$rc" -ne 0 && "$out$err" == *'SCAN-ERROR r.txt:'* && "$out" != *'leak-check: clean'* ]]; then
      ok "$mode: runtime $stage failure refuses clean"
    else
      bad "$mode: runtime $stage failure refuses clean" "rc=$rc; out=$out; err=$err"
    fi
  done
done

# Every reachable commit matters, even if the tip no longer contains the leak.
range_from="$(pgit rev-parse HEAD)"
printf 'syntheticsecret\n' > "$pushed/transient.txt"
pgit add transient.txt && pgit commit -q -m transient
rm "$pushed/transient.txt"
pgit add -u && pgit commit -q -m removed
real_range() {
  out="$(PFM_DEV_REPO_GIT_DIR="$pushed/.git" PFM_DEV_REPO_WORK_TREE="$pushed" LEAK_TERMS="${TERMS:-$T/terms}" LC_ALL=C.UTF-8 \
    bash "$ROOT/scripts/leak-check.sh" --range "$1" "$2" 2> "$T/err" < /dev/null)"
  rc=$?; err="$(cat "$T/err")"
}
real_range "$range_from" HEAD
if [[ "$rc" -eq 1 && "$out" == *'LEAK transient.txt: syntheticsecret'* ]]; then
  ok 'F7: a leak added then removed in the same push is blocked'
else
  bad 'F7: a leak added then removed in the same push is blocked' "rc=$rc; out=$out; err=$err"
fi

# A merge may add a line present in neither parent; ordinary log patches omit it.
pgit checkout -q -b side
printf 'side\n' > "$pushed/side.txt"
pgit add side.txt && pgit commit -q -m side
pgit checkout -q -
merge_from="$(pgit rev-parse HEAD)"
pgit merge -q --no-ff --no-commit side
mkdir -p "$pushed/.githooks" "$pushed/.opencode"
printf 'syntheticsecret\n' > "$pushed/.githooks/merged"
printf 'syntheticsecret\n' > "$pushed/LICENSE"
printf 'syntheticsecret\n' > "$pushed/.opencode/LICENSE"
printf 'syntheticsecret\n' > "$pushed/.githooks/card.Webp"
pgit add .githooks/merged .githooks/card.Webp LICENSE .opencode/LICENSE && pgit commit -q -m merged
real_range "$merge_from" HEAD
if [[ "$rc" -eq 1 && "$out" == *'LEAK .githooks/merged: syntheticsecret'* && "$out" != *'LEAK LICENSE:'* && "$out" != *'LEAK .opencode/LICENSE:'* && "$out" != *'card.Webp'* ]]; then
  ok 'F7/F14: merge-only hooks are scanned while required public licenses and images stay excluded'
else
  bad 'F7/F14: merge-only hooks are scanned while required public licenses and images stay excluded' "rc=$rc; out=$out; err=$err"
fi

# A commit's author, committer and message reach the remote beside its diff. An author or committer address no
# !identity line names fails the push; a private term in a message fails it, a structural pattern there (a
# mailbox) does not, and an ignore token or a benign token strips a public string as it does in a diff line. With no !identity
# line the push is refused. Addresses are assembled so this suite stays clean.
meta_from="$(pgit rev-parse HEAD)"
private_address="x.syntheticsecret@example.invalid"
printf 'clean\n' > "$pushed/meta-1.txt"
pgit add meta-1.txt
git -C "$pushed" -c user.name=t -c user.email="$private_address" -c commit.gpgsign=false -c core.hooksPath=/dev/null \
  commit -q -m 'authored under a private address'
author_sha="$(pgit rev-parse --short=12 HEAD)"
printf 'clean\n' > "$pushed/meta-2.txt"
pgit add meta-2.txt && pgit commit -q -m 'mentions syntheticsecret in its message'
message_sha="$(pgit rev-parse --short=12 HEAD)"
printf 'clean\n' > "$pushed/meta-3.txt"
pgit add meta-3.txt && pgit commit -q -m "reaches t@g""mail.com about syntheticsecret-public only"
printf 'clean\n' > "$pushed/meta-4.txt"
pgit add meta-4.txt && pgit commit -q -m 'cites the benign /home/account-42 path'
real_range "$meta_from" HEAD
expected="LEAK commit $message_sha: mentions syntheticsecret in its message
LEAK commit $author_sha: author t <$private_address> — no !identity line names this address
LEAK commit $author_sha: committer t <$private_address> — no !identity line names this address"
if [[ "$rc" -eq 1 && "$out" == "$expected" && "$err" == *'author and committer of 4 commit(s) against 1 !identity address(es)'* ]]; then
  ok 'a pushed commit under an address no !identity names, or with a private term in its message, is blocked; a mailbox, an ignored token and a benign token in a message are not'
else
  bad 'a pushed commit under an address no !identity names, or with a private term in its message, is blocked; a mailbox, an ignored token and a benign token in a message are not' "rc=$rc; expected=$expected; out=$out; err=$err"
fi
grep -v '^!identity' "$T/terms" > "$T/terms-no-identity"
TERMS="$T/terms-no-identity" real_range "$message_sha" HEAD
if [[ "$rc" -eq 1 && -z "$out" && "$err" == *"FAILED — no '!identity <address regex>' line in $T/terms-no-identity"* && "$err" != *'leak-check: clean'* ]]; then
  ok 'a range scan with no !identity line refuses to pass'
else
  bad 'a range scan with no !identity line refuses to pass' "rc=$rc; out=$out; err=$err"
fi

GIT_ENUM_FAIL=1 run_range
if [[ "$rc" -ne 0 && "$out$err" == *'FAILED'* && "$out$err" == *'enumerat'* && "$out$err" != *'leak-check: clean'* ]]; then
  ok 'F7: commit enumeration failure is visible and refuses clean'
else
  bad 'F7: commit enumeration failure is visible and refuses clean' "rc=$rc; out=$out; err=$err"
fi

empty_tree="$(pgit hash-object -t tree /dev/null)"
real_range "$empty_tree" HEAD
if [[ "$rc" -eq 1 && "$out" == *'LEAK transient.txt: syntheticsecret'* ]]; then
  ok 'F7: new-ref empty-tree base enumerates every reachable commit'
else
  bad 'F7: new-ref empty-tree base enumerates every reachable commit' "rc=$rc; out=$out; err=$err"
fi
# A new ref's commits the remote already holds were judged by the push that published them:
# a leak scrubbed long ago must not block every later new-branch push.
pgit remote add other "$pushed/.git" 2> /dev/null || true
pgit remote add origin "$pushed/.git" 2> /dev/null || true
real_range_remote() { # real_range_remote <old> <new> <remote>
  out="$(PFM_DEV_REPO_GIT_DIR="$pushed/.git" PFM_DEV_REPO_WORK_TREE="$pushed" LEAK_TERMS="$T/terms" LC_ALL=C.UTF-8 \
    bash "$ROOT/scripts/leak-check.sh" --range "$1" "$2" --remote "$3" 2> "$T/err" < /dev/null)"
  rc=$?; err="$(cat "$T/err")"
}
pgit update-ref refs/remotes/origin/main HEAD
pgit checkout -q -b fresh-branch
printf 'clean\n' > "$pushed/fresh.txt"
pgit add fresh.txt && pgit commit -q -m fresh
real_range_remote "$empty_tree" HEAD origin
if [[ "$rc" -eq 0 && "$err" == *'1 newly reachable commit'* ]]; then
  ok 'F7: new-ref empty-tree base scans only commits the push target holds nowhere'
else
  bad 'F7: new-ref empty-tree base scans only commits the push target holds nowhere' "rc=$rc; out=$out; err=$err"
fi
# No push target named: nothing is provably pre-scanned, so no remote's refs exclude a commit.
real_range "$empty_tree" HEAD
if [[ "$rc" -eq 1 && "$out" == *'LEAK transient.txt: syntheticsecret'* ]]; then
  ok 'F5: a new ref with no push target named scans every reachable commit'
else
  bad 'F5: a new ref with no push target named scans every reachable commit' "rc=$rc; out=$out; err=$err"
fi

# F4: a pushed ref whose target is a tree has no commit to enumerate; it is refused by name, never
# reported as NOTHING TO SCAN, whichever kind of base the hook picked.
tree_tip="$(pgit rev-parse 'HEAD^{tree}')"
for base_name in empty_tree head_commit; do
  case "$base_name" in empty_tree) base="$empty_tree" ;; head_commit) base="$(pgit rev-parse HEAD)" ;; esac
  real_range "$base" "$tree_tip"
  if [[ "$rc" -ne 0 && "$err" == *"$tree_tip"* && "$err" == *'does not resolve to a commit'* && "$out$err" != *'NOTHING TO SCAN'* && "$out" != *'leak-check: clean'* ]]; then
    ok "F4: a range whose NEW is a tree is refused by name ($base_name base)"
  else
    bad "F4: a range whose NEW is a tree is refused by name ($base_name base)" "rc=$rc; out=$out; err=$err"
  fi
done

# F5: the exclusion covers the push target's remote alone. A leak that only ANOTHER remote holds is
# still scanned when the push goes to origin; a push target git does not know excludes no remote at all.
pgit checkout -q -b other-held
printf 'syntheticsecret\n' > "$pushed/other-held.txt"
pgit add other-held.txt && pgit commit -q -m other-held
pgit update-ref refs/remotes/other/held HEAD
real_range_remote "$empty_tree" HEAD origin
if [[ "$rc" -eq 1 && "$out" == *'LEAK other-held.txt: syntheticsecret'* ]]; then
  ok 'F5: a leak only another remote holds is scanned when the push goes to origin'
else
  bad 'F5: a leak only another remote holds is scanned when the push goes to origin' "rc=$rc; out=$out; err=$err"
fi
real_range_remote "$empty_tree" HEAD other
if [[ "$rc" -eq 0 && "$out" != *'LEAK '* ]]; then
  ok 'F5: the same commits are skipped when the push target is the remote that holds them'
else
  bad 'F5: the same commits are skipped when the push target is the remote that holds them' "rc=$rc; out=$out; err=$err"
fi
real_range_remote "$empty_tree" HEAD 'https://example.invalid/some.git'
if [[ "$rc" -eq 1 && "$out" == *'LEAK other-held.txt: syntheticsecret'* ]]; then
  ok 'F5: a push target that is no configured remote scans commits only another remote holds'
else
  bad 'F5: a push target that is no configured remote scans commits only another remote holds' "rc=$rc; out=$out; err=$err"
fi

# F9: nested remote names share a tracking namespace, but do not prove the parent target holds a commit.
# Written as config: recent git releases refuse `git remote add` of a name nested under an existing remote,
# but a repository configured before then (or by hand) still holds one.
for nested_remote in origin/fork origin/fork/deep; do
  pgit config "remote.$nested_remote.url" "$pushed/.git"
  pgit config "remote.$nested_remote.fetch" "+refs/heads/*:refs/remotes/$nested_remote/*"
  pgit update-ref "refs/remotes/$nested_remote/held" HEAD
  real_range_remote "$empty_tree" HEAD origin
  if [[ "$rc" -eq 1 && "$out" == *'LEAK other-held.txt: syntheticsecret'* ]]; then
    ok "F9: $nested_remote does not exclude a leak pushed to origin"
  else
    bad "F9: $nested_remote does not exclude a leak pushed to origin" "rc=$rc; out=$out; err=$err"
  fi
  real_range_remote "$empty_tree" HEAD "$nested_remote"
  if [[ "$rc" -eq 0 && "$err" == *'0 newly reachable commit'* ]]; then
    ok "F9: $nested_remote still excludes commits its own tracking ref holds"
  else
    bad "F9: $nested_remote still excludes commits its own tracking ref holds" "rc=$rc; out=$out; err=$err"
  fi
  pgit update-ref -d "refs/remotes/$nested_remote/held"
done
# A slash inside the target's branch name is not a nested configured remote.
pgit update-ref refs/remotes/origin/release/held HEAD
real_range_remote "$empty_tree" HEAD origin
if [[ "$rc" -eq 0 && "$err" == *'0 newly reachable commit'* ]]; then
  ok 'F9: a slash-containing target branch still excludes its own held commits'
else
  bad 'F9: a slash-containing target branch still excludes its own held commits' "rc=$rc; out=$out; err=$err"
fi
pgit update-ref -d refs/remotes/origin/release/held

# Ref enumeration must fail visibly, never turn an unreadable list into an empty exclusion set.
mkdir -p "$T/ref-bin"
real_git="$(command -v git)"
printf '#!/usr/bin/env bash\nfor arg in "$@"; do\n  if [[ "$arg" == for-each-ref ]]; then echo "synthetic ref enumeration failure" >&2; exit 3; fi\ndone\nexec %q "$@"\n' "$real_git" > "$T/ref-bin/git"
chmod +x "$T/ref-bin/git"
PATH="$T/ref-bin:$PATH" real_range_remote "$empty_tree" HEAD origin
if [[ "$rc" -ne 0 && "$err" == *'cannot list remote-tracking refs for origin'* && "$err" == *'synthetic ref enumeration failure'* ]]; then
  ok 'F9: remote-tracking ref enumeration failure is named and refuses clean'
else
  bad 'F9: remote-tracking ref enumeration failure is named and refuses clean' "rc=$rc; out=$out; err=$err"
fi

# F5, hook side: pre-push hands the remote name it receives as $1 to leak-check, and nothing when git gave none.
hook_repo="$T/hook-repo"
mkdir -p "$hook_repo/.githooks" "$hook_repo/scripts"
cp "$ROOT/.githooks/pre-push" "$hook_repo/.githooks/pre-push"
printf '#!/usr/bin/env bash\nprintf "%%s\\n" "$*" >> "%s"\n' "$T/hook-calls" > "$hook_repo/scripts/leak-check.sh"
chmod +x "$hook_repo/scripts/leak-check.sh"
git init -q "$hook_repo" && git -C "$hook_repo" config core.hooksPath .githooks
git -C "$hook_repo" -c user.name=t -c user.email=t@t -c commit.gpgsign=false commit -q --allow-empty -m hook
hook_sha="$(git -C "$hook_repo" rev-parse HEAD)"
hook_push() { # hook_push <hook args>...: one new-ref push of HEAD to refs/heads/feature
  : > "$T/hook-calls"
  printf 'refs/heads/feature %s refs/heads/feature %s\n' "$hook_sha" 0000000000000000000000000000000000000000 \
    | (cd "$hook_repo" && bash .githooks/pre-push "$@" > /dev/null 2> "$T/hook-err")
  rc=$?
}
hook_push origin 'https://example.invalid/r.git'
if [[ "$rc" -eq 0 && "$(cat "$T/hook-calls")" == *"--range "*" $hook_sha --remote origin" ]]; then
  ok 'F5: pre-push passes the remote name to leak-check as --remote'
else
  bad 'F5: pre-push passes the remote name to leak-check as --remote' "rc=$rc; calls=$(cat "$T/hook-calls"); err=$(cat "$T/hook-err")"
fi
hook_push
if [[ "$rc" -eq 0 && "$(cat "$T/hook-calls")" == *"--range "*" $hook_sha" && "$(cat "$T/hook-calls")" != *--remote* ]]; then
  ok 'F5: pre-push without a remote name passes no --remote'
else
  bad 'F5: pre-push without a remote name passes no --remote' "rc=$rc; calls=$(cat "$T/hook-calls"); err=$(cat "$T/hook-err")"
fi
# F7, hook side: a new ref keeps the empty-tree base even when origin/main shares its history, so
# leak-check excludes every commit the remote holds instead of rescanning all since the last release.
git -C "$hook_repo" update-ref refs/remotes/origin/main "$hook_sha"
hook_empty_tree="$(git -C "$hook_repo" hash-object -t tree /dev/null)"
hook_push origin 'https://example.invalid/r.git'
if [[ "$rc" -eq 0 && "$(cat "$T/hook-calls")" == "--range $hook_empty_tree $hook_sha --remote origin" ]]; then
  ok 'F7: pre-push hands a new ref the empty-tree base, never origin/main'
else
  bad 'F7: pre-push hands a new ref the empty-tree base, never origin/main' "rc=$rc; calls=$(cat "$T/hook-calls"); err=$(cat "$T/hook-err")"
fi
git -C "$hook_repo" update-ref -d refs/remotes/origin/main

# F10, hook side: judge the pushed commit, never staged, dirty or untracked repairs.
arch_push() { # arch_push <ref> [tip]: one new-ref push of the selected commit
  : > "$T/hook-calls"
  printf '%s %s %s %s\n' "$1" "${2:-$hook_sha}" "$1" 0000000000000000000000000000000000000000 \
    | (cd "$hook_repo" && unset PFM_DEV_REPO_GIT_DIR PFM_DEV_REPO_WORK_TREE; bash .githooks/pre-push origin > /dev/null 2> "$T/hook-err")
  rc=$?
}
arch_commit() {
  git -C "$hook_repo" add pfm
  git -C "$hook_repo" -c user.name=t -c user.email=t@t -c commit.gpgsign=false commit -qm "$1"
  hook_sha="$(git -C "$hook_repo" rev-parse HEAD)"
}
arch_push refs/heads/develop
if [[ "$rc" -ne 0 && "$(cat "$T/hook-err")" == *"pfm architecture check missing"* ]]; then
  ok 'F10: a develop push with no architecture check is blocked, never passed'
else
  bad 'F10: a develop push with no architecture check is blocked, never passed' "rc=$rc; err=$(cat "$T/hook-err")"
fi
mkdir -p "$hook_repo/pfm/scripts" "$hook_repo/pfm/.arch"
cp "$ROOT/pfm/scripts/repo-git.sh" "$hook_repo/pfm/scripts/repo-git.sh"
cat > "$hook_repo/pfm/scripts/arch-check.sh" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
source scripts/repo-git.sh
if [[ -n "${ARCH_OBSERVE:-}" ]]; then printf '%s\n' "$PWD" >> "$ARCH_OBSERVE"; fi
files="$(repo_git ls-files -co --exclude-standard '*.go')"
[[ -n "$files" ]] || { echo 'CHECK fixture ERROR no sources'; exit 2; }
while IFS= read -r file; do
  if [[ "$(cat "$file")" != "$(cat .arch/allowed.txt)" ]]; then
    echo "CHECK C1-ceiling-src FAIL $file (committed content)"; exit 1
  fi
done <<< "$files"
echo 'CHECK C1-ceiling-src PASS 0 new'
EOF
printf 'clean\n' > "$hook_repo/pfm/source.go"
printf 'clean\n' > "$hook_repo/pfm/.arch/allowed.txt"
# export-ignore must not remove committed policy or sources from the judgment.
printf 'pfm/source.go export-ignore\n' > "$hook_repo/.gitattributes"
git -C "$hook_repo" add .gitattributes
arch_commit green
green_tip="$hook_sha"
arch_push refs/heads/develop
if [[ "$rc" -eq 0 && "$(cat "$T/hook-err")" == *"pre-push: pfm architecture check passed"* ]]; then
  ok 'F10: a develop push runs the architecture check and passes on green'
else
  bad 'F10: a develop push runs the architecture check and passes on green' "rc=$rc; err=$(cat "$T/hook-err")"
fi
printf 'defect\n' > "$hook_repo/pfm/source.go"
arch_commit red
red_tip="$hook_sha"
printf 'clean\n' > "$hook_repo/pfm/source.go"
git -C "$hook_repo" add pfm/source.go
arch_push refs/heads/develop
if [[ "$rc" -ne 0 && "$(cat "$T/hook-err")" == *"CHECK C1-ceiling-src FAIL source.go"* && "$(cat "$T/hook-err")" == *"PUSH BLOCKED: pfm architecture check failed"* ]]; then
  ok 'F10: a committed defect blocks despite a staged working-tree repair'
else
  bad 'F10: a committed defect blocks despite a staged working-tree repair' "rc=$rc; err=$(cat "$T/hook-err")"
fi
if [[ "$(git -C "$hook_repo" show :pfm/source.go)" == clean ]]; then
  ok 'F10: architecture snapshot leaves the caller index untouched'
else
  bad 'F10: architecture snapshot leaves the caller index untouched'
fi
printf 'defect\n' > "$hook_repo/pfm/untracked.go"
arch_push refs/heads/develop "$green_tip"
if [[ "$rc" -eq 0 && "$(cat "$T/hook-err")" == *"pre-push: pfm architecture check passed"* ]]; then
  ok 'F10: non-HEAD green tip ignores dirty, staged and untracked work'
else
  bad 'F10: non-HEAD green tip ignores dirty, staged and untracked work' "rc=$rc; err=$(cat "$T/hook-err")"
fi
# A green HEAD must not hide a red commit selected for pushing.
rm "$hook_repo/pfm/untracked.go"
arch_commit repaired
arch_push refs/heads/develop "$red_tip"
if [[ "$rc" -ne 0 && "$(cat "$T/hook-err")" == *"CHECK C1-ceiling-src FAIL source.go"* ]]; then
  ok 'F10: a non-HEAD red pushed tip is checked and blocked'
else
  bad 'F10: a non-HEAD red pushed tip is checked and blocked' "rc=$rc; err=$(cat "$T/hook-err")"
fi
printf 'defect\n' > "$hook_repo/pfm/source.go"
arch_push refs/heads/develop
if [[ "$rc" -eq 0 && "$(cat "$T/hook-err")" == *"architecture check passed"* ]]; then
  ok 'F10: committed green HEAD ignores an unstaged defect'
else
  bad 'F10: committed green HEAD ignores an unstaged defect' "rc=$rc; err=$(cat "$T/hook-err")"
fi
arch_push refs/heads/feature
if [[ "$rc" -eq 0 && "$(cat "$T/hook-err")" != *architecture* ]]; then
  ok 'F10: a push of another branch does not run the architecture check'
else
  bad 'F10: a push of another branch does not run the architecture check' "rc=$rc; err=$(cat "$T/hook-err")"
fi
# F7: scratch belongs to the derived project/pre-push purpose and is private per run.
mkdir -p "$T/arch-temp"
TMPDIR="$T/arch-temp" ARCH_OBSERVE="$T/arch-paths" arch_push refs/heads/develop
pass_rc="$rc"
TMPDIR="$T/arch-temp" ARCH_OBSERVE="$T/arch-paths" arch_push refs/heads/develop "$red_tip"
fail_rc="$rc"
arch_paths=()
while IFS= read -r arch_path; do arch_paths+=("$arch_path"); done < "$T/arch-paths"
if [[ "$pass_rc" -eq 0 && "$fail_rc" -ne 0 && "${#arch_paths[@]}" -eq 2 &&
      "${arch_paths[0]}" == "$T/arch-temp/hook-repo/pre-push/"*/tree/pfm &&
      "${arch_paths[1]}" == "$T/arch-temp/hook-repo/pre-push/"*/tree/pfm &&
      "${arch_paths[0]}" != "${arch_paths[1]}" ]]; then
  ok 'F7: architecture scratch is unique under the derived project/pre-push purpose'
else
  bad 'F7: architecture scratch is unique under the derived project/pre-push purpose' "pass=$pass_rc; fail=$fail_rc; paths=${arch_paths[*]}"
fi
if [[ ! -e "${arch_paths[0]%/tree/pfm}" && ! -e "${arch_paths[1]%/tree/pfm}" &&
      -z "$(find "$T/arch-temp" -type f -print)" ]]; then
  ok 'F7: architecture scratch is removed on passing and blocked pushes'
else
  bad 'F7: architecture scratch is removed on passing and blocked pushes' "leftovers=$(find "$T/arch-temp" -print)"
fi
rm -rf "$hook_repo/pfm"

printf '!structural-only\n' > "$T/structural-terms"
TERMS="$T/structural-terms" run_check clean-1.txt
if [[ "$rc" -eq 0 && "$out" == 'leak-check: clean' && "$err" == *'PRIVATE COVERAGE SKIPPED'* && "$err" == *'4 structural pattern(s)'* ]]; then
  ok 'F13: explicit structural policy runs without private terms and names the coverage gap'
else
  bad 'F13: explicit structural policy runs without private terms and names the coverage gap' "rc=$rc; out=$out; err=$err"
fi
TERMS="$T/structural-terms" run_check gm.txt
if [[ "$rc" -eq 1 && "$out" == "LEAK gm.txt: $gm_addr" && "$err" == *'PRIVATE COVERAGE SKIPPED'* ]]; then
  ok 'F13: structural policy still rejects identifying structure on forks'
else
  bad 'F13: structural policy still rejects identifying structure on forks' "rc=$rc; out=$out; err=$err"
fi
printf '!structural-only\nsyntheticsecret\n' > "$T/mixed-terms"
TERMS="$T/mixed-terms" run_check clean-1.txt
if [[ "$rc" -ne 0 && "$err" == *'FAILED'* ]]; then ok 'F13: mixed structural-only and private policy is refused'
else bad 'F13: mixed structural-only and private policy is refused' "rc=$rc; out=$out; err=$err"; fi

mkdir -p "$T/scan-temp"
TMPDIR="$T/scan-temp" run_check hit.txt
if [[ "$rc" == 1 && -z "$(find "$T/scan-temp" -type f -print)" ]]; then
  ok 'files scan removes every allocated temporary artifact'
else
  bad 'files scan removes every allocated temporary artifact' "rc=$rc; leftovers=$(find "$T/scan-temp" -type f -print)"
fi

# The denylist is untracked, so a linked worktree holds none: a scan from one reads the main checkout's,
# and is refused, naming its own missing file, once the main checkout holds none either.
wt_root="$(cd "$T" && pwd -P)"
wt_main="$wt_root/wt-main"
wt_linked="$wt_root/wt-linked"
mkdir -p "$wt_main/scripts"
cp "$ROOT/scripts/leak-check.sh" "$wt_main/scripts/leak-check.sh"
wgit() { git -C "$wt_main" -c user.name=t -c user.email=t@t -c commit.gpgsign=false -c core.hooksPath=/dev/null "$@"; }
git init -q "$wt_main" && wgit add scripts/leak-check.sh && wgit commit -q -m base && wgit worktree add -q -b linked "$wt_linked"
cp "$T/terms" "$wt_main/scripts/leak-terms.txt"
printf 'syntheticsecret\n' > "$wt_linked/hit.txt"
linked_check() { # linked_check <file>...: the linked worktree's own script, with no LEAK_TERMS in its environment
  out="$(cd "$wt_linked" && env -u LEAK_TERMS -u PFM_DEV_REPO_GIT_DIR -u PFM_DEV_REPO_WORK_TREE LC_ALL=C.UTF-8 \
    bash scripts/leak-check.sh --files "$@" 2> "$T/err" < /dev/null)"
  rc=$?
  err="$(cat "$T/err")"
}
linked_check hit.txt
if [[ "$rc" -eq 1 && "$out" == 'LEAK hit.txt: syntheticsecret' &&
      "$err" == "leak-check: denylist read from the main checkout: $wt_main/scripts/leak-terms.txt"$'\n'* ]]; then
  ok 'a linked worktree scans against the main checkout denylist'
else
  bad 'a linked worktree scans against the main checkout denylist' "rc=$rc; out=$out; err=$err"
fi
rm -f -- "$wt_main/scripts/leak-terms.txt"
linked_check hit.txt
if [[ "$rc" -eq 1 && -z "$out" && "$err" == "leak-check: FAILED — terms file not found: $wt_linked/scripts/leak-terms.txt"$'\n'* ]]; then
  ok 'a linked worktree is refused when neither checkout holds a denylist'
else
  bad 'a linked worktree is refused when neither checkout holds a denylist' "rc=$rc; out=$out; err=$err"
fi

# Plugin checkout, real push: the hook pfm install writes there (PFM_LEAK_CHECK_ROOT naming this clone) refuses a
# commit whose author no !identity line names and lets one it names through, over the plugin repository.
plug="$T/plug"
git init -q "$plug" && git init -q --bare "$T/plug-remote.git" && git -C "$plug" remote add origin "$T/plug-remote.git"
printf '#!/usr/bin/env bash\n# pfm-owned: pre-push leak gate for a plugin checkout (pfm install rewrites this file)\nPFM_LEAK_CHECK_ROOT=%q exec %q/.githooks/pre-push "$@"\n' "$ROOT" "$ROOT" > "$plug/.git/hooks/pre-push"
chmod +x "$plug/.git/hooks/pre-push"
git -C "$plug" -c user.name=t -c user.email=t@t -c commit.gpgsign=false commit -q --allow-empty -m base
plug_push() { # plug_push <author address>: commit under it, push a new branch through the installed hook
  printf '%s\n' "$1" > "$plug/f-$1.txt"
  git -C "$plug" add . && git -C "$plug" -c user.name=t -c "user.email=$1" -c commit.gpgsign=false commit -q -m "by $1"
  out="$(cd "$plug" && env -u PFM_DEV_REPO_GIT_DIR -u PFM_DEV_REPO_WORK_TREE LEAK_TERMS="$T/terms" LC_ALL=C.UTF-8 \
    git push origin "HEAD:refs/heads/b-${1%%@*}" 2>&1)"
  rc=$?
}
plug_push 'other@example.invalid'
if [[ "$rc" -ne 0 && "$out" == *'LEAK commit '*'author t <other@example.invalid> — no !identity line names this address'* &&
      "$out" == *'PUSH BLOCKED: leak-check failed'* && -z "$(git -C "$T/plug-remote.git" branch --list 'b-other')" ]]; then
  ok 'a plugin checkout push under an address no !identity names is refused by the installed hook'
else
  bad 'a plugin checkout push under an address no !identity names is refused by the installed hook' "rc=$rc; out=$out"
fi
git -C "$plug" reset -q --hard HEAD~1
plug_push 't@t'
if [[ "$rc" -eq 0 && -n "$(git -C "$T/plug-remote.git" branch --list 'b-t')" ]]; then
  ok 'a plugin checkout push under an !identity address passes the installed hook and lands'
else
  bad 'a plugin checkout push under an !identity address passes the installed hook and lands' "rc=$rc; out=$out"
fi

# A missing terms file behind the clone the plugin hook names stays the gate's hard failure: the push is refused, loudly.
printf 'x\n' > "$plug/f-terms.txt"
git -C "$plug" add . && git -C "$plug" -c user.name=t -c user.email=t@t -c commit.gpgsign=false commit -q -m terms
out="$(cd "$plug" && env -u PFM_DEV_REPO_GIT_DIR -u PFM_DEV_REPO_WORK_TREE LEAK_TERMS="$T/no-such-terms" LC_ALL=C.UTF-8 \
  git push origin HEAD:refs/heads/b-noterms 2>&1)"
rc=$?
if [[ "$rc" -ne 0 && "$out" == *"leak-check: FAILED — terms file not found: $T/no-such-terms"* &&
      "$out" == *'PUSH BLOCKED: leak-check failed'* && -z "$(git -C "$T/plug-remote.git" branch --list 'b-noterms')" ]]; then
  ok 'a plugin checkout push with no terms file behind the installed hook is refused'
else
  bad 'a plugin checkout push with no terms file behind the installed hook is refused' "rc=$rc; out=$out"
fi

# PFM_LEAK_CHECK_ROOT never lifts a Professor checkout's own checks: a main push from the clone stays blocked.
printf 'refs/heads/main %s refs/heads/main %s\n' "$hook_sha" 0000000000000000000000000000000000000000 \
  | (cd "$hook_repo" && PFM_LEAK_CHECK_ROOT="$ROOT" bash .githooks/pre-push origin > /dev/null 2> "$T/hook-err")
rc=$?
if [[ "$rc" -ne 0 && "$(cat "$T/hook-err")" == *'PUSH BLOCKED: refs/heads/main is release-only'* ]]; then
  ok 'PFM_LEAK_CHECK_ROOT set on a clone push keeps the release-only main block'
else
  bad 'PFM_LEAK_CHECK_ROOT set on a clone push keeps the release-only main block' "rc=$rc; err=$(cat "$T/hook-err")"
fi
# ---- a line is judged by the characters its escapes stand for ------------------
# The second term and the ignore token hold non-ASCII characters, written as octal so this suite stays ASCII:
# \302\267 is the middle dot, \360\237\230\200 a character outside the BMP (a surrogate pair in JSON).
printf 'syntheticsecret\nmark\360\237\230\200x\n!ignore-token syntheticsecret \302\267 public\n!identity t@t\n' > "$T/terms-esc"
# added_diff <line>...: the staged and range diff that adds exactly those lines to r.txt.
added_diff() {
  printf 'diff --git a/r.txt b/r.txt\n--- a/r.txt\n+++ b/r.txt\n@@ -0,0 +1,%d @@\n' "$#" > "$T/diff"
  printf '+%s\n' "$@" >> "$T/diff"
}
# escape_case <name> <clean|hit> <line>...: the lines through --files, the staged diff and a range diff. A clean
# case's lines are all suppressed or unmatched; a hit case reports every line, as written.
escape_case() {
  local name="$1" want="$2" mode file expected line
  shift 2
  printf '%s\n' "$@" > "$T/repo/esc.txt"
  added_diff "$@"
  for mode in files staged range; do
    case "$mode" in
      files) TERMS="$T/terms-esc" run_check esc.txt; file=esc.txt ;;
      staged) TERMS="$T/terms-esc" leak_run; file=r.txt ;;
      range) TERMS="$T/terms-esc" run_range; file=r.txt ;;
    esac
    expected=""
    for line in "$@"; do expected+="${expected:+$'\n'}LEAK $file: $line"; done
    if [[ "$want" == clean && "$rc" -eq 0 && "$out" == 'leak-check: clean'* && "$out" != *LEAK* ]] ||
      [[ "$want" == hit && "$rc" -eq 1 && "$out" == "$expected" ]]; then
      ok "$mode: $name"
    else
      bad "$mode: $name" "rc=$rc; expected=$expected; out=$out; err=$err"
    fi
  done
}
escape_case 'an escaped ignore-token line is clean' clean \
  'syntheticsecret \u00b7 public' 'syntheticsecret \u00B7 public' 'syntheticsecret \xb7 public' \
  'syntheticsecret \u{b7} public' '\u0053yntheticsecret\u0020\u{00000B7} public'
escape_case 'an escaped private term is caught in every escape form' hit \
  '\u0073yntheticsecret' 'synthetic\x73ecret' '\u{53}YNTHETIC\u{000073}ECRET' \
  'mark\ud83d\ude00x' 'mark\uD83D\uDE00x' 'mark\u{1F600}x'
# A term starting inside an escape's digits is gone once decoded; the line as written still holds it.
printf 'syntheticsecret\nbeef\ndead$\n!ignore-token syntheticsecret \302\267 public\n!ignore-token xbeef ok\n!identity t@t\n' > "$T/terms-hidden"
printf 'syntheticsecret\nmark\360\237\230\200x\n!ignore-token syntheticsecret \302\267 public\n!identity t@t\n' > "$T/terms-main"
cp "$T/terms-hidden" "$T/terms-esc"
escape_case 'a term starting inside an escape is caught' hit \
  'a\xbeef b' 'a\ubeef' 'a\u00dead' 'a\u{beef}'
escape_case 'a term starting inside an escape is caught beside a decoded one' hit \
  'syntheticsecret \xbeef'
escape_case 'an ignore token spelling the written escape suppresses it' clean 'a\xbeef ok'
cp "$T/terms-main" "$T/terms-esc"
# Joined, each of these would spell the term; dropped or turned into a line break, it would move the next
# line's report off its own line.
escape_case 'an escape for a control character, a line break or a lone surrogate joins nothing' clean \
  'synthetic\u0000secret' 'synthetic\x0asecret' 'synthetic\u000Dsecret' 'synthetic\u2028secret' \
  'synthetic\u{85}secret' 'synthetic\ud800secret' 'synthetic\udc00secret' 'synthetic\u{110000}secret'
escape_case 'an escaped line break splits no line' hit \
  'syntheticsecret\u000aone\x0d\u2029two' '\u0073yntheticsecret three'

printf 'a\\u000ab \\x0a\n\\u0073yntheticsecret\n' > "$T/repo/esc.txt"
printf 'ordinary fixture\n' > "$T/repo/bad.txt"
GREP_FAIL_FILE=bad.txt TERMS="$T/terms-esc" run_check esc.txt bad.txt
if [[ "$rc" -eq 1 && "$out" == $'LEAK esc.txt: \\u0073yntheticsecret\nSCAN-ERROR bad.txt: leak-check could NOT read this file (grep rc=2) — treated as FAILURE, never as clean' ]]; then
  ok 'the per-file fallback judges an escaped term and reports the line as written'
else
  bad 'the per-file fallback judges an escaped term and reports the line as written' "rc=$rc; out=$out; err=$err"
fi

# Each decoded copy's hits are read back from its own file, whether named relative or absolute.
printf 'ordinary\n\\u0073yntheticsecret one\n\nsynthetic\\x73ecret two\n' > "$T/repo/esc.txt"
printf '\\u0073yntheticsecret three\n' > "$T/repo/esc-two.txt"
TERMS="$T/terms-esc" run_check "$T/repo/esc.txt" esc-two.txt
expected="LEAK $T/repo/esc.txt: \\u0073yntheticsecret one
LEAK $T/repo/esc.txt: synthetic\\x73ecret two
LEAK esc-two.txt: \\u0073yntheticsecret three"
if [[ "$rc" -eq 1 && "$out" == "$expected" ]]; then
  ok 'every hit of every decoded file is reported as written, under its own name'
else
  bad 'every hit of every decoded file is reported as written, under its own name' "rc=$rc; expected=$expected; out=$out; err=$err"
fi

# A decoder that fails is a scan failure in every door, never a clean verdict.
printf 'syntheticsecret\n' > "$T/repo/esc.txt"
added_diff syntheticsecret
for case_name in load files-batch files-judge files-fallback staged range message; do
  case "$case_name" in
    load) PERL_FAIL_DECODER=1 run_check clean-1.txt; expected='refusing to scan' ;;
    files-batch) PERL_FAIL_BATCH=1 run_check esc.txt; expected='SCAN-ERROR esc.txt: leak-check could NOT clean' ;;
    files-judge) PERL_FAIL_STDIN=syntheticsecret run_check esc.txt; expected='could NOT decode' ;;
    files-fallback) GREP_FAIL_FILE=bad.txt PERL_FAIL_STDIN=syntheticsecret run_check esc.txt bad.txt; expected='SCAN-ERROR esc.txt: matched line could not be judged' ;;
    staged) PERL_FAIL_STDIN=syntheticsecret leak_run; expected='SCAN-ERROR r.txt: staged diff matcher failed' ;;
    range) PERL_FAIL_STDIN=syntheticsecret run_range; expected='SCAN-ERROR r.txt: range diff matcher failed' ;;
    message) added_diff ordinary; PERL_FAIL_STDIN='fixture message' run_range; expected='commit metadata scan failed' ;;
  esac
  if [[ "$rc" -ne 0 && "$out$err" == *"$expected"* && "$out$err" != *'leak-check: clean'* ]]; then
    ok "$case_name: a broken escape decoder fails the scan"
  else
    bad "$case_name: a broken escape decoder fails the scan" "rc=$rc; out=$out; err=$err"
  fi
done

esc_from="$(pgit rev-parse HEAD)"
printf 'clean\n' > "$pushed/esc-1.txt"
pgit add esc-1.txt && pgit commit -q -m 'says \u0073yntheticsecret here'
esc_sha="$(pgit rev-parse --short=12 HEAD)"
printf 'clean\n' > "$pushed/esc-2.txt"
pgit add esc-2.txt && pgit commit -q -m 'byline syntheticsecret \u00b7 public'
TERMS="$T/terms-esc" real_range "$esc_from" HEAD
if [[ "$rc" -eq 1 && "$out" == "LEAK commit $esc_sha: says \\u0073yntheticsecret here" ]]; then
  ok 'a commit message is judged by the characters its escapes stand for'
else
  bad 'a commit message is judged by the characters its escapes stand for' "rc=$rc; out=$out; err=$err"
fi

esc_from="$(pgit rev-parse HEAD)"
printf 'clean\n' > "$pushed/esc-3.txt"
pgit add esc-3.txt && pgit commit -q -m 'says \xbeef here'
esc_sha="$(pgit rev-parse --short=12 HEAD)"
TERMS="$T/terms-hidden" real_range "$esc_from" HEAD
if [[ "$rc" -eq 1 && "$out" == "LEAK commit $esc_sha: says \\xbeef here" ]]; then
  ok 'a commit message term starting inside an escape is caught'
else
  bad 'a commit message term starting inside an escape is caught' "rc=$rc; out=$out; err=$err"
fi

# Lines holding a term inside an escape are judged together; a judge of that batch that fails is redone line
# by line, with the same verdict.
printf 'a\\xbeef ok\na\\xbeef b\na\\ubeef\n' > "$T/repo/esc.txt"
for suffix in '' .hidden; do
  GREP_FAIL_SUFFIX="$suffix" TERMS="$T/terms-hidden" run_check esc.txt
  if [[ "$rc" -eq 1 && "$out" == $'LEAK esc.txt: a\\xbeef b\nLEAK esc.txt: a\\ubeef' && "$err" == *'; 1 benign-token line(s) suppressed'* ]]; then
    ok "escaped lines are judged together, each on its own verdict (failing judge: ${suffix:-none})"
  else
    bad "escaped lines are judged together, each on its own verdict (failing judge: ${suffix:-none})" "rc=$rc; out=$out; err=$err"
  fi
done

# The --files fallback reads the written line too.
printf 'a\\xbeef b\n' > "$T/repo/esc.txt"
printf 'ordinary fixture\n' > "$T/repo/bad.txt"
GREP_FAIL_FILE=bad.txt TERMS="$T/terms-hidden" run_check esc.txt bad.txt
if [[ "$rc" -eq 1 && "$out" == $'LEAK esc.txt: a\\xbeef b\nSCAN-ERROR bad.txt:'* ]]; then
  ok 'the per-file fallback catches a term starting inside an escape'
else
  bad 'the per-file fallback catches a term starting inside an escape' "rc=$rc; out=$out; err=$err"
fi

shtest_end
