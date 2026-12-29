// What a failure puts on the screen, pure, for every feature of the plugin: one line per failure cause (a hook
// failure's kind and the engine's message, whatever the hook, loop or feature; any other error line's cause is the
// cause its caller names, else the line itself), its repeats within a window counted into one line; a hooks worker a
// runaway plugin ended is one cause per culprit, its line naming the culprit and what this chat's automatic reload does
// about it, and another plugin's culprit is a warning row once per module life. The plugin log keeps a row for every failure; this decides the screen alone.

import { RELOAD_KILL_WINDOW_MS } from './reload';

/** How long the failures of one cause after its first are counted before their count line is shown. */
export const FAILURE_WINDOW_MS = 30_000;
/** Open windows past which a quiet one (nothing counted) is forgotten at the next opening, so the map stays bounded. */
const MAX_WINDOWS = 200;

/** A hook failure's cause: the engine's `HookFailure` kind and message. */
export type FailureCause = { readonly kind: string; readonly message?: string };
/** A hooks worker ended over `culprit`, known from Claude Code's plugin list and not from a failed hook: a plugin, or
 * each it may have been. */
export type KillCause = { readonly culprit: string };

/** What one failure says beyond its log row: lines to show now, a window opened at that time (to be closed by a
 * timer), or a warning row for a hooks worker another plugin ended. */
export type FailureSaid = { show: string[]; opened?: number; warning?: { culprit: string; msg: string } };

/** What the chat does about a kill by itself: it reloads; it does not, the culprit killed again soon after that reload;
 * or it cannot read whether one was made. */
export type KillOutcome = 'reloads' | 'again' | 'unread';

export function message(error: unknown): string {
  return typeof error === 'object' && error !== null && 'message' in error && typeof error.message === 'string' ? error.message : String(error);
}

/** A cause as the screen and the log row print it. */
export function causeText(cause: FailureCause): string {
  return `${cause.kind}: ${cause.message ?? 'engine supplied no failure message'}`;
}

/**
 * The plugin whose runaway made Claude Code end the shared hooks worker, failing every hook in flight there:
 * the engine's reason reads `{plugin} ignored its signal {N} times in a row: a runaway plugin in the hooks worker`.
 * The plugin is its bare name: a `@marketplace` suffix is dropped, so this plugin's own runaway is told apart in either form.
 * Undefined for any other failure.
 */
export function runawayCulprit(failure: Pick<FailureCause, 'message'>): { plugin: string; times: number } | undefined {
  const found = /(?:^|\s)([a-z0-9][a-z0-9._-]*)(?:@[a-z0-9._-]+)? ignored its signal (\d+) times\b/.exec(failure.message ?? '');
  return found ? { plugin: found[1]!, times: Number(found[2]) } : undefined;
}

/** The plugin a cause names as the one Claude Code ended the hooks worker over; `times` only where a hook's failure says it. */
export function culpritOf(cause: FailureCause | KillCause | string): { plugin: string; times?: number } | undefined {
  return typeof cause === 'string' ? undefined : 'culprit' in cause ? { plugin: cause.culprit } : runawayCulprit(cause);
}

export class FailureScreen {
  /** Open windows by cause: when each opened and how many failures came after its first. */
  private readonly windows = new Map<string, { openedAt: number; more: number }>();
  /** Runaway plugins whose warning row was written, for this module life (one hooks worker copy). */
  private readonly culprits = new Set<string>();
  /** The outcome each runaway cause's open window said. */
  private readonly outcomes = new Map<string, KillOutcome | undefined>();

  private readonly plugin: string;

  constructor(plugin: string) {
    this.plugin = plugin;
  }

