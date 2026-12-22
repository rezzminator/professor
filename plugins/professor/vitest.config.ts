import { defineConfig } from 'vitest/config';

// A test's time limit only catches a hang. The plugin log writers' tests run real shell appends under one lock and the
// list and menu tests render hundreds of rows: a second or more each, and on a loaded host they pass the 5 s default,
// timing out in a whole run and passing alone.
export default defineConfig({ test: { testTimeout: 60_000 } });
