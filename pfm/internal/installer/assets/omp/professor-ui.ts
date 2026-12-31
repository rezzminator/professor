// Professor's prompt bar, status block and sub-agent list for omp. Place tells them apart: the prompt between
// two rules, this chat's figures right under it, an empty row, then `● main` and its agents.
// Installed by `pfm install` as {omp home}/extensions/professor-ui.ts; edit the
// source in the Professor clone (pfm/internal/installer/assets/omp/), never the copy.
//
// It draws, colours the `/name` of a command in the prompt, and opens an agent the arrow keys picked. It registers no tool, command
// or prompt and sends no message, so nothing here ever reaches the model. Every
// colour but the agents' own (HUES) is a theme token, so the lines follow the theme `pfm` syncs.
import { mkdirSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { mkdir, open, readdir, readFile, rename, stat, writeFile } from "node:fs/promises";
import { connect } from "node:net";
import { homedir } from "node:os";
import { basename, dirname, join } from "node:path";

// The parts of omp's extension API these lines read. omp ships no types an installed file can import.
type Ctx = {
	mode: string; hasUI: boolean;
	/** Whose session this copy of the extension serves: omp binds one to the chat and one to every sub-agent. */
	agent: { kind: "main" | "sub"; id: string };
	abort(): void; shutdown(): void;
	model?: { id: string; provider: string; contextWindow?: number };
	getContextUsage(): { tokens?: number | null; contextWindow: number } | undefined;
	/** `getCwd` rather than the context's own `cwd`, which stays at the folder the chat was in when omp made the context. */
	sessionManager: { getSessionFile(): string | undefined; getSessionId(): string; getCwd(): string };
	/** omp's own record of which login a chat is on; absent parts leave the account out. */
	modelRegistry?: {
		getProviderBaseUrl?(provider: string): string | undefined;
		authStorage?: {
			oauth?: { identity?(provider: string, session: string): { email?: string; accountId?: string } | undefined };
			usage?: { reports?(options: { baseUrlResolver(provider: string): string | undefined; signal: AbortSignal }): Promise<UsageReport["reports"] | null> };
		};
	};
	ui: {
		setWidget(key: string, widget: (host: Host, theme: Theme) => Rows, options: { placement: "belowEditor" }): void;
		getEditorText(): string;
		notify(text: string, type: "warning" | "info"): void;
		onTerminalInput(handler: (data: string) => { consume: true } | undefined): () => void;
		composer?: {
			addKeyHandler(handler: (key: Key) => boolean): () => void;
			addDecorator?(decorator: (text: string) => Decoration[]): () => void;
		};
		/** Shows an agent in the main view; absent in an omp without this call (19.9.0 has none). */
		agentView?: AgentView;
	};
};
type AgentView = { current(): string | undefined; open(id: string): Promise<void>; close(): Promise<void> };
/** omp's own screen, which shows an agent where the extension API has no call for it. */
type Mode = Partial<Commands> & { focusedAgentId?: string; focusAgentSession(id: string): Promise<void>; unfocusSession(): Promise<void>; composer?: Composer; shell?: { focused?(): unknown }; showEditorAreaDialog?(...args: unknown[]): Dialog };
/** A dialog in the prompt's place; the `/login` one lists what it draws, its link among it. */
type Dialog = { closed: boolean; node?: { props?(): { term?: { pieces?: { kind: string; url?: string }[] } } } };
/** The draft with its images and collapsed pastes, which the extension API reads and writes as bare text. */
type Composer = {
	field: unknown; richText(): readonly unknown[]; pendingImages: readonly unknown[]; pendingImageLinks: readonly unknown[];
	setRichText(...draft: Draft): void;
};
export type Draft = [parts: readonly unknown[], images: readonly unknown[], links: readonly unknown[]];
type Key = { id: string; kind: string };
/** A range of the draft in a theme colour. */
type Decoration = { from: number; to: number; s: string };
/** What omp's screen knows of the commands it runs: built-in ones and their aliases, extensions', custom, file, skill and prompt ones. */
type Commands = {
	isKnownSlashCommand(text: string): boolean;
	fileSlashCommands: { has(name: string): boolean };
	skillCommands: { has(name: string): boolean };
	session: { promptTemplates: readonly { name: string }[] };
};
type Host = { requestRender(): void };
type Theme = {
	fg(tone: string, text: string): string; bg(tone: string, text: string): string; bold(text: string): string;
	dark: boolean; depth: "truecolor" | "256" | "16";
};
type Chrome = { width: number; gutter: string; text: string; pad: string; box: { horizontal: string }; border(text: string): string; status?: { content: string; width: number } };
type Rows = { render(columns: number): string[]; invalidate(): void };
type Api = {
	on(event: "session_start" | "session_switch" | "session_branch" | "session_shutdown" | "input" | "agent_start" | "agent_end" | "before_provider_request", handler: (event: unknown, ctx: Ctx) => unknown): void;
	events: { on(channel: string, handler: (event: unknown) => void): unknown };
	registerComposerShape(shape: object): void;
	pi: { getAgentDir?(): string; InteractiveMode?: { prototype: { interceptInput?: (this: never, handler: unknown) => () => void } } };
	getSessionName(): string | undefined;
	getThinkingLevel(): string | undefined;
	logger: { warn(text: string): void };
};
type Progress = {
	id?: string; status?: string; agent?: string; description?: string; durationMs?: number; toolCount?: number;
	contextTokens?: number; contextWindow?: number; resolvedModel?: string; resolvedModelIdentity?: string; resolvedThinkingLevel?: string;
	currentTool?: string; currentToolIntent?: string; lastIntent?: string; retryState?: unknown;
};
/** `task:subagent:progress` carries `progress`; `task:subagent:lifecycle` carries the same names on the event itself. */
export type AgentEvent = Progress & { progress?: Progress; sessionFile?: string };
type Usage = {
	input?: number; output?: number; cacheRead?: number; cacheWrite?: number; cost?: { total?: number };
	cttl?: { ephemeral1h?: number; ephemeral5m?: number };
};
/** An entry is stamped when it is written; an assistant message carries the time its request went out. */
type Entry = { type?: string; timestamp?: string; message?: { role?: string; timestamp?: number; isError?: boolean; usage?: Usage } };
export type UsageReport = {
	reports?: { provider: string; limits?: { label?: string; scope?: { tier?: string }; window?: { id?: string; resetsAt?: number }; amount?: { usedFraction?: number } }[] }[];
};
type GitAnswer = { value?: { branch?: string; staged: number; modified: number } | null; error?: string };

type Paint = (tone: string, text: string, bold?: boolean) => string;
type Cell = { text: string; tone?: string; bold?: boolean };
type Part = Cell[];

const GAUGE_CELLS = 8;
const LIFE_CELLS = 28; // the chat's context over its whole life
const LIFE_CELLS_AGENT = 10;
const LIFE_KEPT = 4_096; // steps kept per session file; past it, neighbours merge
const LIFE_LINE = "⎽⎼─⎻⎺"; // low to high; VS Code's terminal leaves ghosts of block elements when it repaints them
const INDENT = 2;
const CLOSE_STATUS = 75; // pfm closes the terminal of an engine that ends with it (exitclose.CloseStatus)
const RESTORE_WITHIN_MS = 3_000; // how long a sent message may take to leave the prompt before a stashed draft stops waiting
const MEDALS = ["🥇", "🥈", "🥉", "🍀"]; // pfm's marks for account 1 to 4 (config.DefaultEmoji)
const PROMPT_SHAPE = "professor-prompt"; // the value of omp's composer.shape that pfm install sets
const MAX_AGENT_ROWS = 6; // the row under them counts the rest
const MAIN = ""; // the chat's own row; no agent has an empty id
const IDLE_AFTER_MS = 60_000;
const HOUR_MS = 3_600_000;
const HEATS = 16; // steps of a light's colour
const BEAM_MS = 2_600; // one run of a light, end to end
const BEAM_FRAME_MS = 66;
const MAIN_LIGHT = "accent"; // the tone of the light that runs while an agent does
const AGENT_LIGHTS = 2; // of one agent on the line at once
const LIGHT_GAP_MS = 250; // agents' lights leave at least this far apart, or two started together would run as one
const LIGHT_WAIT_MS = 1_300; // a light that would have to wait longer than this for its turn is left out
export const STASH = "professor-ui:stash"; // the event that asks for the draft that was set aside, or brings one
const NO_DRAFT: Draft = [[], [], []];
/** Where a chat's stash lies. */
const stashFile = (session: string) => join(process.env.XDG_STATE_HOME || join(homedir(), ".local/state"), "pfm/omp-stash", `${session}.json`);
const REQUESTS = "professor-ui:requests"; // the BroadcastChannel a sub-agent's id is sent on as its request goes out
/**
 * The agents' own colours, on a dark theme and on a light one, in the order they are given: neighbours far apart, none near
 * the red, yellow and green of the states or the accent. A theme has too few calm ones: its `subagent` tokens hold the warning's.
 */
const HUES: Record<string, [dark: string, light: string]> = {
	blue: ["#77a7e9", "#2d62ac"], sand: ["#e1b581", "#9c613f"], mauve: ["#c48cd5", "#834596"],
	sage: ["#8eb17b", "#5c7141"], rose: ["#f3b2c7", "#b85f80"], sky: ["#8bd4ed", "#2f86a0"],
};
const ESCAPE = /^\x1b(\[27(;1(:1)?)?u)?$/; // Esc as a plain terminal and as the kitty protocol send it
const CTRL_S = /^(\x13|\x1b\[115;5(:[12])?u|\x1b\[27;5;115~)$/; // Ctrl+S in the same two, and in xterm's own form
const CTRL_Y = /^(\x19|\x1b\[121;5(:[12])?u|\x1b\[27;5;121~)$/;
const GIT_EVERY_MS = 5_000;
const QUOTA_EVERY_MS = 120_000;
const FILES_EVERY_MS = 2_000;
const SWEEP_EVERY_MS = 30_000; // how often a quiet chat's agents' files are looked at
const AWAKE_MS = 10_000; // how long after its last sign of work a chat counts as working
const READ_CHUNK = 1 << 18;
const READ_PER_PASS = 8 << 20;

// ── text ────────────────────────────────────────────────────────────────────

export const cells = (text: string): number => Bun.stringWidth(text);

/** One line, no control characters: what a model or a file name put in a row cannot move the cursor. */
export const oneLine = (text: string): string => text.replace(/[\x00-\x1f\x7f-\x9f]+/g, " ").replace(/ {2,}/g, " ").trim();

export function cut(text: string, width: number): string {
	if (width <= 0) return "";
	if (cells(text) <= width) return text;
	let out = "";
	let used = 0;
	for (const { segment } of new Intl.Segmenter().segment(text)) {
		const wide = cells(segment);
		if (used + wide > width - 1) break;
		out += segment;
		used += wide;
	}
	return `${out}…`;
}

export function tokens(count: number): string {
	if (count >= 999_950) return `${(count / 1e6).toFixed(1)}M`;
	if (count >= 1_000) return `${(count / 1e3).toFixed(1)}K`;
	return String(Math.round(count));
}

export function span(ms: number): string {
	const s = Math.max(0, Math.floor(ms / 1000));
	if (s < 60) return `${s}s`;
	const m = Math.floor(s / 60);
	if (m < 60) return `${m}m${String(s % 60).padStart(2, "0")}s`;
	const h = Math.floor(m / 60);
	return h < 48 ? `${h}h${String(m % 60).padStart(2, "0")}m` : `${Math.floor(h / 24)}d${h % 24}h`;
}

/** A span that changes once a minute from five minutes up, so an idle chat is not redrawn every second. */
export const calmSpan = (ms: number): string => (ms >= 300_000 ? span(ms).replace(/m\d\ds$/, "m") : span(ms));

export function modelName(id: string): { glyph: string; label: string } {
	const bare = (id.split("/").pop() ?? id).replace(/^claude-/, "").replace(/\[.*$/, "").replace(/-\d{8}$/, "");
	const claude = /^(opus|sonnet|haiku|fable)-?([\d-]*)$/.exec(bare);
	const glyph = { opus: "◆", sonnet: "◇", haiku: "○", fable: "✦" }[claude?.[1] ?? ""] ?? "⬢";
	if (!claude) return { glyph, label: bare };
	const version = claude[2].replace(/^-|-$/g, "").replaceAll("-", ".");
	return { glyph, label: `${claude[1][0].toUpperCase()}${claude[1].slice(1)}${version ? ` ${version}` : ""}` };
}

/** The mark pfm gives the omp account whose agent directory this is: omp's own is 1, its profile N is N. */
export function accountMark(home: string): string {
	const profile = /\/profiles\/(\d+)\/agent\/?$/.exec(home)?.[1];
	return MEDALS[Number(profile ?? (/\/\.omp\/agent\/?$/.test(home) ? 1 : 0)) - 1] ?? "";
}

const EFFORT: Record<string, [bars: number, tone: string]> = {
	minimal: [1, "thinkingMinimal"], low: [1, "thinkingLow"], medium: [2, "thinkingMedium"],
	high: [3, "thinkingHigh"], xhigh: [4, "thinkingXhigh"], max: [5, "thinkingMax"],
};

const levelTone = (percent: number): string => (percent >= 80 ? "error" : percent >= 50 ? "warning" : "success");
const spendTone = (usd: number): string => (usd >= 10 ? "error" : usd >= 2 ? "warning" : "text");
const hitTone = (hit: number): string => (hit >= 80 ? "success" : hit >= 50 ? "warning" : "error");

export function gauge(percent: number, width = GAUGE_CELLS): Part {
	const on = Math.min(width, Math.max(percent > 0 ? 1 : 0, Math.round((percent * width) / 100)));
	return [{ text: "▰".repeat(on), tone: levelTone(percent) }, { text: "▱".repeat(width - on), tone: "dim" }];
}

/** The context a session held at each model call, from its first to now; a compaction shows as a cliff. */
export class Life {
	#steps: number[] = [];
	#merged = 1; // calls one step stands for
	#pending: number[] = [];
	add(context: number): void {
		this.#pending.push(context);
		if (this.#pending.length < this.#merged) return;
		this.#steps.push(context);
		this.#pending = [];
		if (this.#steps.length < LIFE_KEPT) return;
		this.#steps = this.#steps.flatMap((step, i) => (i % 2 ? [step] : []));
		this.#merged *= 2;
	}
	/** A line of `width` cells on the scale of the whole window, each where its stretch ended, so a compaction drops; the last cell is now. */
	draw(width: number, window: number): Part {
		const steps = [...this.#steps, ...this.#pending.slice(-1)];
		if (steps.length < 2 || !window) return [];
		const bars = Math.min(width, steps.length);
		const out: Part = [];
		for (let bar = 0; bar < bars; bar++) {
			const share = steps[Math.floor(((bar + 1) * steps.length) / bars) - 1] / window;
			const tone = bar === bars - 1 ? "accent" : share >= 0.8 ? "error" : share >= 0.5 ? "warning" : "borderAccent";
			out.push({ text: LIFE_LINE[Math.min(LIFE_LINE.length - 1, Math.floor(share * LIFE_LINE.length))], tone });
		}
		return out;
	}
}

const paintPart = (part: Part, fg: Paint): string => part.map((c) => (c.tone && c.text ? fg(c.tone, c.text, c.bold) : c.text)).join("");
const partCells = (part: Part): number => part.reduce((sum, c) => sum + cells(c.text), 0);

/** Parts joined by │. A narrow terminal gives up the last-ranked part first; what still overflows is cut. */
export function joinParts(parts: { part: Part; rank: number }[], width: number, fg: Paint): string {
	const shown = parts.filter((p) => partCells(p.part) > 0);
	const wide = () => shown.reduce((sum, p) => sum + partCells(p.part), 0) + 3 * Math.max(0, shown.length - 1);
	while (shown.length > 1 && wide() > width) {
		shown.splice(shown.indexOf(shown.reduce((worst, p) => (p.rank >= worst.rank ? p : worst))), 1);
	}
	if (shown.length === 1) return fit(shown[0].part, width, fg);
	return shown.map((p) => paintPart(p.part, fg)).join(fg("statusLineSep", " │ "));
}

function fit(part: Part, width: number, fg: Paint): string {
	let left = width;
	const kept: Part = [];
	for (const c of part) {
		if (left <= 0) break;
		const text = cut(c.text, left);
		kept.push({ ...c, text });
		left -= cells(text);
	}
	return paintPart(kept, fg);
}

// ── session files: tokens, dollars, cache and errors ────────────────────────

export type Spend = { input: number; output: number; usd: number; unpriced: boolean; tools: number; errors: number; compactions: number };
const noSpend = (): Spend => ({ input: 0, output: 0, usd: 0, unpriced: false, tools: 0, errors: 0, compactions: 0 });

export function addSpend(into: Spend, from: Spend): Spend {
	for (const key of ["input", "output", "usd", "tools", "errors", "compactions"] as const) into[key] += from[key];
	into.unpriced ||= from.unpriced;
	return into;
}

/** For a `catch`: `value` where there is no such file. */
const absent = <T>(value: T) => (error: NodeJS.ErrnoException): T => {
	if (error.code === "ENOENT") return value;
	throw error;
};

/** One session file, read on from where the last pass stopped. */
export class SessionFile {
	spend = noSpend();
	startedAt = 0;
	lastAt = 0;
	cacheHit = -1;
	cacheTtl = 0; // ms the last written cache entry lives, 0 where the provider reports none
	cachedAt = 0;
	askedAt = 0; // when the last request went out
	life = new Life();
	#offset = 0;
	#rest = Buffer.alloc(0);
	readonly path: string;
	constructor(path: string) {
		this.path = path;
	}

	/** Reads at most `budget` bytes, through `chunk`; the bytes it read. */
	async advance(budget: number, chunk: Buffer): Promise<number> {
		const size = await stat(this.path).then((s) => s.size, absent(0)); // 0: not written yet
		if (size === this.#offset) return 0;
		if (size < this.#offset) this.#restart(); // rewritten in place
		const file = await open(this.path, "r");
		try {
			let read = 0;
			while (read < budget) {
				const { bytesRead } = await file.read(chunk, 0, chunk.length, this.#offset);
				if (!bytesRead) break;
				this.#offset += bytesRead;
				read += bytesRead;
				this.#take(chunk.subarray(0, bytesRead));
			}
			return read;
		} finally {
			await file.close();
		}
	}

	#restart(): void {
		[this.spend, this.startedAt, this.lastAt, this.cacheHit, this.#offset, this.#rest] = [noSpend(), 0, 0, -1, 0, Buffer.alloc(0)];
		this.cacheTtl = this.cachedAt = this.askedAt = 0;
		this.life = new Life();
	}

	#take(chunk: Buffer): void {
		let from = 0;
		for (let end = chunk.indexOf(10); end >= 0; end = chunk.indexOf(10, from)) {
			const line = this.#rest.length ? Buffer.concat([this.#rest, chunk.subarray(from, end)]) : chunk.subarray(from, end);
			this.#rest = Buffer.alloc(0);
			from = end + 1;
			this.line(line.toString("utf8"));
		}
		if (from < chunk.length) this.#rest = Buffer.concat([this.#rest, chunk.subarray(from)]);
	}

	line(text: string): void {
		let entry: Entry;
		try {
			entry = JSON.parse(text) as Entry; // omp's own file; every field below is read as optional
		} catch {
			return; // a torn line is no entry
		}
		const at = Date.parse(entry?.timestamp ?? "") || 0;
		if (entry?.type === "session") {
			this.startedAt = at;
			return;
		}
		if (at && at < this.startedAt) return; // copied in by a fork: billed to the chat it came from
		if (at > this.lastAt) this.lastAt = at;
		if (entry?.type === "compaction") this.spend.compactions++;
		const message = entry?.type === "message" ? entry.message : undefined;
		if (message?.role === "toolResult") {
			this.spend.tools++;
			if (message.isError) this.spend.errors++;
		}
		if (message?.role === "assistant") this.askedAt = Math.max(this.askedAt, message.timestamp ?? at);
		const usage = message?.role === "assistant" ? message.usage : undefined;
		if (!usage) return;
		const prompt = (usage.input ?? 0) + (usage.cacheRead ?? 0) + (usage.cacheWrite ?? 0);
		this.spend.input += prompt;
		this.spend.output += usage.output ?? 0;
		if (prompt > 0) this.life.add(prompt + (usage.output ?? 0));
		const usd = usage.cost?.total;
		if (typeof usd === "number") this.spend.usd += usd;
		if (prompt > 0 && !usd) this.spend.unpriced = true;
		if (prompt > 0) this.cacheHit = Math.round(((usage.cacheRead ?? 0) * 100) / prompt);
		if (usage.cttl?.ephemeral1h) this.cacheTtl = HOUR_MS;
		else if (usage.cttl?.ephemeral5m) this.cacheTtl = HOUR_MS / 12;
		if (usage.cacheRead || usage.cacheWrite) this.cachedAt = at; // a read renews the entry
	}
}

/** A session's file and every sub-agent's under it: omp keeps an agent of `X.jsonl` as `X/{agent}.jsonl`, at any depth. */
export class SessionTree {
	#files = new Map<string, SessionFile>();
	#chunk = Buffer.allocUnsafe(READ_CHUNK);
	#sweptAt = 0;
	readonly root: string;
	constructor(root: string) {
		this.root = root;
	}

	file(path: string): SessionFile | undefined {
		return this.#files.get(path);
	}

	/** Reads what was written since the last call; whether anything was. The agents' files of a `quiet` chat wait for the next sweep. */
	async refresh(quiet: boolean, now: number): Promise<boolean> {
		const paths = [this.root];
		if (!quiet || now - this.#sweptAt >= SWEEP_EVERY_MS) {
			paths.push(...(await below(this.root)));
			this.#sweptAt = now;
		}
		let budget = READ_PER_PASS;
		for (const path of paths) {
			let file = this.#files.get(path);
			if (!file) this.#files.set(path, (file = new SessionFile(path)));
			if (budget > 0) budget -= await file.advance(budget, this.#chunk);
		}
		return budget < READ_PER_PASS;
	}

	/** The spend of one session file and of everything below it, and how many agents that is. */
	total(path: string): { spend: Spend; agents: number } {
		const folder = `${path.slice(0, -".jsonl".length)}/`;
		const spend = noSpend();
		let agents = 0;
		for (const [at, file] of this.#files) {
			if (at !== path && !at.startsWith(folder)) continue;
			addSpend(spend, file.spend);
			if (at !== path && !basename(at).startsWith("__")) agents++;
		}
		return { spend, agents };
	}
}

async function below(session: string): Promise<string[]> {
	const folder = session.slice(0, -".jsonl".length);
	const entries = await readdir(folder, { withFileTypes: true }).catch(absent([]));
	const files = entries.filter((e) => e.isFile() && e.name.endsWith(".jsonl")).map((e) => join(folder, e.name));
	return [...files, ...(await Promise.all(files.map(below))).flat()];
}

// ── git, from pfm's shared source daemon ────────────────────────────────────

type Git = { branch: string; staged: number; modified: number; stale: boolean };

async function checkoutTop(from: string): Promise<string | undefined> {
	for (let at = from; ; at = dirname(at)) {
		if (await stat(join(at, ".git")).then(() => true, () => false)) return at;
		if (dirname(at) === at) return undefined;
	}
}

/**
 * One lookup every chat on the machine shares, so many open chats start one git, not one each. A daemon still on its first
 * look at `top` has neither value nor error: `last` stands until it has.
 */
function askGit(top: string, last: Git | undefined): Promise<Git | undefined> {
	const { promise, resolve, reject } = Promise.withResolvers<Git | undefined>();
	const socket = connect(join(homedir(), ".local/state/pfm/statusline-source.sock"));
	let answer = "";
	socket.setTimeout(2_000, () => reject(new Error("pfm's source daemon did not answer")));
	socket.on("error", reject);
	socket.on("end", () => reject(new Error("pfm's source daemon hung up")));
	socket.on("connect", () => socket.write(`${JSON.stringify({ source: "git", key: top })}\n`));
	socket.on("data", (data) => {
		answer += data;
		if (!answer.includes("\n")) return;
		try {
			const { value, error } = JSON.parse(answer) as GitAnswer;
			if (!value && !error) return resolve(last);
			resolve(value?.branch ? { branch: value.branch, staged: value.staged, modified: value.modified, stale: Boolean(error) } : undefined);
		} catch (error) {
			reject(error);
		}
	});
	return promise.finally(() => socket.destroy());
}

// ── quotas, from omp's own usage reports ────────────────────────────────────

export type Quota = { label: string; percent: number; resetsAt: number };

/** The provider's windows, each at its fullest account; a single model's own window shows once it is used. */
export function quotas(report: UsageReport | undefined, provider: string): Quota[] {
	const found = new Map<string, Quota>();
	for (const one of report?.reports ?? []) {
		if (one.provider !== provider) continue;
		for (const limit of one.limits ?? []) {
			const used = limit.amount?.usedFraction;
			if (typeof used !== "number") continue;
			const tier = limit.scope?.tier;
			if (tier && used === 0) continue;
			const label = `${limit.window?.id ?? limit.label}${tier ? `-${tier}` : ""}`;
			const quota = { label: oneLine(String(label)), percent: Math.round(used * 100), resetsAt: limit.window?.resetsAt ?? 0 };
			if ((found.get(quota.label)?.percent ?? -1) < quota.percent) found.set(quota.label, quota);
		}
	}
	return [...found.values()];
}

/** What the rows read of a report; the rest names the account and stays out of the cache. */
const REPORT_KEYS = ["reports", "provider", "limits", "label", "scope", "tier", "window", "id", "resetsAt", "amount", "usedFraction"];

async function readQuotas({ modelRegistry }: Ctx): Promise<UsageReport> {
	const home = process.env.PI_CODING_AGENT_DIR ?? join(homedir(), ".omp/agent");
	const cache = join(homedir(), ".cache/professor", `omp-usage-${Bun.hash(home).toString(36)}.json`);
	const age = await stat(cache).then((s) => Date.now() - s.mtimeMs, () => Number.POSITIVE_INFINITY);
	if (age < QUOTA_EVERY_MS) return JSON.parse(await readFile(cache, "utf8")) as UsageReport;
	const reports = await modelRegistry?.authStorage?.usage?.reports?.({
		baseUrlResolver: (provider) => modelRegistry.getProviderBaseUrl?.(provider), signal: AbortSignal.timeout(20_000),
	});
	if (!reports) throw new Error("omp gave no usage report");
	await mkdir(dirname(cache), { recursive: true });
	await writeFile(`${cache}.${process.pid}`, JSON.stringify({ reports }, REPORT_KEYS), { mode: 0o600 });
	await rename(`${cache}.${process.pid}`, cache);
	return { reports };
}

// ── sub-agents ──────────────────────────────────────────────────────────────

export type Agent = {
	id: string; type: string; status: string; model: string; effort: string; context: number; window: number;
	tools: number; doing: string; title: string; startedAt: number; endedAt: number; seenAt: number; sessionFile: string;
	hue: string; // a name in HUES, kept for the agent's whole life
};

const ENDED: Record<string, true> = { completed: true, failed: true, aborted: true };

/** A new agent's colour: the one fewest agents at work have, of those the one fewest ended agents had, since those can be woken. */
function freeHue(agents: Map<string, Agent>): string {
	let [free, least] = ["", Number.POSITIVE_INFINITY];
	for (const hue in HUES) {
		let held = 0;
		for (const agent of agents.values()) if (agent.hue === hue) held += agent.endedAt ? 1 : 1e6;
		if (held < least) [free, least] = [hue, held];
	}
	return free;
}

export function noteAgent(agents: Map<string, Agent>, event: AgentEvent, now: number): void {
	const progress = event.progress ?? event;
	const id = progress.id;
	if (typeof id !== "string") return;
	let agent = agents.get(id);
	if (!agent) {
		agent = {
			id, type: "", status: "pending", model: "", effort: "", context: 0, window: 0, tools: 0, doing: "", title: "",
			startedAt: now - (progress.durationMs ?? 0), endedAt: 0, seenAt: now, sessionFile: "", hue: freeHue(agents),
		};
		agents.set(id, agent);
	}
	const status = progress.status === "started" ? "running" : (progress.status ?? agent.status);
	if (ENDED[agent.status] && !ENDED[status]) agent.startedAt = now; // woken for another turn
	agent.endedAt = ENDED[status] ? agent.endedAt || now : 0;
	agent.status = status;
	agent.seenAt = now;
	agent.type = progress.agent ?? agent.type;
	agent.sessionFile = event.sessionFile ?? agent.sessionFile;
	agent.model = progress.resolvedModelIdentity ?? progress.resolvedModel ?? agent.model;
	agent.effort = progress.resolvedThinkingLevel ?? agent.effort;
	agent.context = progress.contextTokens ?? agent.context;
	agent.window = progress.contextWindow ?? agent.window;
	agent.tools = progress.toolCount ?? agent.tools;
	agent.title = oneLine(progress.description ?? agent.title);
	agent.doing = oneLine(progress.currentToolIntent ?? progress.currentTool ?? progress.lastIntent ?? agent.doing);
	if (progress.retryState) agent.doing = "waiting to retry the model";
}

/** The agents at work, oldest first. An ended one leaves, except while it is on screen or the arrow keys are on it. */
export function shownAgents(agents: Iterable<Agent>, ...held: (string | undefined)[]): Agent[] {
	return [...agents].filter((a) => !a.endedAt || held.includes(a.id)).sort((a, b) => a.startedAt - b.startedAt);
}

/** Where an arrow key leads from row `from` of `rows`: a row id, or undefined to leave the list upwards. */
export function step(rows: string[], from: string | undefined, by: 1 | -1): string | undefined {
	const at = from === undefined ? -1 : rows.indexOf(from);
	return rows[Math.min(at + by, rows.length - 1)];
}

type Column = { rank: number; right?: boolean; joined?: boolean; of: (agent: Agent) => Part };

export function agentRows(shown: Agent[], tree: SessionTree | undefined, width: number, now: number, fg: Paint, picked?: string, viewed?: string): string[] {
	const first = Math.max(0, shown.findIndex((a) => a.id === picked) - MAX_AGENT_ROWS + 1); // the picked row stays in sight
	const rows = shown.slice(first, first + MAX_AGENT_ROWS);
	if (!rows.length) return [];
	const facts = new Map(rows.map((a) => [a.id, a.sessionFile && tree ? tree.total(a.sessionFile) : undefined]));
	const percent = (a: Agent) => (a.window ? Math.round((a.context * 100) / a.window) : 0);
	const strong = (a: Agent) => a.id === picked || a.id === viewed;
	// `joined` columns belong to the block on their left; every other one starts a block of its own.
	const columns: Column[] = [
		{ rank: 0, of: (a) => [place(a.id === viewed, a.id === picked), { text: ` ${cut(a.id, 24)}`, tone: a.hue, bold: strong(a) || !a.endedAt }] },
		{ rank: 5, of: (a) => [{ text: cut(a.type, 16), tone: "muted" }] },
		{ rank: 1, right: true, of: (a) => state(a, tree?.file(a.sessionFile)?.lastAt ?? 0, now) },
		{ rank: 4, of: (a) => gauge(percent(a)) },
		{ rank: 2, right: true, joined: true, of: (a) => (a.window ? [{ text: `${percent(a)}%`, tone: levelTone(percent(a)) }] : []) },
		{ rank: 6, right: true, joined: true, of: (a) => (a.window ? windowPart(a.context, a.window) : []) },
		{ rank: 9, joined: true, of: (a) => tree?.file(a.sessionFile)?.life.draw(LIFE_CELLS_AGENT, a.window) ?? [] },
		{ rank: 5, of: (a) => modelPart(a.model, a.effort) },
		{ rank: 3, right: true, of: (a) => usdPart(facts.get(a.id)?.spend) },
		{ rank: 10, right: true, joined: true, of: (a) => flowPart(facts.get(a.id)?.spend) },
		{ rank: 8, right: true, joined: true, of: (a) => [{ text: "· ", tone: "dim" }, ...toolsPart(a.tools)] },
		{ rank: 11, right: true, of: (a) => cachePart(tree?.file(a.sessionFile), a.endedAt ? 0 : now) },
		{ rank: 3, of: (a) => flags(facts.get(a.id)) },
	];
	const drawn = columns.map((column) => {
		const parts = rows.map((agent) => column.of(agent));
		return { column, parts, wide: Math.max(...parts.map(partCells)) };
	}).filter((c) => c.wide > 0);
	const gap = (c: { column: Column }) => (c.column.joined ? 1 : 3);
	const tail = Math.min(36, Math.floor(width / 3)); // what each agent is doing keeps at least this
	while (drawn.length > 1 && drawn.reduce((sum, c) => sum + c.wide + gap(c), 0) + tail > width) {
		drawn.splice(drawn.indexOf(drawn.reduce((worst, c) => (c.column.rank >= worst.column.rank ? c : worst))), 1);
	}
	const lines = rows.map((agent, row) => {
		if (drawn.length === 1 && drawn[0].wide + 3 >= width) return fit(drawn[0].parts[row], width, fg);
		let line = "";
		let used = 0;
		for (const [at, one] of drawn.entries()) {
			const pad = " ".repeat(one.wide - partCells(one.parts[row]));
			if (at) line += one.column.joined ? " " : fg("borderMuted", " │ ");
			line += (one.column.right ? pad : "") + paintPart(one.parts[row], fg) + (one.column.right ? "" : pad);
			used += one.wide + (at ? gap(one) : 0);
		}
		const [title, doing] = [agent.title, agent.endedAt ? "" : agent.doing || (agent.title ? "" : "starting")];
		const say: Part = [
			...(title ? [{ text: title, tone: agent.endedAt ? "muted" : "text" }] : []),
			...(title && doing ? [{ text: " › ", tone: "dim" }] : []), ...(doing ? [{ text: doing, tone: "dim" }] : []),
		];
		return line + (say.length && width > used + 3 ? fg("borderMuted", " │ ") + fit(say, width - used - 3, fg) : "");
	});
	const [above, under] = [first, shown.length - first - rows.length];
	const hidden = above + under;
	const where = [above ? `↑ ${above}` : "", under ? `↓ ${under}` : ""].filter(Boolean).join("  ");
	if (hidden) lines.push(fg("muted", cut(`  + ${hidden} more agent${hidden === 1 ? "" : "s"} hidden   ${where}`, width)));
	return lines;
}

/** `●` is what the screen shows now, `○` everything else, `❯` the row the arrow keys are on. */
const place = (onScreen: boolean, picked: boolean): Cell =>
	picked ? { text: "❯", tone: "accent", bold: true } : onScreen ? { text: "●", tone: "text" } : { text: "○", tone: "muted" };

const ENDED_SAY: Record<string, [word: string, tone: string]> = { completed: ["done", "success"], failed: ["failed", "error"], aborted: ["stopped", "warning"] };

function state(agent: Agent, lastEntry: number, now: number): Part {
	const ended = agent.endedAt ? ENDED_SAY[agent.status] : undefined;
	if (ended) return [{ text: `${ended[0]} `, tone: ended[1] }, { text: span(agent.endedAt - agent.startedAt), tone: "muted" }];
	if (agent.status === "pending") return [{ text: "queued", tone: "dim" }];
	const quiet = now - Math.max(agent.seenAt, lastEntry);
	if (quiet >= IDLE_AFTER_MS) return [{ text: "quiet ", tone: "warning" }, { text: span(quiet), tone: "warning" }];
	return [{ text: "running ", tone: "success" }, { text: span(now - agent.startedAt), tone: "text" }];
}

function modelPart(id: string, effort: string): Part {
	if (!id) return [];
	const { glyph, label } = modelName(id);
	const [bars, tone] = EFFORT[effort] ?? [0, "muted"];
	const name: Part = [{ text: `${glyph} ${cut(oneLine(label), 22)}`, tone: "statusLineModel" }];
	return bars ? [...name, { text: ` ${"▰".repeat(bars)} ${effort}`, tone }] : name;
}

const usdPart = (spend?: Spend): Part =>
	!spend ? [] : spend.unpriced && !spend.usd ? [{ text: "$?", tone: "muted" }]
		: [{ text: `$${spend.usd.toFixed(2)}`, tone: spendTone(spend.usd), bold: true }, ...(spend.unpriced ? [{ text: "+?", tone: "warning" }] : [])];
const flowPart = (spend?: Spend): Part =>
	spend ? [{ text: tokens(spend.input), tone: "text", bold: true }, { text: " in", tone: "dim" }, { text: " · ", tone: "dim" }, { text: tokens(spend.output), tone: "text", bold: true }, { text: " out", tone: "dim" }] : [];
const toolsPart = (count: number): Part => [{ text: String(count), tone: "accent" }, { text: count === 1 ? " tool " : " tools", tone: "dim" }];
const windowPart = (context: number, window: number): Part => [{ text: tokens(context), tone: "text", bold: true }, { text: `/${tokens(window)}`, tone: "muted" }];

/**
 * `🔥 cache 1h/52m 96%`: the entry's lifetime, what is left of it, and the last prompt's share read from it, all in the
 * colour of what is left: `⏳` in the last 5 minutes (the last one of a 5-minute entry), `🧊` once cold. `now` 0 leaves
 * the countdown out.
 */
export function cachePart(file: Pick<SessionFile, "cacheHit" | "cacheTtl" | "cachedAt"> | undefined, now: number): Part {
	if (!file || file.cacheHit < 0) return [];
	const hit: Part = [{ text: `${file.cacheHit}%`, tone: hitTone(file.cacheHit) }];
	if (!file.cacheTtl) return [{ text: "cache auto ", tone: "muted" }, ...hit]; // the provider names no lifetime: OpenAI decides its own
	const lifetime = file.cacheTtl === HOUR_MS ? "1h" : "5m";
	if (!now) return [{ text: `cache ${lifetime}`, tone: "muted" }, { text: " " }, ...hit];
	const left = file.cachedAt + file.cacheTtl - now;
	// Whole minutes, then steps of ten seconds: an idle chat is not redrawn every second.
	const clock = left <= 0 ? "cold" : left >= 60_000 ? `${Math.floor(left / 60_000)}m` : `${Math.ceil(left / 10_000) * 10}s`;
	const last = file.cacheTtl === HOUR_MS ? 300_000 : 60_000;
	const [mark, tone] = left <= 0 ? ["🧊", "error"] : left < last ? ["⏳", "warning"] : ["🔥", "success"];
	return [{ text: `${mark} cache ${lifetime}/${clock} ${file.cacheHit}%`, tone, bold: true }];
}

/** How long the time since a request stands still: an idle chat is not redrawn every second. */
const agoStep = (ago: number): number => (ago < 60_000 ? 10_000 : 60_000);

/** The chat's cache and, whatever the provider says of it, the time since the last request: `cache 1h/48m 96% · 12m ago`. */
function requestPart(file: SessionFile | undefined, now: number): Part {
	if (!file?.askedAt) return [];
	const cache = cachePart(file, now);
	const ago = now - file.askedAt;
	return [
		...cache, cache.length ? { text: " · ", tone: "dim" } : { text: "last request ", tone: "muted" },
		{ text: ago < 10_000 ? "just now" : `${span(ago - (ago % agoStep(ago))).replace(/m00s$/, "m")} ago`, tone: "text" },
	];
}

function flags(facts?: { spend: Spend; agents: number }): Part {
	if (!facts) return [];
	const { spend, agents } = facts;
	const out: Part = [];
	if (agents) out.push({ text: `↳${agents} `, tone: "statusLineSubagents" });
	if (spend.errors) out.push({ text: `${spend.errors} ${spend.errors === 1 ? "error" : "errors"} `, tone: "error" });
	if (spend.compactions) out.push({ text: `⟲${spend.compactions} `, tone: "warning" });
	return out;
}

/** The escape that starts a light's colour at a heat, 0 (the line at rest) to HEATS. */
type Glow = (tone: string, heat: number) => string;

/** Mixes each light's colours once, from the line's own to the light's; the main light's head is white-hot, an agent's never brighter than its name. */
export function glows(fg: Paint): Glow {
	const made = new Map<string, string[]>();
	const mix = (tone: string): string[] => {
		const starts = ["borderMuted", tone, tone === MAIN_LIGHT ? "text" : tone].map((one) => fg(one, "x").split("x", 1)[0]);
		const [rest, light, head] = starts.map((start) => /38;2;(\d+);(\d+);(\d+)/.exec(start)?.slice(1).map(Number));
		return Array.from({ length: HEATS + 1 }, (_, heat) => {
			const share = heat / HEATS;
			// A terminal without true colour takes the tones as they are.
			if (!rest || !light || !head) return starts[share > 0.8 ? 2 : share > 0.3 ? 1 : 0];
			const [from, to, part] = share < 0.8 ? [rest, light, share / 0.8] : [light, head, (share - 0.8) / 0.2];
			return `\x1b[38;2;${from.map((c, i) => Math.round(c + (to[i] - c) * part)).join(";")}m`;
		});
	};
	return (tone, heat) => {
		let steps = made.get(tone);
		if (!steps) made.set(tone, (steps = mix(tone)));
		return steps[heat];
	};
}

/** An agent's light on the line, one per request it sent; `from` is when it leaves the left end. */
export type Light = { agent: string; tone: string; from: number };

/** Sends a light off for an agent's request, unless enough of them are on the line. `lights` stays in the order they leave. */
export function sendLight(lights: Light[], agent: Agent, now: number): void {
	let own = 0;
	for (const light of lights) if (light.agent === agent.id && now < light.from + BEAM_MS) own++;
	const from = Math.max(now, (lights.at(-1)?.from ?? 0) + LIGHT_GAP_MS);
	if (own < AGENT_LIGHTS && from - now <= LIGHT_WAIT_MS) lights.push({ agent: agent.id, tone: agent.hue, from });
}

/** The line between the chat's figures and its agents, with the main light on it while `runs` and the agents' lights; where two meet the brighter shows. */
export function beam(width: number, glow: Glow, now = 0, runs = false, lights: readonly Light[] = []): string {
	const [long, short] = [Math.max(8, Math.round(width * 0.35)), Math.max(6, Math.round(width * 0.12))];
	const main = ((now % BEAM_MS) / BEAM_MS) * (width + long);
	let out = "";
	let [start, tone, level] = [0, MAIN_LIGHT, 0]; // the stretch of one colour being gathered
	const close = (end: number) => {
		if (end > start) out += `${glow(tone, level)}${(level > HEATS / 2 ? "━" : "─").repeat(end - start)}\x1b[39m`;
	};
	for (let cell = 0; cell < width; cell++) {
		let hot = MAIN_LIGHT;
		let heat = 0;
		const behind = main - cell;
		if (runs && behind > -3 && behind < long) heat = Math.round(HEATS * (behind < 0 ? 1 + behind / 3 : (1 - behind / long) ** 1.6));
		for (const light of lights) {
			const behind = ((now - light.from) / BEAM_MS) * (width + short) - cell;
			if (behind <= -3 || behind >= short) continue;
			const own = Math.round(HEATS * (behind < 0 ? 1 + behind / 3 : 1 - (behind / short) ** 2));
			if (own === 0 || own < heat) continue;
			hot = light.tone;
			heat = own;
		}
		if (hot === tone && heat === level) continue;
		close(cell);
		start = cell;
		tone = hot;
		level = heat;
	}
	close(width);
	return out;
}

/** omp's screen object, for what the extension API has no call for: registering an input listener passes through it, so one registration, undone at once, finds it. */
export function findScreen<Screen>(
	pi: { pi: { InteractiveMode?: { prototype: { interceptInput?: (this: never, handler: unknown) => () => void } } } },
	chat: { ui: { onTerminalInput(handler: (data: string) => { consume: true } | undefined): () => void } },
): Screen | undefined {
	const prototype = pi.pi.InteractiveMode?.prototype;
	const intercept = prototype?.interceptInput;
	if (!prototype || !intercept) return undefined;
	let found: Screen | undefined;
	prototype.interceptInput = function (this: Screen, handler) {
		found = this;
		return intercept.call(this as never, handler);
	};
	try {
		chat.ui.onTerminalInput(() => undefined)();
	} finally {
		prototype.interceptInput = intercept;
	}
	return found;
}

/** The `/name` that opens a message, coloured while it names a command omp has; a path such as `/a/b` stays plain. */
export function commandRange(text: string, commands: Commands): Decoration[] {
	if (text[0] !== "/") return [];
	const token = /^\/\S+/.exec(text)?.[0];
	if (!token) return [];
	const name = token.slice(1);
	// Asked at each keystroke, never kept: skills and extensions load after a session starts.
	const known = commands.isKnownSlashCommand(token) || commands.skillCommands.has(name) || commands.session.promptTemplates.some((t) => t.name === name);
	return known ? [{ from: 0, to: token.length, s: "accent" }] : [];
}

/** Whether omp, an extension or a custom command runs the text, where a command file, a skill and a prompt go to the model. */
export function runsHere(text: string, commands: Commands): boolean {
	const name = /^\/(\S+)/.exec(text)?.[1];
	return name !== undefined && commands.isKnownSlashCommand(`/${name}`) && !commands.fileSlashCommands.has(name);
}

// ── the extension ───────────────────────────────────────────────────────────

/** When the first clock of the rows moves next: the chat's age, what is left of its cache, the time since its last request, a quota's reset. */
export function nextClock(root: SessionFile | undefined, limits: Quota[], now: number): number {
	const step = (ms: number) => (ms >= 300_000 ? 60_000 : 1_000); // calmSpan's
	const waits = [60_000];
	const age = root?.startedAt ? now - root.startedAt : 0;
	if (age) waits.push(step(age) - (age % step(age)));
	const cached = root ? root.cachedAt + root.cacheTtl - now : 0;
	if (cached > 0) waits.push(cached >= 60_000 ? (cached % 60_000) + 1 : ((cached - 1) % 10_000) + 1);
	if (root?.askedAt) {
		const ago = now - root.askedAt;
		waits.push(agoStep(ago) - (ago % agoStep(ago)));
	}
	for (const { resetsAt } of limits) if (resetsAt > now) waits.push(((resetsAt - now) % step(resetsAt - now)) + 1);
	return now + Math.min(...waits);
}

/** One quota across `width` cells: its bar takes what the label leaves. */
export function quotaRow(quota: Quota, width: number, now: number, fg: Paint): string {
	const label: Part = [
		{ text: ` ${quota.label} used `, tone: "muted" }, { text: `${quota.percent}%`, tone: levelTone(quota.percent), bold: true },
		...(quota.resetsAt > now ? [{ text: ` ↻${calmSpan(quota.resetsAt - now)}`, tone: "dim" }] : []),
	];
	const bar = width - partCells(label);
	return bar < 4 ? fit(label.map((c, i) => (i ? c : { ...c, text: c.text.trimStart() })), width, fg) : paintPart([...gauge(quota.percent, bar), ...label], fg);
}

/** omp's ghost text about running agents repeats the list below: its cells turn blank. */
export const withoutAgentHint = (row: string): string =>
	row.replace(/←←(?:\x1b\[[\d;:]*m|\s)*to see[^\x1b]*/, (hint) => " ".repeat(cells(hint)));

/** The prompt between two full rules behind `❯`; omp's mode, when one is on, docks on the upper rule. */
const promptShape = {
	id: PROMPT_SHAPE, label: "Professor", description: "The prompt between two rules, its figures below",
	statusAttachment: "top-rule-chip", bottomBar: "none", sideBorders: false, gutter: "❯ ", paddingX: 0,
	sideWidth: () => 0,
	top(cx: Chrome): string {
		// A chip without a word is omp's count of running agents, which the list below already gives.
		const says = cx.status && /\p{L}/u.test(cx.status.content.replace(/\x1b\[[\d;:]*m/g, ""));
		const chip = says && cx.status && cx.status.width > 0 && cx.status.width < cx.width - 2 ? cx.status : undefined;
		const rule = cx.border(cx.box.horizontal.repeat(cx.width - (chip ? chip.width + 1 : 0)));
		return chip ? rule + chip.content + cx.border(cx.box.horizontal) : rule;
	},
	row: (cx: Chrome): string[] => [cx.gutter + withoutAgentHint(cx.text + cx.pad)],
	bottom: (cx: Chrome): string => cx.border(cx.box.horizontal.repeat(cx.width)),
};

/** Tells one theme from another: omp changes the colours of the same object and tells no widget. */
const tintOf = (theme: Theme): string => ["borderMuted", MAIN_LIGHT, "text"].map((tone) => theme.fg(tone, "x")).join("");

/** Paints a theme token or an agent's own colour. With 16 colours there are too few to give each agent one: its name stays plain. */
const painter = (theme: Theme): Paint => (tone, text, bold) => {
	const own = HUES[tone];
	const said = bold ? theme.bold(text) : text;
	if (!own || theme.depth === "16") return theme.fg(own ? "text" : tone, said);
	return `${Bun.color(own[theme.dark ? 0 : 1], theme.depth === "truecolor" ? "ansi-16m" : "ansi-256")}${said}\x1b[39m`;
};

/** The rows, where the line stands in them (-1 for none), and whether an agent runs. */
type Drawing = { rows: string[]; line: number; runs: boolean };

/**
 * Where a sub-agent's copy of the extension tells the chat's of a request. omp gives every session an event bus of its own
 * and, from nine agents on, runs some in worker threads; a BroadcastChannel reaches the chat from both.
 */
let asking: BroadcastChannel | undefined;

export default function professorUI(pi: Api): void {
	pi.registerComposerShape(promptShape);
	const agents = new Map<string, Agent>();
	const lights: Light[] = [];
	let requests: BroadcastChannel | undefined; // the chat's end of `asking`
	let ctx: Ctx | undefined;
	let ui: Host | undefined;
	let theme: Theme | undefined;
	let tree: SessionTree | undefined;
	let git: Git | undefined;
	let gitTop: string | undefined;
	let gitFor = "";
	let report: UsageReport | undefined;
	let drawn = "";
	let failed = "";
	let timer: NodeJS.Timeout | undefined;
	let frames: NodeJS.Timeout | undefined;
	let kept: Drawing | undefined;
	let stale = true; // the rows changed: the next render makes them all, not the line alone
	let turn = false; // the chat's own model is at work
	let awakeUntil = 0; // the chat is quiet from then on
	let seen = ""; // the facts the rows were last made from, and when a clock among them moves
	let clockAt = 0;
	let glow: Glow | undefined; // mixed from the theme's `tint`
	let tinted = "";
	const due = { git: 0, quota: 0, files: 0 };
	const busy = new Set<string>();
	let view: AgentView | undefined;
	let picked: string | undefined; // the row the arrow keys are on: an agent's id, or MAIN
	let release: (() => void)[] = [];
	let screen: Mode | undefined;
	let uncoloured = false; // omp lacks what colouring a command takes: said once
	let stashed: Draft | undefined; // the draft that was set aside, as it lies in the chat's stash file
	let stashedIn: string | undefined; // the id of the chat whose file holds it
	let restoring: ReturnType<typeof setInterval> | undefined;

	/** The rows the arrow keys walk: the agents listed, and the chat itself while an agent is on screen. */
	const walk = () => [...(view?.current() ? [MAIN] : []), ...shownAgents(agents.values(), view?.current(), picked).map((a) => a.id)];
	const redraw = () => {
		stale = true;
		ui?.requestRender();
	};
	const pick = (id: string | undefined) => {
		picked = id;
		redraw();
	};
	const show = (chat: Ctx, target: string) =>
		(target === MAIN ? view?.close() : view?.open(target))?.catch((error) => chat.ui.notify(`${target || "main"}: ${error}`, "warning"));

	/** The composer's keys while it is empty: ↓ enters the list, ↑ above its first row leaves it, ⏎ opens an agent and stays in the list. */
	const key = (chat: Ctx, { id, kind }: Key): boolean => {
		if (kind === "release") return false;
		if (chat.ui.getEditorText() !== "") {
			if (picked !== undefined) pick(undefined); // text came in past the keys, as a paste does
			return false;
		}
		if (picked === undefined && id !== "down") return false;
		if (id === "down" || id === "up") {
			const rows = walk();
			if (!rows.length) return false;
			pick(step(rows, picked, id === "down" ? 1 : -1));
			return true;
		}
		const target = picked;
		const opens = id === "enter" && target !== undefined;
		if (!opens || target === MAIN || !view) pick(undefined); // any other key leaves the list, a letter into the message
		if (!opens) return false;
		if (!view) chat.ui.notify("This omp does not let the list open an agent: Alt+A does", "warning");
		else if (target === MAIN || view.current() !== target) void show(chat, target);
		return true;
	};

	const screenView = (screen: Mode | undefined): AgentView | undefined =>
		typeof screen?.focusAgentSession !== "function" || typeof screen.unfocusSession !== "function" ? undefined : {
			current: () => screen.focusedAgentId,
			open: (id) => screen.focusAgentSession(id),
			close: () => screen.unfocusSession(),
		};

	/**
	 * Copies the link `/login` shows on Ctrl+Y, and says so while it is up. omp leaves copying to the terminal's own
	 * selection, which its fullscreen screen, the one pfm install sets, takes away.
	 */
	const copyLoginLinks = (chat: Ctx, on: Mode) => {
		const show = on.showEditorAreaDialog;
		if (typeof show !== "function") return;
		on.showEditorAreaDialog = (...args) => {
			const dialog = show.apply(on, args);
			const link = () => dialog.node?.props?.().term?.pieces?.find((piece) => piece.kind === "url")?.url;
			let shown = "";
			const copying = chat.ui.onTerminalInput((data) => {
				const url = shown && !dialog.closed && CTRL_Y.test(data) ? link() : undefined;
				if (!url) return undefined;
				import("@oh-my-pi/pi-coding-agent/utils/clipboard")
					.then((clipboard: { copyToClipboard(text: string): Promise<void> }) => clipboard.copyToClipboard(url))
					.then(() => chat.ui.notify("Sign-in link copied", "info"))
					.catch((error) => chat.ui.notify(`The sign-in link was not copied: ${error}`, "warning"));
				return { consume: true };
			});
			const watch = setInterval(() => {
				if (dialog.closed || !dialog.node?.props?.().term?.pieces) { // gone, or another dialog
					clearInterval(watch);
					copying();
					return;
				}
				const url = link();
				if (!url || url === shown) return;
				shown = url;
				chat.ui.notify("Press Ctrl+Y to copy the sign-in link", "info");
			}, 150);
			watch.unref();
			return dialog;
		};
		release.push(() => {
			on.showEditorAreaDialog = show;
		});
	};

	/**
	 * Keeps the draft set aside, or none, for this chat: on disk before the prompt gives it up, since `/reload` starts this
	 * extension anew and a restart or a crash takes the whole process. The file that held the last one goes, which may be
	 * another chat's: omp gives a new chat its id before it says so.
	 */
	const setAside = (chat: Ctx, draft: Draft | undefined) => {
		const from = stashedIn;
		stashed = draft;
		stashedIn = draft && chat.sessionManager.getSessionId();
		try {
			if (stashedIn) {
				const file = stashFile(stashedIn);
				mkdirSync(dirname(file), { recursive: true, mode: 0o700 });
				writeFileSync(`${file}.tmp`, JSON.stringify(draft), { mode: 0o600 });
				renameSync(`${file}.tmp`, file);
			}
			if (from && from !== stashedIn) rmSync(stashFile(from), { force: true });
		} catch (error) {
			chat.ui.notify(`The stash was not saved, a /reload would lose it: ${error}`, "warning");
		}
	};
	/**
	 * Finds the stash of the chat now on screen. A chat without one gets the one in hand, which so follows the user into a
	 * new chat; a chat with its own shows that, and the one in hand stays with the chat it came from.
	 */
	const bringStash = (chat: Ctx) => {
		const here = chat.sessionManager.getSessionId();
		try {
			stashed = JSON.parse(readFileSync(stashFile(here), "utf8")) as Draft;
			stashedIn = here;
		} catch (error) {
			if ((error as NodeJS.ErrnoException).code !== "ENOENT") chat.ui.notify(`The stash could not be read: ${error}`, "warning");
			else if (stashed) setAside(chat, stashed);
		}
		redraw();
	};
	/** Ctrl+S sets the draft aside and, on an empty prompt, brings it back; with one of each they change places. */
	const stash = (chat: Ctx, composer: Composer): boolean => {
		const back = stashed;
		const empty = chat.ui.getEditorText() === "";
		if (empty && !back) return false; // omp's own Ctrl+S
		setAside(chat, empty ? undefined : [composer.richText(), [...composer.pendingImages], [...composer.pendingImageLinks]]);
		composer.setRichText(...(back ?? NO_DRAFT));
		redraw();
		return true;
	};
	/**
	 * After a message is sent, the stashed draft returns once the prompt is empty. A command leaves it aside: omp empties
	 * the prompt when `/reload` and others are done, seconds later, and the draft with it.
	 */
	const unstash = (chat: Ctx, sent: string) => {
		clearInterval(restoring);
		if (!stashed || (screen && runsHere(sent, screen as Commands))) return;
		const until = Date.now() + RESTORE_WITHIN_MS;
		restoring = setInterval(() => {
			const empty = chat.ui.getEditorText() === "";
			if (!empty && Date.now() < until) return;
			clearInterval(restoring);
			if (!empty || !stashed || !screen?.composer) return;
			screen.composer.setRichText(...stashed);
			setAside(chat, undefined);
			redraw();
		}, 50);
		restoring.unref();
	};

	const colourCommands = (chat: Ctx) => {
		const composer = chat.ui.composer;
		const commands = screen;
		if (composer?.addDecorator && typeof commands?.isKnownSlashCommand === "function") {
			release.push(composer.addDecorator((text) => commandRange(text, commands as Commands)));
		} else if (!uncoloured) {
			uncoloured = true;
			pi.logger.warn("professor-ui: this omp does not let a command in the prompt be coloured");
		}
	};

	const bindKeys = (chat: Ctx) => {
		for (const undo of release) undo();
		release = [];
		picked = undefined;
		screen = findScreen<Mode>(pi, chat);
		view = chat.ui.agentView ?? screenView(screen);
		if (screen) copyLoginLinks(chat, screen);
		colourCommands(chat);
		if (!chat.ui.composer) return;
		release.push(
			chat.ui.composer.addKeyHandler((pressed) => key(chat, pressed)),
			// omp takes Esc before any composer hook, to stop the turn: in the list it goes back to the chat, also from an agent still opening.
			chat.ui.onTerminalInput((data) => {
				// Ctrl+S too: omp opens its agent hub on it. With the hub or a dialog in front, the key is theirs.
				const composer = screen?.composer;
				if (CTRL_S.test(data) && composer?.richText && screen?.shell?.focused?.() === composer.field) {
					pick(undefined);
					return stash(chat, composer) ? { consume: true } : undefined;
				}
				if (picked === undefined || !ESCAPE.test(data)) return undefined;
				pick(undefined);
				void show(chat, MAIN);
				return { consume: true };
			}),
		);
	};

	/** Runs one background read at a time per source; a failure is logged once and leaves the last value drawn. */
	const read = (name: "git" | "quota" | "files", every: number, now: number, work: () => Promise<void>) => {
		if (busy.has(name) || now < due[name]) return;
		busy.add(name);
		work()
			.catch((error) => {
				const text = `professor-ui: ${name}: ${error}`;
				if (text !== failed) pi.logger.warn((failed = text));
			})
			.finally(() => {
				busy.delete(name);
				due[name] = Date.now() + every;
			});
	};

	const loginOf = (chat: Ctx) =>
		chat.model && chat.modelRegistry?.authStorage?.oauth?.identity?.(chat.model.provider, chat.sessionManager.getSessionId());

	const lines = (ctx: Ctx, theme: Theme, columns: number, now: number): Drawing => {
		const fg = painter(theme);
		const tint = tintOf(theme);
		if (tint !== tinted) [glow, tinted] = [glows(fg), tint];
		const width = Math.max(1, columns - INDENT);
		const usage = ctx.getContextUsage();
		const window = usage?.contextWindow ?? ctx.model?.contextWindow ?? 0;
		const context = usage?.tokens ?? 0;
		const percent = window ? Math.round((context * 100) / window) : 0;
		const viewed = view?.current();
		const shown = shownAgents(agents.values(), viewed, picked);
		const name = oneLine(pi.getSessionName() ?? "");
		const cwd = ctx.sessionManager.getCwd();
		const login = loginOf(ctx);
		const account = [accountMark(pi.pi.getAgentDir?.() ?? ""), cut(oneLine(login?.email?.replace(/@.*/, "") ?? login?.accountId ?? ""), 32)].filter(Boolean).join(" ");
		const root = tree?.file(tree.root);
		const spend = tree?.total(tree.root).spend;
		const dirty: Part = git ? [
			...(git.staged ? [{ text: ` +${git.staged}`, tone: "statusLineStaged" }] : []),
			...(git.modified ? [{ text: ` ~${git.modified}`, tone: "statusLineDirty" }] : []),
			...(git.stale ? [{ text: " stale", tone: "warning" }] : []),
		] : [];
		const branch: Part = git ? [{ text: cut(oneLine(git.branch), 32), tone: dirty.length ? "statusLineGitDirty" : "statusLineGitClean", bold: true }, ...dirty] : [];
		const block = [
			[
				{ rank: 0, part: ctx.model ? modelPart(ctx.model.id, pi.getThinkingLevel() ?? "") : [{ text: "no model", tone: "warning" }] },
				{ rank: 3, part: account ? [{ text: account, tone: "muted" }] : [] },
				{ rank: 1, part: [{ text: cut(oneLine(basename(cwd) || cwd), 32), tone: "statusLinePath", bold: true }] },
				{ rank: 2, part: branch },
				{ rank: 4, part: name ? [{ text: cut(name, 48), tone: "text" }] : [] },
				{ rank: 0, part: stashed ? [{ text: "draft set aside · ctrl+s", tone: "warning" }] : [] },
			],
			[
				{ rank: 0, part: [...gauge(percent), { text: ` ${percent}%  `, tone: levelTone(percent), bold: true }, ...windowPart(context, window)] },
				{ rank: 5, part: root?.life.draw(LIFE_CELLS, window) ?? [] },
				{ rank: 4, part: root?.startedAt ? [{ text: calmSpan(now - root.startedAt), tone: "muted" }] : [] },
				{ rank: 2, part: spend ? [{ text: "Σ ", tone: "dim" }, ...usdPart(spend)] : [] },
				{ rank: 3, part: spend ? [...flowPart(spend), { text: " · ", tone: "dim" }, ...toolsPart(spend.tools)] : [] },
				{ rank: 1, part: requestPart(root, now) },
			],
		] as { part: Part; rank: number }[][];
		const left = " ".repeat(Math.min(INDENT, columns - 1));
		const out = block.map((parts) => left + joinParts(parts, width, fg));
		const span = Math.max(24, Math.floor(Math.max(...out.map(cells)) * 0.86));
		for (const quota of quotas(report, ctx.model?.provider ?? "")) out.push(left + quotaRow(quota, Math.min(width, span), now, fg));
		if (!shown.length && picked === undefined) return { rows: out, line: -1, runs: false };
		// This chat's figures end here: the line, then the chat and its agents, one row each.
		const row = (text: string, on: boolean) => (on ? theme.bg("selectedBg", text + " ".repeat(Math.max(0, columns - cells(text)))) : text);
		const running = shown.filter((a) => !a.endedAt).length;
		const hint = picked === undefined ? (viewed ? "esc back to main · ↓ choose" : "↓ choose an agent to open")
			: !viewed ? "⏎ open · ↑↓ move · esc back to typing"
			: picked === viewed ? "↑↓ move · type to write to it · esc back to main" : "⏎ open · ↑↓ move · esc back to main";
		const line = out.length;
		out.push(beam(columns, glow), row(fit([
			place(!viewed, picked === MAIN), { text: " main", tone: picked === MAIN ? "accent" : "text", bold: true },
			...(running ? [{ text: `   ${running} running`, tone: "success" }] : []), { text: `   ${hint}`, tone: "dim" },
		], columns, fg), picked === MAIN));
		const from = Math.max(0, shown.findIndex((a) => a.id === picked) - MAX_AGENT_ROWS + 1);
		const at = shown.findIndex((a) => a.id === picked) - from;
		out.push(...agentRows(shown, tree, columns, now, fg, picked, viewed).map((text, i) => row(text, picked !== undefined && picked !== MAIN && i === at)));
		return { rows: out, line, runs: running > 0 };
	};

	/** Frames come only while a light is on the line. One draws the line again and keeps every other row. */
	const animate = (lit: boolean) => {
		if (lit) (frames ??= setInterval(() => ui?.requestRender(), BEAM_FRAME_MS)).unref();
		else {
			clearInterval(frames);
			frames = undefined;
		}
	};

	let width = 0;
	const tick = () => {
		if (!ctx) return;
		const [now, chat] = [Date.now(), ctx];
		try {
			const cwd = chat.sessionManager.getCwd();
			if (turn || kept?.runs) awakeUntil = now + AWAKE_MS;
			const quiet = now >= awakeUntil;
			read("git", GIT_EVERY_MS, now, async () => {
				if (gitFor !== cwd) {
					const top = await checkoutTop(cwd);
					if (top !== gitTop) git = undefined;
					[gitTop, gitFor] = [top, cwd];
				}
				git = gitTop ? await askGit(gitTop, git) : undefined;
			});
			read("files", FILES_EVERY_MS, now, async () => {
				const file = chat.sessionManager.getSessionFile();
				const next = file ? (tree?.root === file ? tree : new SessionTree(file)) : undefined;
				if (await next?.refresh(quiet, now)) awakeUntil = Date.now() + AWAKE_MS;
				tree = next;
			});
			read("quota", QUOTA_EVERY_MS, now, async () => {
				report = await readQuotas(chat);
				clockAt = 0;
			});
			if (!ui || !theme || !width) return;
			// A quiet chat's rows are made again only when a fact or a clock in them moved.
			const facts = JSON.stringify([cwd, chat.model?.provider, chat.model?.id, pi.getThinkingLevel(), pi.getSessionName(), loginOf(chat), view?.current(), git, tintOf(theme)]);
			if (quiet && facts === seen && now < clockAt) return;
			seen = facts;
			clockAt = nextClock(tree?.file(tree.root), quotas(report, chat.model?.provider ?? ""), now);
			const next = lines(chat, theme, width, now);
			const text = next.rows.join("\n");
			if (text === drawn) return; // an unchanged chat costs no repaint
			[kept, drawn] = [next, text];
			ui.requestRender();
		} catch (error) {
			const text = `professor-ui: ${error}`;
			if (text !== failed) pi.logger.warn((failed = text));
		}
	};

	const start = (_event: unknown, chat: Ctx) => {
		if (chat.mode !== "tui" || !chat.hasUI) return; // headless runs and sub-agents draw nothing
		ctx = chat;
		agents.clear();
		lights.length = 0;
		tree = undefined;
		turn = false;
		stale = true;
		due.files = due.git = 0;
		bindKeys(chat);
		bringStash(chat);
		if (!requests) {
			requests = new BroadcastChannel(REQUESTS);
			requests.unref();
			requests.onmessage = ({ data }) => {
				const agent = agents.get(data as string);
				if (!agent) return;
				sendLight(lights, agent, Date.now());
				if (!frames) redraw();
			};
		}
		chat.ui.setWidget("professor-ui", (host, active) => {
			ui = host;
			theme = active;
			return {
				render(columns: number): string[] {
					const now = Date.now();
					if (stale || !kept || width !== columns) {
						kept = lines(chat, active, columns, now);
						drawn = kept.rows.join("\n");
						width = columns;
						stale = false;
					}
					while (lights.length && now >= lights[0].from + BEAM_MS) lights.shift();
					const lit = kept.line >= 0 && (kept.runs || lights.length > 0);
					animate(lit);
					return lit ? kept.rows.with(kept.line, beam(columns, glow!, now, kept.runs, lights)) : kept.rows;
				},
				invalidate() {
					drawn = "";
					stale = true;
				},
			};
		}, { placement: "belowEditor" });
		timer ??= setInterval(tick, 1_000);
		timer.unref();
		tick();
	};

	// A restart of omp takes the draft that was set aside along (professor-reload.ts), also into a new chat, and hands it
	// back, maybe before this extension has seen the chat.
	pi.events.on(STASH, (event) => {
		const box = event as { take?: Draft; give?: Draft; from?: string };
		if (!box.give) {
			box.take = stashed;
			return;
		}
		[stashed, stashedIn] = [box.give, box.from];
		if (ctx) bringStash(ctx);
	});
	pi.on("session_start", start);
	pi.on("session_switch", start); // /new and /resume take the widgets away
	pi.on("session_branch", (_event, chat) => {
		if (chat.mode === "tui" && chat.hasUI) bringStash(chat); // the branch has an id of its own
	});
	pi.on("input", (event, chat) => {
		if (chat.mode !== "tui") return undefined;
		const text = (event as { text: string }).text.trim();
		// omp's own /exit takes no word, so this one would go to the model. It ends the chat and its terminal, a running turn too.
		if (/^\/exit [de]$/.test(text)) {
			process.once("exit", () => {
				process.exitCode = CLOSE_STATUS;
			});
			chat.abort();
			chat.shutdown();
			return { handled: true };
		}
		unstash(chat, text);
		return undefined;
	});
	pi.on("agent_start", () => {
		turn = true;
	});
	pi.on("agent_end", () => {
		turn = false;
	});
	pi.on("session_shutdown", () => {
		clearInterval(restoring);
		clearInterval(timer);
		timer = undefined;
		animate(false);
		requests?.close();
		requests = undefined;
		ui = undefined;
		for (const undo of release) undo();
		release = [];
	});
	// omp calls this in the session that asks as each request goes out, a retry too. The feed of a sub-agent's events
	// that omp gives the chat, `task:subagent:event`, would do for those, but it carries every streamed word.
	pi.on("before_provider_request", (_event, { agent }) => {
		if (agent.kind !== "sub") {
			const root = tree?.file(tree.root);
			if (root) root.askedAt = Date.now(); // the session file has it only once the answer is complete
			return;
		}
		if (!asking) (asking = new BroadcastChannel(REQUESTS)).unref();
		asking.postMessage(agent.id);
	});
	for (const channel of ["task:subagent:progress", "task:subagent:lifecycle"]) {
		pi.events.on(channel, (event) => {
			if (!ctx) return;
			awakeUntil = Date.now() + AWAKE_MS;
			noteAgent(agents, event as AgentEvent, Date.now()); // omp's own event; noteAgent reads every field as optional
		});
	}
}
