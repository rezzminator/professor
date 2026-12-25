#!/usr/bin/env bash
# leak-check.sh — mechanical leak gate: private brand names, maintainer PII, and
# machine-absolute paths must never reach the public repo. Wired as pre-push via
# .githooks/ (git config core.hooksPath .githooks). Stock service ports
# (5432/5433/4566/4567) are industry defaults, not identifying — deliberately ungated.
#
# THE DENYLIST IS NOT IN THIS FILE, and that is the whole design. A gate that spells
# out the names it hunts publishes them itself: this script is tracked and public, so
# every private term it once named was readable by anyone who cloned the repo — and
# because it excluded itself from its own scan, it never once reported that. Private
# terms now live in an untracked, gitignored terms file (scripts/leak-terms.txt;
# override: LEAK_TERMS env), and this script is scanned like any other file.
#
# A MISSING OR EMPTY TERMS FILE IS A HARD FAILURE, never a pass. Fork CI may explicitly
# select !structural-only in its policy file; that runs the structural patterns and
# visibly reports PRIVATE COVERAGE SKIPPED. Absence never implicitly selects that mode.
#
# Structural patterns stay inline because they name nobody. Their discriminator: a home
# path is a leak only when it names a CONCRETE directory, so the blueprint's own
# documented default (`~/work/<project>`) passes while a
# real directory under the same root does not. A personal mailbox (a gmail address) is
# PII whoever owns it; a fixture carries an invented address instead. Written with a
# bracket class, these four patterns also cannot match their own source text — which is why this file passes the
# scan it now submits itself to.
#
# MATCHED CASE-INSENSITIVELY (grep -i), and that is load-bearing: the pattern once spelled
# a brand in a single capitalisation and matched neither its all-caps nor its mixed-case
# form, so a chat name carried a client's name straight through a "clean" gate. A denylist
# that only knows two capitalisations of a word does not know the word.
set -euo pipefail

# EVERY TOOL RUNS UNDER C EXCEPT THE GREP THAT MATCHES THE PATTERN: sed, tr and bash read bytes, and BSD
# sed under a UTF-8 locale rejects an invalid byte. The grep that matches the pattern (match_grep) runs under
# a UTF-8 locale — the caller's, else C.UTF-8, else UTF-8 — proven at load, so a '.' or a bracket in a term
# matches one multibyte letter and -i folds non-ASCII letters. That grep carries --binary-files=text: under
# a UTF-8 locale GNU grep otherwise skips the matching lines of a binary (NUL-byte) or undecodable file,
# exits 0 and says so only on stderr, and a leak in such a file would pass the gate. Every git diff carries
# --text, or git prints "Binary files … differ" for a NUL-byte file and no line of it is ever judged. With no
# UTF-8 locale the scan refuses.
#
# THAT GREP READS ONLY WELL-FORMED UTF-8 WITHOUT A NUL: every line it judges passes utf8_clean first, every
# NUL and every byte of an undecodable sequence becoming U+FFFD. macOS's BSD grep 2.6 under a UTF-8 locale
# stops matching a NUL-free line at its first undecodable byte (a term after it is no hit, exit 1, no word
# on stderr), and reads input holding a NUL anywhere as bytes, where -i folds no non-ASCII letter. GNU grep
# does neither, so a hit in a binary file failed one platform and passed the other. A replaced byte is a
# non-word character no literal term matches, as an undecodable byte is to GNU grep; only a '.' or a negated
# bracket may now match where GNU's would not, flagging more, never less. The cleaner is proven at load.
caller_locale="${LC_ALL:-${LC_CTYPE:-${LANG:-}}}"
export LC_ALL=C

# Named nowhere, identifying nobody — safe to keep in the public file.
STRUCTURAL_PATTERN='/home/[A-Za-z0-9]|/Users/[A-Za-z0-9]|~/work/[A-Za-z0-9]|@gmail[.]com'
STRUCTURAL_COUNT=$(( $(printf '%s' "$STRUCTURAL_PATTERN" | tr -cd '|' | wc -c) + 1 ))

# Tokens that MATCH a structural pattern but name nobody. Each is removed from a line
# before the line is judged, so a line carrying a real path ALONGSIDE one still fails.
# Removal requires a non-word character after the token, so a longer username that merely
# starts with an allowed one is NOT suppressed and still fails. Every suppression is
# COUNTED and reported: an allowlist that hides its own work is the next
# coincidence detector, and a growing one that says nothing is how a real path arrives.
# Ordered longest-first so a longer token always wins over a shorter one it contains.
# ONLY invented names may be added here — a name that exists on somebody's machine does
# not belong in an allowlist, it belongs in the terms file.
#   /home/account-42, /home/tester, /home/test, /home/me, /home/x, /home/u
#                    — the Go suites' synthetic HOMEs; no machine on earth is any of these
#   ~/work/alpha, ~/work/Foo — invented project names in a fixture statusline and a doc example
#   ~/work/professor — this repo's own public name, quoted in a historical release note
#   mreza0100       — this repo's former GitHub owner, still quoted by historical release
#                     notes; a private term that is a substring of it must not fail them
#   alirezarezvani  — a third-party GitHub owner (alirezarezvani/claude-skills) quoted by saved
#                     research reports; a private term that is a substring of it must not fail them
BENIGN_TOKENS='(/home/account-42|~/work/professor|alirezarezvani|mreza0100|/home/tester|~/work/alpha|/home/test|~/work/Foo|/home/me|/home/x|/home/u)'

# The one door for the benign-token replacement, stdin to stdout, one line per input line: each line must end in
# the space the token's trailing-character match needs, and that space is removed again, so a term anchored with
# '$' still sees the line's own end.
benign_strip() {
  sed -E -e "s#${BENIGN_TOKENS}([^A-Za-z0-9_-])#<BENIGN>\2#g" -e 's# $##'
}

# The one door for a grep that matches PATTERN: UTF-8 locale for that command only, binary files read as text.
match_grep() {
  LC_ALL="$match_locale" grep --binary-files=text "$@"
}

# utf8_clean: stdin to stdout, each NUL and each byte of an undecodable UTF-8 sequence replaced by U+FFFD
# (the well-formed table of Unicode §3.9; possessive and \G-anchored, so a valid letter is never split).
UTF8_CLEAN='s/\G(?:[\x01-\x7F]|[\xC2-\xDF][\x80-\xBF]|\xE0[\xA0-\xBF][\x80-\xBF]|[\xE1-\xEC\xEE\xEF][\x80-\xBF]{2}|\xED[\x80-\x9F][\x80-\xBF]|\xF0[\x90-\xBF][\x80-\xBF]{2}|[\xF1-\xF3][\x80-\xBF]{3}|\xF4[\x80-\x8F][\x80-\xBF]{2})*+\K[\x00\x80-\xFF]/\xEF\xBF\xBD/g'
utf8_clean() {
  perl -pe "$UTF8_CLEAN"
}

