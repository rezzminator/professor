#!/usr/bin/env bash
# prepare.sh — readies a disposable machine's owner for the journey suite, on Linux (the journey
# machine, run by run.sh) and macOS (the CI runner itself). Run as the owner from the tree under test:
#   bash infra/fence/journey/prepare.sh {tree}
# It builds the fake engine and puts claude, codex and opencode on the owner's PATH as it, writes the
# owner's shell and Herdr configuration, snapshots the tree into the repository INSTALL.md
# clones (~/.local/share/journey/mirror) with the script that clones it (~/.local/share/journey/install.sh),
# the plugin submodules pinned there and fetched from the tree's own checkouts through the owner's git
# configuration (no network reaches the Linux machine),
# leaves a file of the owner's own in ~/.claude, a project at $HOME/work/demo and a second Claude account's
# directory at ~/.cc/2, and Codex and OpenCode logged in. It installs nothing of pfm: the suite's first step does.
# With GOCOVERDIR set, every login and service also carries it; every login builds with the caller's GOFLAGS
# and -tags=pfmfloor, instrumented too under GOCOVERDIR (3b).
# Bash 3.2 and BSD-tool safe; every OS difference goes through scripts/platform.sh.
# BROKEN STATE: `prepare: FAIL {step}: {cause}` and exit 1; refuses outright off a disposable machine.
set -euo pipefail
fail() { echo "prepare: FAIL $*" >&2; exit 1; }
root=$(cd "${1:?usage: prepare.sh TREE}" && pwd -P) || fail "setup: cannot resolve the tree $1"
# shellcheck source=scripts/platform.sh
. "$root/scripts/platform.sh" || fail "setup: cannot source scripts/platform.sh"
platform_in_fence || fail "setup: refusing: this is not a disposable machine (PFM_DEV_FENCE=1 in a container, or a GitHub-hosted runner)"
for tool in git go tar zsh tmux herdr sqlite3; do
  command -v "$tool" >/dev/null 2>&1 || fail "setup: $tool is not on PATH"
done
case "${SHELL:-}" in
  */zsh) ;;
  *) fail "setup: the owner's login shell is '${SHELL:-}', not zsh, the shell this script configures" ;;
esac
# The tree may belong to another user (CI's runner mounts its checkout into the machine), and git
# refuses to read a repository someone else owns: the two fixtures built here carry no VCS stamp.
caller_goflags="${GOFLAGS:+$GOFLAGS }"
export GOFLAGS="$caller_goflags-buildvcs=false"

j="$HOME/.local/share/journey"
rm -rf "$HOME/.local/share/journey"
mkdir -p "$j/bin" "$j/mirror" "$HOME/.local/bin" "$HOME/.claude" || fail "setup: cannot create $j"

# 1. The fake engine, on PATH after ~/.local/bin, where pfm's own claude launcher lands at install.
GOTOOLCHAIN=local go -C "$root/pfm" build -o "$j/bin/mock-engine" ./cmd/mock-engine ||
  fail "engines: cannot build the fake engine"
for engine in claude opencode; do ln -sfn "$j/bin/mock-engine" "$j/bin/$engine"; done
# A running Codex is asked for `codex queue` by its executable's own path: a link would resolve to mock-engine.
ln -f "$j/bin/mock-engine" "$j/bin/codex" || fail "engines: cannot install the fake Codex"
# Claude's native install keeps its builds as regular files named by their version; pfm runs the newest.
# The herdr-native reload stages 2.1.271 and leaves it, as Claude's updater would: a run starts without it.
claude_builds="$HOME/.local/share/claude/versions"
mkdir -p "$claude_builds" && rm -f "$claude_builds/2.1.271" && ln -f "$j/bin/mock-engine" "$claude_builds/2.1.269" &&
  ln -f "$j/bin/mock-engine" "$claude_builds/2.1.270" || fail "engines: cannot install the Claude builds"

# 2. engine-sync at its stable path: INSTALL.md has a Claude session produce it, and none runs here.
# shellcheck source=infra/fence/engine-sync.sh
. "$root/infra/fence/engine-sync.sh"
if [ -n "${ENGINE_SYNC_BIN:-}" ]; then
  engine_sync="$ENGINE_SYNC_BIN"
else
  ENGINE_SYNC_FENCE_SRC="$root/plugins/engine-sync" engine_sync_build "$j/bin/engine-sync" ||
    fail "engine-sync: cannot build the binary"
  engine_sync="$j/bin/engine-sync"
