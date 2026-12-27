import type { EngineInterface } from 'claude-code';
import type { WorkerNote } from '../contract';
import { failedPlugins, killedPlugin, killsBack, noteDue } from '../src/reload';
import { message, PLUGIN, report, type DoorsState } from './doors';

// A hooks worker Claude Code replaced, told afterwards with no hook of this plugin in flight at the kill. Claude Code
// starts the new worker with every plugin but the one it ended, lists that one as failed under its own named value
// `engine`/`plugins`, and raises session.start again in it. The note kept in `$.state` tells that start from a process's
// first: it outlives the worker, never the process. A /clear drops it, so the conversation's start writes it again.
// The note also holds how long its worker had run: `performance.now()` counts from the worker's start, in every copy of
// every plugin in it, so a reload that brings a new copy of this plugin into the same worker reads on, and a new worker
// reads from 0. That tells a kill during a reload, or of a plugin already listed as failed, from a reload's new copy.
// shortcut: such a kill in a worker's first seconds, before its first note is older than the next worker's start, is
// missed; until Claude Code gives a worker a name of its own.

/** Notes the plugins failed now, `reloading` while a reload runs; written only when due. A build that cannot say leaves the chat as it was. */
export async function workerNote($: EngineInterface, doors: DoorsState, reloading: () => boolean = () => false): Promise<void> {
  await noted($, doors, reloading);
}

/** At session.start: the plugin Claude Code ended the worker before this one over, undefined at any other start; notes the plugins failed now. */
export async function workerKilled($: EngineInterface, doors: DoorsState): Promise<string | undefined> {
  return noted($, doors, () => false);
}

/** Whether every plugin killed over `culprits` runs again, brought back by a reload that ran when its kill came. */
export async function workerRestored($: EngineInterface, culprits: readonly string[]): Promise<boolean> {
  if (culprits.length === 0) return false;
  // A list that cannot be read leaves the reload due.
  try { return killsBack(culprits, (await $.state.get({ plugin: 'engine', key: 'plugins' })).value); } catch { return false; }
}

// `reloading` is asked after the last read: a reload that began during the reads must not be noted over.
async function noted($: EngineInterface, doors: DoorsState, reloading: () => boolean): Promise<string | undefined> {
  try {
    const failed = failedPlugins((await $.state.get({ plugin: 'engine', key: 'plugins' })).value);
    if (failed === undefined) throw new Error('Claude Code gives no plugin list in this session');
    const { value: note } = await $.state.get({ plugin: 'professor', key: 'worker' });
    const now: WorkerNote = { failed, reloading: reloading(), age: performance.now() };
    if (noteDue(note, now)) await $.state.set({ plugin: 'professor', key: 'worker' }, now);
    return killedPlugin(note, failed, now.age);
  } catch (error) {
    report($, doors, 'debug', 'worker-record-unread', `${PLUGIN}: the plugins Claude Code lists could not be read or noted: ${message(error)}; a plugin it ends with no hook of this plugin in flight does not reload this chat`, 'noted', { error: message(error) }, 'worker.ts');
    return undefined;
  }
}
