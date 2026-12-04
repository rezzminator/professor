import type { EngineInterface } from 'claude-code';
import { DoorThrow, MENU_ACTION_TIMEOUT_MS, MENU_LIST_TIMEOUT_MS, menuActionArgv, menuListArgv, readActionAnswer, readMenuAnswer, type MenuAction, type MenuAnswer } from '../src/door';
import { menuPostRead, type MenuAct } from '../src/menu-keys';
import {
  MENU_COMMAND, MENU_COMMAND_DESCRIPTION, MenuKeys, menuActionOf, menuBusyWords, menuDoneWords, menuEndedWords, menuGone, menuHiddenHereOf, menuOpens, menuProps, menuRewrites, menuShutWords,
  menuStoreAnswer, menuStoredAnswer, menuSwitchedFrom, menuSwitchRecord, menuThrownWords,
  type MenuHiddenHere, type MenuOutcome, type MenuProps,
} from '../src/menu-props';
import { hookFailed, PLUGIN, report, runDoor, said, type DoorsState } from './doors';

// The chat menu's adapter: bare `/pfm` or `/chats`, typed by the person in a terminal session, opens a full-window pane
// whose drawing thread (menu-surface.ts) searches and moves on its own, so a keystroke never waits on a process. This
// module only runs pfm through the plugin's one door and hands each answer over as the pane's props; every decision
// lives in src/menu-*.ts. `/chats`, registered at session start to run at once, opens the menu also while Claude works,
// where the person's own `/pfm` waits for the turn to end; so Enter on a bare `/pfm` draft submits `/chats` instead.
// `/pfm` with arguments, from any other origin, or on a build that cannot seat the pane, and a hook that throws, pass
// on to the `/pfm` command untouched; `/chats` answers one line there instead. A refused `/chats` (the person's own)
// leaves both that command and Enter untouched.

/** The pane's id, also the `requestId` its drawing and its messages carry. */
export const MENU_PANE = 'pfm-menu';
/** The store key of the switches the menu made, shared by every session. */
export const MENU_SWITCHES_KEY = 'menuSwitches';
/** The store key of the last good answer, written as the menu closes, for a session's first open to paint from. */
export const MENU_ANSWER_KEY = 'menuAnswer';

/** The menu's state for one module life, owned by the caller: the value of a function taking `on` is never kept. */
export type MenuState = {
  open: number; seat: string; answer?: MenuAnswer; failure: string; hereId: string; switchedFrom: string;
  /** The chats hidden from this opening, and the one whose hide runs (`''` none). */
  hiddenHere: Map<string, MenuHiddenHere>; hiding: string; outcome: MenuOutcome | null; busy: string;
  /** The last action finished and the last one started, by their number in this opening. */
  acked: number; taken: number; wheel: number; keys: MenuKeys; listing?: Promise<void>;
  /** The list calls finished in this opening. */
  listed: number;
  /** True once this session registered MENU_COMMAND. */
  chats: boolean;
};

type On = (event: string, ...rest: unknown[]) => { catch: (handler: (...args: any[]) => unknown) => unknown };

function props(state: MenuState): MenuProps {
  const { open, seat, answer, failure, hereId, switchedFrom, hiddenHere, outcome, busy, acked, wheel, listed } = state;
  return menuProps({ open, seat, answer, failure, hereId, switchedFrom, hiddenHere, outcome, busy, acked, wheel, listed }, state.keys);
}

/** A door call that threw, in the menu's words; undefined when the engine dropped it. */
function thrownWords(error: unknown): string | undefined {
  return error instanceof DoorThrow ? menuThrownWords(error.thrown.kind, error.thrown.cause) : said(error);
}

function redraw($: EngineInterface, doors: DoorsState): void {
  try { $.ui.invalidate('ui.render'); } catch (error) {
    report($, doors, 'warning', 'menu-redraw-refused', `${PLUGIN}: the engine refused to redraw the chat menu: ${said(error)}; it redraws at its next refresh`, 'redraw', { error: said(error) }, 'menu.ts');
  }
}

async function close($: EngineInterface, doors: DoorsState): Promise<void> {
  try { await $.ui.close({ id: MENU_PANE }); } catch (error) {
    report($, doors, 'warning', 'menu-close-refused', `${PLUGIN}: the engine refused to close the chat menu: ${said(error)}; Esc closes it`, 'close', { error: said(error) }, 'menu.ts');
  }
}

