import { describe, expect, it } from 'vitest';
import { createLimit, inOrder, LIMIT } from '../plugins/professor/src/bounded-calls.ts';

// A call that runs until the test settles it.
function held() {
  let settle!: () => void;
  const done = new Promise<void>((resolve) => { settle = resolve; });
  return { done, settle };
}

const flush = () => new Promise<void>((resolve) => setTimeout(resolve, 0));

describe('createLimit', () => {
  it.each([
    [31, 31],
    [32, 32],
    [33, 32],
  ])('starts %i calls given together up to the bound, the rest waiting: %i run', async (given, running) => {
    const limit = createLimit();
    const calls = Array.from({ length: given }, () => held());
    let started = 0;
    const results = calls.map((call, n) => limit(async () => { started += 1; await call.done; return n; }));
    await flush();
    expect({ LIMIT, started }).toEqual({ LIMIT: 32, started: running });
    calls[0]!.settle();
    await flush();
    expect(started).toBe(given);
    for (const call of calls) call.settle();
    expect(await Promise.all(results)).toEqual(Array.from({ length: given }, (_, n) => n));
  });

  it('frees its slot when a call fails and hands the failure to its caller', async () => {
    const limit = createLimit(1);
    const failed = limit(async () => { throw new Error('EACCES'); });
    const next = limit(async () => 'read');
    await expect(failed).rejects.toThrow('EACCES');
    expect(await next).toBe('read');
  });
});

describe('inOrder', () => {
  it('returns results and writes rows in input order whatever order the tasks finish in', async () => {
    const written: string[] = [];
    const ends = new Map<number, () => void>();
    const running = inOrder([30, 10, 20], (row) => row(), async (ms, rows) => {
      await new Promise<void>((resolve) => { ends.set(ms, resolve); });
      rows.push(() => written.push(`row ${ms}`));
      return ms;
    });
    // The tasks end in the order 10, 20, 30, each one's turn taken before the next ends.
    for (const ms of [10, 20, 30]) { await flush(); ends.get(ms)!(); }
    const results = await running;
    expect({ results, written }).toEqual({ results: [30, 10, 20], written: ['row 30', 'row 10', 'row 20'] });
  });

  it('rethrows the first failed task in input order after its rows and those before it, writing no later row', async () => {
    const written: string[] = [];
    const failure = inOrder(['a', 'b', 'c', 'd'], (row) => row(), async (item, rows) => {
      rows.push(() => written.push(`row ${item}`));
      // d fails first in time, b first in input order.
      if (item === 'd') throw new Error('d failed');
      await flush();
      if (item === 'b') throw new Error('b failed');
      return item;
    });
    await expect(failure).rejects.toThrow('b failed');
    expect(written).toEqual(['row a', 'row b']);
  });
});
