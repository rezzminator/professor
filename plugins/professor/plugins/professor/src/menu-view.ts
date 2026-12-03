// The chat menu's drawing: from the frame, the view's state, the window's size and the clock to exactly one line per
// row of the window, each a run of styled spans, then those lines as the surface's elements. Minimal by design: one
// line per chat, nothing boxed, the theme's colours by key. Columns drop as the width shrinks, the age last and the
// name never; a tree that would pass the engine's bounds leaves its last list lines blank instead.

import type { ClientElements, RenderElement } from 'claude-code';
import { menuPending, type MenuFrame, type MenuView } from './menu-keys';
import type { MenuRow } from './menu-props';
import type { MenuLine } from './menu-search';
import { cells } from './text';

export type MenuStyle = { color?: string; bold?: true; dimColor?: true; italic?: true };
export type MenuSpan = { text: string; style?: MenuStyle };
export type MenuSize = { columns: number; rows: number };

/** The most characters of JSON the drawn tree may take, under the engine's 100,000: list lines past it are left blank. */
export const MENU_TREE_CHARS = 90_000;
const SPINNER = ['⠋', '⠙', '⠹', '⠸', '⠼', '⠴', '⠦', '⠧', '⠇', '⠏'];
/** The working glyph when the person asked for less motion. */
const SPINNER_STILL = '⠿';
const GLYPHS: Record<string, MenuSpan> = {
  i: { text: '●', style: { color: 'success' } }, b: { text: '◆', style: { color: 'warning' } }, u: { text: '●', style: { color: 'inactive' } },
  r: { text: '↻', style: { color: 'inactive' } }, n: { text: '✦', style: { color: 'suggestion' } }, h: { text: '◌', style: { color: 'inactive' } }, x: { text: '◌', style: { color: 'inactive' } },
};
const ENGINE_NAMES: Record<string, string> = { c: 'claude', x: 'codex', o: 'opencode' };
/** The fewest cells a name keeps before a column drops. */
const NAME_MIN = 16;
const PROJECT_MAX = 18;
const DIM: MenuStyle = { dimColor: true };
const MATCH: MenuStyle = { color: 'claude', bold: true };
const BAD: MenuStyle = { color: 'error' };

