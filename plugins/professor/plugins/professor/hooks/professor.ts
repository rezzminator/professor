import type { EngineInterface, Register } from 'claude-code';
import { autoUpdateRun, type AutoUpdateIo } from '../src/auto-update';
import { Door, DOOR_TIMEOUT_MS, doorArgv, DoorThrow, readDoorAnswer } from '../src/door';
import { drawRow, failureRow, layout, type Layout, type RowAgent } from '../src/row';
import { clean } from '../src/text';
import { message, plog, PLUGIN, report, runDoor, said, type DoorsState } from './doors';
import { newMenuState, registerMenu, registerMenuCommand } from './menu';

// Thin adapter: every decision lives in src/. One hook draws the body of each
// sub-agent's row. Drawing never waits on pfm: a row is drawn from the props
// the engine hands and from what pfm's door last answered, one door call per
// DOOR_EVERY_MS for every row of the list, running or not, whose answer
// redraws the rows. Only the
// list's first drawing waits, FIRST_ANSWER_MS at most, so it lands whole.
// While an agent runs the rows are redrawn each second, so their clocks count.
// A failure is logged with its context and drawn on the row, never an empty row.
// Bare `/pfm` opens the chat menu (menu.ts), its pfm calls through the same door.
// doors.ts — the plugin log and the pfm program lookup both hooks share.
// menu.ts — the chat menu's hooks; menu-surface.ts — its drawing thread.

/** How long the first drawing of a list waits for pfm's first answer, inside the 300 ms the engine holds a new row. */
const FIRST_ANSWER_MS = 250;
const TICK_MS = 1_000;
/** Ticks with no row asked for after which the redraw timer stops: the list is gone. */
const TICK_QUIET = 15;
type State = DoorsState & {
  /** Every agent that has a row, as its last props gave it. */
  rows: Map<string, RowAgent>;
  door: Door;
  /** The door call in flight. */
  asking?: Promise<void>;
  tick?: { cancel: () => void };
  quietTicks: number;
  /** The layout of the rows asked for in one burst, so every row of it is drawn to the same columns. */
  frame?: { key: string; layout: Layout };
  /** True while a session start's marketplace auto-update is running: a start meanwhile begins none. */
  autoUpdating: boolean;
};

// Starts the one door call for the whole list when one is due, for every agent of `ids`, running or not, each with the
// model its last props name; its answer, or its failure, redraws every row.
function ask($: EngineInterface, state: State, now: number, ids: readonly string[]): void {
  if (!state.door.begin(now)) return;
  state.asking = (async () => {
    try {
      const info = await $.session.info();
      state.sessionCwd = await $.session.cwd();
      const failed = state.door.state.state === 'failed';
      const asks = ids.map((id) => {
        const agent = state.rows.get(id);
        return { id, model: clean(agent?.lastRequest?.model ?? agent?.model ?? '') };
      });
      state.door.land(readDoorAnswer(await runDoor($, state, (program) => doorArgv(info.transcriptPath, asks, program))));
      if (failed) { state.reported.clear(); plog($, state, 'info', 'door-answers', `${PLUGIN}: pfm answers again; the rows carry its facts`, 'ask'); }
    } catch (error) {
      const { kind, cause } = error instanceof DoorThrow ? error.thrown : { kind: 'failed' as const, cause: said(error) };
      // A call its hook dispatch abandoned failed at nothing: the next drawing asks again.
      if (kind === 'dropped') { state.door.drop(); return; }
      state.door.fail(cause);
      // A slow pfm is a loaded host's, not a fault: the rows name it, the log keeps an info row, the screen nothing.
      if (kind === 'slow') report($, state, 'info', 'door-slow', `${PLUGIN}: pfm gave no agent facts within ${DOOR_TIMEOUT_MS / 1000} s, as on a loaded host; the rows show the engine's own fields until it answers`, 'ask', { error: cause });
      else report($, state, 'warning', 'door-failed', `${PLUGIN}: pfm's agent facts failed: ${cause}; the rows show the engine's own fields and the cause${kind === 'missing' ? '; install pfm: /pfm:update links it at ~/.local/bin/pfm' : ''}`, 'ask', { error: cause });
    }
    state.frame = undefined;
    try { $.ui.invalidate('ui.render'); } catch (error) {
      report($, state, 'warning', 'redraw-refused', `${PLUGIN}: the engine refused the redraw after pfm's answer: ${message(error)}; the rows show it at their next drawing`, 'ask', { error: message(error) });
    }
  })();
}

// Redraws the rows each second while an agent runs, so elapsed time and the cache countdown count; stops once no row is asked for.
function tick($: EngineInterface, state: State): void {
  state.quietTicks = 0;
  if (state.tick) return;
  state.tick = $.clock.every(TICK_MS, () => {
    state.quietTicks += 1;
    if (state.quietTicks > TICK_QUIET) { state.tick?.cancel(); state.tick = undefined; return; }
    for (const agent of state.rows.values()) {
      if (agent.status === 'running' || agent.status === 'waiting') { $.ui.invalidate('ui.render'); return; }
    }
  });
}

// The first drawing of a list waits for pfm's first answer, a moment at most; a wait cut short draws what there is.
async function firstAnswer($: EngineInterface, asking: Promise<void>, signal: AbortSignal): Promise<void> {
  await Promise.race([asking, $.clock.sleep(FIRST_ANSWER_MS, { signal }).catch(() => undefined)]);
}

