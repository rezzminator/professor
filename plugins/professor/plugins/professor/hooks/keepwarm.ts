import type { EngineInterface, EventName, Hook, On, PluginOptions, Timer } from 'claude-code';
import { resolveKeepwarmOptions, type KeepwarmOptions } from '../src/cache/options';
import { resolveTtl, observeTtl, badTtl, type Ttl, type TtlResolution, type TtlEnv } from '../src/keepwarm/ttl';
import { fromStop, fromAgents, reconcile, ownedFromTool, warmReceipt, sanitizeLabel, firstSeen, type WaitItem, type EndedItem, type WaitSnapshot } from '../src/keepwarm/waits';
import { TTL_MS, WARM_1H, nextFireAt } from '../src/keepwarm/schedule';
import { budgetLedger, closeLedger, emptySessionLedger, recordWarm, recordOutcome, chargePoke, retake, pokeForecast, wakeForecast, type Usage, type WaitCharge, type SessionLedger, type ClosedLedger } from '../src/keepwarm/budget';
import { decideWarm, reseedSkip, type Decision, type ReasonCode } from '../src/keepwarm/decision';
import { parseControl, effectiveEnabled } from '../src/keepwarm/control';
import type { KeptWait } from '../contract';
import { keep, persist, restore, superseded, takeOver } from './keepwarm-store';
import { keptWait, requestAnchor, requestCounts, turnAnchor, type Anchor } from '../src/keepwarm/resume';
import { metaRow, remember, rowLevel, rowSays, type LogRow } from '../src/keepwarm/log';
import { retentionFailure, STATE_RETENTION_DAYS, stateRetentionArgv } from '../src/keepwarm/retention';
import { untilAborted } from '../src/abort';
import type { LogState } from './doors';
import { flushLog, keepwarmLogLine, plog } from './keepwarm-log';
import { endFlush, type FlushResult } from '../src/plugin-log';
import { compactedAnchor, compactFacts, compactOutcome, compactReset } from '../src/keepwarm/compact';
import { pokeKey, pokesFor, pokeSent, type PokeCount } from '../src/keepwarm/pokes';
import { outputPath, pokeItem, type PokeItem, type RosterAgent } from '../src/keepwarm/facts';
import { lookCard, lookSync, placePoke, registerKeepwarmLook, type Look } from './keepwarm-look';
import { pokeMessage, pokePrompt, pokeCompact, formatState, sessionState, stateDirectory, formatOutcome, type StatusView, type PokeLimit } from '../src/keepwarm/status';
type Episode = WaitCharge & { pending: boolean; items: WaitItem[]; known: boolean; started: number; originalExpiry: number; model: string; epoch: number; failed?: string };
/** The main chat's poke in flight: its text, the episode it serves and, once its turn started, that turn's id; `entered` once the submit
 * resolved, which Claude Code does when the poke's turn has started, so an unbound poke binds to the next main step. */
type Poke = { text: string; episode: Episode; sessionId: string; turnId?: string; entered?: boolean };
type WarmCharge = { a: SubState; epoch: number; at: number; text: string; wake: number; turnId?: string; episode: NonNullable<SubState['episode']>; sessionId: string; owner?: State };
/** `prefix` counts what a request in flight can no longer re-anchor: a compaction, a model switch, a session's end. `uncounted`: the last
 * step that reported no counts while no anchor stood; `why`: why no anchor stands; `outputs` and `activity`: each item's file and last act;
 * `restoring`: the session start under way, which `/keepwarm` waits out. */
export type State = { prefix: number; uncounted?: { at: number; model: string }; why?: string; outputs: Map<string, string>; activity: Map<string, number>; unsaved: Map<string, unknown>; roster: readonly RosterAgent[]; storing?: Promise<void>; restoring?: Promise<void>; kept: string; look: Look; stateDir: string; stateWarning?: string; stateWrites: Promise<void>; stateLast: string; charges: Map<string, WarmCharge>; subagents: Map<string, SubState>; options: KeepwarmOptions; config: Record<string, unknown>; ttlEnv: TtlEnv; ttl: TtlResolution; observed: Ttl | null; anchor: Anchor | null; override: boolean | null; busy: boolean; epoch: number; inFlight: boolean; poke?: Poke; pokes: PokeCount | null; timer?: Timer; episode: Episode | null; closing: Episode | null; seen: Map<string, number>; monitors: Set<string>; reason: ReasonCode; now: number; nextAt: number; id: string; session: SessionLedger; lastOutcome: ClosedLedger | null; log: LogState; instance: string; startedAt: number; claimedAt?: number; logError?: string; skippedWritten?: boolean; said?: Record<string, string>; ended?: EndedItem; detail?: string };
async function readOptionEnv($: EngineInterface) {
  return { PROFESSOR_KEEPWARM_SUBAGENTS: await $.env.get('PROFESSOR_KEEPWARM_SUBAGENTS'), PROFESSOR_KEEPWARM: await $.env.get('PROFESSOR_KEEPWARM'), PROFESSOR_KEEPWARM_MIN_CONTEXT: await $.env.get('PROFESSOR_KEEPWARM_MIN_CONTEXT'), PROFESSOR_KEEPWARM_MAX_POKES: await $.env.get('PROFESSOR_KEEPWARM_MAX_POKES'), PROFESSOR_KEEPWARM_SUBAGENT_MIN_CONTEXT: await $.env.get('PROFESSOR_KEEPWARM_SUBAGENT_MIN_CONTEXT'), PROFESSOR_KEEPWARM_LINE: await $.env.get('PROFESSOR_KEEPWARM_LINE') };
}
async function readTtlEnv($: EngineInterface): Promise<TtlEnv> { return { FORCE_PROMPT_CACHING_5M: await $.env.get('FORCE_PROMPT_CACHING_5M'), CLAUDE_CODE_PROMPT_CACHE_TTL: await $.env.get('CLAUDE_CODE_PROMPT_CACHE_TTL'), CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL: await $.env.get('CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL'), ENABLE_PROMPT_CACHING_1H: await $.env.get('ENABLE_PROMPT_CACHING_1H') }; }
const UNCACHED = 'the last response used no prompt cache';
const NO_REQUEST = 'no answered request seen since the plugin loaded';
function enabled(s: State) { return effectiveEnabled(s.options.enabled, s.override); }
const validUsage = (u: Usage | undefined): u is Usage => !!u && [u.input_tokens, u.output_tokens, u.cache_read_input_tokens, u.cache_creation_input_tokens].every(n => Number.isFinite(n) && n >= 0);
/** The main chat's count for the wait it stands at: its key is the sorted set of the episode's pending ids. */
function mainPokes(s: State): PokeLimit { return { count: pokesFor(s.pokes, pokeKey((s.episode?.items ?? []).map(i => i.id))).count, max: s.options.maxPokes }; }
function warnings(s: State): string[] {
  return [...(s.options.bad.length ? ['bad options: ' + s.options.bad.join(', ')] : []), ...badTtl(s.ttlEnv), ...(s.stateWarning ? [s.stateWarning] : []), ...(s.logError ? [s.logError] : [])];
}
export function view(s: State): StatusView {
  const e = s.episode;
  return { enabled: enabled(s), source: s.override === null ? 'launch' : 'session', reason: s.reason, pokes: mainPokes(s), items: (e?.items ?? []).map(i => ({ ...i, firstSeenAt: s.seen.get(i.id) ?? s.now })), now: s.now, warms: e?.warms ?? 0, nextInMs: s.nextAt - s.now, ttl: s.ttl.ttl, ttlSource: s.ttl.source, context: s.anchor?.context ?? null, ledger: e ? budgetLedger({ context: e.context, ttl: s.ttl.ttl, spent: e.spent, warms: e.warms }) : null, session: s.session, lastOutcome: s.lastOutcome, ...(s.reason === 'usage-unknown' ? { detail: s.why ?? NO_REQUEST } : s.reason === 'poke-failed' || s.reason === 'timer-failed' ? { detail: s.detail } : {}), warnings: warnings(s) };
}
/** The status line carries only problems (bad options, a failed log write); the warming state reaches a status line through the
 * session-state JSON and `/keepwarm status`. */