/**
 * Asks pfm for the fleet, one call at a time: a second ask while one runs waits for it. A chat hidden from this menu
 * that the answer lists nowhere leaves it, but the one whose hide still runs.
 */
function list($: EngineInterface, doors: DoorsState, state: MenuState): Promise<void> {
  state.listing ??= (async () => {
    try {
      const answer = readMenuAnswer(await runDoor($, doors, menuListArgv, MENU_LIST_TIMEOUT_MS));
      state.answer = answer;
      state.failure = '';
      for (const id of menuGone(answer, state.hiddenHere)) {
        if (id === state.hiding) continue;
        state.outcome = { at: await $.clock.now(), text: menuEndedWords(state.hiddenHere.get(id)!.chat.name), bad: false };
        state.hiddenHere.delete(id);
      }
    } catch (error) {
      const words = thrownWords(error);
      if (words === undefined) return;
      state.failure = words;
      // A slow pfm is a loaded host's, not a fault: the menu names it, the log keeps an info row.
      const slow = error instanceof DoorThrow && error.thrown.kind === 'slow';
      report($, doors, slow ? 'info' : 'warning', 'menu-list-failed', `${PLUGIN}: the chat menu could not list the chats: ${words}`, 'list', { error: words }, 'menu.ts');
    }
  })().finally(() => { state.listing = undefined; state.listed += 1; });
  return state.listing;
}

/** Runs one action detached, as an action outlasts a hook's budget, then asks pfm again and redraws. */
async function run($: EngineInterface, doors: DoorsState, state: MenuState, act: MenuAct, action: MenuAction, name: string): Promise<void> {
  const open = state.open;
  const target = state.keys.targets.get(act.key) ?? { id: '', name };
  let restored = '';
  let outcome: MenuOutcome;
  try {
    const done = readActionAnswer(await runDoor($, doors, (program) => menuActionArgv(action, program), MENU_ACTION_TIMEOUT_MS));
    const at = await $.clock.now();
    if (action.do === 'switch' && done.switched) await $.store.set(MENU_SWITCHES_KEY, menuSwitchRecord(await $.store.get(MENU_SWITCHES_KEY), state.hereId, action.id, at));
    if ((action.do === 'switch' || action.do === 'new') && done.switched) {
      if (state.open === open) { state.busy = ''; state.acked = act.n; await close($, doors); }
      return;
    }
    // pfm unhides a chat it switches to, even one it opened detached.
    if (action.do === 'restore' || action.do === 'switch') restored = action.id;
    outcome = { at, text: menuDoneWords(action.do, target, done.text), bad: false };
  } catch (error) {
    const words = thrownWords(error) ?? 'the engine dropped the call before pfm answered';
    outcome = { at: await $.clock.now(), text: words, bad: true };
    report($, doors, 'warning', 'menu-action-failed', `${PLUGIN}: the chat menu's ${action.do} failed: ${words}`, 'run', { error: words, action: action.do }, 'menu.ts');
    // A hide that failed gives the chat its row back as pfm lists it.
    if (action.do === 'hide' && state.open === open) state.hiddenHere.delete(action.id);
  }
  if (state.open !== open) return;
  if (action.do === 'hide') state.hiding = '';
  state.outcome = outcome;
  state.busy = '';
  state.acked = act.n;
  await state.listing;
  await list($, doors, state);
  if (restored !== '') state.hiddenHere.delete(restored);
  redraw($, doors);
}

/** Takes one action the drawing thread asked for: closes the menu, or starts pfm on it and names what runs. */
async function take($: EngineInterface, doors: DoorsState, state: MenuState, act: MenuAct): Promise<void> {
  state.taken = act.n;
  if (act.do === 'close') { state.acked = act.n; await close($, doors); return; }
  const target = state.keys.targets.get(act.key);
  const action = menuActionOf(act, target);
  if (action === undefined || target === undefined) {
    state.outcome = { at: await $.clock.now(), text: 'that chat left the list', bad: true };
    state.acked = act.n;
    return;
  }
  // A chat being hidden keeps its row where it stands from now on: an answer landing while pfm ends it may list it hidden or nowhere.
  const held = action.do === 'hide' ? menuHiddenHereOf(state.answer, action.id) : undefined;
  if (action.do === 'hide' && held !== undefined) { state.hiddenHere.set(action.id, held); state.hiding = action.id; }
  state.busy = menuBusyWords(action.do, target, action.do === 'new' ? action.engine : undefined);
  void run($, doors, state, act, action, target.name);
}

