// `/handoff` for omp: the work of a chat goes on in a fresh one. The model brings its frontier up to date with one
// handoff_compaction call in a side turn; code writes that frontier and the recorded facts to a file, and the new chat
// loads the file as its own frontier. The old chat is left as it was.
// It uses the frontier and facts of the separately installed handoff-compaction plugin.
//
// TEXT is every word this file puts before a model, SAY every word it shows the user.

import { execFile } from "node:child_process";
import { existsSync } from "node:fs";
import { cp, mkdir, open, readdir, readFile, rename, rm, stat } from "node:fs/promises";
import { homedir } from "node:os";
import { join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { URL } from "node:url";
import { promisify } from "node:util";
import { accountHome, startOMP, tryStart } from "./reload.ts";
import type { Api as ReloadApi, Chat as Account } from "./reload.ts";
import { findScreen } from "./ui.ts";
import type * as HandoffModule from "../../../../handoff-compaction/plugins/handoff-compaction/omp/index.ts";
import type {
	Answer, Api as HandoffApi, Block, Carried, Ctx as HandoffCtx, Entry, Facts, Frontier, Job, Kit, Stored, Theme,
} from "../../../../handoff-compaction/plugins/handoff-compaction/omp/index.ts";

// This optional plugin's loader lives beside the hash folder. Resolve it once, before any session binds.
const handoff: typeof HandoffModule | undefined = existsSync(new URL("../../professor-handoff-compaction.ts", import.meta.url))
	? await import("../../professor-handoff-compaction.ts")
	: undefined;

/** What `/handoff` is turned into: omp has a command of that name, and lets only a command open a new session. */
const COMMAND = "handoff-chat";
/** The type of the message a chat that took over opens with. */
const OPENING = "professor-handoff-opening";
/** Names the handoff an omp starts from. */
const START = "PROFESSOR_HANDOFF";
const KEPT_DAYS = 30;
/** What of each list of the facts goes along: more than a wake ever shows. */
const LISTED = 50;
/** A finished job's result reaches the chat a moment after the job is gone. */
const CALM_MS = 1_500;
const STOP_MS = 10_000;
const START_MS = 60_000;

type Image = Block & { type: "image" };
type Sent = { text: string; images?: Image[] };
/** The file, version 1. */
export type Handoff = {
	version: 1;
	made: string;
	from: { engine: "omp"; session: string; file?: string; name?: string; nameSource?: "auto" | "user"; cwd: string; /** The folder behind its `local://`. */ local: string };
	/** The old chat goes on in its own window. */
	beside: boolean;
	/** As the old chat held it, its numbers included; none where its model never wrote one. */
	frontier?: Frontier;
	/** The frontier was brought up to date for this handoff. */
	updated: boolean;
	/** What of that call could not be stored. */
	unread: string[];
	/** The old chat's last reply, where the frontier is not up to date and does not say what it held. */
	reply?: string;
	facts: Facts;
	/** What still ran in the old chat. */
	jobs: Job[];
	/** `provider/id`. */
	model?: string;
	/** The user asked for that model. */
	asked: boolean;
	effort?: string;
	/** What the user sends to the new chat. */
	messages: Sent[];
};

const named = ({ id, label }: Job) => (label === id ? id : `${id} (${label})`);

export const TEXT = {
	ask: (words: string, args: string, stopped: readonly Job[]) =>
		[
			`The user typed /handoff${words && `: "${words}"`}. A fresh chat takes over this work. This is your last frontier: it and the recorded facts are all the fresh chat starts from, so nothing it still needs may be missing. Call handoff_compaction ${args}.`,
			words && "His words reach it as his first message there.",
			stopped.length > 0 && `These end with this chat, so what they were to do goes in the todo of its thread: ${stopped.map(named).join(", ")}.`,
		].filter(Boolean).join(" "),
	side: "Of the tools, only handoff_compaction runs now: call it.",
	head: ({ from, beside, frontier: f, updated, reply }: Handoff) => {
		const next = f?.next === undefined ? "go on from it" : "continue from its ## next";
		const orders = f && f.orders.length > 0 ? ", within the standing orders" : "";
		const record = `[handoff] You take over the work of another chat${beside ? ", which stays open beside you" : ""}. Below is what its record holds ("you" in it means that chat)`;
		const then = !f
			? `. It left no frontier: take the goal from the user's messages and do what is still open${reply ? " after your last reply" : ""}.`
			: updated
				? `, then its frontier, which is yours now: ${next}${orders}. What the user asked there is settled or in the frontier.`
				: `, then its frontier as its last call left it, which is yours now. The messages, files and commands show what was done since: ${next}${orders}.`;
		return `${record}${then} For an exact older detail, grep \`session://${from.session}?detail=result:full\`.`;
	},
	model: (id: string) => `You run on ${id}, as the user asked: that request is done.`,
	stoppedHead: "## Agents and jobs that ended with the old chat, their work unfinished",
	besideHead: "## Agents and jobs still running in the old chat, which alone gets their results",
	unreadHead: "## Not stored from its last call",
	replyHead: "## Your last reply",
};

const SAY = {
	command: "What /handoff runs: go on with this work in a fresh chat (--branch: in a window of its own; --again: from the last handoff)",
	writing: "Handing off: the model is writing its last frontier · Esc stops it",
	starting: "Handing off: starting the new chat",
	trying: (account: number) => `Handing off: trying account ${account}`,
	account: (account: number, cause: string) => `account ${account}: ${cause}`,
	limit: (account: number, limit: string) => `Account ${account}: ${limit}.\n\nThe new chat starts there but gets no answer until then.`,
	anyway: "Hand off there anyway",
	runs: (what: readonly string[]) => `Still running in this chat:\n${what.map((w) => `  ${w}`).join("\n")}\n\nA handoff ends them.`,
	turn: "this turn",
	wait: "Wait for them, then hand off by itself",
	now: "Hand off now",
	nowMeans: "they are stopped, and the new chat is told what they were doing",
	cancel: "Do not hand off",
	waits: (what: readonly string[]) => `Handoff waits for ${what.join(", ")} · Type /handoff to go now or cancel`,
	later: "Goes to the new chat as your next message.",
	accountStays: "A waiting handoff keeps its account: drop it, then type it anew for another.",
	busy: "A handoff is already under way.",
	empty: "this chat is empty, there is nothing to hand off",
	noTool: (model: string) => `${model} writes no frontier: the new chat starts from the recorded facts alone, on the same model.`,
	noCall: "the model answered without the frontier",
	late: (ms: number) => `the model did not answer within ${ms / 60_000} minutes`,
	noModel: (name: string) => `no available model is called "${name}"`,
	manyModels: (name: string, ids: readonly string[]) => `"${name}" may mean ${ids.join(", ")}`,
	modelStays: (id: string) => `The new chat could not go to ${id}: it stays on the model it opened with.`,
	bare: "no frontier, the recorded facts alone",
	stopped: "Handoff dropped: you are in the same chat as before.",
	failed: (cause: string) => `Handoff failed: ${cause}. You are in the same chat as before.`,
	kept: "The handoff is saved: /handoff --again starts from it.",
	opened: (name: string, file: string) => `A new chat goes on with this work in a window of its own: ${name}. If it did not open: /handoff --again --branch, or in a terminal ${START}=${file} omp`,
	noCrosschat: (file: string) => `crosschat, which opens the window, is not installed. In a terminal of your own: ${START}=${file} omp`,
	noFile: "no handoff is saved yet",
	badFile: (file: string) => `${file} is not a handoff this version reads`,
	notSwitched: "omp did not open a new session",
	noStop: `the turn did not stop within ${STOP_MS / 1000} seconds`,
	queued: "messages wait to be sent, and this omp does not let them be moved: send or clear them first",
	local: (cause: string) => `Files under local:// did not come along: ${cause}`,
	lost: (cause: string) => `A message did not reach the new chat: ${cause}`,
	unstarted: (cause: string) => `The handoff was not loaded: ${cause}`,
};

class Dropped extends Error {}

const messageOf = (error: unknown) => (error instanceof Error ? error.message : String(error));
const idOf = (m: { provider: string; id: string }) => `${m.provider}/${m.id}`;
const isFrontier = (f?: Frontier): f is Frontier => f !== undefined && handoff?.isEmpty(f) === false;
async function until(is: () => boolean, ms: number): Promise<boolean> {
	for (const end = Date.now() + ms; !is(); await sleep(20)) if (Date.now() > end) return false;
	return true;
}

// ---- The words typed ----

/** An account the words open with, `account 4` or `to account 4, then the tests`, and what follows. Later in them it may be what the work is about. */
const ACCOUNT = /^(?:(?:(?:go|jump|switch|move)\s+)?(?:to|into|in|on|with|use)\s+)?account\s+(\d+)(?:\s*[,.;:]\s*(?:(?:and|then)\s+)?|\s+(?:and|then)\s+|\s*$)/i;

/** `/handoff` with its flags and words; undefined for anything else, `--local` included, which is omp's own. */
export function typed(text: string): { words: string; beside: boolean; again: boolean; account?: number } | undefined {
	const rest = /^\/handoff(?:\s+([\s\S]*))?$/.exec(text.trim());
	if (!rest || /^--local\s*$/.test(rest[1] ?? "")) return undefined;
	const [, flags = "", words = ""] = /^((?:--(?:branch|again)(?:\s+|$))*)([\s\S]*)$/.exec(rest[1] ?? "") ?? [];
	const account = ACCOUNT.exec(words);
	return { words: words.slice(account?.[0].length ?? 0).trim(), beside: flags.includes("--branch"), again: flags.includes("--again"), ...(account ? { account: Number(account[1]) } : {}) };
}

// ---- The file ----

const folder = () => join(process.env.XDG_STATE_HOME || join(homedir(), ".local/state"), "pfm/handoff");

/** Writes a handoff whole or not at all, for its owner alone, and removes those over KEPT_DAYS old. */
export async function save(handoff: Handoff, dir = folder()): Promise<string> {
	await mkdir(dir, { recursive: true, mode: 0o700 });
	const path = join(dir, `${handoff.made.replace(/[:.]/g, "-")}-${handoff.from.session.slice(-12)}.json`);
	const part = `${path}.${process.pid}.part`;
	try {
		const file = await open(part, "wx", 0o600);
		try {
			await file.writeFile(JSON.stringify(handoff));
			await file.sync();
		} finally {
			await file.close();
		}
		await rename(part, path);
	} catch (error) {
		await rm(part, { force: true });
		throw error;
	}
	const old = Date.now() - KEPT_DAYS * 86_400_000;
	for (const name of await readdir(dir)) {
		const at = join(dir, name);
		// Another chat may have swept it first.
		if (/\.(json|part)$/.test(name) && ((await stat(at).catch(() => undefined))?.mtimeMs ?? old) < old) await rm(at, { force: true });
	}
	return path;
}

export async function load(path: string): Promise<Handoff> {
	const saved = JSON.parse(await readFile(path, "utf8")) as Handoff;
	if (saved?.version !== 1 || !saved.from || !saved.facts) throw new Error(SAY.badFile(path));
	// A file may be older than threads in the frontier.
	if (handoff && saved.frontier) saved.frontier = handoff.upgraded({ frontier: saved.frontier, changes: [] }).frontier;
	return saved;
}

/** The newest handoff made by this chat, else in this folder, else at all. */
export async function newest(session: string, cwd: string, dir = folder()): Promise<string> {
	const names = (await readdir(dir).catch(() => [])).filter((name) => name.endsWith(".json")).sort().reverse();
	const own = names.find((name) => name.endsWith(`-${session.slice(-12)}.json`));
	if (own) return join(dir, own);
	for (const name of names) if ((await load(join(dir, name)).catch(() => undefined))?.from.cwd === cwd) return join(dir, name);
	if (!names[0]) throw new Error(SAY.noFile);
	return join(dir, names[0]);
}

// ---- What the new chat starts with ----

/** The facts that go along: of a skill not in force only the name is told, once. */
const taken = ({ facts, frontier }: Handoff): Facts => ({ ...facts, skills: facts.skills.filter((s) => frontier?.skills.includes(s.name)) });

/** The frontier as the new chat holds it: the files are in its first message, the model is the one it runs on. */
export function heldFrom({ frontier }: Handoff): Stored | undefined {
	if (!frontier) return undefined;
	const { files: _files, model: _model, ...rest } = frontier;
	return { frontier: rest, changes: [], rewrote: false };
}

/** The first message of the new chat. `model`: the one asked for, where the chat is on it. */
export function openingText(h: Handoff, now: { carried: readonly Carried[]; local: readonly string[]; model?: string }): string {
	if (!handoff) throw new Error("handoff-compaction is not installed");
	const { emptyFrontier, factsText, wakeText } = handoff;
	const f = h.frontier ?? emptyFrontier();
	const part = (head: string, rows: readonly string[]) => (rows.length > 0 ? [[head, ...rows].join("\n")] : []);
	const facts = [
		factsText(h.facts, f, { id: "", record: `session://${h.from.session}`, sub: false, carried: now.carried, local: now.local }),
		...part(h.beside ? TEXT.besideHead : TEXT.stoppedHead, h.jobs.map((j) => `- ${j.id} ${j.type}: ${j.label}`)),
		...part(TEXT.unreadHead, h.unread.map((line) => `- ${line}`)),
		...part(TEXT.replyHead, h.reply ? [h.reply] : []),
	].join("\n\n");
	return wakeText(TEXT.head(h), f, facts, [], now.model && TEXT.model(now.model));
}

// ---- omp ----

/** The row of the opening. */
type Opening = { from: string; stored: Stored; said: number; files: string[]; kept: string[]; jobs: string[]; model?: string; file: string };
type Mode = { session?: { clearQueue?(options: { forInterrupt: true }): { steering: Sent[]; followUp: Sent[] } }; reloadTodos?(): Promise<void> };
type Ctx = Omit<HandoffCtx, "ui" | "models" | "sessionManager" | "getAsyncJobSnapshot"> & {
	abort(): void;
	modelRegistry: Account["modelRegistry"];
	models: HandoffCtx["models"] & Account["models"];
	getAsyncJobSnapshot(): { running: Job[]; delivery?: { queued: number; delivering: boolean } } | null;
	sessionManager: HandoffCtx["sessionManager"] & Omit<Account["sessionManager"], "getHeader"> & {
		getSessionFile(): string | undefined;
		getSessionName(): string | undefined;
		getHeader(): { titleSource?: "auto" | "user" } | null;
		/** Not in omp's public type. */
		setSessionName(name: string, source: "auto" | "user"): Promise<boolean>;
	};
	ui: HandoffCtx["ui"] & Pick<Account["ui"], "notify"> & {
		select(title: string, options: (string | { label: string; description?: string })[], more?: { signal: AbortSignal }): Promise<string | undefined>;
		setWidget(key: string, lines: string[] | undefined): void;
		getEditorText(): string;
		setEditorText(text: string): void;
		onTerminalInput(handler: (data: string) => { consume: true } | undefined): () => void;
	};
};
type CommandCtx = Ctx & {
	newSession(options: { parentSession?: string; setup(): Promise<void> }): Promise<{ cancelled: boolean }>;
	switchSession(path: string): Promise<{ cancelled: boolean }>;
};
type Api = {
	on(event: string, handler: (event: never, ctx: Ctx) => unknown): void;
	registerCommand(name: string, command: { description: string; handler(args: string, ctx: CommandCtx): Promise<void> }): void;
	registerMessageRenderer(type: string, draw: (message: { details: Opening }, options: { expanded: boolean }, theme: Theme) => unknown): void;
	appendEntry(type: string, data: unknown): void;
	sendMessage(message: { customType: string; content: string; display: true; details: Opening; attribution: "agent" }, options: { triggerTurn: boolean }): void;
	sendUserMessage(content: string | Block[], options?: { deliverAs: "followUp" }): Promise<void>;
	pi: { getAgentDir(): string; InteractiveMode?: { prototype: { interceptInput?: (this: Mode, handler: unknown) => () => void } } };
} & Pick<HandoffApi, "getActiveTools" | "setModel" | "getThinkingLevel" | "setThinkingLevel"> & ReloadApi;

/** One `/handoff`, from its typing to the new chat. */
type Run = {
	words: string;
	images?: Image[];
	beside: boolean;
	again: boolean;
	account?: number;
	session: string;
	stop: AbortController;
	/** The question what to do about all that runs. */
	dialog?: AbortController;
	/** The user answered it. */
	waits?: boolean;
	now?: boolean;
	/** The model is writing: what the user sends from here on is for the new chat. */
	writing?: boolean;
	switching?: boolean;
	later: Sent[];
};

const ESC = /^\x1b(\[27(;1(:1)?)?u)?$/;
const jobsOf = (ctx: Ctx): Job[] => (ctx.getAsyncJobSnapshot()?.running ?? []).map(({ id, type, label }) => ({ id, type, label }));
const turning = (ctx: Ctx) => !ctx.isIdle() || ctx.hasPendingMessages();
const spoken = (branch: readonly Entry[]) => branch.filter((e) => e.type === "message" || e.type === "custom_message").length;

export default async function (pi: Api) {
	if (!handoff) return;
	const {
		applyCall, argsFor, ASK_MS, canvas, EFFORT, emptyFrontier, factsOf, KEEP, keptSaid, loadKit, localNames, localRoot, marksOf,
		modelsNamed, NAME, openIn, Rows, readCarried, SIDE_MARK, sizesFor, TAKEN, textOf, turnIn, upgraded,
	} = handoff;
	const localOf = (ctx: Ctx) => localRoot(ctx.localProtocolOptions.getArtifactsDir?.(), ctx.sessionManager.getSessionId());
	/** The text of the last thing the model said to the user. */
	const replyOf = (branch: readonly Entry[]) =>
		branch.map((e) => (e.type === "message" && e.message?.role === "assistant" ? textOf(e.message.content).trim() : "")).findLast((text) => text !== "");
	let run: Run | undefined;
	/** The context of the newest event: a command's own is a snapshot. */
	let live: Ctx | undefined;
	/** The images of the `/handoff` on its way to the command. */
	let images: Image[] | undefined;
	/** The prompt of the side turn under way. */
	let asking: string | undefined;

	const kit: Kit | undefined = await loadKit().catch(() => undefined);
	if (kit) {
		const flipped = new Set<string>();
		const turned = kit.signal(0);
		pi.registerMessageRenderer(OPENING, ({ details: d }, { expanded }, theme) =>
			canvas(
				kit,
				theme,
				(width) => {
					turned();
					const rows = new Rows(kit, theme, width, (key, kind) => openIn(flipped, `${d.file}${expanded}`, key, expanded && kind === "item"));
					const stored = upgraded(d.stored);
					const about = [`from ${d.from}`, d.model && `on ${d.model}`].filter(Boolean).join(" · ");
					rows.head("Took over", [theme.style("muted", about)], isFrontier(stored.frontier) ? rows.held(stored.frontier) : SAY.bare);
					if (expanded) {
						rows.frontier(stored);
						rows.rule();
						if (d.said > 0) rows.say("messages", theme.style("text", `${d.said}, whole`));
						if (d.files.length > 0) rows.more("files", theme.style("text", `${d.files.length} touched`), d.files);
						if (d.kept.length > 0) rows.say("skills", theme.style("text", `kept ${d.kept.join(", ")}`));
						if (d.jobs.length > 0) rows.more("ran there", theme.style("warning", String(d.jobs.length)), d.jobs);
						rows.say("file", theme.style("dim", d.file));
					}
					return rows.lines;
				},
				(key) => {
					turnIn(flipped, `${d.file}${expanded}`, key);
					turned.set(turned.peek() + 1);
				},
			),
		);
	}

	/** omp's screen object, which has the calls the extension API lacks. */
	const screenOf = (ctx: Ctx) => (ctx.mode === "tui" ? findScreen<Mode>(pi, ctx) : undefined);

	/** The level the user chose, `auto` where thinking-harder has set another for the turn. */
	const effortOf = (branch: readonly Entry[]) => {
		const last = branch.findLast((e) => e.type === "thinking_level_change" || e.customType === EFFORT);
		return last?.customType === EFFORT ? "auto" : (last?.configured ?? pi.getThinkingLevel());
	};

	// ---- The old chat ----

	const running = (ctx: Ctx): string[] => [...(turning(ctx) ? [SAY.turn] : []), ...jobsOf(ctx).map(named)];

	/** Asks what to do about all that runs; it closes by itself once nothing does. */
	const choose = async (ui: Ctx["ui"], ctx: Ctx, own: Run) => {
		if (own.dialog) return;
		const dialog = new AbortController();
		own.dialog = dialog;
		const answer = await ui.select(SAY.runs(running(ctx)), [{ label: SAY.wait }, { label: SAY.now, description: SAY.nowMeans }, { label: SAY.cancel }], { signal: AbortSignal.any([dialog.signal, own.stop.signal]) });
		own.dialog = undefined;
		if (dialog.signal.aborted || own.stop.signal.aborted) return;
		if (answer === SAY.wait) own.waits = true;
		else if (answer === SAY.now) own.now = true;
		else own.stop.abort(new Dropped());
	};

	/** Until nothing runs in the chat, or the user goes on without what does. */
	const free = async (ui: Ctx["ui"], ctx: Ctx, own: Run) => {
		try {
			for (let calm = 0; ; await sleep(100)) {
				own.stop.signal.throwIfAborted();
				const what = running(ctx);
				if (own.now) break;
				const delivery = ctx.getAsyncJobSnapshot()?.delivery;
				if (what.length === 0 && !delivery?.queued && !delivery?.delivering) {
					// Nothing ran to begin with.
					if (!own.waits && !own.dialog) break;
					calm ||= Date.now();
					if (Date.now() - calm > CALM_MS) break;
					continue;
				}
				calm = 0;
				if (own.waits) ui.setWidget(COMMAND, what.length > 0 ? [SAY.waits(what)] : undefined);
				else if (!own.dialog) void choose(ui, ctx, own);
			}
		} finally {
			own.dialog?.abort();
			ui.setWidget(COMMAND, undefined);
		}
		if (!own.now || !turning(ctx)) return;
		if (ctx.hasPendingMessages()) {
			const session = screenOf(ctx)?.session;
			if (typeof session?.clearQueue !== "function") throw new Error(SAY.queued);
			const { steering, followUp } = session.clearQueue({ forInterrupt: true });
			own.later.push(...[...steering, ...followUp].map(({ text, images }) => ({ text, images })));
		}
		ctx.abort();
		if (!(await until(() => ctx.isIdle(), STOP_MS))) throw new Error(SAY.noStop);
	};

	/** The frontier brought up to date in a side turn, which neither chat keeps. The old chat's own stays as it was: its model never sees this one. */
	const ask = async (ui: Ctx["ui"], ctx: Ctx, own: Run, held: Frontier | undefined, stopped: readonly Job[]) => {
		const late = AbortSignal.timeout(ASK_MS);
		const owner = { sessionId: ctx.sessionManager.getSessionId(), parentId: ctx.sessionManager.getBranch().at(-1)?.id ?? null };
		const prompt = TEXT.ask(own.words, argsFor(held, false), stopped);
		let answer: Answer | undefined;
		asking = prompt;
		own.writing = !own.beside;
		ui.setStatus(COMMAND, SAY.writing);
		const listening = ui.onTerminalInput((data) => {
			if (!ESC.test(data) || ui.getEditorText()) return undefined;
			own.stop.abort(new Dropped());
			return { consume: true };
		});
		try {
			await ctx.runEphemeralTurn({
				promptText: prompt,
				signal: AbortSignal.any([own.stop.signal, late]),
				onUsage(message) {
					answer = message;
					const { api, provider, model, usage, stopReason } = message;
					ctx.sessionManager.appendModelUsage?.({ purpose: KEEP, api, provider, model, usage, stopReason }, owner);
				},
			});
		} catch (error) {
			own.stop.signal.throwIfAborted();
			throw late.aborted ? new Error(SAY.late(ASK_MS)) : error;
		} finally {
			listening();
			asking = undefined;
			ui.setStatus(COMMAND, undefined);
		}
		// A reply cut off at its token limit may hold half a call.
		const calls = answer && !["error", "aborted", "length"].includes(answer.stopReason) ? answer.content.filter((b) => b.type === "toolCall" && b.name === NAME) : [];
		if (calls.length === 0) throw new Error(SAY.noCall);
		let frontier = held ?? emptyFrontier();
		const unread: string[] = [];
		let model: string | undefined;
		for (const call of calls) {
			const applied = applyCall(frontier, call.arguments);
			frontier = applied.frontier;
			unread.push(...applied.unread);
			model = applied.model ?? model;
		}
		return { frontier, unread, model };
	};

	/** Everything of this chat the new one starts from; undefined when the chat went on meanwhile. */
	const gather = async (ui: Ctx["ui"], ctx: Ctx, own: Run): Promise<Handoff | undefined> => {
		const { sessionManager: chat, model } = ctx;
		const branch = [...chat.getBranch()];
		const { held } = marksOf(branch);
		const facts = factsOf(branch, false, ctx.cwd);
		if (!isFrontier(held) && facts.said.length === 0) throw new Error(SAY.empty);
		const jobs = jobsOf(ctx);
		const current = model && idOf(model);
		let to = held?.model && held.model.from === current ? held.model.id : undefined;
		let made: { frontier: Frontier; unread: string[] } | undefined;
		if (model && sizesFor(model, false) && pi.getActiveTools().includes(NAME)) {
			const answer = await ask(ui, ctx, own, held, own.beside ? [] : jobs);
			made = answer;
			if (answer.model !== undefined) {
				const ids = modelsNamed(answer.model, ctx.models.list(), model.provider).map(idOf);
				if (ids.length !== 1) throw new Error(ids.length === 0 ? SAY.noModel(answer.model) : SAY.manyModels(answer.model, ids));
				to = ids[0];
			}
			if (!own.beside && !own.now && (turning(ctx) || spoken(chat.getBranch()) !== spoken(branch))) return undefined;
		} else ui.notify(SAY.noTool(model?.name ?? current ?? "No model"), "warning");
		const frontier = made?.frontier ?? held;
		return {
			version: 1,
			made: new Date().toISOString(),
			from: { engine: "omp", session: chat.getSessionId(), file: chat.getSessionFile(), name: chat.getSessionName(), nameSource: chat.getHeader()?.titleSource, cwd: ctx.cwd, local: localOf(ctx) },
			beside: own.beside,
			...(isFrontier(frontier) ? { frontier } : {}),
			updated: made !== undefined,
			unread: made?.unread ?? [],
			...(made ? {} : { reply: replyOf(branch) }),
			facts: { ...facts, said: keptSaid(facts.said), files: facts.files.slice(0, LISTED), commands: facts.commands.slice(0, LISTED) },
			jobs,
			model: to ?? current,
			asked: to !== undefined && to !== current,
			effort: effortOf(branch),
			messages: [],
		};
	};

	// ---- The new chat ----

	/** Makes the session on the screen the one that took over: its frontier, facts, todos, name and `local://` files. */
	const adopt = async (ctx: Ctx, h: Handoff) => {
		pi.appendEntry(TAKEN, taken(h));
		const held = heldFrom(h);
		if (held) pi.appendEntry(KEEP, held);
		if (h.facts.todos.length > 0) pi.appendEntry("user_todo_edit", { phases: h.facts.todos });
		if (h.from.name) await ctx.sessionManager.setSessionName(h.beside ? `${h.from.name} (branch)` : h.from.name, h.from.nameSource ?? "auto");
		// What omp spills there is the old chat's tool output.
		await cp(h.from.local, localOf(ctx), { recursive: true, filter: (path) => !/\/\d+\.log$/.test(path) }).catch((error: unknown) => {
			if (!(error instanceof Error && "code" in error && error.code === "ENOENT")) ctx.ui.notify(SAY.local(messageOf(error)), "warning");
		});
	};

	/** Starts the work: the model and its effort, the opening, the user's messages. */
	const begin = async (ctx: Ctx, h: Handoff, file: string) => {
		let on = ctx.model && idOf(ctx.model);
		if (h.model && h.model !== on) {
			const to = ctx.models.list().find((m) => idOf(m) === h.model);
			if (to && (await pi.setModel(to).catch(() => false))) on = h.model;
			else ctx.ui.notify(SAY.modelStays(h.model), "warning");
		}
		if (h.effort) pi.setThinkingLevel(h.effort);
		const root = localOf(ctx);
		const [carried, local] = await Promise.all([readCarried(h.frontier?.files ?? [], ctx, root, AbortSignal.timeout(START_MS)), localNames(root)]);
		const model = h.asked && on === h.model ? on : undefined;
		const [first, ...rest] = h.messages;
		pi.sendMessage(
			{
				customType: OPENING, content: openingText(h, { carried, local, model }), display: true, attribution: "agent",
				details: {
					from: h.from.name ? `“${h.from.name}”` : h.from.session, stored: heldFrom(h) ?? { frontier: emptyFrontier(), changes: [], rewrote: false }, said: h.facts.said.length,
					files: h.facts.files.map(({ path, tag }) => `${tag} ${path}`), kept: taken(h).skills.map((s) => s.name), jobs: h.jobs.map((j) => `${j.id}  ${j.label}`), model, file,
				},
			},
			{ triggerTurn: first === undefined },
		);
		if (!first) return;
		// The opening is stored a moment later, and the message must stand behind it.
		await until(() => ctx.sessionManager.getBranch().some((e) => e.customType === OPENING), STOP_MS);
		const contentOf = ({ text, images }: Sent) => (images?.length ? [{ type: "text", text }, ...images] : text);
		const sent = (going: Promise<void>) => going.catch((error: unknown) => ctx.ui.notify(SAY.lost(messageOf(error)), "warning"));
		// It settles with the turn it starts.
		void sent(pi.sendUserMessage(contentOf(first)));
		if (rest.length > 0) await until(() => !ctx.isIdle(), STOP_MS);
		for (const message of rest) await sent(pi.sendUserMessage(contentOf(message), { deliverAs: "followUp" }));
	};

	/** The home of the account named, once omp was seen to start there on that model; a used-up limit is the user's to weigh. */
	const homeOf = async (ui: Ctx["ui"], ctx: Ctx, own: Run, model = ctx.model && idOf(ctx.model)) => {
		if (own.account === undefined) return undefined;
		ui.setStatus(COMMAND, SAY.trying(own.account));
		try {
			const home = await accountHome(own.account);
			const { problem, limit } = await tryStart(pi, ctx, { home, model });
			if (problem !== undefined) throw new Error(SAY.account(own.account, problem));
			if (limit !== undefined && (await ui.select(SAY.limit(own.account, limit), [SAY.anyway, SAY.cancel], { signal: own.stop.signal })) !== SAY.anyway) throw new Dropped();
			return home;
		} finally {
			ui.setStatus(COMMAND, undefined);
		}
	};

	const openWindow = async (ctx: Ctx, h: Handoff, file: string, home: string) => {
		const binary = process.env.CROSSCHAT_BIN || join(process.env.CROSSCHAT_HOME || join(homedir(), ".local/share/crosschat"), "bin/crosschat");
		if (!existsSync(binary)) throw new Error(SAY.noCrosschat(file));
		const name = `${h.from.name ?? "handoff"} (branch)`;
		await promisify(execFile)(binary, ["new", "--engine", "omp", "--home", home, "--directory", h.from.cwd, "--name", name, "--env", `${START}=${file}`], { cwd: h.from.cwd, timeout: START_MS });
		ctx.ui.notify(SAY.opened(name, file), "info");
	};

	const go = async (cmd: CommandCtx, ctx: Ctx, own: Run) => {
		const { ui } = cmd;
		let file: string | undefined;
		try {
			let h: Handoff | undefined;
			const on = ctx.model && idOf(ctx.model);
			const home = await homeOf(ui, ctx, own);
			if (own.again) h = { ...(await load(await newest(own.session, ctx.cwd))), beside: own.beside };
			do {
				if (!own.beside) await free(ui, ctx, own);
				h ??= await gather(ui, ctx, own);
				// The chat went on: it is waited for as before, unasked.
				own.waits = true;
				own.writing = false;
			} while (!h);
			if (h.model !== on) await homeOf(ui, ctx, own, h.model);
			const words: Sent[] = [...(own.words || own.images?.length ? [{ text: own.words, images: own.images }] : []), ...own.later];
			if (words.length > 0 || !own.again) h.messages = words;
			file = await save({ ...h, made: new Date().toISOString() });
			own.stop.signal.throwIfAborted();
			// The new chat gets what the file holds, whichever window it opens in.
			h = await load(file);
			if (own.beside) {
				await openWindow(ctx, h, file, home ?? pi.pi.getAgentDir());
				return;
			}
			own.switching = true;
			ui.setStatus(COMMAND, SAY.starting);
			if (home !== undefined) {
				// It returns only where this window kept its omp.
				throw new Error(await startOMP(pi, ctx, { home, session: null, model: h.model, effort: h.effort, env: { [START]: file } }));
			}
			const was = ctx.sessionManager.getSessionFile();
			const from = h;
			try {
				if ((await cmd.newSession({ parentSession: was, setup: () => adopt(ctx, from) })).cancelled) throw new Error(SAY.notSwitched);
				await begin(ctx, from, file);
			} catch (error) {
				if (was && ctx.sessionManager.getSessionId() !== own.session) await cmd.switchSession(was);
				throw error;
			}
		} catch (error) {
			const dropped = error instanceof Dropped;
			ui.notify([dropped ? SAY.stopped : SAY.failed(messageOf(error)), file && SAY.kept].filter(Boolean).join(" "), dropped ? "info" : "warning");
			const back = own.later.length > 0 ? own.later.map((m) => m.text).join("\n\n") : own.words;
			if (back && !own.beside && !ui.getEditorText() && ctx.sessionManager.getSessionId() === own.session) ui.setEditorText(own.later.length > 0 ? back : `/handoff ${back}`);
		} finally {
			ui.setStatus(COMMAND, undefined);
			if (run === own) run = undefined;
		}
	};

	pi.registerCommand(COMMAND, {
		description: SAY.command,
		async handler(args, cmd) {
			const asked = typed(`/handoff ${args}`);
			const ctx = live ?? cmd;
			const sent = images;
			images = undefined;
			if (!asked || ctx.agent.kind !== "main") return;
			if (run) {
				if (run.writing || run.switching || run.beside) cmd.ui.notify(SAY.busy, "info");
				else {
					if (asked.words) run.words = asked.words;
					if (asked.account !== undefined && asked.account !== run.account) cmd.ui.notify(SAY.accountStays, "warning");
					if (sent) run.images = sent;
					run.waits = false;
				}
				return;
			}
			run = { ...asked, images: sent, session: ctx.sessionManager.getSessionId(), stop: new AbortController(), later: [] };
			// A new session waits for the command that asks for it to end.
			void go(cmd, ctx, run);
		},
	});

	// omp runs its own command of a name before an extension's: the words are turned over to ours before it looks.
	pi.on("input", ({ text, images: sent }: { text: string; images?: Image[] }, ctx) => {
		if (ctx.agent.kind !== "main") return undefined;
		live = ctx;
		const asked = typed(text);
		if (asked) {
			images = sent;
			return { text: `/${COMMAND} ${text.trim().slice("/handoff".length).trim()}`.trim() };
		}
		if (!run?.writing || text.startsWith("/")) return undefined;
		run.later.push({ text, images: sent });
		ctx.ui.notify(SAY.later, "info");
		return { handled: true };
	});

	// The user went elsewhere by himself.
	for (const event of ["session_switch", "session_clear", "session_branch", "session_tree"])
		pi.on(event, (_event, ctx) => {
			live = ctx;
			if (run && !run.switching) run.stop.abort(new Dropped());
		});

	pi.on("session_start", (_event, ctx) => {
		const file = process.env[START];
		if (ctx.agent.kind !== "main" || !file) return;
		live = ctx;
		// Of this chat alone, not of an omp started from it.
		delete process.env[START];
		// After omp has drawn its screen.
		ctx.setTimeout(async () => {
			try {
				const h = await load(file);
				await adopt(ctx, h);
				await screenOf(ctx)?.reloadTodos?.();
				await begin(ctx, h, file);
			} catch (error) {
				ctx.ui.notify(SAY.unstarted(messageOf(error)), "warning");
			}
		}, 0);
	});

	// omp's text before a side turn forbids every tool; the message stays, since it marks where the cached part ends.
	pi.on("context", ({ messages }: { messages: { role: string; content: string | Block[] }[] }) => {
		const prompt = asking;
		const at = prompt === undefined ? -1 : messages.findIndex((m, i) => m.role === "developer" && textOf(m.content).includes(SIDE_MARK) && textOf(messages[i + 1]?.content).startsWith(prompt));
		return at < 0 ? undefined : { messages: messages.map((m, i) => (i === at ? { ...m, content: [{ type: "text", text: TEXT.side }] } : m)) };
	});
}
