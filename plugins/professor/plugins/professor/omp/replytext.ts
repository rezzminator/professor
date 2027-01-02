// The easier look of a reply in the chat (reply.ts), worked out on its markdown: each sentence on a row of its own,
// a narrow column, and bold word starts. Only the spaces between sentences change and only escape codes are added, so no word is lost;
// code, tables, diagrams, links, paths and math stay as written. Nothing here needs omp, so the tests run it alone.
import { boldLetters, sentenceStarts } from "./readtext.ts";
import type { Token } from "./readtext.ts";

/** `column`: how many characters a row may hold when each sentence has its own; 0 leaves that to the pane. */
export type Look = { lines: boolean; bold: boolean; column: number };
type Lex = (source: string) => Token[];
type Edit = { from: number; to: number; text: string };
/** The characters of some prose, each with its place in the markdown, whether it may turn bold, whether no mark is open around it, and how wide omp draws it. */
type Shown = { text: string; at: number[]; wide: number[]; plain: boolean[]; free: boolean[] };

/** Stands for a character that is not prose: code, a link, a path. */
const OPAQUE = "\uE000";
const BOLD = "\x1b[1m", UNBOLD = "\x1b[22m";
/** An empty row follows a sentence wider than the column, or than this without one, and every third sentence. */
const LONG = 100, CLOSE = 3;
/** What stands before the text on its line: quotes, list markers, a task's box. */
const PREFIX = /^((?:\s*(?:>|[-*+](?=\s)|\d{1,9}[.)](?=\s)))*\s*)(?:\[[ xX]\]\s+)?$/;
/** At a row's start this would be markdown of its own: a list, a heading, a quote, a fence, a rule, a table, html, math, an address. */
const BLOCK = /^(?:[-+*](?:\s|$)|\d{1,9}[.)](?:\s|$)|#{1,6}(?:\s|$)|[>|<$\\]|\[[^\]]+\]:|:::|```|~~~|([-*_─━═=–—])[ \t]*(?:\1[ \t]*)*(?:\s|$))/;
/** A word of letters alone, with the marks around it; a name with a dot, a slash or a digit in it is none. */
const WORD = /(?<![^\s])(["'“‘«([]*)((?:\p{Lu}|\p{Ll})(?:\p{Lu}|\p{Ll}|\p{M}|['’-](?=\p{L}))*)["'”’»)\].,;:!?…]*(?![^\s—–])/gu;

const rawOf = (tokens: Token[]): string => tokens.map((token) => token.raw).join("");

function read(tokens: Token[], from: number, plain: boolean, free: boolean, shown: Shown): void {
	let at = from;
	const put = (text: string, bold: boolean, width = text.length) => {
		for (let i = 0; i < text.length; i++) { shown.at.push(at + i); shown.wide.push(i < width ? 1 : 0); shown.plain.push(bold); shown.free.push(free); }
		shown.text += text;
	};
	for (const token of tokens) {
		const { raw } = token;
		const within = token.tokens && token.type !== "link" ? rawOf(token.tokens) : "";
		const inner = within ? raw.indexOf(within) : -1;
		if (inner >= 0) read(token.tokens ?? [], at + inner, plain && token.type !== "strong", free && token.type === "text", shown);
		else if (token.type === "br" || (token.type === "text" && token.text === raw)) put(raw, plain);
		else if (token.type !== "ansi") {
			// A link's label may end the sentence.
			const mark = token.type === "link" ? /[.!?…]$/.exec(token.text ?? "")?.[0] ?? OPAQUE : OPAQUE;
			// Of a link only its label is drawn, of code not its backticks.
			put(OPAQUE.repeat(raw.length - 1) + mark, false, token.text?.length);
		}
		at += raw.length;
	}
}

/** The edits to one paragraph, in places of its own markdown; `airy` lets empty rows in, and a break's text is bare line ends. */
function editsOf(tokens: Token[], look: Look, plain: boolean, airy: boolean, growing: boolean): Edit[] {
	const shown: Shown = { text: "", at: [], wide: [], plain: [], free: [] };
	read(tokens, 0, plain, true, shown);
	const edits: Edit[] = [];
	const source = rawOf(tokens);
	// Behind a backtick that nothing closes yet, the text may still turn out to be code.
	const open = growing ? shown.text.indexOf("`") : -1;
	if (look.lines) {
		const widthOf = (from: number, to: number) => {
			let width = 0;
			for (let i = from; i < to; i++) width += shown.wide[i] ?? 0;
			return width;
		};
		/** The space before `start`, when a row may begin there. */
		const spaceAt = (start: number): { gap: number; from: number; to: number } | undefined => {
			let gap = start;
			while (gap > 0 && /\s/.test(shown.text[gap - 1] ?? "")) gap--;
			const from = shown.at[gap], last = shown.at[start - 1];
			if (gap === start || from === undefined || last === undefined) return undefined;
			if (/\S|\n/.test(source.slice(from, last + 1)) || BLOCK.test(source.slice(last + 1))) return undefined;
			return { gap, from, to: last + 1 };
		};
		const rows = new Set<number>();
		let before = 0, close = 0;
		for (const start of sentenceStarts(shown.text)) {
			const long = widthOf(before, start) > (look.column || LONG);
			before = start;
			close++;
			if (open >= 0 && start > open) break;
			const space = spaceAt(start);
			if (!space) continue;
			const air = airy && (long || close >= CLOSE) && shown.free[space.gap] && shown.free[start];
			if (air) close = 0;
			rows.add(start);
			edits.push({ from: space.from, to: space.to, text: air ? "\n\n" : "\n" });
		}
		if (look.column) {
			let used = 0, end = 0;
			for (const { 0: word, index } of shown.text.matchAll(/\S+/g)) {
				if (open >= 0 && index > open) break;
				const width = widthOf(index, index + word.length), gap = widthOf(end, index);
				if (rows.has(index) || shown.text.slice(end, index).includes("\n")) used = width;
				else {
					const space = used + gap + width > look.column ? spaceAt(index) : undefined;
					if (space) edits.push({ from: space.from, to: space.to, text: "\n" });
					used = space ? width : used + gap + width;
				}
				end = index + word.length;
			}
		}
	}
	if (look.bold && plain) {
		for (const match of shown.text.matchAll(WORD)) {
			const first = match.index + (match[1] ?? "").length;
			const word = match[2] ?? "";
			if (!shown.plain.slice(first, first + word.length).every(Boolean)) continue;
			let end = 0;
			for (let left = boldLetters(word); left > 0; end++) if (/\p{L}/u.test(word[end] ?? "")) left--;
			const from = shown.at[first], to = shown.at[first + end - 1];
			if (from === undefined || to === undefined || to - from !== end - 1) continue;
			edits.push({ from, to: from, text: BOLD }, { from: to + 1, to: to + 1, text: UNBOLD });
		}
	}
	return edits.sort((a, b) => a.from - b.from);
}

/** One block of the reply, rewritten; as written when its text is not found line by line. */
function block(token: Token, look: Look, growing: boolean): string {
	const source = token.raw;
	const lines = source.split("\n");
	const offsets: number[] = [];
	for (let i = 0, at = 0; i < lines.length; at += (lines[i] ?? "").length + 1, i++) offsets.push(at);
	const edits: Edit[] = [];
	let line = 0;

	/** Where the next line that holds `text` begins it, and what a new row below it starts with. */
	const find = (text: string, prose: boolean): { at: number; prefix: string } | undefined => {
		for (; line < lines.length; line++) {
			const row = (lines[line] ?? "").trimEnd();
			if (!row.endsWith(text)) continue;
			const before = row.slice(0, row.length - text.length);
			const prefix = PREFIX.exec(before);
			if (prose ? !prefix : false) continue;
			const at = (offsets[line++] ?? 0) + before.length;
			return { at, prefix: (prefix?.[1] ?? "").replace(/[^>\s]/g, " ") };
		}
		return undefined;
	};
	const prose = (tokens: Token[], plain: boolean, airy: boolean): boolean => {
		const text = rawOf(tokens);
		const own = editsOf(tokens, look, plain, airy, growing);
		let from = 0;
		for (const row of text.split("\n")) {
			const start = from + row.length - row.trimStart().length;
			if (row.trim()) {
				const place = find(row.trim(), true);
				if (!place) return false;
				for (const edit of own) {
					if (edit.from < start || edit.from > from + row.length) continue;
					edits.push({
						from: place.at + edit.from - start, to: place.at + edit.to - start,
						text: edit.text[0] === "\n" ? edit.text + place.prefix : edit.text,
					});
				}
			}
			from += row.length + 1;
		}
		return true;
	};
	const walk = (tokens: Token[], plain: boolean): boolean => tokens.every((each) => {
		switch (each.type) {
			case "paragraph": case "text": return prose((each.tokens ?? [each]).filter(({ type }) => type !== "checkbox"), plain, each === token);
			case "list": return (each.items ?? []).every((item) => walk(item.tokens ?? [], plain));
			// Their text has a colour of its own, which bold letters would lose.
			case "blockquote": case "directive": return walk(each.tokens ?? [], false);
			case "space": case "def": case "checkbox": return true;
			// Passed over line by line, so that the same words further down are not taken for these.
			default: return each.raw.split("\n").every((row) => !row.trim() || find(row.trim(), false) !== undefined);
		}
	});
	if (!["paragraph", "text", "list", "blockquote", "directive"].includes(token.type) || !walk([token], true)) return source;
	let out = "", at = 0;
	for (const edit of edits) {
		out += source.slice(at, edit.from) + edit.text;
		at = edit.to;
	}
	return out + source.slice(at);
}

/** Rewrites replies; what it made of a block is kept, since a growing reply comes again with every drawn step. */
export function easier(lex: Lex): (source: string, look: Look, streaming: boolean) => string {
	const made = new Map<string, string>();
	return (written, look, streaming) => {
		if (!look.lines && !look.bold) return written;
		const source = written.replace(/\r\n?/g, "\n");
		const tokens = lex(source);
		if (rawOf(tokens) !== source) return written;
		return tokens.map((token, index) => {
			const growing = streaming && index === tokens.length - 1;
			if (growing) return block(token, look, true);
			const key = `${Number(look.lines)}${Number(look.bold)}${look.column} ${token.raw}`;
			let text = made.get(key);
			if (text === undefined) {
				text = block(token, look, false);
				if (made.size >= 500) made.clear();
				// A `[name]` turns into a link once its address is there, further down.
				if (!token.raw.includes("[")) made.set(key, text);
			}
			return text;
		}).join("");
	};
}
