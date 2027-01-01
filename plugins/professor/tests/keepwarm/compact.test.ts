import { expect, test } from 'vitest';
import { compactFacts, compactOutcome, compactReset } from '../../plugins/professor/src/keepwarm/compact.ts';
import { Harness } from './stand-in.ts';
test.each([
  [{ trigger: 'auto' }, { trigger: 'auto' }], [{ trigger: 'manual', agentId: 'sub' }, { trigger: 'manual', agentId: 'sub' }],
  [{ trigger: 'precompute', agentId: '' }, { trigger: 'precompute' }], [{}, { trigger: 'unknown' }], [{ trigger: 'later', agentId: 7 }, { trigger: 'unknown' }],
])('compact metadata %# keeps only a known trigger and a real agentId', (input, facts) => expect(compactFacts(input)).toEqual(facts));
test.each([['precompute', 'none', 'none'], ['auto', 'main', 'agent'], ['manual', 'main', 'agent'], ['plugin', 'main', 'agent'], ['unknown', 'main', 'agent']] as const)('a %s compaction resets %s, and from a sub-agent %s', (trigger, main, agent) => {
  expect(compactReset({ trigger })).toBe(main); expect(compactReset({ trigger, agentId: 'sub' })).toBe(agent);
});
test.each([[{}, 'installed'], [undefined, 'installed'], [{ skip: 'vetoed' }, 'skipped'], [{ skip: 1 }, 'installed']] as const)('a compaction answering %j is %s', (result, outcome) => expect(compactOutcome(result)).toBe(outcome));
test.each([['precompute', 'sub', 1], ['auto', 'sub', 1], ['auto', undefined, 1]] as const)('a %s compaction by %s logs its trigger and agentId; %i main warm stays pending', async (trigger, agentId, pending) => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); await h.arm(); await h.emit('session.compact', { trigger, ...(agentId ? { agentId } : {}), instructions: 'secret focus', messages: [] }); expect(h.pending).toHaveLength(pending); expect(h.rows().filter((r: any) => r.event === 'compact')).toMatchObject([{ trigger, ...(agentId ? { agentId } : {}) }]); expect(JSON.stringify(h.rows())).not.toContain('secret focus'); });
test.each([[{}, 'installed'], [{ skip: 'below the threshold' }, 'skipped']] as const)('a compaction answering %j logs its outcome %s', async (result, outcome) => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); await h.arm(); const done = await h.emit('session.compact', { trigger: 'auto', messages: [] }, result); expect(done.result).toBe(result); expect(h.rows().filter((r: any) => r.event === 'compact')).toMatchObject([{ trigger: 'auto', outcome }]); });
test('a failing compaction logs outcome failed and rethrows', async () => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); await h.arm(); const fn = h.handlers.get('session.compact')![0]!.fn;
  await expect(fn(h.engine, { trigger: 'auto', messages: [] }, async () => { throw new Error('summarizer down'); })).rejects.toThrow('summarizer down'); expect(h.rows().filter((r: any) => r.event === 'compact')).toMatchObject([{ trigger: 'auto', outcome: 'failed' }]); });
test('a compact row is written when what it says changes for its thread, and again in a new session', async () => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); await h.arm();
  const compact = (trigger: string, agentId?: string) => h.emit('session.compact', { trigger, ...(agentId ? { agentId } : {}), messages: [] });
  const written = () => h.rows().filter((r: any) => r.event === 'compact').map((r: any) => `${r.trigger} ${r.agentId ?? 'main'}`);
  await compact('precompute'); await compact('precompute'); await compact('precompute'); expect(written()).toEqual(['precompute main']);
  await compact('precompute', 'sub'); await compact('precompute', 'sub'); await compact('precompute', 'other'); await compact('precompute'); expect(written()).toEqual(['precompute main', 'precompute sub', 'precompute other']);
  await h.emit('session.end', { reason: 'clear' }); await h.arm(); await compact('precompute'); expect(written()).toEqual(['precompute main', 'precompute sub', 'precompute other', 'precompute main']);
});
test('a step row is written when the items its wait stands on change, never for each poke turn', async () => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); h.agents = [{ id: 'a', status: 'waiting' }, { id: 'b', status: 'waiting' }]; await h.arm();
  const steps = () => h.rows().filter((r: any) => r.event === 'step').map((r: any) => r.items.map((i: any) => i.id));
  const two = [{ id: 'a', type: 'subagent', status: 'running', description: 'A' }, { id: 'b', type: 'subagent', status: 'running', description: 'B' }];
  await h.advance(240000); await h.pokeReply(); await h.advance(240000); await h.pokeReply(); expect(steps()).toEqual([['a']]);
  await h.advance(240000); await h.pokeReply({ tasks: two }); await h.advance(240000); await h.pokeReply({ tasks: two }); expect(steps()).toEqual([['a'], ['a', 'b']]);
});
