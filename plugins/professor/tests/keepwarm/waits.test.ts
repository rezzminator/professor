import { expect, test } from 'vitest';
import { warmReceipt, ownedFromTool, firstSeen, fromStop, fromAgents, reconcile, sanitizeLabel, type TaskSummary } from '../../plugins/professor/src/keepwarm/waits.ts';
function call<T>(fn: () => T): T | string { try { return fn(); } catch (error) { return String(error); } }
test('snapshot forms and sanitized producer labels', () => {
  const tasks = [
    { id: 'a46e2aabaedd0967e', type: 'subagent', status: 'running', description: 'Cache experiment long background probe' },
    { id: 'bnlqavl3a', type: 'shell', status: 'running', description: 'probe', command: `python3 -c 'import time; time.sleep(755); print("LONG_PROBE_DONE")'` },
    { id: 'm', type: 'monitor', status: 'running', description: 'watch' },
    { id: 'w', type: 'workflow', status: 'running', description: 'flow' },
    { id: 'u', type: 'future', status: 'running', description: 'unknown' },
    { id: 'd', type: 'subagent', status: 'completed', description: 'done' },
  ] as TaskSummary[];
  expect(call(() => fromStop(tasks, 1))).toEqual({ known: true, items: [
    { id: 'a46e2aabaedd0967e', kind: 'agent', label: 'Cache experiment long background probe' },
    { id: 'bnlqavl3a', kind: 'command', label: `python3 -c 'import time; time.sleep(755)…` },
    { id: 'm', kind: 'monitor', label: 'watch' }, { id: 'w', kind: 'workflow', label: 'flow' },
    { id: 'u', kind: 'future', label: 'unknown' },
  ], ended: [{ item: { id: 'd', kind: 'agent', label: 'done' }, ended: 'completed' }] });
  const watch = { id: 's47i7lifr', type: 'monitor', status: 'running', description: 'live updates for artifact https://claude.ai/artifact/x' } as TaskSummary;
  const ws = { id: 'sq59z21pc', type: 'monitor', status: 'running', description: 'live feed' } as TaskSummary;
  expect(call(() => fromStop([watch, { ...watch, id: 'sq59z21pc', status: 'killed' }, tasks[0]!], 0))).toEqual({ known: true, items: [{ id: 'a46e2aabaedd0967e', kind: 'agent', label: 'Cache experiment long background probe' }] });
  expect(call(() => fromStop([ws], 0, new Set(['sq59z21pc'])))).toEqual({ known: true, items: [{ id: 'sq59z21pc', kind: 'monitor', label: 'live feed' }] });
  expect(call(() => fromStop([{ ...ws, id: 'sq59z21p' }, { ...ws, id: 'sq59z21pc', type: 'shell' }], 0))).toEqual({ known: true, items: [{ id: 'sq59z21p', kind: 'monitor', label: 'live feed' }, { id: 'sq59z21pc', kind: 'command', label: 'live feed' }] });
  expect(call(() => fromStop(undefined, 0))).toEqual({ known: false, items: [] });
  expect(call(() => fromStop([], 0))).toEqual({ known: true, items: [] });
  expect(call(() => sanitizeLabel('a\u0007b\n\n  c' + 'x'.repeat(60)))).toBe('ab cxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx…');
  expect(call(() => sanitizeLabel('\u001b[31mred\u001b[0m'))).toBe('[31mred[0m');
});
test('terminal refinement and independent first-seen times', () => {
  const items = [{ id: 'a', kind: 'agent', label: 'X' }, { id: 'b', kind: 'command', label: 'Y' }];
  for (const status of ['killed', 'completed', 'failed'] as const) {
    expect(call(() => reconcile(items, [{ id: 'a', status }]))).toEqual({ items: [items[1]], ended: [{ item: items[0], ended: status }] });
  }
  for (const status of ['pending', 'running', 'waiting', 'idle'] as const) expect(call(() => reconcile(items, [{ id: 'a', status }]))).toEqual({ items, ended: [] });
  expect(call(() => reconcile(items, []))).toEqual({ items, ended: [] });
  for (const status of ['idle', undefined] as const) expect(reconcile(items, status ? [{ id: 'a', status }] : [], true).items).toEqual([items[1]]);
  for (const status of ['pending', 'running', 'waiting'] as const) expect(reconcile(items, [{ id: 'a', status }], true).items).toEqual(items);
  expect(call(() => firstSeen(items, new Map([['a', 1], ['gone', 2]]), 3))).toEqual(new Map([['a', 1], ['b', 3]]));
});
test('a reload rediscovers the main chat\'s pending, running and waiting subagents as waiting items, exactly as a Stop names them', () => {
  const agents = [
    { id: 'a082bbc606815fcf7', status: 'running', description: 'Audit\nthe build', kind: 'local_agent', startTime: 1000 }, { id: 'child', status: 'running', description: 'Nested', parentId: 'a082bbc606815fcf7', kind: 'local_agent' },
    { id: 'done', status: 'completed', description: 'Done', kind: 'local_agent' }, { id: 'idle', status: 'idle', description: 'Idle', kind: 'local_agent' },
    { id: 'held', status: 'waiting', description: 'Held', kind: 'local_agent', startTime: 2000 }, { id: 'queued', status: 'pending', description: 'Queued', kind: 'local_agent', startTime: Number.NaN },
    { id: 'mate', status: 'running', description: 'Teammate', kind: 'in_process_teammate', teammateId: 'mate@team' }, { id: 'old-mate', status: 'running', description: 'Old teammate', teammateId: 'old@team' },
    { id: 'old-build', status: 'running', description: 'Old build' },
  ] as const;
  expect(call(() => fromAgents(agents))).toEqual({
    items: [{ id: 'a082bbc606815fcf7', kind: 'agent', label: 'Audit the build' }, { id: 'held', kind: 'agent', label: 'Held' }, { id: 'queued', kind: 'agent', label: 'Queued' }, { id: 'old-build', kind: 'agent', label: 'Old build' }],
    started: new Map([['a082bbc606815fcf7', 1000], ['held', 2000]]),
  });
  expect(fromAgents(agents.slice(0, 1)).items).toEqual(fromStop([{ id: 'a082bbc606815fcf7', type: 'subagent', status: 'running', description: 'Audit\nthe build' } as TaskSummary], 0).items);
  expect(call(() => fromAgents([]))).toEqual({ items: [], started: new Map() });
});

