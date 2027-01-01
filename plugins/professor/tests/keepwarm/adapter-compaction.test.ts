import { expect, test } from 'vitest';
import { Harness } from './stand-in.ts';
const LOG = { PLUGIN_LOG_DIR: 'logs' };
const real = { input_tokens: 2, output_tokens: 600, cache_read_input_tokens: 150000, cache_creation_input_tokens: 2000, model: 'claude-opus-5' };
const none = { input_tokens: 0, output_tokens: 0, cache_read_input_tokens: 0, cache_creation_input_tokens: 0, model: '<synthetic>' };
const chars = (n: number) => [{ role: 'user', text: 'x'.repeat(n), toolUses: [] }];
const decisions = (h: Harness, kind?: 'subagent') => h.rows().filter((r: any) => r?.event === 'decision' && r.kind === kind);
/** The events of a turn a compaction plugin ends with its own stored reply: the real request, the compaction 25 s later, the unanswered step, the Stop. */
async function compactedTurn(h: Harness, compacted: unknown, usage: unknown = none) {
  await h.start(); await h.emit('prompt.submit', { text: 'go', origin: { kind: 'composer' } }); await h.step(real);
  const sentAt = h.now; h.now += 25000;
  await h.emit('session.compact', { trigger: 'plugin', messages: chars(400000) }, compacted); await h.step(usage);
  h.now += 3000; await h.stop(); return sentAt;
}
test.each([
  ['the size its compaction counted', { messages: chars(4000), tokensAfter: 77733 }, {}, none, 77733],
  ['the context as Claude Code breaks it down', { messages: chars(4000) }, { breakdown: { totalTokens: 61000 } }, none, 61000],
  ['the last real size less the text taken out', { messages: chars(40000) }, {}, none, 62002],
  ['the counted size when the step carries no usage at all', { messages: chars(4000), tokensAfter: 77733 }, {}, null, 77733],
] as const)('a wait after a compaction at the turn\'s end is armed off the last real request and poked before the hour, sized by %s', async (_, compacted, usage, step, context) => {
  const h = new Harness({}, { ...LOG, CLAUDE_CODE_PROMPT_CACHE_TTL: '1h' }); h.contextUsage = usage;
  const sentAt = await compactedTurn(h, compacted, step);
  expect(decisions(h).at(-1)).toMatchObject({ reason: 'eligible', context, anchorAt: sentAt }); expect(h.pending.map(t => t.at)).toEqual([sentAt + 2880000]);
  await h.advance(sentAt + 2880000 - h.now); expect(h.submits).toHaveLength(1);
});
test('the first poke after a compaction writes the conversation the next request would have written: that write is not charged to the wait', async () => {
  const h = new Harness({}, { ...LOG, CLAUDE_CODE_PROMPT_CACHE_TTL: '1h' }); await compactedTurn(h, { messages: chars(4000), tokensAfter: 77733 }); await h.advance(3000000);
  await h.pokeReply({ usage: { input_tokens: 10, output_tokens: 100, cache_read_input_tokens: 34600, cache_creation_input_tokens: 45000, model: 'claude-opus-5' } });
  expect(decisions(h).at(-1)).toMatchObject({ reason: 'eligible', context: 79610 }); expect(h.pending).toHaveLength(1);
  expect(h.rows().filter((r: any) => r.event === 'poke').at(-1)).toMatchObject({ ledger: { spent: 3970, warms: 1 } });
  await h.emit('prompt.submit', { text: 'back', origin: { kind: 'composer' } }); h.now += 3000000; await h.step({ ...real, cache_read_input_tokens: 79610, cache_creation_input_tokens: 10 });
  // 79,610 × 1.9 saved, less the 3,970 spent and the 45,000 × 2 the poke wrote ahead of this request.
  expect((await h.command('status')).text).toContain('estimated net saved ≈ 57.3k-eq');
});
test('a compaction typed while the chat waits, or one refused, keeps the wait armed', async () => {
  for (const [result, context] of [[{ messages: chars(4000), tokensAfter: 30000 }, 30000], [{ skip: 'vetoed' }, 49747]] as const) {
    const h = new Harness({}, LOG); await h.arm(); const due = h.pending[0]!.at; h.now += 1000;
    await h.emit('session.compact', { trigger: 'manual', messages: chars(80000) }, result);
    expect(decisions(h).at(-1)).toMatchObject({ reason: 'eligible', context }); expect(h.pending.map(t => t.at)).toEqual([due]);
  }
});
test('a waiting sub-agent that compacted at its turn\'s end is armed off its last real request and poked before its cache expires', async () => {
  const h = new Harness({}, LOG); await h.start(); h.agents.push({ id: 'sub', status: 'waiting' });
  await h.emit('turn.start', { agentId: 'sub', turnId: 'sub', text: 'Do work' }); await h.step(real, 'sub', 'sub'); const sentAt = h.now;
  await h.emit('tool.call', { agentId: 'sub', tool: 'Bash', command: 'sleep 540', run_in_background: true, tool_use_id: 'x' }, { result: { backgroundTaskId: 'work-sub' } });
  h.now += 25000; await h.emit('session.compact', { agentId: 'sub', trigger: 'plugin', messages: chars(80000) }, { messages: chars(4000), tokensAfter: 110000 }); await h.step(none, 'sub', 'sub');
  await h.emit('classic.SubagentStop', { agent_id: 'sub', background_tasks: [{ id: 'work-sub', type: 'shell', status: 'running', description: 'Work', command: 'sleep 540' }] });
  await h.emit('turn.complete', { agentId: 'sub', turnId: 'sub', reason: 'answer', durationMs: 100, answer: 'WAITING' });
  expect(decisions(h, 'subagent').at(-1)).toMatchObject({ reason: 'eligible', context: 110000, anchorAt: sentAt }); expect(h.pending.map(t => t.at)).toEqual([sentAt + 240000]);
  await h.advance(sentAt + 240000 - h.now); expect(h.sends.map(s => s.to.agentId)).toEqual(['sub']);
  await h.emit('turn.start', { agentId: 'sub', turnId: 'warm', text: h.sends[0]!.text }); const written = { ...real, cache_read_input_tokens: 34600, cache_creation_input_tokens: 77000 };
  await h.step(written, 'sub', 'warm'); await h.emit('turn.complete', { agentId: 'sub', turnId: 'warm', reason: 'answer', durationMs: 100, usage: written, answer: 'waiting' });
  expect(decisions(h, 'subagent').at(-1)).toMatchObject({ reason: 'eligible', context: 111602 }); expect(h.pending).toHaveLength(1);
});
test('a compaction of the main chat leaves a waiting sub-agent\'s poke armed: its cache is its own', async () => {
  const h = new Harness({}, LOG); await h.start(); await h.agentWait('sub', true, 120000); await h.emit('session.compact', { trigger: 'auto', messages: [] }, { messages: [] });
  await h.advance(240000); expect(h.sends.map(s => s.to.agentId)).toEqual(['sub']);
});
test('a step that reports no counts keeps the last real request as the wait\'s base', async () => {
  for (const usage of [null, none]) { const h = new Harness({}, LOG); await h.start(); await h.step(real); const sentAt = h.now; h.now += 5000; await h.step(usage); await h.stop(); expect(h.pending.map(t => t.at)).toEqual([sentAt + 240000]); }
});
test('with no counted request at all the size is asked of Claude Code, and an unknown one is said in plain words', async () => {
  const known = new Harness({}, LOG); known.contextUsage = { tokens: 90000 }; await known.start(); await known.step(null); const sentAt = known.now; await known.stop();
  expect(decisions(known).at(-1)).toMatchObject({ reason: 'eligible', context: 90000 }); expect(known.pending.map(t => t.at)).toEqual([sentAt + 240000]);
  const unknown = new Harness({}, LOG); await unknown.start(); await unknown.step(null); await unknown.stop();
  expect(unknown.pending).toEqual([]); expect((await unknown.command('status')).text).toContain('not warming: cache size unknown (no answered request seen since the plugin loaded) [usage-unknown]');
  const uncached = new Harness({}, LOG); await uncached.start(); await uncached.step({ ...none, input_tokens: 50000 }); await uncached.stop();
  expect((await uncached.command('status')).text).toContain('(the last response used no prompt cache) [usage-unknown]');
});
test('a prompt typed during a poke\'s turn hands its wait on: once the poke settles, the new wait is armed', async () => {
  const h = new Harness({}, LOG); await h.arm(); await h.advance(240000); const text = h.submits[0]!.text;
  await h.emit('prompt.submit', { text, origin: { kind: 'plugin' } }); await h.emit('turn.start', { turnId: 'p', text }); await h.step(h.pokeUsage, undefined, 'p');
  await h.emit('prompt.submit', { text: 'and also', origin: { kind: 'composer' } }); await h.stop(); expect(h.pending).toEqual([]);
  await h.emit('turn.complete', { turnId: 'p', reason: 'answer', durationMs: 1, usage: h.pokeUsage, answer: 'waiting' });
  expect(h.pending.map(t => t.at)).toEqual([h.now + 240000]);
});
test('a model switch while the chat waits shows the wait as unprotected and why', async () => {
  const h = new Harness({}, LOG); await h.arm(); await h.emit('classic.PostModelSwitch', {});
  expect(h.pending).toEqual([]); expect((await h.command('status')).text).toContain('(the model changed; nothing is cached for it yet) [usage-unknown] · agent "Audit');
});
test('a request in flight while a compaction lands does not put the old size back', async () => {
  const h = new Harness({}, LOG); await h.arm(); const due = h.pending[0]!.at, fn = h.handlers.get('turn.step')![0]!.fn; h.now += 1000;
  const stream = fn(h.engine, { turnId: 'late' }, async function* () { yield 'held'; return { usage: real }; });
  await stream.next(); await h.emit('session.compact', { trigger: 'auto', messages: chars(80000) }, { messages: chars(4000), tokensAfter: 30000 }); await stream.next(); await h.stop();
  expect(decisions(h).at(-1)).toMatchObject({ reason: 'eligible', context: 30000 }); expect(h.pending.map(t => t.at)).toEqual([due]);
});
test.each(['aborted', 'error'])('a turn that ends %s runs no Stop: the agent it leaves running is still waited on and kept warm', async reason => {
  const h = new Harness({}, LOG); await h.start(); await h.emit('turn.start', { turnId: 'cut', text: 'go' }); await h.step(real, undefined, 'cut'); const sentAt = h.now;
  h.agents = [{ id: 'a', status: 'running', description: 'Audit', kind: 'local_agent' }] as any; h.now += 5000;
  await h.emit('turn.complete', { turnId: 'cut', reason, durationMs: 1, answer: '' }); expect(h.pending.map(t => t.at)).toEqual([sentAt + 240000]);
});
