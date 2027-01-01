import { expect, test } from 'vitest';
import { pokeMessage, pokeCompact, POKE_COMPACT_TOOL, formatLedger, formatOutcome, formatState, type StatusView } from '../../plugins/professor/src/keepwarm/status.ts';
import { pokeText } from './stand-in.ts';
function call<T>(fn: () => T): T | string { try { return fn(); } catch (error) { return String(error); } }
const items = [{ kind: 'agent', label: 'Audit the release notes', firstSeenAt: 0 }, { kind: 'command', label: 'npm test', firstSeenAt: 60000 }];
test('clear, command and ledger share truthful values', () => {
  const session = { spent: 700, warms: 3, episodes: 1, estimatedNet: 5000, unknown: 0 };
  const ledger = { context: 50000, ttl: '5m' as const, spent: 700, warms: 3, allowance: 57500, protecting: 62500, remaining: 56800 };
  expect(call(() => formatLedger(ledger, session))).toContain('spent ≈ 0.7k-eq');
  expect(call(() => formatLedger(ledger, session))).toContain('protecting ≈ 62.5k-eq rewrite');
  for (const reason of ['off', 'idle', 'cache-cold', 'small', 'budget', 'stale', 'poke-limit', 'poke-failed', 'resumed', '1h-unproven'] as const) {
    const view: StatusView = { enabled: reason !== 'off', source: 'session', reason, items, now: 60000, warms: 3, nextInMs: 1000, ttl: '5m', ttlSource: 'env', context: 50000, ledger, session, lastOutcome: null };
    expect(call(() => formatState(view))).toContain(`[${reason}]`);
    expect(call(() => formatState(view))).toContain('session override');
  }
  const failed: StatusView = { enabled: true, source: 'launch', reason: 'poke-failed', items: [], now: 0, warms: 1, nextInMs: 0, ttl: '5m', ttlSource: 'env', context: 50000, ledger: null, session, lastOutcome: null, detail: 'dropped: busy' };
  expect(formatState(failed).split(' · ')[2]).toBe('stopped: poke failed (dropped: busy) [poke-failed]');
  expect(call(() => formatOutcome({ elapsedMs: 600000, readPercent: 98, netSaved: 5000, reason: 'estimated' }))).toContain('return read 98.0% from cache · estimated net saved ≈ 5k-eq');
  expect(call(() => formatOutcome({ elapsedMs: 0, readPercent: null, netSaved: null, reason: 'unknown' }))).toContain('unknown');
});

test('empty status names no current wait exactly once', () => {
  const view: StatusView = { enabled: true, source: 'launch', reason: 'busy', items: [], now: 0, warms: 0, nextInMs: 0, ttl: '5m', ttlSource: 'assumed', context: 50000, ledger: null, session: { spent: 0, warms: 0, episodes: 0, estimatedNet: 0, unknown: 0 }, lastOutcome: null };
  expect(formatState(view).match(/no current wait/g)).toHaveLength(1);
});

test('/keepwarm names a reached poke limit with its count', () => {
  const view: StatusView = { enabled: true, source: 'launch', reason: 'poke-limit', pokes: { count: 4, max: 4 }, items, now: 60000, warms: 4, nextInMs: 0, ttl: '5m', ttlSource: 'env', context: 50000, ledger: null, session: { spent: 0, warms: 0, episodes: 0, estimatedNet: 0, unknown: 0 }, lastOutcome: null };
  expect(call(() => formatState(view))).toContain('stopped: poke limit reached 4/4 [poke-limit]');
});
const agent = { id: 'a46e2aabaedd0967e', kind: 'agent', label: 'Audit the release notes', firstSeenAt: 0 };
test.each([
  ['an agent nothing more is known of', agent, '- agent `a46e2aabaedd0967e`: Audit the release notes, pending 1h05m'],
  ['an agent that acted 2m ago', { ...agent, status: 'running', activeAt: 3780000, path: '/t/a46e2aabaedd0967e.output' }, '- agent `a46e2aabaedd0967e`: Audit the release notes, pending 1h05m, running, last active 2m ago, `/t/a46e2aabaedd0967e.output`'],
  ['a command whose output stopped 40m ago', { id: 'bnlqavl3a', kind: 'command', label: 'npm test', firstSeenAt: 60000, path: '/t/bnlqavl3a.output', size: 12600, writtenAt: 1500000 }, '- command `bnlqavl3a`: npm test, pending 1h04m, output 12 KB, last written 40m ago, `/t/bnlqavl3a.output`'],
  ['a command that wrote nothing', { id: 'b1', kind: 'command', label: 'make', firstSeenAt: 3840000, path: '/t/b1.output', size: 0, writtenAt: 3840000 }, '- command `b1`: make, pending 1m, output 0 B, last written 1m ago, `/t/b1.output`'],
  ['a Monitor, spelled as the tool', { id: 'm1', kind: 'monitor', label: 'Monitor', firstSeenAt: 120000 }, '- Monitor `m1`: Monitor, pending 1h03m'],
  ['an item with no label', { id: 'w1', kind: 'workflow', label: '', firstSeenAt: 0 }, '- workflow `w1`: your background work, pending 1h05m'],
] as const)('the poke gives %s with its real id and only the facts known', (_, item, bullet) => {
  expect(call(() => pokeMessage({ n: 3, max: 5, now: 3900000, context: 77733, compact: false, items: [item, agent] }))).toBe(pokeText('3/5, 78k tokens', `${bullet}\n- agent \`a46e2aabaedd0967e\`: Audit the release notes, pending 1h05m`));
});
test('the poke asks for a 1h compaction before its closing line when it may', () => {
  expect(call(() => pokeMessage({ n: 1, max: 4, now: 240000, context: 900, compact: true, items: [agent] }))).toBe(pokeText('1/4, 900 tokens', '- agent `a46e2aabaedd0967e`: Audit the release notes, pending 4m', true));
});
test.each([
  [['Read', POKE_COMPACT_TOOL], '5m', 'assumed', true], [[POKE_COMPACT_TOOL], '1h', 'env', false], [[POKE_COMPACT_TOOL], '5m', 'force-5m', false],
  [['Read', 'mcp__handoff-compaction__other'], '5m', 'assumed', false], [[], '5m', 'assumed', false], [null, '5m', 'assumed', false],
  [['mcp__handoff-compaction__handoff_compaction_x'], '5m', 'assumed', false],
] as const)('a poke with tools %j and a %s main cache from %s offers the compaction: %s', (tools, ttl, source, offered) => {
  expect(call(() => pokeCompact({ tools, ttl: { ttl, source } }))).toBe(offered);
});