function paint($: EngineInterface, s: State) {
  $.ui.status(warnings(s).join(' · ') || undefined); publishState($, s);
}
/** Serialize immutable main-session snapshots; filesystem failures belong in the plugin debug log, never the chat. */
function publishState($: EngineInterface, s: State, remove = false) {
  if (s.id) { keep($, s); lookSync($, s); }
  if (!s.id || !s.stateDir) return;
  const path = `${s.stateDir}/${s.id}.json`, data = sessionState(view(s), s.id);
  const key = remove ? '' : JSON.stringify({ ...data, updatedAt: 0 });
  if (!remove && s.stateLast === key) return;
  s.stateLast = key;
  const argv = ['node', `${$.plugin.root}/hooks/keepwarm-state-file.mjs`, remove ? 'delete' : 'write', s.stateDir, s.id];
  s.stateWrites = s.stateWrites.then(async () => {
    const updatedAt = await $.clock.now();
    const result = await $.process.run([...argv, JSON.stringify({ ...data, updatedAt })], { timeoutMs: 10000 });
    if (result.exitCode !== 0) throw new Error(`exit ${result.exitCode}: ${result.stderr} ${result.stdout}`);
  }).catch(error => { s.stateLast = ''; $.ui.log(`keep-warm state ${path}: ${String(error)}`, { to: 'debug' }); });
}
function stopTimers(s: State) { s.timer?.cancel(); s.timer = undefined; }
/** Ends the episode. Its poke counter goes with it; a poke whose turn never started is no longer this plugin's to charge. */
/** Ends any wait; returns whether a wait on items or a poke stood. */
function cancel($: EngineInterface, s: State, reason: ReasonCode, closing = false): boolean {
  const stood = !!s.episode?.items.length || !!s.poke;
  ++s.epoch; stopTimers(s); s.nextAt = 0;
  if (closing && s.episode?.warms) s.closing ??= s.episode;
  if (s.poke && !s.poke.turnId) { s.poke.episode.pending = false; s.poke = undefined; s.inFlight = false; }
  s.episode = null; s.pokes = null; s.reason = reason; $.ui.status(undefined); publishState($, s);
  return stood;
}
/** A decision row: an error row for a failed poke, timer or inventory, else info; it never reaches the screen; the session state shows a stop. */
function log($: EngineInterface, s: State, event: string, reason = s.reason, usage?: Usage, episode = s.episode, row?: LogRow, extra?: Partial<LogRow>, standing = true) {
  const r = metaRow({ ...(row ?? { at: s.now, ...(s.anchor ? { anchorAt: s.anchor.at } : {}), event, epoch: episode?.epoch ?? s.epoch, items: episode?.items ?? [], ttl: s.ttl.ttl, ttlSource: s.ttl.source, context: episode?.context ?? s.anchor?.context ?? null, spent: episode?.spent ?? 0, reason, ...(usage ? { usage } : {}), ...(episode ? { ledger: budgetLedger({ context: episode.context, ttl: s.ttl.ttl, spent: episode.spent, warms: episode.warms }), warms: episode.warms, pokes: { count: pokesFor(s.pokes, pokeKey(episode.items.map(i => i.id))).count, max: s.options.maxPokes } } : {}), session: s.session }), ...extra });
  const said = rowSays(r), level = rowLevel(r, { standing, skippedWritten: !!s.skippedWritten, last: said ? s.said?.[said.thread] : undefined });
  remember(s.said ??= {}, r, level); if (level === null) return;
  if (r.event === 'compact' && r.outcome === 'skipped') s.skippedWritten = true;
  plog($, s, level, r.event, r.reason ? `${r.event}: ${r.reason}` : r.event, 'hooks/keepwarm.ts#log', { ...r }, false);
}
function logFlushed(s: State, result: FlushResult, enabled: boolean): string | null | undefined {
  // A dropped row may be one a thread remembers: forget all, so the next of each is written.
  if (result.lost > 0) { s.said = undefined; s.skippedWritten = false; }
  const warning = result.screen !== undefined ? keepwarmLogLine(result.screen) : enabled && result.held === 0 ? undefined : s.logError;
  if (s.logError === warning) return;
  s.logError = warning;
  return s.id ? warnings(s).join(' · ') || null : undefined;
}
/** Deletes the session state files untouched past the retention, this session's spared; unawaited, so session start never waits on it. */
function retainStates($: EngineInterface, s: State) {
  const argv = stateRetentionArgv(s.stateDir, s.id); if (!argv) return;
  void $.process.run(argv, { cwd: '/', timeoutMs: 10_000 }).then((out) => { const failure = retentionFailure(out); if (failure !== undefined) throw new Error(failure); })
    .catch((error: unknown) => plog($, s, 'warning', 'retention-failed', `deleting session state files older than ${STATE_RETENTION_DAYS} days failed: ${error instanceof Error ? error.message : String(error)}; they stay until the next session start`, 'hooks/keepwarm.ts#retainStates'));
}
function queueLog($: EngineInterface, s: State, event: string, standing = true) { try { log($, s, event, s.reason, undefined, s.episode, undefined, undefined, standing); } catch (error) { $.ui.toast(`keep-warm · logging failed (${String(error)})`); } }
function decision(s: State, epoch: number, fault?: 'poke-failed' | 'timer-failed'): Decision {
  const e = s.episode, ledger = e ? budgetLedger({ context: e.context, ttl: s.ttl.ttl, spent: e.spent, warms: e.warms }) : null;
  return decideWarm({ fault: fault ?? (e?.failed ? 'poke-failed' : undefined), enabled: enabled(s), busy: s.busy, currentEpoch: s.epoch === epoch, inFlight: s.inFlight, known: e?.known ?? false, context: s.anchor?.context ?? null, minContext: s.options.minContext, lastSendAt: s.anchor?.at ?? null, now: s.now, ttl: s.ttl.ttl, warm1h: WARM_1H, items: (e?.items ?? []).map(i => ({ id: i.id, expectedBackAt: null, wake: ['agent', 'command', 'monitor', 'workflow'].includes(i.kind) ? 'yes' : 'unknown' })), ...(s.ended ? { endedId: s.ended.item.id } : {}), pokes: mainPokes(s), spent: e?.spent ?? 0, forecast: pokeForecast({ context: s.anchor?.context ?? 0, tail: s.anchor?.tail ?? 0, items: e?.items.length ?? 0, previous: e?.lastPoke ?? null }), saved: ledger?.allowance ?? 0 });
}
/** Sizes the wait where no request did: a compacted conversation as Claude Code breaks it down now (its count may leave the system prompt
 * out, so the larger stands), and a request that reported no counts as Claude Code last measured it. An unknown one stays unknown. */
