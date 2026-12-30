// Reasoning effort for omp. On `auto` the main chat's model holds the switch, set_effort; a level the user picked
// stands. A sub-agent asks its parent, ask_effort, and keeps what it is granted.
// Installed by `pfm install` as {omp home}/extensions/professor-effort.ts; edit the
// source in the Professor clone (pfm/internal/installer/assets/omp/), never the copy.
//
// TEXT is every word this file puts before a model.
//
// omp's own `auto` asks a small model to judge each message. omp starts a run's hooks before that call and makes it
// only while `auto` is set, so a run gets its level here first and `auto` goes back on when the run ends: between runs
// omp shows and stores the user's choice, and picking a level is seen as one. MARK, written right after each level set
// here, tells that level from one the user picked, also after a crash or a resume.

const START = "medium";
const LEVELS = ["low", "medium", "high", "xhigh"] as const;
const MARK = "professor-effort";

export const TEXT = {
	set: "Set your reasoning effort from your next step on. A turn starts at medium, for work whose steps are clear. Go to high when the cause or the design is open, xhigh when high was not enough or others build on the answer: call it with your first tool calls, before you know the answer. Go to low when only routine steps remain. A level lasts until you change it or the user starts a new turn.",
	setDone: (level: string) => `Effort is now ${level}.`,
	setFixed: (level: string) => `Not changed: the user fixed your effort at ${level}.`,
	ask: "Ask your parent for a higher reasoning effort when the work needs more thought than you are giving it. Keep working while you wait. If granted, you stay at that level until you finish.",
	askReason: "One line: what needs it.",
	askDone: (level: string) => `Asked. You stay at ${level} unless your parent grants it.`,
	askSame: (level: string) => `Not asked: you are already at ${level}.`,
	askLost: "Not asked: your parent cannot be reached.",
	request: (id: string, level: string, reason: string) =>
		`${id} asks for ${level} effort: ${reason}\nTo grant it, write ${level} to agent://${id}/effort. To refuse, do nothing.`,
	blocked: (tool: string) => `Use ${tool} for your own effort.`,
};

// The parts of omp's extension API this file uses. omp ships no types an installed file can import.
type Entry = { type: string; customType?: string; configured?: string | null };
type Ctx = {
	agent: { kind: "main" | "sub"; id: string; parentId?: string };
	sessionManager: { getBranch(): Entry[] };
};
type Result = { content: { type: "text"; text: string }[] };
type Schema = { describe(text: string): Schema };
type Api = {
	zod: { object(shape: Record<string, Schema>): unknown; enum(values: readonly string[]): Schema; string(): Schema };
	on(event: string, handler: (event: never, ctx: Ctx) => unknown): void;
	registerTool(tool: {
		name: string; label: string; description: string; parameters: unknown; defaultInactive: true; loadMode: "essential"; approval: "read";
		execute(id: string, params: never, signal: unknown, update: unknown, ctx: Ctx): Promise<Result>;
	}): void;
	getActiveTools(): string[];
	setActiveTools(names: string[]): Promise<void>;
	getThinkingLevel(): string | undefined;
	setThinkingLevel(level: string): void;
	appendEntry(type: string): void;
	sendMessage(message: { customType: string; content: string; display: boolean }, options: { triggerTurn: boolean; deliverAs: "aside" }): void;
};

/** Each live session's way to reach its model, by agent id. omp loads this file once per session, so they meet on the process. */
const seats: Map<string, Api> = ((globalThis as Record<symbol, unknown>)[Symbol.for(MARK)] ??= new Map()) as Map<string, Api>;

const say = (text: string): Result => ({ content: [{ type: "text", text }] });
const rank = (level: string | undefined) => LEVELS.indexOf(level as (typeof LEVELS)[number]);

/** Whether `auto` is on: omp says so in its last level change, or that change is this file's own. A chat starts with a level change unless it starts on `auto`. */
export function onAuto(entries: readonly Entry[]): boolean {
	for (let at = entries.length - 1; at >= 0; at--) {
		const entry = entries[at]!;
		if (entry.type === "custom" && entry.customType === MARK) return true;
		if (entry.type === "thinking_level_change") return entry.configured === "auto";
	}
	return true;
}

