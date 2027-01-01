import { HookAborted } from './abort';

// A feature may fail on either side of next. Run what remains, but never replay a
// tool, compaction or model request that already ran, or swallow its own failure.
export async function isolate<E, R, N extends (event: E) => Promise<R>>(
  event: E, next: N, part: (next: N) => R | Promise<R>, failed: (error: unknown) => void, passAbort = false,
): Promise<R> {
  let downstream: Promise<R> | undefined;
  let rejected = false;
  const forward = Object.assign((passed: E) => downstream ??= (async () => {
    try { return await next(passed); }
    catch (error) { rejected = true; throw error; }
  })(), next);
  try { return await part(forward); }
  catch (error) {
    if (rejected) throw error;
    if (error instanceof HookAborted) {
      if (!passAbort) throw error;
      return forward(event);
    }
    failed(error);
    return forward(event);
  }
}

// The streaming features delegate the whole stream. Remember its return value
// separately from its chunks, which must not be buffered or played back.
export async function* isolateStream<E, C, R, N extends (event: E) => AsyncGenerator<C, R>>(
  event: E, next: N, part: (next: N) => AsyncGenerator<C, R>, failed: (error: unknown) => void,
): AsyncGenerator<C, R> {
  let settled: { value: R } | undefined;
  let rejected = false;
  const forward = Object.assign(async function* (passed: E) {
    try {
      const value = yield* next(passed);
      settled = { value };
      return value;
    } catch (error) { rejected = true; throw error; }
  }, next);
  try { return yield* part(forward); }
  catch (error) {
    if (rejected || error instanceof HookAborted) throw error;
    failed(error);
    return settled === undefined ? yield* next(event) : settled.value;
  }
}
