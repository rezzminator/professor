import { defineConfig } from 'vitest/config';

// No test or hook has a time limit: a slow host makes a run longer, never red. A hang is caught by the
// timeout-minutes of the CI job that runs the tests.
export default defineConfig({ test: { testTimeout: 0, hookTimeout: 0 } });
