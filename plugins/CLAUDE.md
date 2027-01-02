# plugins — the Claude Code plugins professor tracks, each a git submodule except the in-tree `professor/`, all but citadel and gpt-gateway listed in its marketplace

Professor tracks only each submodule plugin's commit: an edit under `{name}/` belongs to that plugin's public repository, and a professor gitlink to a commit the plugin's remote lacks breaks every other clone.

# Vocabulary

- thinking-harder: reasoning effort for the main chat and the sub-agents it launches, moved by the model's own tools and by failing tests, behind a cache gate per model; a tag at its spawn or its spawner's `effort_grant` sets any sub-agent's, and `effortControl` in an agent's frontmatter adds only the automatic part · `thinking-harder/`
- god-speed: a per-chat switch under which the model decides every fork and never stops to ask; only the user turns it on: the model's `god_speed_off` ends it, its `god_speed_need` shows what only the user can give, and while it is on the model keeps a board of the work beside the chat; its law is also the standalone `SKILL.md` skill for Codex and OpenCode · `god-speed/`
- quote-reply: reply to selected parts of a reply, each quote with its comment, sent as one prompt; a function-hooks mod, Claude Code only, opt-in: outside `DefaultClaudePlugins` · `quote-reply/`
- fix-your-prompt-files: shows when two loaded prompt files order opposite things, says after longer work which prompts slowed it down, and mends any of them by the user's press; the model finds both, the plugin finds none; a function-hooks mod, Claude Code only, opt-in: outside `DefaultClaudePlugins` · `fix-your-prompt-files/`
- flights: the flights family (`flights:*` agents, `/flights:{spec|doctor|tailor}`), its agents' reading tools and codebase map, and its standing rules: persona and life-cycle in the description of its tool `open-flights`, persona and code rule in the definitions of its foremen and lander · `flights/`
- callmeter: records every tool call, request, agent and turn into SQLite through a Go binary behind every hook · `callmeter/`
- handoff-compaction: compaction where the model writes its own frontier, the main chat and every sub-agent through one tool · `handoff-compaction/`
- engine-sync: the Codex and OpenCode mirror writer pfm execs · `engine-sync/`
- harvester: shared engine MCP daemon and one-shot web/document CLI; its own plugin registers the MCP server `harvester` (`mcp__plugin_harvester_harvester__*` in Claude Code), pfm none · `harvester/`
- gpt-gateway: a local passthrough between Claude Code and the Anthropic API, with a middleware hook API and an opt-in ChatGPT route · `gpt-gateway/`
- crosschat: one record of every Claude Code, Codex and OpenCode chat, and messages between them, in tmux, Herdr or headless · `crosschat/`
- citadel: a voice command center over a fleet of chats, a Python engine and a browser page; it needs `pfm` on PATH · `citadel/`
- professor: Professor's own plugin, with no submodule or repo and shipped in Professor's release; a `visibility` field in agent, skill and command frontmatter, plus a scope file, decides per loop which agents, skills and tools it sees and may invoke, `visible-to` in a rule file which loops receive it; its MCP server `headless-chrome` gives each chat a pinned chrome-headless-shell: after changing `pins.json` or `SERVER_FLAGS` (`steps.ts`) in `professor/plugins/professor/headless-chrome/`, regenerate `answers.txt` there with `node steps.ts answers > answers.new && mv answers.new answers.txt`; `/cache` sets the prompt-cache TTL for the main chat and its sub-agents, and visible, capped and budgeted `/keepwarm` pokes keep it warm through background waits; its full check is `make -C professor check`, one test file `cd professor && mise exec node@22 -- npx vitest run tests/{concern}.test.ts` · `professor/`
- installable plugin: the directory Claude Code installs, inside each checkout · `{name}/plugins/{name}/`
- gitlink: professor's pin of one plugin commit, registered with `branch = develop` and `ignore = dirty` · `../.gitmodules`

# Runtime

## Claude

- Under `{name}/`, Claude Code loads this file and that plugin's own `CLAUDE.md`; the plugin's file governs its layout, gates, branches and releases.

## Host

