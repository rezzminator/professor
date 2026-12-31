// Runs professor-web.ts over a fetch made here.

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import { test } from "node:test";

const source = readFileSync(new URL("../assets/omp/professor-web.ts", import.meta.url), "utf8");
const { default: load } = await import(`data:text/javascript,${encodeURIComponent(stripTypeScriptTypes(source))}`);

test("r.jina.ai is refused in every form of address, any other request goes out untouched", async () => {
	const sent = [];
	globalThis.fetch = async (...args) => {
		sent.push(args);
		return new Response("page");
	};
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
