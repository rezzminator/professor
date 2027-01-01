import { expect, test } from "vitest";
import { boldLetters, lastReply, readingOf, sentenceStarts, sentencesOf, wordMs, wordText } from "../plugins/professor/omp/readtext.ts";
import type { Helpers, Sentence, Token } from "../plugins/professor/omp/readtext.ts";

const helpers: Helpers = { decode: (text) => text.replaceAll("&amp;", "&"), math: (text) => text, shows: (raw) => !raw.startsWith("<!--") };
const text = (value: string): Token => ({ type: "text", raw: value, text: value });
const code = (value: string): Token => ({ type: "codespan", raw: `\`${value}\``, text: value });
const wrap = (type: string, value: string, more: Partial<Token> = {}): Token => ({ type, raw: value, text: value, tokens: [text(value)], ...more });
const paragraph = (...tokens: Token[]): Token => ({ type: "paragraph", raw: tokens.map((token) => token.raw).join(""), tokens });
const said = (sentences: Pick<Sentence, "words">[]) => sentences.map(({ words }) => words.map(wordText).join(" "));
const split = (value: string) => {
	const starts = [0, ...sentenceStarts(value), value.length];
	return starts.slice(1).map((end, index) => value.slice(starts[index], end).trim());
};
const filler = (count: number, word = "word") => `${Array(count).fill(word).join(" ")}.`;

test.each([
	["It works. npm did it. omp too.", ["It works.", "npm did it.", "omp too."]],
	["Use tools, e.g. Herdr, i.e. Panes. Then go.", ["Use tools, e.g. Herdr, i.e. Panes.", "Then go."]],
	["Dr. Who met J. K. Rowling in the U.S. Army. Fine.", ["Dr. Who met J. K. Rowling in the U.S. Army.", "Fine."]],
	["It took 3.5 s at v1.2.3. See file.ts:42 now! Why? Because.", ["It took 3.5 s at v1.2.3.", "See file.ts:42 now!", "Why?", "Because."]],
	["Apples, pears etc. are fruit. Apples etc. They rot.", ["Apples, pears etc. are fruit.", "Apples etc.", "They rot."]],
	["Well... maybe so. Well… Maybe.", ["Well... maybe so.", "Well…", "Maybe."]],
	['"Is it?" he asked. (It was.) Good.', ['"Is it?" he asked.', "(It was.)", "Good."]],
	["See No. 5 first. I said no. 5 came.", ["See No. 5 first.", "I said no. 5 came."]],
	["1. Open it. So do I. Then close.", ["1. Open it.", "So do I.", "Then close."]],
	["これは本です。とても良い！はい", ["これは本です。", "とても良い！", "はい"]],
	["No end", ["No end"]],
])("splits %s", (value, sentences) => {
	expect(split(value)).toEqual(sentences);
});

test("code never ends a sentence inside, a link may end one, and a word keeps the looks of its runs", () => {
	const sentences = sentencesOf([
		text("Run "), code("a. B! c"), text(". Read "), wrap("link", "Node.js v. Bun.", { href: "https://x.test" }), text(" Then "), wrap("strong", "stop"), text(", &amp; go."),
	], helpers);
	expect(said(sentences)).toEqual(["Run a. B! c.", "Read Node.js v. Bun.", "Then stop, & go."]);
	expect(sentences[2]?.words[1]).toEqual([{ strong: true, text: "stop" }, { text: "," }]);
	expect(sentences[1]?.words[1]?.[0]).toEqual({ href: "https://x.test", text: "Node.js" });
});

test("no control character reaches the screen", () => {
	expect(said(sentencesOf([text("a\x1b[2Jb\x07")], helpers))).toEqual(["a[2Jb"]);
});

test("a line's end starts a row, unless the lines were wrapped by hand", () => {
	const short = "Name: one\nPlace: two";
	expect(sentencesOf([text(short)], helpers, short).map(({ row }) => row)).toEqual([false, true]);
	const wrapped = `${"word ".repeat(13)}and\nthe rest of it.`;
	expect(sentencesOf([text(wrapped)], helpers, wrapped)).toHaveLength(1);
	const long = `${"word ".repeat(30)}and\nthe rest of it.`;
	expect(sentencesOf([text(long)], helpers, long)).toHaveLength(2);
	expect(said(sentencesOf([text("one"), { type: "br", raw: "  \n" }, text("two")], helpers))).toEqual(["one", "two"]);
});

