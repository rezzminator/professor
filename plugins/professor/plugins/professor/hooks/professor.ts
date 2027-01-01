import type { EngineInterface, HookFailure, Register } from 'claude-code';
import { autoUpdateRun, type AutoUpdateIo } from '../src/auto-update';
import { Door, DOOR_TIMEOUT_MS, doorArgv, DoorThrow, readDoorAnswer } from '../src/door';
import { drawRow, failureRow, layout, type Layout, type RowAgent } from '../src/row';
import { clean } from '../src/text';
import { hookFailed, message, newDoorsState, plog, PLUGIN, report, runDoor, said, show, type DoorsState } from './doors';
import { newMenuState, registerMenu, registerMenuCommand } from './menu';
import { registerRules, rulesCompact, rulesCompactFailed, rulesSubagentStart, rulesSubagentStartFailed, type RulesState } from './rules';
import { registerVisibility, visibilityAbovePrompt, visibilityActivity, visibilityAgentSpawn, visibilityAgentSpawnFailed, visibilityEnd, visibilityLearn, visibilityLearnFailed, visibilityPromptSubmit, visibilityStart, visibilityStartFailed, visibilityToolCall, visibilityToolCallFailed, type VisibilityState } from './visibility';
import { abortOnly, streamUntilAborted, untilAborted } from '../src/abort';
import { isolate, isolateStream } from '../src/hook-chain';
import { cacheAgentSpawn, cachePromptSubmit, cacheSessionCompact, cacheSessionEnd, cacheSessionStart, cacheState, cacheToolCall, cacheTurnComplete, cacheTurnStart, cacheTurnStep, registerCache } from './cache';
import { keepwarmPromptSubmit, keepwarmSessionCompact, keepwarmSessionEnd, keepwarmSessionStart, keepwarmState, keepwarmSubagentStop, keepwarmToolCall, keepwarmTurnComplete, keepwarmTurnStart, keepwarmTurnStep, registerKeepwarm } from './keepwarm';
import { keepwarmAbovePrompt, keepwarmLineFailed } from './keepwarm-look';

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
// worker.ts — a hooks worker Claude Code replaced, told from its plugin list at the next session.start.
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
    run: (argv, timeoutMs, stdin) => $.process.run(argv, stdin === undefined ? { timeoutMs } : { timeoutMs, stdin }),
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
  return { ...newDoorsState(), rows: new Map(), door: new Door(), quietTicks: 0, autoUpdating: false };
}

function partFailed($: EngineInterface, state: State, feature: string, event: string, error: unknown): void {
  plog($, state, 'warning', 'feature-hook-failed', `${PLUGIN}: ${feature} failed in ${event}: ${message(error)}`, 'professor.ts', { feature, event, error: message(error) });
}

// One dispatch, with TTL outermost and keep-warm inside. If a part fails
// before next, the remaining parts still run; if after, they are not replayed.
function cachePair<E, R, N extends ((event: E) => Promise<R>) & { signal: AbortSignal }>(
  $: EngineInterface, state: State, event: E, next: N, name: string, cacheActive: boolean, keepActive: boolean,
  ttl: (event: E, next: N) => Promise<R>, warm: (event: E, next: N) => Promise<R>, passAbort = false,
): Promise<R> {
  const afterTtl = Object.assign((passed: E): Promise<R> => keepActive
    ? isolate(passed, next, (inner) => untilAborted(() => warm(passed, inner), next.signal), (error) => partFailed($, state, 'keep-warm', name, error), passAbort)
    : next(passed), next);
  return cacheActive
    ? isolate(event, afterTtl, (inner) => untilAborted(() => ttl(event, inner), next.signal), (error) => partFailed($, state, 'cache control', name, error), passAbort)
    : afterTtl(event);
}

