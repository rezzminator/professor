# plugins — the Claude Code plugins professor tracks, each a git submodule except the in-tree `professor/`, all but gpt-gateway listed in its marketplace

Professor tracks only each submodule plugin's commit: an edit under `{name}/` belongs to that plugin's public repository, and a professor gitlink to a commit the plugin's remote lacks breaks every other clone.

# Vocabulary

- thinking-harder: reasoning effort for the main chat and the sub-agents it launches — the main chat's per turn, moved by the model's `set_effort`, raised by failing tests, a cache gate per model; a tag at the start of an Agent prompt sets that sub-agent's, and its spawner's `effort_grant` sets any running sub-agent's, asked for by that agent's `effort_ask` or not; an agent whose frontmatter carries `effortControl` is also raised at each failing test run or red sub-task, brought home once the trouble resolves, and moves its own with `effort_up`, `effort_down`, `effort_auto` · `thinking-harder/`
- god-speed: a per-chat god speed switch only the user turns on — the typed phrase, `/god-speed`, the band above the prompt — under which the model decides every fork and never stops to ask; the model's tools, offered to the main chat whatever the switch, never turn it on: `god_speed_off` ends it, `god_speed_ruling` logs only a decision that changes what the user gets, typed by kind and weighted by how far it reverses, to a per-session append-only file, its `question` pinning that ruling for the user's answer, and `god_speed_answer` unpins it once they answer in words; the pane at the chat's right (`/god-speed decisions`) lists that file, pinned questions on top, and takes the user's press on each; its law is also the standalone `SKILL.md` skill for Codex and OpenCode · `god-speed/`
- quote-reply: reply to parts of a reply — select transcript text, press alt+r or run `/quote-reply`, type a comment, and Enter keeps quote and comment as a chip above the prompt; a final Enter sends every chip as one prompt, each quote labelled with the reply it came from when Claude Code reports it; a function-hooks mod (`CLAUDE_CODE_ENABLE_FUNCTION_HOOKS`), Claude Code only, opt-in: outside `DefaultClaudePlugins` · `quote-reply/`
- fix-your-prompt-files: when two loaded prompt files order opposite things, a notice above the prompt shows both orders, which one the chat followed and why, with a fix for each side that one press writes, or hands to Claude in that chat where the prompt has no file, and one press undoes; a badly worded prompt gets better words on one quiet line; the model reports both through the plugin's tools, into one list all chats share; a function-hooks mod (`CLAUDE_CODE_ENABLE_FUNCTION_HOOKS`), Claude Code only, opt-in: outside `DefaultClaudePlugins` · `fix-your-prompt-files/`
- flights: the flights family (`flights:*` agents, `/flights:{spec|doctor|tailor}`), the tools its agents read code and wait with in Claude Code (`{scout|review|wait-4-min}`), its coding, testing and life-cycle rules, linked at SessionStart as `~/.claude/rules/flights-{stem}.md`, plus a codebase map, ponytail's symbol map ported: one line per source folder naming its exported functions, classes and types, within 2,000 characters, cached per commit, given to the main chat at SessionStart and, in Codex, to the flights foreman and lander roles at SubagentStart; in a flight worktree it lists only the folders that flight changed · `flights/`
- cache-live-control: `/cache` sets the prompt-cache TTL of the main chat and its sub-agents, and the plugin keeps that cache warm for the main chat and waiting sub-agents through background waits with visible pokes, capped per wait and each admitted by a budget against the rewrite it saves · `cache-live-control/`
- callmeter: records every tool call, request, agent and turn into SQLite through a Go binary behind every hook · `callmeter/`
- handoff-compaction: compaction where the model writes its own frontier — the main chat and every sub-agent through one tool — installed with the user's standing orders and the newest messages after the call that fit, verbatim · `handoff-compaction/`
- engine-sync: the Codex and OpenCode mirror writer pfm execs · `engine-sync/`
- harvester: shared engine MCP daemon and one-shot web/document CLI; its own plugin registers the MCP server `harvester` (`mcp__plugin_harvester_harvester__*` in Claude Code), pfm none · `harvester/`
- gpt-gateway: a local passthrough between Claude Code and the Anthropic API, with a middleware hook API and an opt-in ChatGPT route; a tracked submodule the marketplace does not list · `gpt-gateway/`
- professor: the professor plugin, tracked in this repository with no submodule or repo of its own and shipped in Professor's release; a `visibility` field in agent, skill and command frontmatter, plus a scope file, decides per loop which agents, skills, MCP tools and built-in tools it sees and may invoke, and a `visible-to` key in a rule file's frontmatter names the loops that receive the rule; its gate is `make -C professor check` · `professor/`
- installable plugin: the directory Claude Code installs, inside each checkout · `{name}/plugins/{name}/`
- gitlink: professor's pin of one plugin commit, registered with `branch = develop` and `ignore = dirty` · `../.gitmodules`

