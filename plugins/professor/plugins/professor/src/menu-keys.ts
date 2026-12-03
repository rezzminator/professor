// The chat menu on the drawing thread: from the view's state and one key, click, wheel turn or tick to the next state
// and what to post to the hooks module. Also the frame the view draws (the list for the query, the selection and the
// scroll) with its layout, and the post's shape, which the hooks module reads back.

import type { MenuProps, MenuRow } from './menu-props';
import { menuList, MENU_QUERY_CHARS, type MenuLine, type MenuList } from './menu-search';

/** The spinner's frame time; also how often an armed hide is checked for its end. */
export const MENU_TICK_MS = 100;
/** How often the open menu asks pfm again while the person used it in the last MENU_REFRESH_ACTIVE_MS. */
export const MENU_REFRESH_MS = 4_000;
/** How lately the person used the menu (a key, a click, the wheel) for it to ask every MENU_REFRESH_MS. */
export const MENU_REFRESH_ACTIVE_MS = 30_000;
/** How often it asks after that. */
export const MENU_REFRESH_IDLE_MS = 20_000;
/** How long without the person's input until it stops asking; any input asks at once and resumes. */
export const MENU_REFRESH_PAUSE_MS = 300_000;
/** How long a first ctrl+k on a live chat waits for the second that ends it. */
export const MENU_ARM_MS = 3_000;

export type MenuActKind = 'switch' | 'new' | 'hide' | 'restore' | 'close';
/** One action the person asked for: its number in this opening, the row's key, and a new chat's engine mark. */
export type MenuAct = { n: number; do: MenuActKind; key: string; engine: string };
/** What the drawing thread posts: which opening it is, whether to ask pfm again, and the action not yet acknowledged. */
export type MenuPost = { open: number; list: boolean; act: MenuAct | null };
export type MenuNote = { at: number; text: string; bad: boolean };
/**
 * The drawing thread's state: the query; the selected row's key (`''`: none chosen, the start applies) and its place;
 * the first list line shown; the engine picked per new-chat row; a first ctrl+k on a live chat; the last note; the
 * actions sent and the last; the spinner's frame; the wheel's turns applied; when the person last used the menu and
 * when it last asked pfm; whether its asking is paused; the props' `listed` when an ask the person waits on began (-1
 * none); the time of the outcome a query edit or an action cleared.
 */
export type MenuView = {
  query: string; sel: string; selAt: number; top: number; engines: Record<string, number>;
  arm: { key: string; until: number } | null; note: MenuNote | null; n: number; out: MenuAct | null; frame: number; wheel: number;
  input: number; asked: number; paused: boolean; asking: number; quiet: number;
};
/** Where the parts sit, by row: the query line at 0, the list, the outcome line, the keys line last. */
export type MenuLayout = { listY: number; listRows: number; outcomeY: number; footerY: number };
/** One drawing's list: its lines, the line of each row that can be selected, the selected one, and the first line shown. */
export type MenuFrame = { props: MenuProps; list: MenuList; picks: number[]; pick: number; row: MenuRow | undefined; top: number; layout: MenuLayout };
export type MenuKeyEvent = { key: string; ctrl?: true; shift?: true; meta?: true };
export type MenuPointerEvent = { type: string; x: number; y: number; button?: string };
export type MenuStep = { view: MenuView; post: MenuPost | null };

const NAMED = /^(?:up|down|left|right|return|enter|backspace|delete|pageup|pagedown|home|end|tab|escape|space|insert|clear|f\d+)$/;
const ACTS: readonly MenuActKind[] = ['switch', 'new', 'hide', 'restore', 'close'];

/** A blank line under the query line and none elsewhere from 12 rows up; below that every row holds a line of the list. */
export function menuLayout(rows: number): MenuLayout {
  const listY = rows >= 12 ? 2 : 1;
  const outcomeY = Math.max(0, rows - 2);
  return { listY, listRows: Math.max(0, outcomeY - listY), outcomeY, footerY: Math.max(0, rows - 1) };
}

