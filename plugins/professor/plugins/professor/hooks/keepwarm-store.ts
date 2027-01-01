// What outlives a wait's process: the session snapshot in the plugin's store (a resume, a restart), and the waits themselves in the
// session's own state (a plugin reload). Neither write is ever waited on by a hook.
import type { EngineInterface } from 'claude-code';
import type { KeptWait } from '../contract';
import type { WaitCharge } from '../src/keepwarm/budget';
import { pickRestore, restoredObserved, snapshotSession, sessionKey, sessionPrefix, staleKeys, storeRetryDelay, supersededBy } from '../src/keepwarm/resume';
import { resolveTtl } from '../src/keepwarm/ttl';
import type { WaitItem } from '../src/keepwarm/waits';
import type { State } from './keepwarm';
import { plog } from './keepwarm-log';
/** Keeps the waits in the session's own state, which outlives a plugin reload; only a changed one is written, and no hook waits on it. */
export function keep($: EngineInterface, s: State) {
  const e = s.episode, charge = (c: WaitCharge) => ({ context: c.context, spent: c.spent, warms: c.warms, lastPoke: c.lastPoke, compacted: !!c.compacted, carried: c.carried ?? 0 });
  const wait: KeptWait = { v: 1, sessionId: s.id, override: s.override, busy: s.busy || s.inFlight, poke: s.poke && s.poke.episode === e ? { text: s.poke.text, ...(s.poke.turnId ? { turnId: s.poke.turnId } : {}) } : null, anchor: s.anchor, observed: s.observed, items: e?.items ?? [], episode: e ? { ...charge(e), started: e.started, originalExpiry: e.originalExpiry, model: e.model } : null, seen: [...s.seen], pokes: s.pokes, outputs: [...s.outputs], monitors: [...s.monitors],
    subagents: [...s.subagents.values()].filter(a => a.owned.size).map(a => ({ id: a.id, anchor: a.anchor, observed: a.observed, owned: [...a.owned.values()], seen: [...a.seen], pokes: a.pokes, episode: a.episode ? { ...charge(a.episode), started: a.episode.started, wakes: a.episode.wakes } : null })) };
  const text = JSON.stringify(wait); if (text === s.kept) return;
  s.kept = text;
  void $.state.set({ plugin: 'professor', key: 'wait' }, wait).catch((error: unknown) => { s.kept = ''; plog($, s, 'warning', 'keep-failed', `keeping the wait for a plugin reload failed (${String(error)})`, 'hooks/keepwarm-store.ts#keep'); });
}
/** Takes over what the copy before a reload kept, all but the waits' timers. */
export function takeOver(s: State, kept: KeptWait) {
  s.override = kept.override; for (const [id, path] of kept.outputs) s.outputs.set(id, path); for (const id of kept.monitors) s.monitors.add(id);
  if (kept.anchor && kept.anchor.at >= (s.anchor?.at ?? 0)) { s.anchor = kept.anchor; s.observed = kept.observed; }
  if (!kept.busy) return;
  // The turn the reload landed in runs on: its Stop continues the wait it interrupted, and a poke's turn is still that wait's.
  s.busy = true; s.pokes = kept.pokes; s.seen = new Map(kept.seen);
  if (kept.episode) s.episode = { ...kept.episode, pending: !!kept.poke, items: kept.items as WaitItem[], known: true, epoch: s.epoch };
  if (s.episode && kept.poke) { s.poke = { ...kept.poke, episode: s.episode, sessionId: s.id, entered: true }; s.inFlight = true; s.reason = 'in-flight'; }
}
/** Queues the session snapshot; no hook waits on it. One writer drains the queue, the newest snapshot of a session replacing one still waiting. */
export function persist($: EngineInterface, s: State) {
  if (!s.id) return;
  const key = sessionKey(s.id, s.instance), data = snapshotSession({ sessionId: s.id, savedAt: s.now, anchor: s.anchor, ledger: s.session, claimedAt: s.claimedAt });
  s.unsaved.set(key, data); s.storing ??= drainStore($, s).finally(() => { s.storing = undefined; });
}
/** Writes what `persist` queued. Every chat shares the plugin's one store file and its lock: a refused write is tried again, spread out;
 * one refused to the end is an error and stays queued for the next save. */
async function drainStore($: EngineInterface, s: State) {
  for (let attempt = 0; ;) {
    const [key] = s.unsaved.keys(); if (key === undefined) return;
    const snapshot = s.unsaved.get(key);
    try { await $.store.set(key, snapshot); if (s.unsaved.get(key) === snapshot) s.unsaved.delete(key); attempt = 0; }
    catch (error) {
      const wait = storeRetryDelay(attempt++, Math.random());
      if (wait === null) { plog($, s, 'error', 'store-write-failed', `store write failed (${String(error)})`, 'hooks/keepwarm-store.ts#persist'); return; }
      await $.clock.sleep(wait);
    }
  }
}
export async function restore($: EngineInterface, s: State, prune: boolean) {
  try {
    const entries: { key: string; value: unknown }[] = [];
    for (const key of await $.store.keys()) if (key.startsWith('session:')) entries.push({ key, value: await $.store.get(key) });
    const stale = new Set(staleKeys(entries, { now: s.now }));
    const prefix = sessionPrefix(s.id), restored = pickRestore(entries.filter(e => e.key.startsWith(prefix) && !stale.has(e.key)).map(e => e.value), { sessionId: s.id, now: s.now });
    if (restored.kind === 'restored') { s.anchor = restored.anchor; s.session = restored.ledger; s.reason = 'resumed'; s.observed = restoredObserved(restored.anchor); s.ttl = resolveTtl(s.ttlEnv, s.observed); }
    else if (restored.kind === 'rejected') plog($, s, 'error', 'resume-refused', `resume refused (${restored.reason})`, 'hooks/keepwarm-store.ts#restore');
    // Off the hook's path and after the pick: a delete the store refuses leaves the row to the next session start.
    if (prune) void (async () => { for (const key of stale) await $.store.delete(key); })().catch((error: unknown) => plog($, s, 'debug', 'prune-failed', `deleting stale records failed (${String(error)})`, 'hooks/keepwarm-store.ts#restore'));
  } catch (error) { plog($, s, 'error', 'restore-failed', `restore failed (${String(error)})`, 'hooks/keepwarm-store.ts#restore'); }
}
/** Whether a newer copy of this plugin claimed the session's wait; a failed read is a warning and the poke goes ahead. */
export async function superseded($: EngineInterface, s: State): Promise<boolean> {
  try {
    const prefix = sessionPrefix(s.id), entries: { key: string; value: unknown }[] = [];
    for (const key of await $.store.keys()) if (key.startsWith(prefix)) entries.push({ key, value: await $.store.get(key) });
    return supersededBy(entries, { sessionId: s.id, instance: s.instance, startedAt: s.startedAt });
  } catch (error) { plog($, s, 'warning', 'claim-check-failed', `reading the session's claims failed (${String(error)}); the poke goes ahead`, 'hooks/keepwarm-store.ts#superseded'); return false; }
}
