import type { Ttl, TtlSource, TtlResolution } from './ttl';
import type { WaitItem } from './waits';
import type { PokeItem } from './facts';
import type { BudgetLedger, ClosedLedger, SessionLedger } from './budget';
import type { ReasonCode } from './decision';
export type StatusItem = Pick<WaitItem, 'kind' | 'label'> & { firstSeenAt: number };
export interface PokeLimit { count: number; max: number }
export interface StatusView { enabled: boolean; source: 'launch' | 'session'; reason: ReasonCode; pokes?: PokeLimit; items: readonly StatusItem[]; now: number; warms: number; nextInMs: number; ttl: Ttl; ttlSource: TtlSource; context: number | null; ledger: BudgetLedger | null; session: SessionLedger; lastOutcome: ClosedLedger | null; detail?: string; warnings?: readonly string[] }
const prefix = 'keep-warm · ';
function duration(ms: number): string { const minutes = Math.max(0, Math.floor(ms / 60000)); return minutes < 60 ? `${minutes}m` : `${Math.floor(minutes / 60)}h${String(minutes % 60).padStart(2, '0')}m`; }
function label(item: Pick<WaitItem, 'kind' | 'label'> | undefined): string { return item ? `${item.kind} "${item.label}"` : 'work'; }
function limit(pokes: PokeLimit | undefined): string { return pokes ? ` ${pokes.count}/${pokes.max}` : ''; }
const reasons: Record<ReasonCode, string> = {
  'agent-not-waiting': 'stopped: sub-agent is not waiting', eligible: 'warming', off: 'off', busy: 'not warming: turn running', stale: 'stopped: stale wait', 'in-flight': 'poke in flight',
  'inventory-unknown': 'stopped: this Claude Code gives the Stop hook no background_tasks', 'nothing-pending': 'not warming: nothing tracked pending', ended: 'stopped: work ended',
  'usage-unknown': 'not warming: cache size unknown', 'usage-invalid': 'not warming: invalid cache usage or clock', small: 'not warming: context too small',
  '1h-unproven': 'not warming: 1h refresh unproven', 'cache-cold': 'not warming: cache cold', 'expiry-safety': 'not warming: too close to expiry',
  'wake-unknown': 'not warming: wake capability unknown', 'cannot-wake': 'not warming: work cannot wake chat', 'poke-limit': 'stopped: poke limit reached',
  imminent: 'not warming: work expected before expiry', budget: 'stopped: next warm exceeds budget', marginal: 'not warming: forecast saving marginal',
  'poke-failed': 'stopped: poke failed', 'timer-failed': 'stopped: timer failed', resumed: 'resumed: fresh tracked Stop required', idle: 'on, idle: waiting for tracked work',
};
const eq = (n: number): string => `${Math.round(n / 100) / 10}k-eq`;
export function formatLedger(ledger: BudgetLedger | null, session: SessionLedger): string {
  return `${ledger ? `${ledger.warms} warms · spent ≈ ${eq(ledger.spent)} / ${eq(ledger.allowance)} · protecting ≈ ${eq(ledger.protecting)} rewrite · ` : ''}session ${session.warms} warms, spent ≈ ${eq(session.spent)}, estimated net ≈ ${eq(session.estimatedNet)}${session.unknown ? ` (${session.unknown} unknown)` : ''}`;
}
export function formatState(view: StatusView): string {
  return `${prefix}${view.enabled ? 'on' : 'off'} (${view.source === 'launch' ? 'launch default' : 'session override'}) · ${reasons[view.reason]}${view.reason === 'poke-limit' ? limit(view.pokes) : ''}${view.detail ? ` (${view.detail})` : ''} [${view.reason}] · ${view.items.length ? `${label(view.items[0])}${view.items.length > 1 ? ` +${view.items.length - 1} more` : ''} · ${duration(view.now - Math.min(...view.items.map(i => i.firstSeenAt)))} · ETA unknown` : 'no current wait'} · ${view.context ?? 'unknown'} tokens · ${formatLedger(view.ledger, view.session)}${view.lastOutcome ? ` · last: ${formatOutcome(view.lastOutcome)}` : ''}${view.warnings?.length ? ' · ' + view.warnings.join(' · ') : ''}`;
}
type StateEnv = Partial<Record<'PROFESSOR_KEEPWARM_STATE_DIR' | 'XDG_STATE_HOME' | 'HOME', string>>;
/** The sessions directory: PROFESSOR_KEEPWARM_STATE_DIR, else XDG_STATE_HOME's, else HOME's. The writer takes only an absolute one, so a
 * relative value is skipped and named in `warning`; with none left the state file is off. */
