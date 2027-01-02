// `/read [file]`: the last reply on a screen of its own, drawn for easy reading: one sentence lit and the rest dimmed,
// the lit one always at the same height, in short parts with what is left of them. Typed, code alone does it: nothing
// reaches a model, and the chat itself stays as it is. readtext.ts makes the sentences and parts.
import { mkdirSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import { readFile } from "node:fs/promises";
import { homedir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { boldLetters, lastReply, readingOf, wordMs, wordText } from "./readtext.ts";
import type { Doc, Token, Word } from "./readtext.ts";
import { change, SWITCHES } from "./reply.ts";
import type { Chat as ReplyChat } from "./reply.ts";

type Paint = (text: string) => string;
type Theme = { fg(tone: string, text: string): string; bold: Paint; italic: Paint; underline: Paint; strikethrough: Paint; inverse: Paint };
type Key = { id: string; text?: string; kind: "press" | "repeat" | "release" };
type Mouse = { row: number; col: number; button: string; action: string };
type Screen = { size(): { rows: number; columns: number } };
type Chat = {
	mode: string;
	sessionManager: { getBranch(): Parameters<typeof lastReply>[0] & ReturnType<ReplyChat["sessionManager"]["getBranch"]>; getCwd(): string };
	ui: {
		notify(text: string, type: "info" | "warning"): void;
		rerenderMessage(timestamp: number): void;
		custom(
			view: (screen: Screen, theme: Theme, keys: unknown, done: (result?: undefined) => void) => unknown,
			options: { overlay: true; fullscreen: true; mouse: "click" },
		): Promise<unknown>;
	};
};
type Api = {
	registerCommand(name: string, command: { description: string; handler(words: string, chat: Chat): Promise<void> }): void;
	logger: { warn(text: string): void };
};
type Styles = Record<"code" | "link" | "strong" | "em" | "quoteBorder" | "bullet" | "rule", Paint> & { heading(depth: number, text: string): string };

/** omp's own modules; none of them is there in a test, so they load with the first `/read`. */
async function omp() {
	const [jsx, reactive, width, lexer, markdown, inline, latex] = await Promise.all([
		import("@oh-my-pi/pi-tui/jsx-runtime"), import("@oh-my-pi/pi-tui/reactive"), import("@oh-my-pi/pi-tui/text/width"),
		import("@oh-my-pi/pi-tui/text/markdown/lexer"), import("@oh-my-pi/pi-tui/text/markdown/index"),
		import("@oh-my-pi/pi-tui/text/markdown/inline"), import("@oh-my-pi/pi-tui/text/latex"),
	]);
	return {
		jsx: jsx.jsx as (type: string, props: object) => unknown,
		signal: reactive.signal as (value: number) => (() => number) & { set(value: number): void },
		visibleWidth: width.visibleWidth as (text: string) => number,
		truncate: width.truncate as (text: string, width: number) => string,
		wrapChars: width.wrapChars as (text: string, width: number) => string[],
		lexMarkdown: lexer.lexMarkdown as (source: string) => Token[],
		renderMarkdown: markdown.renderMarkdown as (source: string, width: number, options: object) => string[],
		markdownStyles: markdown.markdownStyles as (theme: Theme, colorful: boolean) => Styles,
		markdownLook: markdown.markdownLook as () => { colorful: boolean },
		decode: inline.decodeEntities as Paint,
		math: latex.latexToUnicode as Paint,
	};
}
type Omp = Awaited<ReturnType<typeof omp>>;

/** The widest a line of prose gets, and how far down the lit sentence stands. */
const COLUMN = 68, EYE = 0.36;
const SLOWEST = 120, FASTEST = 450, STEP = 10;
const PLACES = 100;
const MAX_BYTES = 4_000_000;

type Kept = { spot: boolean; lines: boolean; bold: boolean; wpm: number; /** The unit last read, per text, the newest last. */ places: [string, number][] };
const keptFile = () => join(process.env.XDG_STATE_HOME || join(homedir(), ".local/state"), "pfm/omp-read.json");

function load(warn: (text: string) => void): Kept {
	const kept: Kept = { spot: true, lines: false, bold: false, wpm: 230, places: [] };
	try {
		const read = JSON.parse(readFileSync(keptFile(), "utf8")) as Partial<Kept>;
		for (const key of ["spot", "lines", "bold"] as const) if (typeof read[key] === "boolean") kept[key] = read[key];
		if (typeof read.wpm === "number") kept.wpm = Math.min(FASTEST, Math.max(SLOWEST, read.wpm));
		if (Array.isArray(read.places)) kept.places = read.places;
	} catch (error) {
		if ((error as NodeJS.ErrnoException).code !== "ENOENT") warn(`professor-read: settings not read: ${error}`);
	}
	return kept;
}

function save(kept: Kept, warn: (text: string) => void): void {
	const file = keptFile();
	try {
		mkdirSync(dirname(file), { recursive: true });
		writeFileSync(`${file}.${process.pid}`, JSON.stringify(kept));
		renameSync(`${file}.${process.pid}`, file);
	} catch (error) {
		warn(`professor-read: settings not kept: ${error}`);
	}
}

type Piece = { unit: number; word: number; runs: Word; col: number; width: number };
type Row = {
	/** The unit the row belongs to for the eye and the mouse; none on an empty row. */
	unit?: number; part: number; block?: number;
	quote?: number; marker?: { col: number; text: string };
	pieces?: Piece[];
	/** A row omp drew. */
	drawn?: string;
	rule?: true;
};
type Page = { rows: Row[]; first: number[]; last: number[] };

/** The whole text as rows: prose at most `column` cells wide, what omp draws at most `wide`. */
function pageOf(doc: Doc, column: number, wide: number, lines: boolean, draw: (raw: string, width: number) => string[], tui: Omp): Page {
	const rows: Row[] = [], first: number[] = [], last: number[] = [];
	for (const [index, block] of doc.blocks.entries()) {
		const { part, quote } = block;
		const empty = () => rows.push({ part });
		if (rows.length && (!block.tight || lines)) empty();
		if (rows.length && block.heading && block.heading < 3) empty();
		if (block.kind === "rule") {
			rows.push({ part, rule: true });
			continue;
		}
		const hang = quote * 2 + block.indent;
		if (block.kind === "raw") {
			first[block.from] = rows.length;
			for (const drawn of draw(block.raw ?? "", Math.max(10, wide - hang))) rows.push({ unit: block.from, part, block: index, quote, drawn: " ".repeat(block.indent) + drawn });
			last[block.from] = rows.length - 1;
			continue;
		}
		const from = hang + (block.marker ? block.marker.length + 1 : 0);
		const room = Math.max(8, column - from);
		let row: Row & { pieces: Piece[] } = { part, block: index, quote, pieces: [], marker: block.marker ? { col: hang, text: block.marker } : undefined };
		let used = 0;
		const next = () => {
			if (row.pieces.length) rows.push(row);
			row = { part, block: index, quote, pieces: [] };
			used = 0;
		};
		for (let unit = block.from; unit < block.to; unit++) {
			const { words, row: own } = doc.units[unit] ?? { words: [], row: false };
			if (used && (own || lines)) {
				next();
				if (lines) empty();
			}
			for (const [word, runs] of words.entries()) {
				const width = tui.visibleWidth(wordText(runs));
				if (used && used + 1 + width > room) next();
				const put = (some: Word, cells: number, gap: number) => {
					row.unit ??= unit;
					row.pieces.push({ unit, word, runs: some, col: from + used + gap, width: cells });
					used += gap + cells;
					first[unit] ??= rows.length;
					last[unit] = rows.length;
				};
				if (width <= room) {
					put(runs, width, used ? 1 : 0);
					continue;
				}
				// Longer than a row: an address, or a script that puts no spaces.
				for (const run of runs) {
					for (const text of tui.wrapChars(run.text, room)) {
						const cells = tui.visibleWidth(text);
						if (used + cells > room) next();
						put([{ ...run, text }], cells, 0);
					}
				}
			}
		}
		next();
	}
	return { rows, first, last };
}

const KEYS: [string, string][] = [
	["↓ or j", "next sentence"], ["↑ or k", "the one before"],
	["space or →", "next part"], ["←", "the part before"],
	["home, end", "start, end"], ["click", "read from that sentence"], ["", ""],
	["p", "auto: moves on by itself"], ["+ and -", "its speed"],
	["s", "light one sentence, or show all alike"], ["l", "every sentence on a line of its own"],
	["b", "bold word starts"], ["", ""],
	["esc or q", "back to the chat"],
];

/** The view: a canvas over the whole screen, painted again whenever `tick` changes. */
function view(doc: Doc, place: string, kept: Kept, tui: Omp, screen: Screen, theme: Theme, warn: (text: string) => void, close: () => void): { node: unknown; end(): void } {
	const { units, parts } = doc;
	const tick = tui.signal(0);
	const styles = tui.markdownStyles(theme, tui.markdownLook().colorful);
	const draw = (raw: string, width: number) => tui.renderMarkdown(raw, width, { theme, hyperlinks: true, codeFrame: true }).map((row) => row.trimEnd());

	const before = kept.places.find(([key]) => key === place)?.[1] ?? 0;
	let at = before > 0 && before < units.length - 1 ? before : 0;
	let word = -1, drift = 0, help = false, said = at ? "Where you left off. Home goes to the start." : "";
	let timer: NodeJS.Timeout | undefined;
	let page: Page | undefined, shape = "", top = 0, body = 0, left = 0;

	const unitAt = (index: number) => units[index] as Doc["units"][number];
	const part = () => unitAt(at).part;
	const repaint = () => tick.set(tick() + 1);
	const stop = () => { clearTimeout(timer); timer = undefined; word = -1; };
	const go = (to: number) => {
		at = Math.max(0, Math.min(units.length - 1, to));
		drift = 0;
		word = -1;
	};
	const play = () => {
		const { words, count } = unitAt(at);
		const beat = words.length
			? wordMs(wordText(words[++word] ?? []), word >= words.length - 1, kept.wpm)
			: Math.max(2_500, count * 60_000 / kept.wpm);
		timer = setTimeout(() => {
			if (word >= words.length - 1) {
				if (at >= units.length - 1) {
					stop();
					said = "That was the last part.";
					return repaint();
				}
				go(at + 1);
			}
			play();
			repaint();
		}, words.length === 1 ? Math.max(500, beat) : beat);
	};

	const moves: Record<string, () => void> = {
		down: () => {
			const rest = page ? (page.last[at] ?? 0) - (top + body - 1) : 0;
			if (rest > 0) drift += Math.min(rest, Math.max(1, body - 3));
			else if (at < units.length - 1) go(at + 1);
			else said = "That was the last part.";
		},
		up: () => {
			if (drift > 0) drift = Math.max(0, drift - Math.max(1, body - 3));
			else if (at || drift) go(at - 1);
			else said = "This is the start.";
		},
		space: () => {
			const next = units.findIndex((unit) => unit.part > part());
			if (next > 0) go(next);
			else said = "That was the last part.";
		},
		left: () => {
			if (part()) go(units.findIndex((unit) => unit.part === part() - 1));
			else if (at) go(0);
			else said = "This is the first part.";
		},
		home: () => go(0),
		end: () => go(units.length - 1),
		s: () => { kept.spot = !kept.spot; said = kept.spot ? "One sentence lit" : "All alike"; },
		l: () => { kept.lines = !kept.lines; said = kept.lines ? "A line for every sentence" : "Sentences run on"; },
		b: () => { kept.bold = !kept.bold; said = kept.bold ? "Bold word starts" : "No bold word starts"; },
		"+": () => { kept.wpm = Math.min(FASTEST, kept.wpm + STEP); said = `${kept.wpm} words a minute`; },
		"-": () => { kept.wpm = Math.max(SLOWEST, kept.wpm - STEP); said = `${kept.wpm} words a minute`; },
		"?": () => { help = true; },
	};
	const SAME: Record<string, string> = {
		j: "down", k: "up", right: "space", "]": "space", pagedown: "space", enter: "space", "[": "left", "shift+space": "left", pageup: "left",
		"=": "+", "_": "-", h: "?",
	};

	const onKey = (key: Key): true => {
		if (key.kind === "release") return true;
		const id = key.id.toLowerCase();
		const typed = key.text?.trim() && !/^(?:ctrl|alt|super)\+/.test(id) ? key.text.toLowerCase() : id;
		const playing = timer !== undefined;
		said = "";
		if (id === "ctrl+c") close();
		else if (help) help = false;
		else if (typed === "q") close();
		else if (id === "escape") playing ? stop() : close();
		else if (typed === "p") {
			if (playing) stop();
			else {
				kept.spot = true;
				drift = 0;
				play();
			}
		} else {
			const was = at;
			moves[SAME[typed] ?? typed]?.();
			if (playing && at !== was) {
				clearTimeout(timer);
				play();
			}
		}
		repaint();
		return true;
	};
	const onMouse = ({ row, col, button, action }: Mouse): boolean => {
		if (action !== "press" || !page) return false;
		if (button === "wheel-down" || button === "wheel-up") {
			const to = Math.max(-body + 1, Math.min(page.rows.length - 1, top + (button === "wheel-down" ? 3 : -3)));
			drift += to - top;
		} else if (button === "left" && !help) {
			const hit = page.rows[top + row - 2];
			if (row < 2 || row >= 2 + body || hit?.unit === undefined) return false;
			const playing = timer !== undefined;
			stop();
			go(hit.pieces?.findLast((piece) => piece.col <= col - left)?.unit ?? hit.unit);
			if (playing) play();
		} else return false;
		repaint();
		return true;
	};

	/** One word in its looks: in colour when lit, in `tone` alone when not. */
	const shown = (runs: Word, tone: string | undefined, heading: number | undefined, quote: boolean): string => {
		let bold = kept.bold && !heading ? boldLetters(wordText(runs)) : 0;
		return runs.map((run) => {
			let text = run.text;
			if (bold > 0 && !run.code && !run.strong) {
				const cut = /^(?:[^\p{L}\p{N}]*[\p{L}\p{N}])/u;
				let start = "";
				for (let match = cut.exec(text); match && bold > 0; match = cut.exec(text)) {
					start += match[0];
					text = text.slice(match[0].length);
					bold--;
				}
				text = theme.bold(start) + text;
			}
			if (quote || run.em) text = theme.italic(text);
			if (run.strike) text = theme.strikethrough(text);
			if (run.strong || heading) text = theme.bold(text);
			if (tone) return theme.fg(tone, text);
			if (heading) return styles.heading(heading, text);
			if (run.code) return styles.code(text);
			if (run.href) {
				const linked = styles.link(theme.underline(text));
				// A control character would end the link's own sequence.
				return /^https?:[^\x00-\x20\x7f]+$/.test(run.href) ? `\x1b]8;;${run.href}\x1b\\${linked}\x1b]8;;\x1b\\` : linked;
			}
			return theme.fg("text", text);
		}).join("");
	};

	const line = (row: Row, column: number): string => {
		const near = row.part === part();
		const resting = near ? "dim" : "border";
		const lit = row.unit !== undefined && (row.pieces ? row.pieces.some(({ unit }) => unit === at) : row.unit === at);
		const bar = lit ? theme.fg("accent", "▌") : " ";
		const margin = `${" ".repeat(left - 2)}${bar} `;
		if (row.rule) return margin + theme.fg("dim", "─".repeat(Math.min(column, 24)));
		if (row.unit === undefined) return "";
		const quoted = styles.quoteBorder("│ ").repeat(row.quote ?? 0);
		if (row.drawn !== undefined) return margin + quoted + (lit || !kept.spot ? row.drawn : theme.fg(resting, Bun.stripANSI(row.drawn)));
		const block = doc.blocks[row.block ?? 0];
		let out = margin + quoted, cells = (row.quote ?? 0) * 2;
		if (row.marker) {
			const text = " ".repeat(row.marker.col - cells) + row.marker.text;
			out += lit || !kept.spot ? styles.bullet(text) : theme.fg(resting, text);
			cells = row.marker.col + row.marker.text.length;
		}
		for (const piece of row.pieces ?? []) {
			const tone = piece.unit === at || !kept.spot ? undefined : resting;
			const text = shown(piece.runs, tone, block?.heading, (row.quote ?? 0) > 0);
			out += " ".repeat(Math.max(0, piece.col - cells)) + (piece.unit === at && piece.word === word ? theme.inverse(text) : text);
			cells = piece.col + piece.width;
		}
		return out;
	};

	/** The parts as a strip: read, this one filling up, still to come. */
	const strip = (column: number): string => {
		const now = part();
		const own = units.filter((unit) => unit.part === now);
		const done = own.slice(0, own.indexOf(unitAt(at)) + 1).reduce((sum, unit) => sum + unit.count, 0) / Math.max(1, parts[now]?.words ?? 1);
		const each = Math.min(12, Math.floor((column + 1) / parts.length) - 1);
		if (each < 2) {
			const full = Math.round(column * (at + 1) / units.length);
			return theme.fg("accent", "━".repeat(full)) + theme.fg("borderMuted", "━".repeat(column - full));
		}
		return parts.map((_, index) => {
			const full = index < now ? each : index > now ? 0 : Math.max(1, Math.round(each * Math.min(1, done)));
			return theme.fg(index < now ? "muted" : "accent", "━".repeat(full)) + theme.fg("borderMuted", "━".repeat(each - full));
		}).join(" ");
	};

	const foot = (width: number): string => {
		const rest = units.slice(at).reduce((sum, unit) => sum + unit.count, 0) / kept.wpm;
		const where = `Part ${part() + 1} of ${parts.length} · ${rest < 1 ? "under a minute" : `about ${Math.round(rest)} min`} left`;
		const auto = timer ? `auto, ${kept.wpm} words a minute · p stops` : "";
		const room = width - tui.visibleWidth(where) - 3;
		const hints = [help ? "any key goes back to the text" : said || auto, "↓ sentence · space part · p auto · ? keys · esc back", "? keys · esc back", "? keys"]
			.find((text, index) => text && (index === 0 || tui.visibleWidth(text) <= room)) ?? "";
		return `${theme.fg("muted", where)}   ${theme.fg(said || auto ? "accent" : "dim", tui.truncate(hints, Math.max(0, room)))}`;
	};

	const paint = (width: number): string[] => {
		tick();
		const height = screen.size().rows;
		left = Math.max(2, Math.floor((width - COLUMN) / 2));
		const column = Math.max(10, Math.min(COLUMN, width - left - 2));
		const wide = Math.max(10, width - left - 1);
		if (!page || shape !== `${width} ${kept.lines}`) {
			page = pageOf(doc, column, wide, kept.lines, draw, tui);
			shape = `${width} ${kept.lines}`;
		}
		body = Math.max(1, height - 4);
		const first = page.first[at] ?? 0, tall = (page.last[at] ?? first) - first + 1;
		// At the eye's height; a taller one moves up until it shows whole, or starts at the top.
		top = first - Math.max(0, Math.min(Math.floor(body * EYE), body - tall)) + drift;
		const indent = " ".repeat(left);
		const rows = [indent + strip(column), ""];
		if (help) rows.push(...KEYS.slice(0, body).map(([key, what]) => `${indent}${theme.fg("accent", key.padEnd(14))}${theme.fg("text", what)}`));
		else for (let index = top; index < top + body; index++) {
			const row = page.rows[index];
			rows.push(row ? line(row, column) : "");
		}
		while (rows.length < height - 1) rows.push("");
		rows.push(indent + foot(width - left - 1));
		return rows.slice(0, height).map((row) => tui.visibleWidth(row) > width ? tui.truncate(row, width) : row);
	};

	return {
		node: tui.jsx("canvas", {
			paint(width: number): string[] {
				try {
					return paint(width);
				} catch (error) {
					stop();
					warn(`professor-read: ${error instanceof Error ? error.stack : error}`);
					return [`/read could not draw this: ${error}`, "esc goes back to the chat"];
				}
			},
			onKey, onMouse, onPaste: () => true,
		}),
		end() {
			stop();
			kept.places = [...kept.places.filter(([key]) => key !== place), [place, at] as [string, number]].slice(-PLACES);
		},
	};
}

/** The file's text without its front matter. */
async function fileText(typed: string, cwd: string): Promise<string> {
	const name = (/^(["'])(.*)\1$/.exec(typed)?.[2] ?? typed).replace(/^@/, "").replace(/^~(?=\/)/, homedir());
	const bytes = await readFile(resolve(cwd, name));
	if (bytes.length > MAX_BYTES || bytes.includes(0)) throw new Error("not a text or markdown file");
	return bytes.toString("utf8").replace(/^\uFEFF?---\r?\n[\s\S]*?\r?\n---\r?\n/, "").replaceAll("\r\n", "\n");
}

async function show(typed: string, chat: Chat, warn: (text: string) => void): Promise<void> {
	const source = typed ? await fileText(typed, chat.sessionManager.getCwd()) : lastReply(chat.sessionManager.getBranch());
	if (source === undefined) return chat.ui.notify("/read: no reply to read yet", "info");
	const tui = await omp();
	const doc = readingOf(tui.lexMarkdown(source.replaceAll("\t", "   ")), {
		decode: tui.decode, math: tui.math,
		shows: (raw) => !/^\s*<!--[\s\S]*-->\s*$/.test(raw),
	});
	if (!doc.units.length) return chat.ui.notify("/read: nothing to read in it", "info");
	const kept = load(warn);
	let end = () => {};
	try {
		await chat.ui.custom((screen, theme, _keys, done) => {
			const made = view(doc, String(Bun.hash(source)), kept, tui, screen, theme, warn, () => done());
			end = made.end;
			return made.node;
		}, { overlay: true, fullscreen: true, mouse: "click" });
	} finally {
		end();
		save(kept, warn);
	}
}

export default function (pi: Api): void {
	pi.registerCommand("read", {
		description: "Read the last reply one sentence at a time, in short parts; a path reads that text or markdown file; on, off, lines or bold changes the look of every reply",
		async handler(words, chat) {
			if (chat.mode !== "tui") return chat.ui.notify("/read needs the terminal screen", "warning");
			const word = SWITCHES.find((each) => each === words.trim());
			if (word) return change(word, chat);
			// Not awaited: omp holds the prompt until a command returns.
			void show(words.trim(), chat, (text) => pi.logger.warn(text))
				.catch((error: Error) => chat.ui.notify(`/read failed: ${error.message}`, "warning"));
		},
	});
}
