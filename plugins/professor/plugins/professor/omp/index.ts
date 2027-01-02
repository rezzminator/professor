// The professor plugin's extension for omp, loaded through professor-professor.ts.
import type agents from "./agents.ts";
import type artifacts from "./artifacts.ts";
import type cache from "./cache.ts";
import type commands from "./commands.ts";
import type mouse from "./mouse.ts";
import type newchat from "./newchat.ts";
import type prompt from "./prompt.ts";
import type read from "./read.ts";
import type reload from "./reload.ts";
import type reply from "./reply.ts";
import type space from "./space.ts";
import type ui from "./ui.ts";
import type waits from "./waits.ts";

export type Api = Parameters<typeof agents>[0] & Parameters<typeof artifacts>[0] & Parameters<typeof cache>[0]
	& Parameters<typeof commands>[0] & Parameters<typeof mouse>[0] & Parameters<typeof newchat>[0]
	& Parameters<typeof waits>[0] & Parameters<typeof prompt>[0] & Parameters<typeof read>[0] & Parameters<typeof reload>[0] & Parameters<typeof reply>[0] & Parameters<typeof space>[0]
	& Parameters<typeof ui>[0];
type Part = { default(pi: Api): void | Promise<void> };

export default async function professor(pi: Api): Promise<void> {
	// Static imports would fail the whole extension before registration, and load all parts even in a trial.
	const start = async (name: string, load: () => Promise<Part>) => {
		try {
			await (await load()).default(pi);
		} catch (error) {
			pi.logger.warn(`professor-${name}: ${error}`);
		}
	};

	if (process.env.PFM_OMP_TRIAL) {
		await start("reload", () => import("./reload.ts"));
		return;
	}

	// omp appends handlers in registration order and threads an event's transformed value through them.
	await start("agents", () => import("./agents.ts"));
	await start("artifacts", () => import("./artifacts.ts"));
	await start("cache", () => import("./cache.ts"));
	await start("commands", () => import("./commands.ts"));
	await start("mouse", () => import("./mouse.ts"));
	await start("newchat", () => import("./newchat.ts"));
	await start("waits", () => import("./waits.ts"));
	await start("prompt", () => import("./prompt.ts"));
	await start("read", () => import("./read.ts"));
	await start("reload", () => import("./reload.ts"));
	await start("reply", () => import("./reply.ts"));
	await start("space", () => import("./space.ts"));
	await start("ui", () => import("./ui.ts"));
	await start("web", () => import("./web.ts"));
}