/** Keeps `agent`'s props and drops every agent the list no longer holds. */
function remember(state: State, agent: RowAgent, rowIds: readonly string[]): void {
  state.rows.set(agent.id, agent);
  const held = new Set([...rowIds, agent.id]);
  for (const id of state.rows.keys()) { if (!held.has(id)) state.rows.delete(id); }
  state.door.keep(held);
}

/** The ids of the list in the engine's order, `agent`'s among them. */
function listIds(agent: RowAgent, rowIds: readonly string[]): readonly string[] {
  return rowIds.includes(agent.id) ? rowIds : [...rowIds, agent.id];
}

/** The list in the engine's order: `agent` as its props stand, every other agent as its last props gave it. */
function listed(state: State, agent: RowAgent, rowIds: readonly string[]): RowAgent[] {
  return listIds(agent, rowIds).flatMap((id) => (id === agent.id ? agent : state.rows.get(id) ?? []));
}

function body(state: State, agents: readonly RowAgent[], id: string, columns: number | undefined, now: number): string {
  const scene = { agents, pfm: state.door, now, columns, sessionCwd: state.sessionCwd };
  // One layout per burst of asks (the engine asks every row within a moment), so no row moves its columns alone.
  const key = `${Math.floor(now / 250)} ${columns} ${agents.map((agent) => agent.id).join(' ')}`;
  if (state.frame?.key !== key) state.frame = { key, layout: layout(scene) };
  return drawRow(scene, id, state.frame.layout);
}

// The marketplace auto-update's engine, built here so no `$` crosses an import; $.env.get takes only a literal name.
function autoUpdateIo($: EngineInterface): AutoUpdateIo {
  return {
    env: { xdgStateHome: () => $.env.get('XDG_STATE_HOME'), home: () => $.env.get('HOME'), configDir: () => $.env.get('CLAUDE_CONFIG_DIR'), disableAutoupdater: () => $.env.get('DISABLE_AUTOUPDATER') },
    exists: (path) => $.fs.exists(path),
    read: (path) => $.fs.read(path),
    run: (argv, timeoutMs) => $.process.run(argv, { timeoutMs }),
  };
}

// Claude Code's auto-update for the marketplace this plugin came from, once per config directory (its stamp file):
// started and never awaited, so it delays and fails no hook; each marketplace turned on is one info row, each
// failure one error row, and the next session start tries again.
function autoUpdateStart($: EngineInterface, state: State): void {
  if (state.autoUpdating) return;
  state.autoUpdating = true;
  autoUpdateRun(autoUpdateIo($)).then((result) => {
    for (const marketplace of result.enabled) plog($, state, 'info', 'marketplace-auto-update-enabled', `${PLUGIN}: Claude Code's auto-update is on for marketplace ${marketplace}`, 'autoUpdateStart', { marketplace, forced: result.forced });
    for (const failure of result.failures) plog($, state, 'error', 'marketplace-auto-update-failed', `${PLUGIN}: turning on the marketplace auto-update failed: ${failure.error}; it is tried again at the next session start`, 'autoUpdateStart', { ...failure });
  }, (error) => {
    plog($, state, 'error', 'marketplace-auto-update-failed', `${PLUGIN}: turning on the marketplace auto-update failed: ${message(error)}; it is tried again at the next session start`, 'autoUpdateStart', { error: message(error), path: '' });
  }).finally(() => { state.autoUpdating = false; });
}

function newState(): State {
  return { rows: new Map(), door: new Door(), quietTicks: 0, reported: new Set(), log: { work: Promise.resolve(), held: [], failing: false }, autoUpdating: false };
}

export const register: Register = (on) => {
  const state = newState();
  // A build whose API refuses the menu's hooks keeps /pfm as it was; the cause is logged at the session's start.
  let menuRefused = '';
  const menu = newMenuState();
  try {
    registerMenu(on as never, state, menu);
  } catch (error) { menuRefused = message(error); }

  on('ui.render', { component: 'AgentRow' }, async ($, e, next) => {
    const now = await $.clock.now();
    remember(state, e.props, e.props.rowIds);
    ask($, state, now, listIds(e.props, e.props.rowIds));
    tick($, state);
    if (state.door.state.state === 'waiting' && state.asking) await firstAnswer($, state.asking, next.signal);
    // The list is read after the wait: by then every row of a first burst has given its props, so all are laid out together.
    return next({ ...e, props: { ...e.props, body: body(state, listed(state, e.props, e.props.rowIds), e.props.id, e.props.columns, now) } });
  }).catch(($, e, next) => {
    const cause = `${next.error.kind}: ${next.error.message ?? 'the engine gave no cause'}`;
    report($, state, 'error', 'hook-threw', `${PLUGIN}: drawing the row of agent ${e.props.id} failed (${cause}); the row shows the cause`, 'ui.render', { kind: next.error.kind, error: next.error.message, agentId: e.props.id });
    return next({ ...e, props: { ...e.props, body: failureRow(cause, e.props.label) } });
  });

  on('session.start', async ($, e, next) => {
    if (menuRefused !== '') report($, state, 'info', 'menu-refused', `${PLUGIN}: this Claude Code build refused the chat menu's hooks (${menuRefused}); /pfm runs its command`, 'register', { error: menuRefused });
    else await registerMenuCommand($, state, menu);
    autoUpdateStart($, state);
    return next(e);
  });

  on('session.end', async ($, e, next) => {
    state.tick?.cancel();
    await state.log.work;
    return next(e);
  });
};
