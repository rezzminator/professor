import { describe, expect, it } from 'vitest';
import { abortedRow, abortOnly, HookAborted, untilAborted } from '../plugins/professor/src/abort.ts';

const never = () => new Promise<string>(() => {});

describe('a wait raced against the hook signal', () => {
  it('settles as the wait does while the signal stands, and runs it alone without a signal', async () => {
    const signal = new AbortController().signal;
    await expect(untilAborted(() => Promise.resolve('read'), signal)).resolves.toBe('read');
    await expect(untilAborted(() => Promise.reject(new Error('list failed')), signal)).rejects.toThrow('list failed');
    await expect(untilAborted(() => Promise.resolve('read'), undefined)).resolves.toBe('read');
  });

  it('rejects at the abort while the wait still runs, and drops its later failure', async () => {
    const signal = new AbortController();
    let fail!: (error: Error) => void;
    let started = 0;
    const wait = untilAborted(() => { started += 1; return new Promise<string>((_, reject) => { fail = reject; }); }, signal.signal);
    expect(started).toBe(1);
    signal.abort();
    await expect(wait).rejects.toBeInstanceOf(HookAborted);
    fail(new Error('load failed late'));
  });

  it('starts nothing once the signal has aborted', async () => {
    const signal = new AbortController();
    signal.abort();
    let started = 0;
    await expect(untilAborted(() => { started += 1; return never(); }, signal.signal)).rejects.toBeInstanceOf(HookAborted);
    expect(started).toBe(0);
  });
});

describe('the answer to an aborted wait', () => {
  it('is a debug row that proceeds unchecked for an abort, and nothing for any other failure', () => {
    expect(abortedRow(new HookAborted(), 'checking Bash', 'main')).toEqual({
      level: 'debug',
      event: 'hook-aborted',
      msg: 'professor: checking Bash from loop main was cut short: Claude Code aborted the hook before its wait settled; proceeding unchecked',
    });
    expect(abortedRow(new Error('list down'), 'checking Bash', 'main')).toBeUndefined();
  });

  it('is swallowed by abortOnly, which rethrows any other failure', () => {
    expect(abortOnly(new HookAborted())).toBeUndefined();
    expect(() => abortOnly(new Error('list down'))).toThrow('list down');
  });
});