export function stateDirectory(env: StateEnv): { dir: string; warning?: string } {
  const bad: string[] = [];
  const pick = (name: keyof StateEnv, suffix: string) => {
    const value = env[name]?.trim();
    if (!value) return undefined;
    if (value.startsWith('/')) return value + suffix;
    bad.push(name); return undefined;
  };
  const dir = pick('PROFESSOR_KEEPWARM_STATE_DIR', '') ?? pick('XDG_STATE_HOME', '/professor/keepwarm/sessions') ?? pick('HOME', '/.local/state/professor/keepwarm/sessions') ?? '';
  if (!bad.length && dir) return { dir };
  return { dir, warning: `state directory: ${bad.length ? bad.join(', ') + ' not absolute' : 'HOME unset'}; ${dir ? 'using ' + dir : 'session state off'}` };
}
/** Public v1 session projection. No task labels or sub-agent state leave this view. */
export function sessionState(view: StatusView, sessionId: string) {
  const reason = view.enabled ? view.reason : 'off';
  const state = reason === 'off' ? 'off' : ['eligible', 'in-flight'].includes(reason) && view.items.length > 0 ? 'warming' : ['poke-limit', 'budget', 'poke-failed', 'timer-failed', 'stale', 'ended'].includes(reason) ? 'stopped' : 'on';
  return { v: 1, sessionId, updatedAt: view.now, enabled: view.enabled, source: view.source, state, reason, pokes: view.pokes ?? null, nextAt: state === 'warming' && view.nextInMs > 0 ? view.now + view.nextInMs : null, protectingTokensEq: view.ledger?.protecting ?? null };
}
export function formatOutcome(outcome: ClosedLedger): string {
  return `kept warm across ${duration(outcome.elapsedMs)} · return read ${outcome.readPercent === null ? 'unknown' : outcome.readPercent.toFixed(1) + '%'} from cache · estimated net saved ≈ ${outcome.netSaved === null ? 'unknown' : eq(outcome.netSaved)}`;
}

/** The tool handoff-compaction registers; its name is the whole contract with that plugin. */
export const POKE_COMPACT_TOOL = 'mcp__handoff-compaction__handoff_compaction';
/** Whether a main-chat poke asks for a 1h compaction: the tool is callable now (`null`: the list failed), the main cache is not 1h already,
 * and `FORCE_PROMPT_CACHING_5M` does not pin it to 5m, where the compaction could never reach the hour and every poke would ask again. */
export function pokeCompact({ tools, ttl }: { tools: readonly string[] | null; ttl: TtlResolution }): boolean { return ttl.ttl !== '1h' && ttl.source !== 'force-5m' && !!tools?.includes(POKE_COMPACT_TOOL); }
export const size = (bytes: number): string => bytes < 1024 ? `${bytes} B` : bytes < 1048576 ? `${Math.round(bytes / 1024)} KB` : `${Math.round(bytes / 104857.6) / 10} MB`;
export const tokens = (n: number): string => n < 1000 ? `${n}` : `${Math.round(n / 1000)}k`;
/** One pending item as the poke lists it: its real id, its sanitized label and every fact known without the model. */
function bullet(i: PokeItem, now: number): string {
  const ago = (at: number) => `${duration(now - at)} ago`;
  const facts = [i.label || 'your background work', `pending ${duration(now - i.firstSeenAt)}`, ...(i.status ? [i.status] : []), ...(i.activeAt === undefined ? [] : [`last active ${ago(i.activeAt)}`]), ...(i.size === undefined ? [] : [`output ${size(i.size)}`]), ...(i.writtenAt === undefined ? [] : [`last written ${ago(i.writtenAt)}`]), ...(i.path ? [`\`${i.path}\``] : [])];
  return `- ${i.kind === 'monitor' ? 'Monitor' : i.kind} \`${i.id}\`: ${facts.join(', ')}`;
}
/** What the transcript shows of a main-chat poke whose full text went ahead as a note only the model reads. */
export const pokePrompt = (n: number, max: number): string => `Keep-warm poke ${n}/${max}: check what you wait on, as its note says.`;
/** The poke as the model reads it, the same in the main chat and a sub-agent: `compact` adds the 1h compaction line (`pokeCompact`), which a sub-agent's
 * poke never carries. */
export function pokeMessage({ n, max, now, context, items, compact }: { n: number; max: number; now: number; context: number; items: readonly PokeItem[]; compact: boolean }): string {
  return [
    `Keep-warm poke ${n}/${max}, ${tokens(context)} tokens: your prompt cache was about to expire, so this turn keeps it warm. Check the health of what you wait on:`,
    ...items.map(i => bullet(i, now)),
    'Take one cheap look per item, unless the facts above or an earlier poke already answer it: is it alive, moving and on the task you gave it? Read only the end of its file (`tail -c 1500`), never a whole output or transcript.',
    'Healthy: leave it alone. Stuck, failed, looping, off-task or pointless: act now (fix, message, restart or stop it) and say so. Start no new work and do not poll.',
    ...(compact ? ['If you will still be waiting at the next poke, call handoff_compaction with cache_1h: true before your line: the compaction rewrites the cache anyway, and the new cache lasts an hour instead of five minutes.'] : []),
    'End with one line, the last thing your reader sees: what you wait on, its state and what it brings back. Where your own instructions fix how a waiting reply looks, they win.',
  ].join('\n');
}
