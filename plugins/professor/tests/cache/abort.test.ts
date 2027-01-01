/// <reference path="../../types/claude-code.d.ts" />
// A hook settles when its dispatch's signal aborts, whatever it still awaits: Claude Code counts a hook still pending
// past its linger after the abort as one that ignored its signal, and replaces the hooks worker after five in a row.
import type { EngineInterface, On } from 'claude-code';
import { expect, test } from 'vitest';
import { register } from '../../plugins/professor/hooks/professor.ts';
import { streamUntilAborted, untilAborted } from '../../plugins/professor/src/abort.ts';

/** The promise's state once the microtask queue has run dry, bounded: `pending`, `resolved:{value}` or `rejected:{reason}`. */
async function state(promise: Promise<unknown>): Promise<string> {
  let seen = 'pending';
  promise.then((value) => { seen = `resolved:${String(value)}`; }, (reason: unknown) => { seen = `rejected:${String(reason)}`; });
  for (let i = 0; i < 200 && seen === 'pending'; i++) await Promise.resolve();
  return seen;
}
const never = <T>() => new Promise<T>(() => {});
const aborted = 'rejected:HookAborted: Claude Code aborted the hook before its wait settled';
/** A matcher node against a value as the engine narrows: an array value holds when some element matches, an array of wants is a one-of, an object a partial of an object. */
const matches = (value: unknown, want: unknown): boolean => {
  if (Array.isArray(value)) return value.some((item) => matches(item, want));
  if (Array.isArray(want)) return want.some((one) => matches(value, one));
  if (typeof want === 'object' && want !== null) return typeof value === 'object' && value !== null && Object.entries(want).every(([key, w]) => matches((value as Record<string, unknown>)[key], w));
  return value === want;
};

test.each([
  { name: 'work done first', work: 'resolve', signal: 'live', before: 'resolved:done', after: 'resolved:done' },
  { name: 'work failing first', work: 'reject', signal: 'live', before: 'rejected:Error: boom', after: 'rejected:Error: boom' },
  { name: 'work held, then the abort', work: 'hold', signal: 'live', before: 'pending', after: aborted },
  { name: 'work held, the signal already aborted', work: 'hold', signal: 'aborted', before: aborted, after: aborted },
  { name: 'work held, no signal', work: 'hold', signal: 'none', before: 'pending', after: 'pending' },
])('a hook awaiting $name settles as the work or the abort says', async ({ work, signal, before, after }) => {
  const control = new AbortController(); if (signal === 'aborted') control.abort('stalled');
  const job = () => work === 'resolve' ? Promise.resolve('done') : work === 'reject' ? Promise.reject(new Error('boom')) : never<string>();
  const bounded = untilAborted(job, signal === 'none' ? undefined : control.signal);
  const first = await state(bounded);
  control.abort('stalled');
  expect({ first, then: await state(bounded) }).toEqual({ first: before, then: after });
});

test('a streamed hook passes every piece and its result, and ends at the abort while a piece is held', async () => {
  async function* pieces() { const back: unknown = yield 'a'; yield `b after ${String(back)}`; return 'r'; }
  const open = new AbortController();
  const passed = streamUntilAborted(pieces(), open.signal);
  expect([await passed.next(), await passed.next('x'), await passed.next()]).toEqual([{ value: 'a', done: false }, { value: 'b after x', done: false }, { value: 'r', done: true }]);
  let closed = false;
  async function* held() { try { yield 'first'; await never(); } finally { closed = true; } }
  const control = new AbortController();
  const stream = streamUntilAborted(held(), control.signal);
  expect(await stream.next()).toEqual({ value: 'first', done: false });
  const piece = stream.next();
  expect(await state(piece)).toBe('pending');
  control.abort('stalled');
  expect(await state(piece)).toBe(aborted);
  expect(closed).toBe(false);
  // The held pull settling after the abort leaves the stream open: the dispatch reads the rest from beneath it.
  let release!: () => void; let ended = false; let after = 'not reached';
  async function* late() { try { await new Promise<void>((resolve) => { release = resolve; }); yield 'late'; after = 'resumed'; } finally { ended = true; } }
  const lateControl = new AbortController();
  const lateStream = streamUntilAborted(late(), lateControl.signal);
  const latePiece = lateStream.next();
  lateControl.abort('stalled');
  expect(await state(latePiece)).toBe(aborted);
  release();
  for (let i = 0; i < 50; i++) await Promise.resolve();
  expect({ ended, after }).toEqual({ ended: false, after: 'not reached' });
  // A reader stopping early still ends the stream.
  let stopped = false;
  async function* reader() { try { yield 'one'; yield 'two'; } finally { stopped = true; } }
  const read = streamUntilAborted(reader(), new AbortController().signal);
  expect(await read.next()).toEqual({ value: 'one', done: false });
  await read.return(undefined as never);
  expect(stopped).toBe(true);
});

