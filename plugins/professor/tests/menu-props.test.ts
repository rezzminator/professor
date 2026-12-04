import { describe, expect, it } from 'vitest';
import type { MenuAnswer, MenuChat } from '../plugins/professor/src/door.ts';
import {
  MENU_HIDDEN_CHARS, MENU_ROWS_CHARS, MenuKeys, menuHidden, menuOpens, menuRewrites, menuProps, menuStoreAnswer, menuStoredAnswer, menuSwitchedFrom, menuSwitchRecord, menuThrownWords,
  type MenuHiddenHere, type MenuProps, type MenuPropsInput,
} from '../plugins/professor/src/menu-props.ts';
import { bigFleet, HERE, HIDDEN, MENU_AT, MENU_ANSWER, PLAIN, uid } from './menu-scene.ts';

const ANSWER: MenuAnswer = { at: MENU_AT, hiddenWindowDays: 7, rows: MENU_ANSWER.rows };
const input = (change: Partial<MenuPropsInput> = {}): MenuPropsInput => ({
  open: 1, seat: 'full', answer: ANSWER, failure: '', hereId: HERE, switchedFrom: '', hiddenHere: new Map(), outcome: null, busy: '', acked: 0, wheel: 0, listed: 1, ...change,
});
const build = (change: Partial<MenuPropsInput> = {}) => {
  const keys = new MenuKeys();
  const props = menuProps(input(change), keys);
  const id = (key: string) => { const target = keys.targets.get(key); return target !== undefined && 'id' in target ? target.id : ''; };
  return { props, keys, id };
};
const D = 86_400_000;

