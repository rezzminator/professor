import { spawnSync } from 'node:child_process';
import { mkdtempSync, readdirSync, rmSync, utimesSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { afterEach, expect, test } from 'vitest';
import { RETENTION_SCRIPT, retentionFailure, stateRetentionArgv } from '../../plugins/professor/src/keepwarm/retention.ts';
import { Harness } from './stand-in.ts';

const dirs: string[] = [];
afterEach(() => { for (const dir of dirs.splice(0)) rmSync(dir, { recursive: true, force: true }); });

test.each([
  { name: 'an absolute sessions directory', dir: '/state/sessions', argv: ['/bin/sh', '-c', RETENTION_SCRIPT, 'retention', '20160', '/state/sessions', '????????-????-????-????-????????????.json', 's1.json', '/state/sessions', '.????????-????-????-????-????????????.*.tmp', '.s1.*.tmp'] },
  { name: 'no sessions directory', dir: '', argv: undefined },
  { name: 'a relative sessions directory', dir: 'state/sessions', argv: undefined },
])('the state retention for $name', ({ dir, argv }) => expect(stateRetentionArgv(dir, 's1')).toEqual(argv));

const VANISHED = "find: '/s/a.json': No such file or directory\nfind: '/s/b.json': No such file or directory\n";
test.each([
  { name: 'exit 0', out: { exitCode: 0, stderr: 'find: permission denied\n' }, failure: undefined },
  { name: 'only vanished files', out: { exitCode: 1, stderr: VANISHED }, failure: undefined },
  { name: 'a non-zero exit with no stderr', out: { exitCode: 2, stderr: '' }, failure: 'exited 2: ' },
  { name: 'vanished files beside a permission error', out: { exitCode: 1, stderr: `${VANISHED}find: '/s': Permission denied\n` }, failure: "exited 1: find: '/s': Permission denied" },
])('the retention failure for $name', ({ out, failure }) => expect(retentionFailure(out)).toBe(failure));

test('the retention deletes the state files untouched past 14 days, sparing the running session and every younger file', () => {
  const dir = mkdtempSync(join(tmpdir(), 'kw-retention-')); dirs.push(dir);
  const day = 86_400_000, now = Date.now();
  // Another program's files in a folder the variable names are no session's: only UUID-named ones are.
  const files: Record<string, number> = { '0b9e6a3c-4f1d-4c2a-9a7e-1d2c3b4a5f60.json': 15 * day, '7c1d2e3f-8a9b-4c0d-9e1f-2a3b4c5d6e7f.json': 13 * day, '5f0c1e2d-3b4a-4c5d-8e6f-7a8b9c0d1e2f.json': 30 * day, '.0b9e6a3c-4f1d-4c2a-9a7e-1d2c3b4a5f60.1.tmp': 15 * day, '.5f0c1e2d-3b4a-4c5d-8e6f-7a8b9c0d1e2f.2.tmp': 30 * day, 'other.txt': 30 * day, 'other.json': 30 * day, '.other.1.tmp': 30 * day, '9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d.json': 14 * day - 60_000 };
  for (const [name, age] of Object.entries(files)) { writeFileSync(join(dir, name), '{}'); utimesSync(join(dir, name), (now - age) / 1000, (now - age) / 1000); }
  const argv = stateRetentionArgv(dir, '5f0c1e2d-3b4a-4c5d-8e6f-7a8b9c0d1e2f')!;
  const run = spawnSync(argv[0]!, argv.slice(1), { cwd: '/', encoding: 'utf8' });
  expect({ status: run.status, stderr: run.stderr, left: readdirSync(dir).sort() }).toEqual({ status: 0, stderr: '', left: ['.5f0c1e2d-3b4a-4c5d-8e6f-7a8b9c0d1e2f.2.tmp', '.other.1.tmp', '5f0c1e2d-3b4a-4c5d-8e6f-7a8b9c0d1e2f.json', '7c1d2e3f-8a9b-4c0d-9e1f-2a3b4c5d6e7f.json', '9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d.json', 'other.json', 'other.txt'].sort() });
  const gone = stateRetentionArgv(join(dir, 'missing'), '5f0c1e2d-3b4a-4c5d-8e6f-7a8b9c0d1e2f')!;
  expect(spawnSync(gone[0]!, gone.slice(1), { cwd: '/', encoding: 'utf8' }).status).toBe(0);
});

test.each([
  { name: 'a failed one is one warning row', stderr: 'find: permission denied\n', rows: ['deleting session state files older than 14 days failed: exited 1: find: permission denied; they stay until the next session start'] },
  { name: 'files another session already deleted are no warning row', stderr: VANISHED, rows: [] },
  { name: 'files another session already deleted beside a permission error name only the error', stderr: `${VANISHED}find: '/kw-state': Permission denied\n`, rows: ["deleting session state files older than 14 days failed: exited 1: find: '/kw-state': Permission denied; they stay until the next session start"] },
])('session start runs the state retention once from /: $name', async ({ stderr, rows }) => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs', PROFESSOR_KEEPWARM_STATE_DIR: '/kw-state' });
  const runs: { argv: string[]; cwd?: string }[] = [];
  const run = h.engine.process.run.bind(h.engine.process);
  (h.engine.process as any).run = async (argv: string[], init?: { cwd?: string }) => {
    if (argv[3] !== 'retention') return run(argv as never, init as never);
    runs.push({ argv, ...(init?.cwd === undefined ? {} : { cwd: init.cwd }) });
    return { exitCode: 1, stdout: '', stderr };
  };
  await h.start(); await h.settle();
  expect(runs).toEqual([{ argv: stateRetentionArgv('/kw-state', h.id), cwd: '/' }]);
  expect(h.writes.map((w) => JSON.parse(w)).filter((r) => r.event === 'retention-failed').map((r) => [r.level, r.msg])).toEqual(rows.map((msg) => ['warning', msg]));
});
