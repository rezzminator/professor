// The chat menu's props, built in the hooks module from pfm's answer: everything that does not depend on what the
// person types. The noise rules cut the hidden chats, the new-chat rows of a project fold into one, so do the resumable
// chats of a project that share a name, the rows are capped to what a Client's props may carry, each chat gets a short
// key the drawing thread sends back, and the selection's start is named. Also here: the record of the switches the menu
// made, the answer kept for a session's first open, and the words of its outcomes and failures.

import { MENU_CONTRACT, readMenuAnswer, type MenuAction, type MenuAnswer, type MenuChat, type MenuEngine } from './door';
import type { MenuAct } from './menu-keys';

/** The most characters of JSON the rows may take: the engine refuses a Client's props past 100,000. */
export const MENU_ROWS_CHARS = 88_000;
/** Of those, the most the hidden chats may take, newest hidden first: the chats that are not hidden keep the rest. */
export const MENU_HIDDEN_CHARS = 20_000;
/** The most characters of a name the menu carries: more than any window shows. */
export const MENU_NAME_CHARS = 256;
/** How many switches the store remembers, the newest kept. */
export const MENU_SWITCHES_KEPT = 64;
/** How old a stored answer a session's first open still paints from. */
export const MENU_STORED_MS = 600_000;
const DAY_MS = 86_400_000;

/**
 * A row's kind: a live chat by its state (`w` working, `i` idle, `b` waiting on its person, `u` unknown), `r`
 * resumable, `n` the new-chat rows of a project, `h` hidden, `x` hidden from this menu since it opened.
 */
export type MenuRowKind = 'w' | 'i' | 'b' | 'u' | 'r' | 'n' | 'h' | 'x';
/**
 * One row: its key, kind, engine (`c` claude, `x` codex, `o` opencode; a new-chat row's engines in pfm's order), the
 * index of its project in `projects`, its name, prompts, seconds from its last activity to `at` (-1 unknown), seconds
 * from when it was hidden to `at`, and how many hidden or resumable chats of one name it stands for.
 */
export type MenuRow = [key: string, kind: MenuRowKind, engine: string, project: number, name: string, prompts: number, age: number, hiddenAge: number, count: number];
export type MenuOutcome = { at: number; text: string; bad: boolean };
/**
 * What the drawing thread is handed. `open` numbers this opening of the menu; `seat` where the pane sits; `at` when pfm
 * read the fleet (0: no answer yet); `days` the hidden window; `here` the calling chat's key; `start` the key the
 * selection starts on (`''`: the first row); `cut` and `cutHidden` the chats past the cap; `counts` the chats the
 * rows hold (those past the cap too, none hidden), working and waiting for you; `lifted` the keys of chats hidden from
 * this menu that waited on their person, kept in the first group; `wait` the first answer is awaited; `failure` the
 * last list call's; `busy` the action in flight; `acked` the last action finished; `wheel` the mouse wheel's turns so
 * far; `listed` the list calls finished in this opening.
 */
export type MenuProps = {
  open: number; seat: string; at: number; days: number; here: string; start: string;
  projects: string[]; rows: MenuRow[]; cut: number; cutHidden: number; counts: [number, number, number]; lifted: string[];
  wait: boolean; failure: string; outcome: MenuOutcome | null; busy: string; acked: number; wheel: number; listed: number;
};
/** What a key stands for: one chat, or the new-chat rows of a project, each engine's working directory. */
export type MenuTarget = { id: string; name: string } | { news: Partial<Record<MenuEngine, string>>; name: string };
/** A chat hidden from this menu: as it stood, and the place (menuPlaceOf) of the row before it (`''` none), so it keeps its place. */
export type MenuHiddenHere = { chat: MenuChat; after: string };
/** A row's place in pfm's answer: a chat's id, or a new-chat row's working directory and engine, which have no id. */
const menuPlaceOf = (chat: MenuChat) => (chat.id !== '' ? chat.id : `new\n${chat.cwd}\n${chat.engine}`);

/** Short keys for chats, the same for one chat for the module's life, and what each stands for. */
export class MenuKeys {
  private readonly byId = new Map<string, string>();
  readonly targets = new Map<string, MenuTarget>();
  key(id: string, target: MenuTarget): string {
    let key = this.byId.get(id);
    if (key === undefined) { key = this.byId.size.toString(36); this.byId.set(id, key); }
    this.targets.set(key, target);
    return key;
  }
}

