/** What a chat's hooks worker notes for the one that may replace it: the plugins Claude Code lists as failed, whether a
 * reload runs, whose new copy of this plugin starts as a replaced worker's does, and `age`, how many milliseconds the
 * worker had run by then: a later start in a worker younger than that is in another one. */
export type WorkerNote = { failed: string[]; reloading: boolean; age: number };

declare module 'claude-code' {
  interface PluginState {
    /** Kept for the session's life in this process: hooks/worker.ts writes and reads it. */
    professor: { worker: WorkerNote };
  }
}
