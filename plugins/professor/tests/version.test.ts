import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { expect, it } from 'vitest';
import { VERSION } from '../plugins/professor/src/version.ts';

it('holds the version constant the log rows carry equal to the plugin manifest', () => {
  expect(VERSION).toBe(JSON.parse(readFileSync(resolve(__dirname, '../plugins/professor/.claude-plugin/plugin.json'), 'utf8')).version);
});
