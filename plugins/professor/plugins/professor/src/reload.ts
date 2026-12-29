// The reload signal: one chat asks, and every open chat that runs this plugin
// reloads its own plugins. The signal is one small file all of a user's chats
// watch; a chat is due when the signal is newer than its last plugin load. A
// chat also reloads itself alone when Claude Code ends its hooks worker over a
// plugin, once per kill and not twice within RELOAD_KILL_WINDOW_MS.

import type { WorkerNote } from '../contract';

/** How often a chat looks at the signal file. */
export const RELOAD_POLL_MS = 5000;

/** A chat whose last activity is this old or older is not reloaded on a signal until its next message. */
export const RELOAD_ACTIVE_MS = 5 * 60 * 60 * 1000;
/** The line drawn above the prompt box while an idle chat holds a signal. */
export const RELOAD_WAITING_LINE = 'new plugin files are ready: this chat reloads them after its next message, or type /reload-plugins now';

/** A stored activity this old or older belongs to a chat long gone, and is dropped. */
export const RELOAD_FORGET_MS = 30 * 24 * 60 * 60 * 1000;

/** Whether a stored activity record `value` is RELOAD_FORGET_MS or more before `now`; anything but a finite number is kept. */
export function reloadRecordForgotten(value: unknown, now: number): boolean {
  return typeof value === 'number' && Number.isFinite(value) && now - value >= RELOAD_FORGET_MS;
}

/** The store key of one session's last activity (milliseconds), written per session so chats never overwrite each other. */
export function reloadActivityKey(session: string): string {
  return `reloadActivity:${session}`;
}

/** A plugin killed again this soon after the reload made for it gets no second automatic one. */
export const RELOAD_KILL_WINDOW_MS = 10 * 60 * 1000;
/** Every hook in flight reports one kill: reports this close to the first are that kill's. */
export const RELOAD_KILL_SAME_MS = 30 * 1000;
/** The line drawn above the prompt box while an idle chat holds the reload of a kill. */
export const RELOAD_KILL_WAITING_LINE = 'a plugin Claude Code ended comes back after this chat\'s next message, or type /reload-plugins now';

/** The store key of when one session last reloaded for one culprit (milliseconds). */
export function reloadKillKey(session: string, culprit: string): string {
  return `${RELOAD_KILL_PREFIX}${session}:${culprit}`;
}
export const RELOAD_KILL_PREFIX = 'reloadKill:';

/** The store key of when one session was asked to reload for one culprit and has not yet: a replaced hooks worker reads it. */
export function reloadAskKey(session: string, culprit: string): string {
  return `${RELOAD_ASK_PREFIX}${session}:${culprit}`;
}
export const RELOAD_ASK_PREFIX = 'reloadAsk:';

/** The names Claude Code's plugin list marks failed, each once; undefined when it gives no list. */
export function failedPlugins(list: readonly { name: string; state: string }[] | undefined): string[] | undefined {
  return list === undefined ? undefined : [...new Set(list.filter((plugin) => plugin.state === 'failed').map((plugin) => plugin.name))];
}

/** Between the names of a kill's culprit when it may have been any of several; no plugin's name holds a space. */
const KILL_OR = ' or ';

/** The culprit of the kill that ended the worker before this one, which left `note`; `age`: how many milliseconds this
 * worker has run. It is the plugin `failed` now and not then or, in a worker younger than the noted one, so surely
 * another, failed then too; each such name when there are several. Undefined without a note (a process's first start),
 * and at a new copy of this plugin a reload brought into the same worker. */
export function killedPlugin(note: unknown, failed: readonly string[], age: number): string | undefined {
  const { failed: before, reloading, age: noted } = (typeof note === 'object' && note !== null ? note : {}) as Partial<WorkerNote>;
  const replaced = typeof noted === 'number' && age < noted;
  if (!Array.isArray(before) || (reloading !== false && !replaced)) return undefined;
  const newly = failed.filter((plugin) => !before.includes(plugin));
  const names = newly.length === 0 && replaced ? failed : newly;
  return names.length === 0 ? undefined : names.join(KILL_OR);
}

/** The plugins a kill's `culprit` names: one, or each it may have been. */
export function killNames(culprit: string): string[] {
  return culprit.split(KILL_OR);
}

/** Whether Claude Code's plugin list has every plugin of the kills over `culprits` running again. */
export function killsBack(culprits: readonly string[], list: readonly { name: string; state: string }[] | undefined): boolean {
  const back = (name: string) => {
    const rows = (list ?? []).filter((plugin) => plugin.name === name);
    return rows.length > 0 && rows.every((plugin) => plugin.state === 'enabled');
  };
  return culprits.length > 0 && culprits.flatMap(killNames).every(back);
}

/** Whether `now` is written over `note`: it says something else, another worker left it, or this worker has run twice
 * as long since, so a new worker's start reads younger than the note at the cost of few writes. */
