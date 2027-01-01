import { execFile } from 'node:child_process';
import { chmod, mkdir, mkdtemp, readFile, readdir, rm, stat, truncate, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { promisify } from 'node:util';
import { afterEach, describe, expect, it, test } from 'vitest';
import { appendArgv, levelRow, PLUGIN_LOG_CAP_BYTES, PLUGIN_LOG_HOLD_ROWS, PluginLogQueue, runAborted, endFlush, type PluginLogIo } from '../../plugins/professor/src/plugin-log';

const exec = promisify(execFile);
const TIMEOUT = '$.process.run failed: $.process.run(/bin/sh) aborted: still running after 15000ms';
const dirs: string[] = [];
afterEach(async () => { await Promise.all(dirs.splice(0).map((dir) => rm(dir, { recursive: true, force: true }))); });
const fresh = async () => { const dir = await mkdtemp(join(tmpdir(), 'plugin-log-v2-')); dirs.push(dir); return dir; };

const row = (event: string, level: 'error' | 'warning' | 'info' | 'debug' = 'info') => levelRow({ plugin: 'p', version: '1.2.3', level, event, msg: event, where: 'test', session: 's1' }, Date.parse('2026-12-01T10:00:00.000Z'));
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
  it('keys a row ts, plugin, version, level, event, msg, where, session, and keeps version whole when the row shortens', () => {
    expect(row('one')).toBe('{"ts":"2026-12-01T10:00:00.000Z","plugin":"p","version":"1.2.3","level":"info","event":"one","msg":"one","where":"test","session":"s1"}\n');
    const long = JSON.parse(levelRow({ plugin: 'p', version: '1.2.3', level: 'info', event: 'e', msg: 'm'.repeat(9000), where: 'test' }, 0));
    expect([long.version, Object.keys(long)]).toEqual(['1.2.3', ['ts', 'plugin', 'version', 'level', 'event', 'msg', 'where', 'detail']]);
  });
  it('an uncontended append execs only mv, its release: every other step is a builtin or a fork', async () => {
    const dir = await fresh();
    await writeFile(join(dir, 'info.jsonl'), row('zero'));
    const argv = appendArgv(dir, 'p', '1.2.3', { epoch: nowEpoch(), id: 'b1', over: [] }, [row('one'), row('two', 'warning')]);
    const { stderr } = await exec('/bin/sh', ['-x', ...argv.slice(1)], { cwd: '/' });
    const words = [...new Set(stderr.split('\n').filter((line) => line.startsWith('+')).map((line) => line.replace(/^\++\s*/, '').split(/\s+/)[0]!).filter((word) => word !== '' && !word.includes('=')))];
    expect(words.length).toBeGreaterThan(5);
    const execs: string[] = [];
    for (const word of words) if (/ is \//.test((await exec('/bin/sh', ['-c', 'command -V "$1" 2>&1 || :', 'sh', word])).stdout)) execs.push(word);
    expect(execs, stderr).toEqual(['mv']);
    expect(stderr.split('\n').filter((line) => /^\++\s*mv /.test(line))).toHaveLength(1);
    expect(stderr.split('\n').filter((line) => /^\++\s*(date|cat|mkdir|rm|wc)\b/.test(line))).toEqual([]);
    expect(await lines(join(dir, 'info.jsonl'))).toEqual(['zero', 'one']);
    expect(await lines(join(dir, 'warnings.jsonl'))).toEqual(['two']);
    expect(await readdir(dir)).toEqual(expect.not.arrayContaining(['.lock']));
    expect((await readFile(join(dir, '.lock.released'), 'utf8')).replace(/^[0-9]+ /, '')).toBe(`${argv[7]} b1 done\n`);
  });

  it('runs the writer in / for an absolute directory, the session directory for a relative one', async () => {
    const runs: (string | undefined)[] = [];
    const dir = await fresh();
    const queue = new PluginLogQueue(dir, 'p', '1.2.3'); queue.add(row('one'));
    expect(await queue.flush(nodeIo({ runs }))).toEqual({ held: 0, lost: 0 });
    const relative = new PluginLogQueue('rel-logs', 'p', '1.2.3'); relative.add(row('one'));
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
    const queue = new PluginLogQueue(dir, 'p', '1.2.3');
    queue.add(row('one'));
    const killed: PluginLogIo = {
      ...real,
      run: async (argv, cwd) => {
        if (done) { const out = await real.run(argv, cwd); expect(out.exitCode).toBe(0); }
        await writeFile(join(dir, '.lock'), `${dead} ${argv[7]} ${argv[8]}${done ? ' done' : ''}\n`);
        throw new Error(TIMEOUT);
      },
    };
    expect(await queue.flush(killed)).toEqual({ held, lost: 0 });
    queue.add(row('two'));
    expect(await queue.flush(real)).toEqual({ held: 0, lost: 0 });
    expect(await lines(join(dir, 'info.jsonl'))).toEqual(['one', 'two']);
    // The next writer broke the dead holder's lock; a done token it broke is kept aside as the batch's proof.
    expect((await readdir(dir)).sort()).toEqual(done ? ['.lock.done', '.lock.released', 'info.jsonl'] : ['.lock.released', 'info.jsonl']);
  });

  it('a real writer whose release exec never ran leaves its token done: the timed-out batch is not queued again', async () => {
    const dir = await fresh();
    // An mv that never moves: the exec stall that kills the run after its append.
    const stalled = await fresh();
    await writeFile(join(stalled, 'mv'), '#!/bin/sh\nexit 0\n'); await chmod(join(stalled, 'mv'), 0o755);
    const real = nodeIo({ path: stalled });
    let token = '';
    const queue = new PluginLogQueue(dir, 'p', '1.2.3'); queue.add(row('one'));
    const killed: PluginLogIo = { ...real, run: async (argv, cwd) => { expect((await real.run(argv, cwd)).exitCode).toBe(0); token = `${argv[7]} ${argv[8]} done`; throw new Error(TIMEOUT); } };
    expect(await queue.flush(killed)).toEqual({ held: 0, lost: 0 });
    expect((await readFile(join(dir, '.lock'), 'utf8')).replace(/^[0-9]+ /, '')).toBe(`${token}\n`);
    queue.add(row('two'));
    expect(await queue.flush(nodeIo())).toEqual({ held: 0, lost: 0 });
    expect(await lines(join(dir, 'info.jsonl'))).toEqual(['one', 'two']);
  });

  it('a batch killed after its append is not queued again once another writer broke its done lock', async () => {
    const dir = await fresh();
    // An mv that never moves: the exec stall that kills the run after its append, its shell then gone.
    const stalled = await fresh();
    await writeFile(join(stalled, 'mv'), '#!/bin/sh\nexit 0\n'); await chmod(join(stalled, 'mv'), 0o755);
    const real = nodeIo({ path: stalled });
    const other = new PluginLogQueue(dir, 'p', '1.2.3'); other.add(row('two'));
    let second: unknown;
    const queue = new PluginLogQueue(dir, 'p', '1.2.3'); queue.add(row('one'));
    const killed: PluginLogIo = { ...real, run: async (argv, cwd) => {
      expect((await real.run(argv, cwd)).exitCode).toBe(0);
      // Before the killed run's JS looks, another session's writer breaks the dead holder's lock and appends.
      second = await other.flush(nodeIo());
      throw new Error(TIMEOUT);
    } };
    expect(await queue.flush(killed)).toEqual({ held: 0, lost: 0 });
    expect(second).toEqual({ held: 0, lost: 0 });
    expect(await lines(join(dir, 'info.jsonl'))).toEqual(['one', 'two']);
  });

  it('a batch whose run is aborted after its release is not queued again: its token reads done in .lock.released', async () => {
    const dir = await fresh();
    const real = nodeIo();
    const queue = new PluginLogQueue(dir, 'p', '1.2.3'); queue.add(row('one'));
    const late: PluginLogIo = { ...real, run: async (argv, cwd) => { expect((await real.run(argv, cwd)).exitCode).toBe(0); throw new Error(TIMEOUT); } };
    expect(await queue.flush(late)).toEqual({ held: 0, lost: 0 });
    queue.add(row('two'));
    expect(await queue.flush(real)).toEqual({ held: 0, lost: 0 });
    expect(await lines(join(dir, 'info.jsonl'))).toEqual(['one', 'two']);
  });

  it('an aborted batch the lock proves written re-arms the streak: the next failure reports its error again', async () => {
    const dir = await fresh();
    const dead = await deadPid();
    const real = nodeIo();
    const failing: PluginLogIo = { ...real, run: async () => { throw new Error('spawn denied'); } };
    const killed: PluginLogIo = { ...real, run: async (argv, cwd) => {
      expect((await real.run(argv, cwd)).exitCode).toBe(0);
      await writeFile(join(dir, '.lock'), `${dead} ${argv[7]} ${argv[8]} done\n`);
      throw new Error(TIMEOUT);
    } };
    const queue = new PluginLogQueue(dir, 'p', '1.2.3');
    queue.add(row('one'));
    expect(await queue.flush(failing)).toEqual({ held: 1, lost: 0, error: 'spawn denied' });
    expect(await queue.flush(killed)).toEqual({ held: 0, lost: 0 });
    queue.add(row('two'));
    expect(await queue.flush(failing)).toEqual({ held: 1, lost: 0, error: 'spawn denied' });
    expect(await lines(join(dir, 'info.jsonl'))).toEqual(['one']);
  });

  it('a lock reading another batch done is no proof: the batch is queued again', async () => {
    const dir = await fresh();
    const queue = new PluginLogQueue(dir, 'p', '1.2.3'); queue.add(row('one'));
    const io: PluginLogIo = { ...nodeIo(), run: async (argv) => { await writeFile(join(dir, '.lock'), `1 ${argv[7]} other done\n`); throw new Error(TIMEOUT); } };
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
    const queue = new PluginLogQueue(dir, 'p', '1.2.3'); queue.add(row('one'));
    expect(await queue.flush(nodeIo({ path: sleep.bin }))).toEqual({ held: 0, lost: 0 });
    expect(await sleep.slept()).toBe(sleeps);
    expect(await lines(join(dir, 'info.jsonl'))).toEqual(['one']);
    expect((await readdir(dir)).sort()).toEqual(['.lock.released', 'info.jsonl']);
  });

  it('writers flushing at once each land every row exactly once, whole, under the one lock', async () => {
    const dir = await fresh();
    const big = 'x'.repeat(3_900);
    const writers = Array.from({ length: 8 }, (_, w) => {
      const queue = new PluginLogQueue(dir, 'p', '1.2.3');
      for (let n = 0; n < 80; n += 1) queue.add(levelRow({ plugin: 'p', version: '1.2.3', level: 'info', event: `w${w}-${n}`, msg: big, where: 'test' }, Date.parse('2026-12-01T10:00:00.000Z')));
      return queue;
    });
    // A contended writer waits for the release itself, not 0.05 s a round: a slow host spends no round on a held lock.
    // Bounded at 1 s a round, so a writer that never gets the lock runs out of rounds and fails instead of running for ever.
    const sleep = await fakeSleep(`n=0; while [ -e '${join(dir, '.lock')}' ] && [ $n -lt 20 ]; do /bin/sleep 0.05; n=$((n + 1)); done`);
    const results = await Promise.all(writers.map((queue) => queue.flush(nodeIo({ path: sleep.bin }))));
    expect(results).toEqual(writers.map(() => ({ held: 0, lost: 0 })));
    const written = await lines(join(dir, 'info.jsonl'));
    const expected = writers.flatMap((_, w) => Array.from({ length: 80 }, (__, n) => `w${w}-${n}`));
    expect([...written].sort()).toEqual([...expected].sort());
    // Each writer's rows keep their order: no batch is split or replayed.
    for (let w = 0; w < writers.length; w += 1) expect(written.filter((event) => event.startsWith(`w${w}-`))).toEqual(expected.filter((event) => event.startsWith(`w${w}-`)));
    // A writer that reads another's `{token} done` and finds its pid gone the next instant keeps that proof in `.lock.done`
    // by design (a killed batch's JS may still read it), so the slot may stand; when it does, it holds a done token.
    const names = (await readdir(dir)).sort();
    expect(names.filter((name) => name !== '.lock.done')).toEqual(['.lock.released', 'info.jsonl']);
    if (names.includes('.lock.done')) expect(await readFile(join(dir, '.lock.done'), 'utf8')).toMatch(/^[0-9]+ [0-9]+ [0-9a-z]+ done\n$/);
  });

  it('a writer whose lock another writer took mid-batch waits for that holder before its next row', async () => {
    const dir = await fresh();
    const lock = join(dir, '.lock');
    await writeFile(join(dir, 'info.jsonl'), row('zero'));
    // The rotation check's wc is the moment a racing breaker hands the lock to a live writer; that writer releases while this one waits.
    const bin = await fresh();
    await writeFile(join(bin, 'wc'), `#!/bin/sh\nprintf '%s %s b9\\n' ${process.pid} ${nowEpoch()} > '${lock}'\nexec /usr/bin/wc "$@"\n`);
    await chmod(join(bin, 'wc'), 0o755);
    const sleep = await fakeSleep(`/bin/rm -f '${lock}'`);
    await writeFile(join(sleep.bin, 'wc'), await readFile(join(bin, 'wc'), 'utf8'));
    await chmod(join(sleep.bin, 'wc'), 0o755);
    const out = await nodeIo({ path: sleep.bin }).run(appendArgv(dir, 'p', '1.2.3', { epoch: nowEpoch(), id: 'b1', over: ['info.jsonl'] }, [row('one'), row('two')]), '/');
    expect([out.exitCode, out.stderr]).toEqual([0, '']);
    expect(await sleep.slept()).toBe(1);
    expect(await lines(join(dir, 'info.jsonl'))).toEqual(['zero', 'one', 'two']);
    expect((await readdir(dir)).sort()).toEqual(['.lock.released', 'info.jsonl']);
  });

  it('a writer whose lock is taken mid-batch and put back holding its own token goes on at once', async () => {
    const dir = await fresh();
    const lock = join(dir, '.lock');
    await writeFile(join(dir, 'info.jsonl'), row('zero'));
    // The rotation check's wc is the moment a racing breaker moves this writer's lock aside; its put-back lands during the one wait.
    const sleep = await fakeSleep(`/bin/cp "\${0%/*}/own" '${lock}'`);
    await writeFile(join(sleep.bin, 'wc'), `#!/bin/sh\n/bin/cp '${lock}' "\${0%/*}/own"\nprintf '%s %s b9\\n' ${process.pid} ${nowEpoch()} > '${lock}'\nexec /usr/bin/wc "$@"\n`);
    await chmod(join(sleep.bin, 'wc'), 0o755);
    const out = await nodeIo({ path: sleep.bin }).run(appendArgv(dir, 'p', '1.2.3', { epoch: nowEpoch(), id: 'b1', over: ['info.jsonl'] }, [row('one'), row('two')]), '/');
    expect([out.exitCode, out.stderr]).toEqual([0, '']);
    expect(await sleep.slept()).toBe(1);
    expect(await lines(join(dir, 'info.jsonl'))).toEqual(['zero', 'one', 'two']);
    expect((await readdir(dir)).sort()).toEqual(['.lock.released', 'info.jsonl']);
  });

  it('a writer whose mid-batch re-claim times out appends the rest unlocked: no row is written twice', async () => {
    const dir = await fresh();
    const lock = join(dir, '.lock');
    await writeFile(join(dir, 'info.jsonl'), row('zero'));
    // The rotation check's wc hands the lock to a live writer that never lets go.
    const sleep = await fakeSleep(':');
    await writeFile(join(sleep.bin, 'wc'), `#!/bin/sh\nprintf '%s %s b9\\n' ${process.pid} ${nowEpoch()} > '${lock}'\nexec /usr/bin/wc "$@"\n`);
    await chmod(join(sleep.bin, 'wc'), 0o755);
    const out = await nodeIo({ path: sleep.bin }).run(appendArgv(dir, 'p', '1.2.3', { epoch: nowEpoch(), id: 'b1', over: ['info.jsonl'] }, [row('one'), row('two')]), '/');
    expect([out.exitCode, out.stderr]).toEqual([0, '']);
    expect(await sleep.slept()).toBe(200);
    expect(await lines(join(dir, 'info.jsonl'))).toEqual(['zero', 'one', 'two']);
    expect([(await readdir(dir)).sort(), (await readFile(lock, 'utf8')).split(' ')[2]]).toEqual([['.lock', 'info.jsonl'], 'b9\n']);
  });

  it('a release whose mv fails after the append still counts the batch written', async () => {
    const dir = await fresh();
    const bin = await fresh();
    await writeFile(join(bin, 'mv'), '#!/bin/sh\necho "mv: cannot stat" >&2\nexit 1\n');
    await chmod(join(bin, 'mv'), 0o755);
    const queue = new PluginLogQueue(dir, 'p', '1.2.3'); queue.add(row('one'));
    expect(await queue.flush(nodeIo({ path: bin }))).toEqual({ held: 0, lost: 0 });
    expect(await lines(join(dir, 'info.jsonl'))).toEqual(['one']);
  });

  it('a live holder exactly 30 s old is waited on, not broken', async () => {
    const dir = await fresh();
    const lock = join(dir, '.lock');
    // One epoch for holder and writer: a second ticking between two clock reads would make the holder 31 s old.
    const epoch = nowEpoch();
    await writeFile(lock, `${process.pid} ${epoch - 30} b0\n`);
    // The holder releases while the writer waits.
    const sleep = await fakeSleep(`/bin/rm -f '${lock}'`);
    const out = await nodeIo({ path: sleep.bin }).run(appendArgv(dir, 'p', '1.2.3', { epoch, id: 'b1', over: [] }, [row('one')]), '/');
    expect([out.exitCode, out.stderr]).toEqual([0, '']);
    expect(await sleep.slept()).toBe(1);
    expect(await lines(join(dir, 'info.jsonl'))).toEqual(['one']);
  });

  it('a live holder that never lets go fails the write after 200 rounds, rows kept', async () => {
    const dir = await fresh();
    await writeFile(join(dir, '.lock'), `${process.pid} ${nowEpoch()} b0\n`);
    const sleep = await fakeSleep(':');
    const queue = new PluginLogQueue(dir, 'p', '1.2.3'); queue.add(row('one'));
    expect(await queue.flush(nodeIo({ path: sleep.bin }))).toEqual({ held: 1, lost: 0, error: `${dir}/.lock: lock held by another writer` });
    expect(await sleep.slept()).toBe(200);
  });

  it('a v1 directory lock of a dead pid is removed, its stage and dead directories swept, and claimed', async () => {
    const dir = await fresh();
    const dead = await deadPid();
    await mkdir(join(dir, '.lock')); await writeFile(join(dir, '.lock/pid'), `${dead} ${nowEpoch()}\n`);
    await mkdir(join(dir, `.lock.${dead}`)); await mkdir(join(dir, `.lock.dead.${dead}`));
    const queue = new PluginLogQueue(dir, 'p', '1.2.3'); queue.add(row('one'));
    expect(await queue.flush(nodeIo())).toEqual({ held: 0, lost: 0 });
    expect(await lines(join(dir, 'info.jsonl'))).toEqual(['one']);
    expect((await readdir(dir)).sort()).toEqual(['.lock.released', 'info.jsonl']);
  });

  it('a v1 directory lock of a live pid is waited on', async () => {
    const dir = await fresh();
    await mkdir(join(dir, '.lock')); await writeFile(join(dir, '.lock/pid'), `${process.pid} ${nowEpoch()}\n`);
    const sleep = await fakeSleep(`/bin/rm -rf '${join(dir, '.lock')}'`);
    const queue = new PluginLogQueue(dir, 'p', '1.2.3'); queue.add(row('one'));
    expect(await queue.flush(nodeIo({ path: sleep.bin }))).toEqual({ held: 0, lost: 0 });
    expect(await sleep.slept()).toBe(1);
  });

  it.each([
    ['a live v1 writer', () => process.pid, 0, 25],
    ['a dead v1 writer', deadPid, 0, 0],
    ['a live v1 writer 31 s old', () => process.pid, 31, 0],
  ])('a v1 directory lock whose token is renamed to the claim of %s is waited on while that claim is live, else broken', async (_name, claimer, age, sleeps) => {
    const dir = await fresh();
    await mkdir(join(dir, '.lock'));
    await writeFile(join(dir, `.lock/pid.claim.${nowEpoch() - age}.${await claimer()}`), `${process.pid} ${nowEpoch()}\n`);
    // The claimer finishes at the 25th wait round, past the 20 rounds an empty lock is given.
    const sleep = await fakeSleep(`[ "$(wc -c < "\${0%/*}/calls")" -lt 25 ] || /bin/rm -rf '${join(dir, '.lock')}'`);
    const queue = new PluginLogQueue(dir, 'p', '1.2.3'); queue.add(row('one'));
    expect(await queue.flush(nodeIo({ path: sleep.bin }))).toEqual({ held: 0, lost: 0 });
    expect(await sleep.slept()).toBe(sleeps);
    expect(await lines(join(dir, 'info.jsonl'))).toEqual(['one']);
  });

  it.each([
    ['$.process.run(/bin/sh) aborted', true],
    ['$.process.run failed: $.process.run(/bin/sh) aborted: still running after 15000ms', true],
    ['$.process.run(/bin/sh) aborted: still running', false],
    ['spawn denied', false],
  ])('runAborted(%j) is %s', (cause, aborted) => { expect(runAborted(cause)).toBe(aborted); });

  it('a timeout never shows; three non-abort failures in a row show one line; a success re-arms it', async () => {
    const dir = await fresh();
    const queue = new PluginLogQueue(dir, 'p', '1.2.3');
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
    const queue = new PluginLogQueue(dir, 'p', '1.2.3');
    for (let at = 0; at < PLUGIN_LOG_HOLD_ROWS + 2; at += 1) queue.add(row('r'));
    const out = await queue.flush({ ...nodeIo(), run: async () => { throw new Error(TIMEOUT); } });
    expect(out).toEqual({ held: PLUGIN_LOG_HOLD_ROWS, lost: 0, screen: `p: plugin log ${dir} failed: ${TIMEOUT}; 2 unwritten rows were dropped past the ${PLUGIN_LOG_HOLD_ROWS}-row hold, ${PLUGIN_LOG_HOLD_ROWS} kept for the next write` });
    expect(await queue.flush(nodeIo())).toEqual({ held: 0, lost: 2 });
    expect(await lines(join(dir, 'errors.jsonl'))).toEqual(['plugin-log-rows-dropped']);
    expect(JSON.parse(await readFile(join(dir, 'errors.jsonl'), 'utf8'))).toMatchObject({ plugin: 'p', version: '1.2.3', event: 'plugin-log-rows-dropped', detail: { rows: 2 } });
  });

  it.each([
    ['an info file one byte over the cap moves aside, its cap row a warning', 'info', PLUGIN_LOG_CAP_BYTES + 1, true],
    ['an info file exactly at the cap stays', 'info', PLUGIN_LOG_CAP_BYTES, false],
    ['a debug file one byte over the cap moves aside, its cap row at debug in the new debug.jsonl', 'debug', PLUGIN_LOG_CAP_BYTES + 1, true],
  ] as const)('rotation: %s', async (_name, level, size, moved) => {
    const dir = await fresh();
    const file = `${level}.jsonl`;
    await writeFile(join(dir, file), ''); await truncate(join(dir, file), size);
    await writeFile(join(dir, `${file}.1`), 'gen1\n');
    const queue = new PluginLogQueue(dir, 'p', '1.2.3'); queue.add(row('one', level));
    expect(await queue.flush(nodeIo())).toEqual({ held: 0, lost: 0 });
    const names = (await readdir(dir)).filter((name) => name !== '.lock.released').sort();
    const capRow = (rowLevel: string) => ({ ts: '2026-12-01T10:00:00.000Z', plugin: 'p', version: '1.2.3', level: rowLevel, event: 'log-capped', msg: `level file exceeded ${PLUGIN_LOG_CAP_BYTES} bytes; moved aside`, where: 'src/plugin-log.ts#APPEND_SCRIPT', session: 's1', detail: { file } });
    if (moved) {
      expect((await stat(join(dir, `${file}.1`))).size).toBe(size);
      expect(await readFile(join(dir, `${file}.2`), 'utf8')).toBe('gen1\n');
      if (level === 'debug') {
        expect(names).toEqual(['debug.jsonl', 'debug.jsonl.1', 'debug.jsonl.2']);
        const rows = (await readFile(join(dir, 'debug.jsonl'), 'utf8')).split('\n').filter(Boolean).map((text) => JSON.parse(text));
        expect([rows[0], rows[1].event, rows.length]).toEqual([capRow('debug'), 'one', 2]);
      } else {
        expect(names).toEqual(['info.jsonl', 'info.jsonl.1', 'info.jsonl.2', 'warnings.jsonl']);
        expect(await lines(join(dir, 'info.jsonl'))).toEqual(['one']);
        expect(JSON.parse(await readFile(join(dir, 'warnings.jsonl'), 'utf8'))).toEqual(capRow('warning'));
      }
    } else {
      expect(names).toEqual(['info.jsonl', 'info.jsonl.1']);
      expect((await stat(join(dir, 'info.jsonl'))).size).toBe(size + row('one').length);
    }
  });
});

