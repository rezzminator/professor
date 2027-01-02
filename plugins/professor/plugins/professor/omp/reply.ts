// Every reply in the chat in an easier look (replytext.ts): each sentence on a row of its own, and bold word starts.
// Only the drawing changes: the session, a copy and the model keep the text as written. omp asks for it while its
// setting extensionRenderers.assistantText is on, which pfm switches on; `/read on|off|lines|bold` (read.ts) is the
// owner's own switch.
import { mkdirSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { dirname, join } from "node:path";
import type { Token } from "./readtext.ts";
import { easier } from "./replytext.ts";
import type { Look } from "./replytext.ts";

type Reply = { text: string; streaming: boolean };
export type Api = {
	registerAssistantTextRenderer(draw: (reply: Reply) => string | undefined): void;
	logger: { warn(text: string): void };
};
type Kept = Look & { on: boolean };
type Entry = { type: string; message?: { role: string; timestamp?: number } };
export type Chat = {
	sessionManager: { getBranch(): Entry[] };
	ui: { notify(text: string, type: "info"): void; rerenderMessage(timestamp: number): void };
};

const file = () => join(process.env.XDG_STATE_HOME || join(homedir(), ".local/state"), "pfm/omp-replies.json");

function load(warn: (text: string) => void): Kept {
	const kept: Kept = { on: true, lines: true, bold: false };
	try {
		const read = JSON.parse(readFileSync(file(), "utf8")) as Partial<Kept>;
		for (const key of ["on", "lines", "bold"] as const) if (typeof read[key] === "boolean") kept[key] = read[key];
	} catch (error) {
		if ((error as NodeJS.ErrnoException).code !== "ENOENT") warn(`professor-reply: settings not read: ${error}`);
	}
	return kept;
}

let kept: Kept | undefined;
/** Hands omp the renderer, once. While omp holds one, replies come without its smooth typing, so an unused one is not handed over. */
let register: (() => void) | undefined;

/** Started once omp's lexer is there, since a renderer must answer at once. */
export default async function (pi: Api): Promise<void> {
	const { lexMarkdown } = await import("@oh-my-pi/pi-tui/text/markdown/lexer");
	const draw = easier(lexMarkdown as (source: string) => Token[]);
	const look = kept = load((text) => pi.logger.warn(text));
	register = () => {
		register = undefined;
		pi.registerAssistantTextRenderer(({ text, streaming }) => look.on ? draw(text, look, streaming) : undefined);
	};
	if (look.on && (look.lines || look.bold)) register();
}

export const SWITCHES = ["on", "off", "lines", "bold"] as const;

/** Turns the look or one of its two parts on or off, for this chat at once and for every later one. */
export function change(word: (typeof SWITCHES)[number], chat: Chat): void {
	if (!kept) throw new Error("the look of replies did not start; omp's log says why");
	if (word === "on" || word === "off") kept.on = word === "on";
	else if (kept.on) kept[word] = !kept[word];
	else Object.assign(kept, { on: true, [word]: true });
	// Switched on with both parts off, it would change nothing.
	if (word === "on" && !kept.lines && !kept.bold) kept.lines = true;
	if (kept.on) register?.();
	const path = file();
	mkdirSync(dirname(path), { recursive: true });
	writeFileSync(`${path}.${process.pid}`, JSON.stringify(kept));
	renameSync(`${path}.${process.pid}`, path);
	for (const { type, message } of chat.sessionManager.getBranch()) {
		if (type === "message" && message?.role === "assistant" && message.timestamp) chat.ui.rerenderMessage(message.timestamp);
	}
	const parts = [kept.lines && "a row per sentence", kept.bold && "bold word starts"].filter(Boolean).join(", ");
	chat.ui.notify(`Replies: ${kept.on && parts ? parts : "as omp draws them"}. Other open chats follow after /reload`, "info");
}
