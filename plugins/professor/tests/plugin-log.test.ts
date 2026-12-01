import { execFile } from 'node:child_process';
import { chmod, mkdir, mkdtemp, readFile, readdir, rm, stat, truncate, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { promisify } from 'node:util';
import { afterEach, describe, expect, it } from 'vitest';
import { appendArgv, levelRow, PLUGIN_LOG_CAP_BYTES, PLUGIN_LOG_HOLD_ROWS, PluginLogQueue, runAborted, type PluginLogIo } from '../plugins/professor/src/plugin-log';

const exec = promisify(execFile);
const TIMEOUT = '$.process.run failed: $.process.run(/bin/sh) aborted: still running after 15000ms';
const dirs: string[] = [];
afterEach(async () => { await Promise.all(dirs.splice(0).map((dir) => rm(dir, { recursive: true, force: true }))); });
const fresh = async () => { const dir = await mkdtemp(join(tmpdir(), 'plugin-log-v2-')); dirs.push(dir); return dir; };

const row = (event: string, level: 'error' | 'warning' | 'info' | 'debug' = 'info') => levelRow({ plugin: 'p', level, event, msg: event, where: 'test', session: 's1' }, Date.parse('2026-12-01T10:00:00.000Z'));
const nowEpoch = () => Math.floor(Date.now() / 1000);
const lines = async (path: string) => { try { return (await readFile(path, 'utf8')).split('\n').filter(Boolean).map((line) => JSON.parse(line).event); } catch (error: any) { if (error.code === 'ENOENT') return []; throw error; } };

/** A pid that has exited: a finished child's. */
const deadPid = async () => Number((await exec('/bin/sh', ['-c', 'echo $$'])).stdout.trim());

/** The real host doors over Node: /bin/sh runs for real; `path` prepends a directory to PATH. */
function nodeIo(opts: { path?: string; runs?: (string | undefined)[] } = {}): PluginLogIo {
  return {
    run: async (argv, cwd) => {
      opts.runs?.push(cwd);
      const env = { ...process.env, ...(opts.path ? { PATH: `${opts.path}:${process.env.PATH}` } : {}) };
      try { const out = await exec(argv[0]!, argv.slice(1), { cwd, env }); return { exitCode: 0, ...out }; }
      catch (error: any) { return { exitCode: typeof error.code === 'number' ? error.code : 1, stdout: error.stdout ?? '', stderr: error.stderr ?? String(error) }; }
    },
    read: (path) => readFile(path, 'utf8'),
    stat: (path) => stat(path),
  };
}

/** A `sleep` on PATH that records each call and runs `then` (a shell line) instead of sleeping. */
async function fakeSleep(then: string) {
  const bin = await fresh();
  const calls = join(bin, 'calls');
  await writeFile(join(bin, 'sleep'), `#!/bin/sh\nprintf 'x' >> '${calls}'\n${then}\n`);
  await chmod(join(bin, 'sleep'), 0o755);
  return { bin, slept: async () => { try { return (await readFile(calls, 'utf8')).length; } catch { return 0; } } };
}

describe('plugin log writer', () => {
  it('an uncontended append execs only rm: every other step is a builtin or a fork', async () => {
    const dir = await fresh();
    await writeFile(join(dir, 'info.jsonl'), row('zero'));
    const argv = appendArgv(dir, 'p', { epoch: nowEpoch(), id: 'b1', over: [] }, [row('one'), row('two', 'warning')]);
    const { stderr } = await exec('/bin/sh', ['-x', ...argv.slice(1)], { cwd: '/' });
    const words = [...new Set(stderr.split('\n').filter((line) => line.startsWith('+')).map((line) => line.replace(/^\++\s*/, '').split(/\s+/)[0]!).filter((word) => word !== '' && !word.includes('=')))];
    expect(words.length).toBeGreaterThan(5);
    const execs: string[] = [];
    for (const word of words) if (/ is \//.test((await exec('/bin/sh', ['-c', 'command -V "$1" 2>&1 || :', 'sh', word])).stdout)) execs.push(word);
    expect(execs, stderr).toEqual(['rm']);
    expect(stderr.split('\n').filter((line) => /^\++\s*rm /.test(line))).toHaveLength(1);
    expect(stderr.split('\n').filter((line) => /^\++\s*(date|cat|mkdir|mv|wc)\b/.test(line))).toEqual([]);
    expect(await lines(join(dir, 'info.jsonl'))).toEqual(['zero', 'one']);
    expect(await lines(join(dir, 'warnings.jsonl'))).toEqual(['two']);
    expect(await readdir(dir)).toEqual(expect.not.arrayContaining(['.lock']));
  });

  it('runs the writer in / for an absolute directory, the session directory for a relative one', async () => {
    const runs: (string | undefined)[] = [];
    const dir = await fresh();
    const queue = new PluginLogQueue(dir, 'p'); queue.add(row('one'));
    expect(await queue.flush(nodeIo({ runs }))).toEqual({ held: 0, lost: 0 });
    const relative = new PluginLogQueue('rel-logs', 'p'); relative.add(row('one'));
    await relative.flush({ ...nodeIo({ runs }), run: async (_argv, cwd) => (runs.push(cwd), { exitCode: 0, stdout: '', stderr: '' }) });
    expect(runs).toEqual(['/', undefined]);
  });

  it.each([
    ['killed after its append (lock reads its token done): not queued again', true, 0],
    ['killed before its append (lock reads its bare token): queued again', false, 1],
  ])('a timed-out batch %s, every row on disk once', async (_name, done, held) => {
    const dir = await fresh();
    const dead = await deadPid();
    const real = nodeIo();
    const queue = new PluginLogQueue(dir, 'p');
    queue.add(row('one'));
    const killed: PluginLogIo = {
      ...real,
      run: async (argv, cwd) => {
        if (done) { const out = await real.run(argv, cwd); expect(out.exitCode).toBe(0); }
        await writeFile(join(dir, '.lock'), `${dead} ${argv[6]} ${argv[7]}${done ? ' done' : ''}\n`);
        throw new Error(TIMEOUT);
      },
    };
    expect(await queue.flush(killed)).toEqual({ held, lost: 0 });
    queue.add(row('two'));
    expect(await queue.flush(real)).toEqual({ held: 0, lost: 0 });
    expect(await lines(join(dir, 'info.jsonl'))).toEqual(['one', 'two']);
    expect(await readdir(dir)).toEqual(['info.jsonl']);
  });

  it('a real writer whose release exec never ran leaves its token done: the timed-out batch is not queued again', async () => {
    const dir = await fresh();
    // An rm that never removes: the exec stall that kills the run after its append.
    const stalled = await fresh();
    await writeFile(join(stalled, 'rm'), '#!/bin/sh\nexit 0\n'); await chmod(join(stalled, 'rm'), 0o755);
    const real = nodeIo({ path: stalled });
    let token = '';
    const queue = new PluginLogQueue(dir, 'p'); queue.add(row('one'));
    const killed: PluginLogIo = { ...real, run: async (argv, cwd) => { expect((await real.run(argv, cwd)).exitCode).toBe(0); token = `${argv[6]} ${argv[7]} done`; throw new Error(TIMEOUT); } };
    expect(await queue.flush(killed)).toEqual({ held: 0, lost: 0 });
    expect((await readFile(join(dir, '.lock'), 'utf8')).replace(/^[0-9]+ /, '')).toBe(`${token}\n`);
    queue.add(row('two'));
    expect(await queue.flush(nodeIo())).toEqual({ held: 0, lost: 0 });
    expect(await lines(join(dir, 'info.jsonl'))).toEqual(['one', 'two']);
  });

  it('a lock reading another batch done is no proof: the batch is queued again', async () => {
    const dir = await fresh();
    const queue = new PluginLogQueue(dir, 'p'); queue.add(row('one'));
    const io: PluginLogIo = { ...nodeIo(), run: async (argv) => { await writeFile(join(dir, '.lock'), `1 ${argv[6]} other done\n`); throw new Error(TIMEOUT); } };
    expect(await queue.flush(io)).toEqual({ held: 1, lost: 0 });
  });

  it.each([
    ['a dead pid', async () => `${await deadPid()} ${nowEpoch()} b0`, 0],
    ['a live pid 31 s old', async () => `${process.pid} ${nowEpoch() - 31} b0`, 0],
    ['an empty lock (its claimer killed before the token)', async () => '', 19],
  ])('a file lock held by %s is broken and claimed', async (_name, token, sleeps) => {
    const dir = await fresh();
    const holder = await token();
    await writeFile(join(dir, '.lock'), holder === '' ? '' : `${holder}\n`);
    await writeFile(join(dir, `.lock.dead.${await deadPid()}`), 'left over\n');
    const sleep = await fakeSleep(':');
    const queue = new PluginLogQueue(dir, 'p'); queue.add(row('one'));
    expect(await queue.flush(nodeIo({ path: sleep.bin }))).toEqual({ held: 0, lost: 0 });
    expect(await sleep.slept()).toBe(sleeps);
    expect(await lines(join(dir, 'info.jsonl'))).toEqual(['one']);
    expect(await readdir(dir)).toEqual(['info.jsonl']);
  });

  it('a live holder exactly 30 s old is waited on, not broken', async () => {
    const dir = await fresh();
    const lock = join(dir, '.lock');
    await writeFile(lock, `${process.pid} ${nowEpoch() - 30} b0\n`);
    // The holder releases while the writer waits.
    const sleep = await fakeSleep(`/bin/rm -f '${lock}'`);
    const queue = new PluginLogQueue(dir, 'p'); queue.add(row('one'));
    expect(await queue.flush(nodeIo({ path: sleep.bin }))).toEqual({ held: 0, lost: 0 });
    expect(await sleep.slept()).toBe(1);
    expect(await lines(join(dir, 'info.jsonl'))).toEqual(['one']);
  });

  it('a live holder that never lets go fails the write after 200 rounds, rows kept', async () => {
    const dir = await fresh();
    await writeFile(join(dir, '.lock'), `${process.pid} ${nowEpoch()} b0\n`);
    const sleep = await fakeSleep(':');
    const queue = new PluginLogQueue(dir, 'p'); queue.add(row('one'));
    expect(await queue.flush(nodeIo({ path: sleep.bin }))).toEqual({ held: 1, lost: 0, error: `${dir}/.lock: lock held by another writer` });
    expect(await sleep.slept()).toBe(200);
  });

  it('a v1 directory lock of a dead pid is removed, its stage and dead directories swept, and claimed', async () => {
    const dir = await fresh();
    const dead = await deadPid();
    await mkdir(join(dir, '.lock')); await writeFile(join(dir, '.lock/pid'), `${dead} ${nowEpoch()}\n`);
    await mkdir(join(dir, `.lock.${dead}`)); await mkdir(join(dir, `.lock.dead.${dead}`));
    const queue = new PluginLogQueue(dir, 'p'); queue.add(row('one'));
    expect(await queue.flush(nodeIo())).toEqual({ held: 0, lost: 0 });
    expect(await lines(join(dir, 'info.jsonl'))).toEqual(['one']);
    expect(await readdir(dir)).toEqual(['info.jsonl']);
  });

  it('a v1 directory lock of a live pid is waited on', async () => {
    const dir = await fresh();
    await mkdir(join(dir, '.lock')); await writeFile(join(dir, '.lock/pid'), `${process.pid} ${nowEpoch()}\n`);
    const sleep = await fakeSleep(`/bin/rm -rf '${join(dir, '.lock')}'`);
    const queue = new PluginLogQueue(dir, 'p'); queue.add(row('one'));
    expect(await queue.flush(nodeIo({ path: sleep.bin }))).toEqual({ held: 0, lost: 0 });
    expect(await sleep.slept()).toBe(1);
  });

  it.each([
    ['$.process.run(/bin/sh) aborted', true],
    ['$.process.run failed: $.process.run(/bin/sh) aborted: still running after 15000ms', true],
    ['$.process.run(/bin/sh) aborted: still running', false],
    ['spawn denied', false],
  ])('runAborted(%j) is %s', (cause, aborted) => { expect(runAborted(cause)).toBe(aborted); });

  it('a timeout never shows; three non-abort failures in a row show one line; a success re-arms it', async () => {
    const dir = await fresh();
    const queue = new PluginLogQueue(dir, 'p');
    const failing = (cause: string): PluginLogIo => ({ ...nodeIo(), run: async () => { throw new Error(cause); } });
    const results = [];
    for (const cause of [TIMEOUT, 'spawn denied', TIMEOUT, 'spawn denied', TIMEOUT, 'spawn denied', 'spawn denied']) { queue.add(row('r')); results.push(await queue.flush(failing(cause))); }
    expect(results).toEqual([
      { held: 1, lost: 0 },
      { held: 2, lost: 0, error: 'spawn denied' },
      { held: 3, lost: 0 },
      { held: 4, lost: 0 },
      { held: 5, lost: 0 },
      { held: 6, lost: 0, screen: `p: plugin log ${dir} failed 3 times in a row: spawn denied; 6 rows are kept for the next write` },
      { held: 7, lost: 0 },
    ]);
    expect(await queue.flush(nodeIo())).toEqual({ held: 0, lost: 0 });
    expect(await lines(join(dir, 'info.jsonl'))).toHaveLength(7);
    queue.add(row('r'));
    expect(await queue.flush(failing('spawn denied'))).toEqual({ held: 1, lost: 0, error: 'spawn denied' });
  });

  it('rows dropped past the hold show at once, and the next write counts them', async () => {
    const dir = await fresh();
    const queue = new PluginLogQueue(dir, 'p');
    for (let at = 0; at < PLUGIN_LOG_HOLD_ROWS + 2; at += 1) queue.add(row('r'));
    const out = await queue.flush({ ...nodeIo(), run: async () => { throw new Error(TIMEOUT); } });
    expect(out).toEqual({ held: PLUGIN_LOG_HOLD_ROWS, lost: 0, screen: `p: plugin log ${dir} failed: ${TIMEOUT}; 2 unwritten rows were dropped past the ${PLUGIN_LOG_HOLD_ROWS}-row hold, ${PLUGIN_LOG_HOLD_ROWS} kept for the next write` });
    expect(await queue.flush(nodeIo())).toEqual({ held: 0, lost: 2 });
    expect(await lines(join(dir, 'errors.jsonl'))).toEqual(['plugin-log-rows-dropped']);
  });

  it.each([
    ['one byte over the cap moves aside', PLUGIN_LOG_CAP_BYTES + 1, true],
    ['exactly at the cap stays', PLUGIN_LOG_CAP_BYTES, false],
  ])('rotation: a level file %s', async (_name, size, moved) => {
    const dir = await fresh();
    await writeFile(join(dir, 'info.jsonl'), ''); await truncate(join(dir, 'info.jsonl'), size);
    await writeFile(join(dir, 'info.jsonl.1'), 'gen1\n');
    const queue = new PluginLogQueue(dir, 'p'); queue.add(row('one'));
    expect(await queue.flush(nodeIo())).toEqual({ held: 0, lost: 0 });
    const names = (await readdir(dir)).sort();
    if (moved) {
      expect(names).toEqual(['info.jsonl', 'info.jsonl.1', 'info.jsonl.2', 'warnings.jsonl']);
      expect((await stat(join(dir, 'info.jsonl.1'))).size).toBe(size);
      expect(await readFile(join(dir, 'info.jsonl.2'), 'utf8')).toBe('gen1\n');
      expect(await lines(join(dir, 'info.jsonl'))).toEqual(['one']);
      expect(JSON.parse(await readFile(join(dir, 'warnings.jsonl'), 'utf8'))).toEqual({ ts: '2026-12-01T10:00:00.000Z', plugin: 'p', level: 'warning', event: 'log-capped', msg: `level file exceeded ${PLUGIN_LOG_CAP_BYTES} bytes; moved aside`, where: 'src/plugin-log.ts#APPEND_SCRIPT', session: 's1', detail: { file: 'info.jsonl' } });
    } else {
      expect(names).toEqual(['info.jsonl', 'info.jsonl.1']);
      expect((await stat(join(dir, 'info.jsonl'))).size).toBe(size + row('one').length);
    }
  });
});
