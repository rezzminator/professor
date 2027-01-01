import type { Anchor } from './resume';
export type CompactTrigger = 'manual' | 'auto' | 'plugin' | 'precompute' | 'unknown';
export type CompactOutcome = 'installed' | 'skipped' | 'failed';
export interface CompactFacts { trigger: CompactTrigger; agentId?: string; outcome?: CompactOutcome }
const TRIGGERS: readonly string[] = ['manual', 'auto', 'plugin', 'precompute'];
/** The metadata of one `session.compact` the log keeps: its trigger (an unrecognised one reads `unknown`) and, for a sub-agent's or a fork's own loop, its agentId. Never the instructions or the messages. */
export function compactFacts(input: { trigger?: unknown; agentId?: unknown }): CompactFacts {
  const trigger = typeof input.trigger === 'string' && TRIGGERS.includes(input.trigger) ? input.trigger as CompactTrigger : 'unknown';
  return { trigger, ...(typeof input.agentId === 'string' && input.agentId ? { agentId: input.agentId } : {}) };
}
/** Which send anchors a compaction invalidates: `precompute` installs nothing (its result waits for the next compaction), so none; a sub-agent's or a fork's own compaction (`agentId`) rewrites only that loop's prefix, never the main chat's; every other trigger, an unknown one included, resets the main chat. */
export function compactReset(facts: CompactFacts): 'none' | 'main' | 'agent' { return facts.trigger === 'precompute' ? 'none' : facts.agentId ? 'agent' : 'main'; }
/** What a compaction came to, read from what `next(e)` resolved to: a `skip` string (a plugin's veto, a classic PreCompact block) installs nothing. */
export function compactOutcome(result: unknown): CompactOutcome {
  return typeof (result as { skip?: unknown } | null | undefined)?.skip === 'string' ? 'skipped' : 'installed';
}
type Messages = readonly { text: string; toolUses?: readonly { input?: unknown; text?: string }[] }[];
const chars = (messages: Messages | undefined): number => (messages ?? []).reduce((sum, m) => sum + m.text.length + (m.toolUses ?? []).reduce((n, use) => n + JSON.stringify(use.input ?? '').length + (use.text?.length ?? 0), 0), 0);
/** The anchor after a compaction: the cache still runs from the last real request, whose system and tools prefix the next one reads. Its
 * size is what the compaction counted, else the last real size less the text taken out, at four characters a token. */
export function compactedAnchor(anchor: Anchor, before: Messages, result: { messages?: Messages; tokensAfter?: number }): Anchor {
  const counted = result.tokensAfter, after = chars(result.messages);
  const context = counted !== undefined && Number.isFinite(counted) && counted > 0 ? counted : Math.max(1, Math.round(Math.max(after / 4, anchor.context - Math.max(0, chars(before) - after) / 4)));
  return { ...anchor, context, tail: 0, compacted: true };
}
