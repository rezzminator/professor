// The lines the extension draws and the command it colours. The clock and the extension's timer are the test's own.
import assert from "node:assert/strict";
import { once } from "node:events";
import { mkdir, mkdtemp, rm, writeFile } from "node:fs/promises";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { setImmediate } from "node:timers/promises";
import { afterEach, beforeEach, test, vi } from "vitest";
import professorUI, { nextClock, SessionFile, cachePart, agentRows, commandRange, STASH } from "../plugins/professor/omp/ui.ts";
import type { Draft } from "../plugins/professor/omp/ui.ts";

const [SECOND, MINUTE, HOUR] = [1_000, 60_000, 3_600_000];
const NOW = Date.parse("2026-12-31T12:00:00Z");
type UiApi = Parameters<typeof professorUI>[0];
type UiHandler = Parameters<UiApi["on"]>[1];
type Chat = Parameters<UiHandler>[1];
type Widget = ReturnType<Parameters<Chat["ui"]["setWidget"]>[1]>;
type Identity = { email?: string; accountId?: string };

const dirs: string[] = [];
const windows = new Set<() => void>();
beforeEach(() => {
	vi.spyOn(Date, "now").mockReturnValue(NOW);
	vi.stubGlobal("Bun", { stringWidth: (text: string) => text.length, hash: () => 0 });
});
afterEach(async () => {
	for (const close of windows) close();
	vi.restoreAllMocks();
	vi.unstubAllGlobals();
	vi.unstubAllEnvs();
	await Promise.all(dirs.splice(0).map((dir) => rm(dir, { recursive: true, force: true })));
});

async function scratch(prefix: string, root = tmpdir()): Promise<string> {
	const cwd = await mkdtemp(join(root, prefix));
	dirs.push(cwd);
	vi.stubEnv("HOME", cwd);
	vi.stubEnv("USERPROFILE", cwd);
	vi.stubEnv("PI_CODING_AGENT_DIR", cwd);
	vi.stubEnv("XDG_STATE_HOME", cwd);
	return cwd;
}

const timer = (capture: (run: () => void) => void) =>
	vi.spyOn(globalThis, "setInterval").mockImplementation(((run: () => void) => {
		capture(run);
		return { unref() {} };
	}) as typeof setInterval);

const ONE_HOUR = { input: 2, cacheRead: 96, cacheWrite: 2, cttl: { ephemeral1h: 2 } };
const NO_LIFETIME = { input: 1, cacheRead: 99 };
type Usage = typeof ONE_HOUR | typeof NO_LIFETIME;
type Answer = { type: "message"; timestamp: string; message: { role: "assistant"; timestamp: number; usage?: Usage } };
/** An answer whose request went out `ago` before NOW, written to the file `took` later. */
const answer = (ago: number, usage?: Usage, took = 0): Answer => ({
	type: "message", timestamp: new Date(NOW - ago + took).toISOString(), message: { role: "assistant", timestamp: NOW - ago, usage },
});

/**
 * A chat opened on a session file that holds `entries`: `row` is its line of figures, `ask` sends a request
 * of its own or of a sub-agent, and `go` moves it to another folder.
 */
async function open(entries: readonly Answer[], { identity, home }: { identity?: Identity; home?: string } = {}) {
	let cwd = home ?? await scratch("omp-ui-");
	const file = join(cwd, "s.jsonl");
	await writeFile(file, [{ type: "session", timestamp: new Date(NOW - 9 * HOUR).toISOString() }, ...entries].map((e) => `${JSON.stringify(e)}\n`).join(""));
	const handlers = new Map<string, UiHandler>();
	let tick!: () => void;
	let widget!: Widget;
	const theme = { fg: (_tone: string, text: string) => text, bg: (_tone: string, text: string) => text, bold: (text: string) => text };
	professorUI({
		on: (event, handler) => void handlers.set(event, handler), events: { on() {} }, registerComposerShape() {}, pi: {},
		getSessionName: () => "", getThinkingLevel: () => "", logger: { warn() {} },
	});
	const close = () => {
		windows.delete(close);
		handlers.get("session_shutdown")?.({}, {} as Chat);
	};
	windows.add(close);
	const arm = timer((run) => (tick = run));
	handlers.get("session_start")!({}, {
		mode: "tui", hasUI: true, agent: { kind: "main", id: "main" }, getContextUsage: () => ({ tokens: 100, contextWindow: 1_000 }),
		abort() { assert.fail("unexpected abort"); }, shutdown() { assert.fail("unexpected shutdown"); },
		...(identity && { model: { id: "m", provider: "p" }, modelRegistry: { authStorage: { oauth: { identity: () => identity } } } }),
		sessionManager: { getSessionFile: () => file, getSessionId: () => "s", getCwd: () => cwd },
		ui: {
			setWidget: (_id, make) => (widget = make({ requestRender() {} }, theme as Parameters<typeof make>[1])),
			notify(text) { assert.fail(text); }, getEditorText: () => "", onTerminalInput: () => () => {},
		},
	} as Chat);
	arm.mockRestore();
	const row = (width = 200) => {
		widget.invalidate();
		return widget.render(width)[1]!;
	};
	await vi.waitFor(() => {
		tick();
		assert.match(row(), /Σ/); // the spend is drawn once the file is read
	}, { timeout: 10_000 });
	return {
		row, top: () => widget.render(200)[0]!,
		go: (folder: string) => { cwd = folder; }, tick,
		ask: (kind: Chat["agent"]["kind"]) => handlers.get("before_provider_request")!({}, { agent: { kind, id: "a" } } as Chat),
		close,
	};
}