# Runtime

## Claude

- Under `{name}/`, Claude Code loads this file and that plugin's own `CLAUDE.md`; the plugin's file governs its layout, gates, branches and releases.

## Codex

- `AGENTS.md` here is generated from this file by engine-sync (`engine-sync codex build`).

## Host

- Users install each submodule plugin from its repository's `main`, and professor with Professor's release.
- `claude.pluginSource`, a machine `pfm.config.json` key no project file sets, picks where `pfm install` takes every `{name}@professor` from; the build version (`-alpha` or not) picks none: `"release"`, the default when absent, installs released versions from the GitHub marketplace `rezzminator/professor`, updating installed ones; `"checkout"` is the rest of this section. A switch either way rewrites Claude's `extraKnownMarketplaces.professor` settings entry, then runs `claude plugin marketplace add`; `claude plugin marketplace remove` uninstalls the plugins and deletes their data, so pfm never runs it.
- A `"checkout"` `pfm install` installs every plugin `.claude-plugin/marketplace.json` lists, except a `{name}@professor` id `templates/global/retired.json` retires (a rename shim with no checkout here, which install retires instead), as `{name}@professor`, copied from `{name}/plugins/{name}` here (or under `claude.pluginCheckoutRoot` when set) into `~/.local/share/professor-dev/plugins/{name}`, a directory marketplace also named `professor`, and moves its older `{name}@{name}` and `{name}@{name}-dev` ids to it. It installs each checkout's working tree as it sits on disk, released or not — unpushed commits, uncommitted edits, no alpha tag — and no plugin's local state stops `/pfm:update`, which moves a gitlink only by a clean fast-forward of a clean checkout.
- Under `"checkout"`, `claude.plugins` in `pfm.config.json` is the enabled set, `DefaultClaudePlugins` (`pfm/internal/config/claude_plugins.go`) when unset; a plugin it leaves out installs disabled; a full `name@marketplace` id there is installed as named, never copied.
- A plugin option is also an environment variable `{PLUGIN}_{OPTION}`, both names upper snake (`THINKING_HARDER_FLOOR`): variable > the plugin's own option (`pluginConfigs`, `/config`, callmeter's `config.json`) > default; each plugin's README lists its settings.
- handoff-compaction declares no `userConfig`: it takes its options only from its `HANDOFF_COMPACTION_*` variables, set from `claude.env`.
- `pfm install` writes `claude.env` from `pfm.config.json` into the primary seat's `settings.json` `env`, which every seat shares, owning only the keys it wrote (ledger `~/.local/share/pfm/install/claude-env-ownership.json`); `pfm doctor` reports a key changed or dropped by hand.
- Under `"checkout"`, `pfm install` builds an enabled callmeter and harvester from source into their versioned binary homes before refreshing their copies; under either setting it then hot-swaps harvester's running daemon onto the installed binary.
- `pfm install` copies no engine-sync binary, its plugin copy carrying only the wrapper: `make -C pfm host-install` builds one from `engine-sync/` on disk into `{engine-sync home}/versions/{version}/engine-sync` and points the stable link `bin/engine-sync`, which pfm execs, at it (`pfm/scripts/install-engine-sync.sh`); the wrapper the hooks run downloads its plugin version's checksum-verified release binary on first run, runs that, and links the stable path only when no newer version holds it; `ENGINE_SYNC_BIN` points pfm and the hooks at a local build; the fence builds its own from `engine-sync/`.
- Under `"checkout"`, chats run each `{name}@professor` plugin from its folder, the copy `~/.local/share/professor-dev/plugins/{name}` (a `directory` marketplace), never from `{config}/plugins/cache/`: a copy refresh reaches a new chat or an open chat's `/reload-plugins` with no version bump, and a running chat's next hook call can already run the new files.
- Under `"release"`, each `{name}@professor` runs from Claude Code's versioned cache `{config}/plugins/cache/professor/{name}/{version}`.