export type MenuPropsInput = {
  open: number; seat: string; answer: MenuAnswer | undefined; failure: string;
  /** The calling chat's id, and the chat it was switched to from (`''` none). */
  hereId: string; switchedFrom: string;
  hiddenHere: ReadonlyMap<string, MenuHiddenHere>;
  outcome: MenuOutcome | null; busy: string; acked: number; wheel: number; listed: number;
};

const ENGINE_MARK: Record<MenuEngine, string> = { claude: 'c', codex: 'x', opencode: 'o' };
const STATE_KIND: Record<string, MenuRowKind> = { working: 'w', idle: 'i', blocked: 'b', unknown: 'u', '': 'u' };

function name(text: string): string {
  const chars = [...text];
  return chars.length <= MENU_NAME_CHARS ? text : `${chars.slice(0, MENU_NAME_CHARS - 1).join('')}…`;
}
const seconds = (at: number, when: number) => (when > 0 ? Math.max(0, Math.round((at - when) / 1000)) : -1);
const fold = (project: string, chatName: string) => `${project}\n${chatName.toLowerCase()}`;

/** The chats of one project and name (case aside) as one each: the one `newer` keeps, and how many it stands for. */
function folds(chats: Iterable<MenuChat>, newer: (a: MenuChat, b: MenuChat) => boolean): Map<string, { chat: MenuChat; count: number }> {
  const kept = new Map<string, { chat: MenuChat; count: number }>();
  for (const chat of chats) {
    const held = kept.get(fold(chat.project, chat.name));
    kept.set(fold(chat.project, chat.name), held === undefined ? { chat, count: 1 } : { chat: newer(chat, held.chat) ? chat : held.chat, count: held.count + 1 });
  }
  return kept;
}
const hiddenLater = (a: MenuChat, b: MenuChat) => a.hiddenAt > b.hiddenAt;
/** Whether `chat` is a hidden chat a search may show: named, prompted, hidden within the window. */
const shownHidden = (answer: MenuAnswer, chat: MenuChat) => chat.kind === 'hidden' && chat.name !== '' && chat.prompts > 0 && chat.hiddenAt >= answer.at - answer.hiddenWindowDays * DAY_MS;

/**
 * The hidden chats a search may show, newest hidden first: none without a name or a prompt, none hidden before the
 * window, none hidden from this menu (it keeps its place), and one per project and name (case aside), the most recently
 * hidden, counting the rest.
 */
export function menuHidden(answer: MenuAnswer, hiddenHere: ReadonlyMap<string, MenuHiddenHere>): Array<{ chat: MenuChat; count: number }> {
  const shown = answer.rows.filter((chat) => shownHidden(answer, chat) && !hiddenHere.has(chat.id));
  return [...folds(shown, hiddenLater).values()].sort((a, b) => b.chat.hiddenAt - a.chat.hiddenAt);
}

/** The rows that are not hidden, in pfm's order, each chat hidden from this menu kept in its place as kind `x`. */
function plainChats(answer: MenuAnswer, hiddenHere: ReadonlyMap<string, MenuHiddenHere>): Array<{ chat: MenuChat; here: boolean }> {
  const out = answer.rows.filter((chat) => chat.kind !== 'hidden').map((chat) => ({ chat, here: hiddenHere.has(chat.id) }));
  for (const [id, { chat, after }] of hiddenHere) {
    if (out.some((each) => each.chat.id === id)) continue;
    const at = after === '' ? 0 : out.findIndex((each) => menuPlaceOf(each.chat) === after) + 1;
    out.splice(at === 0 && after !== '' ? out.length : at, 0, { chat, here: true });
  }
  return out;
}

/** Takes rows in `order` while their JSON fits `budget`; answers the keys taken and the characters used. */
function cap(rows: readonly unknown[], order: readonly number[], budget: number): { taken: Set<number>; used: number } {
  const taken = new Set<number>();
  let used = 0;
  for (const index of order) {
    const size = JSON.stringify(rows[index]).length + 1;
    if (used + size > budget) break;
    taken.add(index);
    used += size;
  }
  return { taken, used };
}

/**
 * The cap: the hidden rows in their order within MENU_HIDDEN_CHARS, then the other rows within the rest, every row
 * `age` ranks -1 (live, new, hidden from this menu) in its order before the resumable ones, the most recently active
 * (the smallest age) first. Answers the indexes kept of each.
 */
