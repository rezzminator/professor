import assert from "node:assert/strict";
import { afterEach, test, vi } from "vitest";
import load from "../plugins/professor/omp/web.ts";

afterEach(() => vi.unstubAllGlobals());

test("r.jina.ai is refused in every form of address, any other request goes out untouched", async () => {
	const sent: Parameters<typeof fetch>[] = [];
	vi.stubGlobal("fetch", async (...args: Parameters<typeof fetch>) => {
		sent.push(args);
		return new Response("page");
	});
	load();
	const once = globalThis.fetch;
	load();
	assert.equal(globalThis.fetch, once, "a second loading wrapped fetch again");

	const proxied = "https://r.jina.ai/https://example.com/";
	for (const input of [proxied, new URL(proxied), new Request(proxied), "https://R.JINA.AI/x"]) {
		assert.equal((await fetch(input)).status, 403);
	}
	assert.deepEqual(sent, []);

	const init = { method: "POST" };
	assert.equal(await (await fetch("https://example.com/?u=r.jina.ai", init)).text(), "page");
	assert.deepEqual(sent, [["https://example.com/?u=r.jina.ai", init]]);
});
