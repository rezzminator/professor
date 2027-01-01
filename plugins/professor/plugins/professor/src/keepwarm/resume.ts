import type { Ttl, TtlResolution, TtlSource } from './ttl';
import type { KeptWait } from '../../contract';
import type { SessionLedger, Usage } from './budget';
/** The last real request a cache is timed from, and the size it covers. `compacted`: the conversation was compacted since, so `context` is
 * the compacted size and the next request writes it. */
export interface Anchor { at: number; context: number; tail: number; model: string; ttl: Ttl; ttlSource: TtlSource; compacted?: true }
/** What a step's counts say of the cache: `none` when it reported none (a turn a hook answered, a stub reply), which says nothing of it. */
export function requestCounts(u: Usage | null | undefined): 'cached' | 'uncached' | 'none' {
  if (!u) return 'none';
  return u.cache_read_input_tokens + u.cache_creation_input_tokens > 0 ? 'cached' : u.input_tokens > 0 ? 'uncached' : 'none';
}
export function requestAnchor(u: Usage & { model: string }, at: number, { ttl, source }: TtlResolution): Anchor { return { at, context: u.input_tokens + u.cache_read_input_tokens + u.cache_creation_input_tokens, tail: u.output_tokens, model: u.model, ttl, ttlSource: source }; }
/** The anchor of a poke whose steps no hook saw, from its turn's summed counts: several requests each read the prefix again, so a sum
 * far over the last size is that size plus what the turn added. */
export function turnAnchor(u: Usage & { model: string }, at: number, ttl: TtlResolution, before: number): Anchor {
  const whole = requestAnchor(u, at, ttl);
  return before > 0 && whole.context > before * 1.5 ? { ...whole, context: before + u.cache_creation_input_tokens + u.input_tokens } : whole;
}
/** The waits an earlier copy of this plugin kept for this session, or null for another's. */
export function keptWait(value: unknown, sessionId: string): KeptWait | null { return record(value) && value.v === 1 && value.sessionId === sessionId ? value as unknown as KeptWait : null; }
/** How long to wait before the store is written again after its `attempt`th refusal (many chats share its one lock), or null to give up
 * until the next save: doubling to 2 s, spread by `random` in [0, 1) so chats refused together do not come back together. */
