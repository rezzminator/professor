# pfm home

Where pfm keeps its own configuration and state. Nothing here belongs to one engine: Claude, Codex, OpenCode and omp all read and write through these files, so none of them lives under an engine's config dir. How the Claude launch reads this config is in [claude-launch.md](claude-launch.md); the read-only host detectors and their operator fixes are in [host-checks.md](host-checks.md).

## Contents

- [Decisions](#decisions)
- [pfm.config.json](#pfmconfigjson)
- [example.pfm.config.json](#examplepfmconfigjson)
- [State databases](#state-databases)
- [Other state](#other-state)
- [Herdr picker wiring](#herdr-picker-wiring)
- [pfm doctor checks](#pfm-doctor-checks)

## Decisions

- **One config file, next to the framework.** The machine config is `{clone}/pfm.config.json` — `~/.professor/pfm.config.json` on a standard install — where anyone who opens the framework finds it. It is gitignored; it is never a template.
- **The config is the only source of launch defaults.** Every interactive harness launch takes its values from `pfm.config.json` (per-account entries override machine-wide ones). A per-launch choice — a picker toggle, a `pfm chat new` flag — changes that one launch and never becomes a default. `pfm headless exec` reads no launch value from it ([claude-headless.md](claude-headless.md#decisions)).
- **pfm state lives in pfm's state dir.** Both databases default to `~/.local/state/pfm/`, their paths are config keys, and no pfm file lives under `~/.cc` or any other engine dir.
- **Authoritative state and derived cache stay two files.** The cache can be deleted and rebuilt from transcripts at any time; the state cannot. Two files keep that line physical.

## pfm.config.json

- **Path:** `{clone}/pfm.config.json`, where `{clone}` is the recorded source repo (`~/.local/share/pfm/install/source-repo`). The `--config PATH` flag and the `PFM_CONFIG` environment variable override it; the fence sets `PFM_CONFIG` because its worktree mount is read-only.
- **Ignored by git:** `/pfm.config.json` in the repo's `.gitignore`.
- **Project scope:** the same file name at a managed root, `{root}/pfm.config.json`, is tracked in the adopter and sparse: only `envs`, `harnessPrompt` and `claude.settings` count there, layered per key shipped defaults < machine file < project file < a caller's flags ([workbench.md](workbench.md#project-pfmconfigjson)). When the root's file is the machine file (the Professor clone root) it is read once as the machine file. A leftover `pfm.settings.json` is not read; launch and `pfm doctor` warn to move its keys.
- **Written by pfm** only at the resolved path: `pfm config init` and the installer's log-default insertion.
- Harvester owns its separate XDG configuration; `HARVESTER_CONFIG` overrides its default path. `pfm config init` and `pfm config show` do not manage Harvester settings.
- **Created by `pfm install`** from `example.pfm.config.json` when absent; an existing file is never overwritten. Keys a newer pfm adds are reported by `pfm doctor` as `missing key … (default …)`, not written silently.
- **Blocks:** `accounts` (the Claude account roster: `id`, `configDir`, per-account overrides), `chat` (the birth backend, below), `herdr` (`keys`, below), `claude` (every Claude launch setting — the full list is [claude-launch.md § Config keys](claude-launch.md#config-keys)), `codex`, `opencode`, `omp` (`homes`: [omp-accounts.md](omp-accounts.md); `settings`, below), `mcp`, `tmux`, `state`.

### accounts

With no configured roster, `config.Defaults` supplies account 1 at `~/.cc/1`, whether or not it has credentials, plus discovered numeric `~/.cc/{n>1}` directories whose `.credentials.json` has a nonempty `claudeAiOauth.accessToken`. Discovery sorts by numeric id and records skipped candidates. The store is `~/.claude`, never an account directory. `config.DefaultAccountDir` owns the conventional path.

An account's `claude.settings` (`{"accounts":[{"id":1,"configDir":"~/.cc/1","claude":{"settings":{"apiKeyHelper":"…","env":{…}}}}]}`) is laid over the machine's `claude.settings` on that account's Claude launches alone, the way a project's is: its keys win whole, `env` merges variable by variable, `hooks` per event. Keys one account must carry and another must not (a gateway's `apiKeyHelper` and `env.ANTHROPIC_BASE_URL`) go there, so every account's `settings.json` stays a link to the shared store. It must be a JSON object, its `env` and `hooks` objects, its `env` naming no reserved variable; `pfm config` writes keep it on its account.

The jail's `PFM_CLAUDE_ROOTS` replaces discovery inputs. With a nonstandard root list, each root's parent becomes an account directory, with IDs assigned in list order and no extra `~/.cc` discovery. Empty roots or the single standard `~/.claude/projects` root use the default roster rule.

An explicit roster validates positive unique IDs, absolute or home-relative paths, and unique cleaned directory strings. Errors are prefixed `config {path}: accounts:`:

- `entry {n} id must be positive` or `duplicate id {id}`.
- `entry {n} configDir: must not contain NUL`, or `must be absolute or start with ~/ or $HOME/, got {value}`.
- `entry {n} configDir {dir} duplicates entry {earlier}`.

An entry naming the store loads; `account-is-store` blocks it and directs the operator to point its `configDir` at the account's default directory. Physical aliases to the store or into it are also blocked by `account-is-store`. A symlinked account directory resolving outside the store is accepted. Launch refuses a missing directory with `run pfm install`, and a file or a directory resolving into the store with `run pfm doctor`. It also refuses a dangling link, naming its inspection error, and an unknown roster ID ([claude-launch.md](claude-launch.md#checkconfigdir)).

### chat

`chat.backend` picks where a new Claude chat is born: `auto` (default), `tmux` or `herdr`. An explicit `--backend` on `pfm chat new` outranks it; the rules `auto` follows, and what a forced `herdr` does when no Herdr server runs, are in [claude-launch.md § The Herdr seat door](claude-launch.md#the-herdr-seat-door). Any other value, the empty string included, is refused with `config {path}: chat.backend must be auto, tmux or herdr`; a key set in the file reports source `file` in `pfm config show`, an absent one the default. It lives in `pfm/internal/config/chat.go` and the example file.

### crosschat

No key picks the engine under the chat verbs: a verb that moved onto crosschat runs there alone. pfm runs `$CROSSCHAT_BIN`, else the build `make -C pfm host-install` puts at `~/.local/share/crosschat/bin/crosschat` (`$CROSSCHAT_HOME` moves it); one that is missing or broken fails the verb and `pfm doctor`, naming that command. The retired keys `chat.router` and `chat.crosschat_bin` are ignored in an old file.

### chat.herdrTabStatus

`chat.herdrTabStatus` controls sole-chat Herdr tab labels, each `{mark} {name}`: `emoji` (default), `text`, or `off`. The `{name}` of a label, never its `{mark}` nor the chat's stored name, loses every emoji Herdr and terminals measure differently (`herdr.TabBase`): a narrow character with U+FE0F (`🕵️`) and anything joined by U+200D (`🧑‍🏫`); a wide one (`🎨`) stays, and a name of nothing else is kept whole. Any other value is refused with `chat.herdrTabStatus must be emoji, text or off`. Colour carries status; steady activity (working, done) never animates, and only blocked (asking the user) and error (broken, needs the user) flash. The default emoji markers (`defaultTabGlyphs`) are working 🔵 and idle ⚪ (still), blocked 🔴↔⭕, done 🟡 (still), error 🟥↔❌, dead ⬛ (still), unknown ❔ (still). Done is finished output not yet seen: `reconcileTab` maps an inspected idle chat whose pane Herdr reports as done and is not focused (`pane.Focused`) to done, and the first focus on any pane of the tab shows it idle; Herdr owns that seen state and pfm keeps no completion memo. A state of several frames plays them in order, one per 500 ms wall-clock tick (`herdr.TabTick`), so every painter shows the same frame: only blocked and error animate, and working, done, idle, dead and unknown are exactly one still frame, a theme included (`herdr.ValidTabStateFrames`); every default marker occupies two display columns. The label's name is truncated against the state's widest frame, so it never shifts between frames, and a label caught on any frame of its state is pfm's own, never a user rename. The painter keeps ticking while any decorated tab is shown and renames a tab only when its wanted frame differs from its label. The theme in force overrides any state's frames through its profile's `surfaces.herdr.tabGlyphs` (`templates/themes/README.md`), read from the theme sync's state on every paint; a profile without a `done` key draws the default single 🟡 frame, and a profile giving a steady state more than one frame fails the theme check naming the state and the rule. Text fallback uses `[W]`, `[I]`, `[B]`, `[C]`, `[E]`, `[D]`, `[?]`, with `[ ]` for the attention off-phase of blocked and error only; `[C]` is still. The name remains visible; focusing a blocked tab does not stop its pulse. These are glyph colors, not theme RGB or tab backgrounds: Herdr v0.9.5 exposes no per-status background API.

The existing `professor.indicators` plugin, linked by the Herdr theme-sync surface, runs the chat-aware `pfm internal herdr-indicators` painter. It monitors eligible chats even while idle so missed hooks, failed turns and process death are observed. OpenCode announces no session switch, so an OpenCode tab follows the session its window's terminal title shows (a sub-agent's session shows as its main chat, an untitled one as `New OpenCode chat`); a hand-started one takes the state Herdr holds for its pane, reported by pfm's OpenCode plugin once OpenCode started with it installed and otherwise Herdr's own detection, and is named under `off` too, since no hook names it (Herdr's detection stands in for an ownership proof). A session's later title or another session opened in that window counts as a name the user chose, except that a rename typed while OpenCode's own title is still pending, or after a turn that ended without one and before the next message, reads as OpenCode's own. A label the user gave the tab in Herdr becomes its base and stands until the user names the chat: an explicit pfm rename (`pfm chat name`, or a new user-chosen chat name the rename hook carries, through `herdr.LabelSoleTab`), or a change of the chat's user name the painter sees (`compose.Row.UserName`: a Claude `/rename`'s custom title, a Codex thread's indexed name, a native seat's name; `tabLabelRecord.SeenUser`); an automatic name (an AI title, the first prompt, a Codex first-prompt fallback, an OpenCode session's first title, marked in `@pfm_chat_name_auto`) never replaces it, nor does a session start, a client move or a re-announce of an unchanged name (`herdr.ReannounceSoleTab`) (`tabLabelRecord.UserSet`, `pfm/internal/herdr/tab_label.go`). `off` restores labels whose ownership still matches (a retained bridge tab by the same label rule) and stops tab monitoring, hand-started OpenCode naming apart; sidebar behavior is unchanged. The setting is reread at each poll. Status inspection failures show the unknown marker and a diagnostic under `HerdrLockDir`; they never become idle/dead. A tab whose ownership pfm cannot prove — at discovery or at the final validation before rename — is left untouched, and a diagnostic goes to the painter's warning writer (the Herdr plugin log and the persistent Herdr error log); a seat whose pane Herdr no longer lists (`gather.ErrHerdrPaneAbsent`) is its pane closed, and that diagnostic is an `INFO` row, never a reporter error, as is the tab read of a tmux chat whose server has ended; every other tab keeps painting. A tmux chat shown in a Herdr pane with no native seat (a bridge pane) is proved by `call.ProveHerdrBridge` (`pfm/internal/call/herdr_bridge.go`): a process in the pane's Herdr foreground (`pane.process_info`) is a `tmux` client whose argv names a server inside pfm's tmux directory (`-L {name}`, or `-S {path}` directly under it), that server's `list-clients` lists the client pid attached to a session, the session holds pfm's `@pfm_herdr` record, and the pid's start identity is the same before and after those reads; `call.ProveHerdrPane` tries the durable-seat proof first and the bridge proof on its failure, and when neither proves it joins both causes (`ownership unproved`). The pane is positively not a fleet pane (`herdr.ErrNotFleetPane`, skipped with no diagnostic) when it has no durable owner (none listed, or the seat's row deleted during its proof: a refused proof write whose re-read finds no row, `gather.ErrHerdrSeatGone`) and every foreground process is positively no pfm tmux client (not a tmux client, an empty command line included, or a tmux client of a server outside pfm's tmux directory), or when Herdr refuses the pane itself as `pane_not_found` and no seat proved otherwise; every other failure, a failed read among them, stays an `ownership unproved` error. The live tab validator (`tabViewReader.bridged`, `pfm/internal/herdr/paint/indicators.go`) additionally requires the proved client to be the client pid tmux listed for that chat, on the chat's own tmux socket and session. After a bridge tab's tmux client exits, the tab (`TabDecoration.Retained`, `reconcileTab` in `pfm/internal/herdr/tab_status.go`) is acted on only while pfm's own tab label record names that chat's identity with a rendered label and the tab still shows exactly the label pfm rendered; otherwise it is left untouched. A tab left untouched for an unproved owner or a foreign label is named once in the painter log (`... (left untouched)`) and never stops the other tabs; any other per-tab failure is logged, the remaining tabs are painted, and the joined error is returned. One chat whose tab views cannot be read is named in the warning writer and skipped; only a socket-wide pane listing failure fails the tick. Once ownership is proved, the tab reads dead when the supervisor is proved dead or the engine is no longer in the pane's foreground. The foreground read is `herdr.EngineForeground` (`pfm/internal/herdr/foreground.go`, called by `call.HerdrEngine`, `pfm/internal/call/herdr_proof.go`): a missing, null or empty `foreground_processes` is unavailable evidence: the probe returns an error (`herdr foreground evidence unavailable … engine exit is unproved`) and the tab is never read dead from it; Herdr answers that empty list alike for a pane with no live foreground member and for a `/proc` read it could not make, with no marker telling them apart, so the diagnostic stays an error row; a validated nonempty list with no matching engine proves the engine is not in the foreground, and a malformed entry (no valid pid or identity) is an error. The metadata painter (`herdr.PaintIndicatorsWithTabs`) proves every pane-addressed report through `call.ProveHerdrPane` immediately before writing it (a bridge pane is proved as above): a pane whose ownership is unproved is logged (`pane {id} ownership unproved`) and skipped while the other targets keep painting; a report Herdr refuses as `pane_not_found` (a pane) or `workspace_not_found` (a workspace) is its target closed since the list, an `INFO` row. The painter persists its own diagnostics in the `indicators` log and the chat side its own in the `tab-status` log, so one event is one row. External Herdr changes can race the final validation and rename because the server has no conditional rename operation.

### chat.memoryLimitGB

`chat.memoryLimitGB` caps the memory of the programs one chat starts, taken together, per chat. The engine and the chat's own pfm and crosschat programs are not counted: they have room of their own beside it, an eighth of the limit and at least 1 GB. It is a whole number of GB from 1 to 1000000; `null`, the default, is off. Swap is not available to a limited chat's processes. Past the limit the kernel kills a job of that chat, the largest first, in a group the engine is not in, so the chat goes on and gets a message naming what was killed. Another job that asks for memory in the same moment can be killed with it. If the engine and its programs outgrow half their room, the jobs' limit drops by the excess until it is freed.

It works on Linux with a systemd user manager only; elsewhere the key does nothing. Setting it the first time needs one `pfm install --yes`, which adds `pfm-chat-memory.service`. A later change of the number applies within 2 s. `null` lifts the limit within 2 s, and the next install removes the service.

- The kernel enforces the limit, so a stopped service leaves existing chats limited. Programs started while it is stopped are held only by the limit plus the room.
- The service also ends a job nobody owns any more (its parent is gone) together with all below it, SIGTERM first and SIGKILL 10 s later, on one of two rules: every process of it has worked in a deleted folder for 10 minutes on end, or its chat ended 24 hours ago and every process of it works in a temporary folder. Whatever else an ended chat left stays, since it may run on purpose.
- It runs where the service does: a host that never set the limit has none, and after `null` the next install removes it.
- It never ends a chat, its engine or host, a tmux or Herdr server, pfm's and crosschat's own programs, or a job with one of those below it.
- Memory a chat already held when the limit was switched on is not counted, because Linux never moves a charge between groups.
- Not limited: Docker containers a chat starts, units it starts through `systemd-run`, another install's chats, and all chats added together.
- Choose at least 4: below that an ordinary build or test run meets the limit.

### herdr.keys

Machine-wide, default unset. Its value is Herdr's `[keys]` table as JSON, which `pfm install --yes` merges over pfm's own keymap (`previous_workspace = "prefix+i"`, `next_workspace = "prefix+m"`, and the `[[keys.command]]` `prefix+a` that opens a pfm chat in the active space) and renders into the `# >>> pfm herdr keys >>>` block of Herdr's config:

```json
{
  "herdr": {
    "keys": {
      "previous_workspace": "cmd+shift+up",
      "next_workspace": ["cmd+shift+down", "prefix+m"],
      "command": [
        {"key": "prefix+a"},
        {"key": "prefix+g", "type": "shell", "description": "git status", "command": "git status"}
      ]
    }
  }
}
```

- Each action name maps to a key, an array of keys, or `null`; action names are Herdr's and are not checked.
- A user action replaces pfm's binding of that action; `null` removes pfm's binding; an action pfm does not bind is added. A `null`, or a command entry holding only `key`, for something pfm does not bind changes nothing.
- `command` is an array of `{"key", "type", "description"?, "command"}` objects. An entry replaces pfm's command of the same `key` or is added after pfm's, in the order given; an entry holding only `key` removes pfm's command of that key.
- Unset (or `null`), the block is exactly pfm's keymap.
- The block is rendered TOML (`installer.herdrKeysBlockFor`): actions sorted by name, then each `[[keys.command]]`. TOML comments are not carried, and a hand edit inside the block is replaced at the next install.
- Load refuses any other shape, a blank key (an action's, a list item's, or a command's `key`, `type` or `command`), a command entry lacking `key`, or lacking `type` or `command` when it holds more than `key`, a field other than those four, and a repeated command `key`, naming the path: `herdr.keys.close_pane must be a key, an array of keys or null`, `herdr.keys.command[2].type is required (an entry holding only key removes pfm's command of that key)`.
- An account entry setting `herdr` fails load as an unknown field; a project file's `herdr` is named as never read. `pfm config show` prints `config herdr.keys={json} (file)`, or `none (default)` when unset, then the `herdr.settings` line.
- `pfm doctor`'s `herdr-keys` row checks against the merged keymap, so an override never warns that pfm's former key is missing.

### herdr.settings

Machine-wide. Its value is Herdr's `config.toml` as JSON, an object a table, laid over pfm's shipped Herdr settings (`installer.herdrSettingsDefault`: `onboarding = false`, so Herdr's first-run onboarding never greets a pfm-managed Herdr); `example.pfm.config.json` carries the shipped value, held equal by `TestExampleHerdrSettingsAreTheDefaults` (`pfm/internal/installer/herdr_settings_test.go`).

```json
{
  "herdr": {
    "settings": {
      "onboarding": null,
      "ui": {"sidebar_width": 30}
    }
  }
}
```

- A table merges key by key; `null` removes pfm's default of that key; any other value replaces it.
- `pfm install --yes` (`wireHerdrSettings`, with Herdr present) adds each resulting key the user's `config.toml` lacks and never changes a key it sets, a table name holding a non-table value included. A top-level key goes before the first table, a table's key under its existing header, else under a new header at the end, through the one text door `insertHerdrConfigLines` (`pfm/internal/installer/herdr_config_insert.go`), which keeps every other byte and proves each insertion by decoding the result; the shell block's `default_shell` goes through the same door. It reports `set herdr settings [key = value; …] in {path}`, or `herdr settings set in {path}`. Uninstall leaves the added keys in place.
- Load refuses any other shape, `keys` (Herdr's keymap is `herdr.keys`), and an array holding a table or `null`, naming the path: `herdr.settings.keys is Herdr's keymap: set it in herdr.keys`, `herdr.settings.ui.rows[1] must be a string, number, boolean or array`. An integer stays a TOML integer.
- An account entry setting `herdr` fails load as an unknown field; a project file's `herdr` is named as never read. `pfm config show` prints `config herdr.settings={json} (file)`, or `none (default)` when unset (the shipped settings then apply).

### omp.settings

Machine-wide. An object of omp setting key to value, the keys as `omp config list` names them, laid over pfm's shipped omp settings (`pfm/internal/installer/omp_settings.json`, a value and its reason each); `example.pfm.config.json` carries the shipped values, held equal by `TestExampleOMPSettingsAreTheDefaults` (`pfm/internal/installer/omp_settings_test.go`).

```json
{
  "omp": {
    "settings": {
      "task.maxConcurrency": 16,
      "tui.screen": null
    }
  }
}
```

- A value replaces the shipped one whole, a map or a list too; `null` leaves the key to omp and to what the user sets there.
- `task.maxConcurrency` counts every running sub-agent of a chat, however deep, and `0` lifts the cap: [omp-ui.md](omp-ui.md#the-agent-cap).
- A key named here outranks what the user set in omp; a shipped one does not. How install writes them: [omp-ui.md](omp-ui.md#what-is-installed).
- Load refuses any other shape: `omp.settings must be an object of omp setting keys`. Keys and values are omp's to check, and install reports each it refuses.
- An account entry setting `omp` fails load as an unknown field; a project file's `omp` is named as never read. `pfm config show` prints `config omp.settings={json} (file)`, or `none (default)` when unset (the shipped settings then apply).

### mcp.thirdParty

A map from server name to a JSON object in Claude's `mcpServers` shape, default `{}`. pfm preserves each object's fields and passes every entry through `--mcp-config`. Definitions are operator-managed; host checks name entries still present in account or home state files. Validation refuses `mcp.thirdParty.{name} must be a JSON object (a Claude mcpServers entry)`, prefixed `config {path}:`.

## example.pfm.config.json

Tracked at the repo root. It holds every key pfm reads, each at its default, with `~`-relative paths only — no machine-absolute path, no account id, no credential (the leak gate scans it). A new config key lands in this file in the same change that adds it; `dev.sh test pfm` fails when a key the loader knows is missing from the example.

## State databases

| File | Config key | Default | Holds |
| --- | --- | --- | --- |
| `pfm.db` | `state.db` | `~/.local/state/pfm/pfm.db` | the authoritative operator state: `chat`, `comms`, `children`, `hidden`, `meta` (the primary account), `launch` (what pfm launched per session — [claude-launch.md](claude-launch.md#the-launch-record)) |
| `pfm-cache.db` | `state.cacheDb` | `~/.local/state/pfm/pfm-cache.db` | the derived cache, rebuildable from transcripts: `transcripts`, `chat_summaries`, `rollouts`, `cx_names`, `oc_sessions`, `epic_injections`, and `row_seq`, the write count a reader rereads those two index tables by; `pfm-cache.db.*.rows` beside it are saved reads a new process starts from, safe to delete |

- `paths.Values.StateDB` and `paths.Values.CacheDB` resolve them: the test-jail environment variable (`PFM_STATE_DB`, `PFM_CACHE_DB`) first, then the config key, then the default.
- `hidden` lives only in `pfm.db`.
- Both databases use numbered `migration_vN.sql` schema migrations. Before migrating an existing database, pfm preserves a backup beside it (`{file}.bak-before-v{n}`).
- Every pfm refuses a database whose `user_version` is newer than its own. `hidden.revision` (the kill write's rollback identity) remains an additive column applied at open. The shared state database is schema version 5; version 4 is reserved and skipped. The v5 migration upgrades existing version-3 and version-4 files directly, backing up before migration as `{file}.bak-before-v5`, under the existing migration lock and transaction. It rebuilds `comms` with a `kind` check for `call`, `group` and `spawn`, rewriting stored `inject` rows to `call`. Read-only opens require the exact current schema version; an older version-3 pfm rejects a version-5 database as newer.
- The state schema migration drops `swap_event`; the cache schema migration drops its `hidden` copy.

## Other state

Generated assets live under `~/.local/state/pfm/generated/`. Logs live in the log root, `paths.LogRoot`: `{clone}/tmp/logs/pfm/` (the clone `pfm install` recorded), else `~/.local/state/pfm/log/` (no clone on record, the clone gone, its tmp folder unwritable, or a jailed home). Inside it: `pfm.jsonl` (the activity log; `pfm.segments/` holds whole older segments of 8 MB, the newest ten kept with every record, and `pfm.kept/` one file per UTC day of the warnings and errors of the older ones, kept for good), `cost-sink.log` and `restart/`. `log.keepDays` is retired and has no effect.

## Herdr picker wiring

`pfm install` wires a new interactive Herdr pane to open the pfm picker at its first prompt. The wiring is optional: with no Herdr (`HERDR_BIN_PATH` unset and `herdr` not on `PATH`) the installer skips with `herdr shell: herdr absent`. Code: `pfm/internal/installer/herdr_shell.go` (`wireHerdrShell`, `herdrRealShell`, `InspectHerdrShell`), `pfm/internal/loginshell/loginshell_dscl.go` (`lookupDarwin`, the Darwin protocol), `pfm/internal/loginshell/loginshell_{darwin,linux}.go`, `pfm/internal/paths/herdr.go`, `pfm/internal/installer/assets/shim/pfm-herdr-shell.sh`.

- **Plugin registry:** `paths.HerdrPluginRegistry(home, env)` (`pfm/internal/paths/herdr.go`, beside `paths.HerdrConfig`) is `{XDG_CONFIG_HOME}/herdr/plugins.json` when `env` sets `XDG_CONFIG_HOME`, else `{home}/.config/herdr/plugins.json`; `HERDR_CONFIG_PATH` moves only `config.toml`. `herdr.PluginLinked(home, env, id)` reads it through `atomicfile.ReadRegular`: a missing registry is no plugin, and an unreadable or malformed one, a FIFO or folder at the path included, is an error naming it, never a wait.
- **Config file:** `paths.HerdrConfig` resolves `HERDR_CONFIG_PATH`, else `$XDG_CONFIG_HOME/herdr/config.toml`, else `~/.config/herdr/config.toml`. An existing `herdr-dev/config.toml` beside the production directory is ambiguous and is an error until `HERDR_CONFIG_PATH` names the server's file.
- **What is written:** a `default_shell = "{home}/.local/share/pfm/install/bin/pfm-herdr-shell"` key under `[terminal]`, inside the block `# >>> pfm herdr shell >>>` / `# <<< pfm herdr shell <<<` (the table is created when absent). No other key and no keybinding is touched. A config the extended table would not parse as TOML is refused, not rewritten. A table header or marker inside a multiline string never counts as the real `[terminal]` table or as pfm's ownership; CRLF line endings are accepted.
- **Write:** `wireHerdrShell` holds `themesync.LockState(home)` across the read and the write, serializing with `pfm theme` set, sync and off. The write goes through `writeRegistryFileIf`: it follows a symlinked config to its target, keeps the file's existing mode (a new file is 0600) and takes a backup first.
- **User-owned key:** an existing `default_shell` outside pfm's block is never overwritten; install reports `herdr shell: user-owned default_shell="{value}" in {path}` and still stages the wrapper, since a user-chosen default_shell may exec it.
- **Retired `herdr-shield` plugin:** `retireHerdrShieldPlugin` (`pfm/internal/installer/herdr_shield_retire.go`) runs `herdr plugin unlink herdr-shield` only when Herdr's `default_shell` no longer runs herdr-shield (`InspectHerdrShell`, the gate `RetireHerdrShieldHook` applies to the hook). A `default_shell` that still names it, a plugin registry that cannot be read or parsed (a FIFO or folder at its path included), an unlink that does not answer within `herdrShieldUnlinkBound` (30 s; the skip row ends `herdr did not answer within 30s, so its server may be hung; restart Herdr`), no `herdr` on `PATH` and no server up (`herdr.ServerNotRunning`, which reads "no such file" as no server only when the text also names a socket) are each a skip row (`herdr plugin herdr-shield stays registered until \`herdr plugin unlink herdr-shield\` runs: {reason}`), never an install failure; the `default_shell` skip carries the repair steps `retiredShieldShellRepair` builds (end the chats in Herdr, remove the key, restart Herdr, rerun `pfm install --yes`). A Herdr config that cannot be read fails the step.
- **Wrapper:** `pfm-herdr-shell` is staged mode 0755 with the account's login shell baked in. `herdrRealShell` resolves it on every owned install by the real UID (`os.Getuid()`) through the injected process runner (`loginshell.Lookup`): Darwin runs `dscl /Search -search /Users UniqueID {uid}` then `dscl /Search -read /Users/{name} UserShell` (`lookupDarwin` in `loginshell_dscl.go`, which `loginshell_darwin.go` delegates to; it accepts the scalar and the parenthesized-list uid output). Linux runs `getent passwd {uid}` (`loginshell_linux.go`), an empty shell field meaning `/bin/sh` per passwd(5). `validateHerdrShell` requires an absolute, regular, executable path that is not the wrapper, including a symlink or hardlink to the wrapper (`os.SameFile`; a byte copy is not detected). A failed lookup or validation prints `warn` (`herdr shell: login shell lookup: …; using {fallback}`) and records the underlying error; the fallback is then the process `SHELL` when it validates, else `/bin/sh`. The wrapper content is recomputed and rewritten before the owned-config early return, so a changed account shell reaches an already wired install. Herdr's login builder sets `SHELL` to the wrapper, so the wrapper restores the captured account shell, forwards `-l`, exports it as `SHELL` and execs it with the original argv; any other launch execs the runtime `SHELL`. A `SHELL` that resolves to the wrapper itself falls back to `/bin/sh`; a `SHELL` that is missing or not executable at runtime prints `pfm herdr shell: shell {path} is not executable; using /bin/sh — check your account login shell and rerun pfm install` to stderr and execs `/bin/sh`.
- **Picker arming:** the wrapper unsets inherited `PFM_AUTO_OPEN`, `CC_AUTO_OPEN` and `VSCODE_AUTO_CC`, then exports `PFM_AUTO_OPEN=pfm` and `PFM_HERDR_SHELL={pane}` only for an interactive launch of a zsh (a shell whose name is not `zsh` stays plain and inherits no `PFM_AUTO_OPEN`, since only the installed zsh shim consumes it): argv holds no `--` option other than `--login`/`--interactive`, no `-c`/`-s` cluster and no operand; stdin and stdout are TTYs; `PFM_HERDR_SHELL` does not already equal `{pane}`, `${HERDR_SOCKET_PATH:-}:${HERDR_PANE_ID:-1}` (socket and pane, the pane `1` outside Herdr), so a nested wrapper in the same pane skips but a new pane, or the same pane id on another Herdr server, inheriting an old guard still arms; `~/.local/bin/pfm` is executable (else a plain shell). The zsh shim reads and unsets the variable before it arms its one-shot first-prompt hook, so quitting the picker leaves a plain shell. A pane created with `PFM_HERDR_PICKER=0` starts at a plain prompt, and the wrapper unsets that variable: a phone client asks this for the terminals it opens, where the wide picker is no use. A pane with an explicit command, such as an agent pane (`root.command` is `pfm internal seat-host {seatID}`, `pfm/internal/spawn/herdr.go`), never arms it.
- **Uninstall:** removes the owned block when it is unchanged and the wrapper file; a user's keys stay. `pfm uninstall` also takes back every `{plugin}@professor` entry (settings `enabledPlugins`, `installed_plugins.json`), the `professor` marketplace record and Claude's copies of them, in each Claude config dir install covers, then removes the pfm-owned directory marketplace `~/.local/share/professor-dev`; Herdr's own Claude hook, other marketplaces' plugins and plugins named by full id in `claude.plugins` stay (`unwireClaudeSettings`, `pfm/internal/installer/claude_plugins_unwire.go`).

## pfm doctor checks

| Check | Broken state reports |
| --- | --- |
| config file | `doctor: config: missing {path} — run pfm install`, `doctor: config: unreadable {path} error=…` |
| config keys | `doctor: config: missing key {key} (default {value})` per key the loader knows and the file lacks |
| `herdr-shell` | `doctor: herdr-shell: ok wired {path}`, `ok user-owned default_shell=… (picker wiring skipped)` or `ok herdr absent` when healthy; `WARN picker wiring missing or wrapper not executable in {path} — run pfm install --yes`, `WARN user-owned default_shell points to a missing or non-executable pfm wrapper in {path} — restore pfm's marker block or choose an executable shell` (an unmarked `default_shell` naming the pfm wrapper while it is absent or not executable; the key is never overwritten), or `WARN` with the config error (unreadable or unparsable file, ambiguous debug config), when broken |
