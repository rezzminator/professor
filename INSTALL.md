# INSTALL — Install Professor

Two independent things live in this repo. Install what you need.

- **`pfm`** — the host fleet CLI: statusline, `/pfm:reload`, the picker, the `pfm chat` verbs and multi-account tooling. Binary or source, touches only your `$HOME`, no project files. Harvester is an independent plugin; see its [native install guide](plugins/harvester/README.md).
- **Professor, the discipline layer** — `CLAUDE.md`, agents, commands, the pipeline. Installed into YOUR project through a Claude-guided interview.

Shortest path first.

---

## Contents

- [Runtime prerequisites](#runtime-prerequisites-for-the-pfm-install-paths)
- [Binary install](#1-binary-install--pfm-only-2-minutes)
- [What every Claude launch carries](#what-every-claude-launch-carries)
- [First install after using Claude](#first-install-on-a-host-that-already-used-claude)
- [Optional: Herdr](#optional-herdr)
- [Build from source](#2-build-from-source--pfm-only)
- [Full Professor adoption](#3-full-professor-adoption--the-discipline-layer)
- [Verify the install](#verify-the-install)
- [Contributing from a clone](#contributing-from-a-clone)
- [What gets written where](#what-gets-written-where)
- [Updating](#updating)
- [Uninstall](#uninstall)

---

## Runtime prerequisites for the `pfm` install paths

Paths 1 and 2 use the same host runtime. Both require Linux or macOS on `amd64` or `arm64`, plus `tmux` ≥ 1.8, `git`, `jq`, `python3` (flights:tracer's tracetree kit runs on it; `pfm install` checks it and never installs it), a POSIX `sh`, `bash`, `zsh`, and `sleep`. Linux also requires `setsid`; macOS requires `ps`, `lsof`, `launchctl`, and `/usr/bin/security`. `systemd` on Linux is optional when user units are unavailable, but the scheduler surface cannot be enabled without it.

### The engine-sync binary

`pfm install --yes` renders machine-global agents and Codex outputs through `engine-sync global`, which links the Claude agent registry out of the Professor clone. The install therefore needs the engine-sync binary at `~/.local/share/engine-sync/bin/engine-sync` (under an absolute `$ENGINE_SYNC_HOME`, else an absolute `$XDG_DATA_HOME/engine-sync`, when configured) whenever either of these holds:

- a Professor source clone exists at the path `pfm` recorded, or at `~/.professor` by default: path 2, path 3, the README's discipline-layer clone, and every host that runs `pfm update`;
- a Codex home is configured: `codex.homes`, below, or a logged-in `~/.codex` discovered when that key is absent. An explicitly empty `codex.homes` list or `--skip-engine codex` means none.

When required but unavailable, the binary produces `engine-sync binary unavailable: {path}: …`. Other install steps still apply; `pfm install --yes` reports its changes and exits 1 with that error. Produce the binary and rerun install to complete the step. `pfm update` rolls back on the install error (exit 5). `pfm install --check` stops before this step and does not report it. A binary-only install (path 1) with no clone and no configured or discovered Codex home skips the unavailable-binary step with a visible note and needs no binary.

`pfm install` never installs engine-sync. Produce the binary before the first `pfm install --yes` or `pfm update` on a clone host:

1. Install the plugin: `claude plugin install engine-sync --marketplace rezzminator/professor` (Claude Code 2.1.292 or later).
2. Start a new Claude session. The plugin's `SessionStart` hook runs its wrapper, which downloads the release binary for the plugin's version, checks it against the plugin's `SHA256SUMS` and links it at the stable path above. A failed download backs off for a minute and is retried by a later session start.
3. Confirm: `test -x ~/.local/share/engine-sync/bin/engine-sync && echo ok` (use the resolved path above if you configured another engine-sync home).

An executable can still be too old: installation checks engine-sync's minimum version. If it reports `older than required`, run `claude plugin update engine-sync@professor`, then start a new Claude session so the wrapper links the newer binary. If an installed plugin's stable link is missing, a new session reruns the wrapper and repairs that link. A plain `go build` of pfm does not produce engine-sync; on a clone with its submodules initialised, `make -C pfm host-install` ([Building and restoring the host binary](#building-and-restoring-the-host-binary)) builds it from `plugins/engine-sync` and links it at the stable path.

Once the stable binary exists, `pfm install --yes` also links it onto PATH: `~/.local/bin/engine-sync` -> `~/.local/share/engine-sync/bin/engine-sync`. It writes that link only when the path is absent or already that link; any other entry there stays as it is and `pfm doctor` warns. `pfm uninstall` removes the link only when it is pfm's.

The `claude` and `codex` executables are not installed by `pfm`. Their self-doctors are optional engine diagnostics even when accounts are configured: a broken engine capability stays visible, but it cannot block unrelated host installation. Use `--skip-engine codex` to skip the Codex probe and leave Codex mirror and hook surfaces unmanaged for this run.

## 1. Binary install — `pfm` only (2 minutes)

No clone, no Go toolchain. The installer's own assets (command cards, launcher shim, scheduler units) are embedded in the binary.

One line does the whole download: `curl -fsSL https://raw.githubusercontent.com/rezzminator/professor/main/scripts/install.sh | sh` fetches the latest release's binary for this OS and architecture, checks it against `SHA256SUMS` and installs it as `~/.local/bin/pfm` (`PFM_VERSION` picks another tag, `PFM_INSTALL_DIR` another directory). The block below is the same download by hand.

Prerequisites: the shared runtime listed above and `git` (to resolve the latest tag — or read it off the [Releases page](https://github.com/rezzminator/professor/releases) by hand). The binary path does not require a Go toolchain or access to a Go module proxy.

```bash
REPO=rezzminator/professor
TAG=$(git ls-remote --tags --sort=-v:refname "https://github.com/${REPO}.git" 'v*' \
  | grep -v '\^{}' | head -1 | sed 's#.*/##')
OS=linux      # or darwin
ARCH=amd64    # or arm64
BINARY="pfm_${TAG}_${OS}_${ARCH}"
BASE_URL="https://github.com/${REPO}/releases/download/${TAG}"

curl -fLO "${BASE_URL}/${BINARY}"
curl -fLO "${BASE_URL}/SHA256SUMS"
awk -v file="${BINARY}" '$2 == file' SHA256SUMS > "${BINARY}.sha256"
if command -v sha256sum >/dev/null 2>&1; then
  sha256sum -c "${BINARY}.sha256"
else
  shasum -a 256 -c "${BINARY}.sha256"
fi

mkdir -p "$HOME/.local/bin"
install -m 0755 "${BINARY}" "$HOME/.local/bin/pfm"
```

The checksum only catches a corrupted/incomplete download — releases don't publish a separate signature.

For a filtered network that cannot reach a Go module host or proxy, use this binary path: it only needs access to the release assets and the Git tag lookup above, not the module downloads needed by a source build.

### Preview, plugin setup, and optional components

Bare `pfm install` is a read-only preview. Review its planned writes before applying the identical flag set with `--yes`:

```bash
pfm install --skip-engine codex --skip-themes
pfm install --yes --skip-engine codex --skip-themes
```

- `--skip-engine codex` suppresses the Codex dependency probe and Codex mirror/hooks. It does not alter Claude or OpenCode surfaces.
- `--skip-themes` suppresses theme installation. Themes are the Professor profiles in `templates/themes/`: every `{name}/` directory there, found by scanning, installs as `~/.claude/themes/{name}.json`. Each also becomes a `Professor · {name}` VS Code colour theme in the Professor extension, rendered from the installed files on every install, `--skip-themes` included, so the extension keeps listing what is already installed.
- `--skip-links` leaves machines linked with `pfm link add` alone; without it, a successful `--yes` install moves each linked machine's Professor checkout to this machine's commit, which must already be on origin, then rebuilds and installs pfm there.

Harvester installs and provisions its own binary and conversion environment through its native plugin launcher. See the [plugin guide](plugins/harvester/README.md) for the engine commands, prerequisites and offline behavior.

Optional, the install count: `pfm install` sends one anonymous ping, then at most one a day (a random id, pfm's version, OS, architecture and enabled Professor plugins; the counter keeps the request's country, never its IP address). `PFM_INSTALL_PING_OFFLINE=1` in your shell profile, or `"installPing": false` in the machine config `pfm.config.json`, turns it off. Each plugin counts its own installs and has its own switch, its name in capitals with `-` as `_`: `HANDOFF_COMPACTION_INSTALL_PING_OFFLINE=1`, `HARVESTER_INSTALL_PING_OFFLINE=1`. `DO_NOT_TRACK=1` turns off pfm's and every plugin's count at once.

Theme fetch failures are visible nonfatal skips, so the rest of the install can continue. A locally modified theme is preserved and reported as drift rather than overwritten. A theme file already at `~/.claude/themes/{name}.json` that pfm did not write is adopted when it is byte-identical to the install, or a stale copy of the shipped profile (every key it holds equals the profile's value; the change line says `adopted a stale copy`). Any other is your work: install prints a `skip` line, `theme {name} already exists but is not installer-owned; left in place at {path}`, renders no VS Code colour theme for it, and `pfm doctor` warns `theme {name} is not installer-owned` until you move the file aside and rerun `pfm install --yes`. On uninstall, only theme files recorded as installer-owned in the ownership ledger are removed.

Add `$HOME/.local/bin` to `PATH` if it isn't already, then:

```bash
pfm install             # preview — the default mode, no writes
pfm install --yes       # apply the preview
pfm install --vscode    # opt-in preview: the Professor VS Code extension (Extensions view + terminal `+` dropdown entry) and the PFM default terminal; press Ctrl+Shift+Alt+T (macOS: Cmd+Shift+Alt+T), run **Professor: New Chat Terminal**, or pick **Professor** from the terminal `+` dropdown — all three give the next icon and colour; the default `+` terminal is `PFM`.
pfm install --yes --vscode
```

Without `--vscode`, install leaves VS Code alone and says so in a `skip` line, `vscode — pass --vscode`; `pfm doctor` warns `vscode-unlinked` while a VS Code install exists and the extension is not linked. After `pfm install --yes --vscode`, reload every open VS Code window (**Developer: Reload Window**): VS Code reads the extension and its colour themes only when a window starts, so until then the Professor themes are missing from the Color Theme picker. `pfm install --yes --vscode` ends with that reload line.

`pfm install --yes` manages eight surfaces, all under `$HOME`; `--vscode` adds a ninth:

1. Staged assets — `~/.local/share/pfm/install/`, including the `claude` launcher; since that launcher disables Claude Code's own version cleanup, pfm also owns retention under `~/.local/share/claude/versions/` — `pfm doctor` reports count, bytes, and prunable size, and `pfm install` previews and applies the prune
2. Command, skill, agent, rule and script registries are written once into `~/.claude/commands/`, `~/.claude/skills/`, `~/.claude/agents/`, `~/.claude/rules/` and `~/.claude/scripts/`. Every account links the shared entries to that store. Each `templates/global/rules/*.md` is one link in `~/.claude/rules/`; `engine-sync global` carries every always-on rule to Codex (an owned block in each Codex home's `AGENTS.md`) and OpenCode (an `instructions` entry), and doctor prints `doctor: rules` and `global-rules` rows. Each repo in `templates/global/skills/sources.json` is fetched into `~/.local/share/pfm/install/skills/{name}/` and linked into `~/.claude/skills/` and `~/.agents/skills/`; a failed fetch keeps the last copy, and a real destination is a conflict. Doctor reports one `skill-source` row per registered skill.
3. The `pfm-name-sync` scheduler — three systemd user units (Linux) or one launchd agent (macOS), every launchd agent running through the stable launcher `~/.local/libexec/pfm/pfm-agent` so a pfm rebuild never re-registers it with macOS. With it, the status-line source service (`pfm-statusline.service` on Linux, the launch agent `com.professor.pfm.statusline` on macOS), which runs `pfm internal statusline-source`; an install that changed the pfm binary or the service definition restarts it, an unchanged one does not. On Linux with a systemd user manager and `chat.memoryLimitGB` set in `pfm.config.json` (default `null`, off), also `pfm-chat-memory.service`, which holds the programs each chat starts to that many GB; the next install after the key returns to `null` removes it.
4. Claude launch settings — hooks, status line and MCP ride managed non-query Claude launches; query launches omit them. Host checks refuse pfm-owned leftovers in account files and print the edits through `pfm doctor`. Installation manages `cleanupPeriodDays` and an empty `prependPlugins` (so Claude Code 2.1.299+ does not seat its built-in security plugin ahead of your plugins) through Claude managed settings, using sudo when required.
5. `~/.codex/prompts/`, `~/.codex/skills/`, and `~/.codex/agents/` — Codex mirrors generated from the installed global Claude commands and host-global agent sources; a role lands in `agents/` as a REGULAR FILE, because Codex opens a role with `O_NOFOLLOW` and rejects a symlink as "agent type is currently not available". Only marker-owned outputs are replaced or retired, while unmarked conflicts survive and stop the install by name
6. `~/.codex/hooks.json` — migrates surviving binary paths and removes retired clear-kill and Dream/STM hooks; it installs the Codex hooks pfm owns, `resume-unkill` and the seven Herdr reporter handlers, each trusted and recorded in the ownership ledger
7. One source line appended to `~/.zshrc` — restart your shell (or `source ~/.zshrc`) for it to take effect
8. `~/.claude/themes/` — the profiles in `templates/themes/`, read from the source clone (a release install fetches them at its ref), plus their VS Code colour themes inside the Professor extension; a failed profile fetch or a profile that will not parse or render is reported and skipped without aborting the other surfaces
9. **Opt-in:** VS Code — links the Professor extension (Professor's assistant in VS Code) into `extensions/professor` of every VS Code product present (`~/.vscode`, `~/.vscode-insiders`, `~/.vscode-oss`, `~/.vscode-server`, `~/.vscode-server-insiders`, a portable install) and registers it in that product's own `extensions/extensions.json` — the file modern VS Code actually scans user extensions from, so a link alone is never loaded — and in the user or remote-machine `settings.json` adds a `PFM` terminal profile (icon `mortar-board`, colour magenta) and selects it as the platform default (the extension's own `Professor` profile stays in the + dropdown — a default an extension contributes would make every window reload drop the open terminals). After a reload, the extension is visible as **Professor** in the Extensions view and a **Professor** entry in the terminal `+` dropdown. Press Ctrl+Shift+Alt+T (macOS: Cmd+Shift+Alt+T), run **Professor: New Chat Terminal**, or pick **Professor** from the terminal `+` dropdown — all three give the next icon and colour; the default `+` terminal is `PFM`. A PFM terminal opens a login zsh, then the installed shim opens the PFM picker at the shell's first prompt; each tab carries its chat's live name. PFM edits JSONC surgically, so comments and unrelated profiles survive; later installs retain ownership, and uninstall removes only the links (and the index entries they registered) still pointing at PFM's copy, restoring the prior default unless the operator changed it after installation. Reload every open VS Code window once to load a newly linked extension and its themes. A theme change writes `workbench.colorCustomizations` to your user settings in a local window; in a Remote-SSH window it writes the Workspace settings instead, never the client machine's own, and with a `.code-workspace` file open that file is the Workspace layer, tracked in a repository or not. `pfm doctor` reports one row per product (link, index registration, version) and per owned settings file.

`pfm install` runs read-only host checks before any write. A BLOCK row refuses preview, apply and `--check` with exit 4 and prints, under each blocking row, the same fix `pfm doctor` prints for it, so the fixes reach you even after `pfm update` rolls back to a binary whose doctor has no host checks; warnings are counted and installation continues. After the checks pass, installation creates missing shared entries in `~/.claude`, creates real account directories and links every shared entry from each account. Existing store data and real account entries are preserved. A link to existing data outside the store is kept and named for a merge; a dangling link is repointed atomically, without touching its old target, and never while that account has a live chat.

Run `pfm` for the interactive picker. Its colors are enabled independently of inherited `NO_COLOR` or `CLICOLOR=0`; `pfm ls --plain` and `pfm ls --tsv` remain uncolored. The managed terminal profile uses `PFM_AUTO_OPEN=pfm` to open the picker once at the first prompt.

Use `pfm`, `pfm chat open <target>` and the picker’s account selector. Reload your shell after installing the clone-sourced shim. Credentials and per-account state stay in each account directory; transcripts and the other shared entries live in `~/.claude`.

**Known gate — read before you run it.** Host checks run before dependency provisioning or installer writes. `pfm install --check` covers host checks (a BLOCK row exits 4), existence of an explicit `--config` (missing exits 1), required dependencies (failure exits 1), and both name-sync and schedule-fire jobs. A running name-sync job exits 4 at once. A running schedule fire is waited out: the check pauses for up to 90 s and prints nothing meanwhile, then exits 4 if the fire is still running. A scheduler it cannot probe prints a `skip` line and the check still passes if the other checks pass. It stops before the config seed and the installer's own plan pass, so exit 0 is no promise that `pfm install --yes` will not refuse.

A mutating install refuses a running name-sync job at once with exit 97. It waits up to 90 s for a running schedule fire, then refuses with exit 97 if the fire is still running. Wait for the job to finish, or stop it before retrying: on Linux, `systemctl --user stop pfm-name-sync.service` or `systemctl --user stop pfm-schedule.service`; on macOS, `launchctl bootout gui/$(id -u)/com.professor.pfm.name-sync` or `launchctl bootout gui/$(id -u)/com.professor.pfm.schedule`. Installation does not move legacy config or databases; `pfm doctor` prints those fixes.

When the install finishes, [verify it](#verify-the-install).

### What every Claude launch carries

A chat pfm starts carries shipped launch defaults; the machine config `pfm.config.json` in the source clone overrides them (`example.pfm.config.json` beside it lists every key). Five of them change what you see:

- **The fleet prompt.** `claude.systemPrompt` unset or `null` means `professor`: every launch but a one-shot query carries Professor's main-chat system layer, `pfm/harness-prompts/generated/claude.md`, which `pfm install` builds in the clone. The default needs that clone: on a host with no Professor clone recorded (the binary install), an unset `claude.systemPrompt` launches with Claude Code's own prompt and no warning, while an explicit `"professor"` warns at every launch that the file is missing. Only `"production"` opts out, to Claude Code's own prompt; `pfm doctor`'s `system-prompt` row warns when a production account leaves a built fleet prompt unused, or a professor account has none to carry.
- **The terminal's own cursor.** `claude.settings.env.CLAUDE_CODE_NATIVE_CURSOR` is `"1"`, so the prompt blinks the cursor your terminal draws, with the shape and blink you set there (in VS Code, `terminal.integrated.cursorStyle` and `terminal.integrated.cursorBlinking`). Themes colour the cursor; its shape and blink stay the terminal's.
- **The fullscreen renderer.** `claude.settings.tui` is `"fullscreen"`, which removes the empty rows under the prompt; a chat carrying it also gets `CLAUDE_CODE_NO_FLICKER`.
- **God speed's band in the theme's colour.** `claude.settings.env.GOD_SPEED_COLOR` is `"claude"`, so the god-speed plugin's band wears the active theme's signature colour and follows a theme flip; another theme colour name or a hex such as `"#ffb000"` changes it, and `null` leaves the plugin's own gold.
- **Rarely used skills by name only.** `claude.settings.skillOverrides` marks a set of Claude Code's and Professor's skills `"name-only"`, so their descriptions stay out of each chat's context; Claude still loads each one. It merges skill by skill: `{"my-skill": "name-only"}` adds one, `{"init": "on"}` shows one default's description again (`null` drops the entry from the launch), and `"skillOverrides": null` drops them all (an entry a higher layer adds, such as an account's, brings the others back, as with `env`). A skill you set yourself in Claude Code's `settings.json` or `.claude/settings.local.json` (what `/skills` writes; at the repository root when the chat starts below it or in a linked worktree) is left to that file from the chat's next launch. Inside a pfm chat `/skills` cannot change a skill the launch still lists this way, since `--settings` outranks every settings file: write it into one of those files by hand, or set it here. An entry in `pfm.config.json` wins over it. Plugin skills are not affected.

A `null` for any key in `claude.settings` removes that shipped default; `"tui": "default"` also turns fullscreen off:

```json
{
  "claude": {
    "settings": {
      "tui": null,
      "env": { "CLAUDE_CODE_NATIVE_CURSOR": null }
    }
  }
}
```

`pfm config validate` checks the file. `pfm config claude` prints the value each launch knob resolves to and where it came from, then an `extra claude.settings:` section listing every other `claude.settings` key a launch carries. An edit reaches each chat started after it, chats a model starts through the crosschat plugin's `new` tool included; a running chat keeps its launch until it is reloaded.

`claude.plugins` unset is the default list: handoff-compaction, thinking-harder, god-speed, engine-sync, flights, crosschat and professor, each enabled. Set the key to choose another set; a default a later release adds joins your list once at the next install, and removing it again keeps it out; a plugin you disable by hand while the list names it is enabled again at the next install. Under `"claude.pluginSource": "checkout"` (default `"release"`), every other plugin in the clone's marketplace is installed and kept disabled. The full plugin rules are in the [plugins guide](docs/guide/plugins.md#plugins).

### First install on a host that already used Claude

A default Claude installation stores identity alongside shared data in `~/.claude` and may also have `~/.claude.json`. Identity entries in the store (`store-identity`) and an account directory resolving to the store (`account-is-store`) are BLOCK rows that refuse installation: account 1 must resolve to a directory outside the store, and identity belongs there. Its default path is `~/.cc/1`; an outside-store symlink or a configured account directory is also accepted. A home `~/.claude.json` is the `home-state-file` warning row, with its own fix. Run `pfm doctor` first; its rows print the exact moves. If a destination already exists, compare it and follow the row's keep/remove instruction instead of overwriting it.

On Linux, close every chat, including background Claude sessions, then run the following for the default account-1 path. The 16-entry per-account list below is `installer.AccountEntries` minus `.last-update-result.json` and `stats-cache.json`, which Claude writes in each account directory itself; shared entries stay in the store. For `state`, the host check identifies only `state/mcp-discover-verdicts.json`; this first-install block moves the whole per-account `state` directory. The block runs in a subshell: a refusal leaves its message on screen and your shell open, without running `pfm install --yes`.

```bash
(
# Close every chat before moving account identity.
if [ -L "$HOME/.cc/1" ] && [ "$HOME/.cc/1" -ef "$HOME/.claude" ]; then
  rm "$HOME/.cc/1" || exit 1
fi
mkdir -m 700 -p "$HOME/.cc/1" || exit 1
for entry in .credentials.json .claude.json .claude.json.backup backups \
  sessions daemon daemon.log daemon-auth-status.json daemon-auth-cooldown \
  jobs cache state mcp-needs-auth-cache.json telemetry feedback .pfm-launches; do
  if [ -e "$HOME/.claude/$entry" ] || [ -L "$HOME/.claude/$entry" ]; then
    if [ -e "$HOME/.cc/1/$entry" ] || [ -L "$HOME/.cc/1/$entry" ]; then
      echo "destination exists: $HOME/.cc/1/$entry; follow pfm doctor" >&2
      exit 1
    fi
    mv "$HOME/.claude/$entry" "$HOME/.cc/1/$entry" || exit 1
  fi
done
if [ -e "$HOME/.claude.json" ]; then
  if [ -e "$HOME/.cc/1/.claude.json" ]; then
    echo "destination exists: $HOME/.cc/1/.claude.json; compare it as pfm doctor directs" >&2
    exit 1
  fi
  mv "$HOME/.claude.json" "$HOME/.cc/1/.claude.json" || exit 1
fi
pfm install --yes
)
```

The symlink check compares physical targets, so it also handles a relative link to the store; `rm` removes that link only. Resolve any other BLOCK rows doctor names before the final install.

On macOS, make the same filesystem moves, then log in once on account 1 with `CLAUDE_CONFIG_DIR="$HOME/.cc/1" claude /login`. Claude stores the login in the keychain under a config-dir-derived name: `Claude Code-credentials` for the default directory, or `Claude Code-credentials-{first 8 hex of sha256(dir)}` for a custom directory. Moving files does not transfer that keychain identity.

### Optional: Herdr

[Herdr](https://herdr.dev) is a terminal multiplexer for coding agents. A pfm chat pane runs `tmux attach`, so Herdr alone sees `tmux`; inside a Herdr pane pfm reports each chat's state (working, blocked, idle), session and resume command itself, for Claude, Codex and OpenCode alike. A Claude running straight in a Herdr pane is Herdr's own: Herdr reads its state from the screen, and its bundled Claude integration reports the session and restores it.

Herdr is a separate program, and pfm never installs it. Without it, `pfm doctor` prints `dep herdr path=(none) MISSING optional — the herdr theme surface and Herdr chat panes are unavailable`, and a theme change reaches three surfaces instead of four. To add it:

1. Install Herdr: `curl -fsSL https://herdr.dev/install.sh | sh` (see [herdr.dev](https://herdr.dev)).
2. Rerun `pfm install --yes`. Install wires what needs Herdr only when it finds Herdr: Herdr's Claude integration once per Claude settings store, the shell block, the key bindings and the Herdr theme block (`# >>> pfm theme >>>`). The pane reporter pfm always carries does nothing outside Herdr. Until then `pfm doctor` warns `deps_since_install … appeared since the last install, not yet wired: herdr — fix: pfm install --yes`.

What the install then sets up:

- If Herdr's own bundled Codex or OpenCode integration is installed, it competes with pfm's report for the same pane. `pfm doctor` prints a FAIL row per installed one with its fix; run each line it prints, for example `herdr integration uninstall codex`. Herdr's Claude integration must stay: `pfm doctor` prints a FAIL row with the install line when a settings store lacks it, and a WARN row when one holds it twice.

- A plain shell pane in Herdr reports a command that ran at least 10 seconds when it finishes: the pane's title shows the command, its exit status and duration until the next command. `PFM_HERDR_LONG_COMMAND_SECS` sets the threshold; `PFM_HERDR_SHELL_REPORT=0` turns it off.

- With Herdr present, `pfm install --yes` also sets `default_shell` under `[terminal]` in Herdr's config (`HERDR_CONFIG_PATH`, else `$XDG_CONFIG_HOME/herdr/config.toml`, else `~/.config/herdr/config.toml`) to the pfm wrapper `~/.local/share/pfm/install/bin/pfm-herdr-shell`, inside a `# >>> pfm herdr shell >>>` block. A new interactive zsh pane opens the picker once at its first prompt, and quitting it leaves your shell; other shells, command panes and agent panes stay plain. The wrapper starts your captured account login shell (looked up by user ID at each install, not taken from the process `SHELL`); if the lookup fails, install prints a `warn` line and falls back to a valid `SHELL`, else `/bin/sh`. If the captured shell is missing or not executable, the wrapper prints a diagnostic and starts `/bin/sh`; check your account login shell and rerun `pfm install`. A `default_shell` you set yourself is never overwritten: install reports the skip, and `pfm doctor`'s `herdr-shell` row shows `wired`, `user-owned` or a WARN, which includes your own `default_shell` naming the pfm wrapper while it is missing or not executable (restore pfm's marker block or choose an executable shell). A symlinked config is written through to its target with its file mode kept and a backup taken. `pfm uninstall` removes only pfm's block and the wrapper.

- `pfm install --yes` also writes pfm's Herdr key bindings into Herdr's config, inside a `# >>> pfm herdr keys >>>` block that owns the `[keys]` table: `prefix+i` and `prefix+m` switch to the previous and next workspace (pfm's spaces), and `prefix+a` opens a new tab running the pfm picker in the active workspace. Set your own bindings in `herdr.keys` of `pfm.config.json` (machine file only), Herdr's `[keys]` table as JSON: each action you name replaces pfm's binding of it, `null` removes pfm's binding, and a `command` entry replaces pfm's command of the same `key` or adds one, while an entry holding only `key` removes pfm's command of that key. For example `"herdr": {"keys": {"previous_workspace": "cmd+shift+up", "command": [{"key": "prefix+a"}]}}` moves the previous-workspace key and drops pfm's new-chat key; the next `pfm install --yes` rewrites the block (TOML comments are not carried). A hand-written `[keys]` table that already says exactly what the block says is adopted into it; one that differs stays yours, and when it lacks a pfm mapping `pfm doctor`'s `herdr-keys` row warns, naming each one to add to that table yourself. A running Herdr applies the new keys at `herdr server reload-config` or its next start.

- `pfm install --yes` also adds pfm's Herdr settings to Herdr's config where it lacks them: `onboarding = false`, so Herdr's first-run onboarding does not greet you. A key your config already sets keeps your value. Change or add values in `herdr.settings` of `pfm.config.json` (machine file only), Herdr's config as JSON, a `null` dropping pfm's default: `"herdr": {"settings": {"onboarding": null}}`.

- Herdr resumes a restored pane with `pfm chat open {session id}`. To opt out, set `resume_agents_on_restore = false` under `[session]` in Herdr's own config.

- Optional, VS Code: these bindings in VS Code's `keybindings.json` (**Preferences: Open Keyboard Shortcuts (JSON)**) send Herdr's prefix, Ctrl+B (`\u0002`), then `i` or `m` into the focused terminal, so Cmd+Shift+Up and Cmd+Shift+Down walk the Herdr workspaces. They live in the client's user keybindings, so they also reach every Remote-SSH window; off macOS, choose a free key in place of `cmd`.

  ```json
  [
    { "key": "cmd+shift+up", "command": "workbench.action.terminal.sendSequence", "args": { "text": "\u0002i" }, "when": "terminalFocus" },
    { "key": "cmd+shift+down", "command": "workbench.action.terminal.sendSequence", "args": { "text": "\u0002m" }, "when": "terminalFocus" }
  ]
  ```

---

## 2. Build from source — `pfm` only

<!-- fresh-install: CI runs this block as written (scripts/fresh-install-test.sh) -->
```bash
REPO=rezzminator/professor
SOURCE_DIR="$HOME/.professor"
TAG=$(git ls-remote --tags --sort=-v:refname "https://github.com/${REPO}.git" 'v*' \
  | grep -v '\^{}' | head -1 | sed 's#.*/##')
git clone "https://github.com/${REPO}.git" "$SOURCE_DIR"
git -C "$HOME/.professor" checkout "$TAG"
git -C "$HOME/.professor" submodule update --init
mkdir -p "$HOME/.local/bin"
GOPROXY=https://proxy.golang.org go -C "$HOME/.professor/pfm" build -trimpath -ldflags "-X main.version=$TAG" -o "$HOME/.local/bin/pfm" ./cmd/pfm
```

Set `GOPROXY` to a Go module proxy reachable from your network. The source path needs Go **1.27.5 or newer**, the floor declared by `pfm/go.mod`, and access to the module host or proxy. The tag lookup and explicit checkout keep the source and the binary on the same latest release; if the source directory already exists, fetch and check out that tag there instead of cloning over it. `git submodule update --init` checks out the plugins under `plugins/` at the commits that tag pins, after the checkout, so they match it: a plain clone leaves every plugin directory empty, `make -C pfm host-install` builds engine-sync from `plugins/engine-sync`, and a machine set to `"claude.pluginSource": "checkout"` installs every plugin from its checkout there ([Contributing from a clone](#contributing-from-a-clone)). Run it again after every later checkout or `git pull` of the clone.

After the source build, run the same two commands as the binary path, from inside the clone — that is how `pfm install` records it as your source repository, which `pfm init` and `pfm update` both read:

<!-- fresh-install -->
```bash
cd "$HOME/.professor"
pfm install
pfm install --yes
```

Same eight base surfaces, the same optional VS Code surface, and the same rc-97 gate. The clone is what makes the [engine-sync binary](#the-engine-sync-binary) a requirement: produce it before the `pfm install --yes` above. Then [verify the install](#verify-the-install).

---

## 3. Full Professor adoption — the discipline layer

Everything above, plus `CLAUDE.md`, per-project agents, commands, docs scaffolding, and the whole pipeline. `pfm init` scaffolds the project layer once, with template tokens intact and per-file baseline pins; the Claude-guided interview then records your answers in `.professor/manifest.json` `tokens`, runs `pfm init --render` to fill the install-time tokens once, and adapts the roster and structure of those local files in place. Updates never re-render. Nothing here duplicates what paths 1/2 already do.

**Prerequisites:** Claude Code CLI, logged in. The [engine-sync binary](#the-engine-sync-binary), because this path runs from a clone. A git repository — if the project isn't one, Claude asks before `git init`. `jq` — required by the host installer and several hooks (`brew install jq` / `apt install jq`). `rumdl` — the markdown lint/format engine behind `/law:markdown` and the format hook; `pfm install` provisions it, and `pfm doctor` carries its row. Optional, per opt-in: `tmux` (host fleet), `gh` (the machine-global `/h:gh` git-host bridge). Ten to fifteen minutes of your attention.

Before `pfm init`, the host install must [verify](#verify-the-install) with no FAIL row. Initialize the target project, then follow the path printed by `pfm init`:

```bash
cd /path/to/your-project
pfm init .
claude
```

Type `/pfm:init` in Claude, or tell it to read the printed `docs/SETUP.md` path and execute its **Install interview** section. Claude interviews you — structure, stack, compliance frame, persona, and host extras — shows the full write plan, waits for you to type **"go"**, then applies it: records your answers in `.professor/manifest.json`, fills the install-time tokens once through `pfm init --render`, adapts the scaffolded local files to your roster and structure, and deploys and pins per-project agents. Ten to fifteen minutes, commits nothing.

**Guarantees, stated by the installer up front:**

- Never commits, pushes, or runs `git add` — files only; you review and commit.
- Never overwrites an existing project file by default — `pfm init` reports `CONFLICT` and leaves that path unpinned; `--force` is the explicit overwrite choice.
- Never installs an opt-in piece — Codex, statusline, hooks, host fleet — without an explicit yes.
- Never touches a path outside the plan.

**Full protocol:** [`docs/SETUP.md`](./docs/SETUP.md) — the interview questions, pre-flight checks, existing-doc re-homing rules, generation steps, and verification. [`docs/PLACEHOLDERS.md`](./docs/PLACEHOLDERS.md) is the substitution law. Read both before writing any file.

## Verify the install

An install line says what the install did, never the state it reached: `ok`, `skip` and the closing `summary` line can all print over a missing capability. `pfm doctor` reads the state. Run it after every install, update and fix, from the clone (or any directory when you have none), then read the exit code and the rows:

```bash
pfm doctor; echo "doctor exit=$?"
```

| Exit | Last line | Means | Next |
| --- | --- | --- | --- |
| 0 | `doctor: clean` | Every check passed | Done. Inside an adopted project the last line may read `machine checks clean; project_updates warnings=N`: see [Updating](#updating). |
| 1 | `doctor: warnings=N` | Warnings only: the host works, something on it is degraded or unchecked | Read every `WARN`, `UNVERIFIED` and `UNSTAMPED` row; each names its fix. Fix what you use, then run `pfm doctor` again. |
| 2 | (usage text) | A flag pfm does not know | Rerun as `pfm doctor`. |
| 3 | `doctor: failures=N` | At least one `FAIL` row: required state the install did not reach, or a required dependency unavailable | Fix every `FAIL` row before using pfm (`pfm update` rolls back on one), then run `pfm doctor` again. |

The rows a fresh host most often shows, and what to do about each:

- **`dep {name} path=(none) MISSING optional — install: {hint}`**: an optional tool is absent. That is neither success nor failure, and it is not counted: the host runs without what the tool unlocks, and the row's hint is how to get it. `herdr` unlocks Herdr panes and the Herdr theme surface ([Optional: Herdr](#optional-herdr)); `uv` lets `pfm install` provision `rumdl`; `rumdl` is the markdown lint and format engine behind `/law:markdown` and the format hook; `go` builds `pfm update`'s new binary; on Linux `systemctl` and `systemd-run` run the scheduler units and give chats the MCP service spawns their own scopes; `script` runs terminal-backed commands; `sudo` lets install write and clean root-owned managed files; `getent` (Linux) or `dscl` (macOS) finds your login shell for Herdr; the Claude Code, Codex and OpenCode CLIs are the engines you chat with. Install a tool only when you want what it unlocks, then rerun `pfm install --yes`.
- **`deps_since_install WARN appeared since the last install, not yet wired: {names}`**: an optional tool arrived after the last install, which wires a tool only when it finds it. Run `pfm install --yes`.
- **`pfm_build`**: the running pfm against the clone's `VERSION` and `HEAD`. `ok` is current, a release binary at its release `VERSION` included; `BEHIND` (the pfm you run is older than the clone, so code the clone carries is absent), `AHEAD` (the clone is older), `DIVERGED`, `UNSTAMPED` (a build with no version stamp) and `UNVERIFIED` (the comparison could not run) are warnings, never read as current: a failure here would roll back a `pfm update` that left the binary behind a clone already past its target. The row prints its fix, `make -C {clone}/pfm host-install` ([Building and restoring the host binary](#building-and-restoring-the-host-binary)); for `AHEAD`, update the clone first.
- **`system-prompt claude[N]`**: the fleet prompt mode per account. `mode=professor ok` carries it; `mode=production ok (default professor needs a Professor clone; …)` is a host with no clone, where the default carries nothing; `WARN mode=professor` means the prompt is not there to carry: run `pfm install --yes` from the clone; `WARN mode=production: fleet prompt built but not injected` means `claude.systemPrompt` is `"production"`: set it to `"professor"` or remove it ([What every Claude launch carries](#what-every-claude-launch-carries)), then reload each running chat.
- **`theme {name} is not installer-owned`** (`theme-unowned`): a theme file pfm did not write blocks that theme's VS Code colour theme. Move the file aside, then run `pfm install --yes`.
- **`vscode installed at {roots} but the professor extension is not linked`** (`vscode-unlinked`): run `pfm install --yes --vscode` if you want the extension, then reload every VS Code window.
- **`herdr-keys: WARN`**: Herdr's config lacks a binding of pfm's keymap with your `herdr.keys` merged over it, or pfm's block is out of date ([Optional: Herdr](#optional-herdr)); the row says whether `pfm install --yes` fixes it or the hand-written `[keys]` table needs the named mappings.
- **`herdr macOS lifetime fix (#5236) UNVERIFIED`** (`herdr-lifetime`): no Herdr release is known to carry the macOS lifetime fix, so nothing on this host can repair it; silence it by its ID once you have read it.
- **`remote_control claude[N] BLOCKED: {reasons}`** (`remote-control`): `claude.remoteControl` is on but a setting named in the row stops Remote Control. Remove that setting, set `claude.remoteControl` to `false`, or, to keep the switch on while the blocker stays, silence the row by its ID.
- **`git_push`** (`git-push`) **and `leak_terms`** (`leak-terms`): whether this host can push to the clone's GitHub origin, and whether the pre-push leak gate has its denylist. A contributor follows [Contributing from a clone](#contributing-from-a-clone); a host that never pushes silences both by their IDs.

A warning that carries an ID in parentheses above prints `don't want this? add "{id}" to doctor.ignoreWarnings in {config}`; that key silences it and the row then reads `IGNORED`. A project you no longer keep in sync on this host goes in `doctor.ignoreProjects` as its absolute root path; its update row then reads `IGNORED`. A plugin whose health this host should not judge goes in `doctor.ignorePlugins` by name, without its marketplace; it then prints one `IGNORED` row and counts no warning or failure. A managed project no chat has run in yet joins the installed project list once its parent directory is in `projects.searchDirs`, a list of absolute directories.

## Contributing from a clone

Only a host that builds `develop` or pushes to this repository needs this section; [CONTRIBUTING.md](CONTRIBUTING.md) holds the branch, build and test rules.

### Build `develop` (an alpha)

`develop`'s `VERSION` ends `-alpha`, which only sets pfm's default log level (debug). Which plugins a machine runs is the machine setting `"claude.pluginSource"` in `pfm.config.json`: `"release"` (the default) installs them from GitHub, `"checkout"` installs them from their checkout under `plugins/`. A source install of `develop` that works on the plugins sets `"claude.pluginSource": "checkout"`, and then the submodules must be initialised. An uninitialised one is a `pfm doctor` FAIL: `submodule plugins/{p} is not initialised in {clone}: run git submodule update --init plugins/{p} there`; it is a warning while the renamed plugin that `{p}` replaces is still installed, as after a `pfm update` that brought the submodule. Path 2's clone, then:

```bash
git -C "$HOME/.professor" switch develop
git -C "$HOME/.professor" submodule update --init
make -C "$HOME/.professor/pfm" host-install
cd "$HOME/.professor"
pfm install --yes
```

`make -C pfm host-install` needs Go; it builds and links engine-sync from `plugins/engine-sync`, builds crosschat from `plugins/crosschat`, the engine every `pfm chat` verb on it needs, and builds, checks and swaps in pfm. After every `git pull` on `develop`, run the last four lines again, then [verify](#verify-the-install).

### Push

1. Arm the pre-push leak gate as [CONTRIBUTING.md](CONTRIBUTING.md#build-and-test) says.
2. Let git push with `gh`'s login: `gh auth setup-git --hostname github.com`. Without a credential helper for github.com, git falls back to `GIT_ASKPASS`, which an editor may answer with another GitHub account. `pfm doctor`'s `git_push` row then reads `ok {owner}/{repo} user={login} push=true`; a `WARN` names the account git would push as and the fix.
3. Write the leak gate's private denylist, `scripts/leak-terms.txt` in the clone. It is gitignored on purpose: a tracked file would publish the names it hunts. One lowercase regular expression per line, matched case-insensitively; `#` starts a comment. The terms are the names that must never ship from this host: ask the user for them (their username, host names, employer and client names). Arm a term only once `git -C "$HOME/.professor" grep -iE '{term}'` finds nothing, or every push is refused. Add one `!identity {address regex}` line per address this host commits under (`!identity you@example\.com`, an invented address): the gate matches every new commit's author and committer address whole against them and refuses a commit made under any other address, such as an employer's. `pfm doctor`'s `leak_terms` row reads `ok {path} terms=N identities=M` once it is usable; `ABSENT`, `EMPTY` (no usable term), `NO-IDENTITY` (no `!identity` line), `BROKEN` (an unknown `!` directive) and `UNREADABLE` each mean the pre-push gate refuses every push.

### The fence

`.claude/scripts/dev.sh iso …` and `.claude/scripts/test.sh` run builds and tests in a Docker container; [`docs/dev/isolated-dev-foundation.md`](docs/dev/isolated-dev-foundation.md) is the deep doc.

- Any Linux Docker daemon works, whatever distribution it names itself: Docker Desktop gets the `desktop` profile, any other Linux daemon `native`. A daemon that is not Linux is refused.
- On a network that blocks the upstream module proxy, npm registry or Ubuntu apt mirror, name a reachable one in `infra/fence/.env` in the main checkout (gitignored), one `KEY=value` per line, `#` comments allowed; on a network whose TLS interception proxy re-signs HTTPS with a private root CA, name an absolute path to a PEM file of its CA certificates there. It accepts exactly `PFM_GOPROXY`, `PFM_NPM_REGISTRY`, `PFM_APT_MIRROR` and `PFM_EXTRA_CA_CERTS`, for example `PFM_APT_MIRROR=https://mirror.example/ubuntu` or `PFM_EXTRA_CA_CERTS=/etc/corp/root-ca.pem`; any other key stops the run with the line named. A variable already set in the environment wins over the file, and changing a value rebuilds the image. See [Mechanics](docs/dev/isolated-dev-foundation.md#mechanics).

## What gets written where

One writer per surface — the law that keeps the two installers from fighting over the same file.

| Surface | Written by | Paths |
| --------------------------------------------------------- | ------------------------------------------------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Host fleet wiring | `pfm install` — the only writer | `{clone}/pfm.config.json`, `~/.local/share/pfm/install/`, `~/.claude/commands/`, `~/.claude/skills/`, `~/.agents/skills/`, the systemd/launchd scheduler and status-line source units, the Linux chat-memory service when `chat.memoryLimitGB` is set, `~/.codex/{prompts,skills,agents,hooks.json}`, one `~/.zshrc` line, pfm's marked blocks in Herdr's `config.toml` when Herdr is present, and the opt-in VS Code user/remote `settings.json`; Claude hooks, status line and MCP ride managed non-query launches; query launches omit them |
| Claude managed cleanup | `pfm install` | `/etc/claude-code/managed-settings.d/pfm.json` on Linux, `/Library/Application Support/ClaudeCode/managed-settings.d/pfm.json` on macOS; uses `sudo -n` when direct write is unavailable. Without cached credentials, install warns and prints the command to run. The drop-in holds `cleanupPeriodDays` and `"prependPlugins": []`; an existing `prependPlugins`, here or in another managed source, is left alone. |
| State and cache databases | The operator, using `pfm doctor` fixes | `~/.local/state/pfm/pfm.db` and `pfm-cache.db` beside it; close chats and stop services before moving an old database and its WAL/SHM siblings. |
| Claude shared store and account links | `pfm install` | Missing store entries are created in `~/.claude`; each account links every shared entry there. Existing contents are kept. |
| Claude plugins | `pfm install` through `claude plugin install` | Installed once through the selected primary account; `settings.json` and `plugins/installed_plugins.json` resolve to the shared store. A failed plugin command keeps its writes and reports the failure. |
| Project discipline layer | `pfm init` scaffolds and pins; the interview owns later local adaptation and writes every `CLAUDE.md` with `/law:claude-md write` | `CLAUDE.md`, `.claude/`, `docs/`, `.professor/`, per-project `CLAUDE.md` + `.claude/` |
| Host-level opt-ins chosen during the interview | `pfm install`, invoked on your behalf | Lands inside the host-fleet surfaces above — the interview never writes them directly |
| Themes, the Professor profiles (default; `--skip-themes` opts out) | `pfm install` | `~/.claude/themes/{profile}.json` for every profile directory in `templates/themes/`, their whole copies under `~/.local/share/pfm/install/themes/`, and one VS Code colour theme each in the Professor extension's `themes/`; exact ownership is recorded in the install ledger |
| Headless browser | The professor plugin's `headless-chrome` tool server, at a chat's first browser call | `~/.cache/professor/headless-chrome` (under `XDG_CACHE_HOME` when set): the pinned browser and one folder per browsing chat, removed when that chat ends; npx keeps the pinned chrome-devtools-mcp in npm's own cache |
| MCP client registrations and crosschat's settings | `pfm install` | pfm serves no MCP tools: the chat tools are the crosschat plugin's. Install leaves crosschat's binary, at the installed plugin's version, behind `~/.local/share/crosschat/bin/crosschat`: the plugin's launcher downloads it from its GitHub release and keeps a build that version already has. Claude receives `mcp.thirdParty` through `--mcp-config` on managed non-query launches; query launches omit it, and install writes no entry into any Claude MCP registry. Codex receives the owned `crosschat` `mcp_servers` entry in `config.toml`. `~/.config/crosschat/settings.json` names pfm's accounts and launchers, so a chat started through crosschat's `new` lands on the named account with pfm's launch line; homes you name there yourself stay. Where Claude Code has the Harvester plugin enabled, install also registers its MCP server as `harvester` on each other engine present (Codex `mcp_servers`, OpenCode `mcp`), takes its own entries back once the plugin is disabled or uninstalled, and leaves a registration you made yourself. The professor plugin brings `headless-chrome` to Claude alone. |

`pfm install --config-dir DIR` retargets the `~/.claude`-rooted writes to a different config directory — the only supported override.

### Codex homes are config-owned

An explicitly empty `codex.homes` array in the PFM machine config is authoritative: `"homes": []` means no Codex home even if `~/.codex` exists and contains credentials. Non-empty entries may use `~` or `$HOME/` and must name authenticated homes:

```json
{
  "version": 2,
  "codex": {
    "homes": [{ "id": 1, "home": "~/.codex" }]
  }
}
```

With an empty list, PFM does not fall back to the default home or write its Codex mirrors, configuration defaults, or hooks. If `ask.engine` is explicitly `codex`, select a configured engine there or remove that override; an explicit engine with no accounts is a configuration error. An omitted `ask.engine` is chosen from the available roster.

### omp on another Mac

One command sets up [omp](https://omp.sh) the way Professor runs it on a Mac that has none of it: the command-line tools (Homebrew must be there), Claude Code, omp at the version Professor's prompt is cut from, Herdr, this clone in `~/.professor`, the config and `pfm install`:

```bash
curl -fsSL https://raw.githubusercontent.com/rezzminator/professor/develop/scripts/setup-mac.sh | bash
```

Close every `claude` first: Claude's account files in `~/.claude` move to `~/.cc/1`. It ends with one `ok` or `MISSING` line per part and the logins left to you; it copies no login. An existing `pfm.config.json` and omp `config.yml` stay. Rerun it to update, in place of `omp update`, which moves omp past that version.

### More than one omp account

omp's own directory, `~/.omp/agent`, is account 1. `omp.homes` in the PFM machine config adds accounts beside it, each with a login of its own:

```json
{
  "version": 2,
  "omp": {
    "homes": [{ "id": 2 }]
  }
}
```

1. Add the entry and run `pfm install --yes`.
2. Start an omp chat from the picker: it now asks which account. Choose 2.
3. Log in there with `/login`. That login stays with account 2.
4. Look at the model in the status line. Before its first login omp may have opened the chat on another provider it found credentials for, such as Amazon Bedrock through your AWS profile (a model named `us.anthropic…`), which bills there. The chat keeps that model after `/login`: pick yours with `/model`, or start a new chat.

Without a `home`, account N lives in omp's own profile N, `~/.omp/profiles/N/agent`, so `omp --profile N` is the same login. Every account shares account 1's chats, settings and look, so a chat can be resumed on another account. How it works: [docs/design/engines/omp-accounts.md](docs/design/engines/omp-accounts.md).

### omp's settings

`pfm install --yes` also sets omp's own settings: the look Professor's status lines need, agents that may start agents 8 levels deep, 64 agents at once over the whole tree and a few more. A value you set in omp stays. Change or add values in `omp.settings` of `pfm.config.json` (machine file only), which wins over both; `null` leaves a key to omp: `"omp": {"settings": {"task.maxConcurrency": 16, "tui.screen": null}}`. The shipped values are in `example.pfm.config.json`.

---

## Updating

Each tier has one source of truth and one update mechanism:

| Tier | Truth | Staying current |
| ----------------------------------------------------------- | ---------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Machine-global commands, agents, and skills | Blueprint originals | `pfm update` advances the tagged source clone, rebuilds the binary, runs `pfm install --yes`, and refreshes the registry symlinks. It rolls back if replacing an owned binary fails, if `pfm install --yes` after staging fails (including a host-check BLOCK, exit 4), or if the post-update doctor reports any failure (exit 3, whatever it reported before) or cannot run. Warnings never block it, and it reports newly introduced warnings. A stopped or rolled-back update exits 5. |
| Project files (`CLAUDE.md`, `.claude/**`, docs, scripts) | The local files | `pfm init` scaffolds them once (`pfm update adopt` pins an install that predates scaffolding). `pfm doctor --project-updates` reports template deltas with the upstream diff under each `UPDATED` row; you carry what applies into the local file, keep your own edits, then pin it. |
| Engine mirrors (`AGENTS.md`, `.codex/**`, OpenCode outputs) | Generated from local project files | Never edit them by hand. Rebuild or verify them with their compiler, including `engine-sync codex build` and `engine-sync codex check`. |

A fresh clone of the blueprint itself carries none of these outputs — `AGENTS.md`, `.codex/**`, `.opencode/**` are generated, never tracked (see [`.gitignore`](.gitignore)). Opening it in Claude Code first generates them via the engine-sync plugin's `Stop` hook; opening it in Codex or OpenCode before that first Claude turn needs `engine-sync codex build .` and `engine-sync opencode build .` run once by hand. `pfm install` compiles the machine-global `.toml` twins the same way (`engine-sync global`), into each Codex home's `agents/` — never into the clone.

**Before `pfm update` on a clone host, confirm the engine-sync binary exists** (`test -x ~/.local/share/engine-sync/bin/engine-sync`; the steps that produce it are under [The engine-sync binary](#the-engine-sync-binary)). The update ends in `pfm install --yes`, which refuses without it, and the update then rolls back. A host updating from a release that compiled Codex output in-process has no such binary yet, so install the plugin first; the binary you run today does not need it.

**Read every release you skipped before you update.** `pfm version` names the installed release; each later `releases/vX.Y.Z.md` up to the target is one release's changes, and its `#### → For:` lines are what that release asks of you, each marked `before update`, `after update` or `per project` (the grammar is `docs/RELEASE.md` § Release notes). A release whose note carries `#### → Stop:` is a required stop: update to it first, finish its actions, then continue. Read all of them first — five versions behind is five files — and merge their actions into one list, a later release's action superseding an earlier one on the same surface. Then run `pfm update` and work through the list; `pfm update` prints the release-notes files it moved past once the source has advanced.

### Building and restoring the host binary

`make -C pfm host-install`, run in the clone, first builds engine-sync from `plugins/engine-sync` and links it at its stable path, so the clone needs that submodule (`git submodule update --init`; without it the target stops with that line). It then builds and smoke-tests the new pfm binary, stamped with the clone's `VERSION`, and runs its `pfm install --check` before the atomic swap. That check covers host checks, existence of an explicit `--config`, required dependencies, and the scheduler, then stops before the config seed and the installer's own plan pass; exit 0 does not promise that `pfm install --yes` will not refuse. Any refusing check keeps the installed binary untouched. A host-check refusal prints each blocking row's fix; for any other refusal, build with `make -C pfm build` and run the built binary's doctor for the fixes. Then retry. `SKIP_INSTALL_CHECK=1` explicitly skips this check; `FORCE=1` controls only the downgrade guard.

The swap keeps the previous binary as `pfm.prev`. `make -C pfm rollback` restores it atomically, then reruns that restored binary's `install --yes`, and reports a failed install with the next command to inspect. `make install` sweeps stale processes after the swap.

The project flow is deliberately non-destructive:

1. Run `pfm doctor --project-updates` for a report only (exit 0 no review or failure, 1 review, 3 failure). After a successful machine update, bare `pfm update` appends the same report, including the retired-name scan, when run inside a managed project. Outside one it prints `NOT-MANAGED` and asks you to run `pfm doctor --project-updates` inside each adopted project. Besides the template rows, the report ends in a `RETIRED-NAME` section: a count, then one `path:line` row per hit. It scans the project's own text files: Git-tracked and unignored files in a Git worktree, otherwise a directory walk excluding dependency, build and cache directories. Pinned files with a non-CURRENT template status are excluded because their report rows already cover them; CURRENT pinned files remain scanned for local retired references. A name the project defines itself (its own command, agent or skill file) and a match inside a URL are not hits. The baseline ledger, `AGENTS.md`, generated `.codex/**` outputs and `.opencode/**` are excluded; hand-written `.codex/config.toml` remains scanned. It looks for a command, agent, skill, phase, tool or path name Professor has retired. A hit means your file still names something that no longer exists: edit that reference to the successor the row prints (`now {successor}`), or delete the reference when the row says `no successor`. An `UNREADABLE` row names a file or directory the scan could not read, or a failed file enumeration; the report is incomplete until you resolve it, and the exit code is 3. Text files are scanned line by line with an 8 MiB per-file byte cap (plus one sentinel byte to detect excess) and a 4 MiB line cap. Either limit ends that file's scan with an `INCOMPLETE` coverage row; the incomplete line and later text are not matched, and earlier hits remain. That gap alone does not cause exit 3; a report with only open gaps ends `INCOMPLETE`, not `clean`, even at exit 0. Inspect the unscanned text, then close reviewed coverage with `pfm update accept <path> --coverage --reason "<why>"`; the report retains the accepted gap and reason. `pfm update accept --undo <path> --coverage` reopens only that gap, preserving independently accepted hits. Read failures must be repaired, not accepted.
2. Review each template status: `UPDATED`, `NEW`, `GONE-UPSTREAM`, `MOVED`, or `LOCAL-DELETED`. For each `UPDATED` item, read the upstream diff and the commits listed under it, carry what applies into the local file, and keep the project's own edits. `MOVED` names a renamed template and its new local path: keep your file, move it to that path, then run the row's `pfm update pin --template <new-template> <new-local>` and `pfm update drop <old-local>` commands. Do not delete it as though it were `GONE-UPSTREAM`. `NEW`, `GONE-UPSTREAM`, and `LOCAL-DELETED` print their own adoption or cleanup action.
3. Accept a reviewed file with `pfm update pin <local>`. Adopt a new template mapping with `pfm update pin --template <template> <local>`; forget an obsolete mapping with `pfm update drop <local>`; silence a template you will never take with `pfm update ignore <template>...`. A version kept apart from an upstream change on purpose is `pfm update pin <local> --keep "<what you did not take, and why>"`; a retired-name mention that must stay is `pfm update accept <path> --reason "<why>" [--name <retired-name>]` (`pfm update accept --undo <path> [--name <retired-name>]` removes the rule; plain `accept` closes only `RETIRED-NAME` hits; reviewed `INCOMPLETE` coverage requires `pfm update accept <path> --coverage --reason "<why>"`, and `pfm update accept --undo <path> --coverage` reopens only coverage. `--coverage` and `--name` are mutually exclusive). Both stay on record in the report and neither counts as review.
4. Re-run `pfm doctor --project-updates` until it exits 0 and ends `clean`; every row is closed by one of these verbs, never left open. Rebuild opted-in engine mirrors from the resulting local source files.

No update regenerates scaffolded project files, replays the interview, or performs a three-way merge. See [`docs/SETUP.md`](docs/SETUP.md#staying-current) for the complete workflow.

---

## Uninstall

**`pfm`:** `pfm uninstall` removes installer-owned links and theme files, the source-fetched skill store `~/.local/share/pfm/install/skills/` and its links in `~/.claude/skills/` and `~/.agents/skills/`, and restores pre-install backups. It also takes back what install wrote into Claude's settings and plugin records: every `{plugin}@professor` entry in `enabledPlugins` and `plugins/installed_plugins.json`, the `professor` record in `plugins/known_marketplaces.json` with Claude's copies under `plugins/cache` and `plugins/marketplaces`, and the pfm-owned directory marketplace `~/.local/share/professor-dev`; plugins and marketplaces you named yourself stay. Locally modified themes are preserved and reported. See `pfm uninstall --help`.

**The discipline layer:** no uninstall command exists anywhere in `templates/` or the shipped commands. Removing it is a manual `git` operation on your side — revert the install commit, or delete the written paths from the ownership table above.