export function storeRetryDelay(attempt: number, random: number): number | null { return attempt >= 12 ? null : Math.round(Math.min(2000, 50 * 2 ** attempt) * (0.5 + random)); }
/** `claimedAt`: when this copy of the plugin rediscovered the session's wait at a reload and armed it; never restored. */
export interface SavedSession { version: 1; sessionId: string; savedAt: number; anchor: Anchor | null; ledger: SessionLedger; claimedAt?: number }
export const RESTORE_HORIZON_MS = 7 * 86_400_000;
export type RestoreResult = { kind: 'absent' } | { kind: 'restored'; anchor: Anchor | null; ledger: SessionLedger; savedAt: number } | { kind: 'rejected'; reason: 'session-mismatch' | 'invalid-record' | 'future-anchor' };
const record = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v);
export function restoreAnchor(value: unknown, { sessionId, now }: { sessionId: string; now: number }): RestoreResult {
  if (value === undefined) return { kind: 'absent' };
  const reject = (reason: 'session-mismatch' | 'invalid-record' | 'future-anchor'): RestoreResult => ({ kind: 'rejected', reason });
  if (!record(value) || value.version !== 1 || typeof value.sessionId !== 'string' || typeof value.savedAt !== 'number' || !Number.isFinite(value.savedAt) || value.savedAt < 0 || !record(value.ledger)) return reject('invalid-record');
  if (value.sessionId !== sessionId) return reject('session-mismatch');
  const l = value.ledger;
  if (!['spent', 'warms', 'episodes', 'estimatedNet', 'unknown'].every(k => typeof l[k] === 'number' && Number.isFinite(l[k])) || ['spent', 'warms', 'episodes', 'unknown'].some(k => Number(l[k]) < 0) || ['warms', 'episodes', 'unknown'].some(k => !Number.isSafeInteger(l[k]))) return reject('invalid-record');
  const a = value.anchor;
  if (a !== null) {
    if (!record(a) || !['at', 'context', 'tail'].every(k => typeof a[k] === 'number' && Number.isFinite(a[k]) && Number(a[k]) >= 0) || Number(a.context) <= 0 || typeof a.model !== 'string' || !a.model || !['5m', '1h'].includes(String(a.ttl)) || !['force-5m', 'env', 'observed', 'env-1h', 'assumed'].includes(String(a.ttlSource))) return reject('invalid-record');
    if (Number(a.at) > now) return reject('future-anchor');
  }
  const saved = snapshotSession({ sessionId, savedAt: value.savedAt, anchor: a as unknown as Anchor | null, ledger: l as unknown as SessionLedger });
  return { kind: 'restored', anchor: saved.anchor, ledger: saved.ledger, savedAt: saved.savedAt };
}
export function snapshotSession({ sessionId, savedAt, anchor, ledger, claimedAt }: { sessionId: string; savedAt: number; anchor: Anchor | null; ledger: SessionLedger; claimedAt?: number }): SavedSession {
  return { version: 1, sessionId, savedAt, anchor: anchor ? { at: anchor.at, context: anchor.context, tail: anchor.tail, model: anchor.model, ttl: anchor.ttl, ttlSource: anchor.ttlSource, ...(anchor.compacted === true ? { compacted: true as const } : {}) } : null, ledger: { spent: ledger.spent, warms: ledger.warms, episodes: ledger.episodes, estimatedNet: ledger.estimatedNet, unknown: ledger.unknown }, ...(claimedAt === undefined ? {} : { claimedAt }) };
}
/** A hot reload keeps the old copy's timers running until it unloads, while the new copy rediscovers and arms the same wait: the old
 * copy stands down once another copy's record for this session claimed the wait after this copy started. A second process on the
 * same session claims nothing, since its agent list holds none of this one's agents. */
export function supersededBy(entries: readonly { key: string; value: unknown }[], { sessionId, instance, startedAt }: { sessionId: string; instance: string; startedAt: number }): boolean {
  const prefix = sessionPrefix(sessionId), own = sessionKey(sessionId, instance);
  return entries.some(({ key, value }) => key.startsWith(prefix) && key !== own && record(value) && typeof value.claimedAt === 'number' && value.claimedAt > startedAt);
}
/** The TTL a restored send anchor had observed, which a fresh process cannot observe again until its next long gap; else null. */
export function restoredObserved(anchor: Anchor | null): Ttl | null { return anchor?.ttlSource === 'observed' ? anchor.ttl : null; }
export function sessionPrefix(sessionId: string): string { return `session:${encodeURIComponent(sessionId)}:`; }
export function sessionKey(sessionId: string, instance: string): string { return sessionPrefix(sessionId) + instance; }
export function pickRestore(values: readonly unknown[], at: { sessionId: string; now: number }): RestoreResult {
  const results = values.map(value => restoreAnchor(value, at));
  const restored = results.filter((r): r is Extract<RestoreResult, { kind: 'restored' }> => r.kind === 'restored').sort((a, b) => b.savedAt - a.savedAt)[0];
  return restored ?? results.find(r => r.kind === 'rejected') ?? { kind: 'absent' };
}
/** Session records past the horizon, by their own `savedAt`, readable or not: a record this copy cannot restore (another version, a
 * damaged one) is kept until it ages out, and one without a usable `savedAt` is kept, never deleted unread. */
export function staleKeys(entries: readonly { key: string; value: unknown }[], { now }: { now: number }): string[] {
  return entries.filter(({ key, value }) => key.startsWith('session:') && record(value) && typeof value.savedAt === 'number' && value.savedAt < now - RESTORE_HORIZON_MS).map(({ key }) => key);
}