test("lists hang, quotes nest, and code, tables and unseen comments stay out of the sentences", () => {
	const item = (...tokens: Token[]): Token => ({ type: "list_item", raw: "", tokens });
	const doc = readingOf([
		{ type: "list", raw: "", ordered: true, start: 9, loose: false, items: [
			item(text("One. Two."), { type: "list", raw: "", ordered: false, items: [item(text("In"))] }),
			{ ...item({ type: "checkbox", raw: "" }, text("Done")), task: true, checked: true },
		] },
		{ type: "blockquote", raw: "", tokens: [paragraph(text("Said."))] },
		{ type: "code", raw: "```ts\na. b. c.\n```", text: "a. b. c." },
		{ type: "html", raw: "<!-- x -->" },
		{ type: "space", raw: "\n\n" },
		{ type: "table", raw: "| a |\n|---|\n| b. C. |" },
	], helpers);
	expect(doc.blocks.map(({ kind, marker, indent, quote, tight, from, to }) => [kind, marker, indent, quote, tight, to - from])).toEqual([
		["prose", " 9.", 0, 0, false, 2],
		["prose", "•", 4, 0, true, 1],
		["prose", "☑", 0, 0, true, 1],
		["prose", undefined, 0, 1, false, 1],
		["raw", undefined, 0, 0, false, 1],
		["raw", undefined, 0, 0, false, 1],
	]);
	expect(doc.units.map(({ block }) => block)).toEqual([0, 0, 1, 2, 3, 4, 5]);
});

test("parts open at a heading once long enough, before growing too long, and never right after a heading", () => {
	const doc = readingOf([
		wrap("heading", "Title", { depth: 1 }), wrap("heading", "Small", { depth: 2 }), paragraph(text(filler(70))),
		wrap("heading", "Second", { depth: 2 }), paragraph(text(filler(199))),
		paragraph(text(filler(70))), paragraph(text(filler(180))), { type: "hr", raw: "---" },
	], helpers);
	expect(doc.blocks.map(({ part }) => part)).toEqual([0, 0, 0, 1, 1, 2, 3, 3]);
	expect(doc.parts.reduce((sum, part) => sum + part.words, 0)).toBe(doc.words);
	expect(new Set(doc.units.map(({ part }) => part)).size).toBe(doc.parts.length);
});

test("an empty text has no units and no parts", () => {
	expect(readingOf([{ type: "space", raw: "\n" }, { type: "hr", raw: "---" }], helpers)).toMatchObject({ units: [], parts: [], words: 0 });
});

test("Auto stays longer on a long word, a comma and a sentence's end", () => {
	expect(wordMs("go", false, 230)).toBeLessThan(wordMs("going", false, 230));
	expect(wordMs("going", false, 230)).toBeLessThan(wordMs("going,", false, 230));
	expect(wordMs("going,", false, 230)).toBeLessThan(wordMs("going.", true, 230));
	expect(wordMs("going", false, 460)).toBeCloseTo(wordMs("going", false, 230) / 2);
});

test("bold word starts take a letter of a short word, under half of a longer one, none of a sign", () => {
	expect(["—", "a", "the", "word", "reading,"].map(boldLetters)).toEqual([0, 1, 1, 2, 3]);
});

test("the reply read is the newest that ended its turn, not what was said between tool calls", () => {
	const reply = (...content: object[]) => ({ type: "message", message: { role: "assistant", content } });
	const words = (value: string) => ({ type: "text", text: value });
	const call = { type: "toolCall" };
	expect(lastReply([reply(words("old")), reply(words("a"), call, words("b")), reply(words("c"), call), { type: "message", message: { role: "user", content: "hm" } }])).toBe("old");
	expect(lastReply([reply(words("a"), words("b"), call), reply(call)])).toBe("a\n\nb");
	expect(lastReply([{ type: "custom" }, reply(words(" "))])).toBeUndefined();
});