  /** `cause`: a hook failure's, a kill's, or the text of any other cause. `outcome`: a kill's, undefined with no automatic reload.
   * A kill whose outcome changed closes the window and says its own line. */
  offer(cause: FailureCause | KillCause | string, line: string, now: number, outcome?: KillOutcome): FailureSaid {
    const culprit = culpritOf(cause);
    if (culprit === undefined) return this.counted(cause, line, now);
    const ended = culprit.times === undefined ? `${this.plugin}: Claude Code ended the hooks worker over ${culprit.plugin}`
      : `${this.plugin}: Claude Code ended its hooks worker because ${culprit.plugin} ignored its abort signal ${culprit.times} times in a row; every ${this.plugin} hook in flight failed, each written to errors.jsonl`;
    const own = culprit.plugin === this.plugin;
    const advice = outcome === 'reloads' ? '; this chat reloads its plugins by itself'
      : outcome === 'again' ? `; ${culprit.plugin} was killed again within ${RELOAD_KILL_WINDOW_MS / 60_000} minutes of the automatic reload, so this chat does not reload by itself; type /reload-plugins`
      : outcome === 'unread' ? '; type /reload-plugins'
      : own ? '' : `; fix: update ${culprit.plugin}, or disable it with /plugin until it is fixed`;
    const msg = `${ended}${advice}`;
    const key = this.key(cause);
    const open = this.windows.get(key);
    const earlier = open !== undefined && this.outcomes.get(key) !== outcome ? this.close(cause, open.openedAt) : undefined;
    this.outcomes.set(key, outcome);
    const counted = this.counted(cause, msg, now);
    const said = earlier === undefined ? counted : { ...counted, show: [earlier, ...counted.show] };
    if (own || this.culprits.has(culprit.plugin)) return said;
    this.culprits.add(culprit.plugin);
    return { ...said, warning: { culprit: culprit.plugin, msg } };
  }

  /** The window logic of one cause: its first failure's line, then a count. */
  private counted(cause: FailureCause | KillCause | string, line: string, now: number): FailureSaid {
    const key = this.key(cause);
    const window = this.windows.get(key);
    if (window !== undefined && now - window.openedAt < FAILURE_WINDOW_MS) {
      window.more += 1;
      return { show: [] };
    }
    // A window its timer never closed (a refused timer) is closed by the next failure past it.
    const stale = window === undefined ? undefined : this.close(cause, window.openedAt);
    for (const [other, open] of this.windows) {
      if (open.more === 0 && (now - open.openedAt >= FAILURE_WINDOW_MS || this.windows.size >= MAX_WINDOWS)) this.windows.delete(other);
    }
    this.windows.set(key, { openedAt: now, more: 0 });
    return { show: stale === undefined ? [line] : [stale, line], opened: now };
  }

  /** Closes the window of a cause opened at `openedAt`: its count line, or undefined when nothing followed its first
   * failure or that window is already closed. */
  close(cause: FailureCause | KillCause | string, openedAt: number): string | undefined {
    const key = this.key(cause);
    const window = this.windows.get(key);
    if (window === undefined || window.openedAt !== openedAt) return undefined;
    this.windows.delete(key);
    return window.more === 0 ? undefined : this.countLine(key, window.more);
  }

  /** Closes every window, at a session's end: the count line of each that counted any. */
  drain(): string[] {
    const lines = [...this.windows].filter(([, window]) => window.more > 0).map(([key, window]) => this.countLine(key, window.more));
    this.windows.clear();
    return lines;
  }

  /** Open windows, counted or not. */
  size(): number { return this.windows.size; }

  /** A runaway's key is its culprit, whatever the times count or the hook; any other cause its text. */
  private key(cause: FailureCause | KillCause | string): string {
    const culprit = culpritOf(cause);
    if (culprit !== undefined) return `${culprit.plugin} ran away in the hooks worker`;
    const text = typeof cause === 'string' ? cause : causeText(cause as FailureCause);
    return text.startsWith(`${this.plugin}: `) ? text.slice(this.plugin.length + 2) : text;
  }

  private countLine(key: string, more: number): string {
    return `${this.plugin}: ${more} more ${more === 1 ? 'failure' : 'failures'} of the same cause within ${FAILURE_WINDOW_MS / 1000} s, each written to errors.jsonl (${key})`;
  }
}
