import { expect, test } from 'vitest';
import { metaRow, remember, rowLevel, rowSays, type LogRow } from '../../plugins/professor/src/keepwarm/log.ts';
const base = { at: 1, epoch: 1, ttl: '5m', ttlSource: 'assumed', context: 50000, spent: 0 } as const;
const item = [{ id: 'a', kind: 'agent' }];
// A no-op row (no wait or poke standing) is written nowhere; a standing condition at most once a session; the load row is debug.
test.each([
  { name: 'a step ending no wait', row: { event: 'step', items: [], reason: 'busy' }, standing: false, skipped: false, level: null },
  { name: 'a step ending a wait', row: { event: 'step', items: [], reason: 'busy' }, standing: true, skipped: false, level: 'debug' },
  { name: 'a step over items', row: { event: 'step', items: item, reason: 'eligible' }, standing: true, skipped: false, level: 'info' },
  { name: 'a step that spent', row: { event: 'step', items: [], reason: 'busy', spent: 3 }, standing: true, skipped: false, level: 'info' },
  { name: 'a warm', row: { event: 'poke', items: item, reason: 'eligible', spent: 3 }, standing: true, skipped: false, level: 'info' },
  { name: 'a sub-agent step with no wait', row: { kind: 'subagent', agentId: 's', event: 'step', items: item, reason: 'eligible' }, standing: false, skipped: false, level: null },
  { name: 'a cancel ending nothing', row: { event: 'cancel', items: [], reason: 'busy' }, standing: false, skipped: false, level: null },
  { name: 'a cancel ending a wait', row: { event: 'cancel', items: [], reason: 'busy' }, standing: true, skipped: false, level: 'info' },
  { name: 'a decision with nothing pending', row: { event: 'decision', items: [], reason: 'nothing-pending' }, standing: true, skipped: false, level: null },
  { name: 'a nothing-pending decision over items', row: { event: 'decision', items: item, reason: 'nothing-pending' }, standing: true, skipped: false, level: 'info' },
  { name: 'an eligible decision', row: { event: 'decision', items: item, reason: 'eligible' }, standing: false, skipped: false, level: 'info' },
  { name: 'a first skipped compaction', row: { event: 'compact', items: [], trigger: 'auto', outcome: 'skipped' }, standing: true, skipped: false, level: 'debug' },
  { name: 'a later skipped compaction', row: { event: 'compact', items: [], trigger: 'auto', outcome: 'skipped' }, standing: true, skipped: true, level: null },
  { name: 'an installed compaction after a skipped one', row: { event: 'compact', items: [], trigger: 'auto', outcome: 'installed' }, standing: true, skipped: true, level: 'info' },
  { name: 'the load row', row: { event: 'LOADED', items: [], reason: 'idle' }, standing: true, skipped: false, level: 'debug' },
  { name: 'a failed agent list', row: { event: 'agent-list-failed', items: [], reason: 'idle' }, standing: false, skipped: false, level: 'error' },
  { name: 'a failed poke', row: { event: 'decision', items: [], reason: 'poke-failed' }, standing: false, skipped: false, level: 'error' },
  { name: 'an admission', row: { event: 'admit', items: item, reason: 'eligible' }, standing: false, skipped: false, level: 'info' },
])('$name is written at $level', ({ row, standing, skipped, level }) => {
  expect(rowLevel({ ...base, ...row } as LogRow, { standing, skippedWritten: skipped })).toBe(level);
});
// A step or compact row saying what its thread's last one said writes nothing; a change in any part of what it says writes one.
const said = { event: 'compact', items: [{ id: 'a', kind: 'agent' }, { id: 'b', kind: 'command' }], reason: 'eligible', trigger: 'auto', outcome: 'installed' } as const;
test.each([
  { name: 'the same row again', row: {}, level: null },
  { name: 'the same items in another order, at another size, spend and time', row: { items: [...said.items].reverse(), at: 9, epoch: 7, context: 90000, spent: 5, warms: 2, pokes: { count: 3, max: 4 } }, level: null },
  { name: 'another reason', row: { reason: 'small' }, level: 'info' },
  { name: 'another item', row: { items: [{ id: 'a', kind: 'agent' }] }, level: 'info' },
  { name: 'one item replaced by another', row: { items: [{ id: 'a', kind: 'agent' }, { id: 'c', kind: 'command' }] }, level: 'info' },
  { name: 'another TTL', row: { ttl: '1h' }, level: 'info' },
  { name: 'another TTL source', row: { ttlSource: 'env' }, level: 'info' },
  { name: 'another trigger', row: { trigger: 'manual' }, level: 'info' },
  { name: 'another outcome', row: { outcome: 'failed' }, level: 'info' },
  { name: 'another installed outcome', row: { outcome: 'skipped' }, level: 'info' },
  { name: 'the same failed poke again', row: { reason: 'poke-failed' }, level: 'error' },
])('after a row, $name is written at $level', ({ row, level }) => {
  const next = { ...base, ...said, ...row } as unknown as LogRow;
  const last = rowSays((row as { reason?: string }).reason === 'poke-failed' ? next : { ...base, ...said } as unknown as LogRow)!.says;
  expect(rowLevel(next, { standing: true, skippedWritten: false, last })).toBe(level);
});
test.each([
  { row: { event: 'step' }, thread: 'step:' }, { row: { event: 'step', kind: 'subagent', agentId: 's' }, thread: 'step:s' },
  { row: { event: 'compact', trigger: 'auto', agentId: 's' }, thread: 'compact:s' }, { row: { event: 'decision' }, thread: 'decision:' }, { row: { event: 'cancel' }, thread: 'cancel:' },
  { row: { event: 'decision', kind: 'subagent', agentId: 's' }, thread: 'decision:s' }, { row: { event: 'poke' }, thread: undefined }, { row: { event: 'admit' }, thread: undefined },
])('a $row.event row is compared on thread $thread', ({ row, thread }) => expect(rowSays({ ...base, items: [], ...row } as unknown as LogRow)?.thread).toBe(thread));
test.each([
  { name: 'a repeated decision', before: { event: 'decision', reason: 'eligible' }, row: { event: 'decision', reason: 'eligible', context: 90000, epoch: 9 }, level: null },
  { name: 'a decision for another reason', before: { event: 'decision', reason: 'eligible' }, row: { event: 'decision', reason: 'small' }, level: 'info' },
  { name: 'a decision over another set of items', before: { event: 'decision', reason: 'eligible' }, row: { event: 'decision', reason: 'eligible', items: [{ id: 'b', kind: 'command' }, { id: 'c', kind: 'agent' }] }, level: null },
  { name: 'a decision that lost its last item', before: { event: 'decision', reason: 'eligible' }, row: { event: 'decision', reason: 'eligible', items: [] }, level: 'info' },
  { name: 'a decision under another TTL', before: { event: 'decision', reason: 'eligible' }, row: { event: 'decision', reason: 'eligible', ttl: '1h' }, level: 'info' },
  { name: 'a repeated cancel', before: { event: 'cancel', reason: 'busy', items: [] }, row: { event: 'cancel', reason: 'busy', items: [] }, level: null },
  { name: 'a cancel by /keepwarm off after a busy one', before: { event: 'cancel', reason: 'busy', items: [] }, row: { event: 'cancel', reason: 'off', items: [] }, level: 'info' },
])('$name is written at $level', ({ before, row, level }) => {
  const last = rowSays({ ...base, items: item, ...before } as unknown as LogRow)!.says;
  expect(rowLevel({ ...base, items: item, ...row } as unknown as LogRow, { standing: true, skippedWritten: false, last })).toBe(level);
});
const kept = { 'decision:': 'd', 'cancel:': 'c', 'step:': 's', 'decision:sub': 'ds' };
const afresh = { 'step:': 's', 'decision:sub': 'ds' };
test.each([
  { name: 'a poke sent', row: { event: 'admit' }, level: 'info', said: afresh },
  { name: '/keepwarm on', row: { event: 'on' }, level: 'info', said: afresh },
  { name: 'a stop', row: { event: 'stop' }, level: 'info', said: afresh },
  { name: 'a failure', row: { event: 'poke', reason: 'poke-failed' }, level: 'error', said: afresh },
  { name: "a sub-agent's poke sent", row: { event: 'admit', kind: 'subagent', agentId: 'sub' }, level: 'info', said: { 'decision:': 'd', 'cancel:': 'c', 'step:': 's' } },
  { name: 'a charged poke', row: { event: 'poke' }, level: 'info', said: kept },
  { name: 'an installed compaction', row: { event: 'compact', trigger: 'auto', outcome: 'installed' }, level: 'info', said: { ...afresh, 'compact:': rowSays({ ...base, items: [], event: 'compact', trigger: 'auto', outcome: 'installed' } as unknown as LogRow)!.says } },
  { name: 'an installed compaction written nowhere', row: { event: 'compact', trigger: 'auto', outcome: 'installed' }, level: null, said: afresh },
  { name: 'a refused compaction written nowhere', row: { event: 'compact', trigger: 'auto', outcome: 'skipped' }, level: null, said: kept },
] as const)('after $name the thread\'s decision and cancel are remembered as expected', ({ row, level, said }) => {
  const memory: Record<string, string> = { ...kept };
  remember(memory, { ...base, items: [], ...row } as unknown as LogRow, level);
  expect(memory).toEqual(said);
});
test('a written row is remembered for its thread, an error row never', () => {
  const row = { ...base, items: [], event: 'cancel', reason: 'busy' } as unknown as LogRow, memory: Record<string, string> = {};
  remember(memory, row, 'error'); remember(memory, row, null); expect(memory).toEqual({});
  remember(memory, row, 'info'); expect(memory).toEqual({ 'cancel:': rowSays(row)!.says });
});
const totals = { spent: 1, warms: 1, episodes: 0, estimatedNet: 0, unknown: 0 };
const ledger = { context: 50000, ttl: '5m', spent: 1, warms: 1, allowance: 2, protecting: 3, remaining: 1 };
test.each([
  { event: 'decision', reason: 'eligible', fields: [] },
  { event: 'decision', reason: 'budget', fields: ['ledger'] },
  { event: 'cancel', reason: 'busy', fields: [] },
  { event: 'admit', reason: 'eligible', fields: ['ledger', 'session'] },
  { event: 'poke', reason: 'eligible', fields: ['ledger', 'session'] },
])('a $event row for $reason carries of the ledgers: $fields', ({ event, reason, fields }) => {
  const row = metaRow({ ...base, items: [], event, reason, ledger, session: totals } as unknown as LogRow);
  expect(['ledger', 'session'].filter((k) => k in row)).toEqual(fields);
});
test('a metadata row excludes arbitrary producer secrets', () => {
  const privateText = 'producer-only metadata';
  const row = { at: 1, event: 'decision', epoch: 0, items: [{ id: 'a', kind: 'agent', label: privateText }], ttl: '5m', ttlSource: 'assumed', context: 50000, spent: 0, reason: 'eligible', secret: privateText } as unknown as LogRow;
  const actual = metaRow(row);
  expect(JSON.stringify(actual)).not.toContain(privateText);
  expect(actual).toEqual({ at: 1, event: 'decision', epoch: 0, items: [{ id: 'a', kind: 'agent' }], ttl: '5m', ttlSource: 'assumed', context: 50000, spent: 0, reason: 'eligible' });
});
test('a row keeps the poke count of its wait, so a reached limit reads in the log', () => {
  const row = { at: 1, event: 'decision', epoch: 0, items: [], ttl: '5m', ttlSource: 'assumed', context: 50000, spent: 0, reason: 'poke-limit', pokes: { count: 4, max: 4, extra: 1 }, stray: '5m' } as unknown as LogRow;
  expect(metaRow(row)).toEqual({ at: 1, event: 'decision', epoch: 0, items: [], ttl: '5m', ttlSource: 'assumed', context: 50000, spent: 0, reason: 'poke-limit', pokes: { count: 4, max: 4 } });
});
test('sub-agent metadata retains identity but never its prompt or label', () => {
  const row = { kind: 'subagent', agentId: 'child', at: 1, event: 'warm', epoch: 2, items: [{ id: 'work', kind: 'command', label: 'secret-label' }], ttl: '5m', ttlSource: 'assumed', context: 50000, spent: 1, text: 'secret-message' } as unknown as LogRow;
  const actual = metaRow(row); expect(actual).toMatchObject({ kind: 'subagent', agentId: 'child' });
  expect(JSON.stringify(actual)).not.toMatch(/secret-label|secret-message/);
});
test('a failed compaction is written every time', () => {
  const row = { ...base, ...said, outcome: 'failed' } as unknown as LogRow, memory: Record<string, string> = { 'compact:': 'x' };
  remember(memory, row, 'info');
  expect(memory).toEqual({});
  expect(rowSays(row)).toBeNull();
});
test('a row written nowhere forgets a different memory, so the return to it is written', () => {
  const stood = { ...base, items: item, event: 'decision', reason: 'eligible' } as unknown as LogRow, memory: Record<string, string> = {};
  remember(memory, stood, 'info'); remember(memory, stood, null); expect(memory).toEqual({ 'decision:': rowSays(stood)!.says });
  remember(memory, { ...stood, items: [], reason: 'nothing-pending' }, null); expect(memory).toEqual({});
});
test('an idle step and one that spent over no item say different things', () => {
  const step = { ...base, items: [], event: 'step', reason: 'busy' } as unknown as LogRow;
  expect(rowSays(step)!.says).not.toBe(rowSays({ ...step, spent: 3 })!.says);
});