// Every `$` call stalls. For formerly abort-aware professor events, the cache
// work steps aside and the dispatch still goes through once; elsewhere even a
// stalled `next` must not keep the hook pending. Exercise every registration.
test('each cache or keep-warm hook settles at abort while the host is stalled', async () => {
  const stalled: unknown = new Proxy(function () { /* a door */ }, {
    get: (_target, key) => (typeof key === 'symbol' || key === 'then' ? undefined : stalled),
    apply: () => never(),
  });
  const hooks: { event: string; fn: Function }[] = [];
  const shared = ['session.start', 'prompt.submit', 'turn.start', 'turn.step', 'turn.complete', 'session.compact', 'session.end', 'agent.spawn', 'tool.call', 'classic.SubagentStop', 'classic.Stop', 'classic.PostModelSwitch', 'session.receive'];
  const on = ((event: string, ...args: unknown[]) => {
    const filter = args.length === 2 ? args[0] as Record<string, string> : {};
    if (shared.includes(event) || (event === 'command.run' && ['cache', 'keepwarm'].includes(filter.command!)) ||
      (event === 'ui.render' && ['AbovePrompt', 'Placed', 'CommandOutput'].includes(filter.component!))) {
      hooks.push({ event, fn: args.at(-1) as Function });
    }
    return { catch: () => {} };
  }) as unknown as On;
  register(on, {});
  expect(hooks).toHaveLength(18);
  for (const { event, fn } of hooks) {
    const control = new AbortController();
    const streaming = event === 'turn.step';
    const passes = ['session.end', 'agent.spawn', 'tool.call'].includes(event);
    let forwards = 0;
    const next = Object.assign(streaming ? async function* () { await never(); } : () => {
      forwards++;
      return passes ? Promise.resolve('forwarded') : never();
    }, { signal: control.signal });
    const out = fn(stalled as EngineInterface, { agentId: 'sub', args: '', tool: 'SendMessage', to: 'sub', message: 'm', reason: 'clear', props: {} }, next);
    const run: Promise<unknown> = streaming ? (out as AsyncGenerator).next() : out as Promise<unknown>;
    expect(await state(run), event).toBe('pending');
    control.abort('stalled');
    expect(await state(run), event).toBe(passes ? 'resolved:forwarded' : aborted);
    if (passes) expect(forwards, event).toBe(1);
  }
});

// `next(e)` over an empty conversation is refused by Claude Code, which shows a red line: the hook stays out of it.
test.each([
  { name: 'an empty conversation', messages: [], runs: false },
  { name: 'a user message', messages: [{ role: 'user', text: 'go', toolUses: [] }], runs: true },
  { name: 'an assistant message', messages: [{ role: 'assistant', text: 'done', toolUses: [] }], runs: true },
])('the compaction hook over $name', ({ messages, runs }) => {
  const matchers: unknown[] = [];
  const on = ((event: string, ...args: unknown[]) => { if (event === 'session.compact') matchers.push(args.length > 1 ? args[0] : {}); return { catch: () => {} }; }) as unknown as On;
  register(on, {});
  expect(matchers.map((matcher) => matches({ trigger: 'manual', messages }, matcher))).toEqual([runs]);
});