for (const [name, entries, want] of [
	["a live cache", [answer(12 * MINUTE, ONE_HOUR)], "🔥 cache 1h/48m 96% · 12m ago"],
	["an expired cache", [answer(2 * HOUR + 13 * MINUTE, ONE_HOUR)], "🧊 cache 1h/cold 96% · 2h13m ago"],
	["no cache lifetime", [answer(12 * MINUTE, NO_LIFETIME)], "cache auto 99% · 12m ago"],
	["no cache figure", [answer(12 * MINUTE, undefined)], "last request 12m ago"],
	["counted from the request, not from its answer", [answer(12 * MINUTE, NO_LIFETIME, 3 * MINUTE)], "cache auto 99% · 12m ago"],
	["steps of ten seconds under a minute", [answer(59 * SECOND, NO_LIFETIME)], "cache auto 99% · 50s ago"],
	["the first ten seconds", [answer(9 * SECOND, NO_LIFETIME)], "cache auto 99% · just now"],
] as const) {
	test(`a resumed chat: ${name}`, async () => {
		const chat = await open(entries);
		assert.equal(chat.row().split(" │ ").at(-1), want);
		chat.close();
	});
}

test("the git part outlives a daemon that has just started, not one that cannot read the folder", async () => {
	const home = await scratch("omp-ui-", "/tmp"); // leave room for the Unix socket beneath HOME
	const socket = join(home, ".local/state/pfm/statusline-source.sock");
	await mkdir(dirname(socket), { recursive: true });
	const chat = await open([answer(MINUTE, ONE_HOUR)], { home });
	const first = { value: { branch: "kept-branch", staged: 1, modified: 2 } };
	const unread = { value: null, error: "" };
	let reply: { value: typeof first.value | null; error?: string } = unread;
	let top = "";
	let asks = 0;
	const daemon = createServer((connection) => {
		connection.setEncoding("utf8");
		let request = "";
		const receive = (chunk: string) => {
			request += chunk;
			const end = request.indexOf("\n");
			if (end === -1) return;
			connection.off("data", receive);
			const { key } = JSON.parse(request.slice(0, end)) as { key: string };
			if (key === top) asks++;
			connection.end(`${JSON.stringify(reply)}\n`);
		};
		connection.on("data", receive);
	});
	const listening = once(daemon, "listening");
	daemon.listen(socket);
	await listening;
	const checkout = async () => {
		top = await mkdtemp(join(home, "checkout-"));
		await mkdir(join(top, ".git"));
		chat.go(top);
	};
	let now = NOW;
	/** A second ask for this checkout means the chat has taken the first answer and can draw it. */
	const shown = async (given: typeof reply) => {
		reply = given;
		for (const enough = asks + 2; asks < enough; ) {
			vi.mocked(Date.now).mockReturnValue(now += 5 * SECOND);
			chat.tick();
			await setImmediate();
		}
		return chat.top();
	};
	try {
		await checkout();
		assert.doesNotMatch(await shown(unread), /kept-branch/);
		assert.match(await shown(first), /kept-branch \+1 ~2/);
		assert.match(await shown(unread), /kept-branch \+1 ~2/);
		assert.doesNotMatch(await shown({ value: null, error: "git: no such folder" }), /kept-branch/);
		assert.match(await shown(first), /kept-branch \+1 ~2/);
		await checkout();
		assert.doesNotMatch(await shown(unread), /kept-branch/, "another checkout");
	} finally {
		chat.close();
		const closed = once(daemon, "close");
		daemon.close();
		await closed;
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

test("same-process sub-agents own their request channels, including after rebinding", () => {
	const requests: { sent: string[]; closed: boolean }[] = [];
	vi.stubGlobal("BroadcastChannel", class {
		readonly request = { sent: [] as string[], closed: false };
		constructor() { requests.push(this.request); }
		unref() { return this; }
		postMessage(id: string) {
			if (this.request.closed) throw new Error("posting to a closed channel");
			this.request.sent.push(id);
		}
		close() { this.request.closed = true; }
	});
	const bind = (id: string) => {
		const handlers = new Map<string, UiHandler>();
		professorUI({
			on: (event, handler) => void handlers.set(event, handler), events: { on() {} }, registerComposerShape() {}, pi: {},
			getSessionName: () => "", getThinkingLevel: () => "", logger: { warn() {} },
		});
		const chat = { mode: "rpc", hasUI: false, agent: { kind: "sub", id } } as Chat;
		handlers.get("session_start")!({}, chat);
		return {
			ask: () => handlers.get("before_provider_request")!({}, chat),
			close: () => handlers.get("session_shutdown")!({}, chat),
		};
	};
	let one = bind("one");
	const two = bind("two");
	one.ask();
	two.ask();
	for (let reload = 0; reload < 2; reload++) {
		one.close();
		one = bind("one");
		one.ask();
		two.ask();
	}
	one.close();
	assert.deepEqual(requests, [
		{ sent: ["one"], closed: true }, { sent: ["two", "two", "two"], closed: false },
		{ sent: ["one"], closed: true }, { sent: ["one"], closed: true },
	]);
	two.close();
	assert.equal(requests[1]!.closed, true);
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
	] as const) {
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
] as const) {
	test(`the cache part is one bold colour: ${name}`, () => {
		assert.deepEqual(cachePart({ cacheHit: 96, cacheTtl: ttl, cachedAt: NOW + left - ttl }, NOW), [{ text, tone, bold: true }]);
	});
}

test("an ended agent's cache and one with no lifetime carry no mark", () => {
	const words = (part: { text: string }[]) => part.map((c) => c.text).join("");
	assert.equal(words(cachePart({ cacheHit: 96, cacheTtl: HOUR, cachedAt: NOW }, 0)), "cache 1h 96%");
	assert.equal(words(cachePart({ cacheHit: 96, cacheTtl: 0, cachedAt: NOW }, NOW)), "cache auto 96%");
});

for (const [identity, want] of [[{ email: "first.last@example.com" }, "first.last"], [{ accountId: "acct-42" }, "acct-42"]] as const) {
	test(`the account is shown as ${want}`, async () => {
		const chat = await open([answer(MINUTE, ONE_HOUR)], { identity });
		assert.equal(chat.top().split(" │ ")[1], want);
		chat.close();
	});
}

test("an agent's type comes right after its name and outlasts its window", () => {
	const agent = {
		id: "Look", type: "scout", title: "", doing: "", hue: "text", model: "", effort: "", status: "running",
		startedAt: NOW - MINUTE, endedAt: 0, seenAt: NOW, context: 100, window: 1_000, tools: 3, sessionFile: "",
	};
	const fg = (_tone: string, text: string) => text;
	assert.match(agentRows([agent], undefined, 200, NOW, fg)[0]!, /Look +│ scout +│ running/);
	const narrow = agentRows([agent], undefined, 75, NOW, fg)[0]!;
	assert.match(narrow, /scout/);
	assert.doesNotMatch(narrow, /tool|1\.0K/);
});

/** A window of omp on chat `id`, its prompt as omp's composer keeps it. `load` starts the extension, as `/reload` does again. */
function omp(id: string, cwd: string) {
	const prompt = {
		field: {}, parts: [] as Draft[0], pendingImages: [] as Draft[1], pendingImageLinks: [] as Draft[2],
		richText: (): Draft[0] => prompt.parts,
		setRichText: (parts: Draft[0], images: Draft[1], links: Draft[2]) => Object.assign(prompt, { parts, pendingImages: images, pendingImageLinks: links }),
	};
	type TerminalInput = Parameters<Chat["ui"]["onTerminalInput"]>[0];
	const typed = new Set<TerminalInput>();
	class InteractiveMode {
		composer = prompt;
		shell = { focused: () => prompt.field };
		fileSlashCommands = new Set(["brief"]);
		isKnownSlashCommand = (text: string) => ["/reload", "/brief"].includes(text);
		interceptInput(handler: unknown) {
			const input = handler as TerminalInput;
			typed.add(input);
			return () => typed.delete(input);
		}
	}
	const screen = new InteractiveMode();
	const said: string[] = [];
	const chat = {
		mode: "tui", hasUI: true, agent: { kind: "main", id: "main" }, getContextUsage: () => undefined,
		abort() { assert.fail("unexpected abort"); }, shutdown() { assert.fail("unexpected shutdown"); },
		sessionManager: { getSessionFile: () => undefined, getSessionId: () => id, getCwd: () => cwd },
		ui: {
			setWidget() {}, notify: (text: string) => said.push(text), composer: { addKeyHandler: () => () => {} },
			getEditorText: () => prompt.parts.join(""), onTerminalInput: (handler: TerminalInput) => screen.interceptInput(handler),
		},
	} as Chat;
	const handlers = new Map<string, UiHandler>();
	let bus!: (data: unknown) => void;
	const close = () => {
		windows.delete(close);
		handlers.get("session_shutdown")?.({}, chat);
		handlers.clear();
	};
	const window = {
		prompt, said,
		load({ start = true } = {}) {
			close();
			windows.add(close);
			professorUI({
				on: (event, handler) => void handlers.set(event, handler), events: { on: (channel, handler) => { if (channel === STASH) bus = handler; } },
				registerComposerShape() {}, pi: { InteractiveMode }, getSessionName: () => "", getThinkingLevel: () => "", logger: { warn() {} },
			});
			if (start) handlers.get("session_start")!({}, chat);
			return window;
		},
		write: (...parts: string[]) => prompt.setRichText(parts, [], []),
		ctrlS: () => [...typed].some((handler) => handler("\x13")?.consume),
		go(event: string, next: string) {
			id = next;
			handlers.get(event)?.({}, chat);
		},
		send(box: { take?: Draft; give?: Draft; from?: string }) {
			bus(box);
			return box;
		},
		/** Sends the text; the extension's timer after it has run once. `between` happens before that. */
		enter(text: string, between = () => {}) {
			let look: (() => void) | undefined; // the extension's look at whether the prompt is empty
			const arm = timer((run) => (look = run));
			handlers.get("input")!({ text }, chat);
			arm.mockRestore();
			between();
			look?.();
		},
		close,
	};
	return window;
}

const stashCases: Record<string, (window: ReturnType<typeof omp>, state: string) => void | Promise<void>> = {
	"the stash outlasts /reload, images and pastes included, and comes back once": (window) => {
		const draft: Draft = [["look at ", { type: "paste", text: "a\nb" }], [{ data: "aW1n", mimeType: "image/png" }], ["local://1.png"]];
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
	"a chat with a stash of its own shows it, and the other stays where it was": (window, state) => {
		window.load().write("of a");
		window.ctrlS();
		const other = omp("b", state).load();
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
	"a restart into a new chat brings the stash along, whichever extension starts first": (window, state) => {
		window.load().write("along");
		window.ctrlS();
		const { take } = window.send({});
		window.close();
		const next = omp("next", state).load({ start: false });
		next.send({ give: take, from: "a" });
		next.go("session_start", "next");
		next.load().ctrlS();
		assert.deepEqual(next.prompt.parts, ["along"]);
		next.close();
		assert.equal(window.load().ctrlS(), false);
	},
	"a stash the disk refuses is said, and still comes back in this window": async (window, state) => {
		window.load().write("kept");
		const file = join(state, "file"); // no folder can be made below a file
		await writeFile(file, "");
		vi.stubEnv("XDG_STATE_HOME", file);
		window.ctrlS();
		assert.match(window.said[0]!, /stash was not saved/);
		window.ctrlS();
		assert.deepEqual(window.prompt.parts, ["kept"]);
	},
};
for (const [name, run] of Object.entries(stashCases)) {
	test(name, async () => {
		const state = await scratch("omp-stash-");
		const window = omp("a", state);
		await run(window, state);
		window.close();
	});
}

test("only the /name of a command omp has is coloured", () => {
	const commands = {
		isKnownSlashCommand: (text: string) => text === "/compact", skillCommands: new Set(["skill:look"]),
		session: { promptTemplates: [{ name: "brief" }] },
	};
	for (const [text, to] of [["/compact", 8], ["/compact now", 8], ["/skill:look", 11], ["/brief", 6]] as const) {
		assert.deepEqual(commandRange(text, commands), [{ from: 0, to, s: "accent" }], text);
	}
	for (const text of ["/compactionx", "/tmp/x", "say /compact", "/", "compact"]) assert.deepEqual(commandRange(text, commands), [], text);
});