test.each([
  { name: 'writes that finish first', work: 'resolve', sleep: 'hold', dispatch: 'live', result: undefined, waits: [{ ms: 500, stopped: true }] },
  { name: 'writes held past the bound', work: 'hold', sleep: 'resolve', dispatch: 'live', result: undefined, waits: [{ ms: 500, stopped: true }] },
  { name: 'a dispatch aborted before it', work: 'hold', sleep: 'hold', dispatch: 'aborted', result: undefined, waits: [] },
  { name: 'a dispatch aborted during it', work: 'hold', sleep: 'hold', dispatch: 'aborts', result: undefined, waits: [{ ms: 500, stopped: true }] },
  { name: 'no dispatch signal', work: 'resolve', sleep: 'hold', dispatch: 'none', result: undefined, waits: [{ ms: 500, stopped: true }] },
  { name: 'a bound wait that fails', work: 'hold', sleep: 'reject', dispatch: 'live', result: 'bound wait failed: clock gone', waits: [{ ms: 500, stopped: true }] },
  { name: 'writes that fail', work: 'reject', sleep: 'hold', dispatch: 'live', result: 'final flush failed: disk gone', waits: [{ ms: 500, stopped: true }] },
])('session end flush with $name ends at once, its wait stopped', async ({ work, sleep, dispatch, result, waits }) => {
  const signal = new AbortController(); if (dispatch === 'aborted') signal.abort();
  const seen: { ms: number; signal: AbortSignal }[] = [];
  const flush = endFlush(work === 'resolve' ? Promise.resolve() : work === 'reject' ? Promise.reject(new Error('disk gone')) : new Promise(() => {}), (ms, s) => {
    seen.push({ ms, signal: s });
    if (sleep === 'resolve') return Promise.resolve();
    if (sleep === 'reject') return Promise.reject(new Error('clock gone'));
    // A wait whose time never comes: only its abort ends it.
    return new Promise<void>((_resolve, reject) => { s.addEventListener('abort', () => reject(s.reason), { once: true }); });
  }, dispatch === 'none' ? undefined : signal.signal);
  if (dispatch === 'aborts') signal.abort();
  let ended: unknown = 'held'; void flush.then((r) => { ended = r; });
  for (let i = 0; i < 20; i++) await Promise.resolve();
  expect({ ended, waits: seen.map((w) => ({ ms: w.ms, stopped: w.signal.aborted })) }).toEqual({ ended: result, waits });
});
