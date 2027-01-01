import { describe, expect, it } from 'vitest';
import { queueFate } from '../../plugins/professor/src/cache/withdrawn.ts';

const line = (operation: string, at: number, content: string) => JSON.stringify({ type: 'queue-operation', operation, timestamp: new Date(at).toISOString(), content });
const T0 = Date.parse('2030-01-01T00:00:10.000Z');

describe('queueFate', () => {
  it.each([
    ['pulled back into the prompt bar', [line('enqueue', T0 + 500, 'fix it'), line('popAll', T0 + 2000, 'fix it')], 'withdrawn'],
    ['delivered inside the turn', [line('enqueue', T0 + 500, 'fix it'), line('remove', T0 + 900, 'fix it')], 'delivered'],
    ['delivered as the next turn', [line('enqueue', T0 + 500, 'fix it'), line('dequeue', T0 + 9000, 'fix it')], 'delivered'],
    ['still queued', [line('enqueue', T0 + 500, 'fix it')], 'pending'],
    ['no record yet', [], 'pending'],
    ['another prompt popped', [line('enqueue', T0 + 500, 'fix it'), line('enqueue', T0 + 600, 'other'), line('popAll', T0 + 700, 'other')], 'pending'],
    ['a pop of the same words before this submit', [line('enqueue', T0 - 60000, 'fix it'), line('popAll', T0 - 58000, 'fix it'), line('enqueue', T0 + 500, 'fix it'), line('remove', T0 + 900, 'fix it')], 'delivered'],
    ['a pop with no enqueue of its own', [line('popAll', T0 + 700, 'fix it')], 'pending'],
    ['the first copy pulled back and the re-sent one still queued', [line('enqueue', T0 + 500, 'fix it'), line('popAll', T0 + 2000, 'fix it'), line('enqueue', T0 + 60000, 'fix it')], 'withdrawn'],
    ['a torn first line and a bad line', ['{"type":"queue-op', 'not json "queue-operation"', line('enqueue', T0 + 500, 'fix it'), line('popAll', T0 + 700, 'fix it')], 'withdrawn'],
  ])('%s', (_name, lines, want) => {
    expect(queueFate(lines.join('\n'), 'fix it', T0)).toBe(want);
  });

  it('judges the re-sent copy by its own records', () => {
    const lines = [line('enqueue', T0 + 500, 'fix it'), line('popAll', T0 + 2000, 'fix it'), line('enqueue', T0 + 60000, 'fix it'), line('remove', T0 + 60400, 'fix it')].join('\n');
    expect(queueFate(lines, 'fix it', T0 + 59800)).toBe('delivered');
    expect(queueFate(lines, 'fix it', T0)).toBe('withdrawn');
  });
});