export function noteDue(note: unknown, now: WorkerNote): boolean {
  const { failed, reloading, age } = (note ?? {}) as Partial<WorkerNote>;
  return JSON.stringify([failed, reloading]) !== JSON.stringify([now.failed, now.reloading]) || !(typeof age === 'number' && age <= now.age && now.age < 2 * age);
}

/** Whether the stored ask `asked` still waits: a reload `made` at or after it answered it. */
export function reloadAskDue(asked: unknown, made: unknown): boolean {
  return typeof asked === 'number' && Number.isFinite(asked) && !(typeof made === 'number' && made >= asked);
}

/** Whether the stored reload `value` is under RELOAD_KILL_WINDOW_MS before `now`; anything but a finite number is no record. */
export function reloadKillRepeated(value: unknown, now: number): boolean {
  return typeof value === 'number' && Number.isFinite(value) && now - value < RELOAD_KILL_WINDOW_MS;
}

export const RELOAD_SCOPES = ['all', 'self'] as const;
export type ReloadScope = (typeof RELOAD_SCOPES)[number];

/** What `$.tool.register` takes: the model calls it as `mcp__professor__reload_plugins`. */
export const RELOAD_TOOL = {
  name: 'reload_plugins',
  description:
    'Reloads plugins in open chats — after a plugin\'s files changed: `all` (the default) signals every open chat on this machine that runs this plugin, this one included; `self` reloads this chat only. An idle chat reloads within seconds, a working chat when its turn ends, never mid-turn; a chat scrolled back from the bottom of its transcript, or showing an agent\'s, reloads once it is back at the bottom; a chat inactive for 5 hours or more keeps its loaded plugins, says so above its prompt box, and reloads when the turn of its next message ends; a chat whose Claude Code build is older than a plugin\'s stated minimum is not reloaded and says so on screen. Example: {"scope": "all"}. Returns one line saying who reloads; a failure starts `Nothing reloaded:` and names why. A chat that has not loaded this plugin is not reached.',
  inputSchema: {
    type: 'object',
    properties: {
      scope: { type: 'string', enum: [...RELOAD_SCOPES], description: 'Who reloads: `all` when left out.' },
    },
  },
};

/** What the tool answers once the reload is on its way. */
export const RELOAD_ANSWERS: Record<ReloadScope, string> = {
  all: `Reload signal sent: every open chat running this plugin reloads its plugins, an idle chat within about ${RELOAD_POLL_MS / 1000} seconds, a working chat when its turn ends, this chat when this turn ends; a chat scrolled back from the bottom of its transcript, or showing an agent's, reloads once it is back at the bottom; a chat inactive for 5 hours or more says so above its prompt box and reloads when the turn of its next message ends.`,
  self: "This chat reloads its plugins when this turn ends, or, scrolled back from the bottom of its transcript or showing an agent's, once it is back at the bottom.",
};

/** The answer when Claude Code aborted the call's check before the reload started: nothing is sent, so no work outlives the abort. */
export const RELOAD_CUT_SHORT = 'Nothing reloaded: Claude Code cut this call short before the reload started; call the tool again.';

/** The signal file, beside the plugin's logs; undefined with no home directory. */
export function reloadSignalPath(home: string | undefined, plugin: string): string | undefined {
  return home ? `${home.replace(/\/+$/, '')}/.local/state/${plugin}/reload.json` : undefined;
}

/** The file's whole content: when the reload was asked for, and by which session when known. */
export function signalText(at: number, session?: string): string {
  return `${JSON.stringify(session === undefined ? { at } : { at, by: session })}\n`;
}

export function readSignal(text: string): { at: number; by?: string } | { problem: string } {
  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch (error) {
    return { problem: `not JSON: ${error instanceof Error ? error.message : String(error)}` };
  }
  const at = typeof value === 'object' && value !== null ? (value as { at?: unknown }).at : undefined;
  if (typeof at !== 'number' || !Number.isFinite(at)) return { problem: 'not an object with a numeric "at"' };
  const by = (value as { by?: unknown }).by;
  return typeof by === 'string' ? { at, by } : { at };
}

export function reloadScope(input: unknown): ReloadScope | { problem: string } {
  if (input === undefined) return 'all';
  const scope = RELOAD_SCOPES.find((known) => known === input);
  return scope ?? { problem: `scope must be "all" or "self", got ${JSON.stringify(input)}` };
}

/** Why a chat reloads: the signal file, its own ask, or a hooks worker Claude Code ended over a plugin. */
export type ReloadCause = 'signal' | 'self' | 'kill';

/** What a due `cause` does: `wait` for the next message because the chat is not working and its last activity is `idle`;
 * else `hold` it while the main transcript is `offFoot`, or `reload` the plugins. The chat's own ask is never idle, a
 * kill's can be. A
 * waiting or held reload is given back to the watch: off its foot a screen reader (Herdr) sees a reload's spinner as a
 * turn, and rings. */
export function reloadAction(cause: ReloadCause, busy: boolean, idle: boolean, offFoot: boolean): 'reload' | 'wait' | 'hold' {
  if (cause !== 'self' && !busy && idle) return 'wait';
  return offFoot ? 'hold' : 'reload';
}