- An omp part lives in the installable copy’s `omp/`, with `omp/index.ts` default-exporting `(pi) => void | Promise<void>`; it may import only within `omp/` or its sibling `core/`, using `.ts` specifiers and `import type` under type stripping. In one step `pfm install` stages only those TypeScript files from the plugin Claude Code has enabled, under `{omp home}/extensions/professor-{plugin}-{12 hex of the content}/`, then publishes `professor-{plugin}.ts`, re-exporting everything and the default from the copy’s `omp/index.ts`. A later install may remove the hash folder, so a loaded extension must not read its own folder again.
- Users install each submodule plugin from its repository's `main`, and professor with Professor's release.
- `claude.pluginSource`, a machine `pfm.config.json` key no project file sets, picks where `pfm install` takes every `{name}@professor` from; the build version (`-alpha` or not) picks none: `"release"`, the default when absent, installs released versions from the GitHub marketplace `rezzminator/professor`, updating installed ones; `"checkout"` is the rest of this section. A switch either way rewrites Claude's `extraKnownMarketplaces.professor` settings entry, then runs `claude plugin marketplace add`; `claude plugin marketplace remove` uninstalls the plugins and deletes their data, so pfm never runs it.
- A `"checkout"` `pfm install` installs every plugin `.claude-plugin/marketplace.json` lists, except a `{name}@professor` id `templates/global/retired.json` retires (a rename shim with no checkout here, which install retires instead), as `{name}@professor`, copied from `{name}/plugins/{name}` here (or under `claude.pluginCheckoutRoot` when set) into `~/.local/share/professor-dev/plugins/{name}`, a directory marketplace also named `professor`, and moves its older `{name}@{name}` and `{name}@{name}-dev` ids to it. It installs each checkout's working tree as it sits on disk, unpushed and uncommitted edits included, and no plugin's local state stops `/pfm:update`, which moves a gitlink only by a clean fast-forward of a clean checkout.
- Under `"checkout"`, `claude.plugins` in `pfm.config.json` is the enabled set, `DefaultClaudePlugins` (`pfm/internal/config/claude_plugins.go`) when unset; a plugin it leaves out installs disabled; a full `name@marketplace` id there is installed as named, never copied.
- A plugin option is also an environment variable `{PLUGIN}_{OPTION}`, both names upper snake (`THINKING_HARDER_FLOOR`): variable > the plugin's own option (`pluginConfigs`, `/config`, callmeter's `config.json`) > default; each plugin's README lists its settings.
- handoff-compaction declares no `userConfig`: it takes its options only from its `HANDOFF_COMPACTION_*` variables, set from `claude.env`.
- `pfm install` writes `claude.env` from `pfm.config.json` into the primary seat's `settings.json` `env`, which every seat shares, owning only the keys it wrote (ledger `~/.local/share/pfm/install/claude-env-ownership.json`); `pfm doctor` reports a key changed or dropped by hand.
- Under `"checkout"`, `pfm install` builds an enabled callmeter and harvester from source into their versioned binary homes before refreshing their copies; under either setting it then hot-swaps harvester's running daemon onto the installed binary.
- `pfm install` copies no engine-sync binary, its plugin copy carrying only the wrapper: `make -C pfm host-install` builds one from `engine-sync/` on disk into `{engine-sync home}/versions/{version}/engine-sync` and points the stable link `bin/engine-sync`, which pfm execs, at it (`pfm/scripts/install-engine-sync.sh`); the wrapper the hooks run downloads its plugin version's checksum-verified release binary on first run, runs that, and links the stable path only when no newer version holds it; `ENGINE_SYNC_BIN` points pfm and the hooks at a local build; the fence builds its own from `engine-sync/`.
- Under `"checkout"`, chats run each `{name}@professor` plugin from that copy, never from `{config}/plugins/cache/`: a copy refresh reaches a new chat or an open chat's `/reload-plugins` with no version bump, and a running chat's next hook call can already run the new files.
- Under `"release"`, each `{name}@professor` runs from Claude Code's versioned cache `{config}/plugins/cache/professor/{name}/{version}`.

# Rules

## Standalone

- Every plugin but professor installs and works fully alone.
- A plugin's code and every file it writes carry no Professor path, agent, policy or wording; the exceptions are credit in its README and manifest, flights, the flights family's home, whose prompts name the Professor agents and pfm verbs that family drives, harvester, whose research agents save their runs under `.professor/RR/`, and professor, which calls pfm.
- Professor-specific behavior enters through the plugin's own integration surface — a config file, flag, environment variable or extension hook — with a neutral default; Professor's install and project files supply Professor's values; a new option adds its `{PLUGIN}_{OPTION}` variable, read in a function-hooks plugin by a string-literal `$.env.get('NAME')`.

## Identity

- Every plugin belongs to Professor; a listed one installs as `{name}@professor` from Professor's marketplace.
- A plugin repo's own `.claude-plugin/marketplace.json` is named after the plugin: Claude Code refuses two marketplaces of one name from different sources · guard `../scripts/check-plugin-install.py`, run by `make plugin-check`
- The Codex listings (`.agents/plugins/marketplace.json`) of flights and harvester stay named `professor`: Codex refuses to upgrade a renamed marketplace.

## Native first

- A plugin uses the native APIs and utilities of Claude Code's plugin system and reimplements none of them: a context's token count is read from Claude Code's own report; a plugin counts none and decides on no estimate, save handoff-compaction's three, made from characters since no native count exists for text not yet sent: its over-sized-frontier check; whether its own request, sent where Claude Code refuses the fork at a typed `/compact`, fits the window; and the size of a wake, which decides only what the wake leaves out; its card's `≈` after-size is display only until measured.

