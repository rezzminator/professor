#!/usr/bin/env bash
# setup-mac.sh — sets up omp the way Professor runs it on a Mac that has none of it, or brings such a Mac up to date.
#
#   curl -fsSL https://raw.githubusercontent.com/rezzminator/professor/develop/scripts/setup-mac.sh | bash
#
# In order: the command-line tools (Homebrew), Claude Code, omp at the version Professor's prompt is cut from, Herdr,
# the Professor clone in ~/.professor with its plugins, the config, pfm and `pfm install`. It ends with one line per
# part, `ok` or `MISSING`, and the logins left to you: a login is never copied and never asked for here.
# Claude Code comes along because pfm takes omp's Professor extensions from the plugins Claude Code has enabled; its
# `claude` becomes Professor's launcher on this Mac too.
#
# Rerunning it is the update. What it finds it keeps: an existing pfm.config.json and omp config.yml stay as they are,
# a clone with local changes is refused, and account files in ~/.claude move to ~/.cc/1, never over another file.
#
# It runs on macOS's own bash 3.2. Every child reads /dev/null: this script itself arrives on stdin.
# BROKEN STATE: `setup-mac: FAIL {step}: {cause}` on stderr and exit 1, with everything before that step kept; a closing
# check with a MISSING line exits 1 too.
set -euo pipefail

OMP_VERSION=19.9.1
REPO_URL=https://github.com/rezzminator/professor.git
CLONE="$HOME/.professor"
BIN="$HOME/.local/bin"
OMP_HOME="$HOME/.omp/agent"

fail() {
  echo "setup-mac: FAIL $*" >&2
  exit 1
}
say() { echo "setup-mac: $*"; }

find_font() { find "$HOME/Library/Fonts" /Library/Fonts -name 'FiraCodeNerdFont*' 2>/dev/null | grep -q .; }

brew_tools() {
  if ! command -v brew >/dev/null 2>&1; then
    for brew in /opt/homebrew/bin/brew /usr/local/bin/brew; do
      if [ -x "$brew" ]; then eval "$("$brew" shellenv)"; fi
    done
  fi
  command -v brew >/dev/null 2>&1 || fail "tools: Homebrew is not installed; install it from https://brew.sh, then rerun this"
  # {command}:{formula}, for each tool a pfm install, a build or omp's work needs.
  for pair in tmux:tmux git:git jq:jq go:go gh:gh rg:ripgrep fd:fd timeout:coreutils shellcheck:shellcheck uv:uv node:node python3:python@3.14; do
    command -v "${pair%%:*}" >/dev/null 2>&1 && continue
    say "tools: installing ${pair##*:}"
    brew install "${pair##*:}" </dev/null || fail "tools: brew install ${pair##*:}"
  done
  python3 -I -c 'import yaml' 2>/dev/null ||
    python3 -m pip install -q --break-system-packages --ignore-installed pyyaml </dev/null || fail "tools: pip install pyyaml"
  if ! find_font; then
    say "tools: installing the font FiraCode Nerd Font"
    brew install --cask font-fira-code-nerd-font </dev/null || fail "tools: brew install --cask font-fira-code-nerd-font"
  fi
}

# local_bin puts ~/.local/bin first for this run and for every later shell.
local_bin() {
  mkdir -p "$BIN"
  export PATH="$BIN:$PATH"
  # shellcheck disable=SC2016 # the line is zsh's to expand
  line='export PATH="$HOME/.local/bin:$PATH"'
  grep -qsF "$line" "$HOME/.zshrc" || printf '\n%s\n' "$line" >>"$HOME/.zshrc" || fail "path: cannot write $HOME/.zshrc"
}

programs() {
  if ! command -v claude >/dev/null 2>&1; then
    say "claude: installing Claude Code"
    curl -fsSL https://claude.ai/install.sh | bash || fail "claude: its installer failed"
  fi
  if [ "$("$BIN/omp" --version 2>/dev/null </dev/null || true)" != "omp/$OMP_VERSION" ]; then
    say "omp: installing $OMP_VERSION"
    curl -fsSL https://omp.sh/install | sh -s -- --binary --ref "v$OMP_VERSION" || fail "omp: its installer failed"
  fi
  if ! command -v herdr >/dev/null 2>&1; then
    say "herdr: installing"
    curl -fsSL https://herdr.dev/install.sh | sh || fail "herdr: its installer failed"
  fi
}