describe('menu props', () => {
  it('carries pfm order, the new-chat rows folded per project, the hidden chats cut by the noise rules, and the counts', () => {
    const { props, keys } = build();
    expect(props).toEqual<MenuProps>({
      open: 1, seat: 'full', failure: '', outcome: null, busy: '', acked: 0, wheel: 0, listed: 1, at: MENU_AT, days: 7, here: '2', start: '2',
      projects: ['shop', 'lab', 'ops', 'echo-lab'],
      rows: [
        ['0', 'w', 'c', 0, 'Checkout retry design', 8, 20, 0, 1],
        ['1', 'b', 'x', 0, 'Invoice export', 3, 120, 0, 1],
        ['2', 'i', 'c', 0, 'Stock sync', 29, 240, 0, 1],
        ['3', 'i', 'c', 0, 'Echo cancellation notes', 12, 3_600, 0, 1],
        ['4', 'r', 'c', 0, 'Old pricing notes', 16, 1_555_200, 0, 1],
        ['5', 'n', 'cxo', 0, 'new chat', 0, -1, 0, 1],
        ['6', 'r', 'c', 1, 'Benchmark the importer', 3, 240, 0, 1],
        ['7', 'r', 'o', 1, 'Echo server rewrite', 5, 259_200, 0, 1],
        ['8', 'r', 'c', 1, '', 2, 432_000, 0, 1],
        ['9', 'n', 'c', 1, 'new chat', 0, -1, 0, 1],
        ['a', 'h', 'c', 2, 'Nightly triage', 4, 7_200, 3_600, 9],
        ['b', 'h', 'c', 0, 'Echo cancellation draft', 2, 21_600, 18_000, 1],
        ['c', 'h', 'c', 3, 'Parser notes', 7, 25_200, 21_600, 1],
        ['d', 'h', 'c', 1, 'Ensure cache holds order', 3, 90_000, 86_400, 1],
        ['e', 'h', 'c', 1, 'Echo test session', 4, 176_400, 172_800, 3],
      ],
      cut: 0, cutHidden: 0, counts: [8, 1, 1], lifted: [], wait: false,
    });
    expect(keys.targets.get('5')).toEqual({ news: { claude: '/srv/shop', codex: '/srv/shop', opencode: '/srv/shop' }, name: 'shop' });
    expect(keys.targets.get('e')).toEqual({ id: uid(30), name: 'Echo test session' });
  });

  it('keeps one key per chat across answers', () => {
    const keys = new MenuKeys();
    menuProps(input(), keys);
    const again = menuProps(input({ answer: { ...ANSWER, rows: [PLAIN[8]!, PLAIN[0]!] } }), keys);
    expect(again.rows.map((row) => [row[0], row[4]])).toEqual([['6', 'Benchmark the importer'], ['0', 'Checkout retry design']]);
  });

  it.each<[string, Partial<MenuPropsInput>, string]>([
    ['the calling chat', {}, HERE],
    ['the calling chat, whatever chat it was switched to from', { switchedFrom: uid(6) }, HERE],
    ['the chat this one was switched to from when the list does not hold the calling chat', { hereId: uid(98), switchedFrom: uid(6) }, uid(6)],
    ['the first chat waiting on its person when the calling chat is hidden', { hereId: uid(20) }, uid(2)],
    ['the first chat waiting on its person when the chat switched from is hidden', { hereId: uid(98), switchedFrom: uid(20) }, uid(2)],
    ['the first chat waiting on its person when the chat switched from is gone', { hereId: uid(98), switchedFrom: uid(99) }, uid(2)],
    ['the first live chat when none waits', { hereId: uid(98), answer: { ...ANSWER, rows: ANSWER.rows.filter((chat) => chat.id !== uid(2)) } }, uid(1)],
    ['the first row when no chat is live', { hereId: uid(98), answer: { ...ANSWER, rows: ANSWER.rows.filter((chat) => chat.kind !== 'live') } }, ''],
  ])('starts the selection on %s', (_, change, startId) => {
    const { props, id } = build(change);
    expect(id(props.start)).toBe(startId);
  });

  it('waits quietly for a first answer, and names the failure instead once one came', () => {
    expect(build({ answer: undefined }).props).toEqual({
      open: 1, seat: 'full', failure: '', outcome: null, busy: '', acked: 0, wheel: 0, listed: 1, at: 0, days: 0, here: '', start: '', projects: [], rows: [], cut: 0, cutHidden: 0, counts: [0, 0, 0], lifted: [], wait: true,
    });
    expect([build({ answer: undefined, failure: 'pfm gave no answer within 8 s' }).props.wait, build({ answer: undefined, failure: 'pfm gave no answer within 8 s' }).props.failure]).toEqual([false, 'pfm gave no answer within 8 s']);
  });

  it('keeps a chat hidden from this menu in its place, marked hidden, out of the hidden chats', () => {
    const hiddenHere = new Map<string, MenuHiddenHere>([[uid(4), { chat: PLAIN[3]!, after: uid(3) }], [uid(6), { chat: PLAIN[8]!, after: uid(99) }]]);
    const rows: MenuChat[] = [...PLAIN.filter((chat) => chat.id !== uid(4) && chat.id !== uid(6)), { ...PLAIN[3]!, kind: 'hidden', state: '', hiddenAt: MENU_AT - 5_000 }, ...HIDDEN];
    const { props } = build({ answer: { ...ANSWER, rows }, hiddenHere });
    expect(props.rows.map((row) => `${row[1]} ${row[4]} ${row[7]}`)).toEqual([
      'w Checkout retry design 0', 'b Invoice export 0', 'i Stock sync 0', 'x Echo cancellation notes 5', 'r Old pricing notes 0', 'n new chat 0',
      'r Echo server rewrite 0', 'r  0', 'n new chat 0', 'x Benchmark the importer 0',
      'h Nightly triage 3600', 'h Echo cancellation draft 18000', 'h Parser notes 21600', 'h Ensure cache holds order 86400', 'h Echo test session 172800',
    ]);
    expect(build({ hiddenHere: new Map([[uid(1), { chat: PLAIN[0]!, after: '' }]]) }).props.rows[0]!.slice(0, 2)).toEqual(['0', 'x']);
  });

  it.each([24, 200])('caps the rows to what a Client carries: a fleet of 2,000 chats with 500 hidden, every name %i characters, still opens', (nameChars) => {
    const fleet = bigFleet(2_000, 500, nameChars);
    const { props } = build({ answer: { at: MENU_AT, hiddenWindowDays: 7, rows: fleet } });
    const kept = new Set(props.rows.map((row) => row[4]));
    const resumable = fleet.filter((chat) => chat.kind === 'resume');
    const lost = resumable.filter((chat) => !kept.has(chat.name));
    const hiddenKept = props.rows.filter((row) => row[1] === 'h');
    expect(JSON.stringify(props).length).toBeLessThanOrEqual(100_000);
    expect([fleet.filter((chat) => chat.kind === 'live' && !kept.has(chat.name)).length, props.cut, props.counts]).toEqual([0, lost.length, [2_000, 0, 0]]);
    expect(props.cut).toBeGreaterThan(0);
    // What a person loses: the resumable chats least recently active, and the hidden ones hidden longest ago.
    expect(Math.max(...resumable.filter((chat) => kept.has(chat.name)).map((chat) => MENU_AT - chat.activity))).toBeLessThan(Math.min(...lost.map((chat) => MENU_AT - chat.activity)));
    expect([hiddenKept.length + props.cutHidden, Math.max(...hiddenKept.map((row) => row[7]))]).toEqual([500, hiddenKept.length * 60]);
  });

  it('folds the resumable chats of one project and name, case aside, into one row: the most recently active, at the first one\'s place, counting them', () => {
    const resumed = (n: number, name: string, ago: number, project = 'lab'): MenuChat => ({
      id: uid(n), kind: 'resume', engine: 'claude', project, cwd: `/srv/${project}`, name, prompts: 2, activity: MENU_AT - ago, state: '', hiddenAt: 0,
    });
    const rows: MenuChat[] = [
      resumed(60, 'Proxy notes', 9 * D), PLAIN[8]!, resumed(61, 'proxy NOTES', 60_000), resumed(62, 'Proxy notes', 2 * D),
      resumed(63, 'Proxy notes', D, 'shop'), resumed(64, '', D), resumed(65, '', 2 * D), { ...resumed(66, 'Proxy notes', D), kind: 'live', state: 'idle' },
    ];
    const folded = build({ answer: { ...ANSWER, rows } });
    expect([folded.props.rows.map((row) => [folded.id(row[0]), row[1], row[4], row[6], row[8]]), folded.props.counts]).toEqual([[
      [uid(61), 'r', 'proxy NOTES', 60, 3], [uid(6), 'r', 'Benchmark the importer', 240, 1], [uid(63), 'r', 'Proxy notes', 86_400, 1],
      [uid(64), 'r', '', 86_400, 1], [uid(65), 'r', '', 172_800, 1], [uid(66), 'i', 'Proxy notes', 86_400, 1],
    ], [8, 0, 0]]);
    // A chat hidden from this menu keeps its own row out of the fold.
    const held = build({ answer: { ...ANSWER, rows }, hiddenHere: new Map([[uid(62), { chat: rows[3]!, after: uid(61) }]]) });
    expect(held.props.rows.slice(0, 3).map((row) => [held.id(row[0]), row[1], row[8]])).toEqual([[uid(61), 'r', 2], [uid(6), 'r', 1], [uid(62), 'x', 1]]);
  });

  it('keeps the answer for the store within the props\' cap: the hidden chats a search may show, newest hidden first, then the rest, the least recently active resumable chats cut', () => {
    const fleet = bigFleet(2_000, 500, 200);
    const stored = menuStoreAnswer({ at: MENU_AT, hiddenWindowDays: 7, rows: [...fleet, ...HIDDEN] });
    const hidden = stored.rows.filter((chat) => chat.kind === 'hidden');
    const plain = stored.rows.filter((chat) => chat.kind !== 'hidden');
    const kept = new Set(plain.map((chat) => chat.id));
    const lost = fleet.filter((chat) => chat.kind === 'resume' && !kept.has(chat.id));
    expect([stored.contract, stored.at, stored.hiddenWindowDays, JSON.stringify(hidden).length <= MENU_HIDDEN_CHARS, JSON.stringify(stored.rows).length <= MENU_ROWS_CHARS]).toEqual([1, MENU_AT, 7, true, true]);
    expect([fleet.filter((chat) => chat.kind === 'live' && !kept.has(chat.id)).length, lost.length > 0, hidden.slice(0, 4).map((chat) => chat.id)]).toEqual([0, true, [uid(10_000), uid(10_001), uid(10_002), uid(10_003)]]);
    expect(Math.max(...plain.filter((chat) => chat.kind === 'resume').map((chat) => MENU_AT - chat.activity))).toBeLessThan(Math.min(...lost.map((chat) => MENU_AT - chat.activity)));
    // Never a hidden chat a search would not show: no name, no prompt, hidden before the window.
    expect(hidden.filter((chat) => [uid(33), uid(34), uid(38)].includes(chat.id))).toEqual([]);
    expect(menuStoredAnswer(stored, MENU_AT)).toEqual({ at: MENU_AT, hiddenWindowDays: 7, rows: stored.rows });
  });

  const STORED = { contract: 1, at: MENU_AT, hiddenWindowDays: 7, rows: PLAIN };
  it.each<[string, unknown, number | undefined]>([
    ['younger than 10 minutes', { ...STORED, at: MENU_AT - 599_999 }, MENU_AT - 599_999],
    ['10 minutes old', { ...STORED, at: MENU_AT - 600_000 }, undefined],
    ['of another contract', { ...STORED, contract: 2 }, undefined],
    ['absent', undefined, undefined],
    ['not an answer', 'answer', undefined],
  ])('paints a first open from a stored answer %s', (_, stored, at) => {
    expect(menuStoredAnswer(stored, MENU_AT)).toEqual(at === undefined ? undefined : { at, hiddenWindowDays: 7, rows: PLAIN });
  });

  it('names the field of a stored answer of the wrong shape', () => {
    expect(() => menuStoredAnswer({ ...STORED, rows: [{ ...PLAIN[0]!, prompts: 'eight' }] }, MENU_AT)).toThrow("pfm's answer is of the wrong shape: answer.rows[0].prompts is not a number");
  });

  it('cuts a name past 256 characters', () => {
    const { props } = build({ answer: { ...ANSWER, rows: [{ ...PLAIN[0]!, name: 'n'.repeat(300) }] } });
    expect(props.rows[0]![4]).toBe(`${'n'.repeat(255)}…`);
  });
});