fi
engine_sync_link_stable "$engine_sync" || fail "engine-sync: cannot link the stable path"

# 2b. crosschat, under every chat verb that moved onto it.
bash "$root/pfm/scripts/install-crosschat.sh" "$root/plugins/crosschat" >&2 || fail "crosschat: cannot install it"

# 3. The owner's shell: PATH and a prompt the suite knows. pfm install appends its own lines.
go_bin=$(dirname "$(command -v go)")
cat >"$HOME/.zshenv" <<ZSH
export PATH="\$HOME/.local/bin:$j/bin:$go_bin:\$PATH"
ZSH
cat >"$HOME/.zshrc" <<'ZSH'
PROMPT='owner %# '
unsetopt BEEP
ZSH

# 3b. The pfm the install builds is a test build (-tags=pfmfloor, internal/clock/bound_floor.go): no
# product time limit expires on a slow machine.
# Coverage, when the caller names GOCOVERDIR (run.sh and CI's Linux journey job do): the pfm the
# install builds is instrumented, with the counter flush on a terminating signal (GOFLAGS, which
# INSTALL.md's go build reads; internal/coverflush), and every pfm on the machine writes its
# counters into GOCOVERDIR: each login through ~/.zshenv, each service through the service manager.
goflags="-tags=pfmfloor"
if [ -n "${GOCOVERDIR:-}" ]; then
  install -d -m 0777 "$GOCOVERDIR" || fail "coverage: cannot create $GOCOVERDIR"
  goflags="-cover -covermode=atomic -tags=pfmcover,pfmfloor"
  printf 'export GOCOVERDIR="%s"\n' "$GOCOVERDIR" >>"$HOME/.zshenv"
  platform_service_env GOCOVERDIR "$GOCOVERDIR" ||
    fail "coverage: cannot set GOCOVERDIR for the owner's services (rc $?)"
fi
printf 'export GOFLAGS="%s"\n' "$caller_goflags$goflags" >>"$HOME/.zshenv"

# 4. Herdr: its config names no shell, so pfm's install wires its own wrapper, as on any owner's machine.
# Its pane scrollbars are off: with them on, Herdr 0.9.5 now and then leaves a pane whose program quits the
# alternate screen (`pfm ls`) one column wider than it draws, so the last character of every full row is
# hidden and a step that waits for the text it typed waits for ever.
install -d -m 0700 "$HOME/.config/herdr" || fail "herdr: cannot create $HOME/.config/herdr"
cat >"$HOME/.config/herdr/config.toml" <<TOML
onboarding = false

[update]
version_check = false
manifest_check = false

[terminal]
shell_mode = "non_login"

[ui]
pane_scrollbars = false

[ui.toast]
delivery = "off"

[ui.sound]
enabled = false
TOML

# 5. The repository INSTALL.md clones, and the script that clones it.
src_git() { git -C "$root" -c safe.directory='*' "$@"; }
# shellcheck source=scripts/install-snapshot.sh
. "$root/scripts/install-snapshot.sh"
version=$(cat "$root/VERSION") || fail "snapshot: cannot read $root/VERSION"
install_snapshot_mirror "$root" "$j/mirror" "${version%%-*}" gitlinks || fail "$install_snapshot_why"
install_snapshot_script "$root/INSTALL.md" "$j/mirror" "$j" || fail "$install_snapshot_why"

# The mirror pins each plugin as a plain clone does, so INSTALL.md's `git submodule update --init` and
# pfm install fetch them: the owner's git takes each url .gitmodules records from the tree's checkout,
# which holds the pinned commit, published or not, and may belong to another user.
git config --global protocol.file.allow always || fail "plugins: cannot allow the file transport in the owner's git"
modules=$(git config -f "$root/.gitmodules" --get-regexp '^submodule\..*\.path$') ||
  fail "plugins: cannot read the submodules in $root/.gitmodules"
