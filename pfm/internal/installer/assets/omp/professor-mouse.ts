// Selecting text with the mouse in omp's prompt and in everything below the transcript, on omp's fullscreen screen.
// omp 19.9.1 selects in the transcript alone.
// Installed by `pfm install` as {omp home}/extensions/professor-mouse.ts; edit the
// source in the Professor clone (pfm/internal/installer/assets/omp/), never the copy.
//
// omp has no call for this, so the file works on omp's own objects: it sees each mouse event before omp does, and each
// screen before the terminal does. MISSING names what it needs of them; where one is absent it does nothing at all.
// It registers no tool, command or prompt, so nothing here reaches the model.
//
// The rows below the transcript ("the dock") go through a second one of omp's transcript pointers, so words, lines, colour
// and copying are omp's own. In the prompt the caret and omp's own field selection move, so typing replaces what is lit.

type MouseEvent = {
	row: number; col: number; button: string; action: "press" | "release" | "move" | "drag"; mods: readonly string[];
};
type InputEvent = { type: "mouse"; mouse: MouseEvent } | { type: "key"; key: { kind: string } } | { type: "focus"; focused: boolean } | { type: "paste" };
type Interceptor = (event: InputEvent) => boolean;
type Plan = { fullscreen?: readonly string[]; cursor: { row: number; col: number } | null };
type Host = {
	driver: { columns: number; present(plan: Plan): unknown };
	copySelection(): boolean; extendSelection(motion: string): boolean; requestFrame(): void;
};
type Props = { text?: string; maxLines?: number };
type Field = { props(): Props; fieldSelection: { anchor: number | null } };
type Composer = {
	field: Field; setCursor(offset: number): void; vimMode(): string | null; copySelection(): { richText: unknown } | undefined;
};
/** omp's screen object. */
type Mode = {
	composer: Composer;
	shell: {
		host?: Host; focused(): unknown;
		interceptInput(handler: Interceptor): () => void; input(event: InputEvent, options: { after: Interceptor }): void;
	};
};
type Doc = { rows: number; at(row: number): object | undefined; line(row: number): string; entry(node: object): object | undefined };
type View = { doc: Doc; top: number; rows: number; content: number; width: number; scrollbar: boolean };
type PointerHost = {
	available(): boolean; document(): Doc; scroll(by: number): void; scrollTo(row: number): void; now(): number;
	wheelLines(): number; copyOnSelect(): boolean; copy?(text: string): void;
};
type Pointer = {
	host: PointerHost; update(view: View, rows: string[], theme: unknown): void; reset(): void; copy(): boolean;
	adjust(motion: string): boolean; capture(mouse: MouseEvent, row: number): boolean; input(mouse: MouseEvent, row: number): void;
};
type Row = { start: number; textEnd: number; end: number; last: boolean };
type Span = [from: number, to: number];
type Omp = {
	TranscriptPointer: { new (host: PointerHost): Pointer; prototype: Pointer };
	transcriptLine(row: string): { text: string; cells: { start: number; col: number }[] };
	plainTranscriptText(row: string): string;
	nodeState(node: Field, name: string, init: () => number): { (): number; set(value: number): void };
	caretOf(props: Props): number;
	lastLayout(field: Field): readonly Row[];
	rowOf(rows: readonly Row[], offset: number): number;
	columnOf(text: string, row: Row, offset: number): number;
	offsetAt(text: string, rows: readonly Row[], row: number, col: number): number;
	graphemes(text: string, from: number, to: number): { at: number; text: string; width: number }[];
	lineStart(text: string, offset: number): number;
	lineEnd(text: string, offset: number): number;
	batch(run: () => void): void;
	richTextToPlainCopy(text: unknown): string;
	TAB_WIDTH: number;
};
type Ctx = { mode: string; agent: { kind: string }; ui: { onTerminalInput(handler: () => undefined): () => void } };
type Api = {
	on(event: "session_start" | "session_shutdown", handler: (event: unknown, ctx: Ctx) => unknown): void;
	pi: { InteractiveMode?: { prototype: { interceptInput?(this: Mode, handler: unknown): () => void } } };
	logger: { warn(text: string): void };
};

