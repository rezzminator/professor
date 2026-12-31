// crosschat in every omp: its tools (chats, message, new_chat, end_chat) in a main chat, and the messages other chats
// send to it. crosschat loads its extension by itself only into an omp it starts; this brings the same one, the
// installed crosschat's own, into an omp opened any other way. Loaded twice, it runs once.
// Installed by `pfm install` as {omp home}/extensions/professor-crosschat.ts; edit the
// source in the Professor clone (pfm/internal/installer/assets/omp/), never the copy.
//
// It adds no word of its own to what a model reads. Without crosschat's binary it does nothing.

import { execFile } from "node:child_process";
import { existsSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { promisify } from "node:util";

const LIMIT_MS = 10_000;

export default async function (pi: unknown): Promise<void> {
	const binary = process.env.CROSSCHAT_BIN || join(process.env.CROSSCHAT_HOME || join(homedir(), ".local/share/crosschat"), "bin/crosschat");
	if (!existsSync(binary)) return;
	const { stdout } = await promisify(execFile)(binary, ["omp-extension"], { timeout: LIMIT_MS });
	const crosschat = (await import(pathToFileURL(stdout.trim()).href)) as { default(pi: unknown): void };
	crosschat.default(pi);
}