async function measure($: EngineInterface, s: State) {
  const anchor = s.anchor, sent = s.uncounted;
  if (anchor ? !anchor.compacted : !sent) return;
  try {
    const { context } = await $.session.usage(anchor ? { breakdown: 'summary' } : undefined), size = anchor ? context.breakdown?.totalTokens : context.tokens;
    if (s.anchor !== anchor || typeof size !== 'number' || !Number.isFinite(size) || size <= 0) return;
    if (anchor) s.anchor = { ...anchor, context: Math.max(anchor.context, size) };
    else if (sent) { const { ttl, source } = resolveTtl(s.ttlEnv, s.observed); s.anchor = { at: sent.at, context: size, tail: 0, model: sent.model, ttl, ttlSource: source }; }
  } catch (error) { plog($, s, 'warning', 'measure-failed', `measuring the context failed (${String(error)})`, 'hooks/keepwarm.ts#measure'); }
}
/** The main chat's wait from now on these items: its episode continues (a Stop after its own poke) or starts, and its poke is armed;
 * the one door for a Stop and a plugin reload's rediscovery. */
async function waitOn($: EngineInterface, s: State, snapshot: WaitSnapshot, previous: Episode | null, epoch: number) {
  if (snapshot.known) s.seen = firstSeen(snapshot.items, s.seen, s.now); s.ended = snapshot.ended?.[0]; s.ttlEnv = await readTtlEnv($); await measure($, s); if (s.epoch !== epoch) return;
  // The cache lives as long as its last request asked for, whatever the variables say since.
  s.ttl = s.anchor ? { ttl: s.anchor.ttl, source: s.anchor.ttlSource } : resolveTtl(s.ttlEnv, s.observed);
  // The same episode continues across its pokes' Stops, keeping its spend, its last poke and any failure; a changed id set is a fresh key.
  if (previous) Object.assign(previous, { items: snapshot.items, known: snapshot.known, epoch, ...(previous.compacted && s.anchor ? { context: s.anchor.context } : {}) });
  s.episode = previous ?? { pending: false, items: snapshot.items, known: snapshot.known, started: s.now, originalExpiry: (s.anchor?.at ?? s.now) + TTL_MS[s.ttl.ttl], context: s.anchor?.context ?? 0, model: s.anchor?.model ?? '', spent: 0, warms: 0, epoch, lastPoke: null, compacted: !!s.anchor?.compacted };
  await arm($, s, epoch);
}
/** Arms a wait no Stop will: the main chat sits idle after a plugin reload dropped its episode, or after a turn that ended without a Stop.
 * It is the wait `kept` through the reload, with its pokes and spend, less every item the live agent list says ended, and every running
 * agent the main loop spawned. A turn still running arms the main wait at its own Stop; the sub-agents' waits stand either way. An agent
 * list that cannot be read ends no kept item. */