export default function (pi: Api) {
	/** The level the model works at while `auto` is on. */
	let held = START;
	let running = false;
	/** The user sent a message while the chat was idle, so the run that follows is a new turn of theirs. */
	let fresh = true;

	const hold = (level: string) => {
		held = level;
		pi.setThinkingLevel(level);
		pi.appendEntry(MARK);
	};
	const begin = (_event: never, ctx: Ctx) => {
		if (!running && onAuto(ctx.sessionManager.getBranch())) hold(fresh && ctx.agent.kind === "main" ? START : held);
		running = true;
		fresh = false;
	};

	pi.registerTool({
		name: "set_effort", label: "Effort", description: TEXT.set, defaultInactive: true, loadMode: "essential", approval: "read",
		parameters: pi.zod.object({ level: pi.zod.enum(LEVELS) }),
		async execute(_id, { level }: { level: string }, _signal, _update, ctx) {
			if (!onAuto(ctx.sessionManager.getBranch())) return say(TEXT.setFixed(pi.getThinkingLevel() ?? "off"));
			hold(level);
			return say(TEXT.setDone(pi.getThinkingLevel() ?? level));
		},
	});
	pi.registerTool({
		name: "ask_effort", label: "Ask for effort", description: TEXT.ask, defaultInactive: true, loadMode: "essential", approval: "read",
		parameters: pi.zod.object({ level: pi.zod.enum(LEVELS.slice(rank(START) + 1)), reason: pi.zod.string().describe(TEXT.askReason) }),
		async execute(_id, { level, reason }: { level: string; reason: string }, _signal, _update, ctx) {
			const now = pi.getThinkingLevel() ?? "off";
			if (now === "max" || rank(now) >= rank(level)) return say(TEXT.askSame(now));
			const parent = ctx.agent.parentId === undefined ? undefined : seats.get(ctx.agent.parentId);
			if (!parent) return say(TEXT.askLost);
			parent.sendMessage(
				{ customType: MARK, content: TEXT.request(ctx.agent.id, level, reason.replace(/\s+/g, " ").trim()), display: true },
				{ triggerTurn: true, deliverAs: "aside" },
			);
			return say(TEXT.askDone(now));
		},
	});

	pi.on("session_start", async (_event, ctx) => {
		seats.set(ctx.agent.id, pi);
		await pi.setActiveTools([...pi.getActiveTools(), ctx.agent.kind === "main" ? "set_effort" : "ask_effort"]);
	});
	pi.on("session_shutdown", (_event, ctx) => {
		if (seats.get(ctx.agent.id) === pi) seats.delete(ctx.agent.id);
	});
	pi.on("input", () => {
		if (!running) fresh = true;
	});
	pi.on("before_agent_start", begin);
	// A run omp starts itself, on an agent's result or message, comes without the hook above.
	pi.on("agent_start", begin);
	pi.on("agent_end", (event: { willContinue?: boolean; awaitingAsyncWork?: boolean }, ctx) => {
		if (event.willContinue && !event.awaitingAsyncWork) return;
		running = false;
		// A sub-agent keeps its level; the main chat goes back to showing the user's choice.
		if (ctx.agent.kind === "main" && onAuto(ctx.sessionManager.getBranch())) pi.setThinkingLevel("auto");
	});
	// omp lets every agent write its own level, past the user's choice or the parent's.
	pi.on("tool_call", (event: { toolName: string; input: { path?: unknown } }, ctx) => {
		const own = event.toolName === "write" && /^agent:\/\/([^/]+)\/effort\/?$/i.exec(String(event.input.path))?.[1];
		if (own && decodeURIComponent(own).toLowerCase() === ctx.agent.id.toLowerCase())
			return { block: true, reason: TEXT.blocked(ctx.agent.kind === "main" ? "set_effort" : "ask_effort") };
	});
}
