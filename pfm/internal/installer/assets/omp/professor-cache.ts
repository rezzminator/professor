// Every sub-agent's prompt cache lives 5 minutes, whatever its type; the main chat keeps the lifetime it was started
// with. omp's own setting for this, task.agentCacheRetentionOverrides, takes agent names alone, so a type the user
// makes would write at the chat's hour, which costs more and which a sub-agent rarely outlives.
// Installed by `pfm install` as {omp home}/extensions/professor-cache.ts; edit the
// source in the Professor clone (pfm/internal/installer/assets/omp/), never the copy.
//
// It adds no word to what a model reads. A ChatGPT login has no lifetime to set: omp sends none, OpenAI decides.

type Block = { cache_control?: { ttl?: string } };
/** The parts of an Anthropic request that carry cache marks; another provider's request has none of them. */
type Payload = Block & { system?: unknown; tools?: unknown; messages?: unknown };
type Api = {
	on(event: "before_provider_request", handler: (event: { payload: unknown }, ctx: { agent: { kind: "main" | "sub" } }) => unknown): void;
};

/** `block` with its cache mark at the provider's 5 minutes, itself where it asks for no longer. */
function short<T>(block: T): T {
	const mark = (block as Block | null)?.cache_control;
	return mark?.ttl === "1h" ? { ...block, cache_control: { ...mark, ttl: "5m" } } : block;
}

const each = (list: unknown) => (Array.isArray(list) ? list.map(short) : list);

export function shortCache(payload: unknown): unknown {
	if (typeof payload !== "object" || payload === null) return payload;
	const request = short(payload as Payload);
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
	pi.on("before_provider_request", (event, ctx) => (ctx.agent.kind === "sub" ? shortCache(event.payload) : undefined));
}