/** The view at the menu's first drawing at `now`: painted from an answer this opening has not asked for yet, it waits on the ask it starts. */
export function menuViewStart(props: MenuProps, now = 0): MenuView {
  return {
    query: '', sel: '', selAt: 0, top: 0, engines: {}, arm: null, note: null, n: 0, out: null, frame: 0, wheel: props.wheel,
    input: now, asked: now, paused: false, asking: props.listed === 0 && props.at > 0 ? 0 : -1, quiet: 0,
  };
}

/** The first line shown so `line` is: a row at the top brings its head along, and the list never ends above its foot. */
function topFor(top: number, line: number, lines: readonly MenuLine[], listRows: number): number {
  if (line < 0 || listRows <= 0) return 0;
  let next = Math.min(top, Math.max(0, lines.length - listRows));
  const above = lines[line - 1]?.kind === 'head' ? line - 1 : line;
  if (above < next) next = above;
  if (line >= next + listRows) next = line - listRows + 1;
  return Math.max(0, next);
}

function rowAt(list: MenuList, picks: readonly number[], pick: number): MenuRow {
  return (list.lines[picks[pick]!] as Extract<MenuLine, { kind: 'row' }>).row;
}

/**
 * The frame for `rows` rows: the selection is the row chosen, else the one at its place when that chat left the list,
 * else with no query the start the props name, else the first row.
 */
export function menuFrame(props: MenuProps, view: MenuView, rows: number): MenuFrame {
  const list = menuList(props, view.query);
  const picks = list.lines.flatMap((line, index) => (line.kind === 'row' ? [index] : []));
  const find = (key: string) => picks.findIndex((_, pick) => rowAt(list, picks, pick)[0] === key);
  let pick = view.sel === '' ? -1 : find(view.sel);
  if (pick < 0 && view.sel !== '') pick = Math.min(view.selAt, picks.length - 1);
  if (pick < 0 && view.query === '' && props.start !== '') pick = find(props.start);
  if (pick < 0 && picks.length > 0) pick = 0;
  const layout = menuLayout(rows);
  return { props, list, picks, pick, row: pick < 0 ? undefined : rowAt(list, picks, pick), top: topFor(view.top, pick < 0 ? -1 : picks[pick]!, list.lines, layout.listRows), layout };
}

/** The action sent and not yet acknowledged by the props, re-sent with every post: a later post in a frame replaces one. */
export function menuPending(view: MenuView, props: MenuProps): MenuAct | null {
  return view.out !== null && view.out.n > props.acked ? view.out : null;
}

function select(view: MenuView, frame: MenuFrame, pick: number): MenuView {
  if (frame.picks.length === 0) return view;
  const to = Math.max(0, Math.min(frame.picks.length - 1, pick));
  return { ...view, sel: rowAt(frame.list, frame.picks, to)[0], selAt: to, top: topFor(frame.top, frame.picks[to]!, frame.list.lines, frame.layout.listRows) };
}

/** The outcome and the note on screen, cleared by a query edit or an action. */
const cleared = (view: MenuView, props: MenuProps): Pick<MenuView, 'note' | 'quiet'> => ({ note: null, quiet: Math.max(view.quiet, props.outcome?.at ?? 0) });

function typed(view: MenuView, frame: MenuFrame, query: string): MenuStep {
  return { view: { ...view, ...cleared(view, frame.props), query: [...query].slice(0, MENU_QUERY_CHARS).join(''), sel: '', selAt: 0, top: 0, arm: null }, post: null };
}

function act(view: MenuView, frame: MenuFrame, kind: MenuActKind, key: string, engine = ''): MenuStep {
  if (menuPending(view, frame.props) !== null) return { view, post: null };
  const out: MenuAct = { n: view.n + 1, do: kind, key, engine };
  return { view: { ...view, ...cleared(view, frame.props), n: out.n, out, arm: null }, post: { open: frame.props.open, list: false, act: out } };
}

function note(view: MenuView, now: number, text: string): MenuStep {
  return { view: { ...view, note: { at: now, text, bad: true } }, post: null };
}