function capped(plain: readonly unknown[], hidden: readonly unknown[], age: (index: number) => number): { plain: Set<number>; hidden: Set<number> } {
  const keptHidden = cap(hidden, hidden.map((_, index) => index), MENU_HIDDEN_CHARS);
  const order = plain.map((_, index) => index).sort((a, b) => age(a) - age(b));
  return { plain: cap(plain, order, MENU_ROWS_CHARS - keptHidden.used).taken, hidden: keptHidden.taken };
}
/** A resumable chat's age for the cap: unknown last. */
const capAge = (seconds: number) => (seconds < 0 ? Number.MAX_SAFE_INTEGER : seconds);

/** The props of one drawing, and every key's target registered in `keys`. */
export function menuProps(input: MenuPropsInput, keys: MenuKeys): MenuProps {
  const base = { open: input.open, seat: input.seat, failure: input.failure, outcome: input.outcome, busy: input.busy, acked: input.acked, wheel: input.wheel, listed: input.listed };
  const answer = input.answer;
  if (answer === undefined) {
    return { ...base, at: 0, days: 0, here: '', start: '', projects: [], rows: [], cut: 0, cutHidden: 0, counts: [0, 0, 0], lifted: [], wait: input.failure === '' };
  }
  const projects: string[] = [];
  const project = (named: string) => {
    const at = projects.indexOf(named);
    return at >= 0 ? at : projects.push(named) - 1;
  };

  const plain: MenuRow[] = [];
  const lifted: string[] = [];
  const news = new Map<string, MenuRow>();
  const ordered = plainChats(answer, input.hiddenHere);
  const foldable = (chat: MenuChat, here: boolean) => chat.kind === 'resume' && !here && chat.name !== '';
  const resumed = folds(ordered.flatMap(({ chat, here }) => (foldable(chat, here) ? [chat] : [])), (a, b) => a.activity > b.activity);
  // A fold draws at its first chat's place, as its most recently active chat.
  const drawn = new Set<string>();
  for (const { chat: each, here } of ordered) {
    const folded = foldable(each, here) ? fold(each.project, each.name) : undefined;
    if (folded !== undefined && drawn.has(folded)) continue;
    if (folded !== undefined) drawn.add(folded);
    const one = folded === undefined ? undefined : resumed.get(folded);
    const chat = one?.chat ?? each;
    if (chat.kind === 'new') {
      const held = news.get(chat.project);
      const target = keys.targets.get(held?.[0] ?? '');
      if (held !== undefined && target !== undefined && 'news' in target) {
        held[2] += ENGINE_MARK[chat.engine];
        target.news[chat.engine] = chat.cwd;
        continue;
      }
      const row: MenuRow = [keys.key(`new\n${chat.project}`, { news: { [chat.engine]: chat.cwd }, name: chat.project }), 'n', ENGINE_MARK[chat.engine], project(chat.project), 'new chat', 0, -1, 0, 1];
      news.set(chat.project, row);
      plain.push(row);
      continue;
    }
    const kind: MenuRowKind = here ? 'x' : chat.kind === 'live' ? STATE_KIND[chat.state] ?? 'u' : chat.kind === 'resume' ? 'r' : 'h';
    const hiddenAt = answer.rows.find((each) => each.kind === 'hidden' && each.id === chat.id)?.hiddenAt ?? 0;
    const key = keys.key(chat.id, { id: chat.id, name: chat.name });
    if (here && input.hiddenHere.get(chat.id)?.chat.state === 'blocked') lifted.push(key);
    plain.push([key, kind, ENGINE_MARK[chat.engine], project(chat.project), name(chat.name), chat.prompts, seconds(answer.at, chat.activity), here ? seconds(answer.at, hiddenAt || answer.at) : 0, one?.count ?? 1]);
  }
  const hidden: MenuRow[] = menuHidden(answer, input.hiddenHere).map(({ chat, count }) => [
    keys.key(chat.id, { id: chat.id, name: chat.name }), 'h', ENGINE_MARK[chat.engine], project(chat.project), name(chat.name), chat.prompts,
    seconds(answer.at, chat.activity), seconds(answer.at, chat.hiddenAt), count,
  ]);

  // The header counts the chats drawn as chats, a fold as the chats it stands for, those past the cap too: never one drawn hidden.
  const counted = plain.filter((row) => 'wibur'.includes(row[1]));
  const counts: [number, number, number] = [counted.reduce((sum, row) => sum + row[8], 0), counted.filter((row) => row[1] === 'w').length, counted.filter((row) => row[1] === 'b').length];
  // What is cut is counted in chats, and the rows keep pfm's order.
  const kept = capped(plain, hidden, (index) => (plain[index]![1] === 'r' ? capAge(plain[index]![6]) : -1));
  const rows = [...plain.filter((_, index) => kept.plain.has(index)), ...hidden.filter((_, index) => kept.hidden.has(index))];

  const idOf = (row: MenuRow) => { const target = keys.targets.get(row[0]); return target !== undefined && 'id' in target ? target.id : ''; };
  const hereRow = rows.find((row) => row[1] !== 'n' && idOf(row) === input.hereId);
  const hereKey = hereRow?.[0] ?? '';
  const chatRows = rows.filter((row) => row[1] !== 'n' && row[1] !== 'h' && row[0] !== hereKey);
  const from = input.switchedFrom === '' ? undefined : chatRows.find((row) => idOf(row) === input.switchedFrom);
  // The selection starts on the calling chat's own line; only where the list does not hold that line, on the chat it
  // was switched from, else the first chat waiting on its person, else the first live one.
  const start = (hereRow?.[1] === 'h' ? undefined : hereRow) ?? from ?? chatRows.find((row) => row[1] === 'b') ?? chatRows.find((row) => 'wibu'.includes(row[1]));
  return {
    ...base, at: answer.at, days: answer.hiddenWindowDays, here: hereKey, start: start?.[0] ?? '', projects, rows,
    cut: plain.reduce((sum, row, index) => sum + (kept.plain.has(index) ? 0 : row[8]), 0), cutHidden: hidden.length - kept.hidden.size, counts, lifted, wait: false,
  };
}

