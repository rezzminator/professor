import type { EngineInterface } from 'claude-code';
import type { WorkerNote } from '../contract';
import { failedPlugins, killedPlugins } from '../src/reload';
import { message, PLUGIN, report, type DoorsState } from './doors';

// A hooks worker Claude Code replaced, told afterwards with no hook of this plugin in flight at the kill. Claude Code
// starts the new worker with every plugin but the one it ended, lists that one as failed under its own named value
// `engine`/`plugins`, and raises session.start again in it. The note kept in `$.state` tells that start from a process's
// first: it outlives the worker, never the process. A /clear drops it, so the reload watch writes it again.

/** Notes the plugins failed now, `reloading` while a reload runs; written only when it changed. A build that cannot say leaves the chat as it was. */
export async function workerNote($: EngineInterface, doors: DoorsState, reloading: () => boolean = () => false): Promise<void> {
  await noted($, doors, reloading);
}

/** At session.start: the plugins Claude Code ended with the worker before this one, none at any other start; notes the plugins failed now. */
export async function workerKilled($: EngineInterface, doors: DoorsState): Promise<string[]> {
  return noted($, doors, () => false);
}

// `reloading` is asked after the last read: a reload that began during the reads must not be noted over.
async function noted($: EngineInterface, doors: DoorsState, reloading: () => boolean): Promise<string[]> {
  try {
    const failed = failedPlugins((await $.state.get({ plugin: 'engine', key: 'plugins' })).value);
    if (failed === undefined) throw new Error('Claude Code gives no plugin list in this session');
    const { value: note } = await $.state.get({ plugin: 'professor', key: 'worker' });
    const now: WorkerNote = { failed, reloading: reloading() };
    if (JSON.stringify(note) !== JSON.stringify(now)) await $.state.set({ plugin: 'professor', key: 'worker' }, now);
    return killedPlugins(note, failed);
  } catch (error) {
    report($, doors, 'debug', 'worker-record-unread', `${PLUGIN}: the plugins Claude Code lists could not be read or noted: ${message(error)}; a plugin it ends with no hook of this plugin in flight does not reload this chat`, 'noted', { error: message(error) }, 'worker.ts');
    return [];
  }
}
