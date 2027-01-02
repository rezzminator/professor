# omp's status lines, sub-agent list, effort switch, agent cap, harvester tools and research agents, artifact tool, handoff compaction, reload, /handoff, crosschat, commands, project rules, agents, commands and skills, and shortened prompt

What `pfm install` puts into an omp home, and the little of it that reaches the model.

## Contents

- [The rule](#the-rule)
- [What is installed](#what-is-installed)
- [The lines](#the-lines)
- [Commands in the prompt](#commands-in-the-prompt)
- [The stash](#the-stash)
- [/exit e](#exit-e)
- [The /login link](#the-login-link)
- [The sub-agent list](#the-sub-agent-list)
- [Opening an agent](#opening-an-agent)
- [Where the figures come from](#where-the-figures-come-from)
- [Selecting with the mouse](#selecting-with-the-mouse)
- [The effort switch](#the-effort-switch)
- [The agent cap](#the-agent-cap)
- [The professor plugin's part](#the-professor-plugins-part)
- [Harvester's tools](#harvesters-tools)
- [The research agents](#the-research-agents)
- [The artifact tool](#the-artifact-tool)
- [Handoff compaction](#handoff-compaction)
- [/pfm:reload](#pfmreload)
- [/pfm:space](#pfmspace)
- [The look of the replies](#the-look-of-the-replies)
- [/read](#read)
- [/handoff](#handoff)
- [crosschat](#crosschat)
- [callmeter's extension](#callmeters-extension)
- [The commands](#the-commands)
- [The project's rules](#the-projects-rules)
- [The project's agents, commands and skills](#the-projects-agents-commands-and-skills)
- [The prompt](#the-prompt)
- [Surfaces that stay in sync](#surfaces-that-stay-in-sync)

## The rule

An omp chat starts with omp's own context and nothing of Professor's but what the owner asked for: no fleet prompt, persona, skill, agent, tool or MCP server. A piece of Professor enters only when the owner asks for that piece. What is installed here keeps the rule: the effort switch, harvester's tools, the artifact tool and handoff compaction, which he asked for, put only the words of their `TEXT` and their results before a model; the research agents, which he asked for too, a line each in the list of agents and their own text before themselves; the project's rules, his ask as well, only the rules' own text and one sentence over them; the project's own agents, commands and skills, asked for too, as omp shows its own; crosschat, which he asked for too, its four tools and the messages sent to the chat; the appended prompt, how the chat talks to him, its own text in the main chat alone; professor's `ui.ts` and `mouse.ts` register no tool, command or prompt and send no message; the agent cap, one sentence, only when it refuses a spawn; `/pfm:reload` is code alone and sends only what `--then` gives and what was queued; `/handoff`, only once he types it, the request for the frontier and the opening of the new chat; and a command's text is sent only when the user types it. A skill would break it, since omp describes every skill to the model in every chat.

## What is installed

For each omp account in use, `wireOMPPlugins` stages the five plugin parts from the versions Claude Code has enabled, after `pfm install` has refreshed those versions. A release works the same way as a checkout.

| Plugin | Stable loader in the omp home | What it brings |
| --- | --- | --- |
| crosschat | `extensions/professor-crosschat.ts` | chat tools and messages |
| engine-sync | `extensions/professor-engine-sync.ts` | project rules, opted-in user rules and the project's agents |
| handoff-compaction | `extensions/professor-handoff-compaction.ts` | handoff compaction and frontier tools |
| professor | `extensions/professor-professor.ts` | status lines and agent list, mouse selection, agent cap, artifact tool, cache policy, commands inside sentences, `/handoff`, quiet waits, prompt cuts, `/pfm:reload`, `/pfm:space`, `/read`, the look of the replies and the page reader's no-proxy guard |
| thinking-harder | `extensions/professor-thinking-harder.ts` | effort switch |

- A plugin's `omp/index.ts` exports a default function that starts the extension. It can import from its own `omp/` and sibling `core/`, and nowhere else in the plugin. Relative imports end in `.ts`, types use `import type`, and the code runs under type stripping.
- Install copies only `.ts` files from `omp/` and any sibling `core/` to `extensions/professor-{plugin}-{hash}/`, where the hash is 12 hex digits of the content. The stable loader re-exports the named and default exports of `./professor-{plugin}-{hash}/omp/index.ts`. Install copies the whole folder first, writes the loader second, and only then removes older copies and the files it replaces. Unchanged copies stay put; a damaged copy is repaired in place.
- An installed older version without `omp/index.ts` leaves the previous files in place and install says a later version has the entry. A plugin planned but not yet installed also leaves them in place. A disabled or absent plugin loses its loader, copies and the files they replaced. Preview changes nothing; uninstall removes only the files and folders pfm owns.
- An open chat continues to run the code it already loaded, even if a later install deletes that hash folder. The code must not read its own staged folder after loading. Omp's `/reload` loads the current extension modules again; a restart, including `/pfm:reload`, also uses the stable loaders. Sub-agents start extensions for their own sessions, not with the parent chat's session state.

The settings, command texts and prompt template still come from pfm. Harvester and callmeter keep their own wiring.

| Piece | Where | Source |
| --- | --- | --- |
| omp's own settings | `config.yml`: the look the UI rests on, omp's own copies of the same facts off, sub-agents on the 5-minute cache, the cap on effort grants off, agents nested 8 deep and 64 at once over the whole tree, no reports of tool faults to omp's makers | `pfm/internal/installer/omp_settings.json`, embedded, with `omp.settings` over it; `wireOMPSettings` |
| harvester's tools | `extensions/professor-harvester.ts` | `omp/index.ts` of the harvester plugin Claude Code has enabled; `wireOMPHarvester` |
| research agents | `agents/{rr,rr-pro,rr-mini,sub-rr}.md` | the plugin's `omp/agents/`; `wireOMPHarvester` |
| `/ultimate` | `commands/ultimate.md` | the body of `templates/global/skills/ultimate/SKILL.md` in the source clone; none without a clone |
| `/closeout` | `commands/closeout.md` | `pfm/internal/installer/assets/omp/closeout.md`, embedded |
| `/housekeeping` | `commands/housekeeping.md` | `pfm/internal/installer/assets/omp/housekeeping.md`, embedded |
| `/iterative-improvement` | `commands/iterative-improvement.md` | `pfm/internal/installer/assets/omp/iterative-improvement.md`, embedded |
| how the chat talks to the user | `APPEND_SYSTEM.md` in the omp home, a link | `pfm/harness-prompts/omp/professor.md` in the source clone; `wireOMPAppend`; none without a clone, and a file or link of the user's stays |
| omp's own rules, shortened | `SYSTEM_TEMPLATE.md` in the omp home | `pfm/internal/installer/assets/omp/SYSTEM_TEMPLATE.md`, embedded; `wireOMPTemplate`, a file without its mark is the user's and stays |

- Every install brings omp's settings to the shipped file with [`omp.settings`](pfm-home.md#ompsettings) over it, through `omp config set`. A key `omp.settings` names is written always. A shipped one is written where the home has no value or still holds the one install wrote last; a value the user set in omp stays, and install says so. To keep a shipped key from being set, give it `null` in `omp.settings`: resetting it in omp alone lasts until the next install.
- What install wrote last stands in `~/.local/state/pfm/omp-settings.json`, per `config.yml`. A home from before that file counts as install's each value named under `beforeRecord` in `omp_settings.json`, a frozen list. A key that left both the shipped file and `omp.settings` is reset where the home still holds install's value. Accounts that share one `config.yml` are written once.
- A setting omp refuses is named and stops none of the others. `pfm doctor` prints `omp settings=differ` with the keys of `omp.settings` a home does not hold, never a value.
- `tui.screen` `fullscreen`: on omp's default inline screen, leaving an opened agent erases the terminal's history and sends the whole chat again, 8.5 MB in a chat of 1,600 tool calls against 0.05 MB (omp 19.9.0, measured).
- A sub-agent of any type writes its cache at 5 minutes; the main chat keeps the lifetime it was started with. omp's setting takes agent names alone, no wildcard, so professor's `omp/cache.ts` rewrites the marks of each request a sub-agent sends (`before_provider_request`). The setting stays for the agents omp ships, whose own cache reckoning reads it. On a ChatGPT login there is no lifetime to set: omp sends none and OpenAI reports none, which the lines show as `cache auto`.
- A request to an Anthropic model starts with its tools. professor's `omp/cache.ts` puts those the main chat and a sub-agent have with the same text first, in one order, and moves omp's mark on the tools behind the last of them: a sub-agent's first request reads them from the main chat's cache. A tool whose text differs between the two (`eval`, `wait`) stays behind the mark. A tool joins the list `SHARED` only when its text is the same in both; one that depends on the agent, the model or a setting would end the shared part.
- A command or agent file of these names pfm did not write is kept, on install and uninstall.
- `pfm uninstall` removes these files and resets each setting that still holds install's value.
- omp loads command files at start or on `/reload`.

Where the callmeter plugin is enabled, `pfm install` also has it put its own extension there: [callmeter's extension](#callmeters-extension).

On a Herdr host `pfm install` also has Herdr put its own state reporter into `extensions/`: [hooks.md](../hooks/hooks.md#native-omp).

The theme is another surface: [theme-sync.md](theme-sync.md). Every colour of the lines but the agents' own is a token of omp's theme, so they follow it.

## The lines

Place tells the parts apart, top to bottom:

1. The prompt between two full rules behind `❯`, drawn by the composer shape `professor-prompt` the extension registers. omp's mode docks on the upper rule; its count of running agents and its hint about them, which the list repeats, are left out.
2. This chat, two columns in: model and effort, the account its tokens are spent from, folder, branch with staged and modified counts, the chat's name; then the context gauge, share and tokens of the window, the chat's life, its age, spend, tokens in and out and tool calls, and the prompt cache with the time since the chat's last request as `🔥 cache 1h/48m 96% · 12m ago` (the entry's lifetime, what is left of it or `cold`, the share of the last prompt read from it; the whole part bold green, `⏳` and yellow in the last 5 minutes, the last minute of a 5-minute entry, `🧊` and red once cold); then one bar per quota window of the model's provider, at 86% of the widest line above, as pfm's status line draws it.
3. A line across the terminal, then `● main` and its agents. With no agent at work neither is drawn. While an agent runs, a light travels the line from the left end to the right every 2.6 seconds, in colours mixed from the theme's, and [each request of an agent](#an-agents-colour-and-its-lights) sends a shorter one along in the agent's colour. With no agent running and the last light gone the line is still and no frame is drawn. A frame, 15 a second, draws that one row again and no other.

The chat's life is the context after each model call from the first to now, a line of up to 28 cells on the scale of the whole window: a compaction shows as a drop. It is drawn with scan lines (`⎽⎼─⎻⎺`), since VS Code's terminal leaves ghosts of block elements (`webgl_glyph_guard_test.go`). Spend, tokens and tool calls are the chat's and every agent's below it. `$?` is a model with no price; `+?` marks a sum that misses one. A narrow terminal gives up whole parts, least missed first, and never wraps.

The time since the last request shows for every model, `cache auto 99% · 12m ago` where the provider names no lifetime and `last request 12m ago` where it reports no cache at all; a chat that has asked nothing yet shows none. It counts from the moment the request goes out, `before_provider_request` in an open chat and the answer's own `timestamp` in the session file after a resume or `/reload`, and a sub-agent's requests leave it alone. It moves in steps of ten seconds up to a minute, then by whole minutes. A narrow terminal gives up every other figure but the context gauge before it.

The account is pfm's mark of the omp account (`accountMark`, for omp's own directory and its profiles 2 to 4) and the login omp uses for this chat and the model's provider (an email without its domain), so a home with several logins shows the one in use. It is the chat's own: an agent on another provider spends from another login.

## The stash

`Ctrl+S` sets the draft aside, images and collapsed pastes included, and the first line says so; the draft returns once the next message to the model is sent, or on `Ctrl+S` in an empty prompt. A command that omp, an extension or a custom command runs leaves it aside: omp empties the prompt again when `/reload` and others are done, and a draft that had returned would go with it. With a draft in the prompt and one aside, they change places. With neither, `Ctrl+S` is omp's own. omp takes the key for its Agent Hub before the composer sees it, so the extension reads it as terminal input, and only while the prompt has the keys. Without omp's screen object, found as below, `Ctrl+S` stays omp's; `Alt+A` opens the hub either way.

The stash lies in `~/.local/state/pfm/omp-stash/{session}.json`, mode 0600, written before the prompt gives the draft up and removed when the prompt has it back. So it outlasts `/reload`, which starts the extension anew, a restart, a crash and a closed window, and shows again wherever the chat is opened. It follows the user into a new chat, a branch or a resumed one; a chat that has its own keeps that, and the other stays with the chat it came from.

## Commands in the prompt

While the message begins with the `/name` of a command omp has (built-in ones and their aliases, extensions', custom, file, skill and prompt ones), that name is drawn in the theme's `accent`; its arguments, an unknown name and a path such as `/tmp/x` stay plain. It is a composer decorator (`addDecorator`), and the names are asked of omp's screen object at each keystroke, so a command loaded later counts. On an omp without either, one warning in its log and no colour.

## /exit e

`/exit e` or `/exit d` ends the chat and its terminal, a running turn included; plain `/exit` stays omp's and leaves the shell. omp's `/exit` takes no word after it, so the extension takes the prompt before the model does, and has omp end with status 75 (`exitclose.CloseStatus`): the seat host closes the pane on it, and the `omp` shell function ends the shell of a pane the chat was typed into.

## The /login link

While `/login` shows its link, `Ctrl+Y` copies it, and a line above says so; nothing reaches the clipboard without the key. omp prints it bare for the terminal's own selection, which the fullscreen screen set here takes away, and a link longer than the screen opens only in part. The extension reads it from the dialog that omp's `showEditorAreaDialog` returns and copies it with omp's own clipboard code. The same fix for omp itself is on branch `fix/login-link-copy` of our fork; once an omp release has it, this part goes.

## The sub-agent list

`●` marks what the screen shows, `○` everything else, `❯` and a lit row what the arrow keys are on. One row per agent, columns aligned: name, type, state and time, gauge, share, tokens over window, its life in 10 cells, model and effort, spend, tokens, tools, cache, then agents below it (`↳`), errors and compactions, and last its title and what it is doing now. A row says `quiet` after a minute with no event and no transcript entry. The list holds the agents at work, oldest first: an ended one leaves at once, except while it is on screen or the arrow keys are on it. Six rows show; with more, a last row counts the hidden ones and says which way they are. After a reload an agent is back at its next event.

### An agent's colour and its lights

Each agent's name has a colour of its own, one of six calm ones (`HUES`), each in a version for dark themes and one for light. They are fixed values: the theme's `subagent1` to `subagent6` hold the colours of warning and success. A new agent takes, in the order agents start, the colour the fewest agents at work have, and keeps it for good, also when it is woken after its end. So two at work share one only from the seventh on, or when one of them was woken. A terminal with 256 colours gets the nearest of those; with 16 the names stay plain.

One light is one request to the model's server, and it leaves the left end as the request goes out; a retry is a request too. Lights leave at least 0.25 seconds apart, since agents started together ask together and would show as one. An agent has at most two on the line, and one that would wait more than 1.3 seconds for its turn is left out. Where lights meet the brighter shows.

The request is seen in the sub-agent's own session, where omp loads the extension too (`before_provider_request`), and told to the chat's copy over a `BroadcastChannel`: omp gives each session an event bus of its own and runs some agents in worker threads from the ninth on. omp's `task:subagent:event` would also tell, but brings every streamed word to the chat. An agent of an agent has no row, so no light.

## Opening an agent

With the input box empty, `↓` enters the list and scrolls through all of it; ended agents open from omp's Agent Hub, `Alt+A`. `↑` and `↓` move, `⏎` shows the picked agent's live transcript in place of the chat's and keeps the keys in the list, so the next `↑` or `↓` is on its way to another agent. A letter leaves the list and starts a message to whoever is on screen; `↑` above the first row leaves it without one. While an agent is on screen, a `main` row leads the list. `Esc` returns to the chat and to typing, also while an agent is still opening, and in the list it never stops the turn.

The extension shows an agent through `ctx.ui.agentView` where omp has it (our patch to omp, not in a release as of 19.9.0). Without it the extension calls omp's own `InteractiveMode.focusAgentSession` and `unfocusSession`. It finds that object by registering an input listener, which passes through `InteractiveMode.interceptInput`, and undoing it at once. On an omp without those methods `⏎` says that `Alt+A`, omp's Agent Hub, opens agents; the rest works on. Checked against omp 19.9.0.

## Where the figures come from

| Fact | Source |
| --- | --- |
| an agent's state, model, effort, context, tools, current step | omp's `task:subagent:progress` and `task:subagent:lifecycle` events |
| tokens, dollars, cache, errors, compactions | the session's own file and the files below its folder, read on from the last position every two seconds, a file that did not grow left closed; in a [quiet](#what-the-lines-cost) chat the files below the folder every 30 seconds; entries older than the session's start were copied in by a fork and are not counted |
| branch and counts | pfm's status-line source daemon, one lookup per checkout for every chat |
| quotas | omp's own usage report (`modelRegistry.authStorage.usage.reports`, what `omp usage` prints), asked for by one chat of the home every two minutes and cached for the others in `~/.cache/professor/`, figures only |

A failed read is logged once in omp's log and leaves the last value drawn.

### What the lines cost

Many chats stay open at once, so a chat costs next to nothing while nothing happens in it. It is quiet ten seconds after its last sign of work: a turn, an agent at work or a line written to a session file. Then its rows are made again only when a fact in them changed (folder, model, effort, name, login, agent on screen, branch, theme) or a clock in them moves (`nextClock`), and an unchanged row set is never repainted. In a long chat making the rows costs most, since omp counts the context over the whole branch each time it is asked for. While a light is on the line, most of a frame's cost is omp's own repaint of the screen.

## Selecting with the mouse

omp's fullscreen screen selects text in the transcript alone; professor's `omp/mouse.ts` adds the prompt and everything below the transcript: drag, double click for a word, triple for a line, and in the prompt shift+click, scrolling past the edge, and typing over what is lit. Colour, `tui.copyOnSelect` and the copy key are the transcript's. A click acts when the button is let go; the second of a double click on a clickable row selects the word if the row still stands there. Lit rows stand still while the button is down, for half a second after the press, and until copied when copy on select is off. In vim's normal and visual modes the prompt selects like any other text, and typing does not replace it. omp has no call for any of this, so the file works on omp's own objects (`TranscriptPointer`, the composer, the driver's `present`); where an omp version lacks one it changes nothing and leaves one warning in omp's log. Checked against omp 19.9.1. Once omp has the prompt's part itself ([PR 22333](https://github.com/can1357/oh-my-pi/pull/22333), open), that part can go here; no open pull request covers the rest.

## The effort switch

On `auto` the main chat's model holds the switch: a turn the user starts runs at `medium`, and `set_effort` moves it until the model changes it again or the user starts a new turn. A message sent while it works, and an agent's result that wakes it, keep the level. A level the user picked stands and `set_effort` refuses. A sub-agent has `ask_effort` alone: its parent reads the request at its next step and grants it by writing the level to `agent://{id}/effort`, which the sub-agent keeps until it ends. An agent whose definition says `auto` starts at `medium`; one that names a level keeps it.

- omp's own `auto` asks a small model to judge each message, and an extension cannot take its place. The switch sets a level in `before_agent_start`, which omp fires before that call, and puts `auto` back when the run ends. A `thinking-harder` entry in the transcript after each such level tells it from one the user picked. A chat killed mid-run before this switch moved may need `auto` picked again. Not told apart: a user picking, during a run, the level the model is on.
- A new level leaves the prompt cache whole on models that take effort per message; omp decides that by model.
- omp lets an agent write its own `agent://{id}/effort`; the switch blocks that `write`.
- Checked against omp 19.9.0.

## The agent cap

omp counts `task.maxConcurrency` for each spawning agent alone, so 64 could run in the main chat and 64 more below each of its agents. professor's `omp/agents.ts` holds the number over the whole tree of a chat: in `before_subagent_spawn` it counts the running sub-agents in omp's agent registry, and refuses a spawn past the number with the sentence in `REFUSED`, all it puts before a model.

- It waits only for the registry lock, never for a place to open. A parent keeps its own place while it waits for its children, so a queue could lock the whole tree.
- omp's own queue comes first: where one agent has the full number of direct children running, its next one waits in omp until one of them ends, and only then reaches the cap. Those children run on, so nothing locks.
- An agent joins the registry only some time after it was let through. Until then it holds a launch reservation there, one of as many slots as may run; the place comes free when the agent joins, when its launch fails or when the chat that started it ends. omp runs some agents in worker threads: they reserve in the main thread's registry, so the count is one for all.
- `task.maxConcurrency` `0` is omp's "no limit", and lifts this cap too.
- An agent that had ended and is woken by a message counts while it runs, but is not stopped: omp fires no spawn hook for it.
- Checked against omp 19.9.1.

## The professor plugin's part

The professor plugin starts each of its `omp/` parts separately. If a part fails to start, it is named in omp's log and the others still start.

- A `wait` that a message ended draws nothing, where omp writes `Wait interrupted by message`. The wait's clock and jobs show as before while it waits.
- omp marks a wait that a job's `notify` output ended the same way, and draws that output inside the wait's card after asking the extension. The extension follows the chat's messages (`message_end`, and the stored branch at a start or a switch), answers "show" for such a wait and for the next wait that takes the output over, and has omp draw the card again (`ctx.ui.refreshTranscript`).
- Checked against omp 19.9.1.

## Harvester's tools

Both the tools and [the research agents](#the-research-agents) are the harvester plugin's own files. `wireOMPHarvester` (`pfm/internal/installer/omp_harvester.go`) copies them from the plugin's folder:

- An installed harvester without an `omp/` folder: a skip line, and what an earlier install left stays. No harvester enabled in Claude Code: the files go.
- An agent the plugin no longer has is removed, told by the mark pfm writes into each one's frontmatter.

omp's `read` and `web_search` cover ordinary pages, local files, scans (as images) and web search, so only what they lack is added:

| Tool | Gives | In Claude Code |
| --- | --- | --- |
| `harvest` | the full text of papers, books, blocked pages and whole threads | `read` |
| `find_works` | papers and books by title or topic, each with the id `harvest` takes | `search_literature` |

- Left out: `search_web` (omp's `web_search`), `download_file` (`curl`), and `read`'s `files`, `offset`, `include_content`, `refresh`, `headers`, `ocr_language`, `engine` and `model`. A text is saved to a file, so the model pages it with omp's own `read`.
- `harvest` calls the `read` of `harvester mcp`, one process per call: the daemon behind it converts papers side by side, where the CLI takes one after another. `find_works` runs `harvester search --json`. The extension shapes the answers: at most 24,000 characters of text an answer, harvester's per-page PDF notes as one count, and recovery instructions in terms of the tools available in omp.
- `ask` works as Claude Code's `WebFetch` does, in its words: each source's whole text goes to a small model with the question, all sources at once, and the answers come back under the source and its file. The call is made in omp's process on the user's own login, by the newest Haiku omp resolves, at medium effort: about 4 seconds for two sources. Harvester's own `ask`, which starts Claude Code or Codex per source, took 190 s for five papers and stays unused here.
- The binary is `${HARVESTER_HOME:-~/.local/share/harvester}/bin/harvester`; without it omp gets neither tool and the interactive session opens with a warning explaining how to install it.
- Every agent has both: omp adds an extension's tools to an agent whatever its definition lists.
- Checked against omp 19.9.1.

## The research agents

`rr` (RR: research and report) and `rr-pro` lead a piece of research and send `sub-rr` diggers; `rr-mini` reads the pages of a known site and gathers their data. The owner asked for them. They are written for omp, and engine-sync makes the other engines' versions from them, never the other way round.

- The main chat gets one line for each in the text of omp's `task` tool. The bodies reach only the agents.
- `sub-rr` stands in that list for its two leads alone. omp has no such setting, so the extension takes the line out of every other agent's request (`before_provider_request`).
- omp's rules for writing code, about 8,700 characters of every sub-agent's prompt, leave these four (`before_agent_start`); three sentences on paging and parallel calls stand in for them.
- The leads need agents nested two deep, which `task.maxRecursionDepth` in `omp_settings.json` allows.
- A run writes its plan, reports and answer below `.professor/RR/` in the folder the chat works in.

## The artifact tool

`artifact` lists the user's artifacts on claude.ai, reads one into a file, and puts an HTML file online as a new private page or as the next version of one. claude.ai has no public interface for them, so the extension runs Claude Code, whose built-in `Artifact` tool reaches them with the user's own login there.

- One `claude -p` session per call, with `CLAUDE_CODE_ARTIFACT=1`, which turns the tool on outside an interactive session. Its small model only passes the call on: the extension checks that the input is the one it sent and answers from the tool's result, never from the model's words. About 5 seconds a call.
- `claude mcp serve` has the tool without a model but refuses every update, as it forgets that the page was read; `force` would drop the protection of a newer version, so it is never sent.
- An update needs a page this chat has read or created, at the version it saw. A page changed since is saved to a file instead, for the change to be made again.
- Claude Code answers a large page with its start and a file holding the whole; the extension takes the file, and strips the skeleton claude.ai puts around every page. Before it publishes over one, the small model has to read all of it, Claude Code's rule, which takes longer.
- Not possible from omp: deleting a page and reading one somebody else made. Claude Code asks the user before either, and has nobody to ask here.
- Left out: comments, page databases, artifact types, asset uploads and page capabilities.
- Without `claude` on PATH omp does not get the tool.
- Checked against omp 19.9.0 and Claude Code 2.1.358.

## Handoff compaction

Handoff compaction is one plugin, `handoff-compaction`, for both engines: its `core/` holds the rules both share, `omp/` the omp extension, `hooks/` and `src/` the Claude Code side. The model holds the frontier, numbered lists, and its tool `handoff_compaction` takes only the changes to it, as plain lines in one text, `changes`; code builds the whole text a compacted chat wakes with. No compaction makes a model write a summary.

- Installed from the version Claude Code has enabled: either a release or a checkout. `core/` and `omp/` go into `professor-handoff-compaction-{hash}/`, under the stable `professor-handoff-compaction.ts` loader, as in [What is installed](#what-is-installed).
- An installed older version without `omp/index.ts` leaves the previous handoff compaction copy in place; install names the missing entry.
- State: the newest custom entry `professor-handoff` on the branch holds the frontier, so a branch, a resume and a restart follow it.
- Sizes: the user sets two, `start` (125k: the first notice, and from where a call compacts) and `ceiling` (60%: compacted without a call), each in tokens (`125k`, `0.6m`) or as a share of the model's window. They stand in `{omp home}/extensions/professor-handoff.json`, one file for every omp home; `/handoff-sizes` shows and sets them, and an open chat takes a change with its next message. `sizesFor` derives the rest: a sub-agent's ceiling is halfway from `ceiling` to the full window, `start` is held at the ceiling / 1.6, a notice comes every `start` / 5, the model is told twice `start` at most, and after a compaction a chat first grows by half of `start`.
- From `start` on a call compacts inside its turn (`ctx.compact` in the mode `handoff`, the text from `session_before_compact`) and the turn goes on. At the ceiling the extension compacts by itself with the newest messages kept. No omp setting is changed.
- The tool's text is one constant, with no size and no word for one kind of agent in it: it is the first of the shared tools, and a changed size leaves every open chat's cache whole.
- A turn that ends from `start` on without a call: a side turn (`ctx.runEphemeralTurn`) asks for it after the reply. A typed `/compact` takes the same way; `/compact` with a method stays omp's. When the user has begun his next turn meanwhile, the answer waits for the reply being written: a call in that reply wins and the answer is dropped, otherwise the chat compacts at that step.
- Files a call asks to carry: only what omp's own `read` would open without asking (`tools/approval` of omp, with the settings, grants and restricted folders of that moment). Any other stands in the wake by name with the reason.
- `core/patch.ts` reads `changes`: `+` adds an item, `- 2` removes one, `[2]` rewrites it, `[2b]` changes its second sentence and leaves the rest. A line it cannot read is named in the call's result; the others hold. A call with the lists as fields, the form before, is still read.
- A notice ends on the frontier as it stands, each sentence with its letter, so the model changes what is out of date right there. An over-sized frontier, which is to be rewritten whole, is not shown.
- The call's row always shows the frontier's lists with what the call changed; a list or an item opens by click.
- omp draws the chat anew after a compaction and puts the cards of agents still at work below it, as if they had started afterwards. `keepOrder` patches `InteractiveMode.prototype.renderSessionContext`, once per omp process, so each card stays where its call stands.
- omp's shake empties old tool calls, the frontier's own among them. From a shake on, the `context` hook shows the frontier as it stood then, in the same request, and those bytes stay until the next shake or compaction.
- A model whose id holds `haiku`, and a window under 40k, get no tool and no notice: omp's own compaction serves them.

## /pfm:reload

`/pfm:reload` goes on with the chat in the same window under another account, or as it is on the newest omp. `pfm chat reload` in a shell, the chat's own or another with `--sock`, asks for the same.

| Typed | Does |
| --- | --- |
| nothing | restarts omp on the same account: newest omp, extensions and settings |
| `2` or `--account 2` | restarts it on that account's home |
| `--model M`, `--effort E`, `--cache 1h\|5m` | alone: switched in place, no restart; with an account or `--new`: the restarted chat has them |
| `--new`, `--hide` | a new chat instead of this one; the old one leaves pfm's lists |
| `--then "prompt"` | sent once the chat goes on |
| `--force` | waits for nothing, and goes to an account whose limit is used up |
| `stop` | gives up a reload that waits |

pfm reads the words (`pfm internal omp-reload read`), so they mean what they mean in Claude Code.

- **Checked first.** `tryStart` starts omp on the other home beside the running chat, with no screen and no session, and has it say whether the model is there, logged in and within its limits. The trial uses the stable `professor-professor.ts` loader; with `PFM_OMP_TRIAL` set, it starts only `reload.ts`. A start that would fail is refused with omp's own reason, and the chat goes on as it was. When the new account uses the same login as the old one, the screen says so.
- **Goes along:** the chat with its cut turn and its sub-agents, model and effort as last chosen, name, draft with images and pastes, the stash, queued messages.
- **Ends with the process:** shell jobs in the background, agents in a workspace of their own, a tool of the main chat, a compaction. A typed reload lists them and asks: wait, go now, stay. One from a shell waits for them and answers what it waits for.
- **From the chat's own shell** the restart comes after the command's result is in the transcript, else omp would run it again. A sub-agent's shell is refused.
- **The restart** is omp's own `/restart`, given another agent directory, through the screen object found as in [Opening an agent](#opening-an-agent). What goes along lies meanwhile in `~/.cache/professor/omp-reload-{session}.json`, mode 0600, removed as it is read.
- **The shell's way in** is the socket `~/.cache/professor/omp-{session}.sock`, mode 0600, one per open chat. A chat with neither the socket nor a terminal is reloaded by crosschat; one on a screen that lacks the extension is told to type `/reload`.
- After the start pfm records the account and the cache length (`pfm internal omp-reload moved`), so its lists and a later open follow.

### /clear and /new

- omp's own `/clear` empties the chat in place: same session, same file, same row in pfm's lists. professor's `omp/reload.ts` turns a typed `/clear` into `/new`, as in Claude Code. While a turn runs it stays omp's, which refuses it.
- After `/new` the old conversation leaves pfm's lists (`omp-reload moved`). An empty one has no row, and one a `/handoff` came from stays: the new chat names it as its parent.
- `/resume` in omp, or a start on a chat with messages, lists it again (`omp-reload shown`).
- Not covered: omp failing after the trial went well and the old process is gone. The terminal then shows why, and the chat is opened by hand.
- `startOMP`, `tryStart` and `accountHome` are shared with `/handoff` within the professor plugin.
- Checked against omp 19.9.1.

## /pfm:space

`/pfm:space name` moves the chat to the Herdr workspace of that name and keeps it there; bare, it returns the chat to its project's. A name of several words stands in quotes. professor's `omp/space.ts` runs `pfm chat space` and shows its one line, or its reason for a failure, on the screen: no model turn, as in Claude Code. It hands pfm the session on the screen the way omp's own shells do (`PI_SESSION_ID`, `PI_SESSION_FILE`), so it moves the right chat after `/new` too.

## The look of the replies

Every reply in the chat is drawn for a reader whose eye loses its place: each sentence starts a row, no row is wider than 80 characters however wide the pane, and an empty row follows a sentence of more than one row and every third one. Lists and quotes keep their indent and get no empty rows; code, tables, diagrams, links and paths stay as written. Only the drawing changes: the session, `/export` and the model keep the text as it came.

- `/read off` and `/read on` switch it, `/read lines` and `/read bold` its two parts: a row per sentence (on at first) and bold word starts (off at first, since they drown the bold words a reply means). The chat follows at once, other open chats after `/reload`. `~/.local/state/pfm/omp-replies.json` keeps the switches.
- professor's `omp/replytext.ts` turns markdown into markdown and needs nothing of omp; `omp/reply.ts` registers it with `registerAssistantTextRenderer`, which omp asks only while `extensionRenderers.assistantText` is on.
- A reply that is still coming is drawn again with every piece, so a row once started must not move: a sentence counts as ended once the next one's first character is there, and nothing behind an open backtick is split.
- The cost: omp streams replies without its smooth typing while an extension holds a renderer. A chat started with the look off registers none and keeps it.
- The column: without it a sentence on a pane of 250 columns is one line of 200 characters, and the look is hardly seen. omp does not tell a renderer the width, so `reply.ts` reads it off the terminal; under 90 columns the pane breaks the rows itself, and crossing that width draws the replies again. Tables, code and headings keep their width.
- Not covered: the model's thinking. omp lets an extension add below a thought, never change how it is drawn.

## /read

`/read` opens the last reply on a screen of its own, drawn for a reader whose eye loses its place: one sentence lit and the rest dimmed, the lit one always at the same height, and the text in parts of about a minute, with a strip of the parts on top and what is left of them below. `/read {file}` opens a text or markdown file the same way. Typed, code alone does it: no model turn.

- Keys: `↓` next sentence, `space` next part, `p` moves on by itself, `?` lists them all, `esc` goes back. A click reads on from that sentence; the wheel looks around.
- Off until switched on: every sentence on a line of its own (`l`), bold word starts (`b`).
- Code, a table, a diagram and a formula block are one step each, drawn by omp's own markdown; one taller than the screen scrolls through before the next sentence comes.
- The last reply is the last one that ended its turn: text a model wrote between two tool calls is not taken for it.
- `~/.local/state/pfm/omp-read.json` keeps the switches, the speed and the place in the last texts read, by a hash of the text, never the text.

professor's `omp/readtext.ts` makes sentences and parts out of omp's markdown tokens and needs nothing of omp; `omp/read.ts` is the view. omp's `ctx.ui.custom` gives decoded keys and the mouse to a canvas node alone, so the view is one, made with `jsx("canvas", …)` and painted again by a signal. omp's modules are imported when `/read` is typed, so an omp that moves one costs `/read` with its reason on the screen, and nothing else of the plugin. The typeface, its size and its spacing are the terminal's.

## /handoff

`/handoff` goes on with the work in a fresh chat in the same window, in about 6 seconds. The model makes one `handoff_compaction` call in a side turn; code writes that frontier and the recorded facts to a file, and the new chat holds the frontier as its own. The old chat stays as it was, for `/resume`.

| Typed | Does |
| --- | --- |
| `/handoff words` | the words reach the model with the request, and the new chat as its first message; a model named in them is the one it runs on |
| `/handoff account 2` | the new chat starts on that omp account, seen to start there before the old one closes |
| `/handoff --branch` | the new chat opens in a window of its own through crosschat, and the old one goes on |
| `/handoff --again` | starts from the last saved handoff without asking the model: this chat's, else this folder's, else the newest |
| `/handoff --local` | omp's own command of that name, which writes a document |

- **Goes along:** frontier, the user's messages, files, commands, open todos, the skills in force, `local://` files, name, model and effort, and what the user sends while the model writes. The old chat is read at `session://{id}`.
- **Something still runs:** a turn, a job or an agent makes it ask: wait and go by itself, go now, or stay. Going now ends them, and the new chat is told what they were doing. Esc stops it while the model writes.
- **A failure** leaves the user in the old chat, with the reason and his words back in the prompt.
- **The file** is `${XDG_STATE_HOME:-~/.local/state}/pfm/handoff/{time}-{session}.json`, mode 0600, kept 30 days. `PROFESSOR_HANDOFF={file} omp` starts from one in any terminal.
- A model without the handoff tool writes no frontier: the new chat starts from the facts and the old chat's last reply.
- pfm counts the opening as a prompt, so the chat is in the resume list before the user writes in it.
- It uses `reload.ts` for accounts and `ui.ts` for omp's screen object. It registers nothing if the handoff-compaction loader (`../../professor-handoff-compaction.ts` from `newchat.ts`) is missing.
- Checked against omp 19.9.1.

## crosschat

The `professor-crosschat.ts` loader starts crosschat's `omp/index.ts`, which in turn loads the extension printed by `crosschat omp-extension`, so a chat opened by typing `omp` has what one crosschat starts has: the tools `chats`, `message`, `new_chat` and `end_chat`, a place in the chat list, and messages from other chats.

- The words of the tools are crosschat's (`plugins/crosschat/internal/tools/model.go`), the same in every engine. A sub-agent gets none.
- An omp crosschat started has loaded the extension already (`-e`): the second loading stays off by itself.
- Without crosschat's binary the file does nothing.

## callmeter's extension

`extensions/callmeter.ts` lets callmeter record omp's chats as it records Claude Code's. The file is callmeter's: `wireOMPCallmeter` (`pfm/internal/installer/omp_callmeter.go`) only runs `callmeter omp install --home {home}`, and `callmeter omp uninstall --home {home}` on `pfm uninstall`. It gives the model nothing.

- The callmeter run is the plugin's that Claude Code has enabled, through its launcher, which downloads a missing binary. A preview downloads nothing.
- Homes that link one `extensions` folder get one install.
- No callmeter, one that cannot run, or one whose `help` lists no `omp`: a skip line, no failure. An uninstall that cannot run callmeter names the file it leaves.
- callmeter runs under `claude.env` and the `PLUGIN_LOG_DIR` of Claude Code's settings and writes those it knows into the extension, since omp reads no Claude settings. A changed value takes effect with the next `pfm install`.
- `pfm doctor` prints `omp callmeter=installed`, `missing` (a warning) or `unsupported` where callmeter's binary and an omp account are both there.
- callmeter reads omp's session files, prices and limits itself, so [the cost ledger](cost-ledger.md) and the status line's meter hand-off have no part in it.

## The commands

omp adds the words typed after a command. `/ultimate` is its skill's body word for word under omp's frontmatter; the skill's own description stays out: it sends novel visual work to the `imaginator` agent, which omp lacks. `/closeout` has a text of its own, since the skill names Claude Code's tools: it asks through `ask`, preselecting nothing that acts, and ends the chat with crosschat's `end_chat` without asking first. `/housekeeping` is written for omp, which has no `gitter`: `~/.claude/scripts/housekeeping.sh` lists every leftover of a repository and its submodules with its proof and removes the proven ones, and the model settles only what the script cannot prove. `/iterative-improvement` is `/improve:iterative` rewritten for omp: the call is the go, the cap is set by the model, one probe a round, and it writes into the same lab folders.

omp expands a command file only where the message begins with its name. professor's `omp/commands.ts` lets the commands in its `ANYWHERE` be named inside a sentence: the whole message is then sent as what follows the command. omp takes those words apart like arguments, so quotation marks around a word fall away. A command that ends or removes something stays out of `ANYWHERE`.

## The project's rules

omp reads `AGENTS.md` and `CLAUDE.md` but no `.claude/rules/`. engine-sync's `omp/index.ts` adds a `<rules>` section to the system prompt of the chat and of every sub-agent, from the rule folders between the working folder and the home folder; of two rules with one file name the nearer counts.

- A rule without `paths:` stands there whole. One with `paths:` is one line: its globs, its file, its first line.
- `visible-to:` is kept as on Claude Code: `main` is the chat, any other name an agent's type. A rule for agents omp lacks reaches nobody.
- A generated `AGENTS.md` may hold rules under `<!-- rule: … -->`: such a rule is not added twice, and one the agent must not see is cut from the prompt.
- A user-level rule directly in `~/.claude/rules` arrives only with `omp: true` in its frontmatter. The rules for absolute-path removal and web requests ship with that opt-in.
- The rules are read once per chat and folder, so a rule edited meanwhile leaves the prompt cache whole; `/pfm:reload` brings it in.

## The project's agents, commands and skills

What a project keeps in its own `.claude/` reaches omp; what stands in `~/.claude`, and so everything of Professor's, does not.

- Commands and skills come through omp's own provider `claude`, which reads the project alone. It is on as long as `disabledProviders` under `omp.settings` in `pfm.config.json` does not name it.
- A command whose text holds `{{`, `{%` or `{#`, as a docker format string does, fails in omp's own template parser; engine-sync's `omp/commands.ts` fills it in instead. A `` !`command` `` line stays text, which the model runs itself.
- Agents are copies: omp looks for agents only in `.omp/agents`, so engine-sync's `omp/agents.ts` writes each `.claude/agents/{name}.md` there with omp's tool names, its model and its effort, at the start of a chat and again before a turn. A `.gitignore` beside them keeps them out of the project's git. An `.omp/agents` file the project wrote itself wins over the agent of the same name, and an agent linked in from outside the project stays out.
- A project that wants none of it says `enableClaudeProject: false` under `commands` and `skills` in its `.omp/config.yml`, which takes the agent copies away too. This repo does, in a tracked file: its agents and commands are Professor's.

## The prompt

omp's own words are shortened to the lines the owner kept: what his rules contradict, what stands twice, and what a tool's text or help page says anyway is gone. A few lines are reworded, among them that a failing test is fixed whoever broke it. Professor adds two texts, the next two points.

- `APPEND_SYSTEM.md`, which omp puts behind its own prompt in the main chat and in no sub-agent, is how the chat talks to the user: shape, Verdict, what it holds back. It is a link to `pfm/harness-prompts/omp/professor.md`, so an edit there reaches the next chat, and an open one on `/reload`. The shared head and tail of the other engines' prompts stay out.
- `SYSTEM_TEMPLATE.md` replaces omp's first block, for the chat and every sub-agent; it is omp's file of that version with the lines taken out and seven coding rules put in, six at the end of its `# Engineering` list and one on new tests, since omp gives no other text to the chat and its sub-agents alike. A research agent never sees it: harvester's extension puts its own three sentences there.
- professor's `omp/prompt.ts` cuts the rest: the browser, commit and binary-analysis blocks, the closing reminders and a sub-agent's instructions (`before_agent_start`), the texts of `bash`, `eval` and `task` (`before_provider_request`). The role text of the agent `task` alone is cut; another agent's is its author's.
- A project's `SYSTEM.md` or `SYSTEM_TEMPLATE.md`, or a user's `SYSTEM.md`, beats the template.
- After an omp update: omp's own changes to its first block do not arrive. Compare `packages/coding-agent/src/prompts/system/system-prompt.md` between the version named in the template's last line and the new one, take over what is wanted, and name the new version there. A cut that no longer finds its line in the main chat or the `task` agent warns once in omp's log: `professor-prompt: omp's text no longer has …`.
- A changed tool text costs every open chat its prompt cache once, so such cuts go in together.
- Checked against omp 19.9.1.

## Web search

`providers.webKeyless` is on: `web_search` asks Parallel's free service first, without a key, then the model provider's hosted search, then omp's other free engines. Of 46 questions with known answers Parallel's results held 45, Anthropic's hosted search 42, three of its misses an outdated version (omp 19.9.1, one run each). Parallel refuses some searches sent back to back; those go to the next in line.

The same switch lets omp's page reader send a page it cannot read to `r.jina.ai`. professor's `omp/web.ts` answers every request to that host with a 403 inside omp, so the reader goes on without it. It does not reach a command run in the shell; the global rule `web-requests.md` covers that.

## Surfaces that stay in sync

- professor's `omp/ui.ts` ↔ this page ↔ `omp_settings.json`.
- `omp_settings.json` ↔ `omp.settings` in `example.pfm.config.json` (`TestExampleOMPSettingsAreTheDefaults`).
- The gauge's width ↔ `pfm/internal/statusline/pulse.go`; the quota bar's 86% ↔ `quotaRowPercent` in `full_width_row.go`.
- `composer.shape` in `omp_settings.json` ↔ `PROMPT_SHAPE` in professor's `omp/ui.ts`.
- `CLOSE_STATUS` in professor's `omp/ui.ts` ↔ `exitclose.CloseStatus`.
- `Order` in professor's `omp/reload.ts` ↔ `OMPOrder` in `pfm/internal/chatrouter/reload_omp.go`; the socket's path in both; `TRIAL_MS` stays below `ompReloadAnswer`.
- `OPENING` in professor's `omp/newchat.ts` ↔ `ompHandoffOpening` in `pfm/internal/index/omp_read.go`.
- `LEADS` and `RESEARCH` in harvester's `omp/index.ts` ↔ the names in its `omp/agents/`.
- `ompCommands` ↔ the name of the `ultimate` skill.
- `assets/omp/closeout.md` ↔ `templates/global/skills/closeout/SKILL.md`: the same job in omp's and Claude Code's tools; a new rule for one is weighed for the other.
- `assets/omp/iterative-improvement.md` ↔ `templates/global/commands/improve/iterative.md`: the same job and the same lab folders; its name in `ompCommands` ↔ `ANYWHERE` in professor's `omp/commands.ts`.
- `omp: true` in `templates/global/rules/` ↔ the user-level rules engine-sync brings to omp.
- `SYSTEM_TEMPLATE.md` and professor's `omp/prompt.ts` ↔ omp's own prompt texts (see [The prompt](#the-prompt)).
- The first line of `SYSTEM_TEMPLATE.md` ↔ `CODING` in harvester's `omp/index.ts`, which finds the block by it.
- `providers.webKeyless` in `omp_settings.json` ↔ professor's `omp/web.ts`: the first is on only while the second stands.
- `assets/omp/housekeeping.md` ↔ the verdicts and options in the header of `templates/global/scripts/housekeeping.sh`.