/** The store's record of switches, `{ [to]: { from, at } }`, read from whatever the store holds. */
export type MenuSwitches = Record<string, { from: string; at: number }>;
function switches(stored: unknown): MenuSwitches {
  const out: MenuSwitches = {};
  if (typeof stored !== 'object' || stored === null || Array.isArray(stored)) return out;
  for (const [to, each] of Object.entries(stored)) {
    const { from, at } = (each ?? {}) as { from?: unknown; at?: unknown };
    if (typeof from === 'string' && typeof at === 'number') out[to] = { from, at };
  }
  return out;
}
/** The chat `here` was last switched to from by the menu, `''` none. */
export function menuSwitchedFrom(stored: unknown, here: string): string {
  return switches(stored)[here]?.from ?? '';
}
/** The record with the switch from `from` to `to` at `at` added, the newest MENU_SWITCHES_KEPT kept. */
export function menuSwitchRecord(stored: unknown, from: string, to: string, at: number): MenuSwitches {
  const all = Object.entries({ ...switches(stored), [to]: { from, at } }).sort((a, b) => b[1].at - a[1].at);
  return Object.fromEntries(all.slice(0, MENU_SWITCHES_KEPT));
}

/** The answer as the store keeps it for a session's first open: its contract, and its rows within the props' cap, the hidden ones a search may show. */
export function menuStoreAnswer(answer: MenuAnswer): MenuAnswer & { contract: number } {
  const plain = answer.rows.filter((chat) => chat.kind !== 'hidden');
  const hidden = answer.rows.filter((chat) => shownHidden(answer, chat)).sort((a, b) => b.hiddenAt - a.hiddenAt);
  const kept = capped(plain, hidden, (index) => (plain[index]!.kind === 'resume' ? capAge(plain[index]!.activity > 0 ? answer.at - plain[index]!.activity : -1) : -1));
  return { contract: MENU_CONTRACT, at: answer.at, hiddenWindowDays: answer.hiddenWindowDays, rows: [...plain.filter((_, index) => kept.plain.has(index)), ...hidden.filter((_, index) => kept.hidden.has(index))] };
}
/**
 * The stored answer a session's first open paints from at `now`: undefined when there is none, it is of another
 * contract, or it is MENU_STORED_MS old or older. Throws the field of a stored answer of the wrong shape.
 */
export function menuStoredAnswer(stored: unknown, now: number): MenuAnswer | undefined {
  if (typeof stored !== 'object' || stored === null || (stored as { contract?: unknown }).contract !== MENU_CONTRACT) return undefined;
  const answer = readMenuAnswer({ exitCode: 0, stdout: JSON.stringify(stored), stderr: '' });
  return now - answer.at < MENU_STORED_MS ? answer : undefined;
}

