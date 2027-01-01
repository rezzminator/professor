import { afterEach, beforeEach, expect, test } from 'vitest';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, truncateSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { Harness } from './stand-in.ts';

import { VERSION } from '../../plugins/professor/src/version.ts';
const KEYS = ['ts', 'plugin', 'version', 'level', 'event', 'msg', 'where', 'session', 'detail'];
let root = '';
beforeEach(() => { root = mkdtempSync(join(tmpdir(), 'kw-log-')); });
afterEach(() => { rmSync(root, { recursive: true, force: true }); });
const read = (dir: string, name: string) => readFileSync(join(dir, name), 'utf8').trim().split('\n').map(line => JSON.parse(line));
const mode = (path: string) => statSync(path).mode & 0o777;
async function run(env: Record<string, string>) {
  const h = new Harness({}, env); h.realRun = true; await h.arm(); await h.advance(240000); await h.pokeReply(); return h;
}

test('PLUGIN_LOG_DIR wins over the plugin\'s own location variable and carries the file contract', async () => {
  const base = join(root, 'shared'), own = join(root, 'own');
  await run({ PLUGIN_LOG_DIR: base, PROFESSOR_KEEPWARM_LOG_DIR: own });
  const dir = join(base, 'professor'), text = readFileSync(join(dir, 'info.jsonl'), 'utf8');
  expect(existsSync(own)).toBe(false);
  expect(mode(dir)).toBe(0o700); expect(mode(join(dir, 'info.jsonl'))).toBe(0o600);
  const rows = read(dir, 'info.jsonl');
  expect(rows.some(r => r.event === 'poke')).toBe(true);
  for (const row of rows) { expect(Object.keys(row)).toEqual(KEYS); expect(row).toMatchObject({ plugin: 'professor', version: VERSION, level: 'info', session: 'session-1' }); }
  for (const line of text.split('\n').filter(Boolean)) expect(Buffer.byteLength(line + '\n')).toBeLessThanOrEqual(4096);
});

test('with PLUGIN_LOG_DIR unset the rows land in the home fallback', async () => {
  const home = join(root, 'home');
  await run({ HOME: home, PROFESSOR_KEEPWARM_LOG_DIR: join(root, 'own') });
  const dir = join(home, '.local', 'state', 'professor', 'logs');
  expect(read(dir, 'info.jsonl').length).toBeGreaterThan(0); expect(existsSync(join(root, 'own'))).toBe(false);
});

test('a failed poke is an error row in errors.jsonl', async () => {
  const base = join(root, 'shared'), h = new Harness({}, { PLUGIN_LOG_DIR: base }); h.realRun = true;
  h.submitImpl = async () => { throw new Error('submit down'); };
  await h.arm(); await h.advance(240000);
  const rows = read(join(base, 'professor'), 'errors.jsonl');
  expect(rows.length).toBeGreaterThan(0); expect(rows[0]).toMatchObject({ level: 'error', plugin: 'professor', version: VERSION }); expect(Object.keys(rows[0])).toEqual(KEYS);
});

test('a level file past 20 MiB moves to .1 and a log-capped row goes to warnings.jsonl', async () => {
  const base = join(root, 'shared'), dir = join(base, 'professor');
  mkdirSync(dir, { recursive: true }); writeFileSync(join(dir, 'info.jsonl'), ''); truncateSync(join(dir, 'info.jsonl'), 20971521);
  await run({ PLUGIN_LOG_DIR: base });
  expect(statSync(join(dir, 'info.jsonl.1')).size).toBe(20971521); expect(statSync(join(dir, 'info.jsonl')).size).toBeLessThan(20971521);
  expect(read(dir, 'warnings.jsonl')[0]).toMatchObject({ event: 'log-capped', level: 'warning', plugin: 'professor', version: VERSION });
});

test('an unwritable log shows one line per failing streak and never a non-error row', async () => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: join(root, 'shared') }); h.writeError = new Error('disk full');
  // A Stop repeating the last decision writes nothing; once `/keepwarm off` ended the wait, each `on` writes exactly its own row.
  const write = () => h.command('on');
  await h.arm(); await h.advance(240000); await h.pokeReply();
  expect(h.toasts.filter(t => t.includes('plugin log'))).toHaveLength(1);
  expect(h.toasts.every(t => !/step|poke|admit/.test(t))).toBe(true);
  expect(h.status).toContain('plugin log');
  h.writeError = null; await h.advance(1); await h.command('off');
  // The line comes at the third failed write in a row, once per streak.
  h.writeError = new Error('disk full again'); await write(); await write();
  expect(h.toasts.filter(t => t.includes('plugin log'))).toHaveLength(1);
  await write();
  expect(h.toasts.filter(t => t.includes('plugin log'))).toHaveLength(2);
});

