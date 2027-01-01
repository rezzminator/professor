import type { EngineInterface } from 'claude-code';
import { levelRow, type PluginLogLevel } from '../src/plugin-log';
import { VERSION } from '../src/version';
import { flushLogQueue, logQueue, PLUGIN } from './doors';
import type { State } from './keepwarm';

/** An error is shown on screen too; a warning or info row never is. */
export function plog($: EngineInterface, s: State, level: PluginLogLevel, event: string, msg: string, where: string, detail: Record<string, unknown> = {}, show = level === 'error') {
  if (show) $.ui.toast(`keep-warm · ${msg}`);
  void flushLog($, s, levelRow({ plugin: PLUGIN, version: VERSION, level, event: event.toLowerCase(), msg, where, ...(s.id ? { session: s.id } : {}), detail }, Date.now()));
}

export function keepwarmLogLine(line: string): string {
  return line.replace(/^professor: /, 'keep-warm: ');
}

/** Writes the queued rows off the hook's path; only session end awaits it, bounded. */
export async function flushLog($: EngineInterface, s: State, row?: string) {
  if (row === undefined && s.log.queue === undefined) return;
  try {
    const queue = await logQueue($, s.log);
    if (row !== undefined) queue.add(row);
    await flushLogQueue($, s.log, queue, (line) => $.ui.toast(keepwarmLogLine(line)));
  } catch (error) { $.ui.toast(`keep-warm · logging failed (${String(error)})`); }
}