/** The run-at-once command that opens the menu also while Claude works: the person's own `/pfm` waits for the turn. */
export const MENU_COMMAND = 'chats';
/** The one line the typeahead and `/help` show for MENU_COMMAND. */
export const MENU_COMMAND_DESCRIPTION = 'Opens the chat menu at once, also while Claude works';

/**
 * Whether a run of `command` opens the menu: typed by the person at the prompt, in a session drawn in a terminal, and
 * `/pfm` with no arguments; MENU_COMMAND's arguments are ignored.
 */
export function menuOpens(command: string, args: string, origin: string, surfaces: readonly string[]): boolean {
  return (command === MENU_COMMAND || args.trim() === '') && origin === 'composer' && surfaces.includes('terminal');
}

/** Whether Enter, bound to `action`, on `draft` submits MENU_COMMAND instead: only a bare `/pfm` being submitted. */
export function menuRewrites(action: string | undefined, draft: string): boolean {
  return action === 'chat:submit' && draft.trim() === '/pfm';
}

/** MENU_COMMAND's one line where the menu stays shut: `cause` the engine's, `''` where the run may not open it. */
export function menuShutWords(cause: string): string {
  return cause === '' ? 'the chat menu opens only from the prompt of a chat drawn in a terminal' : `the chat menu could not open: ${cause}`;
}

/** A door call that threw, in the menu's words; undefined when the engine dropped it, a failure of nothing. */
export function menuThrownWords(kind: 'missing' | 'slow' | 'dropped' | 'failed', cause: string): string | undefined {
  if (kind === 'dropped') return undefined;
  if (kind === 'missing') return `pfm is missing: ${cause} — /pfm:update installs it`;
  if (kind === 'slow') return `pfm gave ${cause}`;
  return `pfm could not run: ${cause}`;
}

const titled = (chatName: string) => (chatName === '' ? 'the untitled chat' : chatName);
/** The line drawn while an action runs. */
export function menuBusyWords(act: 'switch' | 'hide' | 'restore' | 'new', target: MenuTarget, engine: MenuEngine | undefined): string {
  if (act === 'new') return `starting a new ${engine} chat in ${target.name}…`;
  return `${{ switch: 'switching to', hide: 'hiding', restore: 'restoring' }[act]} ${titled(target.name)}…`;
}
/** The outcome of an action pfm answered with `text` (empty for hide and restore); never a key hint, which the keys line carries. */
export function menuDoneWords(act: 'switch' | 'hide' | 'restore' | 'new', target: MenuTarget, text: string): string {
  if (act === 'hide') return `hid ${titled(target.name)}`;
  if (act === 'restore') return `restored ${titled(target.name)}`;
  return text === '' ? `pfm switched to ${titled(target.name)}` : text;
}
/** The outcome once a chat hidden from this menu is gone from pfm's answer. */
export function menuEndedWords(chatName: string): string {
  return `ended ${titled(chatName)}`;
}
/** The chats hidden from this menu that `answer` lists nowhere: a chat that never had a transcript is gone once ended. */
export function menuGone(answer: MenuAnswer, hiddenHere: ReadonlyMap<string, MenuHiddenHere>): string[] {
  return [...hiddenHere.keys()].filter((id) => !answer.rows.some((chat) => chat.id === id));
}

const ENGINE_OF: Record<string, MenuEngine> = { c: 'claude', x: 'codex', o: 'opencode' };
/** What pfm is asked to do for `act` on the row `target` stands for; undefined when the row is gone or the act asks pfm nothing. */
export function menuActionOf(act: MenuAct, target: MenuTarget | undefined): MenuAction | undefined {
  if (target === undefined || act.do === 'close') return undefined;
  if (act.do !== 'new') return 'id' in target ? { do: act.do, id: target.id } : undefined;
  const engine = ENGINE_OF[act.engine];
  const cwd = engine === undefined || !('news' in target) ? undefined : target.news[engine];
  return engine === undefined || cwd === undefined ? undefined : { do: 'new', engine, cwd };
}

/** The chat `id` about to be hidden from this menu, as `answer` holds it, after the row before it, a new-chat row too; undefined when the answer lacks it. */
export function menuHiddenHereOf(answer: MenuAnswer | undefined, id: string): MenuHiddenHere | undefined {
  const plain = (answer?.rows ?? []).filter((chat) => chat.kind !== 'hidden');
  const at = plain.findIndex((chat) => chat.id === id);
  if (at < 0) return undefined;
  return { chat: plain[at]!, after: at === 0 ? '' : menuPlaceOf(plain[at - 1]!) };
}
