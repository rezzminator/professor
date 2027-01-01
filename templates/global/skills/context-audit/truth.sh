#!/usr/bin/env bash
# Checks one orientation file (CLAUDE.md, AGENTS.md) against the tree: bash truth.sh {orientation file}
# A backticked token holding a `/` is a path that must exist from the file's directory or the repository
# root, unless it holds a placeholder character, a URL or a `~` or `/` prefix. Every line opens with its
# kind (ERROR, MISSING, ABSOLUTE, UNCOVERED, OVER, PATH-RULE, ADVISORY, CODEX); the last is the summary.
f=${1:?usage: <orientation file>}
[ -r "$f" ] || { echo "ERROR: cannot read $f"; exit 2; }
d=$(cd "$(dirname "$f")" && pwd -P) || { echo "ERROR: cannot enter the directory of $f"; exit 2; }
r=$(git -C "$d" rev-parse --show-toplevel 2>/dev/null) || { echo "ERROR: $f is not inside a git repo"; exit 2; }
r=$(cd "$r" && pwd -P)
ps=$(grep -o '`[^` ]*/[^` ]*`' "$f" | tr -d '`' | grep -v -e '[{}$*<>|…]' -e '://' -e '^~' -e '^/' | sort -u)
[ -n "$ps" ] || echo "ERROR: no path extracted from $f — path truth not checked"
printf '%s\n' "$ps" | while IFS= read -r p; do [ -z "$p" ] || [ -e "$d/$p" ] || [ -e "$r/$p" ] || echo "MISSING: $p"; done
grep -nE '/(Users|home)/[A-Za-z0-9_.-]' "$f" | sed 's/^/ABSOLUTE: /'
v=$(awk '/^# Vocabulary/{on=1;next} /^# /{on=0} on' "$f")
if [ -z "$v" ]; then echo "ERROR: no '# Vocabulary' section in $f — closed world not checked"
else (cd "$d" && git ls-files) | cut -d/ -f1 -s | sort -u | while IFS= read -r t; do printf '%s\n' "$v" | grep -qF "\`$t/" || echo "UNCOVERED: $t/"; done; fi
b=$(wc -c < "$f" | tr -d ' ')
[ "$b" -le 24000 ] || echo "OVER: $f is $b bytes > 24000 — Antigravity truncates it"
ds=(); s=$d; while :; do ds=("$s" "${ds[@]}"); { [ "$s" = "$r" ] || [ "$s" = / ]; } && break; s=$(dirname "$s"); done
g=${CODEX_HOME:-$HOME/.codex}; fb=
for c in "$r/.codex/config.toml" "$g/config.toml"; do
  [ -f "$c" ] || continue
  [ -r "$c" ] || { echo "ERROR: cannot read $c — project_doc_fallback_filenames unknown, chain may be undercounted"; continue; }
  k=$(awk '/^\[/{exit} /^[[:space:]]*project_doc_fallback_filenames[[:space:]]*=/{on=1} on{print; if (/\]/) exit}' "$c")
  [ -n "$k" ] && { fb=$(printf '%s\n' "$k" | grep -oE "\"[^\"]*\"|'[^']*'" | tr -d "\"'"); break; }
done
ns=(AGENTS.override.md AGENTS.md); while IFS= read -r n; do [ -n "$n" ] && ns+=("$n"); done <<< "$fb"
tot=0; nf=0
for s in "${ds[@]}"; do
  m=; for n in "${ns[@]}"; do [ -f "$s/$n" ] && { m=$s/$n; break; }; done
  [ -n "$m" ] || continue
  [ -r "$m" ] || { echo "ERROR: cannot read $m — Codex chain total undercounted"; continue; }
  grep -q '[^[:space:]]' "$m" || continue
  mb=$(wc -c < "$m" | tr -d ' ')
  [ "$m" -ef "$f" ] || [ "$mb" -le 24000 ] || echo "OVER: ${m#"$r"/} is $mb bytes > 24000 — Antigravity truncates it"
  [ "$tot" -lt 32768 ] && [ $((tot + mb)) -gt 32768 ] && echo "OVER: Codex chain passes 32768 bytes in ${m#"$r"/} — Codex stops reading at its line $(( $(head -c $((32768 - tot)) "$m" | wc -l) + 1 ))"
  tot=$((tot + mb)); nf=$((nf + 1))
done
if [ "$nf" -eq 0 ]; then
  if [ -d "$r/.codex" ]; then echo "ERROR: $r mirrors to Codex (.codex/) but no Codex project doc (${ns[*]}) lies between it and $d — build the mirror; chain not measured"
  else echo "CODEX: no Codex project doc (${ns[*]}) from the git root to $d — chain not measured"; fi
else (cd "$r" && git ls-files -co --exclude-standard -- '.claude/rules/*.md' '*/.claude/rules/*.md') | sed 's/^/PATH-RULE: /'; fi
gm=; for n in AGENTS.override.md AGENTS.md; do [ -f "$g/$n" ] && { gm=$g/$n; break; }; done
gb=0; [ -n "$gm" ] && gb=$(wc -c < "$gm" | tr -d ' ')
sg=$(awk '/^# /{on=/^# Rules/; n=0; next} on && /^## /{n++; next} on && n == 1 && /^- /{c++} END{print c+0}' "$f")
awk '/^# /{on=/^# Rules/; n=0; next} on && /^## /{n++; next} on && n == 1 && /^- / && !/· guard `/{print NR}' "$f" | while IFS= read -r ln; do printf 'ADVISORY: line %s has no guard: %.70s\n' "$ln" "$(sed -n "${ln}p" "$f")"; done
echo "checked $(printf '%s\n' "$ps" | grep -c .) paths · $(wc -l < "$f" | tr -d ' ') lines · $b bytes · Codex chain $tot/32768 bytes in $nf files, global ${gm:+${gm/#$HOME/\~} }$gb bytes outside it · sacred rules $sg"