# mark_nul: stdin to stdout, each NUL replaced by U+FFFD, the character utf8_clean makes of it. Every diff passes it
# before bash reads a line: bash 3.2's read ends the line at a NUL and the term after it is never judged, and
# bash 5's drops the NUL and joins its neighbours into one word.
MARK_NUL='s/\0/\xEF\xBF\xBD/g'
mark_nul() {
  perl -pe "$MARK_NUL"
}

# unescape_text: stdin to stdout, one line per input line, each \uXXXX (surrogate pairs joined), \u{X…} and \xHH (a
# code point) replaced by its character in UTF-8, every other byte kept. A line is judged by what its escapes
# stand for: JSON writes a middle dot as \u00b7, which no ignore token spelling the dot matched, and a private term
# written in escapes scanned clean. A term starting inside an escape is gone once decoded: hidden_hit judges those. An escape for a control character, a line break, NUL or a lone surrogate
# becomes U+FFFD, so no escape splits, joins or ends a line. Every path that judges content passes a line through
# here once, before PATTERN, benign tokens and ignore tokens (and hidden_hit reads it raw), and reports the line as written. A backslash before
# the escape is not read: \\u0041 decodes too. Proven at load.
# shellcheck disable=SC2016 # perl's variables, not the shell's
UNESCAPE='s{\\(?:u([Dd][89ABab][0-9A-Fa-f]{2})\\u([Dd][C-Fc-f][0-9A-Fa-f]{2})|u\{0*([0-9A-Fa-f]{1,6})\}|u([0-9A-Fa-f]{4})|x([0-9A-Fa-f]{2}))}{
  my $c = defined $1 ? 0x10000 + ((hex($1) & 0x3FF) << 10 | (hex($2) & 0x3FF)) : hex($+);
  $c = 0xFFFD if $c < 0x20 || ($c >= 0x7F && $c <= 0x9F) || ($c >= 0xD800 && $c <= 0xDFFF) || $c == 0x2028 || $c == 0x2029 || $c > 0x10FFFF;
  my $char = chr $c;
  utf8::encode($char);
  $char }ge'
unescape_text() {
  perl -pe "$UNESCAPE"
}

# clean_grep <grep args>: match_grep over stdin made well-formed by utf8_clean. A match stands even when grep
# stopped reading early and the cleaner took SIGPIPE; any other answer needs the cleaner's whole output, so a
# failed cleaner is rc 2, never "no match".
clean_grep() {
  local -a status
  utf8_clean | match_grep "$@" && status=("${PIPESTATUS[@]}") || status=("${PIPESTATUS[@]}")
  (( status[1] == 0 )) && return 0
  (( status[0] == 0 )) || return 2
  return "${status[1]}"
}

