/** What a chat's hooks worker notes for the one that may replace it: the plugins Claude Code lists as failed, and
 * whether a reload runs, whose new copy of this plugin starts as a replaced worker's does. */
export type WorkerNote = { failed: string[]; reloading: boolean };

declare module 'claude-code' {
  interface PluginState {
    /** Kept for the session's life in this process: hooks/worker.ts writes and reads it. */
    professor: { worker: WorkerNote };
  }
}
