// What `/read` (read.ts) shows, worked out from omp's markdown tokens: sentences to light one at a time, and short
// parts to rest between. Nothing here draws or needs omp, so the tests run it alone.

/** A markdown token as omp's lexer gives it; each kind carries some of these. */
export type Token = {
	type: string; raw: string; text?: string; tokens?: Token[]; depth?: number; href?: string;
	ordered?: boolean; start?: number | ""; loose?: boolean; items?: Token[]; task?: boolean; checked?: boolean; code?: boolean;
};
export type Style = { strong?: true; em?: true; strike?: true; code?: true; href?: string };
export type Run = Style & { text: string };
/** What stands between two spaces, in its looks: `**bold**,` is one word of two runs. */
export type Word = Run[];
export type Sentence = { words: Word[]; /** Starts a row of its own: the text broke the line here. */ row: boolean };
export type Unit = { block: number; part: number; words: Word[]; row: boolean; count: number };
export type Block = {
	kind: "prose" | "raw" | "rule";
	part: number;
	/** Cells the block stands in from the left: the lists it is inside of. */
	indent: number;
	quote: number;
	/** No empty row above: an item of a close list. */
	tight: boolean;
	marker?: string;
	heading?: number;
	/** The markdown omp draws as it is: code, a table, a diagram. */
	raw?: string;
	/** Its units in `Doc.units`, the end not included. */
	from: number; to: number;
};
export type Doc = { blocks: Block[]; units: Unit[]; parts: { from: number; words: number }[]; words: number };
/** omp's own helpers, handed in; `shows` tells whether omp draws anything for a block. */
export type Helpers = { decode(text: string): string; math(text: string): string; shows(raw: string): boolean };

/** A part ends at a heading, a rule or a label once it holds this many words, */
const PART_FROM = 60;
/** and at any block that would take it past this many: about a minute of reading. */
const PART_TO = 200;
/** Lines of a file wrapped by hand are at least this long and at most that long. */
const WRAPPED_FROM = 45, WRAPPED_TO = 100;
/** Stands for a character of code in the text the splitter looks at. */
const OPAQUE = "\uE000";

const NEVER_LAST = new Set(("e.g i.e vs dr mr mrs ms prof st cf approx inc ltd jr sr fig figs eq sec ch vol ed eds al resp incl excl "
	+ "viz dept est min max bzw z.b d.h usw").split(" "));
const BEFORE_NUMBER = new Set("no nr p pp ca fig art".split(" "));

