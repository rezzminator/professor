import { isForced5m, resolveParty, type EnvSnapshot, type Ours } from './status';
import type { Ttl } from './ttl';

// The opt-in TTL notice (option ttlNotice): a short note the main chat's model
// reads beside a prompt, naming the TTL it runs on and how to wait on it.
// Sub-agents never get it: they have no prompt of their own to carry it.

/**
 * The main chat's TTL as the next request uses it, or null when it cannot be
 * named (a variable Claude Code does not take): the note never claims one.
 * Automatic is assumed 1h, as warmth.ts's effectiveTtl assumes it.
 */
export function noticeTtl(env: EnvSnapshot, ours: Ours): Ttl | null {
  if (isForced5m(env.force5m)) return '5m';
  const r = resolveParty('main', env, ours);
  if (r.ttl === 'unknown') return null;
  if (r.ttl === 'automatic') return '1h';
  return r.ttl;
}

/** The note itself: how to wait on this TTL, its threshold named; never who does the work, which is the project's own rules' call. */
export function noticeText(ttl: Ttl): string {
  if (ttl === '1h') {
    return "Prompt cache: this chat's cache lives 1 hour, so waiting is free: end the turn while a sub-agent runs and let its return wake you, and wait on slow outside work (a pipeline, a deploy, an approval) with a background shell timer, never a sub-agent that polls. This note is about waiting only: your other instructions decide which work goes to a sub-agent.";
  }
  return "Prompt cache: this chat's cache lives 5 minutes. A wait longer than about 4 minutes expires it, and the next request writes this chat's whole context again, once, for about the price of 12 more calls made here. Keep your own waits under 4 minutes; a sub-agent's run is worth that one rewrite. This note is about waiting only: your other instructions decide which work goes to a sub-agent.";
}

/**
 * Whether a compaction took the note out of the main chat's context, so the
 * next prompt carries it again: the main conversation's (no agentId), when it
 * ran (not skipped).
 */
export function forgetsNotice(e: { agentId?: string }, result: { skip?: string }): boolean {
  return e.agentId === undefined && result.skip === undefined;
}
