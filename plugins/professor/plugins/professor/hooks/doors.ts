import type { EngineInterface } from 'claude-code';
import { DOOR_TIMEOUT_MS, doorPrograms, doorThrown, DoorThrow, type DoorResult } from '../src/door';
import { levelRow, PLUGIN_LOG_HOLD_ROWS, PluginLogQueue, pluginLogDir, type PluginLogIo, type PluginLogLevel } from '../src/plugin-log';

// The hooks' doors to the engine: the plugin log (one row per distinct problem, errors on screen too) and pfm (by the
// program that last ran, else by PATH and then where `pfm install` links it). Shared by the agent rows (professor.ts)
// and the chat menu (menu.ts); a function here takes `$` from the hook that calls it.

export const PLUGIN = 'professor';

/** What the doors keep for the module's life: the pfm program that last ran, the session's directory, the problems logged, the log's queue. */
export type DoorsState = { pfm?: string; sessionCwd?: string; reported: Set<string>; log: LogState };

/** How long one plugin log append may run. */
const PLUGIN_LOG_TIMEOUT_MS = 5_000;

/** `held`: rows built while no queue could be made, written by the first that can, oldest first. */
export type LogState = { work: Promise<void>; queue?: PluginLogQueue; session?: Promise<string | undefined>; held: string[]; failing: boolean };

export function message(error: unknown): string {
  return typeof error === 'object' && error !== null && 'message' in error && typeof error.message === 'string' ? error.message : String(error);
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
  const at = Date.now();
  const log = state.log;
  log.work = log.work.then(async () => {
    log.session ??= $.session.id().catch(() => undefined);
    log.held.push(levelRow({ plugin: PLUGIN, level, event, msg, where: `hooks/${file}#${hook}`, session: await log.session, detail }, at));
    // shortcut: past the hold the oldest held row goes uncounted; count it if a queue ever stays unmakeable for long.
    if (log.held.length > PLUGIN_LOG_HOLD_ROWS) log.held.shift();
    log.queue ??= new PluginLogQueue(pluginLogDir(await $.env.get('PLUGIN_LOG_DIR'), await $.env.get('HOME'), PLUGIN), PLUGIN);
    for (const row of log.held.splice(0)) log.queue.add(row);
    const result = await log.queue.flush(logIo($));
    if (result.screen !== undefined) show($, result.screen);
    log.failing = false;
  }).catch((error) => {
    const held = log.held.length;
    if (!log.failing) show($, held > 0 ? `plugin log unavailable: ${message(error)}; ${held} ${held === 1 ? 'row is' : 'rows are'} held for the next write` : `plugin log unavailable: ${message(error)}; the ${event} row is lost`);
    log.failing = true;
  });
}

// The plugin log's host doors; the writer runs from pluginLogCwd() (`/`), so a removed session directory never fails the spawn.
export function logIo($: EngineInterface): PluginLogIo {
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
  for (const [at, program] of programs.entries()) {
    try {
      const result = await $.process.run(argv(program), { timeoutMs });
      state.pfm = program;
      return result;
    } catch (error) {
      const thrown = doorThrown(said(error), programs, timeoutMs);
      // A spawn from a removed working directory fails ENOENT too: that is no missing pfm.
      if (thrown.kind === 'missing' && state.sessionCwd !== undefined && await $.fs.stat(state.sessionCwd).then(() => false, (gone) => /\bENOENT\b/.test(message(gone)))) {
        throw new DoorThrow({ kind: 'failed', cause: `the session directory ${state.sessionCwd} is gone` });
      }
      if (thrown.kind === 'missing') state.pfm = undefined;
      if (thrown.kind !== 'missing' || at + 1 === programs.length) throw new DoorThrow(thrown);
    }
  }
  throw new Error('no pfm program to run');
}