/** `return`: switch to the row's chat (a hidden one is restored first), start a new chat, or close on the calling chat's own row. */
function enter(view: MenuView, frame: MenuFrame): MenuStep {
  const row = frame.row;
  if (row === undefined) return { view, post: null };
  if (row[0] === frame.props.here) return act(view, frame, 'close', row[0]);
  if (row[1] === 'n') return act(view, frame, 'new', row[0], row[2][view.engines[row[0]] ?? 0] ?? row[2][0]);
  return act(view, frame, 'switch', row[0]);
}

/** ctrl+k: hide the row's chat, a live one only at a second press within MENU_ARM_MS; restore a hidden one. */
function hide(view: MenuView, frame: MenuFrame, now: number): MenuStep {
  const row = frame.row;
  if (row === undefined) return { view, post: null };
  if (row[0] === frame.props.here) return note(view, now, 'this is the chat you are in: it cannot hide itself');
  if (row[1] === 'n') return note(view, now, 'a new-chat row has no chat to hide');
  if (row[1] === 'h' || row[1] === 'x') return act(view, frame, 'restore', row[0]);
  if (row[1] !== 'r' && !(view.arm?.key === row[0] && now <= view.arm.until)) return { view: { ...view, arm: { key: row[0], until: now + MENU_ARM_MS } }, post: null };
  return act(view, frame, 'hide', row[0]);
}

function engine(view: MenuView, frame: MenuFrame, by: number): MenuStep {
  const row = frame.row;
  if (row?.[1] !== 'n' || row[2].length < 2) return { view, post: null };
  const at = view.engines[row[0]] ?? 0;
  return { view: { ...view, engines: { ...view.engines, [row[0]]: (at + by + row[2].length) % row[2].length } }, post: null };
}

/** The person's input at `now` that made `step`: noted, and while asking is paused it asks pfm at once and resumes. */
function used(step: MenuStep, props: MenuProps, now: number): MenuStep {
  const view = { ...step.view, input: now };
  if (!step.view.paused) return { view, post: step.post };
  const resumed = { ...view, paused: false, asked: now };
  return { view: resumed, post: step.post === null ? menuRefresh(resumed, props) : { ...step.post, list: true } };
}

/** One key pressed while the menu has the keys. */
export function menuKey(view: MenuView, event: MenuKeyEvent, frame: MenuFrame, now: number): MenuStep {
  return used(keyStep(view, event, frame, now), frame.props, now);
}

function keyStep(view: MenuView, event: MenuKeyEvent, frame: MenuFrame, now: number): MenuStep {
  const same: MenuStep = { view, post: null };
  const page = Math.max(1, frame.layout.listRows);
  if (event.meta) return same;
  if (event.ctrl) {
    switch (event.key) {
      case 'p': return { view: select(view, frame, frame.pick - 1), post: null };
      case 'n': return { view: select(view, frame, frame.pick + 1), post: null };
      case 'j': return enter(view, frame);
      case 'k': return hide(view, frame, now);
      case 'l': return { view: { ...view, asked: now, asking: frame.props.listed }, post: menuRefresh(view, frame.props) };
      case 'u': return typed(view, frame, '');
      case 'w': return typed(view, frame, view.query.replace(/\S+\s*$/u, ''));
      default: return same;
    }
  }
  switch (event.key) {
    case 'up': return { view: select(view, frame, frame.pick - 1), post: null };
    case 'down': return { view: select(view, frame, frame.pick + 1), post: null };
    case 'pageup': return { view: select(view, frame, frame.pick - page), post: null };
    case 'pagedown': return { view: select(view, frame, frame.pick + page), post: null };
    case 'home': return { view: select(view, frame, 0), post: null };
    case 'end': return { view: select(view, frame, frame.picks.length - 1), post: null };
    case 'left': return engine(view, frame, -1);
    case 'right': return engine(view, frame, 1);
    case 'return': case 'enter': return enter(view, frame);
    case 'backspace': return typed(view, frame, [...view.query].slice(0, -1).join(''));
    case 'space': return typed(view, frame, `${view.query} `);
    default:
      if (NAMED.test(event.key) || /\p{Cc}/u.test(event.key) || event.key === '') return same;
      return typed(view, frame, view.query + event.key);
  }
}