test.each([
  ['Bash', { command: 'sleep 540' }, { backgroundTaskId: 'shell' }, { id: 'shell', kind: 'command', label: 'sleep 540' }],
  ['Agent', { description: 'Audit' }, { status: 'async_launched', agentId: 'child' }, { id: 'child', kind: 'agent', label: 'Audit' }],
  ['Agent', {}, { agentId: 'child' }, { id: 'child', kind: 'agent', label: 'your background work' }],
  ['Monitor', {}, { taskId: 'watch', timeoutMs: 0 }, { id: 'watch', kind: 'monitor', label: 'Monitor' }],
  ['Workflow', {}, { taskId: 'flow', workflowName: 'Checks', status: 'async_launched' }, { id: 'flow', kind: 'workflow', label: 'Checks' }],
  ['Skill', {}, { background: true, agentId: 'skill' }, { id: 'skill', kind: 'agent', label: 'your background work' }],
  ['Bash', {}, { backgroundTaskId: 'quiet', backgroundEndsWithFinalResponse: true }, null],
  ['Agent', {}, { status: 'completed', agentId: 'done' }, null], ['Bash', {}, null, null],
] as const)('owned background producer %#', (tool, input, result, expected) => expect(ownedFromTool(tool, input, result)).toEqual(expected));

test.each(['raw', 'wrapped', 'foreign', 'tools', 'empty'])('poke receipt %s uses a local expected send, not claimed plugin origin; tools may follow it', kind => {
  const expected = 'Keep-warm poke 1/4: fixed';
  const messages = kind === 'empty' ? [] : [{ role: 'user', text: kind === 'wrapped' ? `The coordinator sent a message while you were working:\n${expected}\n\nAddress this before completing your current task.` : expected, toolUses: [] }, ...(kind === 'foreign' ? [{ role: 'user', text: 'Changed', toolUses: [] }] : []), { role: 'assistant', text: 'K', toolUses: kind === 'tools' ? [{}] : [] }];
  expect(warmReceipt(messages, expected)).toEqual({ own: !['foreign', 'empty'].includes(kind) });
});
