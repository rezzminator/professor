import { spawnSync } from 'node:child_process';
import { chmodSync, closeSync, mkdirSync, mkdtempSync, openSync, rmSync, writeFileSync, writeSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { afterEach, describe as suite, expect, it } from 'vitest';

// libexec/doctor run by the real /bin/sh against fixture log folders; every line is held to the contract grammar.
const PLUGIN_ROOT = resolve(__dirname, '../plugins/professor');
const DOCTOR = join(PLUGIN_ROOT, 'libexec/doctor');
const SINCE = '2026-11-30T12:00:00Z';
const GRAMMAR = /^(ok|WARN|FAIL) [a-z0-9][a-z0-9.-]*: .+$/;

const roots: string[] = [];
afterEach(() => { for (const root of roots.splice(0)) { spawnSync('chmod', ['-R', 'u+rwx', root]); rmSync(root, { recursive: true, force: true }); } });

function fixture() {
  const root = mkdtempSync(join(tmpdir(), 'professor-doctor-'));
  roots.push(root);
  const home = join(root, 'home');
  // pfm where pfm install links it, answering as a pfm build does; the doctor's PATH lacks that folder.
  mkdirSync(join(home, '.local/bin'), { recursive: true });
  writeFileSync(join(home, '.local/bin/pfm'), '#!/bin/sh\necho "pfm 9.9.9-test"\n', { mode: 0o755 });
  mkdirSync(join(home, 'bin'));
  writeFileSync(join(home, 'bin/node'), '#!/bin/sh\necho v22.0.0\n', { mode: 0o755 });
  return { root, home, dir: join(root, 'professor') };
}

// Root passes every permission test, as in the dev fence: there the doctor runs without the two capabilities that
// let it, so a mode bit binds it as it binds a user. A missing setpriv fails each test, never skips it.
const [SHELL = '', ...SHELL_ARGS] = process.getuid?.() === 0 ? ['setpriv', '--bounding-set', '-dac_override,-dac_read_search', '/bin/sh'] : ['/bin/sh'];

function doctor(env: Record<string, string>, args: string[] = ['--since', SINCE]) {
  // pfm kills a doctor at 30 s; this bound turns a blocked doctor into a failed test.
  const path = env.HOME ? `${join(env.HOME, 'bin')}:/usr/bin:/bin` : '/usr/bin:/bin';
  const out = spawnSync(SHELL, [...SHELL_ARGS, DOCTOR, ...args], { cwd: PLUGIN_ROOT, encoding: 'utf8', env: { PATH: path, CLAUDE_PLUGIN_ROOT: PLUGIN_ROOT, ...env } });
  const lines = out.stdout.split('\n').filter((line) => line !== '');
  for (const line of lines) expect(line, `${DOCTOR} printed a line outside the grammar`).toMatch(GRAMMAR);
  return { code: out.status, lines, stderr: out.stderr };
}

const row = (ts: string, event: string, msg: string) => `${JSON.stringify({ ts, plugin: 'professor', level: 'x', event, msg, where: 'w' })}\n`;
// A pid that just exited: node itself, since /bin/true is missing on macOS.
const deadPid = () => {
  const { pid, error } = spawnSync(process.execPath, ['-e', '']);
  if (error || !pid) throw new Error(`could not spawn ${process.execPath} for a dead pid: ${error}`);
  return pid;
};
const iso = (epoch: number) => new Date(epoch * 1000).toISOString().replace(/\.\d{3}Z$/, 'Z');
const tail = (home: string) => [
  'ok runtime: /bin/sh runs the log writer, the reload signal move and the state retention',
  `ok pfm: ${home}/.local/bin/pfm runs (pfm 9.9.9-test)`,
  `ok reload-signal: no reload signal folder yet (${home}/.local/state/professor is made at the first signal)`,
  'ok node: node v22.0.0 writes the session state files',
  `ok state-dir: no session state files yet (${home}/.local/state/professor/keepwarm/sessions is made at the first write)`,
  'ok state-files: no state files yet',
];

suite('libexec/doctor', () => {
  it('prints one ok line per base check for an empty log folder', () => {
    const { root, home, dir } = fixture();
    mkdirSync(dir);
    expect(doctor({ PLUGIN_LOG_DIR: root, HOME: home })).toEqual({ code: 0, stderr: '', lines: [
      `ok log-dir: ${dir} writable`,
      'ok errors: no errors.jsonl yet',
      'ok warnings: no warnings.jsonl yet',
      `ok lock: no lock held in ${dir}`,
      'ok log-size: 0 level files, each under 80 % of the 20 MiB cap',
      ...tail(home),
    ] });
  });

  it('groups the rows since --since by event, FAIL or WARN from the table, unlisted warnings summed', () => {
    const { root, home, dir } = fixture();
    mkdirSync(dir);
    writeFileSync(join(dir, 'errors.jsonl'),
      row('2026-11-29T23:00:00.000Z', 'plugin-log-rows-dropped', 'before since') +
      row('2026-11-30T12:00:00.500Z', 'plugin-log-rows-dropped', 'first') +
      row('2026-12-01T08:00:00.000Z', 'unlisted-error', 'odd') +
      'not json at all\n');
    writeFileSync(join(dir, 'errors.jsonl.1'), row('2026-12-01T09:30:00.000Z', 'plugin-log-rows-dropped', 'professor: 2 unwritten rows were dropped: EROFS\nline two'));
    writeFileSync(join(dir, 'warnings.jsonl'),
      row('2026-12-01T10:56:11.123Z', 'door-failed', 'professor: pfm\'s agent facts failed: not on PATH or at /u/.local/bin/pfm') +
      row('2026-12-01T10:00:00.000Z', 'unlisted-warning', 'x') + row('2026-12-01T10:00:01.000Z', 'unlisted-warning', 'y'));
    expect(doctor({ PLUGIN_LOG_DIR: `${root}/`, HOME: home }).lines.slice(1, 6)).toEqual([
      `FAIL errors: 2 plugin-log-rows-dropped rows since ${SINCE}, last 2026-12-01T09:30:00Z: professor: 2 unwritten rows were dropped: EROFS line two — fix: make the plugin log folder writable and clear a stale lock`,
      `WARN errors: 1 unlisted-error rows since ${SINCE}, last 2026-12-01T08:00:00Z: odd`,
      `WARN errors: 1 rows without a readable ts in ${dir}/errors.jsonl ${dir}/errors.jsonl.1`,
      `WARN warnings: 1 door-failed rows since ${SINCE}, last 2026-12-01T10:56:11Z: professor: pfm's agent facts failed: not on PATH or at /u/.local/bin/pfm — fix: install pfm (/pfm:update links it at ~/.local/bin/pfm), or act on the named cause`,
      `ok warnings: 2 other warning rows since ${SINCE}`,
    ]);
  });

  it('flags a file lock of a dead pid, a live directory lock past 60 s and a dead writer leftover; passes a fresh live lock', () => {
    const { root, home, dir } = fixture();
    mkdirSync(dir);
    // The doctor's clock stands still: a lock's age is the test's number, however long a run takes.
    const now = 1_790_000_000;
    const bin = join(root, 'bin');
    mkdirSync(bin);
    writeFileSync(join(bin, 'date'), `#!/bin/sh\necho ${now}\n`, { mode: 0o755 });
    const env = { PLUGIN_LOG_DIR: root, HOME: home, PATH: `${bin}:/usr/bin:/bin` };
    const dead = deadPid();
    writeFileSync(join(dir, '.lock'), `${dead} ${now - 5} b1 done\n`);
    writeFileSync(join(dir, `.lock.dead.${dead}`), `${dead} ${now - 5} b0\n`);
    expect(doctor(env).lines.filter((line) => line.includes(' lock: '))).toEqual([
      `WARN lock: ${dir}/.lock held by dead pid ${dead} since ${iso(now - 5)} — fix: rm -f ${dir}/.lock`,
      `WARN lock: ${dir}/.lock.dead.${dead} is left by dead writer ${dead} — fix: rm -rf ${dir}/.lock.dead.${dead}`,
    ]);
    rmSync(join(dir, '.lock')); rmSync(join(dir, `.lock.dead.${dead}`));
    mkdirSync(join(dir, '.lock'));
    writeFileSync(join(dir, '.lock', 'pid'), `${process.pid} ${now - 61}\n`);
    expect(doctor(env).lines.filter((line) => line.includes(' lock: '))).toEqual([
      `WARN lock: ${dir}/.lock held by live pid ${process.pid} since ${iso(now - 61)}, over 60 s — fix: rm -rf ${dir}/.lock once pid ${process.pid} has exited`,
    ]);
    writeFileSync(join(dir, '.lock', 'pid'), `${process.pid} ${now - 60}\n`);
    expect(doctor(env).lines.filter((line) => line.includes(' lock: '))).toEqual([
      `ok lock: ${dir}/.lock held by live pid ${process.pid} since ${iso(now - 60)}`,
    ]);
  });

  it('reads no lock token through a FIFO: a pid entry that is no regular file is flagged, and the doctor goes on', () => {
    const { root, home, dir } = fixture();
    mkdirSync(join(dir, '.lock'), { recursive: true });
    expect(spawnSync('mkfifo', [join(dir, '.lock', 'pid')]).status).toBe(0);
    // A token waits in the FIFO, so a doctor that does read it reports another line instead of blocking for ever.
    const fifo = openSync(join(dir, '.lock', 'pid'), 'r+');
    writeSync(fifo, '1 1\n');
    const out = doctor({ PLUGIN_LOG_DIR: root, HOME: home });
    closeSync(fifo);
    expect([out.code, out.lines.filter((line) => line.includes(' lock: '))]).toEqual([0, [
      `WARN lock: could not read ${dir}/.lock/pid: not a readable file — fix: rm -rf ${dir}/.lock`,
    ]]);
  });

  it('turns a warning awk writes on stderr while scanning into a WARN line of its own, the grammar kept', () => {
    const { root, home, dir } = fixture();
    mkdirSync(dir);
    writeFileSync(join(dir, 'errors.jsonl'), row('2026-12-01T10:00:00.000Z', 'hook-error', 'x'));
    const bin = join(root, 'bin');
    mkdirSync(bin);
    const awk = spawnSync('/bin/sh', ['-c', 'command -v awk'], { encoding: 'utf8' }).stdout.trim();
    writeFileSync(join(bin, 'awk'), `#!/bin/sh\necho 'awk: warning: odd escape' >&2\nexec ${awk} "$@"\n`, { mode: 0o755 });
    expect(doctor({ PLUGIN_LOG_DIR: root, HOME: home, PATH: `${bin}:${process.env.PATH ?? '/usr/bin:/bin'}` }).lines.filter((line) => line.includes(' errors: '))).toEqual([
      `WARN errors: 1 hook-error rows since ${SINCE}, last 2026-12-01T10:00:00Z: x`,
      `WARN errors: awk warned while reading ${dir}/errors.jsonl: awk: warning: odd escape`,
    ]);
  });

  it('says each check over the log folder could not look when no PLUGIN_LOG_DIR and no HOME resolve one', () => {
    const shared = (lines: string[]) => lines.filter((line) => /^\S+ (log-dir|errors|warnings|lock|log-size): /.test(line));
    const blind = 'could not look: no PLUGIN_LOG_DIR and no HOME, so no log folder';
    expect(shared(doctor({}).lines)).toEqual([
      'FAIL log-dir: no PLUGIN_LOG_DIR and no HOME: the plugin has no log folder — fix: set PLUGIN_LOG_DIR or HOME for Claude Code',
      `WARN errors: ${blind}`,
      `WARN warnings: ${blind}`,
      `WARN lock: ${blind}`,
      `WARN log-size: ${blind}`,
    ]);
    const f = fixture();
    mkdirSync(f.dir, 0o300);
    const unread = `could not look: ${f.dir} is not readable and searchable`;
    expect(shared(doctor({ PLUGIN_LOG_DIR: f.root, HOME: f.home }).lines)).toEqual([
      `FAIL log-dir: ${f.dir} is not readable and searchable: no row is written — fix: chmod u+rwx ${f.dir}`,
      `WARN errors: ${unread}`,
      `WARN warnings: ${unread}`,
      `WARN lock: ${unread}`,
      `WARN log-size: ${unread}`,
    ]);
  });

  it.each([
    ['an absent log folder', (f: ReturnType<typeof fixture>) => ({ PLUGIN_LOG_DIR: f.root, HOME: f.home }), (f: ReturnType<typeof fixture>) => `ok log-dir: ${f.dir} absent: no rows yet`],
    ['no PLUGIN_LOG_DIR and no HOME', () => ({}), () => 'FAIL log-dir: no PLUGIN_LOG_DIR and no HOME: the plugin has no log folder — fix: set PLUGIN_LOG_DIR or HOME for Claude Code'],
    ['the HOME fallback', (f: ReturnType<typeof fixture>) => ({ HOME: f.home }), (f: ReturnType<typeof fixture>) => `ok log-dir: ${f.home}/.local/state/professor/logs absent: no rows yet`],
    ['a log folder it cannot write', (f: ReturnType<typeof fixture>) => { mkdirSync(f.dir, 0o500); return { PLUGIN_LOG_DIR: f.root, HOME: f.home }; }, (f: ReturnType<typeof fixture>) => `FAIL log-dir: ${f.dir} is not writable: no row is written — fix: chmod u+w ${f.dir}`],
  ])('reports %s', (_, env, first) => {
    const f = fixture();
    const out = doctor(env(f));
    expect([out.code, out.lines[0]]).toEqual([0, first(f)]);
  });

  it.each([
    ['found on PATH first', (f: ReturnType<typeof fixture>) => {
      const bin = join(f.root, 'path-bin');
      mkdirSync(bin);
      writeFileSync(join(bin, 'pfm'), '#!/bin/sh\necho "pfm 1.0.0-path"\n', { mode: 0o755 });
      return { PATH: `${bin}:/usr/bin:/bin` };
    }, (f: ReturnType<typeof fixture>) => `ok pfm: ${f.root}/path-bin/pfm runs (pfm 1.0.0-path)`],
    ['found nowhere', (f: ReturnType<typeof fixture>) => { rmSync(join(f.home, '.local/bin/pfm')); return {}; },
      (f: ReturnType<typeof fixture>) => `FAIL pfm: pfm is not on PATH or at ${f.home}/.local/bin/pfm: the agent rows carry no pfm facts — fix: install pfm (/pfm:update links it at ~/.local/bin/pfm)`],
    ['found but broken', (f: ReturnType<typeof fixture>) => { writeFileSync(join(f.home, '.local/bin/pfm'), '#!/bin/sh\necho "exec format error" >&2\nexit 1\n'); return {}; },
      (f: ReturnType<typeof fixture>) => `FAIL pfm: ${f.home}/.local/bin/pfm does not run: exec format error — fix: reinstall pfm (/pfm:update)`],
  ])('checks pfm the way the hook resolves it: %s', (_, env, line) => {
    const f = fixture();
    const out = doctor({ PLUGIN_LOG_DIR: f.root, HOME: f.home, ...env(f) });
    expect(out.lines.filter((l) => l.startsWith('ok pfm:') || l.startsWith('FAIL pfm:'))).toEqual([line(f)]);
  });

  it.each([
    ['reload signal drafts a failed move left', (f: ReturnType<typeof fixture>) => {
      const state = join(f.home, '.local/state/professor');
      mkdirSync(state, { recursive: true });
      for (const name of ['reload.json', 'reload.json.1800000000000.tmp', 'reload.json.1800000001000.tmp']) writeFileSync(join(state, name), '{}\n');
      return { PLUGIN_LOG_DIR: f.root, HOME: f.home };
    }, (f: ReturnType<typeof fixture>) => `WARN reload-signal: 2 reload signal drafts a failed move left in ${f.home}/.local/state/professor — fix: rm -f ${f.home}/.local/state/professor/reload.json.*.tmp`],
    ['a writable reload signal folder', (f: ReturnType<typeof fixture>) => {
      mkdirSync(join(f.home, '.local/state/professor'), { recursive: true });
      return { PLUGIN_LOG_DIR: f.root, HOME: f.home };
    }, (f: ReturnType<typeof fixture>) => `ok reload-signal: ${f.home}/.local/state/professor writable`],
    ['a reload signal folder it cannot write', (f: ReturnType<typeof fixture>) => {
      mkdirSync(join(f.home, '.local/state'), { recursive: true });
      mkdirSync(join(f.home, '.local/state/professor'), 0o500);
      return { PLUGIN_LOG_DIR: f.root, HOME: f.home };
    }, (f: ReturnType<typeof fixture>) => `FAIL reload-signal: ${f.home}/.local/state/professor is not a writable directory: no chat can send a reload signal — fix: chmod u+w ${f.home}/.local/state/professor`],
    ['a reload signal folder that is a file', (f: ReturnType<typeof fixture>) => {
      mkdirSync(join(f.home, '.local/state'), { recursive: true });
      writeFileSync(join(f.home, '.local/state/professor'), '');
      return { PLUGIN_LOG_DIR: f.root, HOME: f.home };
    }, (f: ReturnType<typeof fixture>) => `FAIL reload-signal: ${f.home}/.local/state/professor is not a writable directory: no chat can send a reload signal — fix: chmod u+w ${f.home}/.local/state/professor`],
    ['no HOME for the reload signal folder', (f: ReturnType<typeof fixture>) => ({ PLUGIN_LOG_DIR: f.root }), () => 'WARN reload-signal: could not resolve the reload signal folder: HOME is not set — fix: set HOME for Claude Code'],
  ])('checks the reload signal folder: %s', (_, env, line) => {
    const f = fixture();
    const out = doctor(env(f));
    expect(out.lines.filter((l) => l.includes(' reload-signal: '))).toEqual([line(f)]);
  });

  it.each([
    [['--bogus'], 'doctor: unknown argument: --bogus'],
    [['--since'], 'doctor: --since needs a value'],
    [['--since', 'yesterday'], 'doctor: --since yesterday is not RFC3339 UTC'],
  ])('exits 2 with the cause on stderr for %j', (args, cause) => {
    const { root, home } = fixture();
    const out = doctor({ PLUGIN_LOG_DIR: root, HOME: home }, args);
    expect([out.code, out.lines, out.stderr.split('\n')[0]]).toEqual([2, [], cause]);
  });

  it('reads two full 20 MiB level files to the end and flags their size, a full debug ring not', () => {
    const { root, home, dir } = fixture();
    mkdirSync(dir);
    const line = row('2026-12-01T10:00:00.000Z', 'hook-threw', `request failed: ${'x'.repeat(300)}`);
    const full = line.repeat(Math.floor(20_000_000 / line.length));
    writeFileSync(join(dir, 'errors.jsonl'), full);
    writeFileSync(join(dir, 'errors.jsonl.1'), full);
    writeFileSync(join(dir, 'debug.jsonl'), full);
    const out = doctor({ PLUGIN_LOG_DIR: root, HOME: home });
    const rows = 2 * Math.floor(20_000_000 / line.length);
    expect(out.lines.filter((l) => / (errors|log-size): /.test(l))).toEqual([
      `FAIL errors: ${rows} hook-threw rows since ${SINCE}, last 2026-12-01T10:00:00Z: request failed: ${'x'.repeat(184)} — fix: read the named cause: that hook's work was skipped, a tool visibility hook's calls went through unchecked`,
      `WARN log-size: ${dir}/errors.jsonl is 19 MiB, over 80 % of the 20 MiB cap — fix: lower the row rate of its busiest event`,
    ]);
  });
});

