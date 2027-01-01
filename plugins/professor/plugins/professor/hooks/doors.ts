import type { EngineInterface } from 'claude-code';
import { DOOR_TIMEOUT_MS, doorPrograms, doorThrown, DoorThrow, type DoorResult } from '../src/door';
import { FAILURE_WINDOW_MS, FailureScreen, message, culpritOf, runawayCulprit, type FailureCause, type KillCause, type KillOutcome } from '../src/failure-screen';
import { killNames, reloadAskKey, reloadKillKey, reloadKillRepeated, RELOAD_KILL_SAME_MS, RELOAD_KILL_WINDOW_MS } from '../src/reload';
import { VERSION } from '../src/version';
import { levelRow, PLUGIN_LOG_HOLD_ROWS, PluginLogQueue, pluginLogDir, type FlushResult, type PluginLogIo, type PluginLogLevel } from '../src/plugin-log';

// The hooks' doors to the engine: the plugin log (one row per distinct problem, errors on screen too) and pfm (by the
// program that last ran, else by PATH and then where `pfm install` links it), and the one failure screen every feature's
// hook failures go through. Shared by the agent rows (professor.ts), the chat menu (menu.ts), tool visibility
// (visibility.ts) and rule delivery (rules.ts); a function here takes `$` from the hook that calls it.

export const PLUGIN = 'professor';

/** What the doors keep for the module's life: the pfm program that last ran, the session's directory, the problems
 * logged, the log's queue, what failures have put on the screen, and the automatic reload after a kill. */
export type DoorsState = { pfm?: string; sessionCwd?: string; reported: Set<string>; log: LogState; failures: FailureScreen; kills: Kills };

/** `ask`: asks for this chat's own reload, set once the feature that reloads registered. `lines`: the kill lines waiting
 * on their answer, in order. `answers`: each culprit's, shared by the hooks reporting one kill; `pending`: its reload is
 * asked for and not yet run. */
export type Kills = { ask?: () => void; lines: Promise<void>; answers: Map<string, { at: number; outcome: Promise<KillOutcome>; pending: boolean }> };

/** One plugin log write's bound: past the writer's lock wait (about 10 s), so a contended write waits the holder out
 * rather than being cut short inside its append, which would write its rows twice. */
const PLUGIN_LOG_TIMEOUT_MS = 15_000;

/** The plugin's one queue. `held`: door rows built while no queue could be made, written oldest first. */
export type LogState = {
  work: Promise<void>;
  queue?: Promise<PluginLogQueue>;
  session?: Promise<string | undefined>;
  held: string[];
  failing: boolean;
  // undefined leaves the status alone; null clears it.
  onFlush?: (result: FlushResult, enabled: boolean) => string | null | undefined;
};

export { message };

export function newDoorsState(): DoorsState {
  return { reported: new Set(), log: { work: Promise.resolve(), held: [], failing: false }, failures: new FailureScreen(PLUGIN), kills: { lines: Promise.resolve(), answers: new Map() } };
}

// Claude Code puts the plugin's name before each line itself.
export function show($: EngineInterface, text: string): void {
  try { $.ui.log(text.startsWith(`${PLUGIN}: `) ? text.slice(PLUGIN.length + 2) : text); } catch {
    // No other screen door exists when ui.log itself is unavailable.
  }
}

// Error rows show on screen too; every row goes to the plugin log, written in order behind the ones before it.
export function plog($: EngineInterface, state: DoorsState, level: PluginLogLevel, event: string, msg: string, hook: string, detail?: Record<string, unknown>, file = 'professor.ts'): void {
  if (level === 'error') show($, msg);
  logWrite($, state, level, event, msg, hook, detail, file);
}

// A row to the plugin log alone, written in order behind the ones before it.
export function logWrite($: EngineInterface, state: DoorsState, level: PluginLogLevel, event: string, msg: string, hook: string, detail?: Record<string, unknown>, file = 'professor.ts'): void {
  const at = Date.now();
  const log = state.log;
  log.work = log.work.then(async () => {
    log.session ??= $.session.id().catch(() => undefined);
    log.held.push(levelRow({ plugin: PLUGIN, version: VERSION, level, event, msg, where: `hooks/${file}#${hook}`, session: await log.session, detail }, at));
    // shortcut: past the hold the oldest held row goes uncounted; count it if a queue ever stays unmakeable for long.
    if (log.held.length > PLUGIN_LOG_HOLD_ROWS) log.held.shift();
    const queue = await logQueue($, log);
    for (const row of log.held.splice(0)) queue.add(row);
    await flushLogQueue($, log, queue);
    log.failing = false;
  }).catch((error) => {
    const held = log.held.length;
    if (!log.failing) show($, held > 0 ? `plugin log unavailable: ${message(error)}; ${held} ${held === 1 ? 'row is' : 'rows are'} held for the next write` : `plugin log unavailable: ${message(error)}; the ${event} row is lost`);
    log.failing = true;
  });
}

