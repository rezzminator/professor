// Handoff compaction for omp. The model holds its frontier, numbered lists, and sends only changes to them; code builds
// every text from what is held, so no compaction makes a model write a summary.
// Installed by `pfm install` as {omp home}/extensions/professor-handoff.ts; edit the
// source in the Professor clone (pfm/internal/installer/assets/omp/), never the copy.
//
// TEXT is every word this file puts before a model.
//
// The frontier is a custom entry of the session, the newest on the branch wins: branches, resumes and restarts follow it.
// What happened in the chat is read from the raw branch: a shake empties the calls it cut everywhere else.

import { createReadStream, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { readdir, stat } from "node:fs/promises";
import { homedir, tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";

export const NAME = "handoff_compaction";
/** The type of the entry that stores a call: `Stored`. */
export const KEEP = "professor-handoff";
/** The type of the entry that keeps a slash command as the user typed it: `Typed`. */
const TYPED = "professor-handoff-typed";
/** professor-effort.ts writes this entry after a level it set itself: the user's choice is still `auto`. */
export const EFFORT = "professor-effort";
/** The type of the entry professor-newchat.ts opens a chat with that takes over another's work: that chat's `Facts`. */
export const TAKEN = "professor-handoff-taken";
/** The type of the entry that records what the model was shown of its size: `Shown`. */
const SHOWN = "professor-handoff-shown";

/** A smaller window has no room for this: such a model keeps omp's own compaction, as Haiku does. */
const WINDOW_LEAST = 40_000;
/** omp gives a hook 30 seconds, then has a model write a summary. */
const WAKE_MS = 20_000;
/** A model at 40 tokens a second writes 24,000 in this time, its thinking and a frontier. */
export const ASK_MS = 10 * 60_000;
/** A frontier over this many tokens is to be rewritten. */
const FRONTIER_MOST = 25_000;
/** Measured on 9,256 frontier calls: a frontier is dense with paths, numbers and names. */
const CHARS_PER_TOKEN = 2;
/** The user's newest messages the wake carries whole, in words. */
const WORDS_KEPT = 4_000;
const SKILL_MOST = 20_000;
const FILE_LINES = 250;
/** Where a carried file of few, enormous lines is cut. */
const FILE_CHARS = 40_000;
/** What is read of a carried file, in bytes. */
const FILE_READ = 8_000_000;
const FILES_SHOWN = 15;
const COMMANDS_SHOWN = 20;
const COMMAND_CHARS = 1_000;
const PROMPT_CHARS = 300;
const MODELS_SHOWN = 10;

const LISTS = ["orders", "goals", "decisions", "done", "remaining", "blocked", "findings"] as const;
type List = (typeof LISTS)[number];
/** `round`: the compactions the frontier had passed when the item was added or last edited. `title` names the item in the call's row and in the wake. */
export type Item = { id: number; text: string; round: number; title?: string; waits?: string };
export type LoadFile = { path: string; lines?: string; why?: string };
/** `ids`: each list's next free number. `skills`, `files` and `model` are for the next compaction; `model`: the `provider/id` to continue on, asked for while on `from`. */
export type Frontier = {
	next?: string;
	rounds: number;
	ids: Record<List, number>;
	lists: Record<List, Item[]>;
	places: Record<string, string>;
	skills: string[];
	files?: LoadFile[];
	model?: { id: string; from: string };
};
/** One thing a call did, kept as data so that a row can be drawn from it without reading text. */
export type Change =
	| { list: List; op: "add" | "remove" | "edit" | "close"; id: number; old?: Item; new?: Item }
	| { list: "places"; op: "add" | "remove" | "edit"; key: string; old?: string; new?: string }
	| { list: "next"; op: "add" | "remove" | "edit"; old?: string; new?: string };
/** What a call leaves in the session. `tokens`: the context when it was made. `call`: its id, unless a side turn made it. */
export type Stored = { frontier: Frontier; changes: Change[]; rewrote: boolean; tokens?: number; call?: string };
/** `start`: the first notice, and from where a call compacts. `every`: the next notices. `most`: what the model is told a context may reach. `ceiling`: compacted without a call. */
export type Sizes = { start: number; every: number; most: number; ceiling: number };
/** A size as the user wrote it, and its tokens in a window. */
type Size = { text: string; of(window: number): number };
/** What the user sets; `sizesFor` derives every other size from it. */
export type Config = { start: Size; ceiling: Size };

const k = (n: number) => `${Math.round(n / 1000)}k`;
/** Compared as both are shown, or a text could say that 125k is under 125k. */
const reaches = (tokens: number, start: number) => Math.round(tokens / 1000) >= Math.round(start / 1000);
const num = (n: number) => n.toLocaleString("en-US");
const codeOf = (error: unknown) => (error instanceof Error && "code" in error ? error.code : undefined);

export const TEXT = {
	/** The same for every model, size and agent: the main chat and its sub-agents read it from one cache (professor-cache.ts). */
	tool: [
		"handoff_compaction replaces omp's own compaction here. Your frontier, the numbered lists you write with this tool, is all you keep once a compaction drops what you have read: you wake to it and the recorded facts, and go on from its `next`, within its `orders`. Which agents and jobs still run stands in the wake alone.",
		'You keep your own context small: every request re-sends all of it. A line such as `[Context-size: 152k of 250k]` after a tool result gives its size and the most it may reach, and means a call now compacts; before that a call only updates the frontier. When a notice asks for the call, make it between two steps, at the end of the edit or check in hand, never of the whole work: the last result saved, nothing read yet for the next, an unfinished step left in `remaining`. With `now` or `rewrite` it always compacts. A call that compacts is the last thing you write: no text and no other call in that message. It is installed at once, and you go on from the wake.',
		"Send only changes. Every call also removes what is finished, lifted, wrong or of no more use, edits what changed, and records the outcome of every message of the user or your parent. One fact or step an item. A long text a later step needs goes into a `local://` file, named in `places`.",
		"A sub-agent's task message is gone once its frontier holds a goal and a next: it puts the rules in orders, in their words, and edits them when its parent changes them.",
		'Example: {"next": "Run the gate", "done": {"add": [{"title": "Parser merge", "text": "Parser merged, 41 tests pass"}]}, "findings": {"edit": [{"id": 4, "text": "..."}]}, "remaining": {"remove": [3]}, "places": {"parser entry": "src/parse/index.ts:40 parseAll"}}',
	].join("\n\n"),
	goals: 'The separate pieces of work the user asked for, a short name each: `add` ["Price increase"]. A new ask is a new goal, never written over another. `close` [{"id": 2, "result": "merged as 4f2c, 41 tests pass"}] when the user calls it finished or dropped: the result keeps every value, name and path he may ask for again, and what only that goal needed leaves in the same call.',
	next: "Every call: the first concrete action after the wake.",
	decisions: "Rulings on how something gets done, the user's in his words, each with its undo.",
	done: "Finished pieces, each with how it was verified and each figure with its command.",
	remaining: 'Every step left, in order. A step may add "before": 4, its place, and "waits": an agent\'s id or name, or "user".',
	blocked: "Questions and choices on hold until the user answers, in his words.",
	findings: "What the work found out, while it is still acted on: causes, measurements with figure and source, your own choices with why, errors verbatim, commands you will run again.",
	orders: "Rules of the user's that bind the rest of the work (a prohibition, a limit), in his words; an instruction for one part of the work is a step in remaining. Edit one he changes. One he lifts leaves whole, with no note that it was lifted. You lift only a rule given for a goal now closed.",
	places: 'Where things are, so you open them instead of searching again: {"what you had to look for": "path:line name"}. A key sent again replaces its place, null removes it.',
	load_files: 'Files put into the new context: [{"path": "/absolute/path", "lines": "10-40,60-85", "why": "one line"}], 250 lines each at most.',
	keep_skills: "Every call: the loaded skills and commands the work ahead still follows, by name; [] for none. Only these keep their text and their rules: keep a mode the user switched on until he lifts it, drop a manual whose step is finished.",
	model: "The model to continue on, as the user names it, only when he asks for it (a sub-agent: when its task message does).",
	now: "true only when the user asks to compact now: this call compacts at any context size.",
	rewrite: "true when a notice says your frontier is over-sized, or when the user asks you to rewrite it: this one call then holds the whole frontier, every item sent with `add`, whatever it leaves out is gone, and it compacts at once at any context size. Merge duplicates, drop what is lifted or wrong, copy orders and remaining word for word.",

	size: (tokens: number, most: number) => `[Context-size: ${k(tokens)} of ${k(most)}]`,
	args: (held: boolean, sub: boolean) => held ? "with only what changed since your last frontier" : `with goals, next and what the rest of the work needs added to orders, decisions, done, remaining and findings${sub ? ", the rules of your task message that still bind in orders, in its words" : ""}`,
	argsRewrite: 'with "rewrite": true and your whole frontier rewritten from scratch: goals, next and every list, each item sent with add, nothing that is still needed left out',
	notice: (n: number, tokens: number, most: number, args: string, sub: boolean) => {
		const open = "what is unfinished goes in remaining, and you go on from it right after";
		const finish = sub ? "Only if your very next step is the final report, send that instead." : "Only if your very next message is the final reply, write that instead: you are asked for the call after it.";
		const call = `${NAME} ${args}`;
		if (n === 1) return `handoff-compaction: context ${k(tokens)}. A context here stays under ${k(most)}. Compact at the end of the step in hand, which is the one edit or check you are in the middle of, never the whole piece of work: then, before you read or start anything else, call ${call}. The work need not be finished: ${open}. ${finish}`;
		if (n === 2) return `handoff-compaction: context ${k(tokens)}, of ${k(most)} at most, and one notice unanswered. Your next call is ${call}. Finish nothing first: ${open}. ${finish}`;
		if (n === 3) return `handoff-compaction: context ${k(tokens)}, of ${k(most)} at most, and 2 notices unanswered. Before any other call or text, call ${call}. That only a few calls are left, or that there is still room, is no reason to wait: ${open}.`;
		return `handoff-compaction: context ${k(tokens)}, of ${k(most)} at most, and ${n - 1} notices unanswered. Stop where you are, finished or not, and call ${call}, and nothing else: all other work waits for the wake.`;
	},
	last: (tokens: number, ceiling: number, args: string, held: boolean) => `handoff-compaction: context ${k(tokens)}, the limit ${k(ceiling)}. Last notice: call handoff_compaction now, before your next reply or tool call. Without it your context is compacted at ${k(ceiling)} ${held ? "with your frontier as your last call left it: you wake on that and the recorded facts" : "with no frontier from you: you wake on the recorded facts alone"}, and every finding, edit and open question you have not stored is gone. Send it ${args}.`,
	ended: (tokens: number, args: string) => `handoff-compaction: your turn ended at ${k(tokens)}. Call handoff_compaction ${args}. Write nothing else: the user has your reply, and only the call is wanted.`,
	sideTurn: "The user has your reply. Of the tools, only handoff_compaction runs now: call it.",
	typed: (focus: string, args: string) => `The user typed /compact${focus ? `: ${focus}` : ""}. Call handoff_compaction with \`now\`, ${args}.`,
	prompts: (list: string[]) => `\n\nThe user's messages since your last frontier call (${list.length}):\n${list.map((p) => `- "${shorten(oneLine(p), PROMPT_CHARS)}"`).join("\n")}\nEach one's outcome goes in this call.`,

	updated: (start: number, tokens: number) => `Frontier updated. Nothing compacts: a call compacts from ${k(start)} and your context is at ${k(tokens)}.`,
	stored: "Frontier stored. It is installed before your next request.",
	notCompacted: (cause: string) => `Frontier stored, but nothing compacted: ${cause}. Go on with your work.`,
	running: "Frontier stored. Another compaction was already under way: its wake may not show what this call changed.",
	moved: "the user went to another chat or branch",
	added: (list: string, ids: number[]) => `Added to ${list}: ${ids.map((id) => `[${id}]`).join(", ")}`,
	removed: (list: string, id: number, text: string) => `Removed from ${list}: [${id}] ${text}`,
	edited: (list: string, id: number, was?: string) => `Edited in ${list}: [${id}]${was === undefined ? "" : `, was: ${was}`}`,
	closed: (id: number, text: string, result: string) => `Closed goal [${id}]: ${text} — ${result}. Remove or edit every item only it needed, and each order given only for it.`,
	closedItem: (id: number, text: string, result: string) => `Goal ${id} closed: ${text} — ${result}`,
	noResult: "(no result given)",
	placed: (set: number, removed: number) => `Places: ${[...(set ? [`${set} set`] : []), ...(removed ? [`${removed} removed`] : [])].join(", ")}`,
	next_: { add: "next set", edit: "next replaced", remove: "next removed" },
	nextKept: (next: string) => `next kept: ${next}`,
	already: (list: string, id: number) => `Skipped in ${list}: already [${id}]`,
	unread: (at: string, wanted: string) => `${at} is not ${wanted}: skipped.`,
	notLive: (at: string, id: number) => `${at}: [${id}] is not a live item: skipped.`,
	alsoGone: (at: string, id: number) => `${at}: [${id}] is also removed: removed.`,
	same: (at: string, id: number) => `${at}: [${id}] already reads so: unchanged.`,
	addedLast: (at: string, id: number) => `${at}.before: [${id}] is not a live step: added last.`,
	goalsRemove: "goals.remove: a goal leaves only by close, with its result: nothing removed.",
	placeGone: (key: string) => `places["${key}"] is not held: nothing removed.`,
	noField: (key: string) => `${key} is no field: not stored.`,
	switches: (id: string) => `model: you continue on ${id} from your next compaction on.`,
	alreadyOn: (id: string) => `model: you are already on ${id}: no switch.`,
	noModel: (asked: string) => `model "${asked}": no available model has this name: no switch.`,
	manyModels: (asked: string, ids: readonly string[]) => `model "${asked}" may mean ${ids.slice(0, MODELS_SHOWN).join(", ")}${ids.length > MODELS_SHOWN ? ` and ${ids.length - MODELS_SHOWN} more` : ""}: no switch.`,
	notSwitched: (id: string, cause: string) => `model: the switch to ${id} failed: ${cause}.`,
	badLines: (at: string, lines: string) => `${at}.lines "${lines}" is not a range like "10-40" or "1-60,160-185": carried from line 1.`,
	rewriteEmpty: "rewrite held no item: your frontier stays, changed only as the lines here say.",
	rewritten: (before: [number, number], after: [number, number]) => `Frontier rewritten: ${before[0]} → ${after[0]} items, ${num(before[1])} → ${num(after[1])} tokens`,
	saved: (path: string) => `The frontier you replaced is saved whole in ${path}.`,
	notSaved: (cause: string) => `The frontier you replaced could not be saved: ${cause}.`,
	over: (tokens: number) => `Your frontier is ${num(tokens)} tokens, over the ${num(FRONTIER_MOST)} limit: your next compaction call is handoff_compaction with "rewrite": true, which rewrites the whole frontier from scratch.`,

	head: (id: string, orders: boolean, next: boolean) => `[handoff-compaction] Your context was compacted. Below is what this chat's record holds, then your frontier: ${next ? "continue from its ## Next" : "go on from it"}${orders ? ", within the standing orders" : ""}. For an exact older detail, grep \`history://${id}?detail=result:full\`.`,
	uninvited: (id: string, tokens: number, held: boolean, next: boolean, sub: boolean) => `[handoff-compaction] Your context reached ${k(tokens)} with no handoff_compaction call, so it was compacted without you. Below is what this chat's record holds${held ? `, then your frontier as your last call left it: what you did since is missing from its ${next ? "## Done, ## Remaining and ## Next" : "## Done and ## Remaining"}, and the files and commands show it` : `; you wrote no frontier, so take the goal from ${sub ? "your task message" : "the user's messages"}`}. Your newest messages follow word for word: continue from where they leave off, and bring the frontier up to date with one call after this step. For an exact older detail, grep \`history://${id}?detail=result:full\`.`,
	switched: (id: string, sub: boolean) => `You continue on ${id} since this compaction, as ${sub ? "your task message" : "the user"} asked: that request is done.`,
	oversized: [
		"===== ATTENTION: FRONTIER OVER-SIZED =====",
		'Your frontier is over 25k tokens. At your next compaction, call handoff_compaction with "rewrite": true and rewrite the frontier from scratch. Look around and gather all the data you need; make sure you miss and forget NOTHING.',
		"Get your shit together: lose no data when you compact the items, sort everything, keep the frontier efficient and clean.",
		"What stays in front of you stays whole: every goal, every order, every remaining step and every question on hold keep each condition, name, number and path they carry. Orders are copied, never rewritten; only one the user lifted is left out. Finished work and findings are where the size goes: move what you do not need now into a `local://` file named in `places`. The goal is a frontier clearly under the limit, not the smallest one.",
		"=====",
	].join("\n"),
	shown: "[handoff-compaction] Old tool output was cut from this chat, your earlier frontier calls with it. This is your frontier with every change they made:",
	unchanged: "An item tagged [N rounds unchanged] has passed N compactions with no change: keep it only while it is still true and still needed, and a standing order while it binds.",
	tag: (n: number) => ` [${n} round${n === 1 ? "" : "s"} unchanged]`,
	waits: (on: string) => ` (waits on ${on})`,

	ordersHead: "## Standing orders — each binds until the user lifts it or the goal it was given for is closed",
	task: "## Your task message",
	parentHead: (shown: number, all: number) => `## Your parent's messages since, oldest first (${shown} of ${all})`,
	userHead: (shown: number, all: number) => `## The user's messages, oldest first (${shown} of ${all})`,
	answers: " (his answers to your questions)",
	answer: (question: string, answer?: string) => `Q: ${question}${answer === undefined ? "" : `\nA: ${answer}`}`,
	note: (option: string, text: string, unchosen = false) => `Note on "${option}"${unchosen ? ", which he did not choose" : ""}: ${text}`,
	filesHead: "## Files touched, newest first (R read, E edited, W written)",
	commandsHead: "## Commands you ran, newest first",
	image: (path?: string) => `(an image${path ? `: ${path}` : ""})`,
	noIntent: "(no description)",
	todosHead: "## Todos, as last set",
	jobsHead: "## Agents and jobs still running, listed at install",
	none: "(none)",
	carriedHead: "## Files you asked to carry",
	/** Around a carried text, whose own headings would read as the wake's. */
	marked: (tag: string, about: Record<string, string | undefined>, text: string) => `<${tag}${Object.entries(about).map(([key, value]) => (value ? ` ${key}="${value}"` : "")).join("")}>\n${text}\n</${tag}>`,
	notCarriedHead: "## Files not carried",
	gap: (from: number, to: number) => `[lines ${from}-${to} not loaded]`,
	more: (left: number, from: number) => `[${left} more lines not carried: read them from line ${from}]`,
	pastEnd: (from: number, lines: number) => `line ${from} is past the end of the file, which has ${lines} lines`,
	cut: (chars: number) => `\n[cut at ${num(chars)} characters]`,
	pastRead: (from: number) => `line ${from} is past the first ${FILE_READ / 1_000_000} MB of the file, and no more is read here`,
	readPart: `[of this file only the first ${FILE_READ / 1_000_000} MB were read here]`,
	noFile: "no such file",
	notRegular: "not a regular file",
	asksFirst: "omp asks the user before this file is opened: read it yourself if the work needs it",
	denied: "omp's settings forbid reading it",
	noText: "not a text file",
	emptyFile: "the file is empty",
	skillsHead: "## Skills in force, as loaded",
	skillsGoneHead: "## Skills not carried\nTheir text is not in your context: load one again before doing work it governs.",
	skillGone: (name: string) => `- ${name}: read \`skill://${name}\``,
	commandGone: (name: string, record: string) => `- /${name}: a command the user typed, its text is in \`${record}\``,
	localHead: "## Files in `local://`",
	unreadHead: "## Not stored from your last call",
};

// ---- The sizes ----

export const DEFAULTS: Config = { start: { text: "125k", of: () => 125_000 }, ceiling: { text: "60%", of: (window) => window * 0.6 } };
/** A context has to hold a turn's reply and a few results more once it is this full. */
const SHARE_MOST = 90;
const SIZE_LEAST = 10_000;
const SIZE_FORMS = `a size is 125000, 125k or 0.6m, ${k(SIZE_LEAST)} at least, or 60% of the model's window, ${SHARE_MOST}% at most`;

export function asSize(written: string): Size | undefined {
	const text = written.trim().toLowerCase();
	const [, digits, unit] = /^(\d+(?:\.\d+)?)([km%]?)$/.exec(text) ?? [];
	if (digits === undefined) return undefined;
	const n = Number(digits);
	if (unit === "%") return n >= 1 && n <= SHARE_MOST ? { text, of: (window) => (window * n) / 100 } : undefined;
	const tokens = n * (unit === "m" ? 1_000_000 : unit === "k" ? 1_000 : 1);
	return tokens >= SIZE_LEAST ? { text, of: () => tokens } : undefined;
}

const isSetting = (key: string): key is keyof Config => Object.hasOwn(DEFAULTS, key);

/** The user's sizes, a default for each he did not set. `raw`: the file as it stands, absent when it cannot be read. */
function readConfig(path: string): { config: Config; raw?: Record<string, unknown>; problems: string[] } {
	const config = { ...DEFAULTS };
	let raw: unknown;
	try {
		raw = JSON.parse(readFileSync(path, "utf8"));
	} catch (error) {
		return codeOf(error) === "ENOENT" ? { config, raw: {}, problems: [] } : { config, problems: [messageOf(error)] };
	}
	if (!isObject(raw)) return { config, problems: ["it holds no JSON object"] };
	const problems: string[] = [];
	for (const [key, value] of Object.entries(raw)) {
		const size = asSize(String(value));
		if (!isSetting(key)) problems.push(`"${key}" is no setting, only start and ceiling are`);
		else if (size) config[key] = size;
		else problems.push(`${key} is ${JSON.stringify(value)}: ${SIZE_FORMS}`);
	}
	return { config, raw, problems };
}

/** At what sizes a context is asked for the call, compacts, and is compacted without one; undefined where omp's own compaction stays. */
export function sizesFor({ id, contextWindow: window }: { id: string; contextWindow: number }, sub: boolean, config = DEFAULTS): Sizes | undefined {
	if (/haiku/i.test(id) || window < WINDOW_LEAST) return undefined;
	const main = Math.min(config.ceiling.of(window), (window * SHARE_MOST) / 100);
	// A sub-agent ends with its report: it gets half of what the main chat leaves free, to end without a compaction.
	const ceiling = Math.floor(sub ? (main + window) / 2 : main);
	// Three notices fit below the ceiling, whatever is set.
	const start = Math.floor(Math.min(config.start.of(window), ceiling / 1.6));
	return { start, every: Math.floor(start / 5), most: Math.min(2 * start, ceiling), ceiling };
}

/** What `/handoff-sizes` shows: what is set and all that follows from it on `model`. */
function sizesText(config: Config, path: string, model: Model | undefined): string {
	const lines = [`Handoff sizes: start ${config.start.text}, ceiling ${config.ceiling.text} (${path})`];
	for (const sub of model ? [false, true] : []) {
		const sizes = model && sizesFor(model, sub, config);
		if (!model || !sizes) return [...lines, `${model?.id} keeps omp's own compaction.`].join("\n");
		const { start, every, most, ceiling } = sizes;
		if (!sub) lines.push(`On ${model.id}, a window of ${k(model.contextWindow)}:`);
		const held = start < Math.floor(config.start.of(model.contextWindow)) ? ", held down to fit three notices below the ceiling" : "";
		lines.push(`  ${sub ? "a sub-agent" : "the main chat"}: first notice and calls compact from ${k(start)}${held}; a notice every ${k(every)} more, the last from ${k(ceiling - every)}; compacted without a call at ${k(ceiling)}; the model is told ${k(most)} at most`);
	}
	return [...lines, "After a compaction a chat first grows by half of that first size.", "Set one: /handoff-sizes start 200k, or /handoff-sizes ceiling 70%"].join("\n");
}

// ---- The call ----

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);
const oneLine = (text: string) => text.replace(/\s+/g, " ").trim();
const shorten = (text: string, most: number) => (text.length > most ? `${text.slice(0, most).trimEnd()}…` : text);
/** Text as an equal is looked for: a model sending an item again rejoins its lines and changes capitals. */
const plain = (text: string) => oneLine(text).toLowerCase();

/** A value that arrived as the text of its JSON, as that JSON; anything else as it came. */
function parsed(v: unknown): unknown {
	if (typeof v !== "string" || !/^\s*([[{"]|null\s*$)/.test(v)) return v;
	try {
		return JSON.parse(v);
	} catch {
		return v;
	}
}
const many = (v: unknown): unknown[] => (v === undefined || v === null ? [] : Array.isArray(v) ? v : [v]);

/** An item number as a number, `"3"`, `"[3]"`, `"[3] its text"` or `{id: 3}`. */
function idOf(v: unknown): number | undefined {
	if (isObject(v)) return idOf(v.id);
	const n = typeof v === "string" ? Number((/^\s*(\d+)\s*$/.exec(v) ?? /^\s*\[(\d+)\]/.exec(v))?.[1]) : v;
	return typeof n === "number" && Number.isInteger(n) && n > 0 ? n : undefined;
}

type Sent = { at: string; id?: number; text?: string; title?: string; waits?: string; before?: unknown };
type Read = { adds: Sent[]; edits: Sent[]; removes: { at: string; id: number }[]; closes: { at: string; id: number; result: string }[]; notes: string[] };

/** An item as sent, without what a model copies back from a wake: the number before it, the tags after it. `id`: the item an edit names, only its own number is dropped. */
function sentItem(at: string, v: Record<string, unknown>, id?: number): Sent {
	const word = (key: string) => (typeof v[key] === "string" ? v[key].trim() : undefined);
	let text = word("text")?.replace(/\s*\[\d+ rounds? unchanged\]$/, "").replace(/^\[(\d+)\]\s+(?=\S)/, (whole, n) => (id === undefined || Number(n) === id ? "" : whole));
	const waits = text === undefined ? null : /\s*\(waits on ([^()]+)\)$/.exec(text);
	if (waits) text = text?.slice(0, waits.index);
	const title = shorten(oneLine(word("title") ?? "").replace(/[:.]+$/, ""), 32);
	return { at, id, text: text || (id === undefined ? title : undefined), title: title || undefined, waits: v.waits === null ? "" : (word("waits") ?? waits?.[1]), before: v.before };
}

/** One list's change in any form it may arrive in; what cannot be read is one note. */
function readChange(list: List, sent: unknown): Read {
	const out: Read = { adds: [], edits: [], removes: [], closes: [], notes: [] };
	const whole = parsed(sent);
	if (whole === undefined || whole === null) return out;
	const ops = isObject(whole) && !("text" in whole) ? whole : { add: whole };
	if (typeof whole === "number" || typeof whole === "boolean") {
		out.notes.push(TEXT.unread(list, list === "goals" ? "{add, edit, close}" : "{add, remove, edit}"));
		return out;
	}
	for (const [op, value] of Object.entries(ops)) {
		const numbers = op === "remove" && typeof value === "string" && /^[\d\s,[\]]+$/.test(value) ? value.match(/\d+/g) : null;
		const entries = numbers ?? many(parsed(value));
		if (!["add", "remove", "edit", "close"].includes(op) || (op === "close" && list !== "goals")) out.notes.push(TEXT.noField(`${list}.${op}`));
		else if (op === "remove" && list === "goals" && entries.length > 0) out.notes.push(TEXT.goalsRemove);
		else
			for (const [i, raw] of entries.entries()) {
				const at = `${list}.${op}[${i}]`;
				const inner = parsed(raw);
				const entry = isObject(inner) ? inner : raw;
				const id = idOf(entry);
				if (op === "add") {
					const item = typeof entry === "string" ? sentItem(at, { text: entry }) : isObject(entry) ? sentItem(at, entry) : undefined;
					if (item?.text) out.adds.push(item);
					else out.notes.push(TEXT.unread(at, "a text"));
				} else if (id === undefined) out.notes.push(TEXT.unread(at, op === "remove" ? "an item number" : op === "edit" ? "{id, text}" : "{id, result}"));
				else if (op === "remove") out.removes.push({ at, id });
				else if (op === "close") out.closes.push({ at, id, result: (isObject(entry) && typeof entry.result === "string" && entry.result.trim()) || TEXT.noResult });
				else {
					const item = isObject(entry) ? sentItem(at, entry, id) : undefined;
					if (item?.before !== undefined) out.notes.push(TEXT.noField(`${at}.before`));
					if (item && (item.text ?? item.title ?? item.waits) !== undefined) out.edits.push(item);
					else out.notes.push(TEXT.unread(at, "{id, text}"));
				}
			}
	}
	return out;
}

export const emptyFrontier = (): Frontier => ({
	rounds: 0,
	ids: { orders: 1, goals: 1, decisions: 1, done: 1, remaining: 1, blocked: 1, findings: 1 },
	lists: { orders: [], goals: [], decisions: [], done: [], remaining: [], blocked: [], findings: [] },
	places: {},
	skills: [],
});

const itemCount = (f: Frontier) => LISTS.reduce((n, list) => n + f.lists[list].length, Object.keys(f.places).length);
/** An estimate. */
export function frontierTokens(f: Frontier): number {
	let chars = f.next?.length ?? 0;
	for (const list of LISTS) for (const item of f.lists[list]) chars += item.text.length;
	for (const [key, place] of Object.entries(f.places)) chars += key.length + place.length;
	return Math.ceil(chars / CHARS_PER_TOKEN);
}
const isEmpty = (f: Frontier) => f.next === undefined && LISTS.every((list) => f.lists[list].length === 0);
export const oversized = (f: Frontier) => frontierTokens(f) > FRONTIER_MOST;
/** Whether a frontier holds its agent's task by itself. */
export const holdsTask = (f: Frontier) => f.lists.goals.length > 0 && f.next !== undefined;
const FIELDS = new Set<string>([...LISTS, "next", "places", "load_files", "keep_skills", "model", "now", "rewrite", "i"]);

export type Applied = {
	frontier: Frontier;
	changes: Change[];
	/** What the call did, then `unread`: the call's result. */
	lines: string[];
	/** What of the call could not be read or had nothing to act on. */
	unread: string[];
	now: boolean;
	/** The call replaced the whole frontier. */
	rewrote: boolean;
	/** The model to continue on, as the call names it. */
	model?: string;
};

/** One call's change to the frontier, which is left as it was. Never throws and never refuses. */
export function applyCall(before: Frontier, rawArgs: unknown): Applied {
	const args = parsed(rawArgs);
	const sent = isObject(args) ? args : {};
	const frontier = structuredClone(before);
	const changes: Change[] = [];
	const unread: string[] = isObject(args) ? [] : [TEXT.unread("The call", "an object")];
	const { lists, ids } = frontier;

	const flag = (key: string) => {
		const v = typeof sent[key] === "string" ? sent[key].trim().toLowerCase() : sent[key];
		if (v !== undefined && v !== null && !["true", "false", true, false].includes(v as string)) unread.push(TEXT.unread(key, "true or false"));
		return v === true || v === "true";
	};
	const now = flag("now");
	const read = LISTS.map((list) => [list, readChange(list, sent[list])] as const);
	const places = parsed(sent.places);
	const nextSent = parsed(sent.next);
	const next = typeof nextSent === "string" ? nextSent : isObject(nextSent) ? nextSent.text : nextSent;

	const asked = flag("rewrite");
	const rewrote = asked && read.some(([, { adds }]) => adds.length > 0);
	if (asked && !rewrote) unread.push(TEXT.rewriteEmpty);
	if (rewrote) {
		// A list whose change held something else than adds is no whole list: it stays, and the change applies to it.
		for (const [list, { adds, removes, edits, notes }] of read)
			if (adds.length > 0 || removes.length + edits.length + notes.length === 0) {
				for (const old of lists[list]) changes.push({ list, op: "remove", id: old.id, old });
				lists[list] = [];
			}
		if (places === undefined || places === null || isObject(places)) {
			for (const [key, old] of Object.entries(frontier.places)) changes.push({ list: "places", op: "remove", key, old });
			frontier.places = {};
		}
		if (next === undefined || next === null) {
			if (frontier.next !== undefined) changes.push({ list: "next", op: "remove", old: frontier.next });
			delete frontier.next;
		}
	}

	for (const [list, { adds, edits, removes, notes }] of read) {
		unread.push(...notes);
		const gone = new Set<number>();
		for (const { at, id } of removes) {
			const old = lists[list].find((item) => item.id === id);
			if (!old) unread.push(TEXT.notLive(at, id));
			else if (!gone.has(id)) {
				gone.add(id);
				changes.push({ list, op: "remove", id, old });
			}
		}
		for (const { at, id = 0, text, title, waits } of edits) {
			const item = lists[list].find((x) => x.id === id);
			if (!item || gone.has(id)) {
				unread.push(item ? TEXT.alsoGone(at, id) : TEXT.notLive(at, id));
				continue;
			}
			const old = { ...item };
			if (text !== undefined) item.text = text;
			if (title !== undefined) item.title = title;
			if (waits) item.waits = waits;
			else if (waits === "") delete item.waits;
			if (item.text === old.text && item.waits === old.waits && item.title === old.title) {
				unread.push(TEXT.same(at, id));
				continue;
			}
			item.round = frontier.rounds;
			changes.push({ list, op: "edit", id, old, new: { ...item } });
		}
		lists[list] = lists[list].filter((item) => !gone.has(item.id));
		for (const { at, text = "", title, waits, before: place } of adds) {
			const equal = (item: Item) => plain(item.text) === plain(text);
			const live = lists[list].find(equal);
			if (live) {
				unread.push(TEXT.already(list, live.id));
				continue;
			}
			const item: Item = { id: ids[list]++, text, round: frontier.rounds };
			// An item a rewrite sends again keeps its name.
			const name = title ?? (rewrote ? before.lists[list].find(equal)?.title : undefined);
			if (name) item.title = name;
			if (waits) item.waits = waits;
			let index = -1;
			if (place !== undefined && place !== null) {
				const id = idOf(place);
				index = lists[list].findIndex((x) => x.id === id);
				if (id === undefined) unread.push(TEXT.unread(`${at}.before`, "an item number"));
				else if (index < 0) unread.push(TEXT.addedLast(at, id));
			}
			lists[list].splice(index < 0 ? lists[list].length : index, 0, item);
			changes.push({ list, op: "add", id: item.id, new: { ...item } });
		}
	}

	// Last, so that a rewrite keeps the result of a goal it closes.
	for (const { at, id, result } of read.flatMap(([, { closes }]) => closes)) {
		const old = lists.goals.find((g) => g.id === id) ?? (rewrote ? before.lists.goals.find((g) => g.id === id) : undefined);
		if (!old || changes.some((c) => c.op === "close" && c.id === id)) {
			unread.push(TEXT.notLive(at, id));
			continue;
		}
		lists.goals = lists.goals.filter((g) => g.id !== id);
		// A rewrite had already taken it out: the close says why.
		const out = changes.findIndex((c) => c.list === "goals" && c.op === "remove" && c.id === id);
		if (out >= 0) changes.splice(out, 1);
		const item: Item = { id: ids.done++, text: TEXT.closedItem(id, old.text, result), round: frontier.rounds, title: old.title ?? shorten(oneLine(old.text), 32) };
		lists.done.push(item);
		changes.push({ list: "goals", op: "close", id, old, new: item });
	}

	if (isObject(places))
		for (const [name, value] of Object.entries(places)) {
			const key = name.trim();
			const old = Object.hasOwn(frontier.places, key) ? frontier.places[key] : undefined;
			if (value === null) {
				if (old === undefined) unread.push(TEXT.placeGone(key));
				else changes.push({ list: "places", op: "remove", key, old });
				delete frontier.places[key];
			} else if (typeof value !== "string" || !value.trim() || !key) unread.push(TEXT.unread(`places["${key}"]`, "a text"));
			else if (value !== old) {
				frontier.places[key] = value;
				changes.push({ list: "places", op: old === undefined ? "add" : "edit", key, old, new: value });
			}
		}
	else if (places !== undefined && places !== null) unread.push(TEXT.unread("places", "{key: place}"));

	if (typeof next === "string" && next.trim()) {
		if (next !== frontier.next) changes.push({ list: "next", op: frontier.next === undefined ? "add" : "edit", old: frontier.next, new: next });
		frontier.next = next;
	} else if (next !== undefined && next !== null) unread.push(TEXT.unread("next", "a text"));

	if (sent.load_files !== undefined && sent.load_files !== null) {
		frontier.files = [];
		for (const [i, raw] of many(parsed(sent.load_files)).entries()) {
			const at = `load_files[${i}]`;
			const entry = parsed(raw);
			const file = typeof entry === "string" ? { path: entry } : isObject(entry) ? entry : {};
			if (typeof file.path !== "string" || !file.path.trim()) {
				unread.push(TEXT.unread(at, "{path, lines, why}"));
				continue;
			}
			const load: LoadFile = { path: file.path.trim() };
			if (file.lines !== undefined && file.lines !== null && file.lines !== "") {
				const lines = String(file.lines);
				if (rangesOf(lines)) load.lines = lines;
				else unread.push(TEXT.badLines(at, lines));
			}
			if (typeof file.why === "string" && file.why.trim()) load.why = shorten(oneLine(file.why), 200);
			frontier.files.push(load);
		}
	}
	if (sent.keep_skills !== undefined && sent.keep_skills !== null) {
		frontier.skills = [];
		for (const [i, name] of many(parsed(sent.keep_skills)).entries())
			if (typeof name === "string") frontier.skills.push(...(skillName(name) ? [skillName(name)] : []));
			else unread.push(TEXT.unread(`keep_skills[${i}]`, "a name"));
	}
	const model = typeof sent.model === "string" && sent.model.trim() ? sent.model.trim() : undefined;
	if (model === undefined && sent.model !== undefined && sent.model !== null) unread.push(TEXT.unread("model", "a name"));
	for (const key of Object.keys(sent)) if (!FIELDS.has(key)) unread.push(TEXT.noField(`"${key}"`));

	const did = rewrote ? [TEXT.rewritten([itemCount(before), frontierTokens(before)], [itemCount(frontier), frontierTokens(frontier)])] : changeLines(changes);
	if (sent.next === undefined && frontier.next !== undefined) did.push(TEXT.nextKept(frontier.next));
	if (oversized(frontier)) did.push(TEXT.over(frontierTokens(frontier)));
	return { frontier, changes, lines: [...did, ...unread], unread, now, rewrote, model };
}

function changeLines(changes: readonly Change[]): string[] {
	const lines: string[] = [];
	const brief = (item?: Item) => shorten(item?.text ?? "", 80).replace(/\s+/g, " ");
	for (const list of LISTS) {
		const own = changes.filter((c) => c.list === list) as Extract<Change, { list: List }>[];
		const added = own.filter((c) => c.op === "add").map((c) => c.id);
		if (added.length > 0) lines.push(TEXT.added(list, added));
		for (const c of own) {
			if (c.op === "remove") lines.push(TEXT.removed(list, c.id, brief(c.old)));
			if (c.op === "edit") lines.push(TEXT.edited(list, c.id, c.old?.text === c.new?.text ? undefined : brief(c.old)));
			if (c.op === "close") lines.push(TEXT.closed(c.id, c.old?.text ?? "", c.new?.text.slice(TEXT.closedItem(c.id, c.old?.text ?? "", "").length) ?? ""));
		}
	}
	const places = changes.filter((c) => c.list === "places");
	const removed = places.filter((c) => c.op === "remove").length;
	if (places.length > 0) lines.push(TEXT.placed(places.length - removed, removed));
	for (const c of changes) if (c.list === "next") lines.push(TEXT.next_[c.op]);
	return lines;
}

const modelId = (m: Model) => `${m.provider}/${m.id}`;
/** A model's name as it is compared: `Claude Opus 4.5` and `claude-opus-4-5` are one. */
const bare = (name = "") => name.toLowerCase().replace(/[^a-z0-9]+/g, " ").trim();

/** A model's name without its region: `Claude Opus 5.6 (US)`. */
const label = (m: Model) => (m.name ?? m.id).replace(/\s*\([^)]*\)/g, "");
/** What stays the same from version to version: `gpt sol` of GPT-6.1 Sol. */
const line = (m: Model) => bare(label(m).replace(/\bv?\d+(\.\d+)*\b/g, " "));
const revision = (m: Model) => m.identity?.revision ?? /\d+(\.\d+)*/.exec(label(m))?.[0] ?? "";

/**
 * The models a name may mean, one when it is clear. `provider`'s come before those of the model's maker, and these
 * before a reseller's; a name without a number means the newest version.
 */
export function modelsNamed(asked: string, models: readonly Model[], provider: string): Model[] {
	const name = bare(asked);
	const fits: ((m: Model) => boolean)[] = [
		(m) => modelId(m) === asked,
		(m) => m.id === asked,
		(m) => bare(modelId(m)) === name || bare(m.id) === name,
		(m) => bare(m.name) === name,
		// `Opus 5` is Claude Opus 5, not one of 5.5 and 5.6 too.
		(m) => /\d/.test(name) && bare(m.id).endsWith(` ${name}`),
		(m) => /\d/.test(name) && bare(label(m)).endsWith(` ${name}`),
		(m) => name !== "" && (bare(modelId(m)).includes(name) || bare(m.name).includes(name)),
	];
	for (const fit of fits) {
		const found = models.filter(fit);
		if (found.length === 0) continue;
		const pools = [found.filter((m) => m.provider === provider), found.filter((m) => m.identity && m.provider.startsWith(m.identity.class)), found];
		const pool = pools.find((p) => p.length > 0) ?? found;
		// The shortest id is the one without a date or a region.
		const [first, ...others] = pool.toSorted((a, b) => revision(b).localeCompare(revision(a), "en", { numeric: true }) || a.id.length - b.id.length);
		const clear = first && others.every((m) => line(m) === line(first) && (revision(m) === revision(first) ? m.provider === first.provider : !/\d/.test(name)));
		return clear ? [first] : pool;
	}
	return [];
}

// ---- The frontier as text ----

const block = (head: string, rows: readonly string[]): string[] => (rows.length > 0 ? [[head, ...rows].join("\n")] : []);
/** A list's items, each with the compactions it has passed unchanged; `rounds` 0 shows none. A title the text already says is not said again. */
const itemRows = (f: Frontier, list: List, rounds = f.rounds) =>
	f.lists[list].map(({ id, text, title, waits, round }) => {
		const named = title && !plain(text).includes(plain(title.replace(/…$/, ""))) ? `${title}: ` : "";
		return `[${id}] ${named}${text}${waits ? TEXT.waits(waits) : ""}${rounds > round ? TEXT.tag(rounds - round) : ""}`;
	});

/** The frontier without its orders. */
export function frontierText(f: Frontier, rounds = f.rounds): string {
	return [
		...block("## Goals", itemRows(f, "goals", rounds)),
		...block("## Remaining", itemRows(f, "remaining", rounds)),
		...block("## Blocked", itemRows(f, "blocked", rounds)),
		...block("## Decisions", itemRows(f, "decisions", rounds)),
		...block("## Findings", itemRows(f, "findings", rounds)),
		...block("## Places", Object.entries(f.places).map(([key, place]) => oneLine(`- ${key}: ${place}`))),
		...block("## Done", itemRows(f, "done", rounds)),
		...block("## Next", f.next === undefined ? [] : [f.next]),
	].join("\n\n");
}

/** A whole context's start: the head, the orders, the facts of the chat, the frontier. `facts` is `factsText`'s, or "" where the chat itself still stands behind it. `unread`: what the call that compacts could not store. `switched`: `TEXT.switched`, where the model changed with it. */
export function wakeText(head: string, f: Frontier, facts: string, unread: readonly string[] = [], switched = ""): string {
	const orders = block(TEXT.ordersHead, itemRows(f, "orders"));
	const tagged = LISTS.some((list) => f.lists[list].some((item) => f.rounds > item.round));
	return [tagged ? `${head} ${TEXT.unchanged}` : head, switched, ...orders, facts, ...block(TEXT.unreadHead, unread.map((line) => `- ${line}`)), ...(oversized(f) ? [TEXT.oversized] : []), frontierText(f)].filter(Boolean).join("\n\n");
}

/** Saves a frontier a rewrite replaced, whole and under its numbers, never over an earlier one; gives its `local://` name. */
export function saveReplaced(root: string, f: Frontier): string {
	const text = [...block("## Orders", itemRows(f, "orders", 0)), frontierText(f, 0)].join("\n\n");
	mkdirSync(root, { recursive: true });
	for (let n = 1; ; n++) {
		const name = `frontier-replaced${n === 1 ? "" : `-${n}`}.md`;
		try {
			writeFileSync(join(root, name), `${text}\n`, { flag: "wx" });
			return `local://${name}`;
		} catch (error) {
			if (codeOf(error) !== "EEXIST") throw error;
		}
	}
}

// ---- The facts of the chat ----

// The parts of omp's models and session entries this file reads. omp ships no types an installed file can import.
type Model = { provider: string; id: string; name?: string; contextWindow: number; identity?: { class: string; revision?: string } };
export type Block = { type: string; text?: string; id?: string; name?: string; arguments?: unknown };
export type Message = {
	role: string;
	customType?: string;
	timestamp?: number;
	stopReason?: string;
	usage?: { input: number; cacheRead: number; cacheWrite: number };
	content: string | Block[];
	/** Of a compaction's message. */
	summary?: string;
	/** The message as typed; an image in it has its file as `link`. */
	richText?: (string | { type: string; link?: string })[];
	attribution?: string;
	synthetic?: boolean;
	parentIrc?: { body: string };
	toolCallId?: string;
	toolName?: string;
	isError?: boolean;
	details?: unknown;
};
export type Entry = { type: string; id?: string; timestamp?: string; customType?: string; attribution?: string; content?: string | Block[]; details?: unknown; data?: unknown; task?: string; summary?: string; configured?: string | null; message?: Message };
type Phase = { name: string; tasks: { content: string; status: string }[] };
type Details = {
	name?: string; path?: string; args?: string; prompt?: string; message?: string; fromParent?: boolean;
	resolvedPath?: string; isDirectory?: boolean; editedPaths?: string[]; meta?: { source?: { type: string; value: string } };
	op?: string; phases?: Phase[];
	answers?: { name: string; question: string; answer: string }[]; notes?: { name: string; question: string; option: string; text: string; unchosen?: boolean }[]; timedOut?: boolean;
};
/** `sent`: the text omp put in the command's place, by which its message is found. */
type Typed = { text: string; sent: string };
type Said = { at: string; text: string; answer?: true };
type Skill = { name: string; text: string; path?: string; command?: true };
export type Facts = {
	/** The user's messages and answers, oldest first. */
	said: Said[];
	/** Those a sub-agent got from its parent. */
	parent: Said[];
	/** A sub-agent's task message. */
	task?: string;
	/** The rest newest first. */
	files: { path: string; tag: "R" | "E" | "W" }[];
	commands: { intent?: string; command: string }[];
	skills: Skill[];
	todos: Phase[];
};
export type Job = { id: string; type: string; label: string };
export type Carried = LoadFile & { text?: string; problem?: string };

/** The local time as `2026-12-31 07:22`. */
const CLOCK = new Intl.DateTimeFormat("sv", { dateStyle: "short", timeStyle: "short" });
export const textOf = (content: string | Block[] | undefined): string => typeof content === "string" ? content : (content ?? []).flatMap((b) => (b.type === "text" && b.text ? [b.text] : [])).join("\n");
/** A skill's or command's name, however it is written: `/skill:name`, `skill://name`, `/name`. */
const skillName = (text: string) => text.trim().replace(/^\/?(skill:(\/\/)?)?/, "");

/** The branch since the user last cleared the chat. */
const sinceClear = (branch: readonly Entry[]) => branch.slice(branch.findLastIndex((e) => e.type === "reset_boundary") + 1);

/** What the raw branch records, up to its last entry given. */
export function factsOf(branch: readonly Entry[], sub: boolean, cwd: string): Facts {
	const said: Said[] = [];
	const parent: Said[] = [];
	const files = new Map<string, "R" | "E" | "W">();
	const skills = new Map<string, Skill>();
	const commands: Facts["commands"] = [];
	const calls = new Map<string, Record<string, unknown>>();
	let todos: Phase[] = [];
	/** The commands whose message has not come yet. */
	const typed: Typed[] = [];
	let task: string | undefined;
	const say = (e: Entry, text: string, answer?: true, to = said) => to.push({ at: e.timestamp ? CLOCK.format(new Date(e.timestamp)) : "", text, answer });
	const touch = (path: string, tag: "R" | "E" | "W") => {
		if (/^\w+:\/\//.test(path)) return;
		const at = pathAt(path, cwd);
		const was = files.get(at);
		files.delete(at);
		files.set(at, tag === "R" && was ? was : tag);
	};
	const load = (skill: Skill) => {
		skills.delete(skill.name);
		skills.set(skill.name, skill);
	};

	for (const e of sinceClear(branch)) {
		const d = ((e.message ?? e).details ?? {}) as Details;
		if (e.type === "session_init") task = e.task;
		else if (e.type === "custom" && e.customType === "user_todo_edit") todos = (e.data as Details).phases ?? todos;
		else if (e.type === "custom" && e.customType === TYPED) typed.push(e.data as Typed);
		else if (e.type === "custom" && e.customType === TAKEN) {
			const was = e.data as Facts;
			said.push(...was.said);
			commands.push(...was.commands.toReversed());
			for (const { path, tag } of was.files.toReversed()) files.set(path, tag);
			for (const skill of was.skills.toReversed()) load(skill);
		}
		else if (e.type === "custom_message" && e.customType === "skill-prompt" && d.name) {
			// omp ends the text with what the user wrote beside the skill: done with by now, and among his messages.
			load({ name: d.name, text: textOf(e.content).replace(`\nUser: ${d.args}`, ""), path: d.path });
			const token = `/skill:${d.name}`;
			if (e.attribution === "user") say(e, d.prompt?.includes(token) ? d.prompt : `${token} ${d.args ?? ""}`.trim());
		} else if (sub && e.type === "custom_message" && e.customType === "irc:incoming" && d.fromParent) say(e, d.message ?? textOf(e.content), undefined, parent);
		const m = e.message;
		if (e.type !== "message" || !m) continue;
		if (m.role === "assistant" && Array.isArray(m.content)) {
			for (const b of m.content) if (b.type === "toolCall" && b.id) calls.set(b.id, isObject(b.arguments) ? b.arguments : {});
		} else if (m.role === "user") {
			const text = textOf(m.content);
			const linked = (m.richText ?? []).flatMap((part) => (typeof part === "object" && part.type === "image" ? [part.link] : []));
			const images = Array.isArray(m.content) ? m.content.filter((b) => b.type === "image").map((_, i) => TEXT.image(linked[i])) : [];
			if (m.parentIrc) say(e, m.parentIrc.body, undefined, parent);
			else if (sub && m.attribution !== "user") task ??= text;
			else if (m.attribution !== "agent" && !m.synthetic) {
				const at = typed.findIndex((t) => t.sent === text);
				const command = at < 0 ? undefined : typed.splice(at, 1)[0]?.text;
				if (command !== undefined) load({ name: skillName(command.split(/\s/, 1)[0] ?? ""), text, command: true });
				say(e, [command ?? text, ...images].filter(Boolean).join("\n"));
			}
		} else if (m.role === "toolResult") {
			const args = calls.get(m.toolCallId ?? "") ?? {};
			if (m.toolName === "bash" && typeof args.command === "string") commands.push({ intent: typeof args.i === "string" ? args.i : undefined, command: args.command });
			if (m.isError) continue;
			if (m.toolName === "read") {
				const skill = /^skill:\/\/([^/:?]+)\/?$/.exec(String(args.path))?.[1];
				if (skill) load({ name: skill, text: textOf(m.content).replace(/^\[Skill file: .*\]\n/, ""), path: d.resolvedPath });
				else if (d.meta?.source?.type === "path" && !d.isDirectory) touch(d.meta.source.value, "R");
			} else if (m.toolName === "edit") for (const path of d.editedPaths ?? []) touch(path, "E");
			else if (m.toolName === "write" && typeof args.path === "string" && !/^\w+:\/\//.test(args.path)) touch(d.resolvedPath ?? args.path, "W");
			else if (m.toolName === "todo" && d.op !== "view") todos = d.phases ?? todos;
			else if (m.toolName === "ask" && d.answers?.length && !d.timedOut) {
				const rows = new Map(d.answers.map((a) => [a.name, [TEXT.answer(a.question, a.answer)]]));
				for (const n of d.notes ?? []) {
					// A card he skipped has a note and no answer.
					const row = rows.get(n.name) ?? [TEXT.answer(n.question)];
					rows.set(n.name, [...row, TEXT.note(n.option, n.text, n.unchosen)]);
				}
				say(e, [...rows.values()].flat().join("\n"), true);
			}
		}
	}
	return { said, parent, task, todos, commands: commands.reverse(), skills: [...skills.values()].reverse(), files: [...files].reverse().map(([path, tag]) => ({ path, tag })) };
}

/** The newest messages that fit WORDS_KEPT, each whole, the newest always; and every answer to a question however old, a ruling the work rests on. */
export function keptSaid(said: readonly Said[]): Said[] {
	let words = 0;
	let full = false;
	return said
		.toReversed()
		.filter((s) => {
			if (s.answer) return true;
			if (full) return false;
			const first = words === 0;
			words += s.text.split(/\s+/).filter(Boolean).length;
			full = words > WORDS_KEPT;
			return first || !full;
		})
		.reverse();
}

const cutAt = (text: string, chars: number) => (text.length > chars ? text.slice(0, chars) + TEXT.cut(chars) : text);

/** The facts as the wake shows them. `id`: the agent's, for its history. `record`: where the chat is read, if not there. `jobs`: left out in a new chat, where nothing runs yet. `local`: the names under `local://`. */
export function factsText(facts: Facts, f: Frontier, now: { id: string; record?: string; sub: boolean; jobs?: readonly Job[]; carried: readonly Carried[]; local: readonly string[] }): string {
	const messages = (head: (shown: number, all: number) => string, all: readonly Said[]) => {
		const said = keptSaid(all);
		return block(head(said.length, all.length), said.map((s) => `### ${s.at}${s.answer ? TEXT.answers : ""}\n${s.text}`));
	};
	const inForce = facts.skills.filter((s) => f.skills.includes(s.name));
	const dropped = facts.skills.filter((s) => !f.skills.includes(s.name));
	return [
		...block(TEXT.task, now.sub && facts.task && !holdsTask(f) ? [facts.task] : []),
		...messages(TEXT.parentHead, facts.parent),
		...messages(TEXT.userHead, facts.said),
		...block(TEXT.filesHead, facts.files.slice(0, FILES_SHOWN).map(({ path, tag }) => `${tag} ${path}`)),
		...block(TEXT.commandsHead, facts.commands.slice(0, COMMANDS_SHOWN).map((c) => `### ${c.intent ?? TEXT.noIntent}\n${cutAt(c.command, COMMAND_CHARS)}`)),
		...block(TEXT.todosHead, facts.todos.flatMap((p) => [`### ${p.name}`, ...p.tasks.map((t) => `- [${t.status}] ${t.content}`)])),
		...block(TEXT.jobsHead, now.jobs?.length === 0 ? [TEXT.none] : (now.jobs ?? []).map((j) => `- ${j.id} ${j.type}: ${j.label}`)),
		...block(TEXT.carriedHead, now.carried.flatMap((c) => (c.text === undefined ? [] : [TEXT.marked("file", { path: c.path, lines: c.lines, why: c.why }, c.text)]))),
		...block(TEXT.notCarriedHead, now.carried.flatMap((c) => (c.problem === undefined ? [] : [`- ${c.path}: ${c.problem}`]))),
		...block(TEXT.skillsHead, inForce.map((s) => TEXT.marked(s.command ? "command" : "skill", { name: s.name, path: s.path }, cutAt(s.text, SKILL_MOST)))),
		...block(TEXT.skillsGoneHead, dropped.map((s) => (s.command ? TEXT.commandGone(s.name, now.record ?? `history://${now.id}`) : TEXT.skillGone(s.name)))),
		...block(TEXT.localHead, now.local.map((name) => `- ${name}`)),
	].join("\n\n");
}

// ---- Files ----

/** Line ranges like `10-40,60-85`, in order; undefined for anything else. */
function rangesOf(text: string): [number, number][] | undefined {
	const out: [number, number][] = [];
	for (const part of text.split(",")) {
		const m = /^\s*(\d+)\s*(?:[-:]\s*(\d+))?\s*$/.exec(part);
		const from = Number(m?.[1]);
		const to = Number(m?.[2] ?? from);
		if (!(from >= 1 && to >= from)) return undefined;
		out.push([from, to]);
	}
	return out.sort((a, b) => a[0] - b[0]);
}

/** The lines of a file a call asked for, at most FILE_LINES of them; what lies between two ranges is named. `part`: `text` is only the file's start. */
export function sliceFile(text: string, ranges?: string, part = false): { text: string } | { problem: string } {
	if (text.includes("\0")) return { problem: TEXT.noText };
	const lines = text.replace(/\n$/, "").split("\n");
	if (!text.trim()) return { problem: TEXT.emptyFile };
	const wanted = (ranges ? rangesOf(ranges) : undefined) ?? [[1, lines.length]];
	const past = wanted.filter(([from]) => from > lines.length).map(([from]) => (part ? TEXT.pastRead(from) : TEXT.pastEnd(from, lines.length)));
	const out: string[] = [];
	let last = 0;
	let shown = 0;
	let left = 0;
	let rest = 0;
	for (const [from, to] of wanted)
		for (let n = Math.max(from, last + 1); n <= Math.min(to, lines.length); n++) {
			if (shown === FILE_LINES) {
				left++;
				rest ||= n;
			} else {
				if (shown > 0 && n > last + 1) out.push(TEXT.gap(last + 1, n - 1));
				out.push(lines[n - 1] ?? "");
				shown++;
			}
			last = n;
		}
	if (shown === 0) return { problem: past.join("; ") };
	if (left > 0) out.push(TEXT.more(left, rest));
	return { text: [cutAt(out.join("\n"), FILE_CHARS), ...past.map((p) => `[${p}]`), ...(part ? [TEXT.readPart] : [])].join("\n") };
}

/** Where `path` points: under the chat's `local://` folder when `local` gives it, the home folder, or `cwd`. */
const pathAt = (path: string, cwd: string, local = "") =>
	local && path.startsWith("local://") ? join(local, path.slice(8)) : resolve(cwd, path.replace(/^~(?=\/|$)/, homedir()));

/**
 * Why omp's `read` would not open the file at `path` without asking, by omp's own check of its settings, the approval
 * mode, the user's grants and the restricted folders as they stand now; undefined where it would.
 */
async function refusal(path: string, ctx: Ctx): Promise<string | undefined> {
	const [approval, grants, config] = await Promise.all(["tools/approval", "tools/approval-cache", "config/settings"].map((name) => import(`@oh-my-pi/pi-coding-agent/${name}`)));
	const settings = config.findScopedSettings();
	const mode = ctx.getApprovalMode();
	const { policy } = approval.resolveApproval(
		// The path itself, its links resolved: `local://../..` leads out of the chat's folder.
		{ name: "read", approval: "read", approvalCacheTargets: () => [grants.approvalCacheKeyForPath(path)] },
		{ path },
		mode,
		approval.resolveApprovalFromContext({ settings }).userPolicies,
		mode === "always-ask-cached" ? grants.getApprovalGrants(settings?.getAgentDir(), ctx.sessionManager.getSessionId()) : undefined,
		approval.approvalRestrictions(settings, ctx.cwd),
	);
	return policy === "allow" ? undefined : policy === "deny" ? TEXT.denied : TEXT.asksFirst;
}

/** The files a call asked to carry, as they are now; one that cannot be carried says why. */
export function readCarried(files: readonly LoadFile[], ctx: Ctx, local: string, signal: AbortSignal): Promise<Carried[]> {
	return Promise.all(
		files.map(async (file) => {
			try {
				const path = pathAt(file.path, ctx.cwd, local);
				const refused = await refusal(path, ctx);
				if (refused !== undefined) return { ...file, problem: refused };
				const found = await stat(path);
				if (!found.isFile()) return { ...file, problem: TEXT.notRegular };
				const text = (await createReadStream(path, { encoding: "utf8", end: FILE_READ - 1, signal }).toArray()).join("");
				const part = found.size > FILE_READ;
				// The last line of a part may be cut.
				return { ...file, ...sliceFile(part && text.includes("\n") ? text.slice(0, text.lastIndexOf("\n")) : text, file.lines, part) };
			} catch (error) {
				return { ...file, problem: codeOf(error) === "ENOENT" ? TEXT.noFile : (error as Error).message };
			}
		}),
	);
}

/** The folder behind `local://`, which may not exist yet: omp's `resolveLocalRoot`. */
export const localRoot = (artifacts: string | null | undefined, session: string) => (artifacts ? join(artifacts, "local") : join(tmpdir(), "omp-local", session));

/** What the chat keeps under `local://`, without the tool output omp spills there. */
export async function localNames(root: string): Promise<string[]> {
	try {
		return (await readdir(root)).filter((name) => !/^\d+\.log$/.test(name)).sort();
	} catch (error) {
		if (codeOf(error) === "ENOENT") return [];
		throw error;
	}
}

// ---- How a person sees it ----
// No word of this part reaches a model.

/** The type of the row a compaction leaves in the chat: `Wake`. omp sends no model a row marked `excludeFromContext`. */
const ROW = "professor-handoff-wake";
/** The id of the row of a call still being written. */
const WRITING = "writing";
const LABEL = 11;
const CARD_MOST = 100;
/** The names' column in an opened list. */
const NAME_MOST = 32;
const BAR = 30;
/** What stands beside the bar. */
const BAR_LEGEND = 36;
/** Above this many pairs of words an edit is shown as one changed stretch. */
const DIFF_MOST = 1_000_000;

// The parts of omp's UI library the rows are drawn with, loaded in the extension below.
export type Theme = { style(tokens: string, text: string): string; bg(color: string, text: string): string; symbols: { symbol(key: string): string } };
type Key = { id: string; kind: string };
type Mouse = { button: string; action: string; row: number };
type Node = { kind: string; props(): { role?: string }; children(): Node[] };
type Drawn = { rows: readonly string[]; hits?: readonly { col: number }[] };
type Painter = (node: Node, cx: { width: number; paint(node: Node, width: number): Drawn }) => Drawn;
export type Kit = {
	UiNode: new (kind: string, attributes: object) => Node;
	signal(value: number): { (): number; set(value: number): void; peek(): number };
	visibleWidth(text: string): number;
	truncate(text: string, width: number): string;
	wrap(text: string, width: number): string[];
	painterFor(node: Node): Painter | undefined;
	defineRolePainter(kind: string, role: string, painter: Painter): void;
	rolePainterRegistrations(): ReadonlyMap<string, number>;
};
export const loadKit = async (): Promise<Kit> => Object.assign({}, ...(await Promise.all(["pi-tui", "pi-tui/text/width", "pi-tui/term/paint"].map((name) => import(`@oh-my-pi/${name}`)))));

type Mark = "+" | "~" | "−" | "✓";
const MARKS: Record<Mark, { color: string; did: string }> = {
	"+": { color: "success", did: "added" },
	"~": { color: "warning", did: "edited" },
	"−": { color: "error", did: "removed" },
	"✓": { color: "accent", did: "closed" },
};
const markOf = { add: "+", edit: "~", remove: "−", close: "✓" } as const;
/** The lists as a person reads them. */
const SHOWN_LISTS = ["goals", "remaining", "blocked", "orders", "decisions", "findings", "done"] as const satisfies readonly List[];

/** An item as a call left it; `old`: as it was before an edit. */
type Seen = Item & { mark?: Mark; old?: Item };
type SeenPlace = { key: string; place: string; mark?: Mark; old?: string };
/** A frontier with what was done to it. */
export type Sight = Pick<Stored, "frontier" | "changes" | "rewrote">;
/** `key`: what a click on the line opens or closes. */
type Line = { text: string; key?: string; act?: () => void };
/** Whether a line is open. `changed`: what it holds was changed by the call shown. */
type IsOpen = (key: string, kind: "list" | "item", changed: boolean) => boolean;
type Range = [from: number, to: number];

/** A frontier call as its row shows it: the `details` of its result. */
export type Done = Stored & { id: string; sizes: Sizes; unread: string[]; outcome: "updated" | "compacts" | "running" | { failed: string } };
/** What a compaction installed, and why it came. `call`: its call stands in the chat. */
export type Wake = Sight & {
	why: "call" | "end" | "typed" | "none";
	compaction: string;
	before: number;
	/** omp's estimate. */
	after?: number;
	most?: number;
	unread: string[];
	said: [shown: number, all: number];
	files: string[];
	commands: string[];
	todos: Phase[];
	jobs: string[];
	kept: string[];
	dropped: string[];
	carried: { path: string; lines?: string; problem?: string }[];
	local: string[];
};

/** Text without what moves a terminal's cursor. */
const clean = (text: string) => text.replace(/\t/g, "  ").replace(/(?!\n)\p{Cc}(\[[\d;]*[A-Za-z])?/gu, "");
const count = (n: number, one: string) => `${num(n)} ${one}${n === 1 ? "" : "s"}`;

/** What an item is called, and its text after that: its title, the label its text opens with, or its first words. */
function nameOf(item: Item): { name: string; rest: string } {
	// A model often starts an order with "User:", which would name every one of them the same.
	const text = oneLine(clean(item.text)).replace(/^(the )?user:\s+(?=\S)/i, "");
	if (item.title) return { name: clean(item.title), rest: text };
	const label = /^([^:.`]{2,32}):\s+(\S.*)$/.exec(text);
	if (label?.[1] && label[2] && label[1].split(" ").length < 5) return { name: label[1], rest: label[2] };
	if (text.length <= NAME_MOST) return { name: text, rest: "" };
	const cut = text.lastIndexOf(" ", NAME_MOST - 4);
	const at = cut > 0 ? cut : NAME_MOST - 4;
	return { name: `${text.slice(0, at)}…`, rest: `…${text.slice(at)}` };
}

/** A list's items after the call, then those it took out. */
function seenIn(list: List, { frontier, changes, rewrote }: Sight): Seen[] {
	const marks = new Map<number, { mark: Mark; old?: Item }>();
	const gone: Seen[] = [];
	for (const c of changes) {
		if (list === "done" && c.op === "close" && c.new) marks.set(c.new.id, { mark: "+" });
		if (c.list !== list) continue;
		if (c.op === "add" || c.op === "edit") marks.set(c.id, { mark: markOf[c.op], old: c.old });
		else if (c.old) gone.push({ ...c.old, title: nameOf(c.old).name, text: c.op === "close" && c.new ? c.new.text : c.old.text, mark: markOf[c.op] });
	}
	const live = frontier.lists[list];
	// A rewrite numbers every item anew: one with the same text is no change to a person.
	const texts = new Set(rewrote ? live.map((item) => plain(item.text)) : []);
	const same = new Set(gone.map((item) => plain(item.text)).filter((text) => texts.has(text)));
	return [...live.map((item) => (same.has(plain(item.text)) ? item : { ...item, ...marks.get(item.id) })), ...gone.filter((item) => !same.has(plain(item.text)))];
}
function seenPlaces({ frontier, changes }: Sight): SeenPlace[] {
	const own = new Map(changes.flatMap((c) => (c.list === "places" ? [[c.key, c] as const] : [])));
	const live = Object.entries(frontier.places).map(([key, place]): SeenPlace => {
		const c = own.get(key);
		// A rewrite takes every place out and puts it back.
		return !c || c.op === "remove" || c.old === c.new ? { key, place } : { key, place, mark: markOf[c.op], old: c.old };
	});
	return [...live, ...[...own.values()].flatMap((c) => (c.op === "remove" && !Object.hasOwn(frontier.places, c.key) ? [{ key: c.key, place: c.old ?? "", mark: "−" as const }] : []))];
}

/** A text's rows for reading: a line, a sentence, or a clause after a semicolon, which gets a bullet; none is cut inside brackets, quotes or code. */
function paragraphs(text: string): { from: number; to: number; bullet: boolean }[] {
	const out: { from: number; to: number; bullet: boolean }[] = [];
	let from = 0;
	let bullet = false;
	let depth = 0;
	let code = false;
	let quote = false;
	const end = (to: number, next: number, then: boolean) => {
		if (text.slice(from, to).trim()) out.push({ from, to, bullet });
		from = next;
		bullet = then;
	};
	for (let i = 0; i < text.length; i++) {
		const c = text.charAt(i);
		if (c === "\n") {
			end(i, i + 1, false);
			depth = 0;
			code = quote = false;
		} else if (c === "`") code = !code;
		else if (code) continue;
		else if (c === '"') quote = !quote;
		else if ("([{".includes(c)) depth++;
		else if (")]}".includes(c)) depth = Math.max(0, depth - 1);
		else if (quote || depth > 0 || text[i + 1] !== " ") continue;
		else if (c === ";") end(i, i + 2, true);
		else if (c === "." && /^ ["`\p{Lu}]/u.test(text.slice(i + 1, i + 4)) && !/(^|[\s(])(vs|etc|cf|approx|no|fig|e\.g|i\.e|\p{L})$|^\s*\d+$/iu.test(text.slice(from, i))) end(i + 1, i + 2, false);
	}
	end(text.length, text.length, false);
	return out;
}

/** The words an edit took out and those it put in, as ranges of the two texts. */
function wordsChanged(was: string, now: string): { lost: Range[]; gained: Range[] } {
	const wordsOf = (text: string) => [...text.matchAll(/[\p{L}\p{N}_]+(?:[./-][\p{L}\p{N}_]+)*|\S/gu)].map((m) => ({ text: m[0], at: m.index }));
	const a = wordsOf(was);
	const b = wordsOf(now);
	let head = 0;
	while (head < a.length && head < b.length && a[head]?.text === b[head]?.text) head++;
	let tail = 0;
	while (tail < a.length - head && tail < b.length - head && a.at(-1 - tail)?.text === b.at(-1 - tail)?.text) tail++;
	const n = a.length - head - tail;
	const m = b.length - head - tail;
	const common = new Set<string>();
	if (n * m <= DIFF_MOST) {
		// The longest run of words both texts hold in this order, from each pair of positions on.
		const longest = new Uint16Array((n + 1) * (m + 1));
		const at = (i: number, j: number) => i * (m + 1) + j;
		const equal = (i: number, j: number) => a[head + i]?.text === b[head + j]?.text;
		for (let i = n - 1; i >= 0; i--) for (let j = m - 1; j >= 0; j--) longest[at(i, j)] = equal(i, j) ? (longest[at(i + 1, j + 1)] ?? 0) + 1 : Math.max(longest[at(i + 1, j)] ?? 0, longest[at(i, j + 1)] ?? 0);
		for (let i = 0, j = 0; i < n && j < m; )
			if (equal(i, j)) {
				common.add(`a${i++}`);
				common.add(`b${j++}`);
			} else if ((longest[at(i + 1, j)] ?? 0) >= (longest[at(i, j + 1)] ?? 0)) i++;
			else j++;
	}
	// Another text altogether: marking all of both says nothing.
	if (head + tail + common.size / 2 < Math.max(a.length, b.length) / 3) return { lost: [], gained: [] };
	const ranges = (words: typeof a, size: number, side: string) => {
		const out: Range[] = [];
		for (let i = 0; i < size; i++) {
			const word = words[head + i];
			if (!word || common.has(`${side}${i}`)) continue;
			const last = out.at(-1);
			const to = word.at + word.text.length;
			if (last && i > 0 && !common.has(`${side}${i - 1}`)) last[1] = to;
			else out.push([word.at, to]);
		}
		return out;
	};
	return { lost: ranges(a, n, "a"), gained: ranges(b, m, "b") };
}

/** Draws rows of `width` cells. `turn` opens or closes a key. */
export class Rows {
	readonly lines: Line[] = [];
	readonly kit: Kit;
	readonly theme: Theme;
	readonly width: number;
	readonly isOpen: IsOpen;
	/** A screen of its own: room between the lists, and a key for what `open all` does. */
	readonly spaced: boolean;
	// Fields, not parameter properties, which Node cannot strip.
	constructor(kit: Kit, theme: Theme, width: number, isOpen: IsOpen, spaced = false) {
		this.kit = kit;
		this.theme = theme;
		this.width = width;
		this.isOpen = isOpen;
		this.spaced = spaced;
	}

	style(tokens: string, text: string): string {
		return text && this.theme.style(tokens, text);
	}
	push(text: string, on: Omit<Line, "text"> = {}): void {
		this.lines.push({ text: this.kit.truncate(text, this.width), ...on });
	}
	fold(open: boolean): string {
		return this.style("muted", `${this.theme.symbols.symbol(open ? "nav.collapse" : "nav.expand")} `);
	}
	/** Text that wraps under its own first word. */
	hang(prefix: string, text: string, on: Omit<Line, "text"> = {}, most = Number.POSITIVE_INFINITY): void {
		const lead = this.kit.visibleWidth(prefix);
		const rows = this.kit.wrap(text, Math.max(8, this.width - lead));
		for (const [i, row] of rows.slice(0, most).entries()) this.push(`${i === 0 ? prefix : " ".repeat(lead)}${row}${i === most - 1 && rows.length > most ? "…" : ""}`, on);
	}
	/** A row that names one thing. */
	say(label: string, text: string, on?: Omit<Line, "text">): void {
		this.hang(`  ${this.style("dim", label.padEnd(LABEL))}`, text, on);
	}
	/** A row's first line: what fits of `lefts`, the longest first, and `right` at its end. */
	head(name: string, lefts: string[], right: string): void {
		const start = `${this.style("toolTitle strong", name)}  `;
		const room = this.width - this.kit.visibleWidth(start) - this.kit.visibleWidth(right) - 2;
		const left = lefts.find((text) => this.kit.visibleWidth(text) <= room) ?? "";
		this.push(`${start}${left}${" ".repeat(Math.max(2, room - this.kit.visibleWidth(left) + 2))}${right}`);
	}
	/** As many names as fit in `room`, by what was done to them. */
	names(groups: [Mark | undefined, string[]][], room: number): string {
		const all = groups.flatMap(([mark, names]) => names.map((name, i) => ({ mark, name, first: i === 0 })));
		let text = "";
		let used = 0;
		for (const [i, { mark, name, first }] of all.entries()) {
			const between = i === 0 ? "" : mark && first ? "  " : " · ";
			const word = mark && first ? `${mark} ${name}` : name;
			const size = this.kit.visibleWidth(between + word);
			if (i > 0 && used + size + (i < all.length - 1 ? 10 : 0) > room) return `${text}${this.style("dim", ` · ${all.length - i} more`)}`;
			text += this.style("dim", between) + this.style(mark ? MARKS[mark].color : "dim", word);
			used += size;
		}
		return text;
	}
	/** A line that opens a list. Open, the list itself shows the names nothing was done to. */
	listHead(name: string, held: number, items: { mark?: Mark; name: string }[]): boolean {
		const changed = items.some((item) => item.mark);
		const open = this.isOpen(name, "list", changed);
		const namesOf = (mark?: Mark) => items.filter((item) => item.mark === mark).map((item) => item.name);
		const groups = changed ? (Object.keys(MARKS) as Mark[]).map((mark): [Mark, string[]] => [mark, namesOf(mark)]) : open ? [] : [[undefined, namesOf()] as [undefined, string[]]];
		if (this.spaced) this.push("");
		this.push(`${this.fold(open)}${this.style("muted", name.padEnd(LABEL))}${this.style(held ? "text" : "dim", String(held).padEnd(4))}${this.names(groups, this.width - LABEL - 6)}`, { key: name });
		return open;
	}
	/** A stretch of a text, its code coloured and `ranges` of it in `color`. */
	styled(text: string, from: number, to: number, base: string, ranges: Range[], color: string): string {
		const ticks = text.slice(from, to).split("`").length % 2 === 1;
		let out = "";
		let chunk = "";
		let code = false;
		let state = base;
		for (let i = from; i < to; i++) {
			if (ticks && text[i] === "`") {
				code = !code;
				continue;
			}
			const next = ranges.some(([a, b]) => i >= a && i < b) ? `${color} strong` : code && base !== "dim" ? "mdCode" : base;
			if (next !== state) {
				out += this.style(state, chunk);
				chunk = "";
				state = next;
			}
			chunk += text[i];
		}
		return out + this.style(state, chunk);
	}
	/** A text as it is read, in rows of `width`. */
	prose(text: string, width: number, base: string, ranges: Range[] = [], color = ""): string[] {
		return paragraphs(text).flatMap(({ from, to, bullet }) => {
			const lead = bullet ? 2 : 0;
			return this.kit.wrap(this.styled(text, from, to, base, ranges, color), Math.max(8, width - lead)).map((row, i) => (bullet ? `${i === 0 ? this.style("dim", "· ") : "  "}${row}` : row));
		});
	}
	/** One item of an opened list on one line. */
	index(item: Seen, key: string, digits: number, column: number): void {
		const { name, rest } = nameOf(item);
		const gone = item.mark === "−" || item.mark === "✓";
		const bar = this.style(item.mark ? MARKS[item.mark].color : "dim", "┃");
		const waits = item.waits ? `${this.style("warning", `⧖ ${clean(item.waits)}`)}  ` : "";
		this.push(`  ${bar} ${this.style("dim", String(item.id).padStart(digits))}  ${this.cell(name, column, gone)}  ${waits}${this.style("dim", rest.slice(0, 2 * this.width).replaceAll("`", ""))}`, { key });
	}
	/** One item whole; under an edited one its old text. */
	card(item: Seen, key: string): void {
		const { mark, old } = item;
		const color = mark ? MARKS[mark].color : "border";
		const gone = mark === "−" || mark === "✓";
		const box = Math.max(16, Math.min(this.width - 2, CARD_MOST));
		const inner = box - 4;
		const edge = (text: string) => this.style(color, text);
		const head = this.kit.truncate(` ${this.style("dim", String(item.id))}  ${this.style("text strong", nameOf(item).name)}${mark ? `  ${edge(MARKS[mark].did)}` : ""} `, inner);
		this.push(`  ${edge("╭─")}${head}${edge(`${"─".repeat(Math.max(0, box - 3 - this.kit.visibleWidth(head)))}╮`)}`, { key });
		const row = (text: string) => this.push(`  ${edge("│")} ${text}${" ".repeat(Math.max(0, inner - this.kit.visibleWidth(text)))} ${edge("│")}`);
		const text = clean(item.text);
		const was = old && old.text !== item.text ? clean(old.text) : undefined;
		const { lost, gained } = was === undefined ? { lost: [], gained: [] } : wordsChanged(was, text);
		if (item.waits || old?.waits) for (const part of this.kit.wrap(`${this.style("warning", item.waits ? `⧖ waits on ${clean(item.waits)}` : "waits on nothing now")}${old && old.waits !== item.waits ? this.style("dim", `, was ${clean(old.waits ?? "nothing")}`) : ""}`, inner)) row(part);
		if (old && old.title !== item.title) for (const part of this.kit.wrap(this.style("dim", `named before: ${nameOf(old).name}`), inner)) row(part);
		for (const part of this.prose(text, inner, gone ? "muted" : "text", gained, "success")) row(part);
		if (was !== undefined) {
			row(this.style("dim", "╌╌ before"));
			for (const part of this.prose(was, inner, "dim", lost, "error")) row(part);
		}
		this.push(`  ${edge(`╰${"─".repeat(box - 2)}╯`)}`);
	}

	/** A whole frontier: the next step, each list that holds or lost something, the places. */
	frontier(sight: Sight): void {
		const { next } = sight.frontier;
		const step = sight.changes.findLast((c) => c.list === "next");
		if (next !== undefined || step) {
			const old = step?.op === "edit" ? oneLine(clean(step.old ?? "")) : undefined;
			const now = oneLine(clean(next ?? step?.old ?? ""));
			const open = this.isOpen("next", "item", old !== undefined);
			const { lost, gained } = old === undefined || !open ? { lost: [], gained: [] } : wordsChanged(old, now);
			const mark = step ? this.style(MARKS[markOf[step.op]].color, `${markOf[step.op]} `) : "";
			this.hang(`${this.fold(open)}${this.style("muted", "next".padEnd(LABEL))}${mark}`, this.styled(now, 0, now.length, next === undefined ? "dim" : "text", gained, "success"), { key: "next" }, open ? undefined : 2);
			if (open && old !== undefined) this.say("before", this.styled(old, 0, old.length, "dim", lost, "error"));
		}
		const lists = SHOWN_LISTS.map((list) => ({ list, items: seenIn(list, sight).map((item) => ({ ...item, name: nameOf(item).name })) }));
		const places = seenPlaces(sight).map((p) => ({ ...p, name: clean(p.key) }));
		const widest = Math.max(0, ...[...lists.flatMap(({ items }) => items), ...places].map(({ name }) => this.kit.visibleWidth(name)));
		const column = Math.min(NAME_MOST, Math.floor(this.width / 2.5), widest);
		for (const { list, items } of lists) {
			if (items.length === 0 || !this.listHead(list, sight.frontier.lists[list].length, items)) continue;
			const digits = Math.max(...items.map((item) => String(item.id).length));
			for (const item of items) {
				const key = `${list}:${item.id}`;
				if (this.isOpen(key, "item", item.mark !== undefined)) this.card(item, key);
				else this.index(item, key, digits, column);
			}
			if (items.length > 1 && !this.spaced) this.push(`  ${this.style("dim underline", `${this.isOpen(`${list}:all`, "item", false) ? "close" : "open"} all ${items.length}`)}`, { key: `${list}:all` });
		}
		if (places.length > 0 && this.listHead("places", places.filter((p) => p.mark !== "−").length, places))
			for (const { name, place, mark, old } of places) {
				const gone = mark === "−";
				this.hang(
					`  ${this.style(mark ? MARKS[mark].color : "dim", "┃")} ${this.cell(name, column, gone)}  `,
					`${this.style(gone ? "dim" : "mdCode", oneLine(clean(place)))}${old === undefined ? "" : this.style("dim", `  before: ${oneLine(clean(old))}`)}`,
				);
			}
		const empty = [...lists.filter(({ items }) => items.length === 0).map(({ list }) => list), ...(places.length === 0 ? ["places"] : [])];
		if (empty.length > 0) {
			if (this.spaced) this.push("");
			this.say("empty", this.style("dim", empty.join(" · ")));
		}
	}
	/** A name in a column. */
	cell(name: string, column: number, gone: boolean): string {
		const text = this.kit.truncate(name, column);
		return this.style(gone ? "dim" : "text strong", text) + " ".repeat(Math.max(0, column - this.kit.visibleWidth(text)));
	}
	/** What stands beside the frontier: a word, and what it opens to. */
	more(label: string, text: string, rows: string[]): void {
		if (rows.length === 0) {
			this.say(label, text);
			return;
		}
		const open = this.isOpen(label, "list", false);
		this.push(`${this.fold(open)}${this.style("dim", label.padEnd(LABEL))}${text}`, { key: label });
		if (open) for (const row of rows) this.hang(`  ${this.style("dim", "┃")} `, this.style("text", oneLine(clean(row))));
	}
	rule(): void {
		this.push(`  ${this.style("borderMuted", "─".repeat(Math.min(this.width - 2, 64)))}`);
	}
	/** What a call changed, by list and in all. */
	tally(sight: Sight): string[] {
		const parts: [string, (Mark | undefined)[]][] = [...SHOWN_LISTS.map((list): [string, (Mark | undefined)[]] => [list, seenIn(list, sight).map((item) => item.mark)]), ["places", seenPlaces(sight).map((p) => p.mark)]];
		const counts = (marks: (Mark | undefined)[]) =>
			(Object.keys(MARKS) as Mark[]).flatMap((mark) => {
				const n = marks.filter((m) => m === mark).length;
				return n > 0 ? [this.style(MARKS[mark].color, `${mark}${n}`)] : [];
			});
		const changed = parts.filter(([, marks]) => marks.some(Boolean));
		if (changed.length === 0) return [this.style("dim", sight.changes.length > 0 ? "a new next step" : "no change")];
		const how = sight.rewrote ? this.style("warning", "rewritten") + this.style("dim", " · ") : "";
		return [how + changed.map(([name, marks]) => `${this.style("muted", name)} ${counts(marks).join(" ")}`).join(this.style("dim", " · ")), how + counts(changed.flatMap(([, marks]) => marks)).join(" ")];
	}
	/** A context's size, in the colour of how far it is. Calls stored by an older version have no `every`. */
	size(tokens: number, { start, every = start / 5, most, ceiling }: Omit<Sizes, "every"> & { every?: number }): string {
		return this.style(tokens < start ? "success" : tokens < ceiling - every ? "warning" : "error", k(tokens)) + this.style("dim", ` of ${k(most)}`);
	}
	held(f: Frontier): string {
		return this.style("muted", `${count(itemCount(f), "item")}, about ${count(frontierTokens(f), "token")}`);
	}

	/** A finished call. */
	call(done: Done, full: () => void): void {
		const { frontier, outcome, sizes, tokens = 0, unread } = done;
		const [color, word] = outcome === "updated" ? ["dim", "updated"] : outcome === "compacts" ? ["accent", "compacts"] : outcome === "running" ? ["dim", "compaction under way"] : ["warning", "not compacted"];
		this.head("Handoff", this.tally(done), `${this.style(color, word)}${this.style("dim", " · ")}${this.size(tokens, sizes)}`);
		this.frontier(done);
		this.rule();
		if (typeof outcome === "object") this.say("failed", this.style("warning", clean(outcome.failed)));
		this.unread(unread);
		if (frontier.files?.length) this.more("load", this.style("text", count(frontier.files.length, "file")), frontier.files.map((file) => [file.path, file.lines, file.why].filter(Boolean).join("  ")));
		if (frontier.skills.length > 0) this.say("skills", this.style("text", `keeps ${frontier.skills.join(", ")}`));
		if (frontier.model) this.say("model", this.style("text", `${frontier.model.id} from the compaction on`));
		this.say("size", `${this.held(frontier)}${this.style("dim", " · ")}${this.style("dim underline", "/frontier opens it full screen")}`, { act: full });
	}
	/** A call as it is written. */
	writing(sight: Sight, stopped: boolean): void {
		const last = sight.changes.findLast((c) => c.list !== "next" && c.list !== "places" && c.new);
		const name = last && "id" in last && last.new ? this.style("dim", `  ${nameOf(last.new).name}`) : "";
		const [lists = "", all = ""] = sight.changes.length > 0 ? this.tally(sight) : [];
		this.head("Handoff", [lists + name, lists, all], stopped ? this.style("warning", "stopped") : this.style("dim", "writing…"));
		this.frontier(sight);
	}
	/** A call omp answered itself: its arguments were no JSON, or the tool was refused. */
	failed(text: string): void {
		this.head("Handoff", [], this.style("error", "failed"));
		this.hang("  ", this.style("text", clean(text)));
	}
	unread(lines: string[]): void {
		for (const [i, line] of lines.entries()) this.say(i === 0 ? "not stored" : "", this.style("warning", oneLine(clean(line))));
	}

	/** A compaction. `measured`: the context at the first request after it. After a call the frontier stands in the call's own row, just above. */
	wake(wake: Wake, measured: number | undefined, full: () => void): void {
		const { why, before, most, frontier } = wake;
		const items = itemCount(frontier);
		const after = measured !== undefined ? k(measured) : wake.after === undefined ? "?" : `≈${k(wake.after)}`;
		const sizes = `${this.style("muted", k(before))}${this.style("dim", " → ")}${this.style("success strong", after)}${most ? this.style("dim", ` of ${k(most)}`) : ""}`;
		const dot = this.style("dim", " · ");
		const lefts =
			why === "none"
				? [this.style("warning", items > 0 ? "without a call, on the frontier as last stored" : "without a call and without a frontier"), this.style("warning", "without a call")]
				: why === "call"
					? [
							[items > 0 && count(items, "item"), wake.said[1] > 0 && count(wake.said[0], "message"), wake.files.length > 0 && count(wake.files.length, "file"), wake.kept.length > 0 && count(wake.kept.length, "skill")].filter(Boolean).map((text) => this.style("muted", String(text))).join(dot),
							this.style("muted", count(items, "item")),
						]
					: [...this.tally(wake).map((text) => `${this.style("dim", why === "end" ? "after the reply" : "on /compact")}${dot}${text}`), ...this.tally(wake)];
		this.head(why === "end" || why === "typed" ? "Handoff" : why === "none" ? "Woke" : "Woke with", lefts, sizes);
		const now = measured ?? wake.after ?? 0;
		const scale = Math.max(before, now, most ?? 0, 1);
		const bar = Math.max(8, Math.min(BAR, this.width - LABEL - 2 - BAR_LEGEND));
		const cells = (tokens: number) => Math.min(bar, Math.max(1, Math.round((tokens / scale) * bar)));
		const upTo = Math.max(cells(now), cells(before));
		this.say("context", `${this.style("success", "▰".repeat(cells(now)))}${this.style("borderMuted", "▰".repeat(upTo - cells(now)))}${this.style("dim", "▱".repeat(bar - upTo))}  ${this.style("success", `${k(now)} used`)}${dot}${this.style("muted", `${k(Math.max(0, before - now))} freed`)}${most && most > now ? `${dot}${this.style("dim", `${k(most - now)} left`)}` : ""}`);
		if (why !== "call") {
			this.frontier(wake);
			this.rule();
		}
		this.unread(wake.unread);
		if (wake.said[1] > 0) this.say("messages", this.style("text", `${wake.said[0]} of ${wake.said[1]}, whole`));
		if (wake.files.length > 0) this.more("files", this.style("text", `${wake.files.length} touched`), wake.files);
		if (wake.commands.length > 0) this.more("commands", this.style("text", `${wake.commands.length} run`), wake.commands);
		if (wake.todos.length > 0) {
			const tasks = wake.todos.flatMap((phase) => phase.tasks);
			this.more("todos", this.style("text", `${tasks.filter((t) => t.status === "completed").length} of ${tasks.length} done`), tasks.map((t) => `${t.status === "completed" ? "✓" : "○"} ${t.content}`));
		}
		if (wake.jobs.length > 0) this.more("running", this.style("text", count(wake.jobs.length, "job")), wake.jobs);
		if (wake.kept.length + wake.dropped.length > 0) this.say("skills", [wake.kept.length > 0 && this.style("success", `kept ${wake.kept.join(", ")}`), wake.dropped.length > 0 && this.style("dim", `dropped ${wake.dropped.join(", ")}`)].filter(Boolean).join(dot));
		for (const { path, lines, problem } of wake.carried) this.say("loaded", `${this.style("mdCode", clean(path))}${lines ? this.style("dim", `  ${lines}`) : ""}${problem ? this.style("warning", `  not carried: ${clean(problem)}`) : ""}`);
		if (wake.local.length > 0) this.more("local://", this.style("text", count(wake.local.length, "file")), wake.local);
		this.say("size", `${this.held(frontier)}${dot}${this.style("dim underline", "/frontier opens it full screen")}`, { act: full });
	}
}

/** Whether a line is open: as it starts, or turned over in `flipped`, where `id` names the row it is on. */
export const openIn = (flipped: ReadonlySet<string>, id: string, key: string, first: boolean) => flipped.has(`${id} ${key}`) !== (first || (!key.endsWith(":all") && flipped.has(`${id} ${key.split(":")[0]}:all`)));
export function turnIn(flipped: Set<string>, id: string, key: string): void {
	const at = `${id} ${key}`;
	// All of a list at once: whatever was turned by itself counts no more.
	if (key.endsWith(":all")) for (const other of flipped) if (other !== at && other.startsWith(at.slice(0, -3))) flipped.delete(other);
	if (!flipped.delete(at)) flipped.add(at);
}

/** What lines are drawn on: a click opens or closes what `turn` gets, or runs the line's own act. */
export function canvas(kit: Kit, theme: Theme, draw: (width: number) => Line[], turn: (key: string) => void, more: { onKey?(key: Key): boolean; onWheel?(by: number): void } = {}): Node {
	let lines: Line[] = [];
	return new kit.UiNode("canvas", {
		role: ROW,
		onKey: more.onKey,
		paint(width: number) {
			try {
				lines = draw(width);
			} catch (error) {
				lines = [{ text: kit.truncate(theme.style("warning", `Handoff: this row could not be drawn: ${clean(messageOf(error))}`), width) }];
			}
			return lines.map((line) => line.text);
		},
		onMouse({ button, action, row }: Mouse) {
			const line = lines[row];
			if (more.onWheel && button.startsWith("wheel-")) {
				more.onWheel(button === "wheel-up" ? -3 : 3);
				return true;
			}
			if (button !== "left" || action !== "press" || (line?.act ?? line?.key) === undefined) return false;
			if (line?.act) line.act();
			else if (line?.key !== undefined) turn(line.key);
			return true;
		},
	});
}

/** omp drops the click areas of what an extension draws for a message; this keeps those of our row, and draws every other as omp does. */
function keepClicks(kit: Kit): void {
	const done = Symbol.for(ROW);
	// omp loads its painters when its screen starts.
	if (done in globalThis || !kit.rolePainterRegistrations().has("col|omp.custom")) return;
	const was = kit.painterFor({ kind: "col", props: () => ({ role: "omp.custom" }), children: () => [] });
	if (!was) return;
	Object.assign(globalThis, { [done]: true });
	kit.defineRolePainter("col", "omp.custom", (node, cx) => {
		const [child] = node.children();
		if (child?.props().role !== ROW) return was(node, cx);
		const { rows, hits } = cx.paint(child, Math.max(1, cx.width - 2));
		return { rows: rows.map((row) => ` ${row}`), hits: hits?.map((hit) => ({ ...hit, col: hit.col + 1 })) };
	});
}

/** omp's screen, as far as `keepOrder` reaches into it. */
type Card = object;
type Screen = {
	pendingTools: ReadonlyMap<string, { block: Card }>;
	shell: { transcript: { blocks(): readonly Card[]; setInsertionPoint(before: Card | undefined): void } };
	viewSession: { sessionManager: { getBranch(): { type: string; message?: ToolResult }[] } };
	renderSessionContext(context: { messages: ToolResult[] }, options?: { preservedLiveToolCallIds?: { has(id: string): boolean } }): void;
};
type ToolResult = { role: string; toolCallId?: string };
/** omp draws the chat anew after a compaction and puts it whole above the cards of agents still at work, as if they had started after it. This leaves each card where its call stands. */
function keepOrder(screen: Screen | undefined): void {
	const done = Symbol.for(`${KEEP}-order`);
	const render = screen?.renderSessionContext;
	if (!screen || !render || done in globalThis) return;
	Object.assign(globalThis, { [done]: true });
	screen.renderSessionContext = function (context, options) {
		const live = options?.preservedLiveToolCallIds;
		if (!live) return render.call(this, context, options);
		const { transcript } = this.shell;
		/** What is drawn next stands below `card`. */
		const below = (card: Card) => {
			const blocks = transcript.blocks();
			const at = blocks.indexOf(card);
			if (at >= 0) transcript.setInsertionPoint(blocks[at + 1]);
		};
		// omp empties its own map as it starts.
		const cards = new Map(this.pendingTools);
		const placed = new Set<Card>();
		// With `display.collapseCompacted` the chat drawn starts at the compaction: a card started before it stands above all of it.
		const drawn = new Set(context.messages.map((message) => message.toolCallId));
		const before = new Set([...cards.keys()].filter((id) => !drawn.has(id)));
		if (before.size > 0)
			for (const { message } of this.viewSession.sessionManager.getBranch()) {
				const card = message?.role === "toolResult" && message.toolCallId && before.has(message.toolCallId) ? cards.get(message.toolCallId)?.block : undefined;
				if (card) below(card);
			}
		// omp asks this at each call of the chat, in order, and draws no card for one it holds: what follows goes below the card that stands.
		const has = (id: string) => {
			if (!live.has(id)) return false;
			const card = cards.get(id)?.block;
			if (card && !placed.has(card)) {
				placed.add(card);
				below(card);
			}
			return true;
		};
		render.call(this, context, { ...options, preservedLiveToolCallIds: { has } });
	};
}

/** The frontier on a screen of its own, as each of `calls` left it, `at` first. */
async function fullScreen(kit: Kit, ctx: Ctx, calls: { at: string; stored: Stored }[], at: number): Promise<void> {
	const turned = kit.signal(0);
	const flipped = new Set<string>();
	let lines: Line[] = [];
	let cursor = "";
	let top = 0;
	let room = 1;
	/** The cursor's line was just opened: what it opened to is to be seen. */
	let opened = false;
	const lineAt = () => lines.findIndex((line) => line.key === cursor);
	const move = (by: number) => {
		top = Math.max(0, Math.min(lines.length - room, top + by));
	};
	const step = (by: 1 | -1) => {
		const at = lineAt();
		// Scrolled away from the cursor: it goes on from what is seen.
		const from = at >= top && at < top + room ? at : by > 0 ? top - 1 : top + room;
		const to = by > 0 ? lines.findIndex((line, i) => i > from && line.key) : lines.findLastIndex((line, i) => i < from && line.key);
		const next = to < 0 ? (by > 0 ? lines.length - 1 : 0) : to;
		// A text longer than the screen is read before the cursor leaves it.
		if (next < top) move(Math.max(next - top, 2 - room));
		if (next >= top + room) move(Math.min(next - top - room + 1, room - 2));
		if (to >= top && to < top + room) cursor = lines[to]?.key ?? cursor;
	};
	const turn = (key: string) => {
		cursor = key;
		opened = true;
		turnIn(flipped, "", key);
	};
	const isOpen: IsOpen = (key, kind) => openIn(flipped, "", key, kind === "list");
	const again = () => turned.set(turned.peek() + 1);
	await ctx.ui.custom<void>(
		(ui, theme, _keys, done) => {
			const style = (tokens: string, text: string) => theme.style(tokens, text);
			const keys: Record<string, () => void> = {
				up: () => step(-1),
				down: () => step(1),
				pageUp: () => move(1 - room),
				pageDown: () => move(room - 1),
				home: () => move(-lines.length),
				end: () => move(lines.length),
				left: () => {
					at = Math.max(0, at - 1);
				},
				right: () => {
					at = Math.min(calls.length - 1, at + 1);
				},
				enter: () => {
					if (lineAt() >= 0) turn(cursor);
				},
				a: () => {
					const lists = SHOWN_LISTS.map((list) => `${list}:all`);
					const open = lists.some((key) => !flipped.has(` ${key}`));
					for (const key of lists) if (flipped.has(` ${key}`) !== open) turnIn(flipped, "", key);
				},
				escape: () => done(),
			};
			Object.assign(keys, { space: keys.enter, q: keys.escape, "ctrl+c": keys.escape });
			return canvas(
				kit,
				theme,
				(width) => {
					turned();
					const call = calls[at];
					if (!call) return [];
					const { stored } = call;
					const rows = new Rows(kit, theme, width - 2, isOpen, true);
					rows.frontier(stored);
					lines = rows.lines;
					room = Math.max(1, ui.size().rows - 5);
					if (lineAt() < 0) cursor = lines.find((line) => line.key)?.key ?? "";
					const cursorAt = lineAt();
					if (opened) {
						const after = lines.findIndex((line, i) => i > cursorAt && line.key);
						top = Math.max(top, Math.min(cursorAt, (after < 0 ? lines.length : after) - room));
						opened = false;
					}
					move(0);
					const dot = style("dim", " · ");
					const about = [style("text", `call ${at + 1} of ${calls.length}`), call.at && style("muted", call.at), stored.tokens && style("muted", `context ${k(stored.tokens)}`), rows.held(stored.frontier)].filter(Boolean).join(dot);
					const body = Array.from({ length: room }, (_, i): Line => {
						const line = lines[top + i];
						return line ? { ...line, text: ` ${top + i === cursorAt ? theme.bg("selectedBg", line.text + " ".repeat(Math.max(0, width - 2 - kit.visibleWidth(line.text)))) : line.text}` } : { text: "" };
					});
					const below = lines.length - top - room;
					return [
						{ text: ` ${style("toolTitle strong", "Frontier")}  ${about}` },
						{ text: ` ${style("dim", "changed by this call  ")}${rows.tally(stored)[width < 100 ? 1 : 0] ?? rows.tally(stored)[0]}` },
						{ text: ` ${style("borderMuted", "─".repeat(Math.max(0, width - 2)))}` },
						...body,
						{ text: ` ${style("borderMuted", "─".repeat(Math.max(0, width - 2)))}` },
						{ text: ` ${style("dim", `${below > 0 ? `↓ ${below} more · ` : ""}↑↓ move · enter open · a all${calls.length > 1 ? " · ←→ calls" : ""} · esc close`)}` },
					].map((line) => ({ ...line, text: kit.truncate(line.text, width) }));
				},
				(key) => {
					turn(key);
					again();
				},
				{
					onKey({ id, kind }) {
						if (kind === "release" || !keys[id]) return false;
						keys[id]();
						again();
						return true;
					},
					onWheel(by) {
						move(by);
						again();
					},
				},
			);
		},
		{ overlay: true, fullscreen: true, mouse: "click" },
	);
}

// ---- omp ----

const listSchema = (description: string, ops: "remove" | "close", waits = {}, before = {}) => {
	const id = { type: "integer" };
	const text = { type: "string" };
	const item = { title: text, text, ...waits };
	return {
		type: "object",
		description,
		properties: {
			add: { type: "array", items: { anyOf: [text, { type: "object", properties: { ...item, ...before }, required: ["text"] }] } },
			edit: { type: "array", items: { type: "object", properties: { id, ...item }, required: ["id"] } },
			[ops]: { type: "array", items: ops === "remove" ? id : { type: "object", properties: { id, result: text }, required: ["id", "result"] } },
		},
	};
};

export const PARAMETERS = {
	type: "object",
	properties: {
		goals: listSchema(TEXT.goals, "close"),
		next: { type: "string", description: TEXT.next },
		decisions: listSchema(TEXT.decisions, "remove"),
		done: listSchema(TEXT.done, "remove"),
		remaining: listSchema(TEXT.remaining, "remove", { waits: { type: "string" } }, { before: { type: "integer" } }),
		blocked: listSchema(TEXT.blocked, "remove"),
		findings: listSchema(TEXT.findings, "remove"),
		orders: listSchema(TEXT.orders, "remove"),
		places: { type: "object", description: TEXT.places, additionalProperties: { type: ["string", "null"] } },
		load_files: {
			type: "array",
			description: TEXT.load_files,
			items: { type: "object", properties: { path: { type: "string" }, lines: { type: "string" }, why: { type: "string" } }, required: ["path"] },
		},
		keep_skills: { type: "array", description: TEXT.keep_skills, items: { type: "string" } },
		model: { type: "string", description: TEXT.model },
		now: { type: "boolean", description: TEXT.now },
		rewrite: { type: "boolean", description: TEXT.rewrite },
	},
	required: ["keep_skills"],
};

/** One showing of its size to the model, with a notice or without. */
type Shown = { tokens: number; notice?: string };
/** The `details` of a compaction this file wrote. `call`: the frontier call it installed. `facts`: where in the wake the facts start, and their length. */
type Made = { by: typeof KEEP; call?: string; facts: [number, number] };

const has = (e: Entry | undefined, block: (b: Block) => boolean) => e?.message?.role === "assistant" && Array.isArray(e.message.content) && e.message.content.some(block);
/** The context a reply was made from, by its provider's count; 0 for any other entry. */
const sizeOf = ({ message }: Entry) => (message?.usage ? message.usage.input + message.usage.cacheRead + message.usage.cacheWrite : 0);

/** What a branch says to every request and tool result. An index is one into `branch`, -1 for none since the user cleared the chat. */
type Marks = {
	branch: readonly Entry[];
	/** The entries looked at so far. */
	read: number;
	cleared: number;
	compaction: number;
	/** The newest frontier call. */
	called: number;
	/** The frontier: the last call's, with every compaction since counted. */
	held?: Frontier;
	/** The frontier as the newest shake found it, which may have cut the calls that changed it since the wake. */
	cut?: Frontier;
	/** `shakenText` of `cut`, once a request needed it. */
	cutText?: string;
	/** The context at the first request after the compaction. */
	first?: number;
	/** Of the showings since the context last became small, the newest and the newest with a notice. */
	shown?: Shown;
	asked?: Shown;
	/** The notices since the newest call. */
	unanswered: number;
	notices: string[];
};

/** Reads what was appended to the branch since `was`. omp keeps one array for a branch as it grows and makes a new one when the user moves to another. */
export function marksOf(branch: readonly Entry[], was?: Marks): Marks {
	const fresh = (): Marks => ({ branch, read: 0, cleared: -1, compaction: -1, called: -1, unanswered: 0, notices: [] });
	let marks = was?.branch === branch ? was : fresh();
	for (let i = marks.read; i < branch.length; i++) {
		const e = branch[i] as Entry;
		const details = e.details as Made | undefined;
		if (e.type === "reset_boundary") marks = { ...fresh(), cleared: i };
		else if (e.type === "compaction") {
			Object.assign(marks, { compaction: i, cut: undefined, cutText: undefined, first: undefined, shown: undefined, asked: undefined, unanswered: 0 });
			if (marks.held) {
				const { files: _files, model, ...rest } = marks.held;
				// Ours went to the model asked for; one of omp's own methods leaves that to the next.
				marks.held = { ...rest, rounds: rest.rounds + 1, ...(model && details?.by !== KEEP ? { model } : {}) };
			}
		} else if (e.type === "custom" && e.customType === KEEP) Object.assign(marks, { called: i, held: (e.data as Stored).frontier, unanswered: 0 });
		else if (e.type === "custom" && e.customType === SHOWN) {
			const shown = e.data as Shown;
			marks.shown = shown;
			if (shown.notice) {
				marks.asked = shown;
				marks.unanswered++;
				marks.notices.push(shown.notice);
			}
		}
		// omp's entry of what a shake cut. One that cut no tool output is none: omp drops outdated file reads and images the same way, and no call of ours with them.
		else if (e.type === "custom" && e.customType === "shake-delta-v1" && (e.data as { ops: { kind: string }[] }).ops.some((op) => op.kind.startsWith("tool"))) {
			// Behind a wake of ours the chat shows every call but those since.
			const from = (branch[marks.compaction]?.details as Made | undefined)?.by === KEEP ? marks.compaction : -1;
			Object.assign(marks, { cut: marks.called > from ? marks.held : undefined, cutText: undefined, shown: undefined, asked: undefined, unanswered: 0 });
		} else if (marks.compaction >= 0) marks.first ??= sizeOf(e) || undefined;
	}
	marks.read = branch.length;
	return marks;
}

/** The sizes as they stand now: after a compaction a chat first grows by half of `start`, or one that wakes large would compact at every step. */
function sizesNow(sizes: Sizes, { first }: Marks): Sizes {
	if (first === undefined) return sizes;
	const { every } = sizes;
	const start = Math.max(sizes.start, first + Math.floor(sizes.start / 2));
	const ceiling = Math.max(sizes.ceiling, start);
	return { start, every, ceiling, most: Math.max(sizes.most, Math.min(start + every, ceiling)) };
}

/** The frontier `held` a shake found: the whole wake `made` with it, or before any wake of ours a text for the top of the chat. */
function shakenText(held: Frontier, made: Entry | undefined, id: string): string {
	const details = made?.details as Made | undefined;
	if (details?.by !== KEEP) return wakeText(TEXT.shown, held, "");
	const [from, length] = details.facts;
	// The rounds as the wake counted them, before its own compaction was one.
	return wakeText(TEXT.head(id, held.lists.orders.length > 0, held.next !== undefined), { ...held, rounds: held.rounds - 1 }, made?.summary?.slice(from, from + length) ?? "");
}

/** What to send with the call, as a notice or a question for it says it. */
export const argsFor = (held: Frontier | undefined, sub: boolean) => (held && oversized(held) ? TEXT.argsRewrite : TEXT.args(held !== undefined && !isEmpty(held), sub));

/** What a tool result adds at this size: the size once per percent of the window, a notice at `start` and each `every` after. */
function dueAt(tokens: number, window: number, { start, every, most, ceiling }: Sizes, { branch, called, held, shown, asked, unanswered }: Marks, sub: boolean, cwd: string): { size?: string; notice?: string } {
	const percent = (n: number) => Math.floor((n / window) * 100);
	const size = shown && percent(tokens) <= percent(shown.tokens) ? undefined : TEXT.size(tokens, most);
	if (asked ? tokens < asked.tokens + every : !reaches(tokens, start)) return { size };

	const args = argsFor(held, sub);
	const text = tokens + every >= ceiling ? TEXT.last(tokens, ceiling, args, held !== undefined && !isEmpty(held)) : TEXT.notice(unanswered + 1, tokens, most, args, sub);
	const said = held && !isEmpty(held) && !oversized(held) ? factsOf(branch.slice(called + 1), sub, cwd).said.filter((s) => !s.answer) : [];
	return { size, notice: said.length > 0 ? text + TEXT.prompts(said.map((s) => s.text)) : text };
}

/** A message kept through a compaction, without the call that made it (its lists are in the wake) and without old sizes, notices and questions for the call. */
function withoutOurs(m: Message, call: string | undefined, notices: readonly string[]): Message[] {
	if (m.customType === KEEP) return [];
	if (!Array.isArray(m.content)) return [m];
	if (m.role === "assistant") {
		if (!m.content.some((b) => b.type === "toolCall" && b.id === call)) return [m];
		const content = m.content.filter((b) => b.id !== call);
		return content.some((b) => b.type === "toolCall") ? [{ ...m, content }] : [];
	}
	if (m.role === "toolResult") return m.toolCallId === call ? [] : [{ ...m, content: m.content.filter((b) => !/^\[Context-size: \d+k of \d+k\]$/.test(b.text ?? "")) }];
	if (m.role !== "developer" || !notices.some((notice) => textOf(m.content).includes(notice))) return [m];
	const content = m.content.map((b) => (b.text ? { ...b, text: notices.reduce((text, notice) => text.replace(notice, () => ""), b.text).trim() } : b)).filter((b) => b.text !== "");
	return content.length > 0 ? [{ ...m, content }] : [];
}

/** `work`, or an error once WAKE_MS have passed or `signal` aborts, which `work` is told. */
function inTime<T>(signal: AbortSignal, work: (stop: AbortSignal) => Promise<T>): Promise<T> {
	const late = new AbortController();
	const timer = setTimeout(() => late.abort(new Error(`the wake was not ready within ${WAKE_MS / 1000} seconds`)), WAKE_MS);
	const stop = AbortSignal.any([signal, late.signal]);
	const stopped = Promise.withResolvers<never>();
	stop.addEventListener("abort", () => stopped.reject(stop.reason));
	return Promise.race([work(stop), stopped.promise]).finally(() => clearTimeout(timer));
}

/** A typed `/compact` that names one of omp's own methods. */
const METHOD = /^\/compact\s+(remote|snapcompact|handoff|spotlight|shake|smolscan|soft)(\s|$)/i;
/** In the message omp puts before a side turn's prompt; the rest of it forbids every tool. */
export const SIDE_MARK = "Ephemeral side-channel turn";

// The parts of omp's extension API this file uses.
export type Answer = { api: string; provider: string; model: string; usage: unknown; stopReason: string; content: Block[] };
type Template = { name: string; content: string };
export type Ctx = {
	cwd: string;
	mode: "tui" | "rpc" | "json" | "print";
	agent: { kind: "main" | "sub"; id: string };
	model?: Model;
	models: { list(): Model[] };
	ui: {
		notify(message: string, type: "info" | "warning"): void;
		setStatus(key: string, text: string | undefined): void;
		custom<T>(view: (ui: { size(): { rows: number } }, theme: Theme, keys: unknown, done: (result: T) => void) => Node, options: { overlay: true; fullscreen: true; mouse: "click" }): Promise<T>;
	};
	getApprovalMode(): string | undefined;
	sessionManager: {
		getBranch(): Entry[];
		/** `getBranch` without the copy. Not in omp's public type. */
		getBranchView?(): readonly Entry[];
		getSessionId(): string;
		/** Not in omp's public type. */
		appendCustomMessageEntry?(type: string, content: string, display: true, details: Wake, attribution: "agent", timestamp: undefined, excludeFromContext: true): void;
		/** Not in omp's public type. */
		appendModelUsage?(usage: Omit<Answer, "content"> & { purpose: string }, owner: { sessionId: string; parentId: string | null }): void;
	};
	localProtocolOptions: { getArtifactsDir?(): string | null };
	getContextUsage(): { tokens?: number | null } | undefined;
	getAsyncJobSnapshot(): { running: Job[] } | null;
	compact(options: { mode: "handoff" }): Promise<void>;
	isIdle(): boolean;
	hasPendingMessages(): boolean;
	setTimeout(callback: () => unknown, ms: number): void;
	runEphemeralTurn(options: { promptText: string; signal: AbortSignal; onUsage(message: Answer): void }): Promise<unknown>;
};
type Drawing = { expanded: boolean; isPartial?: boolean; cancelled?: boolean };
type Result = { content: { type: "text"; text: string }[]; details: Done };
type Preparation = { firstKeptEntryId: string; tokensBefore: number };
export type Api = {
	on(event: string, handler: (event: never, ctx: Ctx) => unknown): void;
	registerTool(tool: {
		name: string; label: string; description: string; parameters: unknown; lenientArgValidation: true; loadMode: "essential"; approval: "read";
		execute(id: string, params: unknown, signal: unknown, update: unknown, ctx: Ctx): Promise<Result>;
		renderCall?(args: unknown, options: Drawing, theme: Theme): Node | undefined;
		renderResult?(result: Partial<Result>, options: Drawing, theme: Theme): Node;
	}): void;
	registerMessageRenderer(type: string, draw: (message: { details: Wake }, options: Drawing, theme: Theme) => Node): void;
	registerCommand(name: string, command: { description: string; handler(args: string, ctx: Ctx): Promise<void> }): void;
	getActiveTools(): string[];
	setActiveTools(names: string[]): Promise<void>;
	/** False without a key. */
	setModel(model: Model): Promise<boolean>;
	getThinkingLevel(): string | undefined;
	setThinkingLevel(level: string): void;
	appendEntry(type: string, data?: Stored | Shown | Typed): void;
	sendMessage(message: { customType: string; content: string; display: false }, options: { deliverAs: "aside" }): void;
	/** omp's own exports. */
	pi: {
		getAgentDir(): string;
		discoverSlashCommands(options: { cwd: string }): Promise<Template[]>;
		loadPromptTemplates(options: { cwd: string }): Promise<Template[]>;
		expandPromptTemplate(text: string, templates: Template[]): string;
		InteractiveMode?: { prototype: Screen };
	};
};
/** What a compaction installs: the frontier call `call`, or one a side turn made after the entry `reply`, from which on the chat stays. */
type From = { call?: string; reply?: string; typed?: boolean; made?: Pick<Stored, "changes" | "rewrote"> };
/** A compaction this file started; with neither `call` nor `reply` the model was not asked or did not answer. */
type Own = From & { unread: string[]; built(): void; problem?: string; /** It moved the chat to the model a call asked for. */ switched?: boolean; /** The user left the branch it was started on. */ moved?: true };

const tokensOf = (ctx: Ctx) => ctx.getContextUsage()?.tokens ?? 0;
const localOf = (ctx: Ctx) => localRoot(ctx.localProtocolOptions.getArtifactsDir?.(), ctx.sessionManager.getSessionId());
const messageOf = (error: unknown) => (error instanceof Error ? error.message : String(error));
const warn = (ctx: Ctx, cause: string) => ctx.ui.notify(`Handoff compaction failed: ${cause}`, "warning");

/** The compaction omp stores: the wake, and from where on the chat stays word for word. */
async function compactionOf({ firstKeptEntryId, tokensBefore }: Preparation, own: Own | undefined, switched: boolean, unread: string[], { branch, held = emptyFrontier() }: Marks, most: number | undefined, ctx: Ctx, signal: AbortSignal) {
	const { id, kind } = ctx.agent;
	const sub = kind === "sub";
	const { call, reply, typed, made } = own ?? {};
	const kept = reply ?? (call === undefined ? undefined : branch.findLast((e) => has(e, (b) => b.id === call))?.id) ?? firstKeptEntryId;
	const next = held.next !== undefined;
	const facts = factsOf(branch.slice(0, branch.findIndex((e) => e.id === kept)), sub, ctx.cwd);
	const head = call === undefined && reply === undefined ? TEXT.uninvited(id, tokensOf(ctx), !isEmpty(held), next, sub) : TEXT.head(id, held.lists.orders.length > 0, next);
	const jobs = ctx.getAsyncJobSnapshot()?.running ?? [];
	const root = localOf(ctx);
	const [carried, local] = await Promise.all([readCarried(held.files ?? [], ctx, root, signal), localNames(root)]);
	const recorded = factsText(facts, held, { id, sub, jobs, carried, local });
	const summary = wakeText(head, held, recorded, unread, switched && ctx.model ? TEXT.switched(modelId(ctx.model), sub) : "");
	const details: Made = { by: KEEP, call, facts: [summary.indexOf(recorded), recorded.length] };
	const said = sub && facts.said.length === 0 ? facts.parent : facts.said;
	const shown: Omit<Wake, "compaction"> = {
		why: call !== undefined ? "call" : reply === undefined ? "none" : typed ? "typed" : "end",
		before: tokensBefore,
		most,
		frontier: held,
		changes: made?.changes ?? [],
		rewrote: made?.rewrote ?? false,
		unread,
		said: [keptSaid(said).length, said.length],
		files: facts.files.map(({ path, tag }) => `${tag} ${path}`),
		commands: facts.commands.slice(0, COMMANDS_SHOWN).map((c) => c.intent ?? shorten(oneLine(c.command), 80)),
		todos: facts.todos,
		jobs: jobs.map((j) => `${j.id}  ${j.label}`),
		kept: facts.skills.filter((s) => held.skills.includes(s.name)).map((s) => s.name),
		dropped: facts.skills.filter((s) => !held.skills.includes(s.name)).map((s) => s.name),
		carried: carried.map(({ path, lines, problem }) => ({ path, lines, problem })),
		local,
	};
	return { compaction: { summary, firstKeptEntryId: kept, tokensBefore, details }, shown };
}

// omp loads this file once per session, so what is held here is one agent's.
export default async function (pi: Api) {
	/** Absent, omp draws its own plain card. */
	let kit: Kit | undefined;
	let undrawn: string | undefined;
	try {
		kit = await loadKit();
	} catch (error) {
		undrawn = messageOf(error);
	}
	/** The compaction started here and not yet installed. */
	let installing: Own | undefined;
	/** The side turn that asks for the call, from the moment it is due. */
	let asking: { prompt: string; stop: AbortController; /** Set once the answer is in: settles when it is stored and its wake built, or it is dropped. */ landed?: Promise<void> } | undefined;
	/** The agent this session is. An advisor's tools and those of a `/btw` report here too, each under a name of its own. */
	let agent: string | undefined;
	/** The focus of a `/compact` typed in a turn, until a compaction starts or the turn ends: the model's next call compacts at any size. */
	let wanted: string | undefined;
	/** The user's last input was a `/compact` with a method of omp's own: that compaction is omp's. */
	let omps = false;
	/** The size at which omp last refused the compaction at the ceiling, and that ceiling. */
	let refused: { tokens: number; ceiling: number } | undefined;
	/** The way back from a model switch made for a compaction omp started, until that is stored. */
	let undo: (() => Promise<void>) | undefined;
	let marks: Marks | undefined;
	/** What the user sees of the compaction being installed. */
	let coming: Omit<Wake, "compaction"> | undefined;
	/** The chat the rows are of. */
	let chat: Ctx | undefined;
	let redraw = () => {};
	const settings = join(pi.pi.getAgentDir(), "extensions", "professor-handoff.json");
	let config = DEFAULTS;
	/** What the user was last told is wrong with his settings. */
	let told = "";
	const sizesOf = ({ model, agent: { kind } }: Ctx) => model && sizesFor(model, kind === "sub", config);
	/** The model has the tool. */
	let given = false;

	/** The raw branch: in the entries omp hands a hook, a shake has emptied the calls it cut. */
	const marksNow = (ctx: Ctx): Marks => {
		marks = marksOf(ctx.sessionManager.getBranchView?.() ?? ctx.sessionManager.getBranch(), marks);
		return marks;
	};

	/** Gives the tool to a model that can use it and takes it from one that cannot. omp tells no extension that the model changed. */
	const fit = async (ctx: Ctx): Promise<Sizes | undefined> => {
		chat = ctx;
		const sizes = sizesOf(ctx);
		// A changed size changes nothing the model has: its tools stay as they are cached.
		if (given === (sizes !== undefined)) return sizes;
		given = sizes !== undefined;
		const others = pi.getActiveTools().filter((name) => name !== NAME);
		if (sizes) register(sizes);
		await pi.setActiveTools(sizes ? [...others, NAME] : others);
		return sizes;
	};

	/** Moves the chat to the model a call asked for, unless the user picked another since. Gives the way back. */
	const follow = async (ctx: Ctx, unread: string[]): Promise<(() => Promise<void>) | undefined> => {
		const { branch, held } = marksNow(ctx);
		const was = ctx.model;
		const asked = held?.model;
		if (!was || !asked || modelId(was) !== asked.from) return undefined;
		// omp names the level `auto` stands for; the entry says that it is `auto`.
		const level = branch.findLast((e) => e.type === "thinking_level_change")?.configured ?? pi.getThinkingLevel();
		const auto = branch.findLast((e) => e.type === "thinking_level_change" || e.customType === EFFORT)?.customType === EFFORT;
		const go = async (to: Model | undefined) => {
			if (!to || !(await pi.setModel(to))) throw new Error("it is not available");
			if (level) pi.setThinkingLevel(level);
			// On a model without the level omp has set another, which would read as the user's pick.
			if (auto) pi.appendEntry(EFFORT);
			await fit(ctx);
		};
		try {
			await go(ctx.models.list().find((m) => modelId(m) === asked.id));
		} catch (error) {
			const cause = TEXT.notSwitched(asked.id, messageOf(error));
			unread.push(cause);
			ctx.ui.notify(cause, "warning");
			return undefined;
		}
		return async () => {
			if (ctx.model && modelId(ctx.model) === asked.id) await go(was).catch((error: unknown) => ctx.ui.notify(TEXT.notSwitched(asked.from, messageOf(error)), "warning"));
		};
	};

	/**
	 * Compacts while the turn goes on; none may be under way. Gives why nothing will compact, or undefined once the wake
	 * is built: omp installs it when every call of the step has returned, so a call that waited for that would wait for itself.
	 */
	const install = async (ctx: Ctx, from: From = {}, unread: string[] = []): Promise<string | undefined> => {
		const built = Promise.withResolvers<void>();
		const own: Own = { ...from, unread, built: built.resolve };
		installing = own;
		wanted = undefined;
		let cause: string | undefined;
		// The old model's cache holds nothing of what the compaction leaves: this is where a switch costs least.
		const back = await follow(ctx, unread);
		own.switched = back !== undefined;
		if (own.moved) {
			installing = undefined;
			return TEXT.moved;
		}
		const settled = ctx
			.compact({ mode: "handoff" })
			.catch(async (error: unknown) => {
				cause = own.problem ?? messageOf(error);
				// Cancelled with no problem of ours: the user stopped it.
				if (own.problem === undefined && !(error instanceof Error && error.name === "CompactionCancelledError")) warn(ctx, cause);
				if (!own.moved) await back?.();
			})
			.finally(() => {
				installing = undefined;
			});
		await Promise.race([built.promise, settled]);
		// omp takes the hook's answer in microtasks: past this it holds the wake, or has refused it.
		await new Promise<void>((done) => setImmediate(done));
		if (cause !== undefined) await settled;
		return cause;
	};

	/** Stores what a call changes, however it was made. */
	const take = (ctx: Ctx, args: unknown, call?: string): Applied & { details: Stored } => {
		const before = marksNow(ctx).held ?? emptyFrontier();
		const applied = applyCall(before, args);
		const { frontier, changes, lines, unread, rewrote, model } = applied;
		if (model !== undefined && ctx.model) {
			const from = modelId(ctx.model);
			const ids = modelsNamed(model, ctx.models.list(), ctx.model.provider).map(modelId);
			const [id] = ids;
			delete frontier.model;
			if (id !== undefined && ids.length === 1 && id !== from) {
				frontier.model = { id, from };
				lines.push(TEXT.switches(id));
			} else {
				const problem = id === undefined ? TEXT.noModel(model) : ids.length > 1 ? TEXT.manyModels(model, ids) : TEXT.alreadyOn(id);
				lines.push(problem);
				unread.push(problem);
			}
		}
		if (rewrote)
			try {
				lines.push(TEXT.saved(saveReplaced(localOf(ctx), before)));
			} catch (error) {
				const problem = TEXT.notSaved(messageOf(error));
				lines.push(problem);
				// The compaction drops the call and its result: the wake says it.
				unread.push(problem);
				ctx.ui.notify(problem, "warning");
			}
		const details: Stored = { frontier, changes, rewrote, tokens: tokensOf(ctx), call };
		pi.appendEntry(KEEP, details);
		return { ...applied, details };
	};

	/**
	 * Asks for the call in a side turn, which the chat does not keep, and compacts with the answer. `typed`: the focus
	 * of the `/compact` this answers. The branch it is about is settled now; the turn runs in a timer of omp's, since a
	 * handler is cut off after 30 seconds.
	 */
	const ask = (ctx: Ctx, sizes: Sizes, typed?: string) => {
		const { branch, cleared, held } = marksNow(ctx);
		const leaf = branch.at(-1)?.id;
		const at = branch.findLastIndex((e) => e.message?.role === "assistant");
		const reply = at > cleared ? branch[at]?.id : undefined;
		if (leaf === undefined || reply === undefined || installing) return;
		const tokens = tokensOf(ctx);
		const args = argsFor(held, false);
		const prompt = typed === undefined ? TEXT.ended(tokens, args) : TEXT.typed(typed, args);
		const stop = new AbortController();
		const own: NonNullable<typeof asking> = { prompt, stop };
		const owner = { sessionId: ctx.sessionManager.getSessionId(), parentId: leaf };
		// The user went to another chat or branch, or a turn of his made the call or compacted first.
		const over = () => {
			const now = marksNow(ctx);
			const asked = now.branch.findLastIndex((e) => e.id === leaf);
			return stop.signal.aborted || installing !== undefined || asked < 0 || now.compaction > asked || now.called > asked || now.branch.slice(asked + 1).some((e) => has(e, (b) => b.name === NAME));
		};
		/** A reply is on its way in a turn the user began since: it may hold the call, written without a view of this answer. */
		const writing = () => !ctx.isIdle() && marksNow(ctx).branch.findLast((e) => ["user", "assistant", "toolResult"].includes(e.message?.role ?? ""))?.message?.role !== "assistant";
		asking = own;
		ctx.ui.setStatus(NAME, "Compacting: the model is updating its frontier");
		ctx.setTimeout(async () => {
			const late = AbortSignal.timeout(ASK_MS);
			let answer: Answer | undefined;
			const landed = Promise.withResolvers<void>();
			try {
				if (over()) return;
				await ctx
					.runEphemeralTurn({
						promptText: prompt,
						signal: AbortSignal.any([stop.signal, late]),
						onUsage: (message) => {
							answer = message;
							const { api, provider, model, usage, stopReason } = message;
							ctx.sessionManager.appendModelUsage?.({ purpose: KEEP, api, provider, model, usage, stopReason }, owner);
						},
					})
					.catch((error: unknown) => {
						if (!stop.signal.aborted) warn(ctx, late.aborted ? `the model did not answer within ${ASK_MS / 60_000} minutes` : messageOf(error));
					});
				own.landed = landed.promise;
				while (!over() && writing()) await new Promise((done) => setTimeout(done, 20));
				if (over()) return;
				// A reply cut off at its token limit may hold half a call.
				const calls = answer && !["error", "aborted", "length"].includes(answer.stopReason) ? answer.content.filter((b) => b.type === "toolCall" && b.name === NAME) : [];
				const unread: string[] = [];
				const made = { changes: [] as Change[], rewrote: false };
				for (const call of calls) {
					const taken = take(ctx, call.arguments);
					unread.push(...taken.unread);
					made.changes.push(...taken.changes);
					made.rewrote ||= taken.rewrote;
				}
				if (calls.length > 0) {
					await install(ctx, { reply, typed: typed !== undefined, made }, unread);
					return;
				}
				if (answer && !["error", "aborted"].includes(answer.stopReason)) warn(ctx, "the model answered without the call");
				if (typed !== undefined || tokens >= sizesNow(sizes, marksNow(ctx)).ceiling) await install(ctx);
			} finally {
				landed.resolve();
				if (asking === own) {
					asking = undefined;
					ctx.ui.setStatus(NAME, undefined);
				}
			}
		}, 0);
	};

	/** What the user turned over by a click, each under the id of its row. */
	const flipped = new Set<string>();
	/** The frontier before the call being written. */
	let base: Frontier | undefined;
	/** Set after a compaction, until a request has measured the context it left. */
	let unmeasured = false;
	const measured = new Map<string, number | undefined>();
	/** The context a compaction left, as the first request after it measured it. */
	const measure = (id: string): number | undefined => {
		if (measured.get(id) === undefined) {
			const branch = chat?.sessionManager.getBranch() ?? [];
			const at = branch.findIndex((e) => e.id === id);
			measured.set(id, at < 0 ? undefined : branch.slice(at).map(sizeOf).find((size) => size > 0));
		}
		return measured.get(id);
	};
	/** Opens the full screen at the call or compaction `from`, else at the newest call. */
	const openFull = (ui: Kit, ctx: Ctx, from?: string) => {
		const branch = sinceClear(ctx.sessionManager.getBranch());
		const calls = branch.flatMap((e, i) => (e.type === "custom" && e.customType === KEEP ? [{ i, id: (e.data as Stored).call, at: e.timestamp ? CLOCK.format(new Date(e.timestamp)) : "", stored: e.data as Stored }] : []));
		const end = from === undefined ? -1 : (calls.find((c) => c.id === from)?.i ?? branch.findIndex((e) => e.id === from));
		if (calls.length === 0) ctx.ui.notify("No frontier yet: the model has made no handoff_compaction call in this chat.", "info");
		else fullScreen(ui, ctx, calls, end < 0 ? calls.length - 1 : Math.max(0, calls.findLastIndex((c) => c.i <= end))).catch((error: unknown) => warn(ctx, messageOf(error)));
	};
	let rows: Pick<Parameters<Api["registerTool"]>[0], "renderCall" | "renderResult"> = {};
	if (kit) {
		const ui = kit;
		const turned = ui.signal(0);
		redraw = () => turned.set(turned.peek() + 1);
		const row = (id: string, expanded: boolean, theme: Theme, draw: (rows: Rows) => void) => {
			// The key that opens every row starts afresh, whatever a click had opened.
			const at = expanded ? `${id} all` : id;
			return canvas(
				ui,
				theme,
				(width) => {
					turned();
					const drawn = new Rows(ui, theme, width, (key, _kind, changed) => openIn(flipped, at, key, expanded && changed));
					draw(drawn);
					return drawn.lines;
				},
				(key) => {
					turnIn(flipped, at, key);
					redraw();
				},
			);
		};
		const full = (from: string) => () => chat && openFull(ui, chat, from);
		rows = {
			renderCall(args, { expanded, isPartial, cancelled }, theme) {
				// The result's row says it all.
				if (!isPartial && !cancelled) return undefined;
				base ??= (chat && marksNow(chat).held) ?? emptyFrontier();
				const sight = applyCall(base, args);
				return row(WRITING, expanded, theme, (r) => r.writing(sight, cancelled === true));
			},
			renderResult: ({ details, content }, { expanded }, theme) =>
				row(details?.id ?? "", expanded, theme, (r) => (details?.outcome ? r.call(details, full(details.id)) : r.failed(content?.map((part) => part.text).join("\n") ?? ""))),
		};
		pi.registerMessageRenderer(ROW, ({ details }, { expanded }, theme) => {
			keepClicks(ui);
			return row(details.compaction, expanded, theme, (r) => r.wake(details, measure(details.compaction), full(details.compaction)));
		});
		pi.registerCommand("frontier", {
			description: "Open the frontier the model holds, and every earlier version of it",
			handler: async (_args, ctx) => openFull(ui, ctx),
		});
		pi.on("message_start", ({ message }: { message: Message }) => {
			if (message.role !== "assistant") return;
			base = undefined;
			for (const at of flipped) if (at.startsWith(`${WRITING} `)) flipped.delete(at);
		});
		pi.on("turn_end", () => {
			if (unmeasured) redraw();
			unmeasured = false;
		});
	}

	/** `first`: the sizes for a call that ends on a model without any. */
	const register = (first: Sizes) =>
		pi.registerTool({
			name: NAME, label: "Handoff", loadMode: "essential", approval: "read",
			description: TEXT.tool,
			parameters: PARAMETERS,
			// A call that does not match the schema still runs: applyCall reads what it can.
			lenientArgValidation: true,
			async execute(id, args, _signal, _update, ctx) {
				const tokens = tokensOf(ctx);
				const { lines, unread, now, rewrote, details } = take(ctx, args, id);
				const current = sizesNow(sizesOf(ctx) ?? first, marksNow(ctx));
				let outcome: Done["outcome"] = "updated";
				if (!now && !rewrote && wanted === undefined && !reaches(tokens, current.start)) lines.push(TEXT.updated(current.start, tokens));
				else if (installing) {
					outcome = "running";
					lines.push(TEXT.running);
				} else {
					const cause = await install(ctx, { call: id }, unread);
					outcome = cause === undefined ? "compacts" : { failed: cause };
					lines.push(cause === undefined ? TEXT.stored : TEXT.notCompacted(cause));
				}
				// What the user opened while it was written stays open.
				for (const at of flipped) if (at.startsWith(`${WRITING} `)) flipped.add(at.replace(WRITING, id));
				return { content: [{ type: "text", text: lines.join("\n") }], details: { ...details, id, sizes: current, unread, outcome } };
			},
			...rows,
		});

	/** Takes back the switch of a compaction of omp's that was not stored. */
	const goBack = async () => {
		const back = undo;
		undo = undefined;
		await back?.();
	};

	for (const event of ["session_start", "before_agent_start"])
		pi.on(event, async (_event, ctx) => {
			agent = ctx.agent.id;
			await goBack();
			const read = readConfig(settings);
			config = read.config;
			const problem = read.problems.join("; ");
			if (problem && problem !== told) ctx.ui.notify(`Handoff sizes, ${settings}: ${problem}. The default applies.`, "warning");
			told = problem;
			await fit(ctx);
			if (kit && ctx.mode === "tui") {
				keepClicks(kit);
				keepOrder(pi.pi.InteractiveMode?.prototype);
			}
			if (undrawn !== undefined) ctx.ui.notify(`Handoff rows are drawn plain: ${undrawn}`, "warning");
			undrawn = undefined;
		});

	pi.registerCommand("handoff-sizes", {
		description: "Show at what sizes a chat compacts, or set one: start 200k, ceiling 70%",
		async handler(args, ctx) {
			const [key = "", value = "", ...more] = args.trim().split(/\s+/);
			const read = readConfig(settings);
			if (key) {
				const size = asSize(value);
				if (!isSetting(key) || !size || more.length > 0) return ctx.ui.notify(`/handoff-sizes takes start or ceiling and a size: ${SIZE_FORMS}.`, "warning");
				if (!read.raw) return ctx.ui.notify(`Not set, ${settings} cannot be read: ${read.problems.join("; ")}. Repair or delete it first.`, "warning");
				mkdirSync(dirname(settings), { recursive: true });
				writeFileSync(settings, `${JSON.stringify({ ...read.raw, [key]: size.text }, undefined, "\t")}\n`);
				read.config[key] = size;
			}
			config = read.config;
			ctx.ui.notify(sizesText(config, settings, ctx.model), "info");
		},
	});

	pi.on("input", async ({ text }: { text: string }, ctx) => {
		omps = METHOD.test(text.trim());
		const focus = /^\/compact(?:\s+([\s\S]*))?$/.exec(text.trim());
		if (!focus) {
			// The message will hold only what the command expands to.
			if (!text.startsWith("/")) return;
			const at = { cwd: ctx.cwd };
			const sent = pi.pi.expandPromptTemplate(text, (await Promise.all([pi.pi.discoverSlashCommands(at), pi.pi.loadPromptTemplates(at)])).flat());
			if (sent !== text) pi.appendEntry(TYPED, { text, sent });
			return;
		}
		const typed = focus[1]?.trim() ?? "";
		const sizes = await fit(ctx);
		if (!sizes || omps) return;
		const { branch, cleared, compaction, held } = marksNow(ctx);
		const idle = ctx.isIdle();
		// Without a reply since the last compaction there is nothing to ask about: omp says so. In a turn omp would abort it first.
		if (idle && branch.findLastIndex((e) => e.message?.role === "assistant") <= Math.max(cleared, compaction)) return;
		if (installing) ctx.ui.notify("A compaction is already under way.", "info");
		else {
			asking?.stop.abort();
			if (idle) ask(ctx, sizes, typed);
			else {
				wanted = typed;
				pi.sendMessage({ customType: KEEP, content: TEXT.typed(typed, argsFor(held, false)), display: false }, { deliverAs: "aside" });
			}
		}
		return { handled: true };
	});

	pi.on("agent_end", async (event: { messages: Message[]; willContinue?: boolean }, ctx) => {
		// omp goes on by itself, or waits for a job: the turn has not ended.
		if (event.willContinue || ctx.hasPendingMessages()) return;
		const typed = wanted;
		wanted = undefined;
		// Print mode exits with the reply.
		if (ctx.agent.kind === "sub" || ctx.mode === "print" || ctx.mode === "json" || installing || asking) return;
		if (event.messages.findLast((m) => m.role === "assistant")?.stopReason !== "stop") return;
		const sizes = await fit(ctx);
		if (!sizes || (typed === undefined && !reaches(tokensOf(ctx), sizesNow(sizes, marksNow(ctx)).start))) return;
		ask(ctx, sizes, typed);
	});

	for (const event of ["session_switch", "session_clear", "session_branch", "session_tree"])
		pi.on(event, () => {
			wanted = undefined;
			refused = undefined;
			undo = undefined;
			asking?.stop.abort();
			if (installing) installing.moved = true;
		});

	pi.on("tool_result", async (event: { toolName: string; content: Block[] }, ctx) => {
		if (ctx.agent.id !== agent) return;
		// Held until then, the step ends in the wake: the next request would be written without it.
		await asking?.landed;
		const fits = await fit(ctx);
		if (!fits || !ctx.model || installing || event.toolName === NAME) return;
		const now = marksNow(ctx);
		const tokens = tokensOf(ctx);
		const sizes = sizesNow(fits, now);
		// A frontier call beside this one compacts by itself.
		if (!reaches(tokens, sizes.start) || has(now.branch.findLast((e) => e.message?.role === "assistant"), (b) => b.name === NAME)) return;
		if (tokens >= sizes.ceiling) {
			// A smaller context or another ceiling is a new case.
			if (refused?.ceiling === sizes.ceiling && tokens >= refused.tokens && tokens < refused.tokens + sizes.every) return;
			asking?.stop.abort();
			refused = (await install(ctx)) === undefined ? undefined : { tokens, ceiling: sizes.ceiling };
			return;
		}
		// The side turn already asks for the call.
		if (asking) return;
		const { size, notice } = dueAt(tokens, ctx.model.contextWindow, sizes, now, ctx.agent.kind === "sub", ctx.cwd);
		if (!size && !notice) return;
		pi.appendEntry(SHOWN, { tokens, notice });
		return { ...(size ? { content: [...event.content, { type: "text", text: size }] } : {}), additionalContext: notice };
	});

	pi.on("auto_compaction_start", () => {
		omps = false;
	});
	pi.on("auto_compaction_end", async ({ result }: { result?: unknown }) => {
		if (result === undefined) await goBack();
	});

	// Every compaction omp makes takes its summary from here, but for a method the user named, so none has a model write one.
	pi.on("session_before_compact", async ({ preparation, signal }: { preparation: Preparation; signal: AbortSignal }, ctx) => {
		const own = installing;
		// One started here is ours on any model: a call may have switched to one without the tool.
		if (!own && (omps || !sizesOf(ctx))) return;
		const unread = own?.unread ?? [];
		if (!own) undo = await follow(ctx, unread);
		try {
			const { compaction, shown } = await inTime(signal, (stop) => compactionOf(preparation, own, own ? own.switched === true : undo !== undefined, unread, marksNow(ctx), sizesOf(ctx)?.most, ctx, stop));
			coming = shown;
			return { compaction };
		} catch (error) {
			await goBack();
			// The user stopped it.
			if (signal.aborted) return { cancel: true };
			const problem = messageOf(error);
			if (own) own.problem = problem;
			warn(ctx, problem);
			return { cancel: true };
		} finally {
			own?.built();
		}
	});

	pi.on("session_compact", ({ compactionEntry: entry }: { compactionEntry: { id: string; details?: Partial<Made>; tokensBefore: number; tokensAfter?: number } }, ctx) => {
		const shown = coming;
		coming = undefined;
		if (!shown || entry.details?.by !== KEEP) return;
		undo = undefined;
		unmeasured = true;
		const wake: Wake = { ...shown, compaction: entry.id, before: entry.tokensBefore, after: entry.tokensAfter };
		// omp's own call for this keeps a row of a running turn back until the turn ends.
		ctx.sessionManager.appendCustomMessageEntry?.(ROW, `Handoff compaction: ${k(wake.before)} → ${k(wake.after ?? 0)}`, true, wake, "agent", undefined, true);
	});

	// Read from the branch alone, so every later request gets the same bytes and stays cached.
	pi.on("context", ({ messages: sent }: { messages: Message[] }, ctx) => {
		const prompt = asking?.prompt;
		const side = prompt === undefined ? -1 : sent.findIndex((m, i) => m.role === "developer" && textOf(m.content).includes(SIDE_MARK) && textOf(sent[i + 1]?.content).startsWith(prompt));
		const now = marksNow(ctx);
		const entry = now.branch[now.compaction];
		const made = entry?.details as Made | undefined;
		const wake = made?.by === KEEP;
		if (now.cut) now.cutText ??= shakenText(now.cut, entry, ctx.agent.id);
		const shaken = now.cutText;
		if (side < 0 && shaken === undefined && !wake) return undefined;
		const messages = sent.map((m, i): Message => {
			// omp's text there forbids the call this side turn is for. The message stays: it marks where the cached part ends.
			if (i === side) return { ...m, content: [{ type: "text", text: TEXT.sideTurn }] };
			return wake && shaken !== undefined && m.role === "compactionSummary" ? { ...m, summary: shaken } : m;
		});
		if (!wake && shaken !== undefined) messages.unshift({ role: "user", attribution: "agent", content: [{ type: "text", text: shaken }], timestamp: 0 });
		const wokeAt = messages.find((m) => m.role === "compactionSummary")?.timestamp;
		if (!wake || wokeAt === undefined) return { messages };
		return { messages: messages.flatMap((m) => (m.timestamp !== undefined && m.timestamp > wokeAt ? [m] : withoutOurs(m, made.call, now.notices))) };
	});
}