clone() {
  if [ -d "$CLONE/.git" ]; then
    [ -z "$(git -C "$CLONE" status --porcelain)" ] || fail "clone: $CLONE has local changes; commit or discard them, then rerun this"
    git -C "$CLONE" checkout -q develop || fail "clone: $CLONE cannot switch to develop"
    git -C "$CLONE" pull -q --ff-only || fail "clone: $CLONE cannot move to origin's develop"
  elif [ -e "$CLONE" ]; then
    fail "clone: $CLONE exists and is no git checkout; move it away, then rerun this"
  else
    git clone -q -b develop "$REPO_URL" "$CLONE" || fail "clone: $REPO_URL"
  fi
  git -C "$CLONE" submodule update -q --init </dev/null || fail "clone: the plugins (git submodule update --init)"
}

# account moves Claude's login and per-account files out of ~/.claude, which pfm shares between accounts
# (INSTALL.md § First install on a host that already used Claude).
account() {
  one="$HOME/.cc/1"
  moves=()
  for entry in .credentials.json .claude.json .claude.json.backup backups sessions daemon daemon.log \
    daemon-auth-status.json daemon-auth-cooldown jobs cache state mcp-needs-auth-cache.json telemetry feedback .pfm-launches; do
    if [ -e "$HOME/.claude/$entry" ]; then moves+=("$HOME/.claude/$entry"); fi
  done
  if [ -e "$HOME/.claude.json" ]; then moves+=("$HOME/.claude.json"); fi
  if [ -L "$one" ] && [ "$one" -ef "$HOME/.claude" ]; then rm "$one"; fi
  mkdir -p "$HOME/.cc" "$one" || fail "account: cannot create $one"
  chmod 700 "$one" || fail "account: cannot close $one to others"
  [ "${#moves[@]}" -gt 0 ] || return 0
  ! pgrep -x claude >/dev/null || fail "account: Claude Code is running; close every claude, then rerun this"
  for from in "${moves[@]}"; do
    to="$one/$(basename "$from")"
    [ ! -e "$to" ] || fail "account: $from and $to both exist; keep the one you want as $to, remove the other, then rerun this"
  done
  for from in "${moves[@]}"; do
    say "account: $from moves to $one"
    mv "$from" "$one/" || fail "account: cannot move $from to $one"
  done
}

configs() {
  # pfm takes an omp directory for one in use only once it holds sessions/ or a login.
  mkdir -p "$OMP_HOME/sessions" || fail "config: cannot create $OMP_HOME"
  if [ ! -e "$CLONE/pfm.config.json" ]; then
    # disabledProviders keeps omp out of other programs' settings. It must never name claude-md or agents-md: omp
    # would then ignore each project's CLAUDE.md and AGENTS.md.
    cat >"$CLONE/pfm.config.json" <<'JSON' || fail "config: cannot write $CLONE/pfm.config.json"
{
  "version": 2,
  "claude": {
    "pluginSource": "checkout",
    "cache1h": true,
    "plugins": [
      "handoff-compaction",
      "thinking-harder",
      "god-speed",
      "callmeter",
      "engine-sync",
      "harvester",
      "flights",
      "professor",
      "crosschat"
    ]
  },
  "omp": {
    "settings": {
      "disabledProviders": [
        "claude",
        "claude-plugins",
        "agent-plugins",
        "agents",
        "codex",
        "opencode",
        "mcp-json",
        "amazon-bedrock",
        "bedrock-mantle"
      ],
      "memory.backend": "off",
      "compaction.modelThresholds": { "anthropic/claude-haiku-5-5": 1000000 }
    }
  }
}
JSON
  fi
  if [ ! -e "$OMP_HOME/config.yml" ]; then
    # setupVersion skips omp's first-start questions. The full model names matter: a short one can pick an older model.
    cat >"$OMP_HOME/config.yml" <<'YAML' || fail "config: cannot write $OMP_HOME/config.yml"
setupVersion: 3
modelRoles:
  default: anthropic/claude-opus-5-6
  advisor: anthropic/claude-opus-5-6
defaultThinkingLevel: auto
YAML
  fi
  # This file answers omp's first-start offer to link all of Claude Code's commands and skills into omp: no.
  [ -e "$OMP_HOME/foreign-config-reviewed" ] || date -u +%Y-%m-%dT%H:%M:%S.000Z >"$OMP_HOME/foreign-config-reviewed" ||
    fail "config: cannot write $OMP_HOME/foreign-config-reviewed"
}