# Rules

## Standalone

- Every plugin but professor installs and works fully alone.
- A plugin's code and every file it writes carry no Professor path, agent, policy or wording; the exceptions are credit in its README and manifest, flights, the flights family's home, whose prompts name the Professor agents and pfm verbs that family drives, and professor, which calls pfm.
- Professor-specific behavior enters through the plugin's own integration surface — a config file, flag, environment variable or extension hook — with a neutral default; Professor's install and project files supply Professor's values; a new option adds its `{PLUGIN}_{OPTION}` variable, read in a function-hooks plugin by a string-literal `$.env.get('NAME')`.

## Identity

- Every plugin belongs to Professor and installs as `{name}@professor`, from Professor's marketplace or from its own repo's root `.claude-plugin/marketplace.json`, which is named `professor` too.

## Native first

- A plugin uses the native APIs and utilities of Claude Code's plugin system and reimplements none of them: a context's token count is read from Claude Code's own report; a plugin counts none and decides on no estimate, save handoff-compaction's over-sized-frontier check, which estimates the frontier it holds from its characters since no native count exists for text held outside a request; its card's `≈` after-size is display only until measured.

## Logging

- Each plugin owns its logging module, held to the rules below.
- Directory: every plugin MUST write its logs under `$PLUGIN_LOG_DIR/{plugin}` when `PLUGIN_LOG_DIR` is set, and no plugin-specific log variable or path overrides it; else `~/.local/state/{plugin}/logs`; with no directory resolvable, logging is off.
- Level files `errors.jsonl`, `warnings.jsonl`, `info.jsonl`, `debug.jsonl`, directory 0700, files 0600.
- Row: one JSON line, keys in order `ts`, `plugin`, `version`, `level`, `event`, `msg`, `where`, `session` when known, `detail`; at most 4096 bytes with its newline, shortened to fit; `version` is the plugin's release version as its running code knows it (its manifest `version`; gpt-gateway's `VERSION` file), `unknown` when it cannot tell, and a plugin's other JSON operation logs (a decision log) carry it right after `ts`.
- A level file past 20971520 bytes (20 MiB) moves to `.1`, older generations shifting up to `.5`, and a `log-capped` row goes to `warnings.jsonl`; `debug.jsonl` is a bounded ring: its `log-capped` row goes at debug level into the new `debug.jsonl` instead, and a plugin doctor's log-size check skips it.
- The screen shows only errors and one line per failing streak saying the log is off or failing, re-armed by the next success; warning, info and debug rows go to their files, or nowhere when the log cannot be written. The one exception: handoff-compaction's model switch says its begin, each end and a refused name on screen at info or warning level, as Claude Code's header keeps showing the earlier model.

## Git

- Git inside a plugin goes through gitter, by `{name}/.claude/agents/gitter.md` where it exists, and by `../.claude/agents/gitter.md` § Submodules for setup, gitlink bumps, push order, pull and worktree removal.
- Read a plugin's state with `git -C plugins/{name} status`: `ignore = dirty` keeps plugin edits out of professor's `git status`.

## Testing

- Each plugin's gates run from its own root, by its own `CLAUDE.md`; professor's fence gate tests no plugin code.