// Share initialization too: features starting together never open competing queues.
export function logQueue($: EngineInterface, log: LogState): Promise<PluginLogQueue> {
  return log.queue ??= (async () => {
    return new PluginLogQueue(pluginLogDir(await $.env.get('PLUGIN_LOG_DIR'), await $.env.get('HOME'), PLUGIN), PLUGIN, VERSION);
  })().catch((error: unknown) => { log.queue = undefined; throw error; });
}

// Announce through the caller's existing screen door; keep-warm sees loss and recovery even when another caller wrote.
export async function flushLogQueue($: EngineInterface, log: LogState, queue: PluginLogQueue, announce?: (line: string) => void): Promise<void> {
  const result = await queue.flush(logIo($));
  const status = log.onFlush?.(result, queue.enabled);
  if (result.screen !== undefined) {
    if (announce === undefined) show($, result.screen); else announce(result.screen);
  }
  if (status !== undefined) {
    try { $.ui.status(status ?? undefined); } catch { /* The warning is still in /keepwarm status. */ }
  }
}

// The plugin log's host doors; the writer runs from pluginLogCwd() (`/`), so a removed session directory never fails the spawn.
function logIo($: EngineInterface): PluginLogIo {
  return {
    run: async (argv, cwd) => {
      try { return await $.process.run(argv, cwd === undefined ? { timeoutMs: PLUGIN_LOG_TIMEOUT_MS } : { cwd, timeoutMs: PLUGIN_LOG_TIMEOUT_MS }); }
      catch (error) { throw new Error(`$.process.run failed: ${message(error)}`); }
    },
    read: (path) => $.fs.read(path),
    stat: (path) => $.fs.stat(path),
  };
}

// One row per distinct problem per module life: a door that stays shut would repeat it every call.
export function report($: EngineInterface, state: DoorsState, level: PluginLogLevel, event: string, msg: string, hook: string, detail?: Record<string, unknown>, file = 'professor.ts'): void {
  const key = `${event}\n${msg}`;
  if (state.reported.has(key)) return;
  state.reported.add(key);
  plog($, state, level, event, msg, hook, detail, file);
}

/** The engine's words for `error`, the plugin's name it puts first cut. */
export function said(error: unknown): string {
  const text = message(error);
  return text.startsWith(`${PLUGIN}: `) ? text.slice(PLUGIN.length + 2) : text;
}

// Runs the door command by the program that last ran, else by PATH and then where `pfm install` links pfm: a hook's PATH
// can lack that folder. A program found is tried first next time; one that vanishes is forgotten and the others tried.
export async function runDoor($: EngineInterface, state: DoorsState, argv: (program: string) => string[], timeoutMs = DOOR_TIMEOUT_MS): Promise<DoorResult> {
  const programs = [...new Set([...(state.pfm === undefined ? [] : [state.pfm]), ...doorPrograms(await $.env.get('HOME'))])];
  const cwd = await doorCwd($, state);
  for (const [at, program] of programs.entries()) {
    try {
      const result = await $.process.run(argv(program), cwd === undefined ? { timeoutMs } : { timeoutMs, cwd });
      state.pfm = program;
      return result;
    } catch (error) {
      const thrown = doorThrown(said(error), programs, timeoutMs);
      if (thrown.kind === 'missing') state.pfm = undefined;
      if (thrown.kind !== 'missing' || at + 1 === programs.length) throw new DoorThrow(thrown);
    }
  }
  throw new Error('no pfm program to run');
}

// pfm reads its working directory (`pfm ls --menu` leads with that project's chats), so a door runs in the session's;
// one that is gone (a removed worktree) or cannot be told fails every spawn ENOENT, so the door runs from `/`.
async function doorCwd($: EngineInterface, state: DoorsState): Promise<'/' | undefined> {
  try {
    await $.fs.stat(state.sessionCwd ?? await $.session.cwd());
    return undefined;
  } catch {
    return '/';
  }
}

// A failure onto the screen: a failed hook's, its row already written, or a kill known from the plugin list, which has
// none. A hooks worker a runaway ended first asks for this chat's reload, and its line waits to say what became of that.
export function failureShown($: EngineInterface, state: DoorsState, cause: FailureCause | KillCause | string, line: string, hook: string, file: string): void {
  const culprit = culpritOf(cause)?.plugin;
  const ask = state.kills.ask;
  if (culprit === undefined || ask === undefined) { failureSaid($, state, cause, line, hook, file); return; }
  const revived = reviveAfterKill($, state, culprit, ask, hook, file);
  state.kills.lines = state.kills.lines
    .then(async () => failureSaid($, state, cause, line, hook, file, await revived))
    .catch((error) => show($, `${PLUGIN}: the reload after ${culprit} was ended failed: ${message(error)}; type /reload-plugins`));
}

// The answer to one hook's report of a kill: the first report decides, the others of that kill share its answer.
function reviveAfterKill($: EngineInterface, state: DoorsState, culprit: string, ask: () => void, hook: string, file: string): Promise<KillOutcome> {
  const now = Date.now();
  const held = state.kills.answers.get(culprit);
  if (held !== undefined && (held.pending || now - held.at < RELOAD_KILL_SAME_MS)) return held.outcome;
  const outcome = decideKill($, state, culprit, ask, hook, file);
  state.kills.answers.set(culprit, { at: now, outcome, pending: false });
  return outcome;
}