/**
 * Opens the menu for the person's run of `/pfm` or MENU_COMMAND: answers undefined once the pane is seated, else why it
 * stayed shut, `''` where the run may not open it; `ran` ends the log row of a pane the engine did not seat.
 */
async function openMenu($: EngineInterface, doors: DoorsState, state: MenuState, e: any, ran: string): Promise<string | undefined> {
  if (!menuOpens(e.command, e.args, e.origin?.kind ?? '', await $.session.surfaces())) return '';
  const hereId = await $.session.id();
  const switchedFrom = menuSwitchedFrom(await $.store.get(MENU_SWITCHES_KEY), hereId);
  if (state.answer === undefined) {
    try { state.answer = menuStoredAnswer(await $.store.get(MENU_ANSWER_KEY), await $.clock.now()); } catch (error) {
      report($, doors, 'info', 'menu-stored-refused', `${PLUGIN}: the chat menu's stored answer is unreadable (${said(error)}); its first open waits on pfm`, 'command.run', { error: said(error) }, 'menu.ts');
    }
  }
  const placed = await $.ui.open({ id: MENU_PANE, title: 'chats', focus: true, closeOnEscape: true, placement: 'full' });
  if (!placed.isPlaced) {
    report($, doors, 'info', 'menu-not-placed', `${PLUGIN}: the engine did not seat the chat menu (${placed.reason}); ${ran}`, 'command.run', { reason: placed.reason }, 'menu.ts');
    return placed.reason;
  }
  Object.assign(state, { open: state.open + 1, seat: 'full', hereId, switchedFrom, hiddenHere: new Map(), hiding: '', outcome: null, busy: '', acked: 0, taken: 0, wheel: 0, listed: 0 });
  void list($, doors, state).then(() => redraw($, doors));
  return undefined;
}

export function newMenuState(): MenuState {
  return { open: 0, seat: 'full', failure: '', hereId: '', switchedFrom: '', hiddenHere: new Map(), hiding: '', outcome: null, busy: '', acked: 0, taken: 0, wheel: 0, keys: new MenuKeys(), listed: 0, chats: false };
}

/** Registers MENU_COMMAND at the session's start; a refusal, as of the person's own `/chats`, leaves it and Enter alone. */
export async function registerMenuCommand($: EngineInterface, doors: DoorsState, state: MenuState): Promise<void> {
  try {
    await $.command.register({ name: MENU_COMMAND, description: MENU_COMMAND_DESCRIPTION, immediate: true });
    state.chats = true;
  } catch (error) {
    state.chats = false;
    report($, doors, 'info', 'menu-command-refused', `${PLUGIN}: Claude Code refused the /${MENU_COMMAND} command (${said(error)}); bare /pfm opens the chat menu once Claude is idle`, 'session.start', { error: said(error) }, 'menu.ts');
  }
}