const AGAIN_MS = 500; // how soon a click has to follow to count as a double one, as in omp's transcript
const EDGE_MS = 50; // a row further this often while the button is held past the prompt's edge
const JOINERS = "/-+\\~_."; // these join words, so a double click takes a whole path, as in omp's transcript
const LEFT_OUT = "omp's own parts are not as this file knows them, so the mouse selects in the transcript alone";

const load = async (): Promise<Omp> => Object.assign({}, ...(await Promise.all([
	import("@oh-my-pi/pi-tui/term/transcript-pointer"), import("@oh-my-pi/pi-tui/term/transcript-cells"),
	import("@oh-my-pi/pi-tui/term/widgets"), import("@oh-my-pi/pi-tui/term/widgets/editor"),
	import("@oh-my-pi/pi-tui/term/painters/editor"), import("@oh-my-pi/pi-tui/reactive"),
	import("@oh-my-pi/pi-tui/text/width"), import("@oh-my-pi/pi-coding-agent/atoms"),
])));

/** The first part of omp that is not there, or undefined when all are. */
const missing = (omp: Omp, mode: Mode | undefined): string | undefined => {
	const parts: [string, object | undefined, string[]][] = [
		["TranscriptPointer", omp.TranscriptPointer?.prototype, ["update", "reset", "copy", "adjust", "capture", "input"]],
		["omp", omp, [
			"transcriptLine", "plainTranscriptText", "nodeState", "caretOf", "lastLayout", "rowOf", "columnOf", "offsetAt",
			"graphemes", "lineStart", "lineEnd", "batch", "richTextToPlainCopy",
		]],
		["shell", mode?.shell, ["focused", "interceptInput", "input"]],
		["composer", mode?.composer, ["setCursor", "vimMode", "copySelection"]],
		["field", mode?.composer?.field, ["props"]],
	];
	for (const [name, part, calls] of parts) {
		const absent = calls.find((call) => typeof (part as Record<string, unknown> | undefined)?.[call] !== "function");
		if (absent) return `${name}.${absent}`;
	}
	return mode!.composer.field.fieldSelection ? undefined : "field.fieldSelection";
};

let words: Intl.Segmenter | undefined;
/** The word around `offset`, or the blank or sign there. */
export const wordAt = (text: string, offset: number): Span => {
	let [from, to] = [0, 0];
	let before = { word: false, joiner: false };
	words ??= new Intl.Segmenter(undefined, { granularity: "word" });
	for (const { segment, index, isWordLike } of words.segment(text)) {
		const joiner = segment.length === 1 && JOINERS.includes(segment);
		const word = !!isWordLike || joiner;
		if (!(before.word && word && (before.joiner || joiner))) {
			if (to > offset) break;
			from = index;
		}
		to = index + segment.length;
		before = { word, joiner };
	}
	return [from, to];
};

