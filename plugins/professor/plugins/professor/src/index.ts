// The professor plugin's decisions, each a pure function or class the hooks modules (../hooks/) call with what the
// engine handed them; nothing here touches `$`. The hooks module professor.ts draws each sub-agent's row, opens the
// chat menu on bare `/pfm` (menu.ts), runs tool visibility (visibility.ts) and the visible-to rules (rules.ts).
//
// abort.ts — a hook's wait on work it does not own, raced against its abort signal.
// agent-types.ts — each loop's agent type by id, and the loops already reported as nobody.
// auto-update.ts — turns on Claude Code's auto-update for the plugin's marketplace, once per config directory.
// background-commands.ts — which background commands a stopping sub-agent started and left running.
// door.ts — pfm's door: the program lookup, the agents and menu commands, their contracts and answer checks.
// failure-screen.ts — what a failure puts on the screen: one line and one count per cause, a runaway's culprit.
// menu-keys.ts — the chat menu's key, click, wheel and tick reducer, its frame and the post it sends.
// menu-props.ts — the chat menu's props from pfm's answer: noise rules, folding, the cap, keys, start, words.
// menu-search.ts — the chat menu's fuzzy search, its ranking and the lines its list draws.
// menu-view.ts — the chat menu's drawing: one styled line per window row, then the element tree.
// plugin-log.ts — the plugin log: level files, bounded rows, rotation and the write queue.
// pulse.ts — the context pulse an agent row draws.
// reload.ts — the reload signal: one chat asks, every open chat running the plugin reloads its plugins.
// row.ts — the body of one sub-agent's row.
// rules-compaction.ts — which loop a compaction's SessionStart starts.
// rules-delivery.ts — which rules a loop receives and the text it is given.
// rules-visible-to.ts — a rule file's frontmatter: its visible-to filter and paths scoping.
// text.ts — terminal cells, cutting, padding and cleaning text.
// visibility-failures.ts — tool visibility's failure classification and diagnostic texts.
// visibility-frontmatter.ts — the `visibility` field of an agent, skill or command definition.
// visibility-listings.ts — the listing rewrites, every byte not removed kept.
// visibility-plugin-roots.ts — where an enabled plugin lives, from Claude Code's plugin records.
// visibility-policy.ts — who may see and invoke what: matching, rules, verdicts and refusal text.
// visibility-spawns.ts — a fresh spawn told from a resume.

export {};