test('with no directory resolvable logging is off, said once', async () => {
  const h = new Harness({}, { HOME: '' }); await h.arm(); await h.advance(240000);
  expect(h.toasts.filter(t => t.includes('plugin log'))).toHaveLength(1); expect(h.writes).toHaveLength(0); expect(h.submits).toHaveLength(1);
});

test('a busy chat with no wait writes its load, first skipped-compaction and no-spend step rows to debug and no cancel or repeated skipped-compaction row', async () => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); await h.start();
  await h.step(); await h.emit('session.receive', { text: 'next' }); await h.step(); await h.emit('prompt.submit', { text: 'typed' }); await h.step();
  await h.emit('session.compact', { trigger: 'auto', messages: [] }, { skip: 'vetoed' }); await h.emit('session.compact', { trigger: 'auto', messages: [] }, { skip: 'vetoed' });
  await h.stop([]); await h.step(); await h.stop(); await h.step();
  expect(h.writes.map((w, i) => [h.paths[i], JSON.parse(w).event, JSON.parse(w).detail.outcome ?? JSON.parse(w).detail.reason])).toEqual([
    ['logs/professor/debug.jsonl', 'loaded', 'idle'],
    ['logs/professor/debug.jsonl', 'reseed-skipped', 'no-anchor'],
    ['logs/professor/debug.jsonl', 'compact', 'skipped'],
    ['logs/professor/info.jsonl', 'decision', 'eligible'],
    ['logs/professor/debug.jsonl', 'step', 'busy'],
  ]);
});

test('the return step that closes a warmed wait a typed prompt ended writes its row', async () => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); await h.arm(); await h.advance(240000); await h.pokeReply();
  const before = h.writes.length;
  await h.emit('prompt.submit', { text: 'back' }); await h.step();
  expect(h.writes.slice(before).map((w) => [JSON.parse(w).event, JSON.parse(w).detail.reason, JSON.parse(w).detail.session?.episodes])).toEqual([
    ['cancel', 'busy', undefined],
    ['step', 'busy', 1],
  ]);
});
test('a decision and a cancel row are written when they say something new, not for every turn of one wait', async () => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); h.agents = [{ id: 'a', status: 'waiting' }, { id: 'b', status: 'waiting' }]; await h.arm();
  const written = () => h.rows().filter((r: any) => r.event === 'decision' || r.event === 'cancel').map((r: any) => `${r.event} ${r.reason} ${r.items.length}`);
  const task = (id: string) => ({ id, type: 'subagent', status: 'running', description: id });
  const turn = async (tasks?: unknown) => { await h.emit('prompt.submit', { text: 'typed' }); await h.step(); await h.stop(tasks); };
  // The third turn waits on one item more: which items is no news, the admission names them.
  await turn(); await turn(); await turn([task('a'), task('b')]);
  const first = ['decision eligible 1', 'cancel busy 0'];
  expect(written()).toEqual(first);
  // A poke goes out: what follows it is news again, its own turn's Stop finding it still in flight.
  await h.advance(240000); await h.pokeReply(); await turn(); await turn();
  expect((h.rows().find((r: any) => r.event === 'admit') as any).items.map((i: any) => i.id)).toEqual(['a', 'b']);
  expect(written()).toEqual([...first, 'decision in-flight 1', 'decision eligible 1', 'cancel busy 0']);
  await h.command('off'); await h.command('on'); await h.command('off');
  expect(written().slice(5)).toEqual(['cancel off 0', 'cancel off 0']);
  const cut = h.rows().filter((r: any) => r.event === 'decision' || r.event === 'cancel') as any[];
  expect(cut.filter(r => 'session' in r)).toEqual([]);
  // Only a decision that is not eligible keeps the episode ledger.
  expect(cut.filter(r => 'ledger' in r).map(r => `${r.event} ${r.reason}`)).toEqual(['decision in-flight']);
  expect(h.rows().find((r: any) => r.event === 'admit')).toMatchObject({ session: { warms: 0 }, ledger: { context: 49747 } });
});