async function rediscover($: EngineInterface, s: State, where: string, kept: KeptWait | null = null) {
  const skip = (why: string) => plog($, s, 'debug', 'reseed-skipped', `no wait rediscovered: ${why}`, where, { reason: why });
  const why = reseedSkip({ anchor: !!s.anchor || !!kept || where !== START, enabled: enabled(s) }); if (why) { skip(why); return; }
  const busy = !!kept?.busy, id = s.id, epoch = busy ? s.epoch : ++s.epoch, gone = () => busy ? s.id !== id : s.epoch !== epoch; let agents: Awaited<ReturnType<EngineInterface['agent']['list']>> | undefined, found: ReturnType<typeof fromAgents> = { items: [], started: new Map() };
  try { const listed = await $.agent.list(); found = fromAgents(listed); agents = listed; }
  catch (error) { if (gone()) return; $.ui.toast(`keep-warm · agent-list-failed (${String(error)})`); queueLog($, s, 'agent-list-failed'); if (!kept) return; }
  if (gone()) return;
  const still = agents ? reconcile(kept?.items ?? [], agents, true).items : kept?.items as WaitItem[];
  const items = [...still, ...found.items.filter(i => !still.some(other => other.id === i.id))];
  const subagents = (kept?.subagents ?? []).filter(k => !agents || agents.some(agent => agent.id === k.id));
  const none = reseedSkip({ anchor: true, enabled: true, busy, items: items.length + subagents.length }); if (none) skip(none);
  if (none === 'nothing-pending') return;
  s.now = await $.clock.now(); if (gone()) return;
  // Each item counts as pending since its agent started or the wait first saw it, not since the reload.
  // The claim stands an older copy of this plugin, whose timer outlives the reload, down at its fire.
  if (s.epoch === epoch) s.seen = new Map([...found.started, ...kept?.seen ?? []]); if (where === START) { s.claimedAt = s.now; persist($, s); }
  for (const k of subagents) {
    const a = subState(s, k.id); Object.assign(a, { anchor: k.anchor, observed: k.observed, owned: new Map(k.owned.map(i => [i.id, i])), seen: new Map(k.seen), pokes: k.pokes, episode: k.episode, ...(k.anchor ? { ttl: { ttl: k.anchor.ttl, source: k.anchor.ttlSource } } : {}) });
    await armSub($, s, a);
  }
  if (busy || s.epoch !== epoch || !items.length) return;
  s.pokes = kept?.pokes ?? null;
  const e = still.length ? kept?.episode : null;
  await waitOn($, s, { known: true, items }, e ? { ...e, pending: false, items, known: true, epoch } : null, epoch);
}
const START = 'hooks/keepwarm.ts#session.start';
function refuse($: EngineInterface, s: State, d: Decision) { stopTimers(s); s.reason = d.reason; s.detail = d.reason === 'poke-failed' ? s.episode?.failed ?? s.detail : d.itemId; paint($, s); }
async function arm($: EngineInterface, s: State, epoch: number) {
  const now = await $.clock.now(); if (s.epoch !== epoch) return; s.now = now;
  const d = decision(s, epoch); s.reason = d.reason;
  queueLog($, s, 'decision');
  if (d.action !== 'warm' || !s.anchor) { refuse($, s, d); return; }
  s.nextAt = nextFireAt({ lastSendAt: s.anchor.at, ttl: s.ttl.ttl });
  try {
    s.timer = $.clock.after(Math.max(0, s.nextAt - s.now), () => { void fire($, s, epoch); });
    paint($, s);
  } catch (error) { s.reason = decision(s, epoch, 'timer-failed').reason; s.detail = String(error); stopTimers(s); paint($, s); log($, s, 'stop'); }
}
/** Each pending item with what Claude Code's roster and the disk say of it; what cannot be read is left out of the poke. */
async function pokeItems($: EngineInterface, s: State, items: readonly WaitItem[], seen: ReadonlyMap<string, number>, agents: readonly RosterAgent[]): Promise<PokeItem[]> {
  return Promise.all(items.map(async item => {
    const path = s.outputs.get(item.id); let file: Awaited<ReturnType<EngineInterface['fs']['stat']>> | undefined;
    if (path) try { file = await $.fs.stat(path); } catch (error) { plog($, s, 'debug', 'output-stat-failed', `an item's output file could not be read (${String(error)})`, 'hooks/keepwarm.ts#pokeItems', { id: item.id }); }
    return pokeItem({ item, firstSeenAt: seen.get(item.id) ?? s.now, agent: agents.find(agent => agent.id === item.id), seenActiveAt: s.activity.get(item.id), path, file });
  }));
}
/** The tool names the model can call now; a failed list is one warning row and `null`, never a held poke. */
async function pokeTools($: EngineInterface, s: State): Promise<string[] | null> {
  try { return (await $.tool.list()).map(t => t.name); }
  catch (error) { plog($, s, 'warning', 'tool-list-failed', 'tool list failed; the poke goes without its compaction line', 'hooks/keepwarm.ts#fire', { error: String(error) }); return null; }
}
/** A poke that never entered: no poke was sent, so its count is given back, and the episode stops on the failure without retrying. */
function failPoke($: EngineInterface, s: State, e: Episode, text: string, before: PokeCount | null, detail: string) {
  if (s.poke?.text === text && !s.poke.turnId) { s.poke = undefined; s.inFlight = false; e.pending = false; }
  e.failed = detail;
  if (s.episode !== e) return;
  s.pokes = before; s.reason = 'poke-failed'; s.detail = detail; stopTimers(s); paint($, s); log($, s, 'stop');
}
async function fire($: EngineInterface, s: State, epoch: number) {
  const e = s.episode;
  if (!e || s.epoch !== epoch) return;
  s.timer = undefined;
  try {
    s.now = await $.clock.now(); if (s.epoch !== epoch) return;
    if (await superseded($, s)) { if (s.epoch === epoch) { ++s.epoch; s.episode = null; s.pokes = null; plog($, s, 'debug', 'superseded', 'a reloaded copy claimed this wait; this copy sends no poke', 'hooks/keepwarm.ts#fire'); } return; }
    let agents: RosterAgent[] = [];
    try { agents = await $.agent.list(); if (s.epoch !== epoch) return; const refined = reconcile(e.items, agents); e.items = refined.items; s.ended = refined.ended[0]; }
    catch (error) { if (s.epoch !== epoch) return; $.ui.toast(`keep-warm · agent-list-failed (${String(error)})`); queueLog($, s, 'agent-list-failed'); }
    const now = await $.clock.now(); if (s.epoch !== epoch) return; s.now = now;
    const d = decision(s, epoch); s.reason = d.reason; queueLog($, s, 'decision');
    if (d.action !== 'warm') { refuse($, s, d); return; }
    const tools = await pokeTools($, s), items = await pokeItems($, s, e.items, s.seen, agents); if (s.epoch !== epoch) return;
    const before = s.pokes; s.pokes = pokeSent(s.pokes, pokeKey(e.items.map(i => i.id)));
    const text = pokeMessage({ n: s.pokes.count, max: s.options.maxPokes, now: s.now, context: s.anchor?.context ?? e.context, compact: pokeCompact({ tools, ttl: s.ttl }), items });
    const shown = { count: s.pokes.count, max: s.options.maxPokes, context: s.anchor?.context ?? e.context, now: s.now, items, text };
    const prompt = await placePoke($, s, shown, () => s.epoch === epoch) ? pokePrompt(shown.count, shown.max) : text;
    if (s.epoch !== epoch) return;
    s.poke = { text: prompt, episode: e, sessionId: s.id }; s.inFlight = true; e.pending = true; queueLog($, s, 'admit'); s.reason = 'in-flight'; paint($, s);
    // A real prompt in the main chat, framed as this plugin's message; its turn settles at `turn.complete`, which re-arms.
    let result: Awaited<ReturnType<EngineInterface['prompt']['submit']>>;
    try { result = await $.prompt.submit({ text: prompt }); }
    catch (error) { failPoke($, s, e, prompt, before, `threw: ${String(error).replace(/^Error: /, '')}`); return; }
    if (typeof result.drop === 'string') failPoke($, s, e, prompt, before, `dropped: ${result.drop}`);
    else if (s.poke?.text === prompt && !s.poke.turnId) s.poke.entered = true;
  } catch (error) { if (s.epoch === epoch) { s.reason = decision(s, epoch, 'poke-failed').reason; s.detail = `admission failed: ${String(error)}`; stopTimers(s); paint($, s); log($, s, 'stop'); } }
}
/** The poke's own turn ended: its real usage is charged once, and the wait continues unless the turn failed. */
async function settlePoke($: EngineInterface, s: State, p: Poke, usage: Usage | undefined, reason: string) {
  const ep = p.episode; s.poke = undefined; s.inFlight = false; ep.pending = false;
  if (p.sessionId !== s.id) return;
  s.now = await $.clock.now();
  if (!validUsage(usage)) ep.failed = 'usage unknown';
  else { chargePoke(ep, usage, s.ttl.ttl); s.session = recordWarm(s.session, usage); log($, s, 'poke', reason === 'answer' ? 'eligible' : 'poke-failed', usage, ep); }
  if (reason !== 'answer') ep.failed ??= reason;
  persist($, s);
  // A wait that began while the poke ran (a prompt typed over it) was held for it, so it is armed here too.
  if (s.episode && (s.reason === 'in-flight' || (s.episode === ep && ep.failed))) await arm($, s, s.epoch);
}
type SubEpisode = WaitCharge & { started: number; wakes: number };
/** `reason`: why the wait it stands at is not armed. */
export type SubState = { id: string; epoch: number; prefix: number; reason?: ReasonCode; why?: string; nextAt?: number; anchor: Anchor | null; observed: Ttl | null; ttl: TtlResolution; owned: Map<string, WaitItem>; seen: Map<string, number>; pokes: PokeCount | null; parentContext: number | null; episode: SubEpisode | null; timer?: Timer; guard?: Timer; pending?: { text: string; turnId?: string }; requestTurn?: string };
const subKey = (a: SubState) => pokeKey([...a.owned.keys()]);
export const subPokes = (s: State, a: SubState): PokeLimit => ({ count: pokesFor(a.pokes, subKey(a)).count, max: s.options.maxPokes });
export const subLabel = (a: SubState): string => sanitizeLabel(a.owned.values().next().value?.label ?? 'your background work');
const subLimited = (s: State, a: SubState) => !a.episode && !!a.pokes && a.pokes.key === subKey(a) && a.pokes.count >= s.options.maxPokes;
function subStatus(s: State): string {
  const agents = [...s.subagents.values()].filter(a => a.episode || subLimited(s, a));
  return ` · sub-agents ${agents.length}` + agents.map(a => { const label = subLabel(a), c = subPokes(s, a).count; return a.episode ? ` · ${label}: ${a.episode.warms} warms, pokes ${c}/${s.options.maxPokes}, spent ≈ ${Math.round(a.episode.spent / 100) / 10}k-eq` : ` · ${label}: poke limit reached ${c}/${s.options.maxPokes}`; }).join('');
}
function subState(s: State, id: string): SubState {
  let a = s.subagents.get(id);
  if (!a) { a = { id, epoch: 0, prefix: 0, anchor: null, observed: null, ttl: resolveTtl(s.ttlEnv, null, 'subagent'), owned: new Map(), seen: new Map(), pokes: null, parentContext: null, episode: null }; s.subagents.set(id, a); }
  return a;
}
function own(a: SubState, item: WaitItem, now: number) { a.owned.set(item.id, item); if (!a.seen.has(item.id)) a.seen.set(item.id, now); }
function endSub(s: State, a: SubState, forget = false) { ++a.epoch; a.timer?.cancel(); a.guard?.cancel(); a.timer = undefined; a.guard = undefined; a.pending = undefined; a.episode = null; a.requestTurn = undefined; a.reason = undefined; if (forget) { a.owned.clear(); a.seen.clear(); a.anchor = null; a.pokes = null; } }
/** Real activity in a sub-agent: its wait ends and its poke counter starts over. */
function activeSub(s: State, a: SubState) { endSub(s, a); a.pokes = null; }
function departSubs(s: State) { const owner = { ...s }; for (const c of s.charges.values()) if (c.sessionId === s.id && !c.owner) c.owner = owner; }
function endSubs(s: State) { for (const a of s.subagents.values()) endSub(s, a, true); s.subagents.clear(); }
function logSub($: EngineInterface, s: State, a: SubState, event: string, reason: ReasonCode, usage?: Usage, e = a.episode, standing = true) {
  log($, s, event, reason, usage, null, { kind: 'subagent', agentId: a.id, at: s.now, event, reason, epoch: a.epoch, items: [...a.owned.values()], ttl: a.ttl.ttl, ttlSource: a.ttl.source, context: e?.context ?? a.anchor?.context ?? null, ...(a.anchor ? { anchorAt: a.anchor.at } : {}), spent: e?.spent ?? 0, warms: e?.warms ?? 0, pokes: { count: pokesFor(a.pokes, subKey(a)).count, max: s.options.maxPokes }, ...(usage ? { usage } : {}), ...(e ? { ledger: budgetLedger({ context: e.context, ttl: a.ttl.ttl, spent: e.spent, warms: e.warms }) } : {}) }, undefined, standing);
}
/** The parent turn a sub-agent poke wakes: Claude Code hands the spawning parent an interim notification for it. */
function subWake(s: State, a: SubState): number { return wakeForecast({ parentContext: a.parentContext ?? s.anchor?.context ?? a.anchor?.context ?? 0 }); }
function subDecision(s: State, a: SubState, epoch: number, status: string): Decision {
  const e = a.episode, anchor = a.anchor;
  return decideWarm({ agentStatus: status, enabled: enabled(s) && s.options.subagents, busy: false, currentEpoch: a.epoch === epoch, inFlight: s.charges.has(a.id), known: true, context: anchor?.context ?? null, minContext: s.options.subagentMinContext, lastSendAt: anchor?.at ?? null, now: s.now, ttl: a.ttl.ttl, warm1h: WARM_1H, items: [...a.owned.values()].map(i => ({ id: i.id, expectedBackAt: null, wake: 'yes' })), pokes: { count: pokesFor(a.pokes, subKey(a)).count, max: s.options.maxPokes }, spent: (e?.spent ?? 0) + (e?.wakes ?? 0), forecast: pokeForecast({ context: anchor?.context ?? 0, tail: anchor?.tail ?? 0, items: a.owned.size, previous: e?.lastPoke ?? null }) + subWake(s, a), saved: e ? budgetLedger({ context: e.context, ttl: a.ttl.ttl, spent: e.spent, warms: e.warms }).allowance : 0 });
}
async function subRoster($: EngineInterface, s: State, a: SubState, epoch: number) {
  const agents = await $.agent.list();
  if (a.epoch !== epoch || s.subagents.get(a.id) !== a) return 'unknown';
  for (const child of agents) if (child.parentId === a.id && !['completed', 'failed', 'killed'].includes(child.status)) own(a, { id: child.id, kind: 'agent', label: sanitizeLabel(child.description) }, s.now);
  const refined = reconcile([...a.owned.values()], agents, true); a.owned = new Map(refined.items.map(i => [i.id, i]));
  const self = agents.find(agent => agent.id === a.id), parent = self?.parentId ? s.subagents.get(self.parentId)?.anchor : undefined;
  a.parentContext = parent?.context ?? null; s.roster = agents;
  return self?.status ?? 'unknown';
}
async function armSub($: EngineInterface, s: State, a: SubState) {
  if (!a.episode || a.pending || a.timer) return;
  const epoch = a.epoch;
  try {
    const status = await subRoster($, s, a, epoch); s.now = await $.clock.now(); if (a.epoch !== epoch) return;
    const d = subDecision(s, a, epoch, status); logSub($, s, a, 'decision', d.reason);
    if (d.action !== 'warm' || !a.anchor) { endSub(s, a); a.reason = d.reason; publishState($, s); return; }
    a.nextAt = nextFireAt({ lastSendAt: a.anchor.at, ttl: a.ttl.ttl });
    a.timer = $.clock.after(Math.max(0, a.nextAt - s.now), () => { void fireSub($, s, a, epoch); }); publishState($, s);
  } catch (error) { $.ui.toast(`keep-warm · sub-agent admission failed (${String(error)})`); if (a.epoch === epoch) { logSub($, s, a, 'stop', 'inventory-unknown'); endSub(s, a); } }
}
const SETTLE_MS = 600000;
/** Ends a sub-agent's wait whose poke is still unanswered, unless the agent is at work: that turn's end settles it. */
async function unsettled($: EngineInterface, s: State, a: SubState, epoch: number) {
  let agents: RosterAgent[] = [];
  try { agents = await $.agent.list(); } catch (error) { plog($, s, 'warning', 'agent-list-failed', `the agent list could not be read (${String(error)})`, 'hooks/keepwarm.ts#unsettled', { agentId: a.id }); return; }
  if (a.epoch !== epoch || !a.pending || agents.some(agent => agent.id === a.id && agent.status === 'running')) return;
  plog($, s, 'warning', 'sub-agent-poke-unsettled', 'sub-agent poke did not settle; episode stopped', 'hooks/keepwarm.ts#unsettled', { agentId: a.id }); endSub(s, a);
}
async function fireSub($: EngineInterface, s: State, a: SubState, epoch: number) {
  if (a.epoch !== epoch || !a.episode) return; a.timer = undefined;
  const before = a.pokes;
  try {
    if (await superseded($, s)) { if (a.epoch === epoch) { ++a.epoch; a.episode = null; plog($, s, 'debug', 'superseded', 'a reloaded copy claimed this wait; this copy sends no poke', 'hooks/keepwarm.ts#fireSub', { agentId: a.id }); } return; }
    if (a.epoch !== epoch) return;
    // The roster is checked again at the send boundary, not reused from arming.
    const status = await subRoster($, s, a, epoch); s.now = await $.clock.now(); if (a.epoch !== epoch) return;
    const d = subDecision(s, a, epoch, status);
    if (d.action !== 'warm') { logSub($, s, a, 'stop', d.reason); endSub(s, a); a.reason = d.reason; publishState($, s); return; }
    const items = await pokeItems($, s, [...a.owned.values()], a.seen, s.roster); if (a.epoch !== epoch) return;
    a.pokes = pokeSent(a.pokes, subKey(a));
    const text = pokeMessage({ n: a.pokes.count, max: s.options.maxPokes, now: s.now, context: a.anchor?.context ?? a.episode!.context, compact: false, items });
    a.pending = { text }; s.charges.set(a.id, { a, epoch, at: s.now, text, wake: subWake(s, a), episode: a.episode!, sessionId: s.id });
    // A poke's turn checks each item, so it may run for minutes; its own requests keep the cache warm meanwhile.
    a.guard = $.clock.every(SETTLE_MS, () => { void unsettled($, s, a, epoch); });
    try { logSub($, s, a, 'admit', d.reason); } catch (error) { $.ui.toast(`keep-warm · sub-agent log failed (${String(error)})`); }
    const sent = await $.session.send({ to: { agentId: a.id }, text });
    if (!sent.isDelivered && a.epoch === epoch) { s.charges.delete(a.id); a.pokes = before; $.ui.toast(`keep-warm · sub-agent send refused (${sent.reason})`); logSub($, s, a, 'stop', 'poke-failed'); endSub(s, a); }
  } catch (error) { if (s.charges.get(a.id)?.epoch === epoch && !s.charges.get(a.id)?.turnId) { s.charges.delete(a.id); a.pokes = before; } $.ui.toast(`keep-warm · sub-agent send failed (${String(error)})`); if (a.epoch === epoch) { logSub($, s, a, 'stop', 'poke-failed'); endSub(s, a); } }
}
async function completeSub($: EngineInterface, s: State, a: SubState, turnId: string, usage: Usage | undefined, ok: boolean) {
  const charge = s.charges.get(a.id);
  if (charge?.turnId === turnId) {
    s.charges.delete(a.id);
    const e = charge.episode, active = a.epoch === charge.epoch && s.subagents.get(a.id) === a && !!a.pending;
    const owner = charge.owner ?? s; owner.now = s.now;
    if (active) { a.guard?.cancel(); a.guard = undefined; a.pending = undefined; }
    if (!validUsage(usage)) { logSub($, owner, a, 'stop', 'usage-unknown', undefined, e); if (active) endSub(s, a); return; }
    if (e.compacted && a.anchor) retake(e, a.anchor.context, usage);
    const carried = chargePoke(e, usage, a.ttl.ttl); e.wakes += charge.wake; owner.session = recordWarm(owner.session, usage);
    logSub($, owner, a, 'warm', ok ? 'eligible' : 'poke-failed', usage, e); persist($, owner);
    if (!active) return;
    if (!ok || !a.anchor || usage.cache_read_input_tokens + carried < e.context * 0.9) { const reason = ok ? 'cache-cold' : 'poke-failed'; logSub($, s, a, 'stop', reason); endSub(s, a); a.reason = reason; publishState($, s); return; }
  } else if (!a.episode && a.anchor && a.requestTurn === turnId && a.owned.size && enabled(s) && s.options.subagents) {
    a.episode = { started: s.now, context: a.anchor.context, spent: 0, warms: 0, wakes: 0, lastPoke: null, compacted: !!a.anchor.compacted };
  } else return;
  await armSub($, s, a);
}

