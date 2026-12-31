// `/pfm:reload`: the chat goes on in the same window under another account, model, effort or cache length, or comes back
// as it is on the newest omp. Typed, code alone does it; `pfm chat reload` in a shell asks for the same over a socket.
// Installed by `pfm install` as {omp home}/extensions/professor-reload.ts; edit the
// source in the Professor clone (pfm/internal/installer/assets/omp/), never the copy.
//
// It adds no word to what a model reads. The words of the request are read by pfm (`pfm internal omp-reload`), which
// knows the accounts.
//
// A restart is omp's own `/restart`, which replaces the process and goes on with the cut turn and the sub-agents, sent
// to another agent directory. `startOMP` is that step for any extension of Professor's.
import { execFile, spawn } from "node:child_process";
import { existsSync } from "node:fs";
import { chmod, mkdir, open, readFile, realpath, rename, rm, writeFile } from "node:fs/promises";
import { createServer, type Server, type Socket } from "node:net";
import { homedir, tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { type Draft, findScreen, quotas, STASH, type UsageReport } from "./professor-ui.ts";

// The parts of omp this file uses. omp ships no types an installed file can import.
type Model = { id: string; provider: string };
type Content = string | { type: string; text?: string }[];
type Message = { role: string; attribution?: string; customType?: string; content?: Content; display?: boolean; details?: unknown };
type Queued = { text: string; images?: { type: string }[] };
type Job = { id: string; type: string; label?: string; agentId?: string; ownerId?: string };
type Session = {
	isDisposed: boolean; isBashRunning?: boolean; isCompacting?: boolean;
	configuredThinkingLevel(): string | undefined;
	clearQueue(): { steering: Queued[]; followUp: Queued[] };
	agent: { peekSteeringQueue(): readonly Message[]; peekFollowUpQueue(): readonly Message[]; replaceQueues(steering: Message[], followUp: Message[]): void };
	getAsyncJobTree?(): { running: Job[] } | null;
};
type Manager = {
	getSessionId(): string; getSessionFile(): string | undefined; isSessionOnDisk(): boolean; getCwd(): string;
	getHeader(): { titleSource?: string; parentSession?: string } | undefined | null; getEntries(): readonly { type: string }[];
};
/** omp's screen object, where the extension API has no call: its `/restart`, and the draft with its images and pastes. */
export type Screen = {
	session: Session; sessionManager: Manager; isShuttingDown?: boolean; onInputCallback?: unknown;
	composer: { richText(): readonly unknown[]; pendingImages: readonly unknown[]; pendingImageLinks: readonly unknown[]; setRichText(...draft: Draft): void };
	restart(): Promise<void>; stop(): void;
};
export type Chat = {
	mode: string; agent: { kind: "main" | "sub"; id: string };
	model?: Model; models: { resolve(spec: string): Model | undefined };
	modelRegistry: {
		getApiKey(model: Model): Promise<string | undefined>; getProviderBaseUrl?(provider: string): string | undefined;
		authStorage?: {
			oauth?: { identity?(provider: string, session: string): { accountId?: string; orgId?: string; email?: string } | undefined };
			usage?: { reports?(options: object): Promise<UsageReport["reports"] | null> };
		};
	};
	isIdle(): boolean;
	getAsyncJobSnapshot(): { delivery?: { queued: number; delivering: boolean } } | null;
	sessionManager: Manager;
	ui: {
		onTerminalInput(handler: (data: string) => { consume: true } | undefined): () => void;
		notify(text: string, type: "info" | "warning" | "error"): void;
		select(title: string, options: string[], more?: { signal: AbortSignal }): Promise<string | undefined>;
		setWidget(key: string, lines: string[] | undefined, options?: { placement: "aboveEditor" }): void;
	};
};
type Deliver = { deliverAs?: "steer" | "followUp"; attribution?: "agent" };
export type Api = {
	on(event: string, handler: (event: never, chat: Chat) => unknown): void;
	events: { emit(channel: string, data: unknown): void };
	registerCommand(name: string, command: { description: string; handler(words: string, chat: Chat): Promise<void> }): void;
	setModel(model: Model): Promise<boolean>;
	setThinkingLevel(level: string): void;
	getSessionName(): string | undefined;
	setSessionName(name: string): Promise<void>;
	sendUserMessage(content: Content, options?: Deliver): Promise<void>;
	sendMessage(message: object, options?: Deliver & { triggerTurn?: boolean }): void;
	pi: { getAgentDir(): string; VERSION?: string; InteractiveMode?: { prototype: { interceptInput?: (this: never, handler: unknown) => () => void } } };
	logger: { warn(text: string): void };
};

/** What a chat starts with. A field left out keeps what this chat has. */
export type Start = {
	/** The agent directory of the account, from `accountHome`. */
	home?: string;
	/** The session file to go on with; null starts a new chat. */
	session?: string | null;
	/** As omp names a model: `provider/id`, or what `/model` takes. */
	model?: string;
	effort?: string;
	cache?: "1h" | "5m";
	/** The new chat's name. */
	name?: string;
	/** Set for the new omp over this one's environment. */
	env?: Record<string, string>;
	/** Sent one after another once the chat runs. */
	then?: string[];
	/** Said on the screen once the chat runs. */
	say?: string;
	/** A conversation pfm's lists no longer show, once the chat runs. */
	hide?: string;
};
/** A reload as pfm read it (`chatrouter.OMPOrder`). */
type Order = {
	account?: number; home?: string; model?: string; effort?: string; cache?: "1h" | "5m";
	new?: boolean; hide?: boolean; force?: boolean; then?: string[];
	/** The chat's own shell asked: its answer has to reach the model before the chat restarts. */
	calling?: boolean;
};
/** What a restarted omp takes over from the one before it. */
type Handover = Start & { home: string; draft: Draft; stash?: Draft; /** The chat the stash lies with. */ from?: string; steering: (Queued | Message)[]; followUp: (Queued | Message)[]; at: number };
/** What a trial start found out. `problem` rules the start out, `limit` is a used-up window. */
export type Trial = { problem?: string; limit?: string; /** Tells the login of the model's provider from another. */ login?: string };

const NAME = "professor-reload";
const TRIAL = "PFM_OMP_TRIAL"; // names the file a trial start writes its answer to
const TRIAL_MS = 45_000;
const FRESH_MS = 60_000; // how long a trial's answer holds
const SETTLE_MS = 1_200; // how long a tool may take to end by itself before the user is asked about it
const CALM_MS = 1_500; // a finished job's result reaches the chat a moment after the job is gone
const POLL_MS = 200;
const READY_MS = 60_000;
const ORPHAN_MS = 120_000; // a handover of a new chat, named by its process, is another's after this
const HARMLESS: Record<string, true> = { wait: true, task: true }; // omp goes on with what these wait for
const FOLDER = join(homedir(), ".cache/professor");
const WAIT = "Wait until it is done, then go on by itself";
const NOW = "Go now and stop it";
const STAY = "Stay as it is";
const oneLine = (text: string) => text.replace(/\s+/g, " ").trim();
const reason = (error: unknown) => oneLine(error instanceof Error ? error.message : String(error));
/** What a process that ended wrote last: its error alone, where Bun prints the source and the calls around it. */
const lastWords = (stderr: string) => {
	const text = Bun.stripANSI(stderr);
	return oneLine(/^(?:error|\w*Error): .+$/m.exec(text)?.[0] ?? text).slice(-400);
};

// ── pfm ─────────────────────────────────────────────────────────────────────

function pfm(...args: string[]): Promise<string> {
	const binary = process.env.PFM_BIN || join(homedir(), ".local/bin/pfm");
	const { promise, resolve, reject } = Promise.withResolvers<string>();
	execFile(binary, ["internal", "omp-reload", ...args], { timeout: 15_000 }, (error, stdout, stderr) => {
		if (error) reject(new Error(stderr.trim() || reason(error)));
		else resolve(stdout);
	});
	return promise;
}
const read = async (words: string): Promise<Order> => JSON.parse(await pfm("read", words)) as Order;

/** The agent directory of an omp account of pfm's; rejects with the reason for one that is not set up. */
export const accountHome = async (account: number): Promise<string> => (await read(`--account ${account}`)).home!;

// ── the start ───────────────────────────────────────────────────────────────

/** omp's command and the flags this chat was started with, less those that name a session, a model or an account. */
async function launch(cwd: string): Promise<{ command: string[]; flags: string[] }> {
	// Loaded here, not at the top: an omp that moved these modules then costs the reload alone, not the whole file.
	const { restartArgv } = await import("@oh-my-pi/pi-coding-agent/cli/flag-tables");
	const { buildResumeArgv } = await import("@oh-my-pi/pi-coding-agent/utils/program-resume");
	const flags: string[] = restartArgv(process.argv.slice(2), { "--model": true, "--provider": true, "--thinking": true, "--profile": true, "--cwd": true });
	const command: string[] = buildResumeArgv(undefined, cwd, { launchArgs: [] });
	const profile = command.indexOf("--profile");
	return { command: profile < 0 ? command : command.slice(0, profile), flags };
}

/** The environment of an omp on `home`; a profile's name would win over the directory. */
function environment(home: string): NodeJS.ProcessEnv {
	const { OMP_PROFILE: _, PI_PROFILE: __, ...rest } = process.env;
	return { ...rest, PI_CODING_AGENT_DIR: home };
}

/**
 * Starts the newest omp on that home beside this one, without a chat or a screen, and has it say whether the model is
 * there, logged in and within its limits. So whatever can keep it from starting shows while this chat still runs.
 */
export async function tryStart(pi: Api, chat: Chat, start: Start): Promise<Trial> {
	const home = start.home ?? pi.pi.getAgentDir();
	if (!existsSync(home)) return { problem: `${home} does not exist` };
	const { command, flags } = await launch(chat.sessionManager.getCwd());
	const answer = join(tmpdir(), `${NAME}-${process.pid}-${Date.now()}.json`);
	const own = fileURLToPath(import.meta.url.replace(/\?.*$/, ""));
	const model = start.model ?? (chat.model ? `${chat.model.provider}/${chat.model.id}` : "");
	const [binary, ...rest] = [...command, ...flags, "--mode", "rpc", "--no-session", "-e", own];
	const env = { ...environment(home), [TRIAL]: JSON.stringify({ answer, model }), CROSSCHAT_OFF: "1", HERDR_ENV: "" };
	const child = spawn(binary!, rest, { cwd: chat.sessionManager.getCwd(), env, stdio: ["pipe", "ignore", "pipe"] });
	let said = "";
	child.stderr.on("data", (data) => {
		said = (said + data).slice(-2_000);
	});
	const { promise: ended, resolve: end } = Promise.withResolvers<string>();
	child.on("error", (error) => end(reason(error)));
	child.on("close", (code) => end(lastWords(said) || `it ended with status ${code}`));
	const slow = new AbortController();
	try {
		const failed = await Promise.race([ended, Bun.sleep(TRIAL_MS).then(() => `it did not start within ${TRIAL_MS / 1_000} seconds`), watch(answer, slow.signal)]);
		const written = await readFile(answer, "utf8").catch(() => "");
		if (written) return JSON.parse(written) as Trial;
		return { problem: `omp does not start: ${failed}` };
	} finally {
		slow.abort();
		child.kill();
		await rm(answer, { force: true });
	}
}
async function watch(file: string, stop: AbortSignal): Promise<string> {
	while (!stop.aborted && !existsSync(file)) await Bun.sleep(50);
	return "";
}

/** The other end of `tryStart`, inside the omp it started. */
async function answerTrial(pi: Api, chat: Chat): Promise<void> {
	const { answer, model: spec } = JSON.parse(process.env[TRIAL]!) as { answer: string; model: string };
	const say = async (trial: Trial) => {
		await writeFile(`${answer}.part`, JSON.stringify(trial), { mode: 0o600 });
		await rename(`${answer}.part`, answer);
	};
	try {
		if (!spec) return await say({});
		const model = chat.models.resolve(spec);
		if (!model || !(await chat.modelRegistry.getApiKey(model)))
			return await say({ problem: `no login for ${spec}, or no such model: open omp there and use /login` });
		const reports = await chat.modelRegistry.authStorage?.usage
			?.reports?.({ baseUrlResolver: (provider: string) => chat.modelRegistry.getProviderBaseUrl?.(provider), signal: AbortSignal.timeout(10_000) })
			.catch((error) => void pi.logger.warn(`${NAME}: limits not read: ${reason(error)}`));
		await say({ login: loginOf(chat, model), limit: usedUp({ reports: reports ?? [] }, model, Date.now()) });
	} catch (error) {
		await say({ problem: reason(error) });
	}
}

const loginOf = (chat: Chat, { provider }: Model): string | undefined => {
	const login = chat.modelRegistry.authStorage?.oauth?.identity?.(provider, chat.sessionManager.getSessionId());
	return login && Bun.hash([login.accountId ?? login.email, login.orgId].join()).toString(36);
};

/** The window that keeps `model` from answering, in words; a window of one model family counts for that family alone. */
export function usedUp(report: UsageReport, model: Model, now: number): string | undefined {
	const reports = report.reports?.map((one) => ({ ...one, limits: one.limits?.filter(({ scope }) => !scope?.tier || model.id.includes(scope.tier.toLowerCase())) }));
	const full = quotas({ reports }, model.provider).filter(({ percent, resetsAt }) => percent >= 100 && (!resetsAt || resetsAt > now));
	const last = full.sort((a, b) => b.resetsAt - a.resetsAt)[0];
	if (!last) return undefined;
	const hours = Math.ceil((last.resetsAt - now) / 3_600_000);
	return `its ${last.label} limit is used up${last.resetsAt ? `, for ${hours > 48 ? `${Math.round(hours / 24)} days` : `${hours} h`} more` : ""}`;
}

const handoverOf = (session: string | null) => join(FOLDER, `omp-reload-${session ?? `new-${process.pid}`}.json`);

/**
 * Starts omp anew in this window: on an account's home, with this chat, another session file or a new chat. The draft,
 * the queued messages and the draft set aside go along. It returns only when the start did not happen, with the reason,
 * and the chat is then as it was. `tryStart` first: past this call only the terminal can say why omp did not start.
 */
export async function startOMP(pi: Api, chat: Chat, start: Start): Promise<string> {
	const screen = findScreen<Screen>(pi, chat);
	if (typeof screen?.restart !== "function" || typeof screen.stop !== "function") return "this omp has no restart Professor knows";
	if (screen.isShuttingDown) return "omp is closing";
	const manager = screen.sessionManager;
	const home = start.home ?? pi.pi.getAgentDir();
	const saved = start.session === undefined ? (manager.isSessionOnDisk() ? manager.getSessionFile() : undefined) : (start.session ?? undefined);
	const { profileOwningPath, setAgentDir } = await import("@oh-my-pi/pi-utils/dirs");
	// omp resumes a file below a profile's folder in that profile, whatever the environment says. The accounts share
	// one folder of chats through links, so the file's real path belongs to none.
	const session = saved && (await realpath(saved));
	if (session && profileOwningPath(session) && !session.startsWith(await realpath(home)))
		return "this chat's file is another account's own, not in the folder pfm links for all: run pfm install";
	const { flags } = await launch(manager.getCwd());
	// A session that omp has not written yet, or a new one, knows neither its model nor its level.
	const fresh = session === undefined;
	const model = start.model ?? (fresh && chat.model ? `${chat.model.provider}/${chat.model.id}` : undefined);
	const effort = start.effort ?? (fresh ? screen.session.configuredThinkingLevel() : undefined);
	const named = manager.getHeader()?.titleSource === "user" ? pi.getSessionName() : undefined;
	const file = handoverOf(session ? sessionIdOf(session) : null);

	const { composer } = screen;
	const draft: Draft = [composer.richText(), [...composer.pendingImages], [...composer.pendingImageLinks]];
	const box: { take?: Draft } = {};
	pi.events.emit(STASH, box);
	const queued = screen.session.clearQueue();
	const { agent } = screen.session;
	const mail = [agent.peekSteeringQueue(), agent.peekFollowUpQueue()].map((queue) => queue.filter((message) => message.role !== "custom" || message.display !== false));
	const handover: Handover = {
		...start, home, model, effort, name: start.name ?? (fresh ? named : undefined), draft, stash: box.take, from: manager.getSessionId(),
		steering: [...queued.steering, ...mail[0]!], followUp: [...queued.followUp, ...mail[1]!], at: Date.now(),
	};
	let written = false;
	try {
		await mkdir(FOLDER, { recursive: true });
		await writeFile(file, JSON.stringify(handover), { mode: 0o600 });
		written = true;
	} catch (error) {
		void send(chat, queuedAgain(pi, queued.steering, queued.followUp));
		return `what the chat takes along could not be written: ${reason(error)}`;
	}
	composer.setRichText([], [], []);

	// omp builds the command of its restart after the teardown, from process.argv, the environment and the session
	// manager: from the moment the screen has stopped these name the new start, so a teardown that fails changes nothing.
	let stopped = false;
	const [argv, stop] = [[...process.argv], screen.stop];
	screen.stop = () => {
		stop.call(screen);
		stopped = true;
	};
	const [onDisk, getFile] = [manager.isSessionOnDisk, manager.getSessionFile];
	manager.getSessionFile = () => (stopped ? session : getFile.call(manager));
	manager.isSessionOnDisk = () => {
		if (!stopped) return onDisk.call(manager);
		setAgentDir(home);
		Object.assign(process.env, start.env);
		if (start.cache) process.env.PI_CACHE_RETENTION = RETENTION[start.cache];
		process.argv.splice(2, Number.POSITIVE_INFINITY, ...flags);
		return session !== undefined;
	};
	let failed = "omp did not restart, see its message";
	try {
		await screen.restart();
	} catch (error) {
		failed = reason(error);
	}
	screen.stop = stop;
	[manager.isSessionOnDisk, manager.getSessionFile] = [onDisk, getFile];
	process.argv.splice(0, Number.POSITIVE_INFINITY, ...argv);
	if (written) await rm(file, { force: true });
	composer.setRichText(...draft);
	void send(chat, queuedAgain(pi, queued.steering, queued.followUp));
	return failed;
}
const RETENTION = { "1h": "long", "5m": "short" };
const sessionIdOf = (file: string) => /_([0-9a-f-]{36})\.jsonl$/.exec(file)?.[1] ?? Bun.hash(file).toString(36);

/** Sends each in its order. omp settles a message it starts a turn with only when that turn ends, so none is waited for. */
async function send(chat: Chat, messages: (() => unknown)[]): Promise<void> {
	for (const message of messages) {
		void Promise.try(message).catch((error) => chat.ui.notify(`A message was not sent: ${reason(error)}`, "warning"));
		for (const until = Date.now() + 5_000; chat.isIdle() && Date.now() < until; ) await Bun.sleep(20);
	}
}
/** What was queued, sent into the queues it was taken from. */
const queuedAgain = (pi: Api, steering: Handover["steering"], followUp: Handover["followUp"]) =>
	([["steer", steering], ["followUp", followUp]] as const).flatMap(([deliverAs, queue]) =>
		queue.map((one) => () => {
			if (!("role" in one)) return pi.sendUserMessage(one.images?.length ? [{ type: "text", text: one.text }, ...one.images] : one.text, { deliverAs });
			if (one.role === "user") return pi.sendUserMessage(one.content ?? "", { deliverAs, attribution: "agent" });
			const { customType, content, display, details, attribution } = one;
			return pi.sendMessage({ customType, content, display, details, attribution }, { deliverAs, triggerTurn: true });
		}),
	);

/** The cache length this omp runs with, as pfm names it. */
const retention = () => (process.env.PI_CACHE_RETENTION === "long" ? "1h" : process.env.PI_CACHE_RETENTION === "short" ? "5m" : "");

/** The started omp's side of `startOMP`. */
async function arrive(pi: Api, chat: Chat): Promise<void> {
	let handover: Handover | undefined;
	for (const file of [handoverOf(chat.sessionManager.getSessionId()), handoverOf(null)]) {
		const text = await readFile(file, "utf8").catch(() => "");
		if (!text) continue;
		await rm(file, { force: true });
		const found = JSON.parse(text) as Handover;
		if (file !== handoverOf(null) || Date.now() - found.at < ORPHAN_MS) handover = found;
		break;
	}
	if (!handover) return;
	const { home, model, effort, draft, stash, from, then = [] } = handover;
	const problems: string[] = [];
	const here = pi.pi.getAgentDir();
	if ((await realpath(here)) !== (await realpath(home))) problems.push(`omp runs on ${here}, not on ${home}`);
	// Before omp goes on with a cut turn, which it does after this event.
	if (model) {
		const found = chat.models.resolve(model);
		if (!found || !(await pi.setModel(found))) problems.push(`the model ${model} could not be set`);
	}
	if (effort) pi.setThinkingLevel(effort);
	if (handover.name && handover.name !== pi.getSessionName()) await pi.setSessionName(handover.name);
	const screen = findScreen<Screen>(pi, chat);
	if (draft[0].length || draft[1].length) screen?.composer.setRichText(...draft);
	if (stash) pi.events.emit(STASH, { give: stash, from });
	void (async () => {
		for (const until = Date.now() + READY_MS; screen && !screen.onInputCallback && Date.now() < until; ) await Bun.sleep(50);
		await pfm("moved", chat.sessionManager.getSessionId(), here, retention(), handover.hide ?? "").catch((error) => problems.push(`pfm's lists were not told: ${reason(error)}`));
		chat.ui.notify([handover.say, `omp ${pi.pi.VERSION ?? ""}`].filter(Boolean).join(" · "), "info");
		for (const problem of problems) chat.ui.notify(`Reload: ${problem}`, "warning");
		await send(chat, [...queuedAgain(pi, handover.steering, handover.followUp), ...then.map((text) => () => pi.sendUserMessage(text, { deliverAs: "followUp" }))]);
	})().catch((error) => chat.ui.notify(`Reload: ${reason(error)}`, "error"));
}

// ── the reload ──────────────────────────────────────────────────────────────

/** Whether a sub-agent runs in a workspace of its own, which omp gives up with its process. */
async function isolated(session: string, agent: string): Promise<boolean> {
	const handle = await open(join(session.replace(/\.jsonl$/, ""), `${agent.replaceAll(".", "/")}.jsonl`)).catch(() => undefined);
	try {
		for await (const line of handle?.readLines() ?? []) if (line.includes('"type":"session_init"')) return /"isolated":true/.test(line);
	} finally {
		await handle?.close().catch(() => undefined);
	}
	return false;
}

export default function professorReload(pi: Api): void {
	if (process.env[TRIAL]) {
		pi.on("session_start", (_event, chat) => (chat.agent.kind === "main" ? answerTrial(pi, chat) : undefined));
		return;
	}
	let chat: Chat | undefined;
	let server: Server | undefined;
	let path = "";
	let waiting: AbortController | undefined; // the reload that is under way; a newer one takes its place
	const tools = new Map<string, string>(); // the calls of the step the model is in
	let step = false; // from the first of them until all their results are in the transcript

	/** What a restart would end for good, in words. omp goes on by itself with the turn and with its sub-agents. */
	const losses = async (chat: Chat, calling: boolean): Promise<string[]> => {
		const { session, sessionManager } = findScreen<Screen>(pi, chat)!;
		const file = sessionManager.getSessionFile() ?? "";
		const lost: string[] = [];
		for (const { id, type, label = id, agentId = id, ownerId } of session.getAsyncJobTree?.()?.running ?? []) {
			if (type !== "task") lost.push(`${ownerId && ownerId !== chat.agent.id ? `${ownerId}'s ` : ""}${type} job: ${oneLine(label).slice(0, 80)}`);
			else if (await isolated(file, agentId)) lost.push(`agent ${agentId}, in a workspace of its own`);
		}
		const delivery = chat.getAsyncJobSnapshot()?.delivery;
		if (delivery?.queued || delivery?.delivering) lost.push("a job's result on its way to the chat");
		if (session.isCompacting) lost.push("a compaction");
		if (session.isBashRunning) lost.push("the command you started with !");
		if (!calling) for (const what of tools.values()) lost.push(what);
		return lost;
	};

	const show = (chat: Chat, text?: string) => chat.ui.setWidget(NAME, text === undefined ? undefined : [text], { placement: "aboveEditor" });

	/**
	 * Takes a reload through. `answer` says the first thing certain about it; what comes later goes to the screen alone.
	 * Nothing of the chat changes before the restart itself.
	 */
	const take = async (chat: Chat, order: Order, answer: (text: string, refused?: boolean) => void): Promise<void> => {
		waiting?.abort();
		const mine = (waiting = new AbortController());
		show(chat);
		const here = pi.pi.getAgentDir();
		const moves = order.home !== undefined && (await realpath(order.home).catch(() => "")) !== (await realpath(here));
		const place = moves ? `account ${order.account}` : "omp";

		if (!moves && !order.new && (order.model || order.effort || order.cache)) {
			const model = order.model ? chat.models.resolve(order.model) : undefined;
			if (order.model && (!model || !(await pi.setModel(model)))) return answer(`Not changed: this account has no login for ${order.model}, or knows no such model`, true);
			if (order.effort) pi.setThinkingLevel(order.effort);
			if (order.cache) {
				process.env.PI_CACHE_RETENTION = RETENTION[order.cache];
				await pfm("moved", chat.sessionManager.getSessionId(), here, order.cache, "").catch((error) => pi.logger.warn(`${NAME}: ${reason(error)}`));
			}
			const what = [model && `model ${model.id}`, order.effort && `effort ${order.effort}`, order.cache && `cache ${order.cache}`].filter(Boolean).join(", ");
			answer(`Switched in place, no restart: ${what}`);
			return send(chat, (order.then ?? []).map((text) => () => pi.sendUserMessage(text, { deliverAs: "followUp" })));
		}

		const start: Start = {
			home: moves ? order.home : here, session: order.new ? null : undefined, model: order.model, effort: order.effort, cache: order.cache, then: order.then,
			hide: order.hide && chat.sessionManager.isSessionOnDisk() ? chat.sessionManager.getSessionId() : undefined,
			say: [moves ? `Now on account ${order.account}` : "Reloaded", order.new && "a new chat"].filter(Boolean).join(", "),
		};
		show(chat, `Checking ${place}…`);
		/** Whether the start would work, said with the reason when not. */
		const checked = async (tell: typeof answer): Promise<boolean> => {
			const { problem, limit, login } = await tryStart(pi, chat, start);
			if (mine.signal.aborted) return false;
			show(chat);
			if (problem) {
				tell(`Not reloaded, the chat goes on as it was. ${moves ? `Account ${order.account}: ` : ""}${problem}`, true);
				return false;
			}
			if (moves && login && !order.model && chat.model && login === loginOf(chat, chat.model)) start.say = `${start.say} · the same ${chat.model.provider} login as before, so the same limits`;
			if (!limit || order.force || !moves) return true;
			const text = `Account ${order.account}: ${limit}`;
			if (!order.calling && tell === answer && typed.has(order)) return (await chat.ui.select(text, [STAY, "Go there all the same"])) === "Go there all the same";
			tell(`Not reloaded, the chat goes on as it was. ${text}. --force goes there all the same`, true);
			return false;
		};
		if (!(await checked(answer))) return mine.signal.aborted ? answer("A newer reload took this one's place", true) : undefined;
		let checkedAt = Date.now();

		const screenOnly = (text: string, refused?: boolean) => chat.ui.notify(text, refused ? "warning" : "info");
		let lost: string[] = [];
		if (!order.force) {
			lost = await losses(chat, order.calling === true);
			for (const until = Date.now() + SETTLE_MS; lost.length && Date.now() < until; lost = await losses(chat, order.calling === true)) await Bun.sleep(POLL_MS);
			if (lost.length && typed.has(order)) {
				const over = new AbortController(); // what ran has ended while the question stood
				const asked = chat.ui.select(`${moves ? `Account ${order.account} is ready.` : "Ready."} A restart would stop:\n${lost.map((what) => `  ${what}`).join("\n")}`, [WAIT, NOW, STAY], { signal: AbortSignal.any([over.signal, mine.signal]) });
				void (async () => {
					while (!mine.signal.aborted && !over.signal.aborted && (await losses(chat, false)).length) await Bun.sleep(POLL_MS);
					over.abort();
				})();
				const pick = await asked;
				if (mine.signal.aborted) return;
				if (over.signal.aborted) lost = [];
				else if (pick === NOW) order.force = true;
				else if (pick !== WAIT) return answer("Not reloaded, the chat goes on as it was");
				over.abort();
			}
		}
		if (!typed.has(order)) {
			const when = [order.calling && "once this command has answered", lost.length > 0 && `once this is done: ${lost.join("; ")}`].filter(Boolean).join(", and ") || "now";
			answer(`${moves ? `The chat moves to account ${order.account}` : "The chat reloads"} ${when}. Nothing else to do`);
		}
		for (let calm = 0; ; await Bun.sleep(POLL_MS)) {
			lost = await losses(chat, false);
			if (mine.signal.aborted) return;
			// The shell that asked is a call of this step: without its result in the transcript it would run again.
			if (order.force && !(order.calling && step)) break;
			if (order.force) continue;
			if (lost.length) {
				calm = Date.now() + CALM_MS;
				if (!order.calling) show(chat, `${moves ? `Account ${order.account}` : "Reload"} waits for ${lost.join("; ")} · /pfm:reload stop stays · --force goes now`);
			} else if (!step && Date.now() >= calm) break;
		}
		if (Date.now() - checkedAt > FRESH_MS) {
			if (!(await checked(screenOnly))) return;
			checkedAt = Date.now();
		}
		show(chat);
		waiting = undefined;
		if (lost.length) start.say = `${start.say}. Stopped: ${lost.join("; ")}`;
		screenOnly(`Not reloaded: ${await startOMP(pi, chat, start)}`, true);
	};
	const typed = new WeakSet<Order>();

	/** One request of a shell: the order as a line of JSON, answered by one line. */
	const serve = (socket: Socket) => {
		let text = "";
		let open = true;
		const answer = (said: string, refused = false) => {
			if (open) socket.end(`${JSON.stringify({ text: said, refused })}\n`);
			else chat?.ui.notify(said, refused ? "warning" : "info");
			open = false;
		};
		socket.on("error", () => {
			open = false;
		});
		socket.on("data", (data) => {
			text += data;
			if (!text.endsWith("\n") || !chat) return;
			take(chat, JSON.parse(text) as Order, answer).catch((error) => answer(`Not reloaded: ${reason(error)}`, true));
		});
	};
	const listen = async (chat: Chat) => {
		const next = join(FOLDER, `omp-${chat.sessionManager.getSessionId()}.sock`);
		if (next === path) return;
		server?.close();
		path = next;
		await mkdir(FOLDER, { recursive: true });
		await rm(path, { force: true });
		server = createServer(serve);
		server.on("error", (error) => pi.logger.warn(`${NAME}: no reload from a shell: ${reason(error)}`));
		server.listen(path, () => void chmod(path, 0o600).catch(() => undefined));
		server.unref();
	};

	pi.registerCommand("pfm:reload", {
		description: "Go on under another account, model, effort or cache, or restart: 2 · --model M · --effort E · --cache 1h|5m · --new [--hide] · --force · --then \"prompt\"",
		async handler(words, asked) {
			const main = chat ?? asked;
			if (main.agent.kind !== "main") return asked.ui.notify("/pfm:reload is typed in the main chat", "warning");
			if (/^(--)?(stop|cancel)$/.test(words.trim())) {
				const had = waiting !== undefined;
				waiting?.abort();
				waiting = undefined;
				show(main);
				return main.ui.notify(had ? "Not reloaded, the chat goes on as it was" : "No reload is waiting", "info");
			}
			const answer = (text: string, refused?: boolean) => main.ui.notify(text, refused ? "warning" : "info");
			// Not awaited: omp holds the prompt until a command returns, and a reload may wait for the turn.
			void (async () => {
				const order = await read(words);
				typed.add(order);
				await take(main, order, answer);
			})().catch((error) => {
				show(main);
				answer(`Not reloaded: ${error instanceof Error ? error.message : error}`, true);
			});
		},
	});
	let session = ""; // the conversation on the screen
	const begin = async (_event: never, now: Chat) => {
		if (now.agent.kind !== "main" || now.mode !== "tui") return;
		chat = now;
		session = now.sessionManager.getSessionId();
		tools.clear();
		step = false;
		await listen(now);
	};
	pi.on("session_start", async (event, now) => {
		await begin(event, now);
		if (now.agent.kind !== "main" || now.mode !== "tui") return;
		if (now.sessionManager.getEntries().some(({ type }) => type === "message")) list(now, "shown", session);
		await arrive(pi, now).catch((error) => now.ui.notify(`Reload: ${reason(error)}`, "error"));
	});
	/** Not awaited: the chat goes on while pfm writes its lists. */
	const list = (now: Chat, ...words: string[]) => void pfm(...words).catch((error) => now.ui.notify(`pfm's lists were not told: ${reason(error)}`, "warning"));
	// omp's own /clear empties the chat in place, so the old conversation keeps its row: here it is /new, as in Claude
	// Code. While a turn runs the words stay omp's, which refuses them; /new would stop the turn.
	pi.on("input", ({ text }: { text: string }, now) => (now.agent.kind === "main" && now.mode === "tui" && text.trim() === "/clear" && now.isIdle() ? { text: "/new" } : undefined));
	pi.on("session_switch", async (event: { reason: string; previousSessionFile?: string }, now) => {
		const before = session;
		await begin(event as never, now);
		if (now.agent.kind !== "main" || now.mode !== "tui") return;
		if (event.reason === "resume") list(now, "shown", session);
		// A chat with a parent took over from one that stays: /handoff. One never written to disk has no row.
		else if (event.reason === "new" && before && before !== session && !now.sessionManager.getHeader()?.parentSession && event.previousSessionFile && existsSync(event.previousSessionFile))
			list(now, "moved", session, pi.pi.getAgentDir(), retention(), before);
	});
	pi.on("session_branch", begin);
	pi.on("tool_execution_start", ({ toolCallId, toolName, intent }: { toolCallId: string; toolName: string; intent?: string }, { agent }) => {
		if (agent.kind !== "main" || HARMLESS[toolName]) return;
		step = true;
		tools.set(toolCallId, oneLine(`${toolName}${intent ? `: ${intent}` : ""}`).slice(0, 80));
	});
	pi.on("tool_execution_end", ({ toolCallId }: { toolCallId: string }) => void tools.delete(toolCallId));
	const settled = (_event: never, { agent }: Chat) => {
		if (agent.kind !== "main") return;
		tools.clear();
		step = false;
	};
	for (const event of ["turn_end", "agent_end"]) pi.on(event, settled);
	pi.on("session_shutdown", async (_event, { agent }) => {
		if (agent.kind !== "main") return;
		waiting?.abort();
		server?.close();
		server = undefined;
		if (path) await rm(path, { force: true });
		path = "";
	});
}
