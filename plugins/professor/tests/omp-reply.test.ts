import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { Api, Chat } from "../plugins/professor/omp/reply.ts";

vi.mock("@oh-my-pi/pi-tui/text/markdown/lexer", () => ({
	lexMarkdown: (raw: string) => [{ type: "paragraph", raw, tokens: [{ type: "text", raw, text: raw }] }],
}));

type Started = Chat & { agent: { kind: string } };
let state = "";
beforeEach(() => { vi.stubEnv("XDG_STATE_HOME", state = mkdtempSync(join(tmpdir(), "omp-reply-"))); });
afterEach(() => {
	vi.unstubAllEnvs();
	vi.resetModules();
	rmSync(state, { recursive: true });
});

async function start(width = () => 0) {
	vi.resetModules();
	const { default: reply, change } = await import("../plugins/professor/omp/reply.ts");
	const renderers: Parameters<Api["registerAssistantTextRenderer"]>[0][] = [];
	const warn = vi.fn<(text: string) => void>(), notify = vi.fn<(text: string) => void>(), rerenderMessage = vi.fn<(timestamp: number) => void>();
	const events = new Map<string, (event: unknown, chat: Started) => void>();
	await reply({ registerAssistantTextRenderer: (draw) => { renderers.push(draw); }, on: (event, run) => { events.set(event, run); }, logger: { warn } }, width);
	const chat: Started = {
		agent: { kind: "main" },
		sessionManager: { getBranch: () => [{ type: "message", message: { role: "user", timestamp: 1 } }, { type: "message", message: { role: "assistant", timestamp: 2 } }] },
		ui: { notify, rerenderMessage },
	};
	return { fire: (event: string) => events.get(event)?.({}, chat), renderers, warn, notify, rerenderMessage, change: (word: Parameters<typeof change>[0]) => change(word, chat) };
}
const said = { text: "One is. Two is.", streaming: false };

test("the look is on at first; off draws the chat's replies again as written and holds for the next chat, which registers nothing", async () => {
	const first = await start();
	expect(first.renderers.map((draw) => draw(said))).toEqual(["One is.\nTwo is."]);
	first.change("off");
	expect(first.renderers[0]?.(said)).toBeUndefined();
	expect(first.rerenderMessage.mock.calls).toEqual([[2]]);
	const second = await start();
	expect(second.renderers).toEqual([]);
	second.change("on");
	second.change("on");
	expect(second.renderers.map((draw) => draw(said))).toEqual(["One is.\nTwo is."]);
	expect(second.warn).not.toHaveBeenCalled();
});

test("on, after both parts were switched off, brings the rows back", async () => {
	const { renderers, change, notify } = await start();
	change("lines");
	expect(renderers[0]?.(said)).toBe(said.text);
	expect(notify).toHaveBeenLastCalledWith(expect.stringContaining("as omp draws them"), "info");
	change("on");
	expect(renderers[0]?.(said)).toBe("One is.\nTwo is.");
	expect(JSON.parse(readFileSync(join(state, "pfm/omp-replies.json"), "utf8"))).toEqual({ on: true, lines: true, bold: false });
});

test("a wide pane gets the narrow column, and a change of width draws the replies again until the chat ends", async () => {
	let columns = 250;
	const width = (now: number) => {
		columns = now;
		process.emit("SIGWINCH", "SIGWINCH");
	};
	const { renderers, fire, rerenderMessage } = await start(() => columns);
	fire("session_start");
	const long = { text: `It ${"goes on and ".repeat(9)}ends.`, streaming: false };
	expect(Math.max(...(renderers[0]?.(long) ?? "").split("\n").map((row) => row.length))).toBeLessThanOrEqual(80);
	width(120);
	expect(rerenderMessage).not.toHaveBeenCalled();
	width(60);
	expect(rerenderMessage.mock.calls).toEqual([[2]]);
	expect(renderers[0]?.(long)).toBe(long.text);
	fire("session_shutdown");
	width(250);
	expect(rerenderMessage).toHaveBeenCalledTimes(1);
});
