import { describe, expect, it } from 'vitest';
import {
  MENU_ARM_MS, menuFrame, menuKey, menuLayout, menuPointer, menuPostRead, menuRefresh, menuRefreshStep, menuTick, menuViewStart, menuWheel, type MenuKeyEvent, type MenuPost, type MenuStep, type MenuView,
} from '../plugins/professor/src/menu-keys.ts';
import { MenuKeys, menuProps, type MenuProps } from '../plugins/professor/src/menu-props.ts';
import { HERE, HIDDEN, MENU_ANSWER, MENU_AT, PLAIN } from './menu-scene.ts';

const FLEET: MenuProps = menuProps({ open: 3, seat: 'full', answer: { at: MENU_AT, hiddenWindowDays: 7, rows: MENU_ANSWER.rows }, failure: '', hereId: HERE, switchedFrom: '', hiddenHere: new Map(), outcome: null, busy: '', acked: 0, wheel: 0, listed: 1 }, new MenuKeys());
const NOW = 5_000_000;

/** Drives `keys` from a fresh view at `rows` rows; answers the last step, the selected key and the first line shown. */
function drive(keys: Array<MenuKeyEvent | string>, props: MenuProps = FLEET, rows = 24, at = NOW, from?: MenuView) {
  let view = from ?? menuViewStart(props);
  let step: MenuStep = { view, post: null };
  for (const key of keys) {
    step = menuKey(view, typeof key === 'string' ? { key } : key, menuFrame(props, view, rows), at);
    view = step.view;
  }
  const frame = menuFrame(props, view, rows);
  return { view, post: step.post, sel: frame.row?.[0] ?? '', top: frame.top, frame };
}
const ctrl = (key: string): MenuKeyEvent => ({ key, ctrl: true });

describe('menu layout', () => {
  it.each<[number, ReturnType<typeof menuLayout>]>([
    [52, { listY: 2, listRows: 48, outcomeY: 50, footerY: 51 }],
    [24, { listY: 2, listRows: 20, outcomeY: 22, footerY: 23 }],
    [12, { listY: 2, listRows: 8, outcomeY: 10, footerY: 11 }],
    [11, { listY: 1, listRows: 8, outcomeY: 9, footerY: 10 }],
    [8, { listY: 1, listRows: 5, outcomeY: 6, footerY: 7 }],
  ])('lays %i rows out', (rows, layout) => {
    expect(menuLayout(rows)).toEqual(layout);
  });
});

