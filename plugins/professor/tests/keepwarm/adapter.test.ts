import { expect, test } from 'vitest';
import { Harness, pokeText as poke } from './stand-in.ts';
test('loads native controls, arms once, pokes the main chat visibly and accounts actual spend', async () => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); await h.arm();
  expect(h.loadError).toBeUndefined(); expect(h.pending).toHaveLength(1);
  expect(h.pending[0]?.at).toBe(1792247650124); expect((await h.command('status')).text).toContain('warming [eligible]');
  await h.advance(240000);
  expect(h.lists).toBe(1); expect(h.submits).toEqual([{ text: poke('1/4, 50k tokens', '- agent `a`: Audit sk-test-123, pending 4m, waiting') }]);
  await h.pokeReply(); expect(h.pending).toHaveLength(1); expect(h.pending[0]?.at).toBe(h.now + 240000);
  expect(h.rows().some((r: any) => r.event === 'poke' && r.spent === 6628.5)).toBe(true);
  expect(JSON.stringify(h.rows())).not.toContain('sk-test-123');
  expect(h.commands).toMatchObject([{ name: 'keepwarm', immediate: true, argumentHint: '[on|off|status]' }]);
});
test.each(['stop-first', 'complete-first'])('a poke and its own reply are not activity, in either hook order: %s', async order => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); await h.arm(); await h.advance(240000);
  await h.pokeReply({ order }); expect(h.pending).toHaveLength(1); expect(h.pending[0]?.at).toBe(h.now + 240000);
  const text = (await h.command('status')).text; expect(text).toContain('session 1 warms'); expect(text).not.toContain('last:');
  await h.advance(240000); expect(h.submits.at(-1)!.text).toBe(poke('2/4, 51k tokens', '- agent `a`: Audit sk-test-123, pending 8m, waiting'));
});
test.each(['stop-first', 'complete-first'])('an automatic compaction inside the poke turn keeps the wait armed for the next poke on the compacted prefix, in either hook order: %s', async order => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); await h.arm(); await h.advance(240000);
  const compacted = { input_tokens: 25, output_tokens: 3, cache_read_input_tokens: 29000, cache_creation_input_tokens: 975, model: 'claude-haiku-5-5' };
  await h.pokeReply({ order, compact: 'auto', usage: compacted }); expect(h.pending).toHaveLength(1); expect(h.pending[0]?.at).toBe(h.now + 240000);
  expect(h.rows().filter((r: any) => r.event === 'decision').at(-1)).toMatchObject({ context: 30000 });
  await h.advance(240000); expect(h.submits.at(-1)!.text).toBe(poke('2/4, 30k tokens', '- agent `a`: Audit sk-test-123, pending 8m, waiting'));
  expect(h.rows().filter((r: any) => r.event === 'admit').at(-1)).toMatchObject({ context: 30000, ledger: { context: 30000, allowance: 34500, spent: 2940, warms: 1 } });
});
test('the cap stops at N pokes on an unchanged wait and says so in the status, /keepwarm and the log', async () => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs', PROFESSOR_KEEPWARM_MAX_POKES: '2' }); await h.arm();
  await h.advance(240000); await h.pokeReply(); await h.advance(240000); await h.pokeReply();
  expect(h.submits.map(s => s.text.slice(0, 19))).toEqual(['Keep-warm poke 1/2,', 'Keep-warm poke 2/2,']);
  expect(h.pending).toHaveLength(0);
  expect((await h.command('status')).text).toContain('poke limit reached 2/2');
  expect(h.rows().some((r: any) => r.reason === 'poke-limit' && r.pokes?.count === 2 && r.pokes?.max === 2)).toBe(true);
  await h.advance(900000); expect(h.submits).toHaveLength(2);
});
test.each(['prompt', 'turn', 'notification'])('real activity (%s) after a reached limit gives the wait fresh pokes', async kind => {
  const h = new Harness({}, { PROFESSOR_KEEPWARM_MAX_POKES: '1' }); await h.arm(); await h.advance(240000); await h.pokeReply();
  expect((await h.command('status')).text).toContain('poke limit reached 1/1');
  if (kind === 'prompt') await h.emit('prompt.submit', { text: 'Go on', origin: { kind: 'composer' } });
  if (kind === 'notification') await h.emit('session.receive', { text: '<task-notification>progress</task-notification>', origin: { kind: 'task-notification' } });
  await h.step(); await h.stop(); await h.advance(240000);
  expect(h.submits).toHaveLength(2); expect(h.submits[1]!.text.startsWith('Keep-warm poke 1/1, ')).toBe(true);
});
test.each([
  ['ended', [{ id: 'a', type: 'subagent', status: 'running', description: 'A' }, { id: 'b', type: 'shell', status: 'completed', description: 'B', command: 'b' }], '- agent `a`: A, pending 8m, waiting'],
  ['new-item', [{ id: 'a', type: 'subagent', status: 'running', description: 'A' }, { id: 'b', type: 'shell', status: 'running', description: 'B', command: 'b' }, { id: 'c', type: 'monitor', status: 'running', description: 'C' }], '- agent `a`: A, pending 8m, waiting\n- command `b`: b, pending 8m\n- Monitor `c`: C, pending 4m'],
] as const)('a changed id set (%s) is a fresh key with its own count', async (_kind, after, bullets) => {
  const h = new Harness({}, { PROFESSOR_KEEPWARM_MAX_POKES: '2' }); await h.start(); await h.step();
  await h.stop([{ id: 'a', type: 'subagent', status: 'running', description: 'A' }, { id: 'b', type: 'shell', status: 'running', description: 'B', command: 'b' }]);
  await h.advance(240000); await h.pokeReply({ tasks: after }); await h.advance(240000);
  expect(h.submits.at(-1)!.text).toBe(poke('1/2, 51k tokens', bullets));
});
test('a later different wait in a long-lived chat gets its own N pokes', async () => {
  const h = new Harness({}, { PROFESSOR_KEEPWARM_MAX_POKES: '1' }); await h.arm(); await h.advance(240000); await h.pokeReply();
  await h.emit('session.receive', { text: '<task-notification>done</task-notification>', origin: { kind: 'task-notification' } }); await h.step();
  const later = [{ id: 'later', type: 'shell', status: 'running', description: 'Later', command: 'sleep 900' }]; await h.stop(later); await h.advance(240000);
  expect(h.submits.at(-1)!.text).toBe(poke('1/1, 50k tokens', '- command `later`: sleep 900, pending 4m')); await h.pokeReply({ tasks: later });
  expect((await h.command('status')).text).toContain('poke limit reached 1/1');
});
test('the poke turn is recognised by its start alone when the calling hook skips its own submit', async () => {
  const h = new Harness(); await h.arm(); await h.advance(240000); await h.pokeReply({ hook: false });
  expect(h.pending).toHaveLength(1); expect((await h.command('status')).text).toContain('session 1 warms');
});
test.each(['prompt.submit', 'session.receive', 'classic.PostModelSwitch', 'session.end'])('cancel on %s wins', async event => {
  const h = new Harness(); await h.arm(); expect(h.pending).toHaveLength(1); await h.emit(event, { text: 'draft', origin: { kind: 'composer' } });
  expect(h.pending).toHaveLength(0); expect(h.status).toBeUndefined(); await h.advance(400000); expect(h.submits).toHaveLength(0);
});
test('main step cancels but agent step and agent delivery do not', async () => {
  const h = new Harness(); await h.arm(); await h.step(undefined, 'sub'); await h.emit('session.receive', { agentId: 'sub' });
  expect(h.pending).toHaveLength(1); await h.step(); expect(h.pending).toHaveLength(0); expect(h.status).toBeUndefined();
});
test.each(['drop', 'throw', 'aborted', 'usage-missing'])('poke failure %s never retries', async kind => {
  const h = new Harness(); await h.arm();
  if (kind === 'drop') h.submitImpl = async () => ({ drop: 'refused by a hook' });
  if (kind === 'throw') h.submitImpl = async () => { throw new Error('boom'); };
  await h.advance(240000); expect(h.submits).toHaveLength(1);
  if (kind === 'aborted') await h.pokeReply({ reason: 'aborted' }); if (kind === 'usage-missing') await h.pokeReply({ usage: null });
  expect(h.pending).toHaveLength(0);
  expect((await h.command('status')).text).toContain({ drop: 'poke failed (dropped: refused by a hook)', throw: 'poke failed (threw: boom)', aborted: 'poke failed (aborted)', 'usage-missing': 'poke failed (usage unknown)' }[kind]);
  await h.advance(900000); expect(h.submits).toHaveLength(1);
});
test('commands override launch default and on picks up the wait already standing', async () => {
  const h = new Harness({}, { PROFESSOR_KEEPWARM: '0' }); await h.arm();
  expect(h.pending).toHaveLength(0); expect(h.status).toBeUndefined();
  expect((await h.command('status'))?.text).toContain('off (launch default)');
  expect((await h.command('on'))?.text).toContain('on (session override)'); expect(h.pending.map(t => t.at)).toEqual([1792247650124]);
  await h.stop(); expect(h.pending).toHaveLength(1); await h.command('off'); expect(h.pending).toHaveLength(0);
  expect((await h.command('bad'))?.text).toContain('Usage: /keepwarm');
  // The same session loading the plugin again is a reload: the chat's own switch holds through it.
  await h.start(); expect((await h.command('status'))?.text).toContain('off (session override)');
  h.id = 'session-2'; await h.start(); expect((await h.command('status'))?.text).toContain('off (launch default)');
});
test('typing in the prompt box neither ends nor delays a wait: the poke goes out on time over the draft', async () => {
  const h = new Harness(); await h.arm(); expect(h.pending.map(t => t.at)).toEqual([1792247650124]);
  h.draft = 'half a thought'; await h.emit('prompt.edit', { text: '' }); await h.emit('prompt.change', { text: 'half a thought', cursor: 14, origin: { kind: 'engine' } });
  expect(h.pending.map(t => t.at)).toEqual([1792247650124]); expect((await h.command('status')).text).toContain('warming [eligible]');
  await h.command('on'); expect(h.pending.map(t => t.at)).toEqual([1792247650124]);
  await h.advance(240000); expect(h.submits).toEqual([{ text: poke('1/4, 50k tokens', '- agent `a`: Audit sk-test-123, pending 4m, waiting') }]);
});
test('terminal refinement and missing native inventory refuse visibly', async () => {
  for (const kind of ['ended', 'missing'] as const) {
    const h = new Harness(); await h.start();
    await h.step();
    if (kind === 'ended') h.agents[0]!.status = 'killed';
    if (kind === 'missing') await h.emit('classic.Stop', {}); else await h.stop([{ id: 'a', type: 'subagent', status: 'running', description: 'X' }]);
    if (kind === 'ended') await h.advance(240000);
    expect(h.submits).toHaveLength(0); expect(h.pending).toHaveLength(0);
    expect((await h.command('status')).text).toContain({ ended: '[ended]', missing: 'no background_tasks [inventory-unknown]' }[kind]);
  }
});
test('a log failure is visible once and does not prevent warming', async () => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); h.writeError = new Error('disk full'); await h.arm(); await h.advance(240000);
  expect(h.submits).toHaveLength(1); expect(h.status).toContain('plugin log'); expect((await h.command('status')).text).toContain('disk full');
});
test('same session restore shows age, but no grant; zero cache step invalidates', async () => {
  const h = new Harness(); await h.arm(); const entries = new Map(h.values);
  const resumed = new Harness(); resumed.values = entries; resumed.now = h.now + 1000; await resumed.start();
  expect((await resumed.command('status'))?.text).toContain('[resumed]'); expect(resumed.pending).toHaveLength(0);
  await resumed.step({ input_tokens: 50000, output_tokens: 1, cache_read_input_tokens: 0, cache_creation_input_tokens: 0, model: 'haiku' }); await resumed.stop();
  expect(resumed.pending).toHaveLength(0); expect((await resumed.command('status')).text).toContain('cache size unknown');
});
test('a resumed session paints no status line, while /keepwarm status still says resumed', async () => {
  const h = new Harness(); await h.arm(); const entries = new Map(h.values);
  const resumed = new Harness(); resumed.values = entries; resumed.now = h.now + 1000; await resumed.start();
  expect(resumed.statuses.length).toBeGreaterThan(0); expect(resumed.status).toBeUndefined(); expect(resumed.statuses.filter(Boolean).join(' ')).not.toContain('resumed');
  expect((await resumed.command('status'))?.text).toContain('[resumed]');
});
test('empty programmatic draft changes preserve the grant; repeated Stop retains spend', async () => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); await h.arm();
  await h.emit('prompt.change', { text: '', cursor: 0, origin: 'plugin' }); expect(h.pending).toHaveLength(1);
  await h.advance(240000); await h.pokeReply(); await h.stop();
  expect((await h.command('status'))?.text).toContain('spent ≈ 6.6k-eq');
});
test('optional queued disk logging cannot delay primary input', async () => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); await h.arm();
  let release!: () => void; h.writeImpl = () => new Promise<void>(resolve => { release = resolve; });
  const firing = h.advance(240000); await h.settle();
  let forwarded = false; const input = h.emit('prompt.submit', {}).then(() => { forwarded = true; });
  for (let i = 0; i < 200 && !forwarded; i++) await Promise.resolve();
  const before = forwarded; h.writeImpl = null; release(); await firing; await input;
  expect(before).toBe(true); expect(h.pending).toHaveLength(0);
});
test('clear resets session override and numeric ledger without another start', async () => {
  const h = new Harness(); await h.arm(); await h.advance(240000); await h.pokeReply(); await h.command('off');
  await h.emit('session.end', { reason: 'clear' }, { sessionId: 'session-2' });
  expect((await h.command('status'))?.text).toContain('on (launch default)');
  expect((await h.command('status'))?.text).toContain('session 0 warms');
});
// Reachable native-operation interleavings, not elapsed-time sleeps.
test('slow admission preparation cannot send at or beyond the safety deadline', async () => {
  const h = new Harness(); await h.arm();
  h.engine.agent.list = async () => { h.now += 60000; return h.agents as any; };
  await h.advance(240000);
  expect(h.submits).toHaveLength(0); expect((await h.command('status')).text).toContain('cache cold [cache-cold]');
});
test('a stale preparing fire never submits once a newer wait replaced it', async () => {
  const h = new Harness(); await h.arm();
  let releaseList!: (value: any) => void;
  h.engine.agent.list = () => new Promise(resolve => { releaseList = resolve; });
  await h.advance(240000); h.engine.agent.list = async () => h.agents as any;
  await h.step(); await h.stop(); releaseList(h.agents); await h.settle();
  expect(h.submits).toHaveLength(0); await h.advance(240000); expect(h.submits).toHaveLength(1);
});
test.each(['classic.PostModelSwitch', 'session.end'])('old main response cannot restore an invalidated prefix after %s', async event => {
  const h = new Harness(); await h.arm(); const fn = h.handlers.get('turn.step')![0]!.fn;
  const result = { usage: { input_tokens: 2, output_tokens: 1, cache_read_input_tokens: 50000, cache_creation_input_tokens: 0, model: 'claude-haiku-5-5' } };
  const stream = fn(h.engine, {}, async function* () { yield 'held'; return result; });
  await stream.next(); await h.emit(event, { reason: 'clear' }, { sessionId: 'new-session' }); await stream.next(); await h.stop();
  expect(h.pending).toHaveLength(0); expect((await h.command('status')).text).toContain('cache size unknown');
});
test('agent-list failure keeps tracked work and reports refinement failure without failing a poke', async () => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); await h.arm();
  h.engine.agent.list = async () => { throw new Error('roster unavailable'); }; await h.advance(240000);
  expect(h.submits).toHaveLength(1); expect(h.rows().some((r: any) => r.event === 'agent-list-failed')).toBe(true);
});
test.each(['clear', 'resume'])('continuing %s separates identity, rows and observed TTL', async reason => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); await h.arm(); await h.advance(240000); await h.pokeReply();
  h.id = 'session-2'; await h.emit('session.end', { reason }, { sessionId: h.id }); await h.step(); await h.stop();
  expect(h.snapshot('session-2')).toBeDefined();
  expect(h.writes.map(text => JSON.parse(text)).some(row => row.session === 'session-2' && row.detail.event === 'poke')).toBe(false); expect((await h.command('status')).text).toContain('warming [eligible]');
});
test('bad launch variables stay painted and named in /keepwarm status', async () => {
  const h = new Harness({}, { PROFESSOR_KEEPWARM_MAX_POKES: 'bad', CLAUDE_CODE_PROMPT_CACHE_TTL: '30m' }); await h.arm();
  expect(h.status).toContain('PROFESSOR_KEEPWARM_MAX_POKES'); expect((await h.command('status')).text).toContain('PROFESSOR_KEEPWARM_MAX_POKES');
  expect(h.status?.split(' · ').filter(part => part.startsWith('CLAUDE_CODE_'))).toEqual(['CLAUDE_CODE_PROMPT_CACHE_TTL="30m" ignored: not 5m or 1h']);
});
test('the status line carries only problems: a wait paints nothing, a bad option is painted', async () => {
  const h = new Harness(); await h.arm();
  expect(h.pending).toHaveLength(1); expect(h.statuses.filter(Boolean)).toEqual([]);
  const bad = new Harness({}, { PROFESSOR_KEEPWARM_MAX_POKES: 'bad' }); await bad.arm();
  expect(bad.status).toBe('bad options: PROFESSOR_KEEPWARM_MAX_POKES');
});
test('a poke completing after its session ended is never charged into the next one', async () => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); await h.arm(); await h.advance(240000);
  h.id = 'session-2'; await h.emit('session.end', { reason: 'clear' }, { sessionId: h.id });
  await h.emit('turn.complete', { turnId: 'poke-1', reason: 'answer', durationMs: 100, usage: h.pokeUsage, answer: 'waiting' });
  expect((await h.command('status')).text).toContain('session 0 warms');
});
test('two processes on one session keep both actors\' snapshots; a later resume restores the newest', async () => {
  const shared = new Map<string, unknown>();
  const a = new Harness(); a.values = shared; await a.arm(); await a.advance(240000); await a.pokeReply();
  const b = new Harness(); b.values = shared; b.now = a.now + 1000; await b.start(); await b.step(); await b.stop(); await b.advance(240000); await b.pokeReply();
  const actors = [...shared.entries()].filter(([key]) => key.startsWith('session:session-1:')).map(([, value]) => (value as any).ledger.warms).sort();
  expect(actors).toEqual([1, 2]);
  const c = new Harness(); c.values = shared; c.now = b.now + 1000; await c.start();
  expect((await c.command('status')).text).toContain('session 2 warms');
});
test('snapshots past the restore horizon are pruned at start; fresh ones stay, and an unreadable own one is shown', async () => {
  const h = new Harness(); const fresh = { version: 1, sessionId: 'other', savedAt: h.now - 1000, anchor: null, ledger: { spent: 0, warms: 0, episodes: 0, estimatedNet: 0, unknown: 0 } };
  h.values.set('session:old:x', { ...fresh, sessionId: 'old', savedAt: h.now - 8 * 86_400_000 }); h.values.set('session:other:y', fresh);
  h.values.set('session:session-1:z', { ...fresh, sessionId: 'session-1', version: 2 });
  await h.start();
  expect(h.values.has('session:old:x')).toBe(false); expect(h.values.has('session:other:y')).toBe(true);
  expect(h.values.get('session:session-1:z')).toEqual({ ...fresh, sessionId: 'session-1', version: 2 }); expect(h.toasts).toEqual(['keep-warm · resume refused (invalid-record)']);
});
const COMPACT_TOOL = 'mcp__handoff-compaction__handoff_compaction';
test.each([
  ['listed on a 5m cache', [COMPACT_TOOL], {}, 240000, '4m', true],
  ['not listed', ['Read'], {}, 240000, '4m', false],
  ['listed on a 1h cache', ['Read', COMPACT_TOOL], { CLAUDE_CODE_PROMPT_CACHE_TTL: '1h' }, 2880000, '48m', false],
  ['listed on a cache FORCE_PROMPT_CACHING_5M pins to 5m', [COMPACT_TOOL], { FORCE_PROMPT_CACHING_5M: '1' }, 240000, '4m', false],
] as const)('the main poke asks for a 1h compaction only when handoff-compaction is %s', async (_, tools, env, due, pending, compact) => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs', ...env }); h.tools = [...tools]; await h.arm(); await h.advance(due);
  expect(h.submits).toEqual([{ text: poke('1/4, 50k tokens', `- agent \`a\`: Audit sk-test-123, pending ${pending}, waiting`, compact) }]);
});
test('a failed tool list still sends the poke, without the compaction line, and logs one warning', async () => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); h.toolsError = new Error('list down'); await h.arm(); await h.advance(240000);
  expect(h.submits).toEqual([{ text: poke('1/4, 50k tokens', '- agent `a`: Audit sk-test-123, pending 4m, waiting') }]);
  expect(h.writes.map(w => JSON.parse(w)).filter((r: any) => r.event === 'tool-list-failed').map((r: any) => [r.level, r.detail])).toEqual([['warning', { error: 'Error: list down' }]]);
});
test.each(['stop-first', 'complete-first'])('a compaction inside the poke turn that moves the main cache to 1h keeps the episode and times the next poke off the hour, in either hook order: %s', async order => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); h.tools = [COMPACT_TOOL]; await h.arm(); await h.advance(240000);
  expect(h.submits.at(-1)!.text).toBe(poke('1/4, 50k tokens', '- agent `a`: Audit sk-test-123, pending 4m, waiting', true));
  const compacted = { input_tokens: 25, output_tokens: 3, cache_read_input_tokens: 29000, cache_creation_input_tokens: 975, model: 'claude-haiku-5-5' };
  await h.pokeReply({ order, compact: 'auto', usage: compacted, compactEnv: { CLAUDE_CODE_PROMPT_CACHE_TTL: '1h' } });
  expect(h.pending).toHaveLength(1); expect(h.pending[0]?.at).toBe(h.now + 2880000);
  expect(h.rows().filter((r: any) => r.event === 'decision').at(-1)).toMatchObject({ ttl: '1h', context: 30000 });
  await h.advance(2880000); expect(h.submits.at(-1)!.text).toBe(poke('2/4, 30k tokens', '- agent `a`: Audit sk-test-123, pending 52m, waiting'));
  expect(h.rows().filter((r: any) => r.event === 'admit').at(-1)).toMatchObject({ ttl: '1h', context: 30000, ledger: { warms: 1 } });
});
test.each(['anchor', 'observed-1h', 'no-anchor', 'list-failed'])('a plugin reload mid-wait rediscovers the running main agent and arms the poke the Stop armed: %s', async kind => {
  const h = new Harness(); await h.arm(); const stopAt = h.pending[0]!.at;
  // The anchor row shares one store with the copy loaded before the reload, whose timer outlives it as a hot reload's does.
  const reloaded = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); reloaded.values = kind === 'no-anchor' ? new Map() : kind === 'anchor' ? h.values : new Map(h.values); reloaded.now = h.now + 1000;
  // A 1h TTL keep-warm had observed, not read from a variable: the reloaded process cannot observe it again before the cache expires.
  if (kind === 'observed-1h') { const saved = h.snapshot(); reloaded.values = new Map([[[...h.values.keys()][0]!, { ...saved, anchor: { ...saved.anchor, ttl: '1h', ttlSource: 'observed' } }]]); reloaded.now = saved.anchor.at + 1200000; }
  reloaded.agents = [{ id: 'a', status: 'running', description: 'Audit sk-test-123', kind: 'local_agent', startTime: h.now - 120000 }, { id: 'nested', status: 'running', description: 'Nested', parentId: 'a' }] as any;
  if (kind === 'list-failed') reloaded.engine.agent.list = async () => { throw new Error('roster unavailable'); };
  await reloaded.start();
  const rows = reloaded.writes.map(w => JSON.parse(w)).filter((r: any) => r.event !== 'loaded').map((r: any) => [r.level, r.event, r.event === 'decision' ? [r.detail.reason, r.detail.ttl, r.detail.items] : r.detail]);
  if (kind === 'anchor' || kind === 'observed-1h') {
    expect(rows).toEqual([['info', 'decision', ['eligible', kind === 'anchor' ? '5m' : '1h', [{ id: 'a', kind: 'agent' }]]]]);
    const fireAt = kind === 'anchor' ? stopAt : h.snapshot().anchor.at + 2880000;
    expect(reloaded.pending.map(t => t.at)).toEqual([fireAt]);
    await reloaded.advance(fireAt - reloaded.now); expect(reloaded.submits).toEqual([{ text: poke('1/4, 50k tokens', `- agent \`a\`: Audit sk-test-123, pending ${kind === 'anchor' ? '6m' : '50m'}, running`) }]);
    if (kind === 'anchor') { await h.advance(fireAt - h.now); expect(h.submits).toEqual([]); expect(h.writes.map(w => JSON.parse(w)).filter((r: any) => r.event === 'superseded').map((r: any) => [r.level, r.msg])).toEqual([['debug', 'a reloaded copy claimed this wait; this copy sends no poke']]); }
  } else {
    expect(rows).toEqual(kind === 'no-anchor' ? [['debug', 'reseed-skipped', { reason: 'no-anchor' }]] : [['error', 'agent-list-failed', expect.anything()]]);
    expect(reloaded.pending).toEqual([]);
  }
});
test('a prompt another hook refuses leaves the wait it met armed, its poke count standing', async () => {
  const h = new Harness(); await h.arm(); await h.advance(240000); await h.pokeReply({ tasks: undefined }); const due = h.pending.map(t => t.at); expect(due).toHaveLength(1);
  await h.emit('prompt.submit', { text: 'No' }, { drop: 'refused' }); expect(h.pending.map(t => t.at)).toEqual(due);
  await h.advance(240000); expect(h.submits.map(s => s.text.slice(0, 18))).toEqual(['Keep-warm poke 1/4', 'Keep-warm poke 2/4']);
});
test('a poke\'s turn that fails after a notification ended its wait leaves the running agent waited on', async () => {
  const h = new Harness(); await h.arm(); await h.advance(240000); const text = h.submits[0]!.text; await h.emit('turn.start', { turnId: 'p', text }); await h.step(h.pokeUsage, undefined, 'p');
  await h.emit('session.receive', { text: 'done', origin: { kind: 'task-notification' } }); h.agents = [{ id: 'b', status: 'running', description: 'Other' }] as any;
  await h.emit('turn.complete', { turnId: 'p', reason: 'error', durationMs: 100, usage: h.pokeUsage }); expect(h.pending.map(t => t.at)).toEqual([h.now + 240000]);
});
test('a wait that ends while its poke is placed hands the model no note', async () => {
  const h = new Harness(); h.placed = []; await h.arm(); const place = h.engine.ui.place;
  h.engine.ui.place = (async (input: any) => { const row = await place(input); await h.emit('prompt.submit', { text: 'Mine' }); return row; }) as any;
  await h.advance(240000); expect(h.placed).toHaveLength(1); expect(h.notes).toEqual([]); expect(h.submits).toEqual([]);
});
