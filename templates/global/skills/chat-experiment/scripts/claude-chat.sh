#!/usr/bin/env bash
# Drives one interactive Claude Code chat for an experiment run: the real binary under its own tmux server, each
# turn awaited by the hook marks its settings install, stopped down to zero processes holding the run dir.
# Usage:
#   claude-chat.sh start <run-dir> [-- <extra claude args…>]
#   claude-chat.sh say <run-dir> <text> [timeout-s, default 1500]
#   claude-chat.sh stop <run-dir>
# Env: CHAT_EXPERIMENT_CLAUDE_BIN (the binary; default the newest ~/.local/share/claude/versions/{v}),
#   CHAT_EXPERIMENT_SETTINGS (a JSON object merged into the run's --settings), CHAT_EXPERIMENT_ENV (KEY=VALUE
#   lines added to the chat's environment), CLAUDE_CONFIG_DIR (the seat, passed through when set).
# Files in <run-dir>: ws/ (the chat's cwd), settings.json, launch.sh, marks.jsonl (one hook stdin JSON per line),
#   run.json (socket, session, binary, version, started), pane-fail.txt (the screen at a failure).
# Exit: 0 done; 1 failure, named on stderr with the pane capture's path; 2 usage; 3 the chat is gone (say);
#   5 the turn timed out (say). Broken itself, it fails loudly: every failure path prints what broke, none exits 0.
set -euo pipefail

usage() { sed -n '4,7p' "$0" >&2; exit 2; }
die() { echo "claude-chat: $*" >&2; exit 1; }

for tool in tmux python3 git ps awk; do
  command -v "$tool" >/dev/null || die "$tool is not on PATH"
done

cmd=${1:-}
dir=${2:-}
[ -n "$cmd" ] && [ -n "$dir" ] || usage
case $dir in /*) ;; *) die "run-dir must be absolute: $dir" ;; esac
dir=${dir%/}
shift 2

sock='' sid=''
alive() { tmux -L "$sock" has-session -t chat 2>/dev/null; }
pane() { tmux -L "$sock" capture-pane -p -t chat 2>/dev/null || true; }
# Whether the screen text <pane> shows a dialog whose cursor sits on "1. Yes", which Enter would accept.
dialog_in() { grep -qE '❯ *1\. Yes' <<<"$1"; }
fail() {
  pane > "$dir/pane-fail.txt"
  echo "claude-chat: $1; pane in $dir/pane-fail.txt" >&2
  exit "${2:-1}"
}
load_run() {
  [ -f "$dir/run.json" ] || die "no run.json in $dir: start was never run there"
  sock=$(sed -n 's/.*"socket": *"\([^"]*\)".*/\1/p' "$dir/run.json")
  sid=$(sed -n 's/.*"session": *"\([^"]*\)".*/\1/p' "$dir/run.json")
  [ -n "$sock" ] && [ -n "$sid" ] || die "$dir/run.json names no socket or session"
}
# Line count of marks.jsonl, and the first line past <after> carrying hook event <event> (empty when none).
marks_n() { awk 'END { print NR }' "$dir/marks.jsonl"; }
mark_after() {
  E=$2 awk -v n="$1" 'NR > n && $0 ~ ("\"hook_event_name\": *\"" ENVIRON["E"] "\"") { print NR; exit }' "$dir/marks.jsonl"
}

resolve_bin() {
  local bin=${CHAT_EXPERIMENT_CLAUDE_BIN:-} vdir=$HOME/.local/share/claude/versions v
  if [ -z "$bin" ]; then
    v=$(for p in "$vdir"/*; do n=${p##*/}; [[ $n =~ ^[0-9]+(\.[0-9]+)*$ ]] && printf '%s\n' "$n"; done |
      sort -t. -k1,1n -k2,2n -k3,3n | tail -1)
    [ -n "$v" ] || die "no Claude Code version under $vdir: set CHAT_EXPERIMENT_CLAUDE_BIN"
    bin=$vdir/$v
  fi
  [ -f "$bin" ] && [ -x "$bin" ] || die "$bin is not an executable file"
  printf '%s\n' "$bin"
}

new_uuid() {
  { uuidgen 2>/dev/null || python3 -I -c 'import uuid; print(uuid.uuid4())'; } | tr '[:upper:]' '[:lower:]'
}