describe('menu keys', () => {
  // Rows in the order drawn: 2 (here) on its own line; 1 waits; then shop 0 3 4 5(new); then lab 6 7 8 9(new).
  it.each<[string, Array<MenuKeyEvent | string>, string]>([
    ['starts on the calling chat', [], '2'],
    ['down moves', ['down'], '1'],
    ['ctrl+n moves down', ['down', ctrl('n')], '0'],
    ['up moves', ['down', 'down', 'up'], '1'],
    ['ctrl+p moves up', ['down', ctrl('p')], '2'],
    ['up at the first row stays', ['up', 'up'], '2'],
    ['down at the last row stays', ['end', 'down'], '9'],
    ['home goes to the first row', ['down', 'down', 'home'], '2'],
    ['end goes to the last row', ['end'], '9'],
  ])('%s', (_, keys, sel) => {
    expect(drive(keys).sel).toBe(sel);
  });

  it('moves a screen with pageup and pagedown and scrolls to keep the selection in view, a head with its first row', () => {
    expect([drive(['down', 'pagedown'], FLEET, 8).sel, drive(['down', 'pagedown'], FLEET, 8).top]).toEqual(['6', 5]);
    expect([drive(['end'], FLEET, 8).sel, drive(['end'], FLEET, 8).top]).toEqual(['9', 8]);
    expect([drive(['end', 'pageup'], FLEET, 8).sel, drive(['end', 'pageup'], FLEET, 8).top]).toEqual(['4', 6]);
    expect([drive(['end', 'home'], FLEET, 8).sel, drive(['end', 'home'], FLEET, 8).top]).toEqual(['2', 0]);
  });

  it.each<[string, Array<MenuKeyEvent | string>, { do: string; key: string; engine: string }]>([
    ['return where the menu opens, on the calling chat, closes it', [], { do: 'close', key: '2', engine: '' }],
    ['return switches to a live chat', ['down', 'down'], { do: 'switch', key: '0', engine: '' }],
    ['ctrl+j does the same', ['down', 'down', ctrl('j')], { do: 'switch', key: '0', engine: '' }],
    ['return switches to a resumable chat', ['down', 'down', 'down', 'down'], { do: 'switch', key: '4', engine: '' }],
    ['return on a new-chat row starts a Claude chat', ['down', 'down', 'down', 'down', 'down'], { do: 'new', key: '5', engine: 'c' }],
    ['right picks the next engine', ['down', 'down', 'down', 'down', 'down', 'right'], { do: 'new', key: '5', engine: 'x' }],
    ['right past the last engine wraps', ['down', 'down', 'down', 'down', 'down', 'right', 'right', 'right'], { do: 'new', key: '5', engine: 'c' }],
    ['left picks the engine before', ['down', 'down', 'down', 'down', 'down', 'left'], { do: 'new', key: '5', engine: 'o' }],
    ['return on a hidden search result restores and switches to it', ['t', 'e', 's', 't'], { do: 'switch', key: 'e', engine: '' }],
  ])('%s', (_, keys, act) => {
    const sent = drive(keys.some((key) => typeof key !== 'string' && key.key === 'j') ? keys : [...keys, 'return']).post;
    expect(sent).toEqual({ open: 3, list: false, act: { n: 1, ...act } });
  });

  it('hides a resumable chat at once, a live one only at a second ctrl+k within 3 seconds, and restores a hidden one', () => {
    expect(drive(['down', 'down', 'down', 'down', ctrl('k')]).post).toEqual({ open: 3, list: false, act: { n: 1, do: 'hide', key: '4', engine: '' } });
    const armed = drive(['down', 'down', ctrl('k')]);
    expect([armed.post, armed.view.arm]).toEqual([null, { key: '0', until: NOW + MENU_ARM_MS }]);
    expect(drive([ctrl('k')], FLEET, 24, NOW + MENU_ARM_MS, armed.view).post).toEqual({ open: 3, list: false, act: { n: 1, do: 'hide', key: '0', engine: '' } });
    const late = drive([ctrl('k')], FLEET, 24, NOW + MENU_ARM_MS + 1, armed.view);
    expect([late.post, late.view.arm]).toEqual([null, { key: '0', until: NOW + 2 * MENU_ARM_MS + 1 }]);
    expect(drive(['n', 'i', 'g', 'h', 't', ctrl('k')]).post).toEqual({ open: 3, list: false, act: { n: 1, do: 'restore', key: 'a', engine: '' } });
  });

  it.each<[string, Array<MenuKeyEvent | string>, string]>([
    ['the calling chat refuses ctrl+k in one line', [ctrl('k')], 'this is the chat you are in: it cannot hide itself'],
    ['a new-chat row has nothing to hide', ['end', ctrl('k')], 'a new-chat row has no chat to hide'],
  ])('%s', (_, keys, text) => {
    const { post, view } = drive(keys);
    expect([post, view.note]).toEqual([null, { at: NOW, text, bad: true }]);
  });

  it('restores a chat hidden from this menu with ctrl+k', () => {
    const props = menuProps({ open: 3, seat: 'full', answer: { at: MENU_AT, hiddenWindowDays: 7, rows: [...PLAIN.slice(0, 4), ...HIDDEN] }, failure: '', hereId: HERE, switchedFrom: '', hiddenHere: new Map([[PLAIN[0]!.id, { chat: PLAIN[0]!, after: '' }]]), outcome: null, busy: '', acked: 0, wheel: 0, listed: 1 }, new MenuKeys());
    expect(drive(['down', 'down', ctrl('k')], props).post).toEqual({ open: 3, list: false, act: { n: 1, do: 'restore', key: '0', engine: '' } });
  });

  it.each<[string, Array<MenuKeyEvent | string>, string, string]>([
    ['typing filters and selects the best match', ['e', 'c', 'h', 'o'], 'echo', '3'],
    ['a capital arrives shifted', [{ key: 'E', shift: true }, 'c'], 'Ec', '3'],
    ['non-ASCII arrives', ['ü'], 'ü', ''],
    ['space separates words', ['e', 'c', 'h', 'o', 'space', 'r', 'e', 'w'], 'echo rew', '7'],
    ['backspace deletes a character', ['e', 'c', 'x', 'backspace'], 'ec', '3'],
    ['backspace deletes a wide character whole', ['設', '計', 'backspace'], '設', ''],
    ['ctrl+w deletes a word', ['e', 'c', 'h', 'o', 'space', 'r', ctrl('w')], 'echo ', '3'],
    ['ctrl+u clears the query and the start applies again', ['e', 'c', ctrl('u')], '', '2'],
    ['a key with meta types nothing', [{ key: 'x', meta: true }], '', '2'],
    ['tab and delete type nothing', ['tab', 'delete', 'f5'], '', '2'],
  ])('%s', (_, keys, query, sel) => {
    const { view, sel: selected } = drive(keys);
    expect([view.query, selected]).toEqual([query, sel]);
  });

  it('reads at most 64 characters of a query', () => {
    expect(drive(Array.from({ length: 70 }, () => 'a')).view.query).toBe('a'.repeat(64));
  });

  it('asks pfm again on ctrl+l, and re-sends an action until the props acknowledge it', () => {
    expect(drive([ctrl('l')]).post).toEqual({ open: 3, list: true, act: null });
    const sent = drive(['down', 'down', 'return']);
    const act = { n: 1, do: 'switch', key: '0', engine: '' };
    expect(drive(['return'], FLEET, 24, NOW, sent.view).post).toBe(null);
    expect([drive([ctrl('l')], FLEET, 24, NOW, sent.view).post, menuRefresh(sent.view, FLEET)]).toEqual([{ open: 3, list: true, act }, { open: 3, list: true, act }]);
    const acked = { ...FLEET, acked: 1 };
    expect([menuRefresh(sent.view, acked), drive(['return'], acked, 24, NOW, sent.view).post]).toEqual([{ open: 3, list: true, act: null }, { open: 3, list: false, act: { ...act, n: 2 } }]);
  });

  it('keeps the selection on its chat across an answer, and at its place when the chat leaves the list', () => {
    const { view } = drive(['down', 'down', 'down']);
    const moved = { ...FLEET, rows: [FLEET.rows[6]!, ...FLEET.rows.filter((row) => row !== FLEET.rows[6])] };
    const gone = { ...FLEET, rows: FLEET.rows.filter((row) => row[0] !== '3') };
    expect([menuFrame(FLEET, view, 24).row?.[0], menuFrame(moved, view, 24).row?.[0], menuFrame(gone, view, 24).row?.[0]]).toEqual(['3', '3', '4']);
  });
});

