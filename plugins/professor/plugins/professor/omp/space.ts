// `/pfm:space [name]`: moves this chat to a Herdr workspace, or with no name back to its project's. Typed, code alone
// does it, as in Claude Code: `pfm chat space` moves the chat and its one line shows on the screen, never to a model.
import { execFile } from "node:child_process";
import { homedir } from "node:os";
import { join } from "node:path";

type Chat = {
	agent: { kind: "main" | "sub" };
	sessionManager: { getSessionId(): string; getSessionFile(): string | undefined };
	ui: { notify(text: string, type: "info" | "warning"): void };
};
type Api = { registerCommand(name: string, command: { description: string; handler(words: string, chat: Chat): Promise<void> }): void };

const SLOW_MS = 60_000;

/** The name typed, "" for none; undefined for more than one word outside quotes, an empty name or a flag. */
const named = (words: string): string | undefined => {
	const typed = words.trim();
	if (!typed) return "";
	const quoted = /^(["'])(.*)\1$/.exec(typed)?.[2];
	const name = (quoted ?? typed).trim();
	return !name || name.startsWith("-") || /["']/.test(name) || (quoted === undefined && /\s/.test(name)) ? undefined : name;
};

/** pfm's answer, or its reason as the rejection. */
function move(name: string, { sessionManager }: Chat): Promise<string> {
	const binary = process.env.PFM_BIN || join(homedir(), ".local/bin/pfm");
	// What omp gives its own shells: crosschat knows the calling chat by it, also after /new.
	const env = { ...process.env, CROSSCHAT_SESSION: "", PI_SESSION_ID: sessionManager.getSessionId(), PI_SESSION_FILE: sessionManager.getSessionFile() ?? "" };
	const { promise, resolve, reject } = Promise.withResolvers<string>();
	execFile(binary, ["chat", "space", ...(name ? [name] : [])], { env, timeout: SLOW_MS }, (error, stdout, stderr) => {
		if (error?.killed) reject(new Error(`no answer within ${SLOW_MS / 1_000} seconds; the space may still be set`));
		else if (error) reject(new Error(stderr.trim() || error.message));
		else resolve(stdout.trim());
	});
	return promise;
}

export default function (pi: Api): void {
	pi.registerCommand("pfm:space", {
		description: 'Move this chat to a Herdr workspace: name · "two words" · nothing returns it to its project\'s',
		async handler(words, chat) {
			if (chat.agent.kind !== "main") return chat.ui.notify("/pfm:space is typed in the main chat", "warning");
			const name = named(words);
			if (name === undefined) return chat.ui.notify('usage: /pfm:space [name], a name of several words in quotes', "warning");
			// Not awaited: omp holds the prompt until a command returns.
			void move(name, chat).then(
				(line) => chat.ui.notify(line, "info"),
				(error: Error) => chat.ui.notify(`/pfm:space failed: ${error.message}`, "warning"),
			);
		},
	});
}
