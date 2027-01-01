/** What a chat's hooks worker notes for the one that may replace it: the plugins Claude Code lists as failed, whether a
 * reload runs, whose new copy of this plugin starts as a replaced worker's does, and `age`, how many milliseconds the
 * worker had run by then: a later start in a worker younger than that is in another one. */
export type WorkerNote = { failed: string[]; reloading: boolean; age: number };

export type KeptTtl = '5m' | '1h';
export type KeptItem = { id: string; kind: string; label: string };
export type KeptAnchor = { at: number; context: number; tail: number; model: string; ttl: KeptTtl; ttlSource: 'force-5m' | 'env' | 'observed' | 'env-1h' | 'assumed'; compacted?: true };
export type KeptSpend = { context: number; spent: number; warms: number; lastPoke: number | null; compacted?: boolean; carried?: number; started: number };

/** What a plugin reload would lose of the main chat's and its sub-agents' keep-warm waits. */
export type KeptWait = {
  v: 1;
  sessionId: string;
  /** `/keepwarm on|off` for this chat; null while the option decides. */
  override: boolean | null;
  /** A main turn was running, so its Stop arms the wait. */
  busy: boolean;
  /** The main chat's poke in flight, its turn's id once that turn started; absent from a release that kept none. */
  poke?: { text: string; turnId?: string } | null;
  anchor: KeptAnchor | null;
  observed: KeptTtl | null;
  items: KeptItem[];
  episode: (KeptSpend & { originalExpiry: number; model: string }) | null;
  /** Each item's id and when it was first seen pending. */
  seen: [string, number][];
  pokes: { key: string; count: number } | null;
  /** Each item's id and output file. */
  outputs: [string, string][];
  monitors: string[];
  subagents: { id: string; anchor: KeptAnchor | null; observed: KeptTtl | null; owned: KeptItem[]; seen: [string, number][]; pokes: { key: string; count: number } | null; episode: (KeptSpend & { wakes: number }) | null }[];
};

/** One poke as its transcript card draws it; `text` is what the model read. */
export type KeptCard = {
  id: string; count: number; max: number; context: number; now: number; text: string;
  items: (KeptItem & { firstSeenAt: number; status?: string; activeAt?: number; path?: string; size?: number; writtenAt?: number })[];
};

declare module 'claude-code' {
  interface PluginState {
    professor: {
      /** Kept for the session's life in this process: hooks/worker.ts writes and reads it. */
      worker: WorkerNote;
      /** The keep-warm waits as they stand, for this plugin's own next copy after a reload; a restart drops them. */
      wait: KeptWait;
      /** The latest pokes' cards, so a reload draws them again. */
      cards: KeptCard[];
    };
  }
}