describe('menu pointer and wheel', () => {
  // At 24 rows the list starts at row 2: row 2 is the calling chat 2, row 3 `waiting for you`, row 4 chat 1, row 6 chat 0.
  it.each<[string, { type: string; x: number; y: number; button?: string }, string, unknown]>([
    ['a click on a row selects it', { type: 'down', x: 10, y: 6, button: 'left' }, '0', null],
    ['a click on the selected row acts on it', { type: 'down', x: 10, y: 2, button: 'left' }, '2', { open: 3, list: false, act: { n: 1, do: 'close', key: '2', engine: '' } }],
    ['a click on a head does nothing', { type: 'down', x: 10, y: 3, button: 'left' }, '2', null],
    ['a click on the query line does nothing', { type: 'down', x: 10, y: 0, button: 'left' }, '2', null],
    ['a right click does nothing', { type: 'down', x: 10, y: 6, button: 'right' }, '2', null],
    ['a move does nothing', { type: 'move', x: 10, y: 6 }, '2', null],
  ])('%s', (_, event, sel, post) => {
    const view = menuViewStart(FLEET);
    const step = menuPointer(view, event, menuFrame(FLEET, view, 24), NOW);
    expect([menuFrame(FLEET, step.view, 24).row?.[0], step.post]).toEqual([sel, post]);
  });

  it('moves the selection a row per wheel turn', () => {
    const view = menuViewStart(FLEET);
    const turned = { ...FLEET, wheel: 2 };
    const moved = menuWheel(view, menuFrame(turned, view, 24), NOW).view;
    expect([menuFrame(turned, moved, 24).row?.[0], moved.wheel, menuWheel(moved, menuFrame(turned, moved, 24), NOW).view === moved]).toEqual(['0', 2, true]);
    const back = { ...FLEET, wheel: 1 };
    expect(menuFrame(back, menuWheel(moved, menuFrame(back, moved, 24), NOW).view, 24).row?.[0]).toBe('1');
  });
});