/** What a band draw says of the transcript on screen, as Claude Code's `SiteView` carries it; `isScrolledBack` from 2.1.336. */
export type ReloadView = { agentId?: string; isScrolledBack?: boolean };

/** One chat's side of the signal: a signal, the chat's own ask, or a kill's, is due once. */
export class ReloadWatch {
  private since: number;
  private readonly loadedAt: number;
  /** The newest prompt or turn end seen or restored; undefined until one is, and then the load time counts. */
  private activity: number | undefined;
  private self = false;
  /** When the kill not yet reloaded for was asked about. */
  private kill: number | undefined;
  /** Whether the latest view seen leaves the main transcript off its foot; false until one is. */
  private offFoot = false;
  /** What the last `take` answered, so a reload that could not run is given back. */
  private taken: { since: number; self: boolean; kill: number | undefined; after: number } | undefined;

  /** `loadedAt`: when this chat loaded the plugin, so a signal sent before it opened is never due. */
  constructor(loadedAt: number) {
    this.since = loadedAt;
    this.loadedAt = loadedAt;
  }

  /** A prompt was submitted or a turn ended at `at`. */
  touch(at: number): void {
    if (this.activity === undefined || at > this.activity) this.activity = at;
  }

  /** The activity the store kept for this session; anything but a finite number is no record. */
  restore(stored: unknown): void {
    if (typeof stored === 'number' && Number.isFinite(stored)) this.touch(stored);
  }

  /** Whether the chat's last activity is RELOAD_ACTIVE_MS or more before `now`. */
  isIdle(now: number): boolean {
    return now - (this.activity ?? this.loadedAt) >= RELOAD_ACTIVE_MS;
  }

  /** The chat reloaded its plugins at `at`, whoever asked: every signal up to then is answered. */
  loaded(at: number): void {
    if (at > this.since) this.since = at;
    this.answerKill();
  }

  /** A plugin was killed at `at`: the chat reloads for it, unless it is idle. */
  askKill(at: number): void {
    this.kill = at;
  }

  get killedAt(): number | undefined {
    return this.kill;
  }

  /** A reload ran, or was given up: no kill is due. */
  answerKill(): void {
    this.kill = undefined;
  }

  /** The latest view on screen: an agent's transcript, or one scrolled back, is off the foot; no view, or no word on scrolling, is at it. */
  seen(view: ReloadView | null | undefined): void {
    this.offFoot = typeof view === 'object' && view !== null && ((typeof view.agentId === 'string' && view.agentId !== '') || view.isScrolledBack === true);
  }

  /** Whether the latest view seen leaves the main transcript off its foot. */
  isOffFoot(): boolean {
    return this.offFoot;
  }

  /** The chat asks for its own reload. */
  askSelf(): void {
    this.self = true;
  }

  /** Why to reload now, given the signal file's moment (undefined: no signal); undefined when nothing is due. An answer takes the ask. */
  take(signalAt: number | undefined): ReloadCause | undefined {
    const before = { since: this.since, self: this.self, kill: this.kill };
    const signalled = signalAt !== undefined && signalAt > this.since;
    if (signalled) this.since = signalAt;
    const cause = signalled ? 'signal' : this.self ? 'self' : this.kill !== undefined ? 'kill' : undefined;
    this.self = false;
    this.kill = undefined;
    this.taken = cause === undefined ? undefined : { ...before, after: this.since };
    return cause;
  }

  /** The reload just taken did not run (it waits, is held, or Claude Code refused it in a stopped session): the next look
   * takes it again, unless a reload was counted meanwhile. Answers false when one was, or nothing was taken. */
  giveBack(): boolean {
    const taken = this.taken;
    this.taken = undefined;
    if (taken === undefined) return false;
    const uncounted = this.since === taken.after;
    if (uncounted) {
      this.since = taken.since;
      this.kill ??= taken.kill;
    }
    this.self ||= taken.self;
    return uncounted;
  }
}

/** One plugin's stated Claude Code minimum, as its manifest's `engines["claude-code"]` gives it. */
export type EngineNeed = { plugin: string; version: string; range: string };

/** The plugins whose `range` the running build `base` (`2.1.331`, `2.1.331-dev`) does not satisfy.
 * shortcut: only the `>=X.Y.Z` form is read; any other range or an unparseable base blocks nothing, upgrade when a plugin states another form. */
export function reloadOutgrown(base: string | undefined, needs: EngineNeed[]): EngineNeed[] {
  const build = /^(\d+)\.(\d+)\.(\d+)/.exec(base ?? '');
  if (build === null) return [];
  return needs.filter((need) => {
    const min = /^>=\s*(\d+)\.(\d+)\.(\d+)$/.exec(need.range.trim());
    if (min === null) return false;
    for (let at = 1; at <= 3; at++) {
      const diff = Number(build[at]) - Number(min[at]);
      if (diff !== 0) return diff < 0;
    }
    return false;
  });
}
