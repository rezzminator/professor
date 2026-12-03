// The professor plugin's decisions, each a pure function or class the hooks modules (../hooks/) call with what the
// engine handed them; nothing here touches `$`. The hooks module professor.ts draws each sub-agent's row and opens the
// chat menu on bare `/pfm`.
//
// auto-update.ts — turns on Claude Code's auto-update for the plugin's marketplace, once per config directory.
// door.ts — pfm's door: the program lookup, the agents and menu commands, their contracts and answer checks.
// menu-keys.ts — the chat menu's key, click, wheel and tick reducer, its frame and the post it sends.
// menu-props.ts — the chat menu's props from pfm's answer: noise rules, folding, the cap, keys, start, words.
// menu-search.ts — the chat menu's fuzzy search, its ranking and the lines its list draws.
// menu-view.ts — the chat menu's drawing: one styled line per window row, then the element tree.
// plugin-log.ts — the plugin log: level files, bounded rows, rotation and the write queue.
// pulse.ts — the context pulse an agent row draws.
// row.ts — the body of one sub-agent's row.
// text.ts — terminal cells, cutting, padding and cleaning text.

export {};