describe('menu hidden chats', () => {
  const hidden = (n: number, name: string, prompts: number, ago: number, project = 'lab'): MenuChat => ({
    id: uid(n), kind: 'hidden', engine: 'claude', project, cwd: `/srv/${project}`, name, prompts, activity: 0, state: '', hiddenAt: MENU_AT - ago,
  });
  it.each<[string, MenuChat[], ReadonlyMap<string, MenuHiddenHere>, Array<[string, string, number]>]>([
    ['a chat with no name never shows', [hidden(1, '', 4, D), hidden(2, 'Named', 4, D)], new Map(), [[uid(2), 'Named', 1]]],
    ['a chat with no prompts never shows', [hidden(1, 'Empty', 0, D), hidden(2, 'Named', 1, D)], new Map(), [[uid(2), 'Named', 1]]],
    ['a chat hidden exactly the window ago shows', [hidden(1, 'Edge', 4, 7 * D)], new Map(), [[uid(1), 'Edge', 1]]],
    ['a chat hidden past the window never shows', [hidden(1, 'Edge', 4, 7 * D + 1), hidden(2, 'Named', 4, D)], new Map(), [[uid(2), 'Named', 1]]],
    ['nine of one project with one name show once, the most recently hidden, ×9',
      Array.from({ length: 9 }, (_, i) => hidden(10 + i, 'Nightly triage', 4, (9 - i) * 3_600_000)), new Map(), [[uid(18), 'Nightly triage', 9]]],
    ['names that differ only in case fold into one', [hidden(1, 'echo TEST session', 4, 2 * D), hidden(2, 'Echo test session', 4, D)], new Map(), [[uid(2), 'Echo test session', 2]]],
    ['one name in two projects stays two rows', [hidden(1, 'Notes', 4, D), hidden(2, 'Notes', 4, 2 * D, 'shop')], new Map(), [[uid(1), 'Notes', 1], [uid(2), 'Notes', 1]]],
    ['a chat hidden from this menu keeps its place instead', [hidden(1, 'Notes', 4, D), hidden(2, 'Named', 4, 2 * D)], new Map([[uid(1), { chat: hidden(1, 'Notes', 4, D), after: '' }]]), [[uid(2), 'Named', 1]]],
  ])('%s', (_, rows, hiddenHere, shown) => {
    expect(menuHidden({ at: MENU_AT, hiddenWindowDays: 7, rows }, hiddenHere).map(({ chat, count }) => [chat.id, chat.name, count])).toEqual(shown);
  });
});

