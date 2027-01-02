# professor

Professor's Claude Code plugin. It draws each sub-agent's row in the agent list as one instrument strip, the same columns at the same cells in every row, so a glance down a column compares the agents; it opens a full-window chat menu on bare `/pfm`; it decides per loop which agents, skills, MCP tools and built-in tools each loop sees and may call ([Tool visibility](#tool-visibility)); it hands a rule file only to the loops it names ([Rules for chosen loops](#rules-for-chosen-loops)); and it gives each chat a windowless browser of its own ([The headless browser](#the-headless-browser)).

```text
◯ 1/3 ▰▱▱▱▱▱▱▱ ••••••••   +4.5K  17% 171.9K/1.0M   │ planner              │ ◆ opus·▰▰ medium  │ running 12m04s │ Σ $3.41 · 2.0M in · 24.3K out · 57 tools   │ 💾5m✓3m08s 94%     │ 2 errors │ ⟲1 │ Map the parser › Reading lexer.go
└ ◯      ▰▱▱▱▱▱▱▱ ····•↓  −22.0K   5%   9.0K/200.0K │ Explore              │ ○ haiku           │ done           │ Σ $?                                       │ 💾– ?%             │ pfm ✗ open agent-a3.jsonl: permission denied │ Find the callers
◯      ▰▰▰▰▰▰▰▱ ················· 86% 172.9K/200.0K │ door·flights:foreman │ ◇ sonnet·▰▰▰ high │ running 1m01s  │ Σ $12.50+? · 812.0K in · 9.3K out · 1 tool │ 💾5m✗1m40s was 31% │ idle 3m20s │ @door │ adv $0.30 │ Build the door › Running go test
```

- Agents below: the row opens with the agents below it, working/total (`1/3`), `?/?` when pfm could not list them, `+2?` for those whose state it could not read; the column is as wide as the list's widest count, the rows without one padded to it, and takes no cells when no row of the list has agents below it.
- Gauge and pulse: the gauge's eight cells fill from the left with `▰` for the share of the context window in use (green under 50%, yellow under 80%, red from there), the rest `▱`, dimmed. After a blank, the pulse's six cells are how much the context grew in each engine reading, about five seconds, newest on the right, on one scale for every row: a muted `·` nothing, then `•` from 1 and `●` from 5K tokens, in the growth figure's colour. `↓` marks a reading in which it shrank by 1,000 tokens or more (a compaction); a cell before the agent's first reading is a muted `·`. The newest reading's growth in figures, the share, and tokens over window follow it. A row less nested than the list's deepest draws two more pulse cells a level, older readings on the left, so every row's figure and share sit on the same cells; while there is no growth figure to draw (the newest reading grew nothing, or the form has none) the pulse also runs over the figure's cells and the share's pad, to one blank before the share, which stays on its cell.
- Who: the agent's name and type. Model: its symbol and name as the main status line writes them (`◆ Opus 5.5`), the effort bar and level.
- State: running, waiting, idle, pending, paused, done, failed or killed, with the time since it started, or how long it ran.
- `Σ`: dollars, prompt tokens, output tokens and tool calls of the agent and every agent below it; `+?` marks a lower bound, `$?` an unpriced sum.
- `💾`: the prompt cache's lifetime, the time left (`✓`) or since it lapsed (`✗`), and the share of the last prompt read from it; `–` no cached request, `∅` a model that keeps no cache.
- Flags, only when true: `pfm 45s ago` when pfm's facts for the row are that old (its last answer gave none for the agent), `idle` after a minute without a transcript entry, tool errors, `⟲` compactions.
- Notes, where there is room: `@` the working directory when it is not the session's, `adv` the advisor's part of the sum, `API-eq` a sum priced at API rates.
- Then the task and, after `›`, what the agent is doing now.

The second line of pfm's status line is the chat's own row of the same instrument: the same gauge and pulse on the same scale, one cell for five seconds, running over the growth figure's cells and the share's pad the same way, then the share, tokens over the window, `Σ` and `💾` in the same order, units and colours, so the chat and its agents compare by eye.

The engine's row props give the live half; `pfm statusline --agents` gives the rest, the colours, the gauge's and the pulse's glyphs, widths and scale, and the colour thresholds, one call for every agent of the list, running or ended, each named with the model its props carry (`ID=MODEL`), every four seconds, and the rows are redrawn each second while an agent runs. A fact pfm has not answered yet draws as `…`, one it could not give as `?`. When pfm fails the rows keep the look it last gave; until its first answer, or when it is neither on `PATH` nor at `~/.local/bin/pfm`, the rows keep the engine's fields without colour (the model column its effort alone: pfm alone names the model, never the engine's raw id), the gauge empty and the pulse quiet, the engine's own dollars marked `own`, the first row names the cause after `pfm ✗` and the others carry the mark. pfm's answer carries the number of its shape (`contract`), checked before any other field: a chat that keeps a plugin loaded before pfm changed under it reads `pfm ✗ changed since this chat loaded the plugin — type /reload-plugins`, and a pfm older than the plugin `pfm ✗ older than this plugin — run /pfm:update`, never a field error.

The terminal's width alone picks the form of the context block every row opens with, from pfm's table of widths (`look.context`), so the rows and the main status line under the same terminal always draw the same form: gauge, pulse, growth figure, share and tokens over window from 120 cells, without the growth figure from 100, without the pulse from 90, the gauge and the share alone below that. A row's width is the terminal's less six cells (Claude Code's footer padding each side and the engine's lead before the row), which the mod adds back before it reads the table. When the terminal is too narrow for the rest, every row gives up the same parts in the same order: first a shorter spelling of the same facts (the sum in slashes, the name cut to 24 cells, the flags' words (`2 err`), the effort's word, the model's name beside its glyph, the task past 20 cells, the name cut to 12 cells), then the padding (the blanks around each bar, then the pad that aligns the columns), only then a fact, least missed first: the sum's counts, the cache's lifetime and hit share, the sum, the cache, the model, the task. The count of agents below, the gauge, the share, who, the state and the flags always stay; a row still too wide ends in `…`. A nested row, which the engine draws under its parent behind a `└` once that agent is viewed, sits on the same cells.

## The chat menu

Typing `/pfm` alone in a Claude Code terminal session opens a full-window menu of the chats `pfm ls` lists; `/pfm` followed by anything runs the `/pfm` command as before. The menu also opens while Claude is working, and the turn runs on under it: the plugin adds the command `/chats`, which Claude Code runs at once and which opens the same menu, and Enter on a draft that reads only `/pfm` submits `/chats` instead. Where you have a `/chats` command of your own, the plugin leaves it and Enter alone, and `/pfm` opens the menu once Claude is idle.

- One line per chat under its project: a mark for its state (working, idle, waiting for you, resumable, new, hidden), its name, how many prompts it holds and how long ago it was active. The chat you opened the menu from is the first line, chats waiting for you come next, those stopped at a startup prompt (folder trust, an approval) after them under `waiting at a startup prompt`, resumable chats of one project that share a name fold into one line marked `×N`, and projects holding no chat yet share one `new chat in` block.
- Typing filters at once. The match is fuzzy (`chkret` finds a chat named `Checkout retry design`) and scattered-letter matches show only when nothing else matches, under a `loose matches` line. Chats hidden in the last 7 days turn up in a search only, below every chat that is not hidden, with duplicates folded and chats with no name or no prompts left out.
- Enter switches to the selected chat: a live chat is brought to the front where it sits and the chat you were in keeps running; a resumable chat is revived first; a hidden one is restored first; a new-chat row starts a chat in that project (left and right pick the engine). The cursor starts on the chat you opened the menu from, and Enter there closes the menu.
- Ctrl+K hides the selected chat, a second Ctrl+K confirming when the chat is live because hiding a live chat ends it; Ctrl+K on a hidden chat restores it. Ctrl+L refreshes, Esc closes.
- The list asks pfm again every 4 seconds while you use the menu, every 20 seconds once it has sat untouched for 30 seconds, and pauses after 5 minutes until a key is pressed.

The menu needs a pfm that answers `pfm ls --menu`; with an older pfm it says so instead of listing.

## Tool visibility

One frontmatter field decides, per loop, what the main chat and each sub-agent type sees in its listings and may call:

```markdown
---
name: researcher
description: Searches the web and summarises sources.
visibility:
  visible-to:
    include: [research-lead]              # only research-lead may see and spawn this agent
  mcp:
    include: [harvester/*]                # this agent's loop sees only these MCP tools
  tools:
    exclude: [Bash]                       # and every built-in tool but Bash
---
```

The `researcher` line leaves the main chat's agent listing, and a spawn of `researcher` by name from the main chat is refused with:

```text
Agent type researcher is not available to the main chat: visibility.visible-to in ~/.claude/agents/researcher.md admits only research-lead. Delegate the task to research-lead, or choose another agent type.
```

### The `visibility` field

In the frontmatter of an agent (`agents/*.md`), a skill (`skills/*/SKILL.md`) or a command (`commands/**/*.md`):

```yaml
visibility:
  visible-to:            # who may see and invoke THIS item
    include: [researcher, researcher-pro, main] # only these loops; main is the main chat
    exclude: []                          # every loop but these
  agents:                # what THIS agent's own loop sees (agent files only)
    include: [sub-researcher]
  skills:  { exclude: [deploy, ops:*] }  # skills and model-invocable commands
  mcp:     { include: [harvester/*] }    # server, or server/tool
  tools:   { exclude: [WebFetch, Bash] }          # built-in tools by name
```

- Every block and both keys are optional; an absent block restricts nothing. `include` keeps only matches, `exclude` drops matches, both together keep the included minus the excluded.
- A pattern is an exact name or a `*` glob. A loop is `main` or an agent type (`Explore`, `plugin:agent`).
- MCP patterns are `server` or `server/tool`, the server as configured (`claude.ai Docs/*` matches `mcp__claude_ai_Docs__*`), or a full `mcp__server__tool`.
- Skill patterns match the listed name (`plugin:skill`) or the bare name after the plugin.
- `agents`, `skills`, `mcp` and `tools` count only in agent files: a skill or command has no loop of its own. In a skill or command they are logged and ignored.

### The scope file

For what has no frontmatter you own: the main chat, built-in agents, plugin agents and skills, MCP servers, built-in tools. `$CLAUDE_CONFIG_DIR/tool-visibility-controller.json` (else `~/.claude/tool-visibility-controller.json`) and `.claude/tool-visibility-controller.json` in the session's directory and each directory above it, below your home directory:

```json
{
  "loops": {
    "main":    { "mcp": { "exclude": ["harvester/*"] }, "agents": { "exclude": ["Explore"] } },
    "Explore": { "tools": { "exclude": ["WebFetch"] } }
  },
  "items": {
    "agents": { "Explore": { "visible-to": { "exclude": ["main"] } } },
    "skills": { "docs-kit:pdf": { "visible-to": { "include": ["writer"] } } },
    "mcp":    { "harvester/*": { "visible-to": { "exclude": ["main"] } } },
    "tools":  {}
  }
}
```

- `loops.<loop>` holds the same set blocks as an agent's `visibility`; `items.<set>.<pattern>` holds a `visible-to`.
- A nearer file replaces a farther one key by key (`loops.main.mcp`, `items.agents.Explore`), the user file being the farthest.

### Who may use what

A loop may see and invoke an item only when every rule agrees: the item's `visible-to` admits the loop, the loop's own block for that set admits the item, and the scope file admits both. Any one says no, and the item is hidden from that loop and its call refused.

- Per loop, the agent listing, the skill listing and the deferred-tools notice lose the entries that loop may not see, and an MCP server's block leaves `mcp_instructions_delta` when the loop may use none of that server's tools; every other byte stays as it was, so the prompt cache holds. A spawn, a built-in or MCP tool call, or a `Skill` call naming a skill or command the loop may not use is refused, the refusal naming the rule with its file and what to do instead. Only an Agent tool call's own spawn is checked; a resume runs under the resuming loop and goes through.
- The loop is the main chat, or a sub-agent whose type comes from its id: found in the session's agent list, else announced by `SubagentStart` or `SubagentStop` (a workflow's agents are never in the list, so these are their only source). A loop no list row or announcement ever names is the engine's own (a fork for compaction or memory): no rule governs it, and it is recorded once as a debug row.
- Plugin definitions are read first: every plugin `settings.json` in `$CLAUDE_CONFIG_DIR` (else `~/.claude`) enables (`plugin@marketplace: true`) contributes its `agents/*.md` as `plugin:{frontmatter name, else file name}`, its `commands/**/*.md` as `plugin:{path with : for /}` and its `skills/{dir}/SKILL.md` as `plugin:{dir}`, the ids Claude Code lists and spawns them by. A plugin's root is its directory marketplace's install location joined with the source `.claude-plugin/marketplace.json` lists (per `plugins/known_marketplaces.json`), any other marketplace's `installPath` in `plugins/installed_plugins.json`. A plugin record that exists but cannot be read is an error row (`plugin-record-unreadable`); an enabled plugin no record gives a root is a warning row (`plugin-root-unresolved`).
- Definitions are read from `$CLAUDE_CONFIG_DIR` (else `~/.claude`) and from `.claude/` in the session's directory and each directory above it, below your home directory; the nearest definition of a name wins, so a project copy without `visibility` lifts the user copy's rules there. A missing definition is skipped, never read as an empty one, and logged once per path until the next session start or `/reload-plugins`.
- Definitions and scope files are read on the first policy use and cached until `session.start` or `/reload-plugins`; after an edit, run `/reload-plugins` or start a new session. A failed policy load is retried on the next use.
- A malformed block (a scalar where a list belongs, an unknown key, an unclosed list, a key given twice) is logged with its file and the reason, and only that block is ignored.

### Reload plugins in every open chat

After a plugin's files change, each open chat keeps the copy it loaded until `/reload-plugins` runs in it. The plugin registers one tool, `mcp__professor__reload_plugins`, so one chat asks for all of them: tell any chat to reload the plugins in every chat, and the model calls it.

| `scope` | Who reloads |
| --- | --- |
| `all` (the default) | every open chat of your user on this machine that runs this plugin, the calling chat included |
| `self` | the calling chat only |

- An idle chat reloads within about 5 seconds; a chat in the middle of a turn reloads when the turn ends, never interrupted. A chat scrolled back from the bottom of its transcript, or showing an agent's, holds its reload and runs it within about 5 seconds of being back at the bottom of its main transcript: off the bottom a reload looks like a turn to a tool reading the screen, such as Herdr, which then rings. Claude Code 2.1.336 or later tells a scrolled chat; an older one tells only the agent view. Each chat runs its own `/reload-plugins`, shown in its transcript as a command the plugin ran.
- A chat whose last prompt or turn end is 5 hours or more old keeps its loaded plugins, and its prompt box is never read or written: one line above the box says `new plugin files are ready: this chat reloads them after its next message, or type /reload-plugins now`. Its next message makes it a working chat, so it reloads when that turn ends; the line goes once the chat has loaded its plugins, whoever asked. The chat's last activity is kept in the plugin's store per session, so a reload of the plugin keeps it.
- When Claude Code ends a chat's hooks worker because a plugin ignored its abort signal, that chat alone reloads by itself, by the same rules (a chat inactive for 5 hours or more waits for its next message), once per kill. It learns of the kill from its own hooks cut short by it, or, when none was running, at the start of the new hooks worker, from Claude Code's plugin list, where the ended plugin newly stands as failed. A kill right after a `/clear`, during a plugin reload, or of a plugin already listed as failed counts too: a new worker has run for less time than the last one had. Where several plugins may be the ended one, the line names each; a reload that brought the plugin back by itself is not followed by another. A new chat, a resume, `/clear`, an exit and a `/reload-plugins` you type never count as a kill. A plugin killed again within 10 minutes of that reload is left out: the screen says to type `/reload-plugins`.
- The signal is one file, `$HOME/.local/state/professor/reload.json`, holding when the reload was asked for and by which session. Each chat reads it every 5 seconds and reloads once when it is newer than the chat's last plugin load; a `/reload-plugins` you type counts as that load.
- The tool answers one line saying who reloads; a failure answers `Nothing reloaded:` and the reason, and sends nothing.
- It is an MCP tool like any other: a `visibility` block or the scope file keeps it from a loop (`"mcp": { "exclude": ["professor/reload_plugins"] }`).

### Limits

- A tool whose schema sits in the prompt's tool list (built-in tools such as `Bash` and `Read`, and every MCP tool when tool search is off) cannot be hidden per loop: Claude Code renders tool schemas once per session for every loop. Such a tool stays listed; its call is refused. Deferred tools, listed by name behind ToolSearch, are hidden per loop; ToolSearch can still load a hidden deferred tool's schema when asked for it, and the call is refused.
- A sub-agent receives the agent listing with its second request; refusals apply from its first.
- A slash command the person types runs: only the model's `Skill` calls are checked.
- A hidden skill's entry is removed up to the first blank line in its description; an MCP server's instructions are dropped only when the session knows its tools, and a level-two heading (`##`) inside them reads as the next server's heading, so the text below it stays.
- Plugin-provided agents, skills and commands are not read for `visibility`; rule them in the scope file. Commands are read three subdirectories deep; a deeper directory holding a command file is logged as an error and its commands' `visibility` is not enforced.
- A kill of the hooks worker none of this plugin's hooks was cut short by is not learned while `/clear` itself runs, nor, during a reload or of a plugin already listed as failed, in the worker's first seconds.
- The reload signal reaches the chats of one user on one machine, those sharing one `$HOME`, that run this plugin.
- It is a convenience, not a security boundary: it fails open. Use `permissions.deny` for a tool that must never run.

## Rules for chosen loops

Claude Code gives every rule file in `~/.claude/rules/` and `.claude/rules/` to every loop. One frontmatter key names the loops a rule reaches:

```markdown
---
visible-to:
  include: [main]          # only the main chat receives this rule
---

# Dispatch

Hand every build to a foreman; merge only after the lander passes.
```

With three rules in `~/.claude/rules/`, each loop receives:

| Rule | `visible-to` | main chat | `reviewer` | `Explore` |
| --- | --- | --- | --- | --- |
| `dispatch.md` | `include: [main]` | ✓ | — | — |
| `review-checklist.md` | `include: [reviewer, reviewer-*]` | — | ✓ | — |
| `style.md` | none | ✓ | ✓ | ✓ |

### The `visible-to` key

A top-level key in a rule file's frontmatter:

```yaml
---
visible-to:
  include: [main, reviewer, "research-*"]   # only these loops
  exclude: [research-scout]                 # minus these
---
```

- A loop is `main` (the main chat) or an agent type as Claude Code names it: `Explore`, `general-purpose`, `my-agent`, `my-plugin:my-agent`. A name is exact or a `*` glob.
- `include` keeps only the loops it matches (every loop when absent); `exclude` drops the loops it matches; together, the included minus the excluded. `include: []` reaches no loop.
- No `visible-to` key, `visible-to: {}`, or `include: ["*"]` with no `exclude`: the rule reaches every loop, as without the plugin.
- Both flow and block lists work; `visible-to: {include: [main]}` is one line.
- Rules are read from `$CLAUDE_CONFIG_DIR/rules/` (else `~/.claude/rules/`) and `.claude/rules/` in the session's directory and each directory above it, below your home directory: every `*.md`, in subdirectories too, symbolic links followed. They are read again at each main-chat session start (a new session, `/resume`, `/clear`, each compaction of the main chat); an edit applies from the next one.
- A rule with `paths:` reaches a loop when that loop touches a matching file, as Claude Code delivers it; with `visible-to` too, only the loops `visible-to` admits get it.

### What each loop receives

Each targeted rule (a readable `visible-to` that leaves some loop out) leaves the instruction context Claude Code shares between loops and is handed to each loop it names on its own, as one block of hook context opened by `professor: the rules below reach this loop by their visible-to frontmatter.` and followed by each rule in the shape Claude Code renders instruction files: `Contents of {path} ({tier}):` and the rule's body, without its frontmatter.

- The main chat is given its rules at every start (startup, resume, clear, compact, fork); a sub-agent at its start, by its agent type; a path-scoped rule (`nested_memory`) is withheld from a loop its `visible-to` leaves out.
- A loop that compacts is given its rules again, and only its own: a compaction's `SessionStart` names a sub-agent in its `agent_id`, and main's names none.
- A rule stays in the shared context, reaching every loop, when it imports other files (`@path`), or when it names `main` and the main chat was not given it at its last start (a rule added mid-session).

A `visible-to` that cannot be read keeps the rule, reaching every loop, and says why on screen and in the plugin log:

```text
professor: ~/.claude/rules/deploy.md: visible-to has an unknown key "only"; use include or exclude; the rule is kept and reaches every loop
```

### Limits

- Claude Code only: Codex and OpenCode read the same rule files with no per-loop delivery, so a targeted rule mirrored there reaches every loop.
- Rule files only: a `CLAUDE.md` file reaches every loop. A targeted rule reaches a loop as hook context, not inside the system prompt.
- A fork of the main chat inherits what the main chat was given. At a session's first start `claudeMdExcludes` is not yet known, so the main chat is given its targeted rules even where that setting excludes them.
- Managed-policy rules are not read for `visible-to`. It is a convenience, not a security boundary: it fails open.

## Prompt cache and keep-warm

`/cache` shows the main chat's and sub-agents' prompt-cache TTLs, their sources, and whether their caches are warm. `/cache 5m` sets both, `/cache main 1h` sets just the main chat, and `/cache auto agents` returns sub-agents to automatic. A TTL switch does not call the model. `/cache raise`, `/cache guard`, and `/cache summaries` control auto-raise, the cold-resume guard, and progress summaries respectively; stopping summaries needs a gateway that honours the request mark.

`/keepwarm` or `/keepwarm status` shows the current wait, poke count and budget. `/keepwarm on` and `/keepwarm off` override the default for this chat. While a sufficiently large chat or sub-agent waits on background work, keep-warm can submit a visible, budgeted poke before the cache expires. A line above the prompt shows the next poke or why the wait is not kept warm.

Set options under `/config`, or set their environment variables before launching Claude Code. A non-blank variable takes precedence over its option.

| Option | Environment variable | Default |
| --- | --- | --- |
| `mainTtl` | `PROFESSOR_MAIN_TTL` | Automatic |
| `subagentTtl` | `PROFESSOR_SUBAGENT_TTL` | Automatic |
| `ttlNotice` | `PROFESSOR_TTL_NOTICE` | `false` |
| `raiseAfterExpiries` | `PROFESSOR_RAISE_AFTER_EXPIRIES` | Off |
| `resumeGuard` | `PROFESSOR_RESUME_GUARD` | Off |
| `resumeGuardMinTokens` | `PROFESSOR_RESUME_GUARD_MIN_TOKENS` | `60000` |
| `resumeGuardPrice` | `PROFESSOR_RESUME_GUARD_PRICE` | Unset |
| `summaries` | `PROFESSOR_SUMMARIES` | Allow |
| `keepwarm` | `PROFESSOR_KEEPWARM` | `true` |
| `keepwarmMinContext` | `PROFESSOR_KEEPWARM_MIN_CONTEXT` | `20000` |
| `keepwarmMaxPokes` | `PROFESSOR_KEEPWARM_MAX_POKES` | `4` |
| `keepwarmSubagents` | `PROFESSOR_KEEPWARM_SUBAGENTS` | `true` |
| `keepwarmSubagentMinContext` | `PROFESSOR_KEEPWARM_SUBAGENT_MIN_CONTEXT` | `100000` |
| `keepwarmLine` | `PROFESSOR_KEEPWARM_LINE` | `true` |

The [full cache and keep-warm reference](https://github.com/rezzminator/professor/blob/main/plugins/professor/docs/cache.md) covers the commands, launch precedence, budgets, logs, and the session state read by status lines.

## The headless browser

The plugin ships one MCP server, `headless-chrome` (tools `mcp__plugin_professor_headless-chrome__*`): [chrome-devtools-mcp](https://github.com/ChromeDevTools/chrome-devtools-mcp) on `chrome-headless-shell`, Chrome's own windowless build, both at the versions the plugin pins. Each chat has its own browser with an empty profile: no logins, no open tabs of yours, and never a browser you installed.

- A chat that never browses pays one process of a few MB. Its first browser call downloads the browser (about 100 to 130 MB, from Google's Chrome for Testing, checked against a pinned SHA-256) and lets `npx` fetch chrome-devtools-mcp from npm; later chats find both. With one page open a chat's browser takes about 500 MB.
- It lives in `${XDG_CACHE_HOME:-~/.cache}/professor/headless-chrome`: the browser, and one folder per browsing chat holding its profile and temporary files. When the chat ends, however it ends, its processes and its folder go; what a crash of the whole machine leaves goes at the next chat's start, as does a browser version older than the pinned one once no chat is on it. Screenshots and other files a tool saves outside the project therefore vanish with the chat: name a path inside the project to keep one.
- It needs Perl with its core modules, and Node 22.18 or later with `npx` on `PATH`. macOS and Linux have a build, each for x86_64 and arm64. A browser that cannot start answers the call with what is missing.
- On Linux the browser keeps its sandbox: it does not start as root, and Ubuntu 23.10 and later need one AppArmor profile, whose text the error gives. A bare server also lacks some libraries, which the error names.
- It has no DevTools window, no PDF viewer and no ad blocking, and a dialog a page opens by itself or on a click is dismissed at once; one that `evaluate_script` opens gets the answer its `dialogAction` names. A Linux machine without a GPU has no WebGL.
- Claude Code alone receives the server from this plugin. For Codex or OpenCode, register `{plugin folder}/libexec/headless-chrome` as a stdio MCP server by hand.

## In omp

`omp/index.ts` is the plugin's part for [omp](https://github.com/can1357/oh-my-pi), an extension. `pfm install` puts it in the `extensions/` folder of every omp home while Claude Code has this plugin enabled, and turns on the omp settings it needs, `extensionRenderers.transcriptPresenters` and `extensionRenderers.assistantText`.

It leaves out the line `Wait interrupted by message`, which omp draws when a message arrives while the model waits for a running job. Only the pause ended: the turn and the job go on. A wait that a job's own output ended keeps its card, since omp shows that output inside it. The model still reads omp's own text.

It draws every reply in the chat with each sentence on a row of its own, in a column of 80 characters, and an empty row after a long sentence or a third one. Only the drawing changes: the session, a copy and the model keep the text as written. `/read off` switches it off, `/read on` on again, `/read bold` adds bold word starts.

## Failures and logs

Every feature fails open: an unreadable file, a malformed block or key, a loop whose type cannot be resolved, a hook that throws or overruns its budget, or any other error is logged with its context, and the listing, the call, the spawn and the rule go on as they would without the plugin; a failure that leaves an action unchecked says which. A wait a hook makes beyond its own `$` and `next` calls (the policy load, the agent list another hook started, the session end's last log write) settles at the hook's abort signal, so this plugin is never the one Claude Code ends the shared hooks worker for; the abandoned action proceeds unchecked (tool visibility writes a `hook-aborted` debug row for it).

Rows append to `errors.jsonl`, `warnings.jsonl`, `info.jsonl` and `debug.jsonl` under `$PLUGIN_LOG_DIR/professor/`, else `~/.local/state/professor/logs/`; they never hold a prompt, a transcript, a tool input or a rule's body. Rows stay within 4096 bytes, files and directories are private (0600, 0700), each write runs with a 15-second process timeout, and a level file over 20 MiB moves to `.1`, older generations shifting up to `.5`, with a `log-capped` warning. A failed write keeps its rows for the next one (at most 2000, past which a `plugin-log-rows-dropped` error row counts the dropped ones) and shows one notice per failing streak.

The screen shows only errors and the log's own failing or off notice. Failures of one cause (the failure kind and its message, whatever the hook, loop, tool or listing) show their first line once, then one count line for the rest of their 30 seconds, on a timer and at session end, naming the cause; every failure is still its own row in `errors.jsonl`. Hooks Claude Code ended because a plugin overran the shared hooks worker are one cause per culprit: one screen line naming it, then the count; when the culprit is another plugin, each failure's row is a `hook-cut-by-runaway` error and one `hooks-worker-ended` warning names that plugin, and the chat reloads its plugins by itself (§ Reload plugins in every open chat). Denial reasons returned to the model are product output, not diagnostics.

A Claude Code build that refuses one feature's hooks loses that feature alone and logs it once at the session's start (`visibility-refused`, `rules-refused`, `menu-refused`; a refused `classic.SubagentStart` hook, `subagent-start-refused`; a refused `classic.SubagentStop` hook, `subagent-stop-refused`), the other features working.

## Install

```sh
claude plugin install professor --marketplace rezzminator/professor
```

Or inside Claude Code: `/plugin install professor --marketplace rezzminator/professor`. Then start a new chat, or type `/reload-plugins`. It keeps itself up to date.

- Needs Claude Code 2.1.335 or later, and `pfm` on `PATH` or at `~/.local/bin/pfm`.
- Update by hand: `claude plugin update professor@professor`. Remove: `claude plugin uninstall professor@professor`.
- Sends nothing.
- A chat's first browser call downloads the pinned browser from Google and its tool server from npm, when they are not on the machine yet.

`pfm install` links `pfm` at `~/.local/bin/pfm`; a hook's `PATH` can lack that folder. An older Claude Code rejects the menu's Enter hook and with it the whole plugin, the agent rows included. Logs go to `$PLUGIN_LOG_DIR/professor`, else `~/.local/state/professor/logs`; `libexec/doctor [--since <RFC3339 UTC>]` checks them read-only, one `ok`, `WARN` or `FAIL` line per check: the log folder, the error and warning events since then (24 hours by default) with their fixes, a stale writer lock, the level files' size, the log writer, pfm and the reload signal folder.

## For agents

- Install: `claude plugin install professor --marketplace rezzminator/professor`. It ends with `✔ Successfully installed plugin: professor@professor (scope: user)`. Every option is optional.
- Version: `claude --version` must print 2.1.335 or later; `claude update` fixes an older one.
- Runs: a module inside Claude Code that asks `pfm` for the rows it draws, and the MCP server `headless-chrome`, one process per chat. Nothing of it keeps running once the chat ends.
- Writes: `~/.local/state/professor/` (logs); from a chat's first browser call, `${XDG_CACHE_HOME:-~/.cache}/professor/headless-chrome` ([The headless browser](#the-headless-browser)). Once, in `~/.claude/settings.json`, it turns on Claude Code's auto-update for the marketplace it came from (with `FORCE_AUTOUPDATE_PLUGINS=1` when Claude Code's own updater is off; switch it off in `/plugin` → Marketplaces).
- Sends: nothing about the user or the work; a chat's first browser call downloads the pinned browser from Google and its tool server from npm, and pages a chat opens are fetched like in any browser.
- Check: `claude plugin list` shows `professor@professor` with `Status: ✔ enabled`; bare `/pfm` in a chat opens the chat menu.
- Remove: `claude plugin uninstall professor@professor`. `~/.local/state/professor/` and the browser's folder, `${XDG_CACHE_HOME:-~/.cache}/professor/headless-chrome`, stay until you delete them.
- `Cannot add marketplace "professor"` or `Marketplace "professor" is already added from a different source`: another repository was added under that name. `claude plugin marketplace remove professor` removes it, its plugins and their saved options; then run the install command again for each plugin.

Built and maintained with [Professor](https://github.com/rezzminator/professor).