describe('menu ticks', () => {
  it('moves the spinner while a working chat shows, holds it still when motion is reduced, and ends an armed hide', () => {
    const view = menuViewStart(FLEET);
    expect(menuTick(view, menuFrame(FLEET, view, 24), NOW, false)).toEqual({ ...view, frame: 1 });
    expect(menuTick(view, menuFrame(FLEET, view, 24), NOW, true)).toBe(null);
    const idle = { ...FLEET, rows: FLEET.rows.filter((row) => row[1] !== 'w') };
    expect(menuTick(view, menuFrame(idle, view, 24), NOW, false)).toBe(null);
    expect(menuTick(view, menuFrame({ ...idle, busy: 'switching to Invoice export…' }, view, 24), NOW, false)).toEqual({ ...view, frame: 1 });
    const armed = { ...view, arm: { key: '0', until: NOW } };
    expect([menuTick(armed, menuFrame(idle, armed, 24), NOW, true), menuTick(armed, menuFrame(idle, armed, 24), NOW + 1, true)]).toEqual([null, { ...view }]);
  });
});

describe('menu refresh', () => {
  const at = (input: number, asked: number): MenuView => ({ ...menuViewStart(FLEET), input, asked });
  const ASK: MenuPost = { open: 3, list: true, act: null };
  it.each<[string, MenuView, number, [MenuPost | null, number, boolean]]>([
    ['asks every tick while the menu was used in the last 30 s', at(0, 26_000), 29_999, [ASK, 29_999, false]],
    ['holds off once 30 s pass without input, until 20 s after the last ask', at(0, 10_001), 30_000, [null, 10_001, false]],
    ['asks 20 s after the last ask', at(0, 10_000), 30_000, [ASK, 30_000, false]],
    ['still asks just before 5 minutes without input', at(0, 279_999), 299_999, [ASK, 299_999, false]],
    ['pauses at 5 minutes without input and asks nothing', at(0, 290_000), 300_000, [null, 290_000, true]],
  ])('%s', (_, view, now, [post, asked, paused]) => {
    const step = menuRefreshStep(view, FLEET, now);
    expect([step.post, step.view.asked, step.view.paused]).toEqual([post, asked, paused]);
  });

  it('asks at once and resumes on any input while paused, a key, a click or the wheel, and notes input that asks nothing', () => {
    const paused = menuRefreshStep(at(0, 0), FLEET, 300_000).view;
    expect(menuRefreshStep(paused, FLEET, 400_000)).toEqual({ view: paused, post: null });
    const keyed = menuKey(paused, { key: 'down' }, menuFrame(FLEET, paused, 24), 400_000);
    const entered = menuKey(paused, { key: 'return' }, menuFrame(FLEET, paused, 24), 400_000);
    const clicked = menuPointer(paused, { type: 'down', x: 10, y: 6, button: 'left' }, menuFrame(FLEET, paused, 24), 400_000);
    const turned = { ...FLEET, wheel: 1 };
    const wheeled = menuWheel(paused, menuFrame(turned, paused, 24), 400_000);
    expect([keyed, entered, clicked, wheeled].map((step) => [step.post, step.view.paused, step.view.asked, step.view.input])).toEqual([
      [ASK, false, 400_000, 400_000],
      [{ open: 3, list: true, act: { n: 1, do: 'close', key: '2', engine: '' } }, false, 400_000, 400_000],
      [ASK, false, 400_000, 400_000],
      [ASK, false, 400_000, 400_000],
    ]);
    const used = menuKey(at(0, 0), { key: 'down' }, menuFrame(FLEET, at(0, 0), 24), 20_000);
    expect([used.post, used.view.input, used.view.asked]).toEqual([null, 20_000, 0]);
  });
});

describe('menu post', () => {
  it.each<[unknown, unknown]>([
    [{ open: 3, list: true, act: null }, { open: 3, list: true, act: null }],
    [{ open: 3, list: false, act: { n: 2, do: 'new', key: '5', engine: 'x' } }, { open: 3, list: false, act: { n: 2, do: 'new', key: '5', engine: 'x' } }],
    [{ open: 3, list: false, act: { n: 2, do: 'delete', key: '5', engine: '' } }, undefined],
    [{ open: 3, list: false, act: { n: '2', do: 'hide', key: '5', engine: '' } }, undefined],
    [{ open: 3, list: false, act: { n: 2, do: 'hide', key: 5, engine: '' } }, undefined],
    [{ open: 3, list: false, act: [] }, undefined],
    [{ open: 1.5, list: false, act: null }, undefined],
    [{ open: 3, act: null }, undefined],
    ['open', undefined],
    [null, undefined],
  ])('reads %j', (data, post) => {
    expect(menuPostRead(data)).toEqual(post);
  });
});