/** `off` ends every wait; `on` arms the main wait already standing at once and keeps every sub-agent's, never waiting for another Stop. */
async function toggle($: EngineInterface, s: State, on: boolean) {
  s.override = on; s.now = await $.clock.now();
  if (!on) { endSubs(s); cancel($, s, 'off'); }
  else if (s.episode && !s.busy) { stopTimers(s); await arm($, s, s.epoch); }
  else if (s.reason === 'off') s.reason = 'idle';
  log($, s, on ? 'on' : 'cancel'); paint($, s);
}
type HookArgs<E extends EventName> = Parameters<Hook<E>>;

export function keepwarmState(options: PluginOptions, log: LogState): State {
  const s: State = { stateDir: '', stateWrites: Promise.resolve(), stateLast: '', charges: new Map(), subagents: new Map(), options: resolveKeepwarmOptions(options, {}), config: options, ttlEnv: {}, ttl: { ttl: '5m', source: 'assumed' }, observed: null, anchor: null, override: null, busy: false, epoch: 0, inFlight: false, pokes: null, episode: null, closing: null, seen: new Map(), monitors: new Set(), reason: 'idle', now: 0, nextAt: 0, id: '', session: emptySessionLedger(), lastOutcome: null, log, prefix: 0, outputs: new Map(), activity: new Map(), unsaved: new Map(), roster: [], kept: '', look: { cards: new Map(), drawn: '', failed: new Set() }, instance: crypto.randomUUID(), startedAt: 0 };
  log.onFlush = (result, enabled) => logFlushed(s, result, enabled);
  return s;
}

