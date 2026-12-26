import { spawnSync } from 'node:child_process';
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { afterEach, describe, expect, it } from 'vitest';

const script = join(fileURLToPath(import.meta.url), '../../scripts/claude-types.mjs');
const declarations = "// Written by Claude Code 1.2.3.\ndeclare module 'claude-code' {\n}\n";
const roots: string[] = [];

// A plugin root holding a stale declarations file, and a PATH holding only `claude`.
function generate(claude: string | undefined) {
  const root = mkdtempSync(join(tmpdir(), 'claude-types-test-'));
  roots.push(root);
  for (const dir of ['bin', 'types', 'plugins/professor/.claude-plugin']) mkdirSync(join(root, dir), { recursive: true });
  writeFileSync(join(root, 'plugins/professor/.claude-plugin/plugin.json'), JSON.stringify({ engines: { 'claude-code': '>=1.2.3' } }));
  const output = join(root, 'types/claude-code.d.ts');
  writeFileSync(output, 'stale');
  if (claude !== undefined) {
    writeFileSync(join(root, 'bin/claude'), `#!/bin/sh\n[ "$1" = --version ] && { echo '1.2.3 (Claude Code)'; exit 0; }\n${claude}`);
    chmodSync(join(root, 'bin/claude'), 0o755);
  }
  const run = spawnSync(process.execPath, [script, root], { env: { PATH: `${join(root, 'bin')}` }, encoding: 'utf8' });
  return { status: run.status, stderr: run.stderr, text: existsSync(output) ? readFileSync(output, 'utf8') : undefined };
}

afterEach(() => {
  for (const root of roots.splice(0)) rmSync(root, { recursive: true, force: true });
});

describe('claude-types', () => {
  it('copies what claude wrote, though claude exits non-zero without a login', () => {
    const dir = '"$CLAUDE_CODE_TMPDIR/skills/plugin-authoring/types"';
    const got = generate(`/bin/mkdir -p ${dir}\nprintf "// Written by Claude Code 1.2.3.\\ndeclare module 'claude-code' {\\n}\\n" > ${dir}/claude-code.d.ts\nexit 1\n`);
    expect([got.status, got.text]).toEqual([0, declarations]);
  });

  it.each([
    ['claude is missing', undefined, 'no claude on PATH; fix: npm install -g @anthropic-ai/claude-code@1.2.3'],
    ['claude writes no file', 'echo Not logged in\nexit 1\n', 'claude 1.2.3 wrote no claude-code declarations (exit 1): Not logged in'],
  ])('fails and leaves no stale file when %s', (_, claude, message) => {
    const got = generate(claude);
    expect([got.status, got.stderr.split('\n')[0], got.text]).toEqual([1, `claude-types: ${message}`, undefined]);
  });
});