/** A press on the list: a row selects it, the selected row acts on it, as `return` does. */
export function menuPointer(view: MenuView, event: MenuPointerEvent, frame: MenuFrame, now: number): MenuStep {
  if (event.type !== 'down') return { view, post: null };
  return used(pressStep(view, event, frame, now), frame.props, now);
}

function pressStep(view: MenuView, event: MenuPointerEvent, frame: MenuFrame, now: number): MenuStep {
  if (event.button !== undefined && event.button !== 'left') return { view, post: null };
  const at = event.y - frame.layout.listY;
  if (at < 0 || at >= frame.layout.listRows) return { view, post: null };
  const pick = frame.picks.indexOf(frame.top + at);
  if (pick < 0) return { view, post: null };
  if (pick === frame.pick) return keyStep(view, { key: 'return' }, frame, now);
  return { view: select(view, frame, pick), post: null };
}

/** The wheel's turns since the last applied move the selection, one row a turn; the view as it was when none came. */
export function menuWheel(view: MenuView, frame: MenuFrame, now: number): MenuStep {
  const by = frame.props.wheel - view.wheel;
  if (by === 0) return { view, post: null };
  return used({ view: { ...select(view, frame, frame.pick + by), wheel: frame.props.wheel }, post: null }, frame.props, now);
}

/** One tick: the spinner moves while something works and motion is not reduced; an armed hide ends. Null when nothing changes. */
export function menuTick(view: MenuView, frame: MenuFrame, now: number, still: boolean): MenuView | null {
  let next = view;
  if (view.arm !== null && now > view.arm.until) next = { ...next, arm: null };
  const shown = frame.list.lines.slice(frame.top, frame.top + frame.layout.listRows);
  const working = frame.props.busy !== '' || frame.props.wait || menuPending(view, frame.props) !== null || shown.some((line) => line.kind === 'row' && line.row[1] === 'w');
  if (working && !still) next = { ...next, frame: view.frame + 1 };
  return next === view ? null : next;
}

/** The post that asks pfm again, the action not yet acknowledged with it. */
export function menuRefresh(view: MenuView, props: MenuProps): MenuPost {
  return { open: props.open, list: true, act: menuPending(view, props) };
}

/**
 * The refresh timer's step at `now`, every MENU_REFRESH_MS: it asks pfm while the person used the menu in the last
 * MENU_REFRESH_ACTIVE_MS, every MENU_REFRESH_IDLE_MS after that, and pauses once MENU_REFRESH_PAUSE_MS pass without input.
 */
export function menuRefreshStep(view: MenuView, props: MenuProps, now: number): MenuStep {
  const idle = now - view.input;
  if (idle >= MENU_REFRESH_PAUSE_MS) return { view: view.paused ? view : { ...view, paused: true }, post: null };
  if (idle >= MENU_REFRESH_ACTIVE_MS && now - view.asked < MENU_REFRESH_IDLE_MS) return { view, post: null };
  return { view: { ...view, asked: now }, post: menuRefresh(view, props) };
}

/** A post as the hooks module receives it, untrusted; undefined when it is not one. */
export function menuPostRead(data: unknown): MenuPost | undefined {
  if (typeof data !== 'object' || data === null || Array.isArray(data)) return undefined;
  const { open, list, act: sent } = data as Record<string, unknown>;
  if (typeof open !== 'number' || !Number.isInteger(open) || typeof list !== 'boolean') return undefined;
  if (sent === null) return { open, list, act: null };
  if (typeof sent !== 'object' || sent === undefined || Array.isArray(sent)) return undefined;
  const { n, do: kind, key, engine: mark } = sent as Record<string, unknown>;
  if (typeof n !== 'number' || !Number.isInteger(n) || !ACTS.includes(kind as MenuActKind) || typeof key !== 'string' || typeof mark !== 'string') return undefined;
  return { open, list, act: { n, do: kind as MenuActKind, key, engine: mark } };
}