export const register: Register = (on, options = {}) => {
  const state = newState();
  // A build whose API refuses the menu's hooks keeps /pfm as it was; the cause is logged at the session's start.
  let menuRefused = '';
  const menu = newMenuState();
  try {
    registerMenu(on as never, state, menu);
  } catch (error) { menuRefused = message(error); }
  // Each feature registers its own hooks: a build refusing one keeps the others, the cause logged at the session's start.
  // What each feature sets once all its hooks registered; a refused one sets nothing.
  const started: { visibility?: VisibilityState; rules?: RulesState } = {};
  let visibilityRefused = '';
  try {
    registerVisibility(on as never, state, started);
  } catch (error) { visibilityRefused = message(error); }
  let rulesRefused = '';
  try {
    registerRules(on as never, state, started);
  } catch (error) { rulesRefused = message(error); }
  const { visibility, rules } = started;
  const cache = cacheState(options, state.log), keep = keepwarmState(options, state.log);
  let keepActive = true;
  let cacheRefused = '';
  const refuseCache = (error: unknown) => { cacheRefused ||= message(error); cache.active = false; };
  const refuseKeep = (error: unknown) => { cacheRefused ||= message(error); keepActive = false; };
  const registerShared = (add: () => void) => {
    try { add(); } catch (error) { refuseCache(error); refuseKeep(error); }
  };
  try { registerCache(on, cache); } catch (error) { refuseCache(error); }
  try { registerKeepwarm(on, keep, () => keepActive); } catch (error) { refuseKeep(error); }

  const thrown = (error: unknown): HookFailure => ({ kind: 'throw', message: message(error), budget: 0 });

  registerShared(() => {
    on('turn.start', ($, e, next) => cachePair($, state, e, next, 'turn.start', cache.active, keepActive,
      (passed, rest) => cacheTurnStart($, passed, rest, cache), (passed, rest) => keepwarmTurnStart($, passed, rest, keep)));
  });
  registerShared(() => {
    on('turn.step', async function* ($, e, next) {
      const afterTtl = Object.assign((passed: typeof e) => keepActive
        ? isolateStream(passed, next, (rest) => keepwarmTurnStep($, passed, rest, keep), (error) => partFailed($, state, 'keep-warm', 'turn.step', error))
        : next(passed), next) as typeof next;
      const steps = cache.active
        ? isolateStream(e, afterTtl, (rest) => cacheTurnStep($, e, rest, cache), (error) => partFailed($, state, 'cache control', 'turn.step', error))
        : afterTtl(e);
      return yield* streamUntilAborted(steps, next.signal);
    });
  });
  registerShared(() => {
    on('prompt.submit', ($, e, next) => {
      const core = visibility === undefined ? next : Object.assign((passed: typeof e) => isolate(passed, next,
        (rest) => visibilityPromptSubmit($, passed, rest, visibility), (error) => partFailed($, state, 'tool visibility', 'prompt.submit', error)), next);
      return cachePair($, state, e, core, 'prompt.submit', cache.active, keepActive, (passed, rest) => cachePromptSubmit($, passed, rest, cache),
        (passed, rest) => keepwarmPromptSubmit($, passed, rest, keep));
    });
  });
  registerShared(() => {
    on('turn.complete', ($, e, next) => {
      const core = visibility === undefined ? next : Object.assign((passed: typeof e) => isolate(passed, next,
        async (rest) => { await visibilityActivity($, visibility); return rest(passed); }, (error) => partFailed($, state, 'tool visibility', 'turn.complete', error)), next);
      return cachePair($, state, e, core, 'turn.complete', cache.active, keepActive, (passed, rest) => cacheTurnComplete($, passed, rest, cache),
        (passed, rest) => keepwarmTurnComplete($, passed, rest, keep));
    });
  });
  // The matcher keeps a plugin out of an empty conversation's compaction.
  registerShared(() => {
    on('session.compact', { messages: { role: ['user', 'assistant'] } }, ($, e, next) => {
      const core = rules === undefined ? next : Object.assign((passed: typeof e) => rulesCompact(passed, next, rules), next);
      return cachePair($, state, e, core, 'session.compact', cache.active, keepActive, (passed, rest) => cacheSessionCompact($, passed, rest, cache),
        (passed, rest) => keepwarmSessionCompact($, passed, rest, keep));
    }).catch(($, e, next) => rules === undefined ? next(e) : rulesCompactFailed($, e, next, rules));
  });
  try {
    on('agent.spawn', ($, e, next) => {
      const core = visibility === undefined ? next : Object.assign((passed: typeof e) => isolate(passed, next,
        (rest) => visibilityAgentSpawn($, passed, rest, visibility), (error) => visibilityAgentSpawnFailed($, passed, visibility, thrown(error))), next);
      return cache.active ? isolate(e, core, (rest) => untilAborted(() => cacheAgentSpawn($, e, rest, cache), next.signal),
        (error) => partFailed($, state, 'cache control', 'agent.spawn', error), true) : core(e);
    }).catch(($, e, next) => {
      if (visibility !== undefined) visibilityAgentSpawnFailed($, e, visibility, next.error);
      return next(e);
    });
  } catch (error) { refuseCache(error); }
  registerShared(() => {
    on('tool.call', ($, e, next) => {
      const core = visibility === undefined ? next : Object.assign((passed: typeof e) => isolate(passed, next,
        (rest) => visibilityToolCall($, passed, rest, visibility), (error) => visibilityToolCallFailed($, passed, visibility, thrown(error))), next);
      return cachePair($, state, e, core, 'tool.call', cache.active && e.tool === 'SendMessage', keepActive, (passed, rest) => cacheToolCall($, passed, rest, cache),
        (passed, rest) => keepwarmToolCall($, passed, rest, keep), true);
    }).catch(($, e, next) => {
      if (visibility !== undefined) visibilityToolCallFailed($, e, visibility, next.error);
      return next(e);
    });
  });
  try {
    on('ui.render', { component: 'AbovePrompt' }, ($, e, next) => {
      const afterVisibility = Object.assign((passed: typeof e) => keepActive ? isolate(passed, next,
        (rest) => untilAborted(() => keepwarmAbovePrompt($, passed, rest, keep), next.signal), (error) => keepwarmLineFailed($, keep, message(error))) : next(passed), next);
      return visibility === undefined ? afterVisibility(e) : isolate(e, afterVisibility,
        (rest) => visibilityAbovePrompt($, e, rest, visibility), (error) => partFailed($, state, 'tool visibility', 'ui.render', error));
    }).catch(($, e, next) => {
      if (keepActive) keepwarmLineFailed($, keep, next.error.message ?? next.error.kind);
      return next(e);
    });
  } catch (error) { refuseKeep(error); }

  let subagentStartRefused = '';
  // The engine takes one hook per plugin on an event without a matcher: this module registers the events the features
  // share (classic.SubagentStart, session.start, session.end), each feature's part in its own try. Here tool visibility
  // learns the agent's type, then the visible-to rules hand it its targeted rules.
  if (visibility !== undefined || rules !== undefined) {
    try {
      on('classic.SubagentStart', async ($, e, next) => {
        if (visibility !== undefined) visibilityLearn(visibility, e.agent_id, e.agent_type);
        return rules === undefined ? next(e) : rulesSubagentStart($, rules, e, next);
      }).catch(($, e, next) => {
        if (rules !== undefined) rulesSubagentStartFailed($, rules, e, next.error);
        else hookFailed($, state, 'classic.SubagentStart', next.error, `${PLUGIN}: classic.SubagentStart failed; agent ${e.agent_id} (${e.agent_type}) goes unlearned (${next.error.kind}: ${next.error.message ?? 'the engine gave no cause'})`, { kind: next.error.kind, error: next.error.message, agentId: e.agent_id }, 'professor.ts');
        return next(e);
      });
    } catch (error) {
      subagentStartRefused = message(error);
    }
  }

  // classic.SubagentStop, shared too: tool visibility learns the agent's type.
  let subagentStopRefused = '';
  let cacheStopRefused = false;
  try {
    on('classic.SubagentStop', async ($, e, next) => {
      if (visibility !== undefined) {
        try { visibilityLearn(visibility, e.agent_id, e.agent_type); }
        catch (error) { visibilityLearnFailed($, visibility, e.agent_id, e.agent_type, thrown(error)); }
      }
      if (keepActive) {
        try { keepwarmSubagentStop(e, keep); }
        catch (error) { partFailed($, state, 'keep-warm', 'classic.SubagentStop', error); }
      }
      return keepActive ? untilAborted(() => next(e), next.signal) : next(e);
    }).catch(($, e, next) => {
      if (visibility !== undefined) visibilityLearnFailed($, visibility, e.agent_id, e.agent_type, next.error);
      else hookFailed($, state, 'classic.SubagentStop', next.error, `${PLUGIN}: classic.SubagentStop failed; agent ${e.agent_id} (${e.agent_type}) goes unlearned (${next.error.kind}: ${next.error.message ?? 'the engine gave no cause'})`, { kind: next.error.kind, error: next.error.message, agentId: e.agent_id }, 'professor.ts');
      return next(e);
    });
  } catch (error) {
    if (keepActive) { cacheStopRefused = true; refuseKeep(error); }
    else subagentStopRefused = message(error);
  }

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
    hookFailed($, state, 'ui.render', next.error, `${PLUGIN}: drawing the row of agent ${e.props.id} failed (${cause}); the row shows the cause`, { kind: next.error.kind, error: next.error.message, agentId: e.props.id }, 'professor.ts');
    return next({ ...e, props: { ...e.props, body: failureRow(cause, e.props.label) } });
  });

  // The menu's command and tool visibility's reload tool register side by side; one that throws leaves the other's.
  on('session.start', async ($, e, next) => {
    if (menuRefused !== '') report($, state, 'info', 'menu-refused', `${PLUGIN}: this Claude Code build refused the chat menu's hooks (${menuRefused}); /pfm runs its command`, 'register', { error: menuRefused });
    if (cacheRefused !== '') {
      const off = cache.active ? 'keep-warm stays off' : keepActive ? 'cache control stays off' : 'cache control and keep-warm stay off';
      const visibilityLoss = cacheStopRefused && visibility !== undefined ? "; tool visibility learns no agent type from a sub-agent's stop" : '';
      report($, state, 'info', 'cache-refused', `${PLUGIN}: this Claude Code build refused the cache hooks (${cacheRefused}); ${off}${visibilityLoss}`, 'register', { error: cacheRefused });
    }
    if (visibilityRefused !== '') report($, state, 'info', 'visibility-refused', `${PLUGIN}: this Claude Code build refused tool visibility's hooks (${visibilityRefused}); every tool, skill and agent stays visible to every loop`, 'register', { error: visibilityRefused });
    if (rulesRefused !== '') report($, state, 'info', 'rules-refused', `${PLUGIN}: this Claude Code build refused the visible-to rules' hooks (${rulesRefused}); rules reach loops as Claude Code loads them`, 'register', { error: rulesRefused });
    if (subagentStopRefused !== '') report($, state, 'info', 'subagent-stop-refused', `${PLUGIN}: this Claude Code build refused the classic.SubagentStop hook (${subagentStopRefused}); tool visibility learns no agent type from a sub-agent's stop`, 'register', { error: subagentStopRefused });
    if (subagentStartRefused !== '') report($, state, 'info', 'subagent-start-refused', `${PLUGIN}: this Claude Code build refused the classic.SubagentStart hook (${subagentStartRefused}); a sub-agent starts without its targeted rules, and tool visibility learns no agent type from its start`, 'register', { error: subagentStartRefused });
    const core = Object.assign(async (passed: typeof e) => {
      await Promise.all([
        menuRefused === '' ? registerMenuCommand($, state, menu).catch((error) => partFailed($, state, 'chat menu', 'session.start', error)) : undefined,
        visibility === undefined ? undefined : visibilityStart($, visibility).catch((error) => visibilityStartFailed($, visibility, error)),
      ]);
      autoUpdateStart($, state);
      return next(passed);
    }, next);
    return cachePair($, state, e, core, 'session.start', cache.active, keepActive, (passed, rest) => cacheSessionStart($, passed, rest, cache),
      (passed, rest) => keepwarmSessionStart($, passed, rest, keep));
  });

  // Visibility's last rows may still reach the plugin log; then show the failure counts still pending.
  on('session.end', ($, e, next) => {
    const core = Object.assign(async (passed: typeof e) => {
      try {
        state.tick?.cancel();
        await untilAborted(async () => {
          await state.kills.lines;
          if (visibility !== undefined) await visibilityEnd($, visibility);
          await state.log.work;
        }, next.signal);
        for (const line of state.failures.drain()) show($, line);
      } catch (error) {
        try { abortOnly(error); } catch { partFailed($, state, 'session cleanup', 'session.end', error); }
      }
      return next(passed);
    }, next);
    return cachePair($, state, e, core, 'session.end', cache.active, keepActive, (passed, rest) => cacheSessionEnd($, passed, rest, cache),
      (passed, rest) => keepwarmSessionEnd($, passed, rest, keep), true);
  });
};