export async function keepwarmSessionStart($: EngineInterface, e: HookArgs<'session.start'>[1], next: HookArgs<'session.start'>[2], s: State) { s.restoring = startSession($, s); await s.restoring; return next(e); }
async function startSession($: EngineInterface, s: State): Promise<void> {
  let held: unknown; try { held = (await $.state.get({ plugin: 'professor', key: 'wait' })).value; } catch (error) { plog($, s, 'warning', 'kept-wait-unread', `reading the wait kept through a reload failed (${String(error)})`, START); }
  ++s.prefix; s.why = undefined; s.uncounted = undefined; s.outputs.clear(); s.activity.clear(); s.kept = '';
  departSubs(s); endSubs(s); cancel($, s, 'idle'); s.poke = undefined; s.inFlight = false; s.override = null; s.anchor = null; s.observed = null; s.busy = false; s.closing = null; s.seen.clear(); s.monitors.clear(); s.session = emptySessionLedger(); s.lastOutcome = null; s.skippedWritten = false; s.claimedAt = undefined;
  s.options = resolveKeepwarmOptions(s.config, await readOptionEnv($)); s.ttlEnv = await readTtlEnv($); s.ttl = resolveTtl(s.ttlEnv, null); s.id = await $.session.id(); s.now = await $.clock.now(); s.startedAt = s.now;
  const state = stateDirectory({ PROFESSOR_KEEPWARM_STATE_DIR: await $.env.get('PROFESSOR_KEEPWARM_STATE_DIR'), XDG_STATE_HOME: await $.env.get('XDG_STATE_HOME'), HOME: await $.env.get('HOME') }); s.stateDir = state.dir; s.stateWarning = state.warning; s.stateLast = '';
  await $.command.register({ name: 'keepwarm', description: 'Control warming — /keepwarm [on|off|status] for this chat only; no argument shows state and spend.', argumentHint: '[on|off|status]', immediate: true });
  const kept = keptWait(held, s.id); await restore($, s, true); retainStates($, s);
  if (kept) takeOver(s, kept);
  if (s.options.bad.length) plog($, s, 'error', 'bad-options', `bad options: ${s.options.bad.join(', ')}`, 'hooks/keepwarm.ts#session.start', { bad: s.options.bad });
  log($, s, 'LOADED'); paint($, s); await rediscover($, s, START, kept);
}
export async function keepwarmPromptSubmit($: EngineInterface, e: HookArgs<'prompt.submit'>[1], next: HookArgs<'prompt.submit'>[2], s: State) {
  // This plugin's own poke is not activity: its turn runs, and the wait continues after it.
  if (e.origin?.kind === 'plugin' && s.poke && e.text === s.poke.text) {
    stopTimers(s); s.busy = true; const own = s.poke, result = await next(e);
    if (result.drop !== undefined && s.poke === own) s.busy = false;
    return result;
  }
  const { episode, pokes, closing } = s, wasIdle = !s.busy && !s.inFlight, stood = cancel($, s, 'busy', true), epoch = s.epoch; s.busy = true; queueLog($, s, 'cancel', stood);
  const result = await next(e);
  // A prompt another hook refused starts no turn: the wait it ended goes on as it was.
  if (result.drop !== undefined && wasIdle && s.epoch === epoch) {
    s.busy = false; s.pokes = pokes; s.closing = closing;
    if (episode) { s.now = await $.clock.now(); if (s.epoch === epoch) await waitOn($, s, { known: episode.known, items: episode.items }, episode, epoch); }
  }
  return result;
}
export async function* keepwarmTurnStep($: EngineInterface, e: HookArgs<'turn.step'>[1], next: HookArgs<'turn.step'>[2], s: State) {
  if (e.agentId) {
    const charge = s.charges.get(e.agentId), a = charge?.turnId === e.turnId ? charge.a : subState(s, e.agentId), prefix = a.prefix, sentAt = await $.clock.now(), previous = a.anchor;
    a.requestTurn = e.turnId; s.activity.set(a.id, sentAt); s.ttlEnv = await readTtlEnv($); const result = yield* next(e), u = result.usage, counts = requestCounts(u);
    s.now = await $.clock.now(); s.activity.set(a.id, s.now);
    if (a.prefix !== prefix || s.subagents.get(a.id) !== a) return result;
    if (u && counts === 'cached') {
      if (previous && !previous.compacted) a.observed = observeTtl({ gapMs: sentAt - previous.at, read: u.cache_read_input_tokens, prevContext: previous.context }) ?? a.observed;
      a.ttl = resolveTtl(s.ttlEnv, a.observed, 'subagent'); a.anchor = requestAnchor(u, sentAt, a.ttl); if (a.episode) retake(a.episode, a.anchor.context, u);
    } else if (counts === 'uncached') { a.anchor = null; a.why = UNCACHED; }
    logSub($, s, a, 'step', a.anchor ? 'eligible' : 'usage-unknown', undefined, a.episode, !!a.episode); return result;
  }
  // A step of the poke's own turn re-anchors the wait; any other main step is real activity and ends it.
  const poking = !!s.poke && (s.poke.turnId === e.turnId || !s.poke.turnId && !!s.poke.entered);
  // A step that ended no wait, closed no episode and is no poke's changes nothing: its row is not written.
  let stood = poking || cancel($, s, 'busy', true); if (poking) { s.poke!.turnId = e.turnId; stopTimers(s); }
  s.busy = true; if (poking) keep($, s);
  s.ttlEnv = await readTtlEnv($);
  const epoch = s.epoch, prefix = s.prefix, id = s.id, sentAt = await $.clock.now(), previous = s.anchor, result = yield* next(e), u = result.usage, counts = requestCounts(u);
  if (s.prefix !== prefix || s.id !== id) return result;
  if (s.closing && !poking && s.epoch === epoch) { stood = true; const closed = s.closing; s.closing = null; s.lastOutcome = closeLedger({ ledger: budgetLedger({ context: closed.context, ttl: s.ttl.ttl, spent: closed.spent, warms: closed.warms }), waitStartedAt: closed.started, originalExpiryAt: closed.originalExpiry, returnedAt: sentAt, usage: u, settled: !closed.pending, samePrefix: u ? u.model === closed.model && u.cache_read_input_tokens >= closed.context * 0.9 : null, carried: closed.carried }); s.session = recordOutcome(s.session, s.lastOutcome); $.ui.toast(formatOutcome(s.lastOutcome), { timeoutMs: 10000 }); }
  if (u && counts === 'cached') {
    if (previous && !previous.compacted) s.observed = observeTtl({ gapMs: sentAt - previous.at, read: u.cache_read_input_tokens, prevContext: previous.context }) ?? s.observed;
    s.ttl = resolveTtl(s.ttlEnv, s.observed); s.anchor = requestAnchor(u, sentAt, s.ttl); s.uncounted = undefined;
    if (poking && s.episode?.compacted) { retake(s.episode, s.anchor.context, u); s.episode.model = s.anchor.model; }
  } else if (counts === 'uncached') { s.anchor = null; s.uncounted = undefined; s.why = UNCACHED; }
  // A step that reports no counts was answered by no request, or says nothing of it: the last real request stands.
  else if (!s.anchor) s.uncounted = { at: sentAt, model: e.model };
  s.now = await $.clock.now(); persist($, s); log($, s, 'step', s.reason, undefined, s.episode, undefined, undefined, stood); return result;
}
export async function keepwarmTurnStart($: EngineInterface, e: HookArgs<'turn.start'>[1], next: HookArgs<'turn.start'>[2], s: State) {
  if (e.agentId) {
    const charge = s.charges.get(e.agentId), a = s.subagents.get(e.agentId) ?? charge?.a ?? subState(s, e.agentId);
    if (charge && warmReceipt([{ role: 'user', text: e.text, toolUses: [] }], charge.text).own && !charge.turnId) { charge.turnId = e.turnId; if (a.pending) a.pending.turnId = e.turnId; }
    else if (charge?.turnId !== e.turnId) activeSub(s, a);
  } else if (s.poke && !s.poke.turnId && e.text.includes(s.poke.text)) { s.poke.turnId = e.turnId; stopTimers(s); s.busy = true; keep($, s); }
  return next(e);
}
export async function keepwarmTurnComplete($: EngineInterface, e: HookArgs<'turn.complete'>[1], next: HookArgs<'turn.complete'>[2], s: State) {
  const result = await next(e);
  if (!e.agentId) { const poke = s.poke?.turnId === e.turnId ? s.poke : undefined, unanswered = e.reason !== 'answer' && s.busy; if (unanswered) s.busy = false; if (poke) await settlePoke($, s, poke, e.usage, e.reason); if (unanswered && !s.busy && !(poke && s.episode)) await rediscover($, s, 'hooks/keepwarm.ts#turn.complete'); return result; }
  const charge = s.charges.get(e.agentId), a = charge?.a ?? s.subagents.get(e.agentId);
  if (a) {
    s.now = await $.clock.now();
    // A native send can skip this plugin's own start/step hooks. Completion is universal; bind it to the actual receipt.
    if (charge && !charge.turnId) {
      let messages;
      try { messages = await $.session.messages({ agentId: e.agentId }); }
      catch (error) { plog($, s, 'error', 'sub-agent-receipt-failed', `sub-agent receipt failed (${String(error)})`, 'hooks/keepwarm.ts#receipt', { agentId: a.id }); endSub(s, a); return result; }
      if (!Array.isArray(messages)) { plog($, s, 'error', 'sub-agent-receipt-refused', `sub-agent receipt refused (${messages.deny})`, 'hooks/keepwarm.ts#receipt', { agentId: a.id }); endSub(s, a); }
      else if (warmReceipt(messages, charge.text).own) {
        charge.turnId = e.turnId;
        if (a.epoch === charge.epoch && e.usage) a.anchor = turnAnchor(e.usage, charge.at, a.ttl, a.anchor?.context ?? 0);
      }
    }
    await completeSub($, s, a, e.turnId, e.usage, e.reason === 'answer');
  }
  return result;
}
export async function keepwarmSessionCompact($: EngineInterface, e: HookArgs<'session.compact'>[1], next: HookArgs<'session.compact'>[2], s: State) {
  const c = compactFacts(e), reset = compactReset(c), a = reset === 'agent' ? s.subagents.get(c.agentId!) : undefined, inPoke = reset === 'main' && !!s.poke && s.episode === s.poke.episode;
  // A compaction typed while the chat waits holds the wait's timer, and no Stop follows it: the wait is armed again below.
  const standing = reset === 'main' && !inPoke && !s.busy ? s.episode : null, epoch = standing ? ++s.epoch : s.epoch; if (standing) stopTimers(s);
  const rearm = async (installed: boolean) => { if (!standing || s.epoch !== epoch || s.busy) return; s.now = await $.clock.now(); if (installed) s.pokes = null; await waitOn($, s, { known: standing.known, items: standing.items }, installed ? null : standing, epoch); };
  // Logged once the compaction answers: a vetoed one (`skip`) or a failed one installs nothing, and the live harness reads the outcome.
  let result: Awaited<ReturnType<typeof next>>;
  try { result = await next(e); } catch (error) { log($, s, 'compact', s.reason, undefined, s.episode, undefined, { ...c, outcome: 'failed' }); await rearm(false); throw error; }
  const installed = compactOutcome(result) === 'installed', size = (anchor: Anchor | null) => anchor && compactedAnchor(anchor, e.messages, result ?? {});
  // An installed one leaves the wait's base standing on the last real request, at the compacted size. Inside the plugin's own poke turn it
  // keeps the episode, its poke count and spend; the turn's next request re-anchors and retakes the episode's size.
  if (installed && reset === 'main') { ++s.prefix; s.anchor = size(s.anchor); s.closing = null; if (inPoke && s.episode) s.episode.compacted = true; persist($, s); }
  else if (installed && a) { ++a.prefix; a.anchor = size(a.anchor); if (a.pending?.turnId && a.episode) a.episode.compacted = true; else { const turn = a.requestTurn; endSub(s, a); a.requestTurn = turn; } }
  log($, s, 'compact', s.reason, undefined, s.episode, undefined, { ...c, outcome: compactOutcome(result) }); await rearm(installed); return result;
}
export async function keepwarmSessionEnd($: EngineInterface, e: HookArgs<'session.end'>[1], next: HookArgs<'session.end'>[2], s: State) {
  departSubs(s); endSubs(s); cancel($, s, 'idle'); s.poke = undefined; s.inFlight = false; s.closing = null; s.override = null; publishState($, s, true); persist($, s);
  // The final flush: the state file's removal, the snapshot and every row already queued, bounded so a slow write never holds the end.
  const flushed = await endFlush(Promise.all([s.stateWrites, s.storing]).then(() => flushLog($, s)), (ms, signal) => $.clock.sleep(ms, { signal }), next.signal);
  if (flushed !== undefined) $.ui.log(`keep-warm session end: ${flushed}`, { to: 'debug' });
  ++s.prefix; s.why = undefined; s.uncounted = undefined; s.outputs.clear(); s.activity.clear(); s.anchor = null; s.seen.clear(); s.monitors.clear(); s.id = ''; s.skippedWritten = false; s.said = undefined; s.session = emptySessionLedger(); s.busy = false; s.lastOutcome = null; s.observed = null; s.ttl = resolveTtl(s.ttlEnv, null);
  const result = await next(e);
  if (e.reason === 'clear' || e.reason === 'resume') {
    s.id = result.sessionId; s.now = await $.clock.now(); s.stateLast = '';
    if (e.reason === 'resume') {
      await restore($, s, false);
    }
    paint($, s);
  }
  return result;
}

