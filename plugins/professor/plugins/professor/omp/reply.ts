// Every reply in the chat in an easier look (replytext.ts): each sentence on a row of its own in a narrow
// column, and bold word starts.
// Only the drawing changes: the session, a copy and the model keep the text as written. omp asks for it while its
// setting extensionRenderers.assistantText is on, which pfm switches on; `/read on|off|lines|bold` (read.ts) is the
// owner's own switch.
import { mkdirSync, openSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { dirname, join } from "node:path";
import { WriteStream } from "node:tty";
import type { Token } from "./readtext.ts";
import { easier } from "./replytext.ts";
import type { Look } from "./replytext.ts";

type Reply = { text: string; streaming: boolean };
export type Api = {
	registerAssistantTextRenderer(draw: (reply: Reply) => string | undefined): void;
	on(event: "session_start" | "session_switch" | "session_shutdown", run: (event: unknown, chat: Chat & { agent: { kind: string } }) => void): void;
	logger: { warn(text: string): void };
};
type Kept = Omit<Look, "column"> & { on: boolean };
type Entry = { type: string; message?: { role: string; timestamp?: number } };
export type Chat = {
	sessionManager: { getBranch(): Entry[] };
	ui: { notify(text: string, type: "info"): void; rerenderMessage(timestamp: number): void };
};

/** The width of a book's row; a pane without this much room and a little for a list's indent breaks the rows itself. */
const COLUMN = 80, ROOM = 10;

/** The terminal's width now; omp draws on a stream of its own, and `process.stdout` keeps the width of its start. */
function terminalWidth(): number {
	try {
		const terminal = new WriteStream(openSync("/dev/tty", "w"));
		const { columns } = terminal;
		terminal.destroy();
		return columns;
	} catch {
		return 0; // no terminal: nobody looks, and the text stays unbroken
	}
}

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
export default async function (pi: Api, width = terminalWidth): Promise<void> {
	const { lexMarkdown } = await import("@oh-my-pi/pi-tui/text/markdown/lexer");
	const draw = easier(lexMarkdown as (source: string) => Token[]);
	const look = kept = load((text) => pi.logger.warn(text));
	register = () => {
		register = undefined;
		pi.registerAssistantTextRenderer(({ text, streaming }) => look.on ? draw(text, { ...look, column }, streaming) : undefined);
	};
	if (look.on && (look.lines || look.bold)) register();

	// omp does not ask again when the pane changes its width.
	const fitting = () => width() >= COLUMN + ROOM ? COLUMN : 0;
	let chat: Chat | undefined, column = fitting();
	const resized = () => {
		const fits = fitting();
		if (column === fits) return;
		column = fits;
		if (chat && look.on && look.lines) redraw(chat);
	};
	pi.on("session_start", (_, started) => {
		if (started.agent.kind !== "main") return;
		chat = started;
		process.off("SIGWINCH", resized).on("SIGWINCH", resized);
		resized();
	});
	pi.on("session_switch", (_, switched) => { if (chat) chat = switched; });
	pi.on("session_shutdown", () => { process.off("SIGWINCH", resized); });
}

function redraw(chat: Chat): void {
	for (const { type, message } of chat.sessionManager.getBranch()) {
		if (type === "message" && message?.role === "assistant" && message.timestamp) chat.ui.rerenderMessage(message.timestamp);
	}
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
	redraw(chat);
	const parts = [kept.lines && "a row per sentence", kept.bold && "bold word starts"].filter(Boolean).join(", ");
	chat.ui.notify(`Replies: ${kept.on && parts ? parts : "as omp draws them"}. Other open chats follow after /reload`, "info");
}