const words = (text: string): number => text.match(/[\p{L}\p{N}]+(?:['’.:/_-][\p{L}\p{N}]+)*/gu)?.length ?? 0;
export const wordText = (word: Word): string => word.map((run) => run.text).join("");

/** Whether the mark at the end of `before` ends a sentence that `next` follows. */
function ends(before: string, mark: string, closer: string, next: string): boolean {
	const lower = /^\p{Ll}/u.test(next);
	if (closer && lower) return false;
	if ((mark.includes("…") || mark.length > 1) && !/[!?]/.test(mark)) return !lower;
	if (mark !== ".") return true;
	const last = /\S*$/.exec(before)?.[0].replace(/^[("'“‘[*]+/, "") ?? "";
	const plain = last.toLowerCase();
	if (/^\d+$/.test(last) && before.trim() === last) return false;
	if (BEFORE_NUMBER.has(plain) && /^\d/.test(next)) return false;
	if (plain === "etc") return !lower;
	if (NEVER_LAST.has(plain)) return false;
	return !(last !== "I" && /^(?:\p{Lu}\.)*\p{Lu}$/u.test(last) && /^\p{Lu}/u.test(next));
}

/** Where each sentence of `text` after the first begins. */
export function sentenceStarts(text: string): number[] {
	const starts: number[] = [];
	let from = 0;
	for (const match of text.matchAll(/([.!?…]+)(["'”’»)\]]*)\s+|[。！？]+[”』」）]*\s*/g)) {
		const next = match.index + match[0].length;
		if (next >= text.length) break;
		if (match[1] && !ends(text.slice(from, match.index), match[1], match[2] ?? "", text.slice(next))) continue;
		starts.push(next);
		from = next;
	}
	return starts;
}

/** The inline tokens as runs, a line's end as "\n". */
function runsOf(tokens: Token[], helpers: Helpers, style: Style = {}): Run[] {
	const out: Run[] = [];
	const put = (text: string, more?: Style) => {
		// A control character would reach the terminal as a command.
		const clean = text.replace(/[\x00-\x08\x0b-\x1f\x7f-\x9f]/g, "");
		if (clean) out.push({ ...style, ...more, text: clean });
	};
	for (const token of tokens) {
		const inner = (more: Style) => out.push(...runsOf(token.tokens ?? [{ type: "text", raw: token.raw, text: token.text }], helpers, { ...style, ...more }));
		switch (token.type) {
			case "strong": inner({ strong: true }); break;
			case "em": inner({ em: true }); break;
			case "del": inner({ strike: true }); break;
			case "link": inner({ href: token.href }); break;
			case "codespan": put(helpers.decode(token.text ?? "").replace(/\s+/g, " "), { code: true }); break;
			case "location": put(token.text ?? token.raw, { code: true }); break;
			case "math": put(helpers.math(token.text ?? "").replace(/\s+/g, " "), { code: true }); break;
			case "br": out.push({ text: "\n\n" }); break;
			case "html": if (/^<br\b/i.test(token.raw)) out.push({ text: "\n\n" }); break;
			case "checkbox": case "ansi": case "tag": break;
			default:
				if (token.tokens) inner({});
				else put(helpers.decode(token.text ?? token.raw));
		}
	}
	return out;
}

/** One line of text as sentences, each run keeping its looks. */
function splitLine(runs: Run[]): Sentence[] {
	const shown = runs.map((run) => run.code ? OPAQUE.repeat(run.text.length)
		// A link's own full stops are its name's; the last one may end the sentence.
		: run.href ? run.text.replace(/[.!?…](?=.)/g, OPAQUE) : run.text).join("");
	const starts = new Set(sentenceStarts(shown));
	const sentences: Sentence[] = [];
	let sentence: Word[] = [], word: Word = [], at = 0;
	const closeWord = () => { if (word.length) sentence.push(word); word = []; };
	const closeSentence = () => { closeWord(); if (sentence.length) sentences.push({ words: sentence, row: false }); sentence = []; };
	for (const run of runs) {
		let text = "";
		const keep = () => { if (text) word.push({ ...run, text }); text = ""; };
		for (let i = 0; i < run.text.length; i++, at++) {
			if (starts.has(at)) { keep(); closeSentence(); }
			const char = run.text[i] ?? "";
			if (/\s/.test(char) && char !== "\u00a0") { keep(); closeWord(); }
			else text += char;
		}
		keep();
	}
	closeSentence();
	return sentences;
}

/** A paragraph as sentences. A line's end starts a new row, unless the lines were wrapped by hand. */
export function sentencesOf(tokens: Token[], helpers: Helpers, raw = ""): Sentence[] {
	const wrapped = Math.max(...raw.split("\n").map((line) => line.length)) <= WRAPPED_TO;
	const lines: Run[][] = [[]];
	let length = 0;
	for (const run of runsOf(tokens, helpers)) {
		const pieces = run.text.split(/(\n+)/);
		for (const piece of pieces) {
			if (!piece) continue;
			if (piece[0] !== "\n") {
				lines.at(-1)?.push({ ...run, text: piece });
				length += piece.length;
			} else if (piece.length === 1 && wrapped && length >= WRAPPED_FROM) {
				lines.at(-1)?.push({ text: " " });
				length = 0;
			} else {
				lines.push([]);
				length = 0;
			}
		}
	}
	return lines.flatMap((line, row) => splitLine(line).map((sentence, index) => ({ ...sentence, row: row > 0 && index === 0 })));
}

/** omp's markdown tokens as sentences in parts. */
export function readingOf(tokens: Token[], helpers: Helpers): Doc {
	const blocks: Block[] = [];
	const units: Unit[] = [];
	type Place = { indent: number; quote: number; tight: boolean; marker?: string };

	const add = (kind: Block["kind"], place: Place, more: { heading?: number; raw?: string }, sentences: Sentence[]) => {
		const from = units.length;
		for (const { words: list, row } of sentences) {
			units.push({ block: blocks.length, part: 0, words: list, row, count: words(list.map(wordText).join(" ")) });
		}
		if (kind === "raw") units.push({ block: blocks.length, part: 0, words: [], row: false, count: words(more.raw ?? "") });
		blocks.push({ kind, part: 0, ...place, ...more, from, to: units.length });
	};

	const walk = (list: Token[], outer: Place) => {
		let place = outer;
		for (const token of list) {
			const before = blocks.length;
			switch (token.type) {
				case "space": case "def": case "checkbox": break;
				case "hr": add("rule", place, {}, []); break;
				case "heading": {
					const sentences = sentencesOf(token.tokens ?? [], helpers);
					const all = sentences.flatMap((sentence) => sentence.words);
					if (all.length) add("prose", place, { heading: token.depth ?? 1 }, [{ words: all, row: false }]);
					break;
				}
				case "paragraph": case "text": {
					const sentences = sentencesOf(token.tokens ?? [token], helpers, token.raw);
					if (sentences.length) add("prose", place, {}, sentences);
					break;
				}
				case "blockquote": walk(token.tokens ?? [], { ...place, quote: place.quote + 1 }); break;
				case "list": {
					let number = typeof token.start === "number" ? token.start : 1;
					const last = `${number + (token.items?.length ?? 1) - 1}.`.length;
					for (const [index, item] of (token.items ?? []).entries()) {
						const bullet = token.ordered ? `${number++}.`.padStart(last) : "•";
						const marker = item.task ? (item.checked ? "☑" : "☐") : bullet;
						walk(item.tokens ?? [], {
							indent: place.indent, quote: place.quote, marker,
							tight: index ? !token.loose : place.tight,
						});
					}
					break;
				}
				default: if (token.raw.trim() && helpers.shows(token.raw)) add("raw", place, { raw: token.raw }, []);
			}
			// The marker stands on an item's first block; what follows in the item hangs under its text.
			if (place.marker && blocks.length > before) {
				place = { indent: place.indent + place.marker.length + 1, quote: place.quote, tight: list.some(({ type }) => type === "text") };
			} else if (place.tight && blocks.length > before) place = { ...place, tight: false };
		}
	};
	walk(tokens, { indent: 0, quote: 0, tight: false });

	const parts: Doc["parts"] = [];
	let count = 0, leads = false;
	for (const block of blocks) {
		const own = units.slice(block.from, block.to);
		const size = own.reduce((sum, unit) => sum + unit.count, 0);
		const label = block.heading !== undefined || (block.kind === "prose" && !block.marker && !block.indent
			&& own.length === 1 && size <= 12 && own[0]?.words.every((word) => word.every((run) => run.strong)) === true);
		const opens = !parts.length || (!leads && ((count >= PART_FROM && (label || block.kind === "rule"))
			|| (count >= PART_FROM && count + size > PART_TO)));
		// A rule at the very end opens nothing.
		if (opens && (size || block.from < units.length)) {
			parts.push({ from: block.from, words: 0 });
			count = 0;
		}
		count += size;
		block.part = Math.max(0, parts.length - 1);
		const part = parts.at(-1);
		if (part) part.words += size;
		for (const unit of own) unit.part = block.part;
		const ending = own.at(-1)?.words.at(-1);
		leads = block.kind === "rule" ? leads : label || (ending !== undefined && wordText(ending).endsWith(":"));
	}
	return { blocks, units, parts, words: units.reduce((sum, unit) => sum + unit.count, 0) };
}

/** How long Auto stays on a word: longer words and a pause in the sentence take longer. */
export function wordMs(word: string, last: boolean, perMinute: number): number {
	const letters = Math.min(word.match(/[\p{L}\p{N}]/gu)?.length ?? 0, 12);
	const pause = last ? 0.9 : /(?:[,;:]|--|—)$/.test(word) ? 0.45 : 0;
	return ((0.72 + 0.06 * letters) * 0.93 + pause) * (60_000 / perMinute);
}

/** How many letters at a word's start are drawn bold. */
export function boldLetters(word: string): number {
	const letters = word.match(/[\p{L}\p{N}]/gu)?.length ?? 0;
	return letters <= 3 ? Math.min(letters, 1) : Math.ceil(letters * 0.42);
}

type Entry = { type: string; message?: { role?: string; content?: unknown } };

/** The newest reply that ended its turn, else the newest text a model wrote. */
export function lastReply(branch: Entry[]): string | undefined {
	let between: string | undefined;
	for (const { type, message } of branch.toReversed()) {
		if (type !== "message" || message?.role !== "assistant" || !Array.isArray(message.content)) continue;
		const blocks = message.content as { type: string; text?: string }[];
		const text = blocks.flatMap((block) => block.type === "text" && block.text?.trim() ? [block.text] : []).join("\n\n");
		if (!text) continue;
		if (!blocks.some((block) => block.type === "toolCall")) return text;
		between ??= text;
	}
	return between;
}
