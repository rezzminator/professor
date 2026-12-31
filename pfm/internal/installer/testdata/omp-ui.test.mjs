// The lines professor-ui.ts draws and the command it colours in the prompt, run by omp_ui_jail_test.go. The clock and the
// extension's timer are the test's own: a tick runs when the test calls it.
import assert from "node:assert/strict";
import { mkdtemp, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

const { default: professorUI, nextClock, SessionFile, cachePart, agentRows, commandRange } = await import(process.env.OMP_UI);

const [SECOND, MINUTE, HOUR] = [1_000, 60_000, 3_600_000];
const NOW = Date.parse("2026-12-31T12:00:00Z");
let now = NOW;
Date.now = () => now;
globalThis.Bun = { stringWidth: (text) => text.length, hash: () => 0 };

const ONE_HOUR = { input: 2, cacheRead: 96, cacheWrite: 2, cttl: { ephemeral1h: 2 } };
const NO_LIFETIME = { input: 1, cacheRead: 99 };
/** An answer whose request went out `ago` before NOW, written to the file `took` later. */
const answer = (ago, usage, took = 0) => ({
	type: "message", timestamp: new Date(NOW - ago + took).toISOString(), message: { role: "assistant", timestamp: NOW - ago, usage },
});

/** A chat opened on a session file that holds `entries`: `row` is its line of figures, `ask` sends a request of its own or of a sub-agent. */
async function open(entries, identity) {
	now = NOW;
	const cwd = await mkdtemp(join(tmpdir(), "omp-ui-"));
	const file = join(cwd, "s.jsonl");
	await writeFile(file, [{ type: "session", timestamp: new Date(NOW - 9 * HOUR).toISOString() }, ...entries].map((e) => `${JSON.stringify(e)}\n`).join(""));
	const handlers = {};
	let tick;
	let widget;
	const theme = { fg: (_tone, text) => text, bg: (_tone, text) => text, bold: (text) => text };
	const arm = globalThis.setInterval;
	globalThis.setInterval = (run) => {
		tick = run;
		return { unref() {} };
	};
	professorUI({
		on: (event, handler) => (handlers[event] = handler), events: { on() {} }, registerComposerShape() {}, pi: {},
		getSessionName: () => "", getThinkingLevel: () => "", logger: { warn() {} },
	});
	handlers.session_start({}, {
		mode: "tui", hasUI: true, agent: { kind: "main", id: "main" }, getContextUsage: () => ({ tokens: 100, contextWindow: 1_000 }),
		...(identity && { model: { id: "m", provider: "p" }, modelRegistry: { authStorage: { oauth: { identity: () => identity } } } }),
		sessionManager: { getSessionFile: () => file, getSessionId: () => "s", getCwd: () => cwd },
		ui: { setWidget: (_id, make) => (widget = make({ requestRender() {} }, theme)), getEditorText: () => "", onTerminalInput: () => () => {} },
	});
	globalThis.setInterval = arm;
	const row = (width = 200) => {
		widget.invalidate();
		return widget.render(width)[1];
	};
	while (!row().includes("Σ")) { // the spend is drawn once the file is read
		await new Promise(setImmediate);
		tick();
	}
	return { row, top: () => widget.render(200)[0], ask: (kind) => handlers.before_provider_request({}, { agent: { kind, id: "a" } }), close: () => handlers.session_shutdown() };
}

for (const [name, entries, want] of [
	["a live cache", [answer(12 * MINUTE, ONE_HOUR)], "🔥 cache 1h/48m 96% · 12m ago"],
	["an expired cache", [answer(2 * HOUR + 13 * MINUTE, ONE_HOUR)], "🧊 cache 1h/cold 96% · 2h13m ago"],
	["no cache lifetime", [answer(12 * MINUTE, NO_LIFETIME)], "cache auto 99% · 12m ago"],
	["no cache figure", [answer(12 * MINUTE, undefined)], "last request 12m ago"],
	["counted from the request, not from its answer", [answer(12 * MINUTE, NO_LIFETIME, 3 * MINUTE)], "cache auto 99% · 12m ago"],
	["steps of ten seconds under a minute", [answer(59 * SECOND, NO_LIFETIME)], "cache auto 99% · 50s ago"],
	["the first ten seconds", [answer(9 * SECOND, NO_LIFETIME)], "cache auto 99% · just now"],
]) {
	test(`a resumed chat: ${name}`, async () => {
		const chat = await open(entries);
		assert.equal(chat.row().split(" │ ").at(-1), want);
		chat.close();
	});
}

test("a chat with no request yet names none, and its first one counts before the answer is written", async () => {
	const chat = await open([]);
	assert.doesNotMatch(chat.row(), /ago|just now|cache/);
	chat.ask("main");
	assert.match(chat.row(), /last request just now$/);
	chat.close();
});

test("a sub-agent's request leaves the chat's time alone, the chat's own starts it again", async () => {
	const chat = await open([answer(12 * MINUTE, NO_LIFETIME)]);
	chat.ask("sub");
	assert.match(chat.row(), /· 12m ago$/);
	chat.ask("main");
	assert.match(chat.row(), /· just now$/);
	chat.close();
});

test("a narrow terminal gives up every other figure but the gauge first", async () => {
	const chat = await open([answer(12 * MINUTE, ONE_HOUR)]);
	assert.match(chat.row(58), /^\s*▰▱+ 10% {2}100\/1\.0K │ 🔥 cache 1h\/48m 96% · 12m ago$/);
	chat.close();
});

test("the rows are made again exactly when the time's text changes, past a minute once a minute", () => {
	const file = new SessionFile("");
	for (const [ago, wait] of [
		[0, 10 * SECOND], [3 * SECOND, 7 * SECOND], [59 * SECOND, SECOND], [MINUTE, MINUTE], [90 * SECOND, 30 * SECOND],
		[2 * HOUR + 13 * MINUTE + 20 * SECOND, 40 * SECOND], [50 * HOUR, MINUTE],
	]) {
		file.askedAt = NOW - ago;
		assert.equal(nextClock(file, [], NOW) - NOW, wait, `${ago} ms after the request`);
	}
});

for (const [name, ttl, left, text, tone] of [
	["an hour's entry", HOUR, 52 * MINUTE, "🔥 cache 1h/52m 96%", "success"],
	["an hour's entry at five minutes", HOUR, 5 * MINUTE, "🔥 cache 1h/5m 96%", "success"],
	["an hour's entry under five minutes", HOUR, 5 * MINUTE - SECOND, "⏳ cache 1h/4m 96%", "warning"],
	["an hour's entry expired", HOUR, 0, "🧊 cache 1h/cold 96%", "error"],
	["a 5-minute entry", 5 * MINUTE, 4 * MINUTE, "🔥 cache 5m/4m 96%", "success"],
	["a 5-minute entry at one minute", 5 * MINUTE, MINUTE, "🔥 cache 5m/1m 96%", "success"],
	["a 5-minute entry under one minute", 5 * MINUTE, 50 * SECOND, "⏳ cache 5m/50s 96%", "warning"],
	["a 5-minute entry expired", 5 * MINUTE, -SECOND, "🧊 cache 5m/cold 96%", "error"],
]) {
	test(`the cache part is one bold colour: ${name}`, () => {
		assert.deepEqual(cachePart({ cacheHit: 96, cacheTtl: ttl, cachedAt: NOW + left - ttl }, NOW), [{ text, tone, bold: true }]);
	});
}

test("an ended agent's cache and one with no lifetime carry no mark", () => {
	const words = (part) => part.map((c) => c.text).join("");
	assert.equal(words(cachePart({ cacheHit: 96, cacheTtl: HOUR, cachedAt: NOW }, 0)), "cache 1h 96%");
	assert.equal(words(cachePart({ cacheHit: 96, cacheTtl: 0, cachedAt: NOW }, NOW)), "cache auto 96%");
});

for (const [identity, want] of [[{ email: "first.last@example.com" }, "first.last"], [{ accountId: "acct-42" }, "acct-42"]]) {
	test(`the account is shown as ${want}`, async () => {
		const chat = await open([answer(MINUTE, ONE_HOUR)], identity);
		assert.equal(chat.top().split(" │ ")[1], want);
		chat.close();
	});
}

test("an agent's type comes right after its name and outlasts its window", () => {
	const agent = {
		id: "Look", type: "scout", title: "", doing: "", hue: "text", model: "", effort: "", status: "running",
		startedAt: NOW - MINUTE, endedAt: 0, seenAt: NOW, context: 100, window: 1_000, tools: 3,
	};
	const fg = (_tone, text) => text;
	assert.match(agentRows([agent], undefined, 200, NOW, fg)[0], /Look +│ scout +│ running/);
	const narrow = agentRows([agent], undefined, 75, NOW, fg)[0];
	assert.match(narrow, /scout/);
	assert.doesNotMatch(narrow, /tool|1\.0K/);
});

test("only the /name of a command omp has is coloured", () => {
	const commands = {
		isKnownSlashCommand: (text) => text === "/compact", skillCommands: new Set(["skill:look"]),
		session: { promptTemplates: [{ name: "brief" }] },
	};
	for (const [text, to] of [["/compact", 8], ["/compact now", 8], ["/skill:look", 11], ["/brief", 6]]) {
		assert.deepEqual(commandRange(text, commands), [{ from: 0, to, s: "accent" }], text);
	}
	for (const text of ["/compactionx", "/tmp/x", "say /compact", "/", "compact"]) assert.deepEqual(commandRange(text, commands), [], text);
});