/** Adds the menu's hooks; `/pfm`'s is added last, so a build that refuses one of the others leaves `/pfm` as it was. */
export function registerMenu(on: On, doors: DoorsState, state: MenuState): void {

  on('ui.render', { component: 'Pane', requestId: MENU_PANE }, async ($: EngineInterface, e: any) => {
    const { Box, Text, Client } = $.ui.resolve(e) as any;
    if (e.surface !== 'terminal') return Text({ dimColor: true, children: 'the chat menu draws in the terminal' });
    state.seat = e.props.placement;
    const height = Math.max(1, state.seat === 'full' ? (e.viewport?.rows ?? 24) - 1 : e.props.scroll?.bodyRows ?? 12);
    return Box({ flexDirection: 'column', flexGrow: 1, children: [Client({ key: `menu-${state.open}`, module: './menu-surface.ts', props: props(state), height, autoFocus: true })] });
  }).catch(($: EngineInterface, e: any, next: any) => {
    const cause = `${next.error.kind}: ${next.error.message ?? 'the engine gave no cause'}`;
    hookFailed($, doors, 'ui.render', next.error, `${PLUGIN}: drawing the chat menu failed (${cause}); Esc closes it and /pfm opens it again`, { kind: next.error.kind, error: next.error.message }, 'menu.ts', 'menu-draw-failed');
    return ($.ui.resolve(e) as any).Text({ color: 'error', children: `the chat menu failed to draw: ${cause}` });
  });

  on('ui.message', async ($: EngineInterface, e: any, next: any) => {
    if (e.requestId !== MENU_PANE) return next(e);
    const post = menuPostRead(e.data);
    if (post === undefined || post.open !== state.open) return {};
    if (post.act !== null && post.act.n > state.taken) await take($, doors, state, post.act);
    if (post.list) await list($, doors, state);
    return { props: props(state) };
  });

  on('ui.scroll', async ($: EngineInterface, e: any, next: any) => {
    if (e.requestId !== MENU_PANE) return next(e);
    if (e.origin?.kind !== 'person') return {};
    state.wheel += e.by;
    redraw($, doors);
    return {};
  });

  // The last good answer goes to the store as the menu closes, the person's Escape or the plugin's own close.
  on('ui.close', { id: MENU_PANE }, async ($: EngineInterface, e: any, next: any) => {
    if (state.answer !== undefined) {
      try { await $.store.set(MENU_ANSWER_KEY, menuStoreAnswer(state.answer)); } catch (error) {
        report($, doors, 'warning', 'menu-store-failed', `${PLUGIN}: the chat menu could not keep pfm's answer for the next session: ${said(error)}; its first open waits on pfm`, 'ui.close', { error: said(error) }, 'menu.ts');
      }
    }
    return next(e);
  });

  // A key hook has 50 ms, `$` calls included: one read of the draft before deciding, then at most the fill. Past them
  // the key has gone on, `/pfm` submitted, and a fill would leave `/chats` in the emptied box.
  on('ui.key', { component: 'Prompt', key: 'return' }, async ($: EngineInterface, e: any, next: any) => {
    if (!state.chats) return next(e);
    if (!menuRewrites(e.action, (await $.prompt.read()).text)) return next(e);
    if (next.signal?.aborted) {
      report($, doors, 'info', 'menu-key-late', `${PLUGIN}: reading the draft at Enter outlasted the key's wait; /pfm went on as typed`, 'ui.key', {}, 'menu.ts');
      return next(e);
    }
    await $.prompt.fill({ text: `/${MENU_COMMAND}`, mode: 'replace' });
    return next(e);
  }).catch(($: EngineInterface, e: any, next: any) => {
    report($, doors, 'warning', 'menu-key-failed', `${PLUGIN}: reading the draft at Enter failed (${next.error.kind}: ${next.error.message ?? 'the engine gave no cause'}); the key went on untouched`, 'ui.key', { kind: next.error.kind, error: next.error.message }, 'menu.ts');
    return next(e);
  });

  on('command.run', { command: MENU_COMMAND }, async ($: EngineInterface, e: any, next: any) => {
    if (!state.chats) return next(e);
    const shut = await openMenu($, doors, state, e, `/${MENU_COMMAND} said so`);
    return shut === undefined ? {} : { text: menuShutWords(shut) };
  }).catch(($: EngineInterface, e: any, next: any) => {
    const cause = `${next.error.kind}: ${next.error.message ?? 'the engine gave no cause'}`;
    report($, doors, 'warning', 'menu-open-failed', `${PLUGIN}: opening the chat menu failed (${cause}); /${MENU_COMMAND} said so`, 'command.run', { kind: next.error.kind, error: next.error.message }, 'menu.ts');
    return { text: menuShutWords(cause) };
  });

  on('command.run', { command: 'pfm' }, async ($: EngineInterface, e: any, next: any) => {
    return (await openMenu($, doors, state, e, '/pfm ran its command')) === undefined ? {} : next(e);
  }).catch(($: EngineInterface, e: any, next: any) => {
    report($, doors, 'warning', 'menu-open-failed', `${PLUGIN}: opening the chat menu failed (${next.error.kind}: ${next.error.message ?? 'the engine gave no cause'}); /pfm ran its command`, 'command.run', { kind: next.error.kind, error: next.error.message }, 'menu.ts');
    return next(e);
  });
}