// Asks for this chat's own reload, unless one was made for this culprit too short a time ago. The record is read from
// the store: the reload, and a replaced hooks worker, lose this module's memory. With no record to read there is no
// bound, so nothing is reloaded.
async function decideKill($: EngineInterface, state: DoorsState, culprit: string, ask: () => void, hook: string, file: string): Promise<KillOutcome> {
  let session: string;
  try {
    session = await $.session.id();
    let repeated = false;
    for (const name of killNames(culprit)) repeated ||= reloadKillRepeated(await $.store.get(reloadKillKey(session, name)), Date.now());
    if (repeated) {
      logWrite($, state, 'warning', 'reload-kill-refused', `${PLUGIN}: ${culprit} was killed again within ${RELOAD_KILL_WINDOW_MS / 60_000} minutes of the automatic reload; no second one`, hook, { culprit }, file);
      return 'again';
    }
  } catch (error) {
    logWrite($, state, 'warning', 'reload-kill-unread', `${PLUGIN}: whether this chat already reloaded for ${culprit} could not be read: ${message(error)}; it does not reload by itself`, hook, { culprit, error: message(error) }, file);
    return 'unread';
  }
  const asked = Date.now();
  killPending(state, culprit);
  ask();
  // Kept in the store too: a worker replaced before the reload has nothing else to learn it from.
  try { await $.store.set(reloadAskKey(session, culprit), asked); }
  catch (error) { logWrite($, state, 'debug', 'reload-ask-unkept', `${PLUGIN}: the reload asked for over ${culprit} was not kept in the store: ${message(error)}; a replaced hooks worker would not know of it`, hook, { culprit, error: message(error) }, file); }
  logWrite($, state, 'info', 'reload-asked', `${PLUGIN}: a plugin reload of this chat was asked for: Claude Code ended its hooks worker over ${culprit}`, hook, { scope: 'self', culprit }, file);
  return 'reloads';
}

/** A hooks worker replaced over `culprit`, read off Claude Code's plugin list: reported as a hook in flight reports one,
 * unless one did, or its reload is already asked for, over any plugin it may have been. */
export function killFound($: EngineInterface, state: DoorsState, culprit: string, hook: string, file: string): void {
  if (![culprit, ...killNames(culprit)].some((name) => state.kills.answers.has(name))) failureShown($, state, { culprit }, '', hook, file);
}

/** Marks a culprit's reload as asked for and not yet run. */
export function killPending(state: DoorsState, culprit: string): void {
  const answer = state.kills.answers.get(culprit);
  state.kills.answers.set(culprit, { at: answer?.at ?? Date.now(), outcome: answer?.outcome ?? Promise.resolve('reloads'), pending: true });
}

/** The culprits whose reload is asked for and not yet run. */
export function killsPending(state: DoorsState): string[] {
  return [...state.kills.answers].flatMap(([culprit, answer]) => (answer.pending ? [culprit] : []));
}

// What failure-screen.ts says for it: its lines on screen, a warning row for a hooks worker another plugin ended, and a
// timer closing the window it opens, which shows the window's count line.
function failureSaid($: EngineInterface, state: DoorsState, cause: FailureCause | KillCause | string, line: string, hook: string, file: string, outcome?: KillOutcome): void {
  const said = state.failures.offer(cause, line, Date.now(), outcome);
  for (const text of said.show) show($, text);
  if (said.warning !== undefined) logWrite($, state, 'warning', 'hooks-worker-ended', said.warning.msg, hook, { culprit: said.warning.culprit, ...(typeof cause === 'string' || 'culprit' in cause ? {} : { error: cause.message }) }, file);
  const openedAt = said.opened;
  if (openedAt === undefined) return;
  try {
    $.clock.after(FAILURE_WINDOW_MS, () => {
      const count = state.failures.close(cause, openedAt);
      if (count !== undefined) show($, count);
    });
  } catch (error) {
    // The next failure of this cause past the window, or the session's end, shows the count instead.
    logWrite($, state, 'debug', 'failure-timer-refused', `${PLUGIN}: the timer closing a failure window was refused: ${message(error)}; the next failure of its cause shows its count`, hook, { error: message(error) }, file);
  }
}

/** The error row's event for a hook's failure: `hook-cut-by-runaway` when another plugin's runaway ended the shared hooks
 * worker, which is no fault of this plugin's (the doctor reads it as a warning); else `event`. */
export function hookFailureEvent(failure: FailureCause, event = 'hook-threw'): string {
  const culprit = runawayCulprit(failure);
  return culprit !== undefined && culprit.plugin !== PLUGIN ? 'hook-cut-by-runaway' : event;
}

// A hook's failure: an error row for each one, and on screen what failure-screen.ts says for its cause.
export function hookFailed($: EngineInterface, state: DoorsState, hook: string, failure: FailureCause, line: string, detail: Record<string, unknown>, file: string, event = 'hook-threw'): void {
  logWrite($, state, 'error', hookFailureEvent(failure, event), line, hook, detail, file);
  failureShown($, state, failure, line, hook, file);
}
