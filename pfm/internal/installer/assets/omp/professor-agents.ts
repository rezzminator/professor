// task.maxConcurrency held over the whole tree. omp counts it for each spawning agent alone, so 64 in the main chat and
// 64 more below every sub-agent could run. A spawn past the number is refused and never waits: a parent keeps its own
// place while it waits for its children, so a queue could lock the whole tree. omp's own queue comes before this file
// and holds back only an agent that alone fills the number with its direct children: those run on, so nothing locks.
// Installed by `pfm install` as {omp home}/extensions/professor-agents.ts; edit the
// source in the Professor clone (pfm/internal/installer/assets/omp/), never the copy.
//
// REFUSED is every word this file puts before a model.
//
// omp's agent registry lists the running agents, but an agent joins it some time after it was let through, and one call
// can start many. So each one let through holds a launch reservation in the registry, one of as many slots as may run,
// until it joins or its launch has failed. omp runs some agents in worker threads and loads this file in each: the
// registry there is the main thread's own, reserving is one step for all threads, and omp frees a dead worker's.

const REFUSED = (most: number) =>
	`${most} agents are running, the most allowed at once. Do this part yourself, or start it when one has ended.`;
const PLACE = "professor-agents:";
const LOCK = `${PLACE}lock`;
const RETRY_MS = 5;
const SWEEP_MS = 1000;

type Agent = { id: string; kind: string; status: string; parentId?: string };
type Registry = {
	list(): Agent[];
	reserveLaunch(id: string): string | undefined;
	releaseLaunch(id: string, token: string): void;
	onChange(listener: (event: { type: string; ref: Agent }) => void): () => void;
};
type Omp = { registry: Registry; most(): number };
type Job = { id: string; agentId?: string };
type Ctx = {
	agent: { id: string };
	getAsyncJobSnapshot(): { running: Job[] } | null;
	setInterval(callback: () => void, ms: number): unknown;
	clearTimer(timer: unknown): void;
};
type Spawn = { spawnKey?: string; parentToolCallId?: string };
type Api = {
	on(event: "before_subagent_spawn", handler: (event: Spawn, ctx: Ctx) => Promise<{ block: true; reason: string } | undefined>): void;
	on(event: "tool_execution_end", handler: (event: { toolCallId: string }, ctx: Ctx) => void): void;
	on(event: "session_shutdown", handler: () => void): void;
};
/** One agent let through and not yet in the registry; `call` is the tool call that starts it, until a job runs it. */
type Hold = { key?: string; call?: string; place: string; token: string };

const omp = async (): Promise<Omp> => {
	const [{ AgentRegistry }, { cfgTaskMaxConcurrency }, { findScopedSettings }] = await Promise.all(
		["registry/agent-registry", "task/settings", "config/settings"].map((name) => import(`@oh-my-pi/pi-coding-agent/${name}`)),
	);
	return { registry: AgentRegistry.global(), most: () => cfgTaskMaxConcurrency.get(findScopedSettings()) };
};

/** Whether neither a tool call nor a job runs `hold` any more: its launch has failed, or it would have joined. */
function over(hold: Hold, ctx: Ctx): boolean {
	const jobs = ctx.getAsyncJobSnapshot()?.running ?? [];
	if (jobs.some((job) => hold.key !== undefined && (job.id === hold.key || job.agentId === hold.key))) {
		hold.call = undefined;
		return false;
	}
	return hold.call === undefined;
}

/** The place the next agent takes, or undefined when `most` are taken. */
function take(registry: Registry, most: number): Omit<Hold, "key" | "call"> | undefined {
	let mine: { place: string; token: string } | undefined;
	let launching = 0;
	for (let slot = 0; slot < most; slot++) {
		const place = PLACE + slot;
		const token = registry.reserveLaunch(place);
		if (token === undefined) launching++;
		else if (mine) registry.releaseLaunch(place, token);
		else mine = { place, token };
	}
	// Read after the places: an agent that joins in between counts twice, never not at all.
	const running = registry.list().filter((agent) => agent.kind === "sub" && agent.status === "running").length;
	if (mine && launching + running < most) return mine;
	if (mine) registry.releaseLaunch(mine.place, mine.token);
	return undefined;
}

export default function (pi: Api) {
	let loaded: Promise<Omp> | undefined;
	let registry: Registry | undefined;
	let unsubscribe: (() => void) | undefined;
	let stopSweep: (() => void) | undefined;
	let holds: Hold[] = [];

	const release = (gone: (hold: Hold) => boolean) => {
		for (const hold of holds.filter(gone)) registry?.releaseLaunch(hold.place, hold.token);
		holds = holds.filter((hold) => !gone(hold));
		if (holds.length) return;
		stopSweep?.();
		stopSweep = undefined;
	};

	pi.on("before_subagent_spawn", async (event, ctx) => {
		const { registry: agents, most } = await (loaded ??= omp());
		const limit = most();
		if (limit <= 0) return undefined;
		registry = agents;
		unsubscribe ??= agents.onChange(({ type, ref }) => {
			if (type !== "registered" || ref.status !== "running" || ref.parentId !== ctx.agent.id) return;
			const joined = holds.find((hold) => hold.key === ref.id) ?? holds[0];
			release((hold) => hold === joined);
		});
		let lock: string | undefined;
		while ((lock = agents.reserveLaunch(LOCK)) === undefined) await Bun.sleep(RETRY_MS);
		try {
			const place = take(agents, limit);
			if (!place) return { block: true, reason: REFUSED(limit) };
			holds.push({ ...place, key: event.spawnKey, call: event.parentToolCallId });
			release((hold) => over(hold, ctx));
			if (!stopSweep) {
				const timer = ctx.setInterval(() => release((hold) => over(hold, ctx)), SWEEP_MS);
				stopSweep = () => ctx.clearTimer(timer);
			}
			return undefined;
		} finally {
			agents.releaseLaunch(LOCK, lock);
		}
	});
	pi.on("tool_execution_end", ({ toolCallId }, ctx) => {
		for (const hold of holds) if (hold.call === toolCallId) hold.call = undefined;
		release((hold) => over(hold, ctx));
	});
	pi.on("session_shutdown", () => {
		release(() => true);
		unsubscribe?.();
		unsubscribe = undefined;
	});
}
