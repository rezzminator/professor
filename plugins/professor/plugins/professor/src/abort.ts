// A hook's wait on work it does not own, raced against its own abort signal, pure; every feature's hooks use it.
// Claude Code pauses a hook's budget only while that hook's own `$` or `next` call is in flight, aborts
// `next.signal` at expiry and counts an overrun when the hook has not settled 5 s later; two overruns in a row
// end the shared hooks worker. A wait on a promise another hook started runs on this hook's clock, so the hook
// settles at the abort, starts no new `$` work and takes the answer it takes when it cannot check.

/** The signal aborted while the hook waited; the hook catches it and passes its event on whole. */
export class HookAborted extends Error {
  constructor() {
    super('Claude Code aborted the hook before its wait settled');
    this.name = 'HookAborted';
  }
}

/** Starts `start` and settles as its wait does, or rejects with HookAborted the moment `signal` aborts, its later
 * result or failure dropped; with the signal already aborted it rejects at once and `start` is never called, so an
 * aborted hook begins no new work. No signal: `start` alone. */
export function untilAborted<T>(start: () => Promise<T>, signal: AbortSignal | undefined): Promise<T> {
  if (signal === undefined) return start();
  if (signal.aborted) return Promise.reject(new HookAborted());
  const wait = start();
  return new Promise<T>((resolve, reject) => {
    const abort = () => reject(new HookAborted());
    signal.addEventListener('abort', abort, { once: true });
    wait.then(resolve, reject).finally(() => signal.removeEventListener('abort', abort));
  });
}

/** Bounds each pull without closing the stream underneath an abandoned dispatch. */
export async function* streamUntilAborted<C, R>(stream: AsyncGenerator<C, R>, signal?: AbortSignal): AsyncGenerator<C, R> {
  let back: unknown;
  let done = false;
  try {
    for (;;) {
      let item: IteratorResult<C, R>;
      try { item = await untilAborted(() => stream.next(back as never), signal); }
      catch (error) { if (signal?.aborted) done = true; throw error; }
      if (item.done) { done = true; return item.value; }
      back = yield item.value;
    }
  } finally {
    if (!done) void stream.return(undefined as never).catch(() => { /* The reader went on without it. */ });
  }
}

/** Rethrows anything but an abort. */
export function abortOnly(error: unknown): void {
  if (!(error instanceof HookAborted)) throw error;
}

/** What a hook does when its signal aborted a wait: proceed unchecked, never deny, one debug row and no screen line. Undefined for any other failure, which stays an error. */
export function abortedRow(error: unknown, action: string, loop: string): { level: 'debug'; event: 'hook-aborted'; msg: string } | undefined {
  if (!(error instanceof HookAborted)) return undefined;
  return { level: 'debug', event: 'hook-aborted', msg: `professor: ${action} from loop ${loop} was cut short: ${error.message}; proceeding unchecked` };
}
