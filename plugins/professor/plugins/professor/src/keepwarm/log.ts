import type { Ttl, TtlSource } from './ttl';
import type { BudgetLedger, SessionLedger, Usage } from './budget';
import type { CompactOutcome, CompactTrigger } from './compact';
export interface LogRow { kind?: 'subagent'; agentId?: string; trigger?: CompactTrigger; outcome?: CompactOutcome; at: number; anchorAt?: number; event: string; epoch: number; items: readonly { id: string; kind: string }[]; ttl: Ttl; ttlSource: TtlSource; context: number | null; usage?: Usage; spent: number; reason?: string; warms?: number; pokes?: { count: number; max: number }; ledger?: BudgetLedger; session?: SessionLedger }
/** The metadata-only copy of a row: a field the producer adds beyond LogRow never reaches the log. */
export function metaRow(r: LogRow): LogRow {
  // Decision and cancel rows are the many: the session totals stay on the other rows, and an eligible decision's ledger on the admission that follows it.
  const session = r.event === 'decision' || r.event === 'cancel' ? undefined : r.session;
  const ledger = r.event === 'cancel' || (r.event === 'decision' && r.reason === 'eligible') ? undefined : r.ledger;
  return ({ at: r.at, ...(r.kind === 'subagent' && r.agentId ? { kind: r.kind, agentId: r.agentId } : {}), ...(r.trigger === undefined ? {} : { trigger: r.trigger, ...(r.kind !== 'subagent' && r.agentId ? { agentId: r.agentId } : {}), ...(r.outcome ? { outcome: r.outcome } : {}) }), ...(r.anchorAt === undefined ? {} : { anchorAt: r.anchorAt }), event: r.event, epoch: r.epoch, items: r.items.map(({ id, kind }) => ({ id, kind })), ttl: r.ttl, ttlSource: r.ttlSource, context: r.context, spent: r.spent,
    ...(r.reason === undefined ? {} : { reason: r.reason }), ...(r.warms === undefined ? {} : { warms: r.warms }), ...(r.pokes ? { pokes: { count: r.pokes.count, max: r.pokes.max } } : {}),
    ...(r.usage ? { usage: { input_tokens: r.usage.input_tokens, output_tokens: r.usage.output_tokens, cache_read_input_tokens: r.usage.cache_read_input_tokens, cache_creation_input_tokens: r.usage.cache_creation_input_tokens } } : {}),
    ...(ledger ? { ledger: { context: ledger.context, ttl: ledger.ttl, spent: ledger.spent, warms: ledger.warms, allowance: ledger.allowance, protecting: ledger.protecting, remaining: ledger.remaining } } : {}),
    ...(session ? { session: { spent: session.spent, warms: session.warms, episodes: session.episodes, estimatedNet: session.estimatedNet, unknown: session.unknown } } : {}),
  });
}
/** What a step, compact, decision or cancel row says, and the thread it says it of; null for every other row, each written for itself,
 * a failed compaction included: every failure is its own.
 * The size, spend, poke count and time are no part of it: every request moves them, and the admit, poke and warm rows carry them. A
 * decision or cancel says only whether it stands over any item, not which: the set changes at almost every turn, and the admission
 * names it. */
export function rowSays(r: LogRow): { thread: string; says: string } | null {
  if (r.event !== 'step' && r.event !== 'compact' && r.event !== 'decision' && r.event !== 'cancel') return null;
  if (r.event === 'compact' && r.outcome === 'failed') return null;
  const items = r.event === 'decision' || r.event === 'cancel' ? r.items.length > 0 : r.items.map((i) => i.id).sort();
  return { thread: `${r.event}:${r.agentId ?? ''}`, says: JSON.stringify([r.reason, items, r.ttl, r.ttlSource, r.trigger, r.outcome, r.event === 'step' && idle(r)]) };
}
/** A row over no item and no spend. */
const idle = (r: LogRow) => r.items.length === 0 && r.spent === 0;
/** Keeps what a row written at `level` says for its thread; `null`, a row written nowhere, is never kept, and one saying something
 * else forgets what was kept, so a return to it is written. A poke sent, an installed
 * compaction, `/keepwarm on`, a stop or a failure starts the thread afresh: its next decision and cancel are written again, so each
 * reads beside the event it follows. */
export function remember(said: Record<string, string>, r: LogRow, level: 'error' | 'info' | 'debug' | null): void {
  if (level === 'error' || r.event === 'admit' || r.event === 'on' || r.event === 'stop' || (r.event === 'compact' && r.outcome === 'installed')) { delete said[`decision:${r.agentId ?? ''}`]; delete said[`cancel:${r.agentId ?? ''}`]; }
  if (r.event === 'compact' && r.outcome === 'failed') delete said[`compact:${r.agentId ?? ''}`];
  const says = level === 'error' ? null : rowSays(r);
  if (!says) return;
  if (level !== null) said[says.thread] = says.says;
  else if (said[says.thread] !== says.says) delete said[says.thread];
}
/** What a row's writer knows beyond the row: whether a wait on items or a poke stood when its event came, whether this session already wrote a skipped compaction, and what its thread remembers (`remember`). */
export interface RowFacts { standing: boolean; skippedWritten: boolean; last?: string }
/** The level file a row goes to, or null for none. A failure is an error; a step or cancel with no wait or poke standing, and a
 * nothing-pending decision over no item, change nothing and are written nowhere; a skipped compaction is written once a session;
 * a step, compact, decision or cancel row that only repeats what its thread remembers is written nowhere; the load row, and a step or skipped compaction over no item and no spend, are debug. The no-op rows were most of the log's volume. */
export function rowLevel(r: LogRow, facts: RowFacts): 'error' | 'info' | 'debug' | null {
  if (r.event === 'agent-list-failed' || r.reason === 'poke-failed' || r.reason === 'timer-failed' || r.reason === 'inventory-unknown') return 'error';
  if (facts.last !== undefined && facts.last === rowSays(r)?.says) return null;
  if ((r.event === 'step' || r.event === 'cancel') && !facts.standing) return null;
  if (r.event === 'decision' && r.reason === 'nothing-pending' && r.items.length === 0) return null;
  if (r.event === 'compact' && r.outcome === 'skipped' && facts.skippedWritten) return null;
  if (r.event === 'LOADED') return 'debug';
  return idle(r) && (r.event === 'step' || (r.event === 'compact' && r.outcome === 'skipped')) ? 'debug' : 'info';
}
