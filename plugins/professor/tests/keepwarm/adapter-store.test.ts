import { expect, test } from 'vitest';
import { Harness } from './stand-in.ts';
const LOG = { PLUGIN_LOG_DIR: 'logs' };
const errors = (h: Harness) => h.writes.map(w => JSON.parse(w)).filter((r: any) => r.level === 'error').map((r: any) => r.event);
/** Chats sharing the plugin's one locked store file, on one clock. */
async function runAll(chats: Harness[], ms: number) { for (let at = 0; at < ms; at += 5) for (const h of chats) await h.advance(5); }
test('chats writing the store at once lose no anchor to its lock', async () => {
  const lock = { held: false }, values = new Map<string, unknown>();
  const chats = Array.from({ length: 24 }, (_, i) => { const h = new Harness({}, LOG); h.id = `chat-${i}`; h.storeLock = lock; h.values = values; return h; });
  await Promise.all(chats.map(h => h.start())); await Promise.all(chats.map(h => h.step())); await Promise.all(chats.map(h => h.stop()));
  await runAll(chats, 20000);
  expect(chats.map(h => h.snapshot()?.anchor?.context)).toEqual(chats.map(() => 49747)); expect(chats.flatMap(errors)).toEqual([]);
});
test('a store that never opens is one error, holds no hook, and its anchor is written with the next save', async () => {
  const h = new Harness({}, LOG); await h.start(); h.storeLock = { held: true }; await h.step(); await h.stop(); expect(h.pending.length).toBeGreaterThan(0);
  await h.advance(60000); expect(errors(h)).toEqual(['store-write-failed']); expect(h.snapshot()).toBeUndefined();
  h.storeLock = null; await h.step(); await h.settle(); expect(h.snapshot().anchor.context).toBe(49747);
});
test('a prune the store refuses does not lose the anchor beside it', async () => {
  const h = new Harness({}, LOG); await h.arm(); const again = new Harness({}, LOG); again.values = new Map(h.values); again.now = h.now + 1000;
  again.values.set('session:old:x', { ...h.snapshot(), sessionId: 'old', savedAt: h.now - 8 * 86_400_000 }); again.engine.store.delete = async () => { throw new Error('Lock file is already being held'); };
  await again.start(); expect((await again.command('status')).text).toContain('49747 tokens');
});
test('a plugin reload re-arms the wait it interrupted, a command\'s and a sub-agent\'s too, with its pokes and pending time', async () => {
  const tasks = [{ id: 'job', type: 'shell', status: 'running', description: 'Tests', command: 'npm test' }, { id: 'sub', type: 'subagent', status: 'running', description: 'Worker' }];
  const sub = { keepwarmSubagentMinContext: 20000 }, h = new Harness(sub, LOG); h.agents = []; await h.start(); await h.step(); await h.agentWait(); await h.stop(tasks);
  await h.advance(240000); await h.pokeReply({ tasks }); await h.warmReply();
  const due = h.pending.map(t => t.at).sort(); expect(due).toHaveLength(2);
  const reloaded = new Harness(sub, LOG); reloaded.kept = h.kept; reloaded.values = h.values; reloaded.agents = h.agents; reloaded.now = h.now + 1000; await reloaded.start();
  expect(reloaded.pending.map(t => t.at).sort()).toEqual(due); await reloaded.advance(240000);
  expect(reloaded.submits[0]!.text).toMatch(/^Keep-warm poke 2\/4/); expect(reloaded.submits[0]!.text).toMatch(/npm test, pending 8m/); expect(reloaded.sends[0]!.text).toMatch(/^Keep-warm poke 2\/4/);
});
test('/keepwarm typed while a reload is still restoring answers with the wait it restores', async () => {
  const h = new Harness({}, LOG); await h.arm(); const agents: any = [{ id: 'a', type: 'general', status: 'running', description: 'Audit' }], reloaded = new Harness({}, LOG); reloaded.kept = h.kept; reloaded.values = h.values; reloaded.now = h.now + 1000;
  let release = () => { /* Set below. */ }; const held = new Promise<void>(r => { release = r; }); let asked = () => { /* Set below. */ }; const listing = new Promise<void>(r => { asked = r; });
  reloaded.engine.agent.list = async () => { asked(); await held; return agents; };
  const started = reloaded.start(); await listing; const answer = reloaded.command('status'); await reloaded.settle(); release(); await started;
  const lines = (await answer).text.split('\n'); expect(lines.filter(l => l.includes('no current wait'))).toEqual([]); expect(lines[0]).toBe((await reloaded.command('status')).text.split('\n')[0]); expect(reloaded.pending).toHaveLength(1);
});
test('a wait kept for another session is not taken over', async () => {
  const h = new Harness({}, LOG); await h.arm(); const other = new Harness({}, LOG); other.kept = h.kept; other.id = 'session-2'; other.agents = []; await other.start(); expect(other.pending).toEqual([]);
});
/** The next copy of the plugin after a reload of `h`, a second later, on the state, store and agents it left. */
function reload(h: Harness, options = {}) { const next = new Harness(options, LOG); next.kept = h.kept; next.values = h.values; next.agents = h.agents; next.now = h.now + 1000; return next; }
const events = (h: Harness, name: string) => h.writes.map(w => JSON.parse(w)).filter((r: any) => r.event === name).map((r: any) => r.detail);
test('a reload inside a poke\'s turn keeps the main wait\'s count and the sub-agents\' pokes, each sent by one copy', async () => {
  const tasks = [{ id: 'job', type: 'shell', status: 'running', description: 'Tests', command: 'npm test' }];
  const sub = { keepwarmSubagentMinContext: 20000 }, h = new Harness(sub, LOG); h.agents = []; await h.start(); await h.step(); await h.stop(tasks); await h.advance(100000); await h.agentWait(); await h.advance(140000);
  const due = h.now + 100000, text = h.submits[0]!.text, usage = h.pokeUsage; await h.emit('turn.start', { turnId: 'p', text }); await h.step(usage, undefined, 'p');
  const reloaded = reload(h, sub); await reloaded.start(); expect(events(reloaded, 'reseed-skipped')).toEqual([{ reason: 'busy' }]); expect(reloaded.pending.map(t => t.at)).toEqual([due]);
  await reloaded.stop(tasks); await reloaded.emit('turn.complete', { turnId: 'p', reason: 'answer', durationMs: 100, usage, answer: 'waiting' });
  await reloaded.advance(240000); expect(reloaded.submits.map(s => s.text.slice(0, 28))).toEqual(['Keep-warm poke 2/4, 51k toke']); expect(reloaded.sends).toHaveLength(1);
  await h.advance(100000); expect(h.sends).toEqual([]); expect(events(h, 'superseded')).toEqual([{ agentId: 'sub' }]);
});
test('a turn a reload landed in and an interrupt ended leaves its running agent waited on', async () => {
  const h = new Harness({}, LOG); await h.start(); await h.step(); await h.emit('prompt.submit', { text: 'Go' }); await h.step(); h.agents = [{ id: 'a', status: 'running', description: 'Audit' }] as any;
  const reloaded = reload(h); await reloaded.start(); expect(reloaded.pending).toEqual([]);
  await reloaded.emit('turn.complete', { turnId: 't', reason: 'aborted', durationMs: 100 }); expect(reloaded.pending).toHaveLength(1);
});
test('a reload that cannot read the agent list waits on every kept item', async () => {
  const h = new Harness({}, LOG); await h.start(); await h.step(); await h.stop([{ id: 'job', type: 'shell', status: 'running', description: 'Tests', command: 'npm test' }]); const due = h.pending.map(t => t.at);
  const reloaded = reload(h); reloaded.engine.agent.list = async () => { throw new Error('roster unavailable'); }; await reloaded.start();
  expect(errors(reloaded)).toEqual(['agent-list-failed']); expect(due).toHaveLength(1); expect(reloaded.pending.map(t => t.at)).toEqual(due);
});