/** Turns the selection on; the returned call turns it off and leaves omp as it was. */
const selection = (omp: Omp, mode: Mode): (() => void) => {
	const { composer, shell } = mode;
	const { field } = composer;
	const pointers = omp.TranscriptPointer.prototype;
	const update = pointers.update;
	let native: Pointer | undefined; // the transcript's
	let dockTop = 0; // the screen's first row below the transcript
	pointers.update = function (view, rows, theme) {
		native = this;
		dockTop = view.rows;
		update.call(this, view, rows, theme);
	};

	let plan: Plan | undefined; // the screen as omp last drew it
	let wrapped: { host: Host; undo(): void } | undefined;
	const frame = () => wrapped?.host.requestFrame();

	// The dock.
	const node = {};
	let kept: readonly string[] = []; // its rows as they are lit, which may be older than the ones omp draws now
	let keptTop = 0;
	let keptScreen = [0, 0];
	let held: { mouse: MouseEvent; moved: boolean; caret: boolean } | undefined; // the button is down
	let uncopied = false; // what is lit waits for the copy key
	let engaged = false; // rows may be lit
	let used = false; // the key in hand was for the selection
	let pressed = Number.NEGATIVE_INFINITY; // when
	const doc = (): Doc => {
		const rows = kept;
		const entry = { node, top: 0, lead: 0, index: 0, size: rows.length };
		return {
			rows: rows.length, line: (row) => rows[row], entry: (of) => (of === node ? entry : undefined),
			at: (row) => (row >= 0 && row < rows.length ? entry : undefined),
		};
	};
	const dock = new omp.TranscriptPointer({
		available: () => native!.host.available(), document: doc, scroll() {}, scrollTo() {}, now: () => native!.host.now(),
		wheelLines: () => 0, copyOnSelect: () => native!.host.copyOnSelect(), copy: (text) => native!.host.copy?.(text),
	});
	const lit = (): string[] => {
		const rows = kept.slice();
		update.call(dock, { doc: doc(), top: 0, rows: rows.length, content: rows.length, width: keptScreen[0], scrollbar: false }, rows, undefined);
		return rows;
	};
	const anyLit = () => lit().some((row, i) => row !== kept[i]);
	const endDock = () => {
		dock.reset();
		held = undefined;
		uncopied = false;
		pressed = Number.NEGATIVE_INFINITY;
		if (engaged) frame();
		engaged = false;
	};
	const keep = (screen: readonly string[], columns: number) => {
		kept = screen.slice(dockTop);
		keptTop = dockTop;
		keptScreen = [columns, screen.length];
	};
	/** The screen omp drew, with the dock's lit rows put over it. */
	const light = (drawn: Plan, columns: number): Plan => {
		const screen = drawn.fullscreen;
		if (!screen || !native?.host.available() || keptScreen[0] !== columns || keptScreen[1] !== screen.length) {
			endDock();
			return drawn;
		}
		// Rows tick, so they stand still while the button is down, until a further click can no longer follow, and until copied.
		if (!held && !uncopied && native.host.now() - pressed > AGAIN_MS) {
			if (screen.length - dockTop !== kept.length) {
				endDock();
				return drawn;
			}
			keep(screen, columns); // the pointer lets go when the text at either end is another now
		}
		const rows = lit();
		const shown = screen.slice();
		let any = false;
		for (const [i, row] of rows.entries()) {
			if (row !== kept[i]) any = true;
			else if (!held) continue;
			shown[keptTop + i] = row;
		}
		if (!any && !held) engaged = false;
		return { ...drawn, fullscreen: shown };
	};
	const plain = (row: string | undefined) => omp.plainTranscriptText(row ?? "").replace(/\d+/g, "").trimEnd();
	/** A press and its release at one cell: what omp does on a click, or the caret in vim's normal mode. */
	const click = ({ mouse, caret }: { mouse: MouseEvent; caret: boolean }) => {
		if (caret) {
			const prompt = plan && measure(plan);
			if (prompt && within(prompt, mouse.row)) place(prompt, clickAt(prompt, rowAt(prompt, mouse.row), mouse.col));
			return;
		}
		let { row } = mouse;
		const now = plan?.fullscreen ?? [];
		if (now.length - dockTop !== kept.length) { // the dock grew or shrank under the button: the row clicked may be elsewhere
			const text = plain(kept[row - keptTop]);
			row = now.findIndex((line, i) => i >= dockTop && plain(line) === text);
			if (row < 0) return; // gone: what stands there now was not clicked
		}
		for (const action of ["press", "release"] as const)
			shell.input({ type: "mouse", mouse: { ...mouse, row, action } }, { after: onInput });
	};

	// The prompt.
	type Prompt = { text: string; rows: readonly Row[]; top: number; limit: number; left: number; screenTop: number };
	type Unit = "cell" | "word" | "line";
	let prompt: Prompt | undefined; // while the button is down
	let drag: { unit: Unit; base: Span; caret: number | undefined; row: number; col: number; slip: number } | undefined;
	let last: { row: number; word: Span; count: number; time: number } | undefined; // click
	let edge: ReturnType<typeof setInterval> | undefined;
	/** Where the prompt's text stands on the screen, read off the terminal's cursor: omp's prompt shapes differ. */
	const measure = ({ cursor }: Plan): Prompt | undefined => {
		if (!cursor || shell.focused() !== field) return undefined;
		const props = field.props();
		const text = props.text ?? "";
		if (!text) return undefined;
		const caret = omp.caretOf(props);
		const rows = omp.lastLayout(field);
		const row = omp.rowOf(rows, caret);
		const limit = props.maxLines ?? Number.POSITIVE_INFINITY;
		let top = 0;
		if (rows.length > limit) {
			top = Math.max(0, Math.min(omp.nodeState(field, "scroll", () => 0)(), rows.length - limit));
			top = Math.max(row - limit + 1, Math.min(row, top));
		}
		return { text, rows, top, limit, left: cursor.col - omp.columnOf(text, rows[row], caret), screenTop: cursor.row - row + top };
	};
	const bottom = ({ rows, top, limit }: Prompt) => Math.min(rows.length, top + limit);
	const rowAt = ({ top, screenTop }: Prompt, row: number) => top + row - screenTop;
	const within = (on: Prompt, row: number) => rowAt(on, row) >= on.top && rowAt(on, row) < bottom(on);
	/** Whether the screen shows the prompt's own characters there: a label omp draws over them has other cells. */
	const shows = (on: Prompt, screen: readonly string[], row: number) => {
		const { text, cells } = omp.transcriptLine(screen[row]);
		const from = cells.find((cell) => cell.col >= on.left)?.start ?? text.length;
		const { start, textEnd } = on.rows[rowAt(on, row)];
		return text.startsWith(on.text.slice(start, textEnd).replaceAll("\t", " ".repeat(omp.TAB_WIDTH)), from);
	};
	const cellAt = ({ text, rows, left }: Prompt, row: number, col: number): Span => {
		const { start, textEnd, end, last } = rows[row];
		let cells = left;
		for (const { at, text: letter, width } of omp.graphemes(text, start, textEnd)) {
			cells += width;
			if (cells > col) return [at, at + letter.length];
		}
		return last ? [textEnd, textEnd] : [end, end];
	};
	const clickAt = (on: Prompt, row: number, col: number): number => {
		const at = omp.offsetAt(on.text, on.rows, row, Math.max(0, col - on.left));
		const { start, textEnd } = on.rows[row];
		const vim = composer.vimMode();
		if (at < textEnd || at === start || vim === null || vim === "insert") return at;
		return omp.graphemes(on.text, start, textEnd).at(-1)!.at; // vim's normal mode stands on a letter, never behind the last
	};
	const unitAt = (on: Prompt, unit: Unit, cell: Span): Span => {
		if (unit === "cell") return cell;
		const start = omp.lineStart(on.text, cell[0]);
		const end = omp.lineEnd(on.text, cell[0]);
		if (unit === "line") return [start, end];
		if (cell[0] === cell[1]) return cell;
		const [from, to] = wordAt(on.text.slice(start, end), cell[0] - start);
		return [start + from, start + to];
	};
	const place = (on: Prompt, caret: number, anchor = caret) => {
		omp.batch(() => {
			if (anchor !== caret) { // coming from the far side, the caret leaves an image or paste mark at the end that takes it in whole
				composer.setCursor(anchor < caret ? on.text.length : 0);
				composer.setCursor(anchor);
				anchor = omp.caretOf(field.props());
			}
			composer.setCursor(caret);
		});
		const now = omp.caretOf(field.props());
		field.fieldSelection.anchor = anchor === now || on.text === "" ? null : anchor; // after the caret: moving it voids the anchor
		if (Number.isFinite(on.limit)) { // held where it is, or the rows would run away under the pointer
			const row = omp.rowOf(on.rows, now);
			on.top = Math.max(0, row - on.limit + 1, Math.min(row, on.top));
			omp.nodeState(field, "scroll", () => 0).set(on.top);
		}
		frame();
	};
	/** Moves the selection's free end to `row` of the text, whole units at a time. */
	const extend = (on: Prompt, row: number) => {
		const { unit, base, caret, col } = drag!;
		const to: Span = row < 0 ? [0, 0] : row >= on.rows.length ? [on.text.length, on.text.length] : unitAt(on, unit, cellAt(on, row, col));
		if (caret !== undefined && to[0] === base[0] && to[1] === base[1]) place(on, caret);
		else if (to[0] >= base[0]) place(on, Math.max(base[1], to[1]), base[0]);
		else place(on, to[0], base[1]);
		// Behind the last letter of a wrapped row the caret stands in the next one, which may have moved the rows by one.
		drag!.slip = Math.max(0, Math.min(omp.rowOf(on.rows, omp.caretOf(field.props())) - row, rowAt(on, drag!.row) - row));
	};
	const endDrag = () => {
		clearInterval(edge);
		edge = drag = prompt = undefined;
	};
	const follow = (row: number, col: number) => {
		const on = prompt!;
		if (row === drag!.row && col === drag!.col) return;
		const slip = row === drag!.row ? drag!.slip : 0;
		drag = { ...drag!, row, col };
		const at = rowAt(on, row) - slip;
		if (at >= on.top - slip && at < bottom(on)) {
			clearInterval(edge);
			edge = undefined;
			extend(on, at);
			return;
		}
		const up = at < on.top;
		if (up ? on.top === 0 : bottom(on) === on.rows.length) extend(on, up ? -1 : on.rows.length);
		else edge ??= setInterval(() => {
			if (!prompt || !drag || !native?.host.available()) return endDrag();
			const above = drag.row < prompt.screenTop;
			const next = above ? prompt.top - 1 : bottom(prompt);
			extend(prompt, next);
			if (next >= 0 && next < prompt.rows.length) return;
			clearInterval(edge);
			edge = undefined;
		}, EDGE_MS);
	};
	const pressPrompt = (on: Prompt, { row, col, mods }: MouseEvent) => {
		const at = rowAt(on, row);
		const cell = cellAt(on, at, col);
		const word = unitAt(on, "word", cell);
		const time = native!.host.now();
		const again = last && !mods.length && time - last.time <= AGAIN_MS && last.row === at && last.word[0] === word[0] && last.word[1] === word[1];
		const count = again ? (last!.count % 3) + 1 : 1;
		last = { row: at, word, count, time };
		prompt = on;
		if (mods.length) {
			const from = field.fieldSelection.anchor ?? omp.caretOf(field.props());
			drag = { unit: "cell", base: [from, from], caret: undefined, row, col, slip: 0 };
			extend(on, at);
			return;
		}
		const unit = count === 1 ? "cell" : count === 2 ? "word" : "line";
		const caret = unit === "cell" ? clickAt(on, at, col) : undefined;
		drag = { unit, base: unitAt(on, unit, cell), caret, row, col, slip: 0 };
		extend(on, at);
	};
	const copyPrompt = (): boolean => {
		const chosen = composer.copySelection();
		const text = chosen && omp.richTextToPlainCopy(chosen.richText);
		if (!text || !native?.host.copy) return false;
		native.host.copy(text);
		return true;
	};

	const wrap = () => {
		const { host } = shell;
		if (host === wrapped?.host) return;
		wrapped?.undo();
		wrapped = undefined;
		if (!host) return;
		const { driver, copySelection, extendSelection } = host;
		const { present } = driver;
		driver.present = (drawn) => {
			plan = drawn;
			if (drag) prompt = measure(drawn) ?? prompt;
			return present.call(driver, engaged ? light(drawn, driver.columns) : drawn);
		};
		host.copySelection = () => {
			if (engaged && dock.copy()) {
				used = true;
				uncopied = false;
				return true;
			}
			return copySelection.call(host) || copyPrompt();
		};
		host.extendSelection = (motion) => {
			if (!engaged || !dock.adjust(motion)) return extendSelection.call(host, motion);
			used = true;
			frame();
			return true;
		};
		wrapped = { host, undo: () => Object.assign(host, { copySelection, extendSelection }) && Object.assign(driver, { present }) };
	};

	const press = (mouse: MouseEvent): boolean => {
		wrap();
		const screen = plan?.fullscreen;
		if (!screen || !native?.host.available()) {
			endDock();
			return false;
		}
		const now = native.host.now();
		const shifted = mouse.mods.length === 1 && mouse.mods[0] === "shift";
		if (mouse.mods.length && !shifted) return false;
		const on = mouse.row >= dockTop ? measure(plan!) : undefined;
		const inPrompt = !!on && within(on, mouse.row) && shows(on, screen, mouse.row);
		const vim = composer.vimMode();
		if (inPrompt && (vim === null || vim === "insert")) {
			endDock();
			native.reset();
			pressPrompt(on, mouse);
			return true;
		}
		if (shifted) return false;
		field.fieldSelection.anchor = null; // one selection at a time
		if (mouse.row < dockTop) {
			endDock();
			return false;
		}
		native.reset();
		const at = mouse.row - keptTop;
		// The second click of a double one meets the rows of the first, unless the first one changed what stands there.
		if (now - pressed > AGAIN_MS || screen.length - dockTop !== kept.length || plain(screen[mouse.row]) !== plain(kept[at]))
			keep(screen, wrapped!.host.driver.columns);
		pressed = now;
		uncopied = false;
		held = { mouse, moved: false, caret: inPrompt && vim === "normal" };
		engaged = true;
		lit(); // tells the pointer the rows it is pressed on
		dock.input(mouse, mouse.row - keptTop);
		frame();
		return true;
	};
	const onMouse = (mouse: MouseEvent): boolean => {
		if (mouse.action === "press") {
			if (mouse.button.startsWith("wheel-")) return false;
			endDrag();
			if (held) endDock();
			return mouse.button === "left" && press(mouse);
		}
		if (!held && !drag) return false;
		if (mouse.action === "move") { // no button is down: the release was lost
			endDrag();
			endDock();
			return false;
		}
		if (mouse.button !== "left" && mouse.button !== "none") return false;
		if (drag) {
			follow(mouse.row, mouse.col);
			if (mouse.action === "release") {
				endDrag();
				if (field.fieldSelection.anchor !== null && native!.host.copyOnSelect()) copyPrompt();
			}
			return true;
		}
		const was = held!;
		if (mouse.row !== was.mouse.row || mouse.col !== was.mouse.col) was.moved = true;
		dock.capture(mouse, mouse.row - keptTop);
		if (mouse.action === "release") {
			held = undefined;
			const any = anyLit();
			uncopied = any && !native!.host.copyOnSelect();
			if (!any && !was.moved) click(was);
		}
		frame();
		return true;
	};
	const onInput: Interceptor = (event) => {
		if (event.type === "mouse") return onMouse(event.mouse);
		if (event.type === "focus") {
			if (event.focused) return false;
			endDrag();
			if (held) endDock();
			return false;
		}
		if (event.type !== "paste" && (event.type !== "key" || event.key.kind === "release")) return false;
		endDrag();
		if (!engaged) return false;
		// Any key but the ones for a selection ends the dock's; omp alone knows which key that is.
		used = false;
		shell.input(event, { after: onInput });
		if (!used) endDock();
		return true;
	};

	wrap();
	const listening = shell.interceptInput(onInput);
	return () => {
		listening();
		endDrag();
		endDock();
		wrapped?.undo();
		pointers.update = update;
	};
};

