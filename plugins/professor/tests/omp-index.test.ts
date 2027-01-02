import { afterEach, expect, test, vi } from "vitest";
import professor from "../plugins/professor/omp/index.ts";
import type { Api } from "../plugins/professor/omp/index.ts";

type ProviderHandler = (event: { payload: unknown }, ctx: { agent: { kind: "sub"; name: string } }) => unknown;

function setup(trial: string | undefined) {
	vi.stubEnv("PFM_OMP_TRIAL", trial);
	const order: string[] = [];
	const handlers: ProviderHandler[] = [];
	const warn = vi.fn<(text: string) => void>();
	const pi = {
		on(event: string, handler: unknown) {
			if (event === "before_provider_request") handlers.push(handler as ProviderHandler);
		},
		logger: { warn },
	} as unknown as Api;
	const part = (name: string, start?: (pi: Api) => unknown) => {
		order.push(`import ${name}`);
		return { default: async (api: Api) => {
			order.push(`start ${name}`);
			await start?.(api);
			order.push(`done ${name}`);
		} };
	};
	vi.doMock("../plugins/professor/omp/agents.ts", () => {
		order.push("import agents");
		throw new Error("import failed");
	});
	vi.doMock("../plugins/professor/omp/artifacts.ts", () => part("artifacts", async () => {
		await Promise.resolve();
		throw new Error("start failed");
	}));
	vi.doMock("../plugins/professor/omp/cache.ts", async (actual) =>
		part("cache", (await actual<typeof import("../plugins/professor/omp/cache.ts")>()).default));
	vi.doMock("../plugins/professor/omp/commands.ts", () => part("commands"));
	vi.doMock("../plugins/professor/omp/mouse.ts", () => part("mouse"));
	vi.doMock("../plugins/professor/omp/newchat.ts", () => part("newchat"));
	vi.doMock("../plugins/professor/omp/waits.ts", () => part("waits"));
	vi.doMock("../plugins/professor/omp/prompt.ts", async (actual) =>
		part("prompt", (await actual<typeof import("../plugins/professor/omp/prompt.ts")>()).default));
	vi.doMock("../plugins/professor/omp/read.ts", () => part("read"));
	vi.doMock("../plugins/professor/omp/reload.ts", () => part("reload"));
	vi.doMock("../plugins/professor/omp/reply.ts", () => part("reply"));
	vi.doMock("../plugins/professor/omp/space.ts", () => part("space"));
	vi.doMock("../plugins/professor/omp/ui.ts", () => part("ui"));
	vi.doMock("../plugins/professor/omp/web.ts", () => part("web"));
	return { order, handlers, warn, pi };
}

afterEach(() => {
	vi.unstubAllEnvs();
	vi.resetModules();
});

test("an import failure and an async start failure each warn and leave the other parts running in order", async () => {
	const { order, warn, pi } = setup(undefined);
	await professor(pi);
	expect(order).toEqual([
		"import agents", "import artifacts", "start artifacts",
		...["cache", "commands", "mouse", "newchat", "waits", "prompt", "read", "reload", "reply", "space", "ui", "web"]
			.flatMap((name) => [`import ${name}`, `start ${name}`, `done ${name}`]),
	]);
	expect(warn.mock.calls).toEqual([[expect.stringMatching(/^professor-agents: /)], ["professor-artifacts: Error: start failed"]]);
});

test("a trial imports and starts just reload", async () => {
	const { order, warn, pi } = setup("trial");
	await professor(pi);
	expect(order).toEqual(["import reload", "start reload", "done reload"]);
	expect(warn).not.toHaveBeenCalled();
});

test("prompt's handler changes the payload already reordered and shortened by cache", async () => {
	const { handlers, pi } = setup(undefined);
	await professor(pi);
	const task = { name: "_task", input_schema: {}, description: "Spawn.\n- `scout` (configured models: `@smol` = `a/b`, else `c`; your model if none is usable) (read-only): Scouts", cache_control: { type: "ephemeral", ttl: "1h" } };
	const read = { name: "_read", input_schema: {} };
	const payload = { tools: [task, read] };
	const ctx = { agent: { kind: "sub", name: "reviewer" } } as const;
	let current: unknown = payload;
	for (const handler of handlers) {
		const next = await handler({ payload: current }, ctx);
		if (next !== undefined) current = next;
	}
	expect(current).toEqual({ tools: [
		{ ...read, cache_control: { type: "ephemeral", ttl: "5m" } },
		{ name: "_task", input_schema: {}, description: "Spawn.\n- `scout` (read-only): Scouts" },
	] });
});
