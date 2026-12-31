// Two rules for the prompt cache of Anthropic models.
// 1. The tools the main chat and its sub-agents both have come first, in one order, and a cache mark stands after the
//    last of them: a sub-agent's first request reads them from the main chat's cache. A request starts with its tools,
//    and omp's order puts tools only one of the two has in between, so nothing behind them is shared.
// 2. Every sub-agent's own cache lives 5 minutes, whatever its type; the main chat keeps the lifetime it was started
//    with. omp's own setting for this, task.agentCacheRetentionOverrides, takes agent names alone, so a type the user
//    makes would write at the chat's hour, which costs more and which a sub-agent rarely outlives.
// Installed by `pfm install` as {omp home}/extensions/professor-cache.ts; edit the
// source in the Professor clone (pfm/internal/installer/assets/omp/), never the copy.
//
// It adds no word to what a model reads. A ChatGPT login has no mark or lifetime to set: omp sends none, OpenAI decides.

type Block = { cache_control?: { ttl?: string } };
type Tool = Block & { name: string; defer_loading?: boolean };
/** The parts of an Anthropic request that carry cache marks; another provider's request has none of them. */
type Payload = Block & { system?: unknown; tools?: unknown; messages?: unknown };
type Api = {
	on(event: "before_provider_request", handler: (event: { payload: unknown }, ctx: { agent: { kind: "main" | "sub" } }) => unknown): void;
};

/**
 * Tools whose text is the same for the main chat and a sub-agent. One that differs, as omp's `eval` and `wait` do, ends
 * the shared part at its place. The mark stands after the last one present: an agent without that one shares nothing.
 */
const SHARED = ["handoff_compaction", "read", "grep", "glob", "web_search", "bash", "edit", "write", "artifact", "find_works", "harvest"];

const isRequest = (payload: unknown): payload is Payload => typeof payload === "object" && payload !== null;
/** Only Anthropic names a tool's fields so. */
const isTool = (tool: unknown) => typeof tool === "object" && tool !== null && "input_schema" in tool;

/** The request with the shared tools first. omp's own mark moves to the last of them: it sets as many as Anthropic takes. */
export function sharedFirst(payload: unknown): unknown {
	if (!isRequest(payload) || !Array.isArray(payload.tools) || !payload.tools.some(isTool)) return payload;
	const tools: Tool[] = payload.tools;
	// With a Claude login omp puts `_` before its tools' names.
	const placeOf = (tool: Tool) => (tool.defer_loading ? -1 : SHARED.indexOf(tool.name.replace(/^_/, "")));
	const front = tools.filter((tool) => placeOf(tool) >= 0).sort((a, b) => placeOf(a) - placeOf(b));
	const last = front.at(-1);
	if (!last) return payload;
	const mark = tools.find((tool) => tool.cache_control)?.cache_control;
	const ordered = [...front, ...tools.filter((tool) => placeOf(tool) < 0)];
	return {
		...payload,
		tools: ordered.map((tool) => {
			const { cache_control: _, ...bare } = tool;
			return tool === last && mark ? { ...bare, cache_control: mark } : bare;
		}),
	};
}

/** `block` with its cache mark at the provider's 5 minutes, itself where it asks for no longer. */
function short<T>(block: T): T {
	const mark = (block as Block | null)?.cache_control;
	return mark?.ttl === "1h" ? { ...block, cache_control: { ...mark, ttl: "5m" } } : block;
}

const each = (list: unknown) => (Array.isArray(list) ? list.map(short) : list);

export function shortCache(payload: unknown): unknown {
	if (!isRequest(payload)) return payload;
	const request = short(payload);
	return {
		...request,
		...(request.system ? { system: each(request.system) } : {}),
		...(request.tools ? { tools: each(request.tools) } : {}),
		...(Array.isArray(request.messages) ? {
			messages: request.messages.map((message: { content?: unknown }) => (Array.isArray(message.content) ? { ...message, content: each(message.content) } : message)),
		} : {}),
	};
}

export default function (pi: Api) {
	pi.on("before_provider_request", ({ payload }, ctx) => {
		const request = sharedFirst(payload);
		return ctx.agent.kind === "sub" ? shortCache(request) : request;
	});
}
