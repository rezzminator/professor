// What the professor plugin reads from a typed /handoff, saves and opens the new chat with.
import assert from "node:assert/strict";
import { mkdtemp, readFile, readdir, stat, utimes, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { pathToFileURL } from "node:url";

const loader = (name) => pathToFileURL(join(process.env.OMP_EXTENSIONS, `professor-${name}.ts`));
const professor = loader("professor");
const entry = (await readFile(professor, "utf8")).match(/^export \* from "(\.\/professor-professor-[a-f0-9]{12}\/omp\/index\.ts)";$/m);
assert.ok(entry, "the professor loader must name its staged entry point");
const { heldFrom, load, newest, openingText, save, typed } = await import(new URL("newchat.ts", new URL(entry[1], professor)));
const { applyCall, emptyFrontier, factsOf, TAKEN } = await import(loader("handoff-compaction"));

const frontier = applyCall(emptyFrontier(), {
	changes: ["## orders", "+ Never commit", "## new Prices", "goals:", "+ Right prices", "todo:", "+ Fix discount()", "next: Fix discount()"].join("\n"),
	keep_skills: ["terse"], model: "opus", load_files: [{ path: "/w/prices.py" }],
}).frontier;
const facts = {
	said: [{ at: "2026-12-31 07:22", text: "Fix the prices" }], parent: [], files: [{ path: "prices.py", tag: "E" }], commands: [{ command: "python3 prices.py" }],
	skills: [{ name: "terse", text: "Be brief.", path: "/s/terse" }, { name: "loud", text: "SHOUT.", path: "/s/loud" }], todos: [],
};
const handoff = (over = {}) => ({
	version: 1, made: "2026-12-31T07:22:00.000Z", from: { engine: "omp", session: "aaaaaaaa-old-chat-000001", cwd: "/w", local: "/l" },
	beside: false, frontier, updated: true, unread: [], facts, jobs: [], model: "acme/pear", asked: false, messages: [], ...over,
});
const opening = (over) => openingText(handoff(over), { carried: [], local: [] });

for (const [text, want] of [
	["/handoff", { words: "", beside: false, again: false }],
	["/handoff fix the tests first", { words: "fix the tests first", beside: false, again: false }],
	["/handoff --branch --again go on", { words: "go on", beside: true, again: true }],
	["/handoff account 2", { words: "", beside: false, again: false, account: 2 }],
	["/handoff --branch to account 3, then the tests", { words: "the tests", beside: true, again: false, account: 3 }],
	["/handoff fix account 2 in the ledger", { words: "fix account 2 in the ledger", beside: false, again: false }],
	["/handoff account 2 has a bug", { words: "account 2 has a bug", beside: false, again: false }],
	["/handoff --local", undefined],
	["/handoffs", undefined],
]) test(`typed: ${text}`, () => assert.deepEqual(typed(text), want));

test("a handoff is read back as it was saved, for its owner alone, and month-old ones go", async () => {
	const dir = join(await mkdtemp(join(tmpdir(), "handoff-")), "new");
	const first = await save(handoff(), dir);
	assert.deepEqual(await load(first), JSON.parse(JSON.stringify(handoff())));
	assert.equal((await stat(first)).mode & 0o777, 0o600);
	const old = new Date(Date.now() - 31 * 86_400_000);
	await utimes(first, old, old);
	const second = await save(handoff({ made: "2026-12-31T08:00:00.000Z" }), dir);
	assert.deepEqual((await readdir(dir)).map((name) => join(dir, name)), [second]);
});

test("a file of another version is refused", async () => {
	const path = join(await mkdtemp(join(tmpdir(), "handoff-")), "x.json");
	await writeFile(path, JSON.stringify(handoff({ version: 2 })));
	await assert.rejects(load(path), /not a handoff this version reads/);
});

test("--again takes this chat's handoff, else this folder's, else the newest", async () => {
	const dir = await mkdtemp(join(tmpdir(), "handoff-"));
	await assert.rejects(newest("any", "/w", dir), /no handoff is saved yet/);
	const from = (session, cwd) => ({ from: { engine: "omp", session, cwd, local: "/l" } });
	const own = await save(handoff({ made: "2026-12-31T01:00:00.000Z", ...from("0000-own-chat-000001", "/a") }), dir);
	const here = await save(handoff({ made: "2026-12-31T02:00:00.000Z", ...from("0000-in-here-000002", "/w") }), dir);
	const last = await save(handoff({ made: "2026-12-31T03:00:00.000Z", ...from("0000-another-000003", "/b") }), dir);
	assert.equal(await newest("0000-own-chat-000001", "/w", dir), own);
	assert.equal(await newest("0000-unknown-000009", "/w", dir), here);
	assert.equal(await newest("0000-unknown-000009", "/c", dir), last);
});

test("the new chat opens on its orders, the facts and the frontier, and reads the old chat by its id", () => {
	const text = opening();
	const at = ["[handoff]", "[1] Never commit", "Fix the prices", "E prices.py", "python3 prices.py", "Be brief.", "\n## T1 Prices\n", "\n## next\nFix discount()"].map((part) => text.indexOf(part));
	assert.ok(at.every((place, i) => place >= 0 && (i === 0 || place > at[i - 1])), `${at}\n${text}`);
	assert.match(text, /session:\/\/aaaaaaaa-old-chat-000001\?detail=result:full/);
	assert.ok(!text.includes("SHOUT."), "the text of a skill not in force came along");
});

test("jobs of the old chat are told as ended, or as still running beside", () => {
	const jobs = [{ id: "Counter", type: "task", label: "count the pears" }];
	assert.match(opening({ jobs }), /ended with the old chat[^\n]*\n- Counter task: count the pears/);
	assert.match(opening({ jobs, beside: true }), /still running in the old chat[^\n]*\n- Counter task: count the pears/);
});

test("without a frontier the old chat's last reply comes along", () => {
	const text = opening({ frontier: undefined, updated: false, reply: "Shall I fix it?" });
	assert.match(text, /left no frontier/);
	assert.match(text, /\nShall I fix it\?/);
	assert.equal(heldFrom(handoff({ frontier: undefined })), undefined);
});

test("the new chat holds the frontier with its numbers, not its files or model", () => {
	const { frontier: held } = heldFrom(handoff());
	assert.deepEqual([held.orders, held.threads], [frontier.orders, frontier.threads]);
	assert.deepEqual([held.next, held.files, held.model], [frontier.next, undefined, undefined]);
});

test("a later wake of the new chat still has the old chat's facts, before its own", () => {
	const got = factsOf([
		{ type: "custom", customType: TAKEN, data: facts },
		{ type: "message", timestamp: "2026-12-31T08:00:00.000Z", message: { role: "user", content: "Now the tests" } },
	], false, "/w");
	assert.deepEqual(got.said.map((s) => s.text), ["Fix the prices", "Now the tests"]);
	assert.deepEqual([got.files, got.commands, got.skills.map((s) => s.name)], [facts.files, facts.commands, ["terse", "loud"]]);
});
