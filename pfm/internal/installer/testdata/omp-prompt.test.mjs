// Runs professor-prompt.ts over prompts and tools shaped as omp's.

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import { test } from "node:test";

const source = readFileSync(new URL("../assets/omp/professor-prompt.ts", import.meta.url), "utf8");
const { cut, cutPrompt, cutTools } = await import(`data:text/javascript,${encodeURIComponent(stripTypeScriptTypes(source))}`);

const none = () => {};

test("a block goes whole or gets its short form, a line goes alone", () => {
	const prompt = [
		"Rules\n- keep\nFor yourself or a live child you spawned, write agent://<id>/model (e.g. `m1`).\n- keep too",
		"# Browser user sessions\n\n- long\n- longer",
		"Binary analysis lives in eval's `dsm` namespace; more.\n\nSharing.",
		"<critical>\n- Each response MUST advance the task; completion only.\n- MUST decide\n</critical>",
	];
	const left = cutPrompt(prompt, { kind: "main", name: "main" }, none);
	assert.equal(left.length, 3);
	assert.equal(left[0], "Rules\n- keep\n- keep too");
	assert.match(left[1], /^- A prompt opening with `<chrome-tab[^\n]*$/);
	assert.equal(left[2], "<critical>\n- MUST decide\n</critical>");
});

test("another agent's own words stay where the task agent's go", () => {
	const text = "Role\n- MUST follow assignment and instructions.\nEnd";
	const left = (agent) => cutPrompt([text], agent, none)[0];
	assert.equal(left({ kind: "sub", name: "task" }), "Role\nEnd");
	assert.equal(left({ kind: "sub", name: "reviewer" }), text);
	assert.equal(left({ kind: "main", name: "main" }), text);
});

test("a tool is cut under every shape a provider gives it, the request itself untouched", () => {
	const description = "Spawn.\n- `scout` (configured models: `@smol` = `a/b`, else `c`; your model if none is usable) (read-only): Scouts\n- `sonic` (tools: read): Cheap";
	const want = "Spawn.\n- `scout` (read-only): Scouts";
	const payload = { model: "m", tools: [{ name: "_task", description }, { type: "function", function: { name: "task", description } }, { name: "read", description }] };
	const before = structuredClone(payload);
	const { model, tools } = cutTools(payload, none);
	assert.equal(model, "m");
	assert.equal(tools[0].description, want);
	assert.equal(tools[1].function.description, want);
	assert.equal(tools[2].description, description);
	assert.deepEqual(payload, before);
	assert.deepEqual(cutTools({ messages: [] }, none), { messages: [] });
});

test("only a cut that found nothing is told", () => {
	const [hit, miss] = [[/^b\n/m], [/^x\n/m]];
	const told = [];
	assert.deepEqual(cut(["a\nb\nc"], [hit, miss], (one) => told.push(one)), ["a\nc"]);
	assert.deepEqual(told, [miss]);
});