export async function keepwarmToolCall($: EngineInterface, e: HookArgs<'tool.call'>[1], next: HookArgs<'tool.call'>[2], s: State) {
  const result = await next(e);
  if (e.agentId) s.activity.set(e.agentId, await $.clock.now());
  if (!result.isError && !result.deny) { const started = ownedFromTool(e.tool, e, result.result), path = started && outputPath(result.result, result.text); if (path) s.outputs.set(started.id, path); }
  if (e.agentId && !result.isError && !result.deny) { const item = ownedFromTool(e.tool, e, result.result); if (item) { s.now = await $.clock.now(); own(subState(s, e.agentId), item, s.now); } }
  else if (!e.agentId && !result.isError && !result.deny && e.tool === 'Monitor') { const item = ownedFromTool(e.tool, e, result.result); if (item) s.monitors.add(item.id); }
  if (e.tool === 'TaskStop' && typeof e.task_id === 'string' && !result.isError && !result.deny) for (const a of s.subagents.values()) { if (a.owned.has(e.task_id)) { a.owned.delete(e.task_id); activeSub(s, a); } }
  return result;
}
export function keepwarmSubagentStop(e: HookArgs<'classic.SubagentStop'>[1], s: State) {
  const a = s.subagents.get(e.agent_id); if (a) { const snapshot = fromStop(e.background_tasks, s.now, new Set(a.owned.keys())); if (snapshot.known) a.owned = new Map([...a.owned].filter(([id]) => snapshot.items.some(i => i.id === id))); }
}
export function registerKeepwarm(on: On, s: State, active: () => boolean) {
  on('session.receive', ($, e, next) => active() ? untilAborted(async () => { if (e.agentId) { const a = s.subagents.get(e.agentId); if (a && !warmReceipt([{ role: 'user', text: e.text, toolUses: [] }], s.charges.get(a.id)?.text ?? '').own) { activeSub(s, a); if (e.origin?.kind === 'task-notification') { const id = /<task-id>([^<]+)<\/task-id>/.exec(e.text)?.[1]; if (id) a.owned.delete(id); } } } if (!e.agentId) { const stood = cancel($, s, 'busy', true); s.busy = true; queueLog($, s, 'cancel', stood); } return next(e); }, next.signal) : next(e));
  registerKeepwarmLook(on, s, active);
  on('classic.Stop', ($, e, next) => active() ? untilAborted(async () => {
    const previous = s.episode; stopTimers(s); const epoch = ++s.epoch; s.busy = false;
    s.now = await $.clock.now(); if (s.epoch !== epoch) return next(e);
    await waitOn($, s, fromStop(e.background_tasks, s.now, s.monitors), previous, epoch); return next(e);
  }, next.signal) : next(e));
  on('classic.PostModelSwitch', ($, e, next) => active() ? untilAborted(async () => {
    // A sub-agent keeps the model it started with, so its wait stands. The main chat's is shown as unprotected: its new model has nothing cached.
    const items = s.busy ? [] : s.episode?.items ?? []; cancel($, s, 'idle'); ++s.prefix; s.anchor = null; s.uncounted = undefined; s.why = 'the model changed; nothing is cached for it yet'; s.observed = null; s.closing = null; persist($, s); log($, s, 'model-switch');
    if (items.length) await waitOn($, s, { known: true, items }, null, s.epoch); return next(e); }, next.signal) : next(e));
  on('command.run', { command: 'keepwarm' }, ($, e, next) => active() ? untilAborted(async () => { const action = parseControl(e.args); if (action === 'invalid') return { text: 'Usage: /keepwarm [on|off|status]' }; await s.restoring?.catch(() => { /* The session start's own hook reports it. */ }); if (action !== 'status') await toggle($, s, action === 'on'); s.now = await $.clock.now(); return { text: lookCard(s, formatState(view(s)) + subStatus(s)) }; }, next.signal) : next(e));
}
