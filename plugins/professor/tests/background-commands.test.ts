import { describe, expect, it } from 'vitest';
import { anyCommand, commandsToStop, startedTaskIds } from '../plugins/professor/src/background-commands.ts';

const line = (toolUseResult: unknown) => JSON.stringify({ type: 'user', toolUseResult });

describe('the task ids a transcript started', () => {
  it.each([
    ['a Bash call the timeout moved to the background', line({ stdout: '', backgroundTaskId: 'b1', timedOutAfterMs: 120_000 }), ['b1'], 0],
    ['a Bash call run in the background', line({ stdout: '', backgroundTaskId: 'b2' }), ['b2'], 0],
    ['a Monitor', line({ taskId: 'm1', timeoutMs: 300_000 }), ['m1'], 0],
    ['a taskId with no timeoutMs, which no Monitor writes', line({ task: { id: 't1' }, taskId: 't1' }), [], 0],
    ['a line cut mid-write', '{"toolUseResult":{"backgroundTaskId":"b3"', [], 1],
    ['a line naming no task', JSON.stringify({ type: 'assistant', message: { content: 'hi' } }), [], 0],
  ])('%s', (_what, transcript, ids, unparsed) => {
    expect(startedTaskIds(transcript)).toEqual({ ids: new Set(ids), unparsed });
  });
});

describe('the commands to stop', () => {
  const tasks = [
    { id: 'b1', type: 'shell', status: 'running' },
    { id: 'm1', type: 'monitor', status: 'running' },
    { id: 'b9', type: 'shell', status: 'running' },
    { id: 'a1', type: 'subagent', status: 'running' },
  ];

  it("keeps the sub-agent's own shells and monitors, never another's command or a sub-agent", () => {
    expect(commandsToStop(new Set(['b1', 'm1', 'a1']), tasks).map((task) => task.id)).toEqual(['b1', 'm1']);
    expect(commandsToStop(new Set(['b1']), undefined)).toEqual([]);
  });

  it('tells whether any command is in flight at all', () => {
    expect(anyCommand(tasks)).toBe(true);
    expect(anyCommand([tasks[3]!])).toBe(false);
    expect(anyCommand(undefined)).toBe(false);
  });
});
