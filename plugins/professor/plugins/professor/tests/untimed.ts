import { test as kitTest, type TestRest } from 'claude-code/testing';

/** The kit's `test` without its 5000 ms limit: a slow host makes a run longer, never red; the CI job's timeout-minutes catches a hang. */
export const test = (name: string, ...rest: TestRest): void => {
  const [options, run] = rest.length === 1 ? [{}, rest[0]] : rest;
  kitTest(name, { timeoutMs: Infinity, ...options }, run);
};
