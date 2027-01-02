import { expect, test } from "vitest";
import type { Token } from "../plugins/professor/omp/readtext.ts";
import { easier } from "../plugins/professor/omp/replytext.ts";

const text = (raw: string): Token => ({ type: "text", raw, text: raw });
const code = (value: string): Token => ({ type: "codespan", raw: `\`${value}\``, text: value });
const strong = (value: string): Token => ({ type: "strong", raw: `**${value}**`, text: value, tokens: [text(value)] });
const block = (type: string, tokens: Token[], raw = tokens.map((token) => token.raw).join("")): Token => ({ type, raw, tokens });
const lines = { lines: true, bold: false, column: 0 }, bold = { lines: false, bold: true, column: 0 };
const draw = (tokens: Token[], look = lines, streaming = false) =>
	easier(() => tokens)(tokens.map(({ raw }) => raw).join(""), look, streaming);
const long = `It ${"goes on and ".repeat(9)}ends.`;

test("each sentence starts a row, a long one and every third are followed by an empty row", () => {
	expect(draw([block("paragraph", [text("One is. Two is. Three is. Four is.")])])).toBe("One is.\nTwo is.\nThree is.\n\nFour is.");
	expect(draw([block("paragraph", [text(`${long} Then this.`)])])).toBe(`${long}\n\nThen this.`);
});

test("a column breaks a long sentence between words, counting a link by its label and code without its marks", () => {
	const narrow = { ...lines, column: 20 };
	const link: Token = { type: "link", raw: "[the page](https://example.com/a/long/one)", text: "the page", tokens: [text("the page")] };
	expect(draw([block("paragraph", [text("One two three four five six seven. Go.")])], narrow)).toBe("One two three four\nfive six seven.\n\nGo.");
	expect(draw([block("paragraph", [text("See "), link, text(" and go on now.")])], narrow)).toBe(`See ${link.raw} and go\non now.`);
	expect(draw([block("paragraph", [text("Then it runs "), code("a b c d"), text(" here.")])], narrow)).toBe("Then it runs `a b c d`\nhere.");
	expect(draw([block("paragraph", [text("One two three four - five six.")])], narrow)).not.toContain("\n-");
	const list: Token = { type: "list", raw: "- One two three four five six.", items: [{ ...block("list_item", [block("text", [text("One two three four five six.")])]), raw: "" }] };
	expect(draw([list], narrow)).toBe("- One two three four\n  five six.");
});

test("code does not end a sentence, and no empty row tears a bold run apart", () => {
	expect(draw([block("paragraph", [text("Run "), code("a. B c"), text(" now. Then go.")])])).toBe("Run `a. B c` now.\nThen go.");
	expect(draw([block("paragraph", [strong(`${long} Then this.`)])])).toBe(`**${long}\nThen this.**`);
});

test("rows in lists and quotes keep their indent", () => {
	const item = (raw: string, body: string) => ({ ...block("list_item", [block("text", [text(body)])], raw) });
	const list: Token = { type: "list", raw: "", items: [item("", `${long} Two is.`), item("", "Ab is. De is.")] };
	list.raw = `- ${long} Two is.\n- Ab is. De is.`;
	expect(draw([list])).toBe(`- ${long}\n  Two is.\n- Ab is.\n  De is.`);
	expect(draw([block("blockquote", [block("paragraph", [text("Ab is. De is.")])], "> Ab is. De is.")])).toBe("> Ab is.\n> De is.");
});

test("a sentence that would open a list, a heading or a rule at a row's start stays where it is", () => {
	for (const source of ["It is so. 2. Go on.", "It is so. # Go on.", "It is so. - Go on."]) {
		expect(draw([block("paragraph", [text(source)])])).not.toMatch(/\n(?:\d|#|-)/);
	}
});

test("code, tables and a text the lexer does not give back whole stay as written", () => {
	const fence = block("code", [], "```\nOne is. Two is.\n```"), table = block("table", [], "| One is. Two is. |\n|---|");
	expect(draw([fence, table])).toBe(fence.raw + table.raw);
	expect(easier(() => [text("Other.")])("One is. Two is.", lines, false)).toBe("One is. Two is.");
});

test("while a reply grows, nothing behind an open backtick is split", () => {
	const half = [block("paragraph", [text("Ab is. Run `cd it. De is")])];
	expect(draw(half, lines, true)).toBe("Ab is.\nRun `cd it. De is");
	expect(draw(half)).toBe("Ab is.\nRun `cd it.\nDe is");
});

test("bold word starts mark words alone, not paths, code or words already bold", () => {
	const b = (value: string) => `\x1b[1m${value}\x1b[22m`;
	const out = draw([block("paragraph", [text("Reading src/file.ts or "), code("words"), text(" "), strong("loudly")])], bold);
	expect(out.replace(/\x1b\[\d+m/g, "")).toBe("Reading src/file.ts or `words` **loudly**");
	expect(out.startsWith(`\x1b[1mRe`)).toBe(true);
	expect(out).toContain(` src/file.ts ${b("o")}r \`words\` **loudly**`);
});