export default function (pi: Api): void {
	let off: (() => void) | undefined;
	let gone = false;
	/** Registering an input listener passes through omp's screen object, so one registration, undone at once, finds it. */
	const findScreen = (ctx: Ctx): Mode | undefined => {
		const prototype = pi.pi.InteractiveMode?.prototype;
		const intercept = prototype?.interceptInput;
		if (!prototype || !intercept) return undefined;
		let found: Mode | undefined;
		prototype.interceptInput = function (handler) {
			found = this;
			return intercept.call(this, handler);
		};
		try {
			ctx.ui.onTerminalInput(() => undefined)();
		} finally {
			prototype.interceptInput = intercept;
		}
		return found;
	};
	pi.on("session_start", async (_event, ctx) => {
		if (off || ctx.mode !== "tui" || ctx.agent.kind !== "main") return;
		try {
			const omp = await load();
			if (gone || off) return;
			const mode = findScreen(ctx);
			const absent = missing(omp, mode);
			if (absent) pi.logger.warn(`professor-mouse: no ${absent}; ${LEFT_OUT}`);
			else off = selection(omp, mode!);
		} catch (error) {
			pi.logger.warn(`professor-mouse: ${error}; ${LEFT_OUT}`);
		}
	});
	pi.on("session_shutdown", () => {
		gone = true;
		off?.();
		off = undefined;
	});
}