professor() {
  say "pfm: building"
  make -C "$CLONE/pfm" host-install </dev/null || fail "pfm: make -C $CLONE/pfm host-install"
  (cd "$CLONE" && "$BIN/pfm" install --yes </dev/null) || fail "pfm: pfm install --yes, run in $CLONE"
  # A theme chosen here before stays; omp, Herdr and the rest follow it.
  if [ ! -e "$OMP_HOME/themes/professor.json" ]; then
    "$BIN/pfm" theme use lagoon </dev/null || fail "theme: pfm theme use lagoon"
    "$BIN/pfm" theme on </dev/null || fail "theme: pfm theme on"
  fi
}

missing=0
check() {
  what=$1
  shift
  if "$@" >/dev/null 2>&1; then echo "  ok       $what"; else
    echo "  MISSING  $what"
    missing=$((missing + 1))
  fi
}
setting() { [ "$("$BIN/omp" config get "$1" </dev/null)" = "$2" ]; }
prompt_whole() { (cd "$HOME" && "$BIN/omp" render-system </dev/null) | grep -c 'feel you should not say' | grep -qx 1; }

closing_check() {
  echo
  say "what is here now"
  check "omp $OMP_VERSION" test "$("$BIN/omp" --version </dev/null)" = "omp/$OMP_VERSION"
  check "the appended prompt, linked to the clone" test "$OMP_HOME/APPEND_SYSTEM.md" -ef "$CLONE/pfm/harness-prompts/omp/professor.md"
  check "the shortened system prompt" test -s "$OMP_HOME/SYSTEM_TEMPLATE.md"
  check "both in the prompt omp sends" prompt_whole
  for name in professor-crosschat professor-engine-sync professor-handoff-compaction professor-professor \
    professor-thinking-harder professor-harvester callmeter herdr-omp-agent-state; do
    check "extension $name" test -s "$OMP_HOME/extensions/$name.ts"
  done
  for name in rr rr-mini rr-pro sub-rr; do check "agent $name" test -s "$OMP_HOME/agents/$name.md"; done
  for name in ultimate closeout housekeeping iterative-improvement; do check "command /$name" test -s "$OMP_HOME/commands/$name.md"; done
  check "theme professor" test -s "$OMP_HOME/themes/professor.json"
  check "setting: agents 8 levels deep" setting task.maxRecursionDepth 8
  check "setting: free web search" setting providers.webKeyless true
  check "setting: memory off" setting memory.backend off
  check "harvester's program" test -x "$HOME/.local/share/harvester/bin/harvester"
  check "the font" find_font
  if [ "$missing" -gt 0 ]; then fail "check: $missing of the parts above are missing; \`pfm doctor\` names each fault's fix"; fi
}
# main runs only once the whole script has arrived, so a cut download executes nothing.
main() {
  [ "$(uname -s)" = Darwin ] || fail "platform: $(uname -s); this script is for macOS"
  xcode-select -p >/dev/null 2>&1 || fail "tools: Apple's command line tools are missing; run xcode-select --install, then rerun this"
  brew_tools
  local_bin
  programs
  clone
  account
  configs
  professor
  closing_check
  if [ -e "/Library/Application Support/ClaudeCode/managed-settings.json" ]; then
    say "note: this Mac has Claude settings its administrator manages; they win over Professor's"
  fi
  cat <<'TEXT'

Left to you:
  1. Open a new terminal window and set its font to FiraCode Nerd Font.
  2. herdr            then, in a pane: omp, and in it /login
  3. CLAUDE_CONFIG_DIR=~/.cc/1 claude /login     only for Claude Code itself
  4. gh auth login    only for GitHub work
Stay on this omp: `omp update` moves it past the version Professor's prompt is cut from. Rerun this script to update.
TEXT
  say "done"
}

main "$@"