## Standing text

- Text a plugin keeps in the context of every chat stands in one place: the opening of the description of one of its own tools that does a real job, registered at session start with `isDeferred: false`. The tool list goes out ahead of the system prompt, so the text is read from the prompt cache, reaches sub-agents and survives a custom system prompt file; a system-prompt section, a context block and a chat-start hook each fail one of these.
- It is byte-identical in every chat; what changes goes into messages.
- It stands alone and names no other plugin.
- Each subject has one owning plugin: order never settles a contradiction between two.
- It stays under 4,096 characters, where Claude Code cuts it.
- `tool.offer` hides the tool from each loop the text is not for; one agent's own law goes into that agent's definition.
- Guard of this section: `../scripts/check-plugin-prompts.py`, run by `make plugin-check`.

## Logging

- Each plugin owns its logging module.
- Directory: every plugin MUST write its logs under `$PLUGIN_LOG_DIR/{plugin}` when `PLUGIN_LOG_DIR` is set, and no plugin-specific log variable or path overrides it; else `~/.local/state/{plugin}/logs`; with no directory resolvable, logging is off.
- Level files `errors.jsonl`, `warnings.jsonl`, `info.jsonl`, `debug.jsonl`, directory 0700, files 0600.
- Row: one JSON line, keys in order `ts`, `plugin`, `version`, `level`, `event`, `msg`, `where`, `session` when known, `detail`; at most 4096 bytes with its newline, shortened to fit; `version` is the plugin's release version as its running code knows it (its manifest `version`; gpt-gateway's `VERSION` file), `unknown` when it cannot tell, and a plugin's other JSON operation logs (a decision log) carry it right after `ts`.
- A level file past 20971520 bytes (20 MiB) moves to `.1`, older generations shifting up to `.5`, and a `log-capped` row goes to `warnings.jsonl`; `debug.jsonl` is a bounded ring: its `log-capped` row goes at debug level into the new `debug.jsonl` instead, and a plugin doctor's log-size check skips it.
- The screen shows only errors and one line per failing streak saying the log is off or failing, re-armed by the next success; warning, info and debug rows go to their files, or nowhere when the log cannot be written. The one exception: handoff-compaction's model switch says its begin, each end and a refused name on screen at info or warning level, as Claude Code's header keeps showing the earlier model.

## Git

- Read a plugin's state with `git -C plugins/{name} status`: `ignore = dirty` keeps its edits out of professor's `git status`.
- A new professor worktree runs `git -C {worktree} submodule update --init` before anything mounts it, since the fence mounts it read-only and cannot clone. A gitlink the plugin's remote lacks yet is initialised from the main checkout's copy (`git -C {worktree} -c protocol.file.allow=always -c submodule.{name}.url={repo}/plugins/{name} submodule update --init plugins/{name}`), whose `origin` is then replaced by the URL `git -C {repo}/plugins/{name} config remote.origin.url` prints.
- A commit inside a plugin goes on its `develop` (`git -C plugins/{name} switch develop`), never on the detached HEAD `submodule update` leaves, and follows that plugin's own `CLAUDE.md`.
- The gitlink bump is a professor commit of its own, `git commit -m 'chore(plugins): bump {name} to {short-sha}' -- plugins/{name}`, holding no other path.
- Before a professor push that moves a gitlink, `git -C plugins/{name} fetch --prune origin` and `git -C plugins/{name} branch -r --contains {sha}` names an `origin/` branch; when it names none, the plugin's branch is pushed first, and when that cannot go, professor is not pushed.
- `git pull --ff-only --recurse-submodules` runs only while `git submodule status` marks no plugin `+`, since the recursion detaches a plugin whose `develop` is ahead; otherwise a plain `git pull --ff-only`, then `git submodule update --init plugins/{name}` only for a new plugin or a clean one still at its old gitlink; every other plugin keeps its local commits and edits.
- A gitlink merge conflict takes the commit that contains the other (`git -C plugins/{name} merge-base --is-ancestor {a} {b}`); when neither does, the merge stops.
- `git worktree remove --force` deletes `.git/worktrees/{wt}/modules/`, the only copy of a commit made there: it runs only when every `plugins/{name}` of that worktree is clean or holds only staged `D` entries, has no `refs/stash`, and each commit `git rev-list HEAD --branches --not --remotes --tags` lists there exists in the main checkout's copy (`git -C {repo}/plugins/{name} cat-file -e {sha}^{commit}`).

## Testing

- Each plugin's gates run from its own root, by its own `CLAUDE.md`; professor's fence gate tests no plugin code.
