// The professor plugin's part for omp (Oh My Pi), loaded as an extension. `pfm install` copies it to
// {omp home}/extensions/professor-plugin.ts: edit it here, never the installed copy.
//
// A `wait` that a message ended leaves no line in the chat. omp draws "Wait interrupted by message", which reads as if
// the user had broken something; only the pause ended, the turn and every running job go on. Display alone: the session
// and what the model reads stay as they are. omp asks a presenter only while its setting
// `extensionRenderers.transcriptPresenters` is on.

type Content = readonly { readonly type: string; readonly id?: string; readonly name?: string; readonly text?: string }[];
export type Message = {
	readonly role: string;
	readonly content?: string | Content;
	readonly customType?: string;
	readonly toolCallId?: string;
	readonly toolName?: string;
	readonly details?: unknown;
};
export type Entry = { readonly type: string; readonly message?: Message; readonly customType?: string };
export type Block = {
	readonly type: string;
	readonly id: string;
	readonly toolName?: string;
	readonly result?: { readonly details?: unknown };
	readonly isError?: boolean;
	readonly isPartial?: boolean;
};
type Ctx = {
	readonly mode: string;
	readonly agent: { readonly kind: string };
	readonly sessionManager: { getBranch(): readonly Entry[] };
	readonly ui: { refreshTranscript(ids: readonly string[]): void };
};
export type Omp = {
	on(event: string, handler: (event: { readonly message?: Message }, ctx: Ctx) => void): void;
	/** Absent before omp 19.9. */
	registerTranscriptPresenter?(presenter: (block: Block) => 'hidden' | undefined): unknown;
};

const JOB_OUTPUT = 'async-notify'; // the message with the output lines that woke a wait

const interrupted = (details: unknown): boolean =>
	typeof details === 'object' && details !== null && 'interrupted' in details && details.interrupted === true;

/**
 * Follows the chat's messages for the waits whose card must stay: omp draws the job output that woke a wait inside that
 * wait's card, and hands it on to the card of the next wait when nothing came between.
 */
export class Waits {
	/** The ids of the waits whose card holds job output. */
	readonly withOutput = new Set<string>();
	#last: string | undefined; // the newest wait a message ended, while nothing came after it
	#carried = false; // its card holds job output

	follow(message: Message): void {
		if (message.role === 'toolResult') {
			const id = message.toolCallId;
			const open = message.toolName === 'wait' && id !== undefined && interrupted(message.details);
			this.#last = open ? id : undefined;
			this.#carried = open && this.withOutput.has(id);
		} else if (message.role === 'custom' && message.customType === JOB_OUTPUT) {
			if (this.#last === undefined) return;
			this.withOutput.add(this.#last);
			this.#carried = true;
		} else if (message.role === 'assistant') {
			const calls = typeof message.content === 'object' ? message.content.filter((part) => part.type === 'toolCall') : [];
			const next = calls[0];
			if (this.#carried && next?.name === 'wait' && next.id !== undefined) this.withOutput.add(next.id);
			this.#last = undefined;
			this.#carried = false;
		}
	}

	hides(block: Block): boolean {
		return (
			block.type === 'toolCall' && block.toolName === 'wait' && block.isPartial === false && block.isError === false &&
			interrupted(block.result?.details) && !this.withOutput.has(block.id)
		);
	}
}

export default function professor(omp: Omp): void {
	if (!omp.registerTranscriptPresenter) return;
	let waits = new Waits();
	omp.registerTranscriptPresenter((block) => (waits.hides(block) ? 'hidden' : undefined));

	/** Follows a message and has omp draw again the cards it changed the answer for. */
	const follow = (message: Message | undefined, ctx: Ctx) => {
		if (!message || ctx.mode !== 'tui' || ctx.agent.kind !== 'main') return;
		const before = waits.withOutput.size;
		waits.follow(message);
		if (waits.withOutput.size > before) ctx.ui.refreshTranscript([...waits.withOutput].slice(before));
	};
	omp.on('message_end', (event, ctx) => follow(event.message, ctx));

	/** Reads the chat now on screen from its start. */
	const read = (_event: unknown, ctx: Ctx) => {
		if (ctx.mode !== 'tui' || ctx.agent.kind !== 'main') return;
		waits = new Waits();
		for (const entry of ctx.sessionManager.getBranch()) {
			if (entry.type === 'message' && entry.message) waits.follow(entry.message);
			else if (entry.type === 'custom_message') waits.follow({ role: 'custom', customType: entry.customType });
		}
		if (waits.withOutput.size > 0) ctx.ui.refreshTranscript([...waits.withOutput]);
	};
	for (const event of ['session_start', 'session_switch', 'session_branch', 'session_tree']) omp.on(event, read);
}