/** An age as the list writes it: now, 4m, 1h, 18d, 2y; `''` unknown. */
export function menuAge(seconds: number): string {
  if (seconds < 0) return '';
  if (seconds < 60) return 'now';
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h`;
  const days = Math.floor(hours / 24);
  return days < 365 ? `${days}d` : `${Math.floor(days / 365)}y`;
}

const plural = (count: number, one: string, many: string) => `${count} ${count === 1 ? one : many}`;
const spinner = (view: MenuView, still: boolean) => (still ? SPINNER_STILL : SPINNER[view.frame % SPINNER.length]!);
const lineCells = (line: readonly MenuSpan[]) => line.reduce((sum, span) => sum + cells(span.text), 0);
const sameStyle = (a?: MenuStyle, b?: MenuStyle) => JSON.stringify(a ?? {}) === JSON.stringify(b ?? {});

/** Adjacent spans of one style joined, empty ones dropped: fewer nodes for the engine's bound. */
function merge(spans: readonly MenuSpan[]): MenuSpan[] {
  const out: MenuSpan[] = [];
  for (const span of spans) {
    if (span.text === '') continue;
    const last = out[out.length - 1];
    if (last !== undefined && sameStyle(last.style, span.style)) out[out.length - 1] = { text: last.text + span.text, ...(last.style ? { style: last.style } : {}) };
    else out.push(span);
  }
  return out;
}

/** `text` in at most `width` cells, the code points `hits` in `mark`, the rest in `base`; a cut closes with `…`. */
function cutSpans(text: string, width: number, base?: MenuStyle, hits: ReadonlySet<number> = new Set(), mark: MenuStyle = MATCH): MenuSpan[] {
  if (width <= 0) return [];
  const whole = cells(text) <= width;
  const room = whole ? width : width - 1;
  const out: MenuSpan[] = [];
  let used = 0;
  for (const [index, char] of [...text].entries()) {
    const wide = cells(char);
    if (used + wide > room) break;
    out.push({ text: char, ...(hits.has(index) ? { style: mark } : base ? { style: base } : {}) });
    used += wide;
  }
  if (!whole) out.push({ text: '…', ...(base ? { style: base } : {}) });
  return merge(out);
}
function padTo(spans: MenuSpan[], width: number): MenuSpan[] {
  const gap = width - lineCells(spans);
  return gap > 0 ? [...spans, { text: ' '.repeat(gap) }] : spans;
}
/** The last cells of `text` that fit `width`, opened by `…` when cut. */
function tail(text: string, width: number): string {
  if (cells(text) <= width) return text;
  const chars = [...text];
  let out = '';
  for (let at = chars.length - 1; at >= 0 && cells(chars[at]! + out) <= width - 1; at -= 1) out = chars[at]! + out;
  return `…${out}`;
}
/** Words cut into lines of at most `width` cells, a word wider than a line cut. */
function wrap(text: string, width: number): string[] {
  const lines: string[] = [];
  let line = '';
  for (const word of text.split(' ')) {
    const next = line === '' ? word : `${line} ${word}`;
    if (cells(next) <= width) { line = next; continue; }
    if (line !== '') lines.push(line);
    line = cells(word) <= width ? word : cutSpans(word, width).map((span) => span.text).join('');
  }
  if (line !== '') lines.push(line);
  return lines;
}

type Columns = { project: number; here: number; engine: number; prompts: number; age: number };
type Shown = Extract<MenuLine, { kind: 'row' }>;

/** The age of a chat's last activity; a hidden chat's since it was hidden, `{age} ago`, its group's head saying hidden. */
function ageText(row: MenuRow, elapsed: number): string {
  if (row[1] === 'h' || row[1] === 'x') {
    const age = menuAge(row[7] + elapsed);
    return age === 'now' ? age : `${age} ago`;
  }
  return row[6] < 0 ? '' : menuAge(row[6] + elapsed);
}

/** A new-chat row's whole text: `new chat`, or its project when it is the row's label, then its engines. */
function newChatText(row: MenuRow, label: string): string {
  return `${label}   ${[...row[2]].map((mark) => ENGINE_NAMES[mark] ?? mark).join(' · ')}`;
}
const newChatLabel = (shown: Shown, frame: MenuFrame) => (shown.projectAt === 'label' ? frame.props.projects[shown.row[3]] || 'no project' : 'new chat');

/**
 * The widths of the columns right of the names, set over every row of the list so they hold while it scrolls; the
 * project column only as wide as the rows that show their project there need, the other rows' names running over it.
 */
function columns(rows: readonly Shown[], frame: MenuFrame, width: number, elapsed: number): { cols: Columns; name: number } {
  const props = frame.props;
  const chats = rows.filter(({ row }) => row[1] !== 'n');
  const max = (texts: string[]) => texts.reduce((most, text) => Math.max(most, cells(text)), 0);
  const cols: Columns = {
    project: Math.min(PROJECT_MAX, max(rows.filter((shown) => shown.projectAt === 'column').map(({ row }) => props.projects[row[3]] ?? ''))),
    here: rows.some(({ row }) => row[0] === props.here) ? 4 : 0,
    engine: max(chats.filter(({ row }) => row[2] !== 'c').map(({ row }) => ENGINE_NAMES[row[2]] ?? '')),
    prompts: max(chats.map(({ row }) => `${row[5]}p`)),
    age: max(rows.map(({ row }) => ageText(row, elapsed))),
  };
  const right = () => Object.values(cols).reduce((sum, each) => sum + (each > 0 ? each + 2 : 0), 0);
  // The name keeps NAME_MIN cells: the project drops first, then the engine, the prompts, `here`, the age last.
  for (const drop of ['project', 'engine', 'prompts', 'here', 'age'] as const) {
    if (width - 6 - right() >= NAME_MIN) break;
    cols[drop] = 0;
  }
  return { cols, name: Math.max(1, width - 6 - right()) };
}

function rowLine(shown: Shown, frame: MenuFrame, view: MenuView, layout: { cols: Columns; name: number }, width: number, now: number, still: boolean): MenuSpan[] {
  const { row } = shown;
  const props = frame.props;
  const selected = frame.row?.[0] === row[0];
  const hidden = row[1] === 'h' || row[1] === 'x';
  const base: MenuStyle | undefined = selected ? { bold: true } : hidden ? DIM : undefined;
  const out: MenuSpan[] = [{ text: ' ' }, selected ? { text: '❯ ', style: { color: 'suggestion' } } : { text: '  ' }];
  out.push(row[1] === 'w' ? { text: spinner(view, still), style: { color: 'claude' } } : GLYPHS[row[1]] ?? { text: ' ' }, { text: ' ' });
  const armed = view.arm !== null && view.arm.key === row[0] && !hidden;
  const warn = armed ? (width >= 50 ? 'press ^K again to end it' : '^K again ends it') : '';
  const { cols } = layout;
  const inColumn = shown.projectAt === 'column' && cols.project > 0;
  const nameWidth = armed ? Math.max(1, width - 8 - cells(warn)) : layout.name + (cols.project > 0 && !inColumn ? cols.project + 2 : 0);
  if (row[1] === 'n') {
    const engines = [...row[2]].map((mark) => ENGINE_NAMES[mark] ?? mark);
    const picked = (view.engines[row[0]] ?? 0) % engines.length;
    const pick = (index: number): MenuStyle => (selected && index === picked ? { color: 'suggestion', bold: true } : DIM);
    const label = newChatLabel(shown, frame);
    const full: MenuSpan[] = [{ text: label, ...(base ? { style: base } : {}) }, { text: '   ' }, ...engines.flatMap((name, index) => [...(index > 0 ? [{ text: ' · ', style: DIM }] : []), { text: name, style: pick(index) }])];
    const short: MenuSpan[] = [{ text: shown.projectAt === 'label' ? `${label} ${engines[picked]}` : `new ${engines[picked]} chat`, ...(base ? { style: base } : {}) }, ...(engines.length > 1 ? [{ text: ' ←→', style: DIM }] : [])];
    out.push(...padTo(lineCells(full) <= nameWidth ? full : cutSpans(short.map((span) => span.text).join(''), nameWidth, base), nameWidth));
  } else {
    const count = row[8] > 1 ? ` ×${row[8]}` : '';
    const named = row[4] === '' ? cutSpans('untitled', nameWidth - cells(count), { ...(base ?? {}), dimColor: true, italic: true }) : cutSpans(row[4], nameWidth - cells(count), base, new Set(shown.name));
    out.push(...padTo([...named, ...(count === '' ? [] : [{ text: count, style: DIM }])], nameWidth));
  }
  if (armed) return merge([...out, { text: '  ' }, { text: warn, style: { color: 'warning' } }, { text: ' ' }]);
  const elapsed = Math.max(0, Math.floor((now - props.at) / 1000));
  const cell = (text: string, size: number, style: MenuStyle | undefined, right = false): MenuSpan[] => {
    if (size === 0) return [];
    const cut = cutSpans(text, size, style);
    const gap = { text: ' '.repeat(size - lineCells(cut)) };
    return [{ text: '  ' }, ...(right ? [gap, ...cut] : [...cut, gap])];
  };
  if (inColumn) out.push({ text: '  ' }, ...padTo(cutSpans(props.projects[row[3]] ?? '', cols.project, DIM, new Set(shown.project)), cols.project));
  out.push(...cell(row[0] === props.here ? 'here' : '', cols.here, { color: 'suggestion' }));
  out.push(...cell(row[1] === 'n' ? '' : ENGINE_NAMES[row[2]] === 'claude' ? '' : ENGINE_NAMES[row[2]] ?? '', cols.engine, DIM));
  out.push(...cell(row[1] === 'n' ? '' : `${row[5]}p`, cols.prompts, DIM, true));
  out.push(...cell(ageText(row, elapsed), cols.age, DIM, true));
  return merge(out);
}

function headLine(frame: MenuFrame, view: MenuView, width: number): MenuSpan[] {
  const props = frame.props;
  const lead: MenuSpan[] = [{ text: ' ' }, { text: '⌕', style: { color: 'suggestion' } }, { text: ' ' }];
  const room = width - 4;
  const query: MenuSpan[] = view.query === '' ? cutSpans('type to search', room, DIM) : [{ text: tail(view.query, room - 1), style: { bold: true } }, { text: '▏', style: { color: 'suggestion' } }];
  const left = [...lead, ...query];
  const [chats, working, waiting] = props.counts;
  const forms = props.at === 0 ? [] : view.query === ''
    ? [[plural(chats, 'chat', 'chats'), working > 0 ? `${working} working` : '', waiting > 0 ? `${waiting} waiting for you` : ''], [plural(chats, 'chat', 'chats')]]
    : [[plural(frame.list.found, 'chat', 'chats'), frame.list.hidden > 0 ? `${frame.list.hidden} hidden` : ''], [plural(frame.list.found, 'chat', 'chats')]];
  for (const form of forms) {
    const text = form.filter((part) => part !== '').join(' · ');
    const gap = width - 1 - lineCells(left) - cells(text);
    if (gap >= 2) return merge([...left, { text: ' '.repeat(gap) }, { text, style: DIM }]);
  }
  return merge(left);
}

/** The keys that apply to the selected row, as many as the width holds, the least needed dropped first. */
function footLine(frame: MenuFrame, view: MenuView, width: number): MenuSpan[] {
  const props = frame.props;
  const row = frame.row;
  const query = view.query !== '';
  // [words, rank]: the lowest rank drops first.
  const items: Array<[string, number]> = [];
  if (row !== undefined) {
    const hidden = row[1] === 'h' || row[1] === 'x';
    items.push(['↑↓ move', 0]);
    if (row[1] === 'n') items.push(['←→ engine', 2], ['⏎ start', 5]);
    else if (row[0] === props.here) items.push(['⏎ stay here', 5]);
    else items.push([hidden ? '⏎ restore and switch' : '⏎ switch', 5]);
    if (row[1] !== 'n' && row[0] !== props.here) items.push([hidden ? '^K restore' : view.arm?.key === row[0] ? '^K again ends it' : '^K hide', 4]);
  }
  items.push([query ? '^U clear' : '^L refresh', 1], ['esc close', 3]);
  const shown = [...items];
  const text = () => shown.map(([words]) => words).join('   ');
  while (cells(text()) > width - 2 && shown.length > 1) shown.splice(shown.indexOf(shown.reduce((low, item) => (item[1] < low[1] ? item : low))), 1);
  return [{ text: ' ' }, ...cutSpans(text(), width - 2, DIM)];
}

/**
 * The line above the keys: the action in flight or an ask the person waits on, else that asking is paused, else the
 * newest outcome or note no query edit or action cleared, else the list's failure, else in a seat that is not full how
 * to give the menu the keys.
 */
function outcomeLine(frame: MenuFrame, view: MenuView, width: number, still: boolean): MenuSpan[] {
  const props = frame.props;
  const room = width - 2;
  const said = (text: string, bad: boolean): MenuSpan[] => [{ text: ' ' }, ...(bad ? [{ text: '✗ ', style: BAD }, ...cutSpans(text, room - 2, BAD)] : [{ text: '✓ ', style: { color: 'success' } }, ...cutSpans(text, room - 2)])];
  if (props.busy !== '' || menuPending(view, props) !== null || view.asking === props.listed) return merge([{ text: ' ' }, { text: `${spinner(view, still)} `, style: { color: 'claude' } }, ...cutSpans(props.busy || 'asking pfm…', room - 2, DIM)]);
  if (view.paused) return [{ text: ' ' }, ...cutSpans('paused · any key refreshes', room, DIM)];
  const newest = [props.outcome !== null && props.outcome.at > view.quiet ? props.outcome : null, view.note].filter((each) => each !== null).sort((a, b) => b!.at - a!.at)[0];
  if (newest) return merge(said(newest.text, newest.bad));
  if (props.failure !== '' && props.rows.length > 0) return merge(said(props.failure, true));
  if (props.seat !== 'full') {
    const hint = ['click the menu to give it the keys · esc closes it', 'click the menu for its keys'].find((text) => cells(text) <= room) ?? 'click for keys';
    return [{ text: ' ' }, ...cutSpans(hint, room, DIM)];
  }
  return [];
}

/** The lines of the list area: the list from its first line shown, or the wait, the failure or the empty fleet. */
function listLines(frame: MenuFrame, view: MenuView, width: number, now: number, still: boolean): MenuSpan[][] {
  const props = frame.props;
  const rows = frame.layout.listRows;
  if (props.rows.length === 0) {
    if (props.failure !== '') {
      const words = wrap(props.failure, width - 4);
      return words.slice(0, rows).map((line, index) => [{ text: index === 0 ? ' ✗ ' : '   ', style: BAD }, { text: line, style: BAD }]);
    }
    if (props.wait) return [[{ text: ' ' }, { text: `${spinner(view, still)} `, style: { color: 'claude' } }, ...cutSpans('asking pfm for your chats…', width - 4, DIM)]];
    return [[{ text: ' ' }, ...cutSpans('no chats yet · ^L asks pfm again', width - 2, DIM)]];
  }
  const all = frame.list.lines;
  const shown = all.filter((line): line is Extract<MenuLine, { kind: 'row' }> => line.kind === 'row');
  const layout = columns(shown, frame, width, Math.max(0, Math.floor((now - props.at) / 1000)));
  return all.slice(frame.top, frame.top + rows).map((line) => {
    if (line.kind === 'row') return rowLine(line, frame, view, layout, width, now, still);
    return [{ text: ' ' }, ...cutSpans(line.text, width - 2, DIM)];
  });
}

/** Roughly the characters of JSON one line adds to the drawn tree: its element, each styled span's element and its text. */
function treeChars(line: readonly MenuSpan[]): number {
  return 64 + line.reduce((sum, span) => sum + span.text.length * 2 + (span.style ? 72 : 4), 0);
}

/**
 * The cells the menu spans: what its longest name and its columns need, held to this range and to the window, so the
 * columns sit beside the names rather than across an empty field; a longer name is cut with `…`.
 */
const CONTENT_WIDTH = { min: 80, max: 100 };

function contentWidth(frame: MenuFrame, total: number, now: number): number {
  const fit = (need: number) => Math.min(total, Math.max(CONTENT_WIDTH.min, Math.min(CONTENT_WIDTH.max, need)));
  const rows = frame.list.lines.filter((line): line is Shown => line.kind === 'row');
  if (rows.length === 0) return fit(cells(frame.props.failure) + 6);
  const { cols } = columns(rows, frame, total, Math.max(0, Math.floor((now - frame.props.at) / 1000)));
  const right = Object.values(cols).reduce((sum, each) => sum + (each > 0 ? each + 2 : 0), 0);
  const longest = rows.reduce((most, shown) => Math.max(most, shown.row[1] === 'n' ? cells(newChatText(shown.row, newChatLabel(shown, frame))) : cells(shown.row[4] || 'untitled') + (shown.row[8] > 1 ? cells(` ×${shown.row[8]}`) : 0)), 0);
  return fit(6 + longest + 4 + right);
}

/** Exactly `size.rows` lines, each at most `size.columns` cells. */
export function menuScreen(frame: MenuFrame, view: MenuView, size: MenuSize, now: number, still: boolean): MenuSpan[][] {
  const width = contentWidth(frame, Math.max(1, size.columns), now);
  const lines: MenuSpan[][] = Array.from({ length: Math.max(0, size.rows) }, () => []);
  const put = (at: number, line: MenuSpan[]) => { if (at >= 0 && at < lines.length) lines[at] = line; };
  put(0, headLine(frame, view, width));
  put(frame.layout.outcomeY, outcomeLine(frame, view, width, still));
  put(frame.layout.footerY, footLine(frame, view, width));
  let budget = MENU_TREE_CHARS - [0, frame.layout.outcomeY, frame.layout.footerY].reduce((sum, at) => sum + treeChars(lines[at] ?? []), 0);
  for (const [index, line] of listLines(frame, view, width, now, still).entries()) {
    budget -= treeChars(line);
    if (budget < 0) break;
    put(frame.layout.listY + index, line);
  }
  return lines;
}

/** The lines as the surface draws them: a column of one Text per row, a run of blank rows as one Box of its height, so a tall window adds no nodes. */
export function menuView(el: Pick<ClientElements, 'Box' | 'Text'>, lines: readonly MenuSpan[][]): RenderElement {
  const children: RenderElement[] = [];
  let blank = 0;
  const flush = () => { if (blank > 0) children.push(el.Box({ height: blank })); blank = 0; };
  for (const line of lines) {
    if (line.length === 0) { blank += 1; continue; }
    flush();
    children.push(el.Text({ wrap: 'truncate-end', children: line.map((span) => (span.style ? el.Text({ ...span.style, children: span.text }) : span.text)) }));
  }
  flush();
  return el.Box({ flexDirection: 'column', children });
}
