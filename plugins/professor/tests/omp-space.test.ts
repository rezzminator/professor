import { chmodSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import space from "../plugins/professor/omp/space.ts";

type Command = Parameters<Parameters<typeof space>[0]["registerCommand"]>[1];

let folder = "";
beforeEach(() => {
	folder = mkdtempSync(join(tmpdir(), "omp-space-"));
});
afterEach(() => {
	vi.unstubAllEnvs();
	rmSync(folder, { recursive: true, force: true });
});

/** Types `/pfm:space words` in a chat whose pfm is `script`, and gives what the screen then says. */
async function typed(words: string, script: string, kind: "main" | "sub" = "main"): Promise<string[]> {
	const binary = join(folder, "pfm");
	writeFileSync(binary, `#!/bin/sh\n${script}\n`);
	chmodSync(binary, 0o755);
	vi.stubEnv("PFM_BIN", binary);
	vi.stubEnv("CROSSCHAT_SESSION", "another-chat");
	vi.stubEnv("PI_SESSION_ID", "an-older-chat");
	let command: Command | undefined;
	space({ registerCommand: (_name, given) => void (command = given) });
	const { promise, resolve } = Promise.withResolvers<string[]>();
	await command!.handler(words, {
		agent: { kind },
		sessionManager: { getSessionId: () => "this-chat", getSessionFile: () => "/sessions/this-chat.jsonl" },
		ui: { notify: (text, type) => resolve([type, text]) },
	});
	return promise;
}

const ECHO = 'echo "$#:$*:$3:$PI_SESSION_ID:$PI_SESSION_FILE:$CROSSCHAT_SESSION"';

test.each([
	["glass", "3:chat space glass:glass"],
	['  "two words" ', "3:chat space two words:two words"],
	["'two words'", "3:chat space two words:two words"],
	["", "2:chat space:"],
])("%j reaches pfm as one name, for the chat on the screen", async (words, want) => {
	expect(await typed(words, ECHO)).toEqual(["info", `${want}:this-chat:/sessions/this-chat.jsonl:`]);
});

test.each(["two words", '""', '"a" "b"', '"open', "--help"])("%j is refused with the usage and never reaches pfm", async (words) => {
	expect(await typed(words, ECHO)).toEqual(["warning", expect.stringMatching(/^usage: \/pfm:space/)]);
});

test("pfm's reason for a failure is shown", async () => {
	expect(await typed("~", "echo \"the name is home's place\" >&2; exit 1")).toEqual(["warning", "/pfm:space failed: the name is home's place"]);
});

test("a sub-agent's chat is not moved", async () => {
	expect(await typed("glass", ECHO, "sub")).toEqual(["warning", "/pfm:space is typed in the main chat"]);
});
