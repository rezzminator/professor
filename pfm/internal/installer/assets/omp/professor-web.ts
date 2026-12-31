// Keeps omp's page reader from sending the address of a page it cannot read to r.jina.ai.
// Installed by `pfm install` as {omp home}/extensions/professor-web.ts; edit the
// source in the Professor clone (pfm/internal/installer/assets/omp/), never the copy.
//
// `providers.webKeyless` turns on the free web search and this public reader together, and the owner
// wants the search alone. omp's reader looks the global fetch up on every request, so a refusal there
// reads to it as a reader that failed, and it goes on without.

const REFUSED = "r.jina.ai";
const GUARDED = Symbol.for("professor.web.guarded");

type Fetch = typeof globalThis.fetch & { [GUARDED]?: true };

const hostOf = (input: string | URL | Request): string | undefined =>
	URL.parse(typeof input === "string" || input instanceof URL ? input : input.url)?.hostname;

export default function (): void {
	const real = globalThis.fetch as Fetch;
	if (real[GUARDED]) return; // a reload loads this file again into the same process
	const guarded = async (input: string | URL | Request, init?: RequestInit): Promise<Response> =>
		hostOf(input) === REFUSED
			? new Response("Refused by professor-web.ts: no page goes through a reader proxy.", { status: 403 })
			: real(input, init);
	globalThis.fetch = Object.assign(guarded, real, { [GUARDED]: true as const }) as Fetch;
}
