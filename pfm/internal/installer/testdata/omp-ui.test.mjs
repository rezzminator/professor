// The lines professor-ui.ts draws and the command it colours in the prompt, run by omp_ui_jail_test.go. The clock and the
// extension's timer are the test's own: a tick runs when the test calls it.
import assert from "node:assert/strict";
import { mkdir, mkdtemp, writeFile } from "node:fs/promises";
import { createServer } from "node:net";
import { homedir, tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { test } from "node:test";

const { default: professorUI, nextClock, SessionFile, cachePart, agentRows, commandRange, STASH } = await import(process.env.OMP_UI);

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

/** A chat opened on a session file that holds `entries`: `row` is its line of figures, `ask` sends a request of its own or of a sub-agent,
 * `go` moves it to another folder. */
async function open(entries, identity) {
	now = NOW;
	let cwd = await mkdtemp(join(tmpdir(), "omp-ui-"));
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
	return { row, top: () => widget.render(200)[0], go: (folder) => (cwd = folder), tick, ask: (kind) => handlers.before_provider_request({}, { agent: { kind, id: "a" } }), close: () => handlers.session_shutdown() };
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

test("the git part outlives a daemon that has just started, not one that cannot read the folder", async () => {
	const socket = join(homedir(), ".local/state/pfm/statusline-source.sock");
	await mkdir(dirname(socket), { recursive: true });
	let [reply, asks] = [undefined, 0];
	const daemon = createServer((chat) => chat.once("data", () => {
		asks++;
		chat.end(`${JSON.stringify(reply)}\n`);
	}));
	await new Promise((resolve) => daemon.listen(socket, resolve));
	const checkout = async () => {
		const top = await mkdtemp(join(tmpdir(), "omp-git-"));
		await mkdir(join(top, ".git"));
		return top;
	};
	const chat = await open([answer(MINUTE, ONE_HOUR)]);
	/** The rows once `given` is in them: a chat asks again only when it has taken the answer before. */
	const shown = async (given) => {
		reply = given;
		for (const enough = asks + 2; asks < enough; ) {
			now += 5 * SECOND;
			chat.tick();
			await new Promise(setImmediate);
		}
		return chat.row() + chat.top();
	};
	const [first, unread] = [{ value: { branch: "main", staged: 1, modified: 2 } }, { value: null, error: "" }];
	try {
		chat.go(await checkout());
		assert.doesNotMatch(await shown(unread), /main/);
		assert.match(await shown(first), /main \+1 ~2/);
		assert.match(await shown(unread), /main \+1 ~2/);
		assert.doesNotMatch(await shown({ value: null, error: "git: no such folder" }), /main/);
		await shown(first);
		chat.go(await checkout());
		assert.doesNotMatch(await shown(unread), /main/, "another checkout");
	} finally {
		chat.close();
		daemon.close();
	}
});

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

/** A window of omp on chat `id`, its prompt as omp's composer keeps it. `load` starts the extension, as `/reload` does again. */
function omp(id) {
	const prompt = {
		field: {}, parts: [], pendingImages: [], pendingImageLinks: [],
		richText: () => prompt.parts,
		setRichText: (parts, images, links) => Object.assign(prompt, { parts, pendingImages: images, pendingImageLinks: links }),
	};
	const typed = new Set();
	class InteractiveMode {
		composer = prompt;
		shell = { focused: () => prompt.field };
		fileSlashCommands = new Set(["brief"]);
		isKnownSlashCommand = (text) => ["/reload", "/brief"].includes(text);
		interceptInput(handler) {
			typed.add(handler);
			return () => typed.delete(handler);
		}
	}
	const screen = new InteractiveMode();
	const said = [];
	const chat = {
		mode: "tui", hasUI: true, agent: { kind: "main", id: "main" }, getContextUsage: () => undefined,
		sessionManager: { getSessionFile: () => undefined, getSessionId: () => id, getCwd: () => tmpdir() },
		ui: {
			setWidget() {}, notify: (text) => said.push(text), composer: { addKeyHandler: () => () => {} },
			getEditorText: () => prompt.parts.join(""), onTerminalInput: (handler) => screen.interceptInput(handler),
		},
	};
	let handlers = {};
	let bus;
	let look; // the extension's look at whether the prompt is empty, after a message
	const window = {
		prompt, said,
		load({ start = true } = {}) {
			handlers.session_shutdown?.();
			handlers = {};
			professorUI({
				on: (event, handler) => (handlers[event] = handler), events: { on: (channel, handler) => channel === STASH && (bus = handler) },
				registerComposerShape() {}, pi: { InteractiveMode }, getSessionName: () => "", getThinkingLevel: () => "", logger: { warn() {} },
			});
			if (start) handlers.session_start({}, chat);
			return window;
		},
		write: (...parts) => prompt.setRichText(parts, [], []),
		ctrlS: () => [...typed].some((handler) => handler("\x13")?.consume),
		go(event, next) {
			id = next;
			handlers[event]?.({}, chat);
		},
		send(box) {
			bus(box);
			return box;
		},
		/** Sends the text; the extension's timer after it has run once. `between` happens before that. */
		enter(text, between = () => {}) {
			const arm = globalThis.setInterval;
			look = undefined;
			globalThis.setInterval = (run) => {
				look = run;
				return { unref() {} };
			};
			handlers.input({ text }, chat);
			globalThis.setInterval = arm;
			between();
			look?.();
		},
		close: () => handlers.session_shutdown(),
	};
	return window;
}

for (const [name, run] of Object.entries({
	"the stash outlasts /reload, images and pastes included, and comes back once": (window) => {
		const draft = [["look at ", { type: "paste", text: "a\nb" }], [{ data: "aW1n", mimeType: "image/png" }], ["local://1.png"]];
		window.load().prompt.setRichText(...draft);
		assert.equal(window.ctrlS(), true);
		assert.deepEqual(window.prompt.parts, []);
		window.load();
		assert.equal(window.ctrlS(), true);
		assert.deepEqual([window.prompt.parts, window.prompt.pendingImages, window.prompt.pendingImageLinks], draft);
		window.write();
		window.load();
		assert.equal(window.ctrlS(), false);
	},
	"a draft and the stash change places after /reload, and the new stash outlasts the next": (window) => {
		window.load().write("one");
		window.ctrlS();
		window.load().write("two");
		window.ctrlS();
		assert.deepEqual(window.prompt.parts, ["one"]);
		window.write();
		window.load().ctrlS();
		assert.deepEqual(window.prompt.parts, ["two"]);
	},
	"after /reload the stash returns once a message is sent": (window) => {
		window.load().write("later");
		window.ctrlS();
		window.load().enter("hi");
		assert.deepEqual(window.prompt.parts, ["later"]);
		window.write();
		assert.equal(window.load().ctrlS(), false);
	},
	"a command leaves the stash aside, since omp empties the prompt when it is done": (window) => {
		window.load().write("kept");
		window.ctrlS();
		for (const command of ["/reload", "/reload keep"]) {
			window.enter(command);
			assert.deepEqual(window.prompt.parts, [], command);
		}
		window.enter("/brief it"); // a command file is a message
		assert.deepEqual(window.prompt.parts, ["kept"]);
	},
	"the stash follows into a new chat and a branch, and /reload there keeps it": (window) => {
		window.load().write("mine");
		window.ctrlS();
		window.go("session_switch", "new");
		window.go("session_branch", "branch");
		window.load().ctrlS();
		assert.deepEqual(window.prompt.parts, ["mine"]);
		window.write();
		for (const id of ["new", "a"]) {
			window.go("session_switch", id);
			assert.equal(window.ctrlS(), false, id);
		}
	},
	"a stash that returns while omp opens a new chat leaves no copy behind": (window) => {
		window.load().write("once");
		window.ctrlS();
		window.enter("hi", () => window.go("the id alone, not yet announced", "new"));
		assert.deepEqual(window.prompt.parts, ["once"]);
		window.write();
		for (const id of ["new", "a"]) {
			window.go("session_switch", id);
			assert.equal(window.ctrlS(), false, id);
		}
	},
	"a chat with a stash of its own shows it, and the other stays where it was": (window) => {
		window.load().write("of a");
		window.ctrlS();
		const other = omp("b").load();
		other.write("of b");
		other.ctrlS();
		other.close();
		window.go("session_switch", "b");
		window.ctrlS();
		assert.deepEqual(window.prompt.parts, ["of b"]);
		window.write();
		window.go("session_switch", "a");
		window.ctrlS();
		assert.deepEqual(window.prompt.parts, ["of a"]);
	},
	"a restart into a new chat brings the stash along, whichever extension starts first": (window) => {
		window.load().write("along");
		window.ctrlS();
		const { take } = window.send({});
		window.close();
		const next = omp("next").load({ start: false });
		next.send({ give: take, from: "a" });
		next.go("session_start", "next");
		next.load().ctrlS();
		assert.deepEqual(next.prompt.parts, ["along"]);
		next.close();
		assert.equal(window.load().ctrlS(), false);
	},
	"a stash the disk refuses is said, and still comes back in this window": async (window, state) => {
		window.load().write("kept");
		await writeFile((process.env.XDG_STATE_HOME = join(state, "file")), ""); // no folder can be made below a file
		window.ctrlS();
		assert.match(window.said[0], /stash was not saved/);
		window.ctrlS();
		assert.deepEqual(window.prompt.parts, ["kept"]);
	},
})) {
	test(name, async () => {
		const state = (process.env.XDG_STATE_HOME = await mkdtemp(join(tmpdir(), "omp-stash-")));
		const window = omp("a");
		await run(window, state);
		window.close();
	});
}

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
