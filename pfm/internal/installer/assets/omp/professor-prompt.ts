// Cuts from omp's own words what the owner marked as not worth their place, outside the block SYSTEM_TEMPLATE.md
// replaces: the blocks after it, a sub-agent's instructions and the tools' texts. omp has no setting for these.
// Installed by `pfm install` as {omp home}/extensions/professor-prompt.ts; edit the
// source in the Professor clone (pfm/internal/installer/assets/omp/), never the copy.
//
// BROWSER is every word this file puts before a model. A cut that finds nothing in a chat or a `task` agent is
// logged once: omp changed that text, and the cut needs another look.

const BROWSER =
	'- A prompt opening with `<chrome-tab target="…">` tags: the user attached that tab and allows acting in it; `browser.open({ name, app: "relay", target })`, no new tab.';

type Cut = [found: RegExp, instead?: string];
const escape = (text: string): string => text.replace(/[\\^$.*+?()[\]{}|]/g, "\\$&");
/** The line that begins with `start`. */
const line = (start: string): Cut => [new RegExp(`^${escape(start)}.*(?:\\n|$)`, "mu")];
/** That line with the blank lines after it. */
const paragraph = (start: string): Cut => [new RegExp(`^${escape(start)}.*(?:\\n+|$)`, "mu")];
/** The whole block that begins with `start`. */
const block = (start: string, instead?: string): Cut => [new RegExp(`^${escape(start)}[^]*$`, "u"), instead];

const EVERYWHERE: Cut[] = [
	line("For yourself or a live child you spawned, write agent://<id>/model"),
	block("# Browser user sessions", BROWSER),
	block("When committing, use the eval `commit` namespace"),
	block("Binary analysis lives in eval's `dsm` namespace"),
	line("- Each response MUST advance the task"),
];
const SUB: Cut[] = [
	line("- Changes complete → yield; verification is main agent's job."),
	paragraph("You are operating on a piece of work assigned to you by the main agent."),
	line("- Discovery: the roster above shows live"),
	line("- Your final result reaches Main automatically."),
	paragraph("No `yield` tool exists:"),
	line("Giving up is a last resort. If truly blocked, your final message MUST"),
	paragraph("You NEVER give up due to uncertainty"),
	paragraph("You MUST keep going until this ticket is closed."),
];
/** The instructions of omp's own agent `task`; another agent's are its author's. */
const WORKER: Cut[] = [
	line("Tools: FULL access"),
	paragraph("MUST hyperfocus assigned task"),
	line("- SHOULD edit files, run commands, create files"),
	line("- AVOID full-file reads"),
	line("- SHOULD prefer editing existing files"),
	line("- NEVER create documentation files"),
	line("- MUST follow assignment and instructions."),
	line("- `task` delegation: select most specific"),
];
const TOOLS: Record<string, Cut[]> = {
	bash: [
		line("In-process builtins, ahead of PATH:"),
		line("MCP servers (ephemeral, this session):"),
		line("- `o2ctl mcp mount <name> -- <cmd>"),
		line("- `o2ctl mcp mount <name>` connects"),
		line("Need a job's outcome? Use `wait`"),
	],
	eval: [line("Session tool names:")],
	task: [
		line("Results auto-deliver; NEVER poll."),
		line("- `security-reviewer`"),
		line("- `sonic`"),
		[/ \(configured models: .*?; your model if none is usable\)/g, ""],
	],
};

type Agent = { kind: "main" | "sub"; name: string };
type Missed = (cut: Cut) => void;

/** `texts` after `cuts`; a text nothing is left of goes, and `missed` hears of each cut that found nothing. */
export const cut = (texts: string[], cuts: Cut[], missed: Missed): string[] => {
	let left = texts;
	for (const one of cuts) {
		const next = left.map((text) => text.replace(one[0], () => one[1] ?? ""));
		if (next.every((text, at) => text === left[at])) missed(one);
		left = next;
	}
	return left.map((text, at) => (text === texts[at] ? text : text.trimEnd())).filter(Boolean);
};

export const cutPrompt = (prompt: string[], agent: Agent, missed: Missed): string[] =>
	cut(prompt, [...EVERYWHERE, ...(agent.kind === "main" ? [] : SUB), ...(agent.name === "task" ? WORKER : [])], missed);

type Tool = { name?: string; description?: string; function?: Tool };

/** A request with its tools' texts cut. A provider may put "_" before a name, or the tool under `function`. */
export const cutTools = (payload: unknown, missed: Missed): unknown => {
	const tools = (payload as { tools?: Tool[] } | null)?.tools;
	if (!Array.isArray(tools)) return payload;
	const one = (tool: Tool): Tool => {
		if (tool.function) return { ...tool, function: one(tool.function) };
		const cuts = TOOLS[tool.name?.replace(/^_/, "") ?? ""];
		return cuts && tool.description ? { ...tool, description: cut([tool.description], cuts, missed).join("") } : tool;
	};
	return { ...(payload as object), tools: tools.map(one) };
};

type Ctx = { agent: Agent };
type Api = {
	logger: { warn(text: string): void };
	on(event: "before_agent_start", handler: (event: { systemPrompt: string[] }, ctx: Ctx) => { systemPrompt: string[] }): void;
	on(event: "before_provider_request", handler: (event: { payload: unknown }, ctx: Ctx) => unknown): void;
};

export default function (pi: Api): void {
	const told = new Set<Cut>();
	const missed =
		(agent: Agent): Missed =>
		(one) => {
			if (told.has(one) || (agent.kind !== "main" && agent.name !== "task")) return;
			told.add(one);
			pi.logger.warn(`professor-prompt: omp's text no longer has ${one[0]}`);
		};
	pi.on("before_agent_start", ({ systemPrompt }, { agent }) => ({ systemPrompt: cutPrompt(systemPrompt, agent, missed(agent)) }));
	pi.on("before_provider_request", ({ payload }, { agent }) => cutTools(payload, missed(agent)));
}