describe('menu switch record', () => {
  it('records each switch by the chat switched to, and names the chat it came from', () => {
    const once = menuSwitchRecord(undefined, uid(1), uid(2), 10);
    expect(once).toEqual({ [uid(2)]: { from: uid(1), at: 10 } });
    expect(menuSwitchRecord(once, uid(3), uid(2), 20)).toEqual({ [uid(2)]: { from: uid(3), at: 20 } });
    expect([menuSwitchedFrom(once, uid(2)), menuSwitchedFrom(once, uid(1)), menuSwitchedFrom('garbage', uid(2)), menuSwitchedFrom({ [uid(2)]: { from: 7 } }, uid(2))]).toEqual([uid(1), '', '', '']);
  });

  it('keeps the newest 64 switches', () => {
    let record: unknown = { odd: 'shape' };
    for (let at = 1; at <= 65; at += 1) record = menuSwitchRecord(record, uid(0), uid(at), at);
    const kept = Object.keys(record as object);
    expect([kept.length, kept.includes(uid(1)), kept.includes(uid(2)), kept.includes(uid(65))]).toEqual([64, false, true, true]);
  });
});

describe('menu opening', () => {
  it.each<[string, string, string, string[], boolean]>([
    ['pfm', '', 'composer', ['terminal'], true],
    ['pfm', '  ', 'composer', ['terminal', 'remote'], true],
    ['pfm', 'init', 'composer', ['terminal'], false],
    ['pfm', '', 'plugin', ['terminal'], false],
    ['pfm', '', 'sdk', ['terminal'], false],
    ['pfm', '', 'bridge', ['terminal'], false],
    ['pfm', '', 'composer', ['desktop'], false],
    ['pfm', '', 'composer', [], false],
    ['chats', '', 'composer', ['terminal'], true],
    ['chats', 'init', 'composer', ['terminal'], true],
    ['chats', '', 'plugin', ['terminal'], false],
    ['chats', '', 'composer', ['desktop'], false],
  ])('/%s %j from %s on %j opens the menu: %s', (command, args, origin, surfaces, opens) => {
    expect(menuOpens(command, args, origin, surfaces)).toBe(opens);
  });

  it.each<[string | undefined, string, boolean]>([
    ['chat:submit', '/pfm', true],
    ['chat:submit', '  /pfm \n', true],
    ['chat:submit', '/pfm doctor', false],
    ['chat:submit', '/pfmx', false],
    ['chat:submit', '/PFM', false],
    ['chat:submit', '', false],
    ['chat:newline', '/pfm', false],
    [undefined, '/pfm', false],
  ])('Enter bound to %s on the draft %j becomes /chats: %s', (action, draft, rewrites) => {
    expect(menuRewrites(action, draft)).toBe(rewrites);
  });

  it.each<[Parameters<typeof menuThrownWords>[0], string, string | undefined]>([
    ['missing', 'not on PATH or at /u/.local/bin/pfm', 'pfm is missing: not on PATH or at /u/.local/bin/pfm — /pfm:update installs it'],
    ['slow', 'no answer within 8 s', 'pfm gave no answer within 8 s'],
    ['failed', 'EACCES', 'pfm could not run: EACCES'],
    ['dropped', 'aborted', undefined],
  ])('words a %s pfm', (kind, cause, words) => {
    expect(menuThrownWords(kind, cause)).toBe(words);
  });
});