while read -r key path; do
  name=${key#submodule.} name=${name%.path}
  url=$(git config -f "$root/.gitmodules" --get "submodule.$name.url") || fail "plugins: .gitmodules records no url for $path"
  [ -e "$root/$path/.git" ] ||
    fail "plugins: $path is not checked out in the tree: run git submodule update --init $path there"
  gitdir=$(git -c safe.directory='*' -C "$root/$path" rev-parse --absolute-git-dir) ||
    fail "plugins: cannot find the git directory of $root/$path"
  # A file:// fetch checks $root/$path/.git, a clone of the path the path itself and its git directory.
  git config --global --add safe.directory "$root/$path" && git config --global --add safe.directory "$root/$path/.git" &&
    git config --global --add safe.directory "$gitdir" &&
    git config --global --replace-all "url.file://$root/$path.insteadOf" "$url" ||
    fail "plugins: cannot point the owner's git at $root/$path"
  # Read as another user's repository, as on CI's runner, whoever owns this tree: a path safe.directory
  # misses fails here on every machine.
  GIT_TEST_ASSUME_DIFFERENT_OWNER=1 git -C "$HOME" ls-remote -q "$url" >/dev/null ||
    fail "plugins: the owner's git cannot fetch $root/$path when another user owns it"
done <<<"$modules"

# 6. A file the owner had before pfm, and a member of the owner's own in Claude's settings: the
# uninstall leaves both as they were.
printf 'the owner wrote this before pfm was installed\n' >"$HOME/.claude/owner-keep.txt"
printf '{\n  "ownerKeep": "the owner set this before pfm was installed"\n}\n' >"$HOME/.claude/settings.json"

# 7. The owner's project, a git repository with one commit, and the config directory of a second Claude
# account, ready for the step that adds it to pfm's roster (the roster lives in the clone the install makes).
demo="$HOME/work/demo"
rm -rf "$HOME/work/demo"
mkdir -p "$demo" "$HOME/.cc/2" || fail "project: cannot create $demo and $HOME/.cc/2"
printf '# demo\n' >"$demo/README.md"
git -C "$demo" init -q && git -C "$demo" add README.md &&
  git -C "$demo" -c user.name=owner -c user.email=owner@journey.invalid commit -q -m "the demo project" ||
  fail "project: cannot commit $demo"
printf '{"hasCompletedOnboarding":true}\n' >"$HOME/.cc/2/.claude.json"

# 8. Codex and OpenCode logged in, as after the owner's `codex login` and `opencode auth login`, so pfm
# offers both engines; and the fake engine's scenario naming the pane texts Codex and OpenCode draw
# (internal/mockengine PaneShapes: a TUI without them is refused) and the rate limits Codex's app-server
# answers (pfm install's hook trust asks it), exported in every login. Every fake engine reads its own
# control FIFO, {pid} its process id: a step moves that engine's clock through it (pfm/journey control.go).
install -d -m 0700 "$HOME/.codex" "$HOME/.local/share/opencode" || fail "engines: cannot create the Codex and OpenCode homes"
printf '{"tokens":{"access_token":"journey-codex-access","account_id":"journey-codex-account"}}\n' >"$HOME/.codex/auth.json"
printf '{"openai":{"type":"oauth","access":"journey-opencode","refresh":"journey-opencode","expires":4102444800000,"accountId":"journey-opencode"}}\n' \
  >"$HOME/.local/share/opencode/auth.json"
# The model catalogue Codex fetches on its first run, which pfm checks a --model against.
printf '{"fetched_at":"2026-11-12T00:00:00Z","models":[{"slug":"gpt-journey"}]}\n' >"$HOME/.codex/models_cache.json"
install -d -m 0700 "$j/control" || fail "engines: cannot create the fake engines' control folder $j/control"
cat >"$j/scenario.json" <<JSON
{"control":"$j/control/{pid}",
 "record_dir":"$j/record",
 "plugins":{"crosschat@professor":"$root/plugins/crosschat/plugins/crosschat"},
 "pane":{"busy":"Working (1s · esc to interrupt) · esc interrupt","compacted":"Context compacted","composer":"FIXTURE-OPENCODE-PROMPT"},
 "rate_limits":{"primary":{"usedPercent":12,"windowDurationMins":300,"resetsAt":4102444800},"secondary":{"usedPercent":34,"windowDurationMins":10080,"resetsAt":4102444800},"planType":"plus"}}
JSON
printf 'export MOCK_ENGINE_SCENARIO="%s"\n' "$j/scenario.json" >>"$HOME/.zshenv"

# 9. The install ping switched off in every login and service: the owner's terminals carry only ownerVars, so
# neither PFM_DEV_FENCE nor CI reaches the stamped pfm the suite installs, which would otherwise send
# its install and daily pings to the live counter (pfm/internal/installping).
printf 'export PFM_INSTALL_PING_OFFLINE=1\n' >>"$HOME/.zshenv"
platform_service_env PFM_INSTALL_PING_OFFLINE 1 ||
  fail "install ping: cannot set PFM_INSTALL_PING_OFFLINE for the owner's services (rc $?)"
echo "prepare: PASS"