# strip_tokens: stdin line to stdout with benign tokens and the configured ignore tokens removed. Ignore tokens
# are lowercase regexes (the terms-file convention), so they are applied to the lowercased line.
strip_tokens() {
  local line tok
  line="$(benign_strip)" || return 1
  if (( ${#ignore_tokens[@]} > 0 )); then
    line="$(printf '%s' "$line" | tr '[:upper:]' '[:lower:]')" || return 1
    for tok in "${ignore_tokens[@]}"; do
      line="$(printf '%s' "$line" | sed -E "s#${tok}#<IGNORED>#g")" || return 1
    done
  fi
  printf '%s' "$line"
}

# A term starting inside an escape (`\xbeef` for "beef", `\u00dead` for "dead") is eaten by unescape_text, so
# the line as written is also matched, for matches starting there only: a term elsewhere is the decoded line's.
ESCAPE_HEAD='\\(x[0-9a-f]?|u[0-9a-f]{0,3}|u\{[0-9a-f]*)?'

# hidden_hit <raw line> <pattern>: rc 0 the pattern starts inside an escape, 1 it does not, 3 it does not and a
# benign or ignore token was removed from the line, 2 the line could not be judged.
hidden_hit() {
  local line rc
  [[ "$1" == *\\* ]] || return 1
  line="$(printf '%s ' "$1" | strip_tokens)" || return 2
  clean_grep -qiE "$ESCAPE_HEAD($2)" <<<"$line" && return 0 || rc=$?
  (( rc == 1 )) || return 2
  [[ "$line" != *'<BENIGN>'* && "$line" != *'<benign>'* && "$line" != *'<IGNORED>'* ]] || return 3
  return 1
}

# True when the line still matches PATTERN after benign and ignore tokens are removed, decoded (PATTERN
# matches with -i) or raw (hidden_hit).
# The space appended for the benign token's trailing-character match is removed again, so a term anchored
# with '$' still sees the line's own end. A line that no longer matches although nothing was removed from it
# was never judged (the matcher disagrees with itself): rc 2, the caller's SCAN-ERROR, never a suppression.
line_is_real_hit() {
  local line rc hidden
  hidden_hit "$1" "$PATTERN" && return 0 || hidden=$?
  (( hidden != 2 )) || return 2
  line="$(printf '%s ' "$1" | unescape_text | strip_tokens)" || return 2
  clean_grep -qiE "$PATTERN" <<<"$line" && return 0 || rc=$?
  (( rc >= 2 )) && return 2
  (( hidden == 3 )) || [[ "$line" == *'<BENIGN>'* || "$line" == *'<benign>'* || "$line" == *'<IGNORED>'* ]] || return 2
  return 1
}

usage() {
  echo "Usage: leak-check.sh [--range OLD NEW [--remote NAME] | --files f1 [f2 ...]]" >&2
  exit 2
}

mode="staged"
range_old=""
range_new=""
range_remote=""
files=()

if [[ $# -eq 0 ]]; then
  mode="staged"
elif [[ "$1" == "--range" ]]; then
  # --remote NAME: the remote the push goes to (pre-push's $1). A new ref's commits that configured
  # remote already holds were judged by the push that published them; another remote's were not, and
  # a target that is no configured remote (a URL, or no --remote) excludes nothing.
  if [[ $# -eq 5 && "$4" == "--remote" && -n "$5" ]]; then range_remote="$5"; else [[ $# -eq 3 ]] || usage; fi
  mode="range"
  range_old="$2"
  range_new="$3"
elif [[ "$1" == "--files" ]]; then
  [[ $# -ge 2 ]] || usage
  mode="files"
  shift
  files=("$@")
else
  usage
fi

# ---- denylist load: the gate refuses to run without one -----------------------
script_dir="$(dirname "$(readlink -f "$0")")"
terms_file="${LEAK_TERMS:-$script_dir/leak-terms.txt}"
# The denylist is untracked, so a linked worktree holds none: a scan from one (the release
# branch's push) reads the main checkout's, the first entry of git's worktree list.
if [[ -z "${LEAK_TERMS:-}" && ! -f "$terms_file" ]]; then
  main_tree="$(git worktree list --porcelain 2>/dev/null | sed -n '1s/^worktree //p')" || main_tree=""
  if [[ -n "$main_tree" && -f "$main_tree/scripts/leak-terms.txt" ]]; then
    terms_file="$main_tree/scripts/leak-terms.txt"
    echo "leak-check: denylist read from the main checkout: $terms_file" >&2
  fi
fi

if [[ ! -f "$terms_file" ]]; then
  echo "leak-check: FAILED — terms file not found: $terms_file" >&2
  echo "leak-check: the private denylist is untracked by design (see .gitignore)." >&2
  echo "leak-check: create it as one lowercase regex alternative per line ('#' comments)," >&2
  echo "leak-check: or point LEAK_TERMS at one. Refusing to report clean with no denylist." >&2
  exit 1
fi

# The terms file also carries the machine's own ignore list, private like the terms:
#   !ignore-token <lowercase regex>  stripped from a line BEFORE it is judged, so a
#                                    known-public string (a public handle, a code
#                                    identifier a term matches inside) stops failing
#                                    while a real leak on the same line still does
#   !ignore-path <git glob>          a path never scanned at all — reported on every
#                                    run, because an unannounced blind spot is a leak path
#   !identity <address regex>        an address commits may be pushed under, matched whole
#                                    against every new commit's author and committer;
#                                    --range refuses to pass without one
terms=()
ignore_tokens=()
ignore_paths=()
identities=()
structural_only=0
while IFS= read -r term || [[ -n "$term" ]]; do
  term="${term%$'\r'}"
  [[ "$term" =~ ^[[:space:]]*# ]] && continue
  [[ -z "${term//[[:space:]]/}" ]] && continue
  case "$term" in
    '!structural-only') structural_only=1; continue ;;
    '!ignore-token '*) ignore_tokens+=("${term#!ignore-token }"); continue ;;
    '!ignore-path '*) ignore_paths+=("${term#!ignore-path }"); continue ;;
    '!identity '*) identities+=("${term#!identity }"); continue ;;
    '!'*) echo "leak-check: FAILED — unknown directive in $terms_file: $term" >&2; exit 1 ;;
  esac
  terms+=("$term")
done < "$terms_file"
if (( ${#ignore_paths[@]} > 0 )); then
  printf 'leak-check: %d configured path ignore(s) — NOT scanned: %s\n' "${#ignore_paths[@]}" "${ignore_paths[*]}" >&2
fi

if (( structural_only )); then
  if (( ${#terms[@]} + ${#ignore_tokens[@]} + ${#ignore_paths[@]} + ${#identities[@]} > 0 )); then
    echo "leak-check: FAILED — !structural-only cannot be mixed with private terms or ignores: $terms_file" >&2
    exit 1
  fi
  echo "leak-check: PRIVATE COVERAGE SKIPPED — explicit structural-only policy; scanning $STRUCTURAL_COUNT structural pattern(s)" >&2
elif (( ${#terms[@]} == 0 )); then
  echo "leak-check: FAILED — terms file has zero usable terms: $terms_file" >&2
  echo "leak-check: an empty denylist finds nothing, which is not the same as finding nothing." >&2
  exit 1
fi

# The locale match_grep runs under: the first of the caller's own, C.UTF-8 and UTF-8 (the macOS name) under
# which a two-byte letter reads as one character and -i pairs both ASCII and non-ASCII letters. None does:
# refuse, never scan under a byte locale.
match_locale=""
tried_locales=""
for candidate in "$caller_locale" C.UTF-8 UTF-8; do
  [[ -n "$candidate" ]] || continue
  [[ " $tried_locales " == *" $candidate "* ]] && continue
  tried_locales="${tried_locales:+$tried_locales }$candidate"
  match_locale="$candidate"
  # A two-byte letter is one character, and -i pairs É/é and I/i: zh_CN.GB18030 passes the first alone,
  # tr_TR.UTF-8 pairs no I/i, and under either a term's other case would scan clean.
  if printf '\303\251\n' | match_grep -qE '^.$' \
    && printf '\303\211\n' | match_grep -qiE $'^\303\251$' \
    && printf 'I\n' | match_grep -qiE '^i$'; then
    break
  fi
  match_locale=""
done
if [[ -z "$match_locale" ]]; then
  echo "leak-check: FAILED — no UTF-8 locale for grep (tried: $tried_locales); under a byte locale a term's '.' or bracket misses a multibyte letter; refusing to scan" >&2
  exit 1
fi
# The cleaner keeps a valid letter and replaces a lone high byte and a NUL, or the scan refuses: without it
# BSD grep silently misses a term after an undecodable byte.
if [[ "$(printf 'a\377b\000c\303\251\n' | utf8_clean)" != $'a\357\277\275b\357\277\275c\303\251' ]]; then
  echo "leak-check: FAILED — utf8_clean (perl) did not turn undecodable bytes into U+FFFD; BSD grep misses a term after such a byte; refusing to scan" >&2
  exit 1
fi

# The decoder turns each escape form into its character and a line break's escape into U+FFFD, or the scan
# refuses: without it a term written in escapes scans clean.
if [[ "$(printf '%s\n' 'a\u00e9\uD83D\uDE00\u{41}\x42\u000a\uD800b' | unescape_text)" != $'a\303\251\360\237\230\200AB\357\277\275\357\277\275b' ]]; then
  echo "leak-check: FAILED — unescape_text (perl) did not decode the escapes of its probe line; a term written in escapes would scan clean; refusing to scan" >&2
  exit 1
fi

PATTERN="$STRUCTURAL_PATTERN"
if (( ! structural_only )); then
  terms_alt="$(IFS='|'; printf '%s' "${terms[*]}")"
  PATTERN="(${terms_alt}|${STRUCTURAL_PATTERN})"
fi

# Validate at data entry: a term or ignore token the tools cannot compile would otherwise
# fail open — every --range hit judged "suppressed", a --range grep that "finds nothing".
# Both checks run before any mode touches git or a file, and an unusable terms file stops
# the gate the same way in every mode.
if (( ${#ignore_tokens[@]} > 0 )); then
  for tok in "${ignore_tokens[@]}"; do
    if ! printf '' | sed -E "s#${tok}#<IGNORED>#g" > /dev/null; then
      echo "leak-check: FAILED — unusable ignore token in $terms_file: $tok (sed -E rejects it; a token is a lowercase ERE without '#')" >&2
      exit 1
    fi
  done
fi
match_grep -qiE "$PATTERN" < /dev/null && rc=0 || rc=$?
if (( rc >= 2 )); then
  echo "leak-check: FAILED — the terms in $terms_file do not compile as one extended regex (grep rc=$rc); refusing to scan" >&2
  exit 1
fi
identities_alt=""
if (( ${#identities[@]} > 0 )); then
  identities_alt="$(IFS='|'; printf '%s' "${identities[*]}")"
  match_grep -qixE "($identities_alt)" < /dev/null && rc=0 || rc=$?
  if (( rc >= 2 )); then
    echo "leak-check: FAILED — the !identity lines in $terms_file do not compile as one extended regex (grep rc=$rc); refusing to scan" >&2
    exit 1
  fi
fi

if [[ -n "${PFM_DEV_REPO_GIT_DIR:-}" || -n "${PFM_DEV_REPO_WORK_TREE:-}" ]]; then
  if [[ -z "${PFM_DEV_REPO_GIT_DIR:-}" || -z "${PFM_DEV_REPO_WORK_TREE:-}" ]]; then
    echo "leak-check: PFM_DEV_REPO_GIT_DIR and PFM_DEV_REPO_WORK_TREE must be set together" >&2
    exit 1
  fi
  repo_root="$PFM_DEV_REPO_WORK_TREE"
  repo_git() {
    git --git-dir="$PFM_DEV_REPO_GIT_DIR" --work-tree="$PFM_DEV_REPO_WORK_TREE" \
      -c safe.directory="$PFM_DEV_REPO_WORK_TREE" "$@"
  }
else
  repo_root="$(git rev-parse --show-toplevel)"
  repo_git() { git "$@"; }
fi
cd "$repo_root"

# Private policy inputs are self-excluded; required public licenses are justified below.
# leak-check.sh is NOT excluded: it scans itself.
terms_rel=""
case "$terms_file" in
  "$repo_root"/*) terms_rel="${terms_file#"$repo_root"/}" ;;
esac

# placeholder-map holds source-specific replacement values; leak-terms holds the
# private denylist. A configured in-repo denylist is the same private policy input.
# Licenses require public copyright attribution; exclude them, but always scan hooks.
diff_excludes=(
  ':(exclude)LICENSE'
  ':(exclude).opencode/LICENSE'
  ':(exclude)scripts/placeholder-map.tsv'
  ':(exclude)scripts/leak-terms.txt'
)
[[ -z "$terms_rel" ]] || diff_excludes+=(":(exclude,literal)$terms_rel")
for glob in ${ignore_paths[@]+"${ignore_paths[@]}"}; do
  diff_excludes+=(":(exclude,glob)$glob")
done
# Raster images are excluded by design: their compressed bytes hold no text a reader sees, and a
# short private term once matched by chance inside two WebP cards and failed one host's gate.
image_extensions=(webp png jpg jpeg gif ico avif)
for ext in "${image_extensions[@]}"; do
  diff_excludes+=(":(exclude,glob,icase)**/*.$ext")
done

is_excluded_path() {
  local p="$1" glob
  case "$p" in
    LICENSE|.opencode/LICENSE|scripts/placeholder-map.tsv|scripts/leak-terms.txt) return 0 ;;
  esac
  [[ -n "$terms_rel" && "$p" == "$terms_rel" ]] && return 0
  # Builtins alone, this runs once per scanned file. An extension matches in any case (ASCII only, LC_ALL=C),
  # the name judged without its trailing newlines.
  local ext name="$p" image=0
  while [[ "$name" == *$'\n' ]]; do name="${name%$'\n'}"; done
  shopt -s nocasematch
  for ext in "${image_extensions[@]}"; do
    [[ "$name" == *."$ext" ]] && image=1
  done
  shopt -u nocasematch
  (( image == 0 )) || return 0
  for glob in ${ignore_paths[@]+"${ignore_paths[@]}"}; do
    # shellcheck disable=SC2053 — the configured glob is matched as a pattern on purpose
    [[ "$p" == $glob ]] && return 0
  done
  return 1
}

# Reads a unified diff (-U0) on stdin, prints "LEAK {file}: {content}" for
# every match found in an ADDED line (starts with "+", not "+++"), tracking
# the current file from "+++ b/..." headers.
#
# Single-pass: the loop below only accumulates added lines + their file into
# arrays (no subprocess). Matching runs as ONE `grep -inE` over the whole
# accumulated stream, instead of forking grep once per added line — a diff
# with tens of thousands of added lines used to fork tens of thousands of
# grep processes and never return.
scan_diff_stream() {
  local file=""
  local line
  local -a files=()
  local -a contents=()

  # A `+++` line is a file header only between `diff --git` and the file's first `@@`: inside a hunk an
  # added line that itself starts with "++" reads "+++ …" too, and it is content to judge. A hunk's lines
  # all carry a one-character prefix, so `diff --git` and `@@` at column 0 are always headers.
  local in_hunk=0
  while IFS= read -r line; do
    if [[ "$line" == "diff --git "* ]]; then
      in_hunk=0
    elif [[ "$line" == "@@ "* ]]; then
      in_hunk=1
    elif (( ! in_hunk )) && [[ "$line" == "+++ /dev/null" ]]; then
      file=""
    elif (( ! in_hunk )) && [[ "$line" == "+++ b/"* ]]; then
      file="${line#+++ b/}"
    elif (( ! in_hunk )) && [[ "$line" == "+++"* ]]; then
      file="${line#+++ }"
    elif [[ "$line" == "+"* ]]; then
      contents+=("${line#+}")
      files+=("$file")
    fi
  done

  # This function is the last stage of a pipeline, so it runs in a subshell:
  # nothing it assigns survives to the parent. Coverage is therefore written
  # to $coverage_file (a file the parent already created) rather than handed
  # back through a variable — and it is written UNCONDITIONALLY, including
  # the zero-added-lines case, because that case is exactly the one a
  # coincidence detector would otherwise skip reporting on.
  local added_lines=${#contents[@]}
  # bash 3.2 — the macOS system bash a git hook's restricted PATH resolves to —
  # has no associative arrays, so the seen-set is a newline-delimited string.
  # git quotes any path containing a newline, so the delimiter stays unambiguous.
  local seen_files=$'\n'
  local distinct_files=0
  local unattributed=0
  local suppressed=0

  if (( added_lines > 0 )); then
    local f
    for f in "${files[@]}"; do
      # An added line with no `+++` header before it belongs to no file: the
      # diff stream was malformed (a format change, a truncated pipe). Counting
      # it as a file would report coverage of a file that does not exist, so it
      # is counted separately and named in the verdict.
      if [[ -z "$f" ]]; then
        unattributed=$((unattributed + 1))
        continue
      fi
      if [[ "$seen_files" != *$'\n'"$f"$'\n'* ]]; then
        seen_files+="$f"$'\n'
        distinct_files=$((distinct_files + 1))
      fi
    done

    local matches rc decoded hidden hrc
    # Decoded apart from the grep: in one pipeline a grep that finds nothing would hide a failed decoder.
    if decoded="$(printf '%s\n' "${contents[@]}" | unescape_text)"; then
      matches="$(clean_grep -niE "$PATTERN" <<<"$decoded")" && rc=0 || rc=$?
      # Plus the lines whose raw text holds a match inside an escape (hidden_hit), one entry a line, in order.
      if (( rc < 2 )); then
        hidden="$(printf '%s\n' "${contents[@]}" | clean_grep -niE "$ESCAPE_HEAD($PATTERN)")" && hrc=0 || hrc=$?
        if (( hrc >= 2 )); then
          rc=$hrc
        elif (( hrc == 0 )); then
          matches="$(printf '%s\n%s\n' "$matches" "$hidden" | sed '/^$/d' | sort -t: -k1,1n -u)" || rc=2
        fi
      fi
    else
      rc=2
    fi
    if (( rc >= 2 )); then
      local error_seen=$'\n'
      for f in "${files[@]}"; do
        if [[ "$error_seen" != *$'\n'"$f"$'\n'* ]]; then
          error_seen+="$f"$'\n'
          printf 'SCAN-ERROR %s: %s diff matcher failed (rc=%d) — refusing clean\n' "${f:-<unattributed>}" "$mode" "$rc" >&2
        fi
      done
      return 1
    fi
    if [[ -n "$matches" ]]; then
      # grep printed the decoded, cleaned line; the raw added line is judged and reported.
      local idx content
      while IFS=: read -r idx _; do
        content="${contents[idx-1]}"
        if line_is_real_hit "$content"; then
          printf 'LEAK %s: %s\n' "${files[idx-1]}" "$content"
        else
          rc=$?
          if (( rc >= 2 )); then
            printf 'SCAN-ERROR %s: matched line could not be judged (rc=%d) — refusing clean\n' "${files[idx-1]}" "$rc"
          else
            suppressed=$((suppressed + 1))
          fi
        fi
      done <<< "$matches"
    fi
  fi

  {
    printf 'added_lines=%d\n' "$added_lines"
    printf 'distinct_files=%d\n' "$distinct_files"
    printf 'term_count=%d\n' "${#terms[@]}"
    printf 'structural_patterns=%d\n' "$STRUCTURAL_COUNT"
    printf 'suppressed=%d\n' "$suppressed"
    printf 'unattributed=%d\n' "$unattributed"
  } > "$coverage_file"

  (( suppressed > 0 )) && printf 'leak-check: %d benign- or ignore-token line(s) suppressed by the documented allowlist and the configured ignore tokens\n' "$suppressed" >&2
  return 0
}

hits_file="$(mktemp)"
coverage_file="$(mktemp)"
commits_file="$(mktemp)"
# --files mode's derived scratch: the cleaned copies of NUL-bearing or undecodable files, and the judge's stages.
clean_dir="$coverage_file.clean"
stripped_file="$coverage_file.stripped"
normalized_file="$coverage_file.normalized"
lower_file="$coverage_file.lower"
real_file="$coverage_file.real"
hidden_file="$coverage_file.hidden"
trap 'rm -f "$hits_file" "$coverage_file" "$commits_file" "$stripped_file" "$normalized_file" "$lower_file" "$real_file" "$hidden_file"; rm -rf "$clean_dir"' EXIT

# drop_ignored: strip_tokens' ignore-token stage over every line of $stripped_file at once.
drop_ignored() {
  local tok
  local -a sed_args=()
  (( ${#ignore_tokens[@]} > 0 )) || return 0
  for tok in "${ignore_tokens[@]}"; do
    sed_args+=(-e "s#${tok}#<IGNORED>#g")
  done
  tr '[:upper:]' '[:lower:]' < "$stripped_file" > "$lower_file" && sed -E "${sed_args[@]}" "$lower_file" > "$stripped_file"
}

# judge_hidden: hidden_hit for every hidden_lines entry, its answer in hidden_rcs, in a fixed number of
# processes. A batch that fails is judged line by line, so one failure costs no other line its verdict.
hidden_rcs=()
judge_hidden() {
  local rc=2 line lnum i
  local -a found=() stripped=()
  if printf '%s \n' "${hidden_lines[@]}" | benign_strip > "$stripped_file" && drop_ignored \
    && utf8_clean < "$stripped_file" > "$hidden_file"; then
    match_grep -niE "$ESCAPE_HEAD($PATTERN)" "$hidden_file" > "$real_file" && rc=0 || rc=$?
  fi
  hidden_rcs=()
  if (( rc >= 2 )); then
    for line in "${hidden_lines[@]}"; do
      hidden_hit "$line" "$PATTERN" && rc=0 || rc=$?
      hidden_rcs+=("$rc")
    done
    return 0
  fi
  while IFS=: read -r lnum line; do
    found[lnum]=1
  done < "$real_file"
  while IFS= read -r line; do
    stripped+=("$line")
  done < "$stripped_file"
  for (( i=0; i<${#hidden_lines[@]}; i++ )); do
    line="${stripped[i]-}"
    if [[ -n "${found[i+1]:-}" ]]; then
      hidden_rcs+=(0)
    elif [[ "$line" == *'<BENIGN>'* || "$line" == *'<benign>'* || "$line" == *'<IGNORED>'* ]]; then
      hidden_rcs+=(3)
    else
      hidden_rcs+=(1)
    fi
  done
}

# hit_source <grepped path> <lnum> <grepped line>: sets hit_file and hit_content to the scanned file and its
# hit line. A copy's line is read back raw from the file it came from, each NUL marked as mark_nul marks it;
# grep lists a file's hits together, so the last file read is kept: a file holding a NUL from the marked copy
# the cleaning pass wrote, any other from itself. If that read fails, the copy's line is reported — a hit is
# never lost to its display.
raw_file=""
raw_lines=()
hit_source() {
  local raw src
  hit_file="$1"
  hit_content="$3"
  [[ "$1" == "$clean_dir/"* ]] || return 0
  raw="${1#"$clean_dir"/}"
  hit_file="${regular[${raw%.raw}]}"
  if [[ "$raw_file" != "$hit_file" ]]; then
    raw_file="$hit_file"
    raw_lines=()
    src="$clean_dir/${raw%.raw}.marked"
    [[ -f "$src" ]] || src="$hit_file"
    while IFS= read -r raw || [[ -n "$raw" ]]; do
      raw_lines+=("$raw")
    done < "$src" || true
  fi
  [[ -z "${raw_lines[$2-1]+set}" ]] || hit_content="${raw_lines[$2-1]}"
  return 0
}

range_diff_stream() {
  local old_type commit count=0 empty_tree remote_list known remote_name
  local ref_list ref object nested_remote revisions
  if ! old_type="$(repo_git cat-file -t "$range_old")"; then
    echo "leak-check: FAILED — cannot classify range base $range_old; commit enumeration did not run" >&2
    return 1
  fi
  # Commit enumeration walks commits: a tip that is a tree or a blob has none, and would read as an
  # empty push. Refuse it by name.
  if ! repo_git cat-file -e "${range_new}^{commit}" 2> /dev/null; then
    echo "leak-check: FAILED — range tip $range_new does not resolve to a commit (a tree or blob ref has no commits to enumerate); refusing to report clean" >&2
    return 1
  fi
  case "$old_type" in
    tree)
      empty_tree="$(repo_git hash-object -t tree /dev/null)" || return 1
      if [[ "$range_old" != "$empty_tree" ]]; then
        echo 'leak-check: FAILED — a tree range base must be the empty-tree new-ref sentinel' >&2
        return 1
      fi
      # A new ref pushed to a configured remote: every commit that remote does not hold; what it holds
      # was judged by the push that published it, and another remote's refs prove nothing about this
      # target. A target git does not know by name (a URL pushed to directly, or no --remote at all)
      # has no provably pre-scanned refs: every reachable commit is scanned, no remote excluded.
      known=""
      if [[ -n "$range_remote" ]]; then
        if ! remote_list="$(repo_git remote)"; then
          echo "leak-check: FAILED — cannot list the configured remotes to exclude those $range_remote holds" >&2
          return 1
        fi
        while IFS= read -r remote_name; do
          [[ "$remote_name" == "$range_remote" ]] && known=1
        done <<< "$remote_list"
      fi
      if [[ -n "$known" ]]; then
        if ! ref_list="$(repo_git for-each-ref --format='%(objectname) %(refname)' refs/remotes/)"; then
          echo "leak-check: FAILED — cannot list remote-tracking refs for $range_remote; commit enumeration did not run" >&2
          return 1
        fi
        revisions="$range_new"
        while read -r object ref; do
          [[ "$ref" == "refs/remotes/$range_remote/"* ]] || continue
          # Git's --remotes glob crosses slashes. A configured remote beneath this target owns
          # its own namespace; ambiguous branch names there are scanned conservatively too.
          nested_remote=""
          while IFS= read -r remote_name; do
            if [[ "$remote_name" == "$range_remote/"* && "$ref" == "refs/remotes/$remote_name/"* ]]; then
              nested_remote=1
              break
            fi
          done <<< "$remote_list"
          [[ -n "$nested_remote" ]] || revisions+=$'\n^'"$object"
        done <<< "$ref_list"
        repo_git rev-list --stdin <<< "$revisions" > "$commits_file" || known=failed
      else
        repo_git rev-list "$range_new" > "$commits_file" || known=failed
      fi
      if [[ "$known" == failed ]]; then
        echo "leak-check: FAILED — cannot enumerate commits reachable from $range_new that the push target does not hold" >&2
        return 1
      fi
      ;;
    commit|tag)
      if ! repo_git rev-list "$range_new" "^$range_old" > "$commits_file"; then
        echo "leak-check: FAILED — cannot enumerate newly reachable commits in $range_old..$range_new" >&2
        return 1
      fi
      ;;
    *)
      echo "leak-check: FAILED — unsupported range base type $old_type; commit enumeration did not run" >&2
      return 1
      ;;
  esac
  while IFS= read -r commit; do
    [[ -n "$commit" ]] || continue
    count=$((count + 1))
    # -m examines additions against EVERY merge parent; --root includes root commits.
    if ! repo_git diff-tree --root -m --no-commit-id -r --text -U0 --no-color "$commit" -- . "${diff_excludes[@]}"; then
      echo "leak-check: FAILED — cannot scan diff for reachable commit $commit" >&2
      return 1
    fi
  done < "$commits_file"
  printf 'leak-check: commit enumeration completed — %d newly reachable commit(s), merges included\n' "$count" >&2
}

# scan_commit_metadata: every commit in $commits_file, beyond its diff. A diff carries only what a commit
# changed; who wrote it and what its message says reach the remote too, so a commit made under a private
# address once passed a clean diff scan. Each author and committer address must match one `!identity` regex
# of the terms file (the addresses the owner publishes commits under), whole and case-insensitively; with no
# `!identity` line the push is refused, never waved through. Each message line is judged against the
# private terms, benign and ignore tokens applied as in line_is_real_hit; the structural patterns stay out, as they
# match every gmail identity's own trailers. Prints one `LEAK commit {sha12}: …` per hit; rc 1 when a
# commit could not be read or judged, or no `!identity` is configured, never a pass.
scan_commit_metadata() {
  local commit meta line judged rc n count=0
  (( structural_only )) && return 0
  if (( ${#identities[@]} == 0 )); then
    echo "leak-check: FAILED — no '!identity <address regex>' line in $terms_file names the addresses commits may be published under; refusing to push commit identities unjudged" >&2
    return 1
  fi
  while IFS= read -r commit; do
    [[ -n "$commit" ]] || continue
    count=$((count + 1))
    if ! meta="$(repo_git log -1 --no-show-signature --format='author %an <%ae>%n%ae%ncommitter %cn <%ce>%n%ce%n%B' "$commit" | mark_nul)"; then
      echo "leak-check: FAILED — cannot read the author, committer and message of $commit" >&2
      return 1
    fi
    n=0
    while IFS= read -r line; do
      n=$((n + 1))
      case "$n" in
        1|3) judged="$line"; continue ;;
        2|4)
          match_grep -qixE "($identities_alt)" <<<"$line" && rc=0 || rc=$?
          (( rc == 0 )) && continue
          if (( rc != 1 )); then
            echo "leak-check: FAILED — the address $line of $commit could not be judged (rc=$rc)" >&2
            return 1
          fi
          printf 'LEAK commit %s: %s — no !identity line names this address\n' "${commit:0:12}" "$judged"
          continue
          ;;
      esac
      judged="$(printf '%s ' "$line" | unescape_text | strip_tokens)" || return 1
      clean_grep -qiE "($terms_alt)" <<<"$judged" && rc=0 || rc=$?
      if (( rc == 1 )); then
        hidden_hit "$line" "($terms_alt)" && rc=0 || rc=$?
        (( rc != 1 && rc != 3 )) || continue
      fi
      if (( rc != 0 )); then
        echo "leak-check: FAILED — a message line of $commit could not be judged (rc=$rc)" >&2
        return 1
      fi
      printf 'LEAK commit %s: %s\n' "${commit:0:12}" "$line"
    done <<<"$meta"
  done < "$commits_file"
  printf 'leak-check: commit metadata judged — author and committer of %d commit(s) against %d !identity address(es), messages against %d private term(s)\n' "$count" "${#identities[@]}" "${#terms[@]}" >&2
}

case "$mode" in
  staged)
    repo_git diff --cached --text -U0 --no-color -- . "${diff_excludes[@]}" \
      | mark_nul | scan_diff_stream > "$hits_file"
    ;;
  range)
    if ! range_diff_stream | mark_nul | scan_diff_stream > "$hits_file"; then
      echo 'leak-check: FAILED — reachable-commit scan failed; refusing to report clean' >&2
      exit 1
    fi
    if ! scan_commit_metadata >> "$hits_file"; then
      cat "$hits_file"
      echo 'leak-check: FAILED — commit metadata scan failed; refusing to report clean' >&2
      exit 1
    fi
    ;;
  files)
    : > "$hits_file"
    # Three outcomes per named path, and they are NOT interchangeable:
    #   scanned  — examined, verdict earned
    #   excluded — deliberately not examined (the data files that hold real private
    #              values by design); a list of only these is legitimately clean
    #   skipped  — named but not a regular file: examined by nothing. Normal for a
    #              deleted path in a changed-file list, but never counted as clean.
    # A run whose only non-excluded paths were all skipped examined NOTHING and always
    # fails: "we scanned 40 files and found no leak" and "we scanned zero files" must
    # not print the same word. A caller whose shell folded its file list into one
    # argument (zsh does not word-split an unquoted variable) lands exactly there.
    scanned=0
    skipped=0
    excluded=0
    suppressed=0
    regular=()
    for f in "${files[@]}"; do
      if is_excluded_path "$f"; then
        excluded=$((excluded + 1))
        continue
      fi
      if [[ -f "$f" ]]; then
        scanned=$((scanned + 1))
        regular+=("$f")
      else
        skipped=$((skipped + 1))
        printf 'NOT-SCANNED %s: not a regular file (deleted or misnamed) — examined by nothing, counted as clean by nothing\n' "$f" >&2
      fi
    done
    if (( ${#regular[@]} > 0 )); then
      # A file holding escapes, a NUL or an undecodable byte is grepped as its decoded, cleaned copy,
      # $clean_dir/{index}, in its own place in the list (see unescape_text and utf8_clean); a hit in a copy is
      # reported with the raw line read back from the file.
      grep_paths=("${regular[@]}")
      # The raw text of each decoded file, matched only inside escapes (hidden_hit).
      raw_paths=()
      mkdir "$clean_dir"
      if cleaned="$(perl -e '
        my $dir = shift;
        for my $i (0 .. $#ARGV) {
          my $in;
          # An unreadable file keeps its own path: the grep below fails on it and names it.
          unless (open($in, "<:raw", $ARGV[$i])) { warn "leak-check: cannot read $ARGV[$i] to clean it: $!\n"; next }
          local $/;
          $_ = <$in>;
          close $in;
          next unless defined $_;
          my $raw = $_;
          my $decoded = '"$UNESCAPE"';
          my $cleaned = '"$UTF8_CLEAN"';
          next unless $decoded || $cleaned;
          my @copies = ([$i, $_]);
          # hit_source reads a NUL-bearing file from this copy, its NULs marked as mark_nul marks them.
          if (index($raw, "\0") >= 0) {
            local $_ = $raw;
            '"$MARK_NUL"';
            push @copies, ["$i.marked", $_];
          }
          if ($decoded) {
            local $_ = $raw;
            '"$UTF8_CLEAN"';
            push @copies, ["$i.raw", $_];
          }
          for (@copies) {
            my ($name, $text) = @$_;
            open(my $out, ">:raw", "$dir/$name") or die "leak-check: cannot write $dir/$name: $!\n";
            print {$out} $text or die "leak-check: cannot write $dir/$name: $!\n";
            close $out or die "leak-check: cannot write $dir/$name: $!\n";
            print "$name\n";
          }
        }' "$clean_dir" "${regular[@]}")"; then
        while IFS= read -r i; do
          case "$i" in
            '' | *.marked) ;;
            *.raw) raw_paths+=("$clean_dir/$i") ;;
            *) grep_paths[i]="$clean_dir/$i" ;;
          esac
        done <<< "$cleaned"
        rc=0
      else
        rc=$?
        for f in "${regular[@]}"; do
          printf 'SCAN-ERROR %s: leak-check could NOT clean the scanned files to well-formed UTF-8 (perl rc=%d) — treated as FAILURE, never as clean\n' "$f" "$rc" >> "$hits_file"
        done
      fi
    fi
    if (( ${#regular[@]} > 0 && rc == 0 )); then
      match_grep -niEH --null -e "$PATTERN" -- "${grep_paths[@]}" > "$coverage_file" 2>/dev/null && rc=0 || rc=$?
      if (( rc < 2 && ${#raw_paths[@]} > 0 )); then
        match_grep -niEH --null -e "$ESCAPE_HEAD($PATTERN)" -- "${raw_paths[@]}" >> "$coverage_file" 2>/dev/null && hrc=0 || hrc=$?
        (( hrc < 2 )) || rc=$hrc
      fi
      if (( rc >= 2 )); then
        for (( i=0; i<${#regular[@]}; i++ )); do
          f="${regular[i]}"
          matches="$(match_grep -niE -e "$PATTERN" -- "${grep_paths[i]}")" && rc=0 || rc=$?
          if (( rc < 2 )) && [[ -f "$clean_dir/$i.raw" ]]; then
            hidden="$(match_grep -niE -e "$ESCAPE_HEAD($PATTERN)" -- "$clean_dir/$i.raw")" && hrc=0 || hrc=$?
            if (( hrc >= 2 )); then
              rc=$hrc
            elif (( hrc == 0 )); then
              matches="$(printf '%s\n%s\n' "$matches" "$hidden" | sed '/^$/d' | sort -t: -k1,1n -u)" || rc=2
            fi
          fi
          if (( rc >= 2 )); then
            printf 'SCAN-ERROR %s: leak-check could NOT read this file (grep rc=%d) — treated as FAILURE, never as clean\n' "$f" "$rc" >> "$hits_file"
          elif [[ -n "$matches" ]]; then
            while IFS=: read -r lnum content; do
              hit_source "${grep_paths[i]}" "$lnum" "$content"
              if line_is_real_hit "$hit_content"; then
                printf 'LEAK %s: %s\n' "$f" "$hit_content" >> "$hits_file"
              else
                rc=$?
                if (( rc >= 2 )); then
                  printf 'SCAN-ERROR %s: matched line could not be judged (rc=%d) — refusing clean\n' "$f" "$rc" >> "$hits_file"
                else
                  suppressed=$((suppressed + 1))
                fi
              fi
            done <<< "$matches"
          fi
        done
      else
        matched_files=()
        matched_contents=()
        # A line both greps matched is taken once.
        seen_hits=$'\n'
        while IFS= read -r -d '' f && IFS=: read -r lnum content; do
          if [[ "$f" == "$clean_dir/"* ]]; then
            [[ "$seen_hits" != *$'\n'"${f%.raw}:$lnum"$'\n'* ]] || continue
            seen_hits+="${f%.raw}:$lnum"$'\n'
          fi
          hit_source "$f" "$lnum" "$content"
          matched_files+=("$hit_file")
          matched_contents+=("$hit_content")
        done < "$coverage_file"
        if (( ${#matched_files[@]} > 0 )); then
          # Apply line_is_real_hit's decoding and substitutions to the candidate lines together; forking its
          # pipeline per line dominates a whole-tree scan. Only a line holding a backslash is also read raw.
          if ! printf '%s \n' "${matched_contents[@]}" | unescape_text | benign_strip > "$stripped_file"; then
            echo "leak-check: FAILED — could NOT decode and strip the matched lines; refusing to report clean" >&2
            exit 1
          fi
          drop_ignored
          utf8_clean < "$stripped_file" > "$normalized_file" \
            && match_grep -niE "$PATTERN" "$normalized_file" > "$real_file" && rc=0 || rc=$?
          if (( rc >= 2 )); then
            # The matched lines could not be judged: name every source file they came from,
            # once each, never the temp file the judge read. First-seen order, same
            # newline-delimited seen-string as scan_diff_stream (bash 3.2 has no associative arrays).
            judge_seen=$'\n'
            for f in "${matched_files[@]}"; do
              if [[ "$judge_seen" != *$'\n'"$f"$'\n'* ]]; then
                judge_seen+="$f"$'\n'
                printf "SCAN-ERROR %s: leak-check could NOT judge this file's matched lines (judge rc=%d) — treated as FAILURE, never as clean\n" "$f" "$rc" >> "$hits_file"
              fi
            done
          else
            real_indices=()
            while IFS=: read -r lnum content; do
              real_indices[lnum]=1
            done < "$real_file"
            normalized_lines=()
            while IFS= read -r line; do
              normalized_lines+=("$line")
            done < "$normalized_file"
            # A line the judge dropped is read raw, for a term starting inside an escape.
            hidden_lines=()
            for (( i=0; i<${#matched_files[@]}; i++ )); do
              [[ -n "${real_indices[i+1]:-}" || "${matched_contents[i]}" != *\\* ]] || hidden_lines+=("${matched_contents[i]}")
            done
            (( ${#hidden_lines[@]} == 0 )) || judge_hidden
            escaped=0
            for (( i=0; i<${#matched_files[@]}; i++ )); do
              hrc=1
              if [[ -z "${real_indices[i+1]:-}" && "${matched_contents[i]}" == *\\* ]]; then
                hrc="${hidden_rcs[escaped]}"
                escaped=$((escaped + 1))
              fi
              if [[ -n "${real_indices[i+1]:-}" ]]; then
                printf 'LEAK %s: %s\n' "${matched_files[i]}" "${matched_contents[i]}" >> "$hits_file"
              elif (( hrc == 0 )); then
                printf 'LEAK %s: %s\n' "${matched_files[i]}" "${matched_contents[i]}" >> "$hits_file"
              elif (( hrc == 3 )) || [[ "${normalized_lines[i]}" == *'<BENIGN>'* || "${normalized_lines[i]}" == *'<benign>'* || "${normalized_lines[i]}" == *'<IGNORED>'* ]]; then
                suppressed=$((suppressed + 1))
              else
                # Nothing was removed from the line, yet the judge no longer matches it: never judged.
                printf 'SCAN-ERROR %s: matched line lost its match with nothing removed from it (the matcher disagrees with itself) — refusing clean\n' "${matched_files[i]}" >> "$hits_file"
              fi
            done
          fi
        fi
      fi
    fi
    if (( scanned == 0 && skipped > 0 )); then
      printf 'SCAN-ERROR: --files named %d path(s), %d excluded by design, and every one of the remaining %d was NOT a regular file — nothing was examined, refusing to report clean\n' \
        "${#files[@]}" "$excluded" "$skipped" >> "$hits_file"
    fi
    printf 'leak-check: scanned %d file(s) (%d excluded by design, %d not a regular file) against %d private term(s) + %d structural pattern(s); %d benign-token line(s) suppressed\n' \
      "$scanned" "$excluded" "$skipped" "${#terms[@]}" "$STRUCTURAL_COUNT" "$suppressed" >&2
    ;;
esac

n="$(wc -l < "$hits_file" | tr -d ' ')"

if [[ "$n" -gt 0 ]]; then
  cat "$hits_file"
  echo "leak-check: FAILED — ${n} leak line(s)" >&2
  exit 1
fi

if [[ "$mode" == "staged" || "$mode" == "range" ]]; then
  # scan_diff_stream ran in a subshell (last stage of the diff pipeline) and
  # left its coverage in $coverage_file — a "clean" verdict here must name
  # what it scanned, and if that file is missing or unparseable this is a
  # FAILURE, never a silent default of 0 reported as clean.
  if [[ ! -s "$coverage_file" ]]; then
    echo "leak-check: FAILED — the scan's own coverage could not be read (${mode} coverage file is missing or empty); refusing to report clean" >&2
    exit 1
  fi

  added_lines=""
  distinct_files=""
  term_count=""
  structural_patterns=""
  suppressed=""
  unattributed=""
  while IFS='=' read -r key value; do
    case "$key" in
      added_lines) added_lines="$value" ;;
      distinct_files) distinct_files="$value" ;;
      term_count) term_count="$value" ;;
      structural_patterns) structural_patterns="$value" ;;
      suppressed) suppressed="$value" ;;
      unattributed) unattributed="$value" ;;
    esac
  done < "$coverage_file"

  if [[ -z "$added_lines" || -z "$distinct_files" || -z "$term_count" || -z "$structural_patterns" || -z "$suppressed" || -z "$unattributed" ]]; then
    echo "leak-check: FAILED — the scan's own coverage could not be read (${mode} coverage file is unparseable); refusing to report clean" >&2
    exit 1
  fi

  if [[ "$added_lines" -eq 0 ]]; then
    echo "leak-check: NOTHING TO SCAN — the ${mode} diff contained no added lines; nothing could leak and no verdict was earned"
    exit 0
  fi

  verdict="leak-check: clean — ${added_lines} added line(s) across ${distinct_files} file(s) scanned against ${term_count} private term(s) + ${structural_patterns} structural pattern(s); ${suppressed} benign-token line(s) suppressed"
  (( unattributed > 0 )) && verdict+=" — WARNING: ${unattributed} added line(s) carried no file header and are attributed to no file; the diff stream was malformed"
  echo "$verdict"
  exit 0
fi

echo "leak-check: clean"
exit 0