cmd_start() {
  local extra=() bin version
  if [ $# -gt 0 ]; then
    [ "$1" = "--" ] || usage
    shift
    extra=("$@")
  fi
  [ ! -e "$dir/run.json" ] || die "$dir already holds a run (run.json): stop it or pick a new run dir"
  mkdir -p "$dir/ws"
  git -C "$dir/ws" init -q
  bin=$(resolve_bin)
  version=$("$bin" --version | sed -n 's/^\([0-9][0-9.]*\).*/\1/p')
  [ -n "$version" ] || die "$bin --version printed no version"
  sid=$(new_uuid)
  sock=chat-exp-${sid:0:8}
  : > "$dir/marks.jsonl"
  # The run's settings: the caller's JSON plus a UserPromptSubmit and a Stop hook, each appending its stdin as one line.
  python3 -I - "$dir" <<'PY'
import json, os, shlex, sys
d = sys.argv[1]
raw = os.environ.get("CHAT_EXPERIMENT_SETTINGS", "").strip()
try:
    s = json.loads(raw) if raw else {}
except ValueError as e:
    sys.exit(f"claude-chat: CHAT_EXPERIMENT_SETTINGS is not JSON: {e}")
if not isinstance(s, dict):
    sys.exit("claude-chat: CHAT_EXPERIMENT_SETTINGS must be a JSON object")
mark = "{ tr -d '\\n'; echo; } >> " + shlex.quote(os.path.join(d, "marks.jsonl"))
hooks = s.setdefault("hooks", {})
for event in ("UserPromptSubmit", "Stop"):
    hooks.setdefault(event, []).append({"hooks": [{"type": "command", "command": mark}]})
with open(os.path.join(d, "settings.json"), "w") as f:
    json.dump(s, f, indent=2)
    f.write("\n")
PY
  # The environment is built from nothing but the allowlist; TERM is the pane's own, read when launch.sh runs.
  {
    echo '#!/usr/bin/env bash'
    printf 'cd %q || exit 1\n' "$dir/ws"
    # shellcheck disable=SC2016 # $TERM expands when launch.sh runs inside the pane
    printf 'exec env -i HOME=%q PATH=%q USER=%q SHELL=%q TERM="$TERM" LANG=%q' \
      "$HOME" "$PATH" "${USER:-$(id -un)}" "${SHELL:-/bin/bash}" "${LANG:-C.UTF-8}"
    printf ' CLAUDE_CODE_DISABLE_AUTO_MEMORY=1 DISABLE_AUTOUPDATER=1'
    [ -z "${CLAUDE_CONFIG_DIR:-}" ] || printf ' CLAUDE_CONFIG_DIR=%q' "$CLAUDE_CONFIG_DIR"
    while IFS= read -r pair; do
      [ -z "$pair" ] || printf ' %q' "$pair"
    done <<<"${CHAT_EXPERIMENT_ENV:-}"
    printf ' %q' "$bin" --session-id "$sid" --settings "$dir/settings.json" ${extra[@]+"${extra[@]}"}
    echo
  } > "$dir/launch.sh"
  chmod +x "$dir/launch.sh"
  python3 -I -c 'import json, sys; k = ("socket", "session", "binary", "version", "started", "args")
v = sys.argv[2:7] + [sys.argv[7:]]
open(sys.argv[1], "w").write(json.dumps(dict(zip(k, v))) + "\n")' \
    "$dir/run.json" "$sock" "$sid" "$bin" "$version" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" ${extra[@]+"${extra[@]}"}

  tmux -L "$sock" new-session -d -s chat -x 200 -y 50 "$dir/launch.sh"
  # Startup: the trust dialog is answered "Yes, I trust this folder" or, in a git repository, "Yes, I trust this
  # repository", wherever its cursor opens; ready is the composer's prompt on two polls in a row with no dialog left.
  local deadline=$((SECONDS + 120)) seen=0 p
  while :; do
    if ! alive; then
      echo "claude-chat: the chat exited during startup; launch line in $dir/launch.sh" >&2
      exit 1
    fi
    p=$(pane)
    if grep -qE 'trust this (folder|repository)' <<<"$p"; then
      if grep -q '❯.*Yes, I trust' <<<"$p"; then tmux -L "$sock" send-keys -t chat Enter; else tmux -L "$sock" send-keys -t chat Down; fi
      seen=0
    elif grep -q '❯' <<<"$p" && ! dialog_in "$p"; then
      seen=$((seen + 1))
      [ "$seen" -lt 2 ] || break
    else
      seen=0
    fi
    [ $SECONDS -lt $deadline ] || { pane > "$dir/pane-fail.txt"; (cmd_stop) >/dev/null 2>&1 || true; die "the chat never showed its prompt within 120s; pane in $dir/pane-fail.txt, chat stopped"; }
    sleep 1
  done
  echo "started: session $sid, claude $version, socket $sock"
}

# A dialog on screen fails the say before its next key: Enter on an empty composer accepts the dialog.
# Still open: a dialog raised in the milliseconds after the look is answered by a re-sent Enter or a lone digit.
refuse_dialog() { if dialog_in "$(pane)"; then fail "a permission prompt holds the turn"; fi; }

cmd_say() {
  local text=${1:?usage: say <run-dir> <text> [timeout-s]} limit=${2:-1500} base ups='' stop_at='' deadline p
  load_run
  alive || { echo "claude-chat: the chat is gone (tmux server $sock)" >&2; exit 3; }
  refuse_dialog
  base=$(marks_n)
  tmux -L "$sock" send-keys -t chat -l -- "$text"
  sleep 1
  refuse_dialog
  tmux -L "$sock" send-keys -t chat Enter
  # Sent only once its UserPromptSubmit mark landed: one bounded re-send of Enter if the composer kept the text.
  for attempt in 1 2; do
    deadline=$((SECONDS + 20))
    while [ -z "$ups" ] && [ $SECONDS -lt $deadline ]; do
      sleep 1
      ups=$(mark_after "$base" UserPromptSubmit)
    done
    [ -n "$ups" ] || [ "$attempt" = 2 ] || { refuse_dialog; tmux -L "$sock" send-keys -t chat Enter; }
  done
  [ -n "$ups" ] || fail "the line never submitted: no UserPromptSubmit mark after 40s"
  deadline=$((SECONDS + limit))
  until stop_at=$(mark_after "$ups" Stop) && [ -n "$stop_at" ]; do
    alive || { echo "claude-chat: the chat is gone mid-turn (tmux server $sock)" >&2; exit 3; }
    p=$(pane)
    if dialog_in "$p"; then fail "a permission prompt holds the turn"; fi
    if grep -qiE 'usage limit|rate limit|limit reached|limit will reset|out of extra usage' <<<"$p"; then fail "a usage or rate limit is on screen"; fi
    [ $SECONDS -lt $deadline ] || fail "the turn did not end within ${limit}s" 5
    sleep 2
  done
  sed -n "${stop_at}p" "$dir/marks.jsonl" | sed -n 's/.*"transcript_path": *"\([^"]*\)".*/\1/p'
}

# Processes whose command line holds the run dir, minus this script's own ancestors and process group. The dir counts
# only at the line's end or before a character that ends its last name, so a sibling run-2 or runs/ is no holder.
holders() {
  local snap anc=" " p=$$
  while [ -n "$p" ] && [ "$p" -gt 1 ]; do
    anc="$anc$p "
    p=$(ps -o ppid= -p "$p" | tr -d ' ')
  done
  snap=$(ps -axo pid=,pgid=,command=)
  D="$dir" ANC="$anc" PG="$(ps -o pgid= -p $$ | tr -d ' ')" awk '
    function holds(s, d,   i, c) {
      while ((i = index(s, d)) > 0) {
        c = substr(s, i + length(d), 1)
        if (c == "" || index("/ \t\"\047:,;=)", c)) return 1
        s = substr(s, i + 1)
      }
      return 0
    }
    holds($0, ENVIRON["D"]) && index(ENVIRON["ANC"], " " $1 " ") == 0 && $2 != ENVIRON["PG"] { print }' <<<"$snap"
}

cmd_stop() {
  local left sig
  load_run
  # Enter would accept a dialog, so it is sent only once the composer shows /exit (a no-break space follows its ❯);
  # else the server kill below ends the chat. A dialog already up swallows /exit; one that opens over a composer
  # holding text waits until the text is sent, so this Enter sends /exit and never answers it.
  if alive && ! dialog_in "$(pane)"; then
    tmux -L "$sock" send-keys -t chat -l -- "/exit"
    sleep 1
    if grep -qE '❯[^0-9]{0,3}/exit' <<<"$(pane)"; then
      tmux -L "$sock" send-keys -t chat Enter
      for _ in $(seq 1 30); do alive || break; sleep 1; done
    fi
  fi
  tmux -L "$sock" kill-server 2>/dev/null || true
  sleep 1
  for sig in TERM KILL; do
    left=$(holders)
    [ -n "$left" ] || break
    echo "claude-chat: SIG$sig to leftovers holding $dir:" >&2
    echo "$left" >&2
    awk '{ print $1 }' <<<"$left" | xargs kill "-$sig" 2>/dev/null || true
    sleep 2
  done
  left=$(holders)
  [ -z "$left" ] || die "processes survived SIGKILL holding $dir: $left"
  # pfm lists every transcript in the seat as a resumable row: the run's row is killed and proven gone.
  if command -v pfm >/dev/null; then
    pfm chat kill "$sid" >/dev/null 2>&1 || true
    left=$(pfm ls --all --tsv | S=$sid awk -F '\t' '$2 == ENVIRON["S"] && $10 != "true"') ||
      die "pfm ls --all --tsv failed: the run's fleet row is unproven"
    [ -z "$left" ] || die "the run's fleet row survived pfm chat kill $sid: $left"
  fi
  echo "stopped: 0 processes hold $dir, 0 fleet rows for session $sid"
}

case $cmd in
  start) cmd_start "$@" ;;
  say) cmd_say "$@" ;;
  stop) cmd_stop ;;
  *) usage ;;
esac
