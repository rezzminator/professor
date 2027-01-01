import { expect, test } from 'vitest';
import { pokeCard, statusCard, type LookNode, type PokeView } from '../../plugins/professor/src/keepwarm/look.ts';
import { size, type StatusView } from '../../plugins/professor/src/keepwarm/status.ts';
import { Harness } from './stand-in.ts';
const MIN = 60000, NOW = 200 * MIN;
const text = (node: LookNode | string): string => typeof node === 'string' ? node : node.children.map(text).join('');
const view: PokeView = { count: 2, max: 4, context: 50000, now: NOW, text: 'the whole poke', items: [
  { id: 'a1', kind: 'agent', label: 'Audit the release notes, twice', firstSeenAt: NOW - 65 * MIN, status: 'running', activeAt: NOW - 15 * MIN },
  { id: 'b1', kind: 'command', label: 'npm run build', firstSeenAt: NOW - 52 * MIN, size: 12288, writtenAt: NOW - 15 * MIN - 1 },
  { id: 'a2', kind: 'agent', label: 'Lint', firstSeenAt: NOW - 9 * MIN, status: 'waiting', activeAt: NOW - 40 * MIN },
  { id: 'm1', kind: 'monitor', label: '', firstSeenAt: NOW - 3 * MIN },
  { id: 'b2', kind: 'command', label: 'make', firstSeenAt: NOW - 4 * MIN, size: 0, writtenAt: NOW - MIN + 1 },
] };
test.each([
  [100, [`◆ Keep-warm poke 2 of 4${' '.repeat(46)}●●○○ · 50k tokens kept warm`, `● Audit the release notes, twice  agent${' '.repeat(25)}1h05m · running · active 15m ago`, `◐ npm run build  command${' '.repeat(43)}52m · written 15m ago · 12 KB`, `○ Lint  agent${' '.repeat(54)}9m · waiting · active 40m ago`, `○ your background work  monitor${' '.repeat(63)}3m`, `● make  command${' '.repeat(54)}4m · written just now · 0 B`]],
  [46, [`◆ Keep-warm poke 2 of 4${' '.repeat(15)}●●○○`, '● Audit the release note…  1h05m · running', `◐ npm run build  command${' '.repeat(15)}52m`, `○ Lint  agent${' '.repeat(17)}9m · waiting`, `○ your background work  monitor${' '.repeat(9)}3m`, `● make  command${' '.repeat(6)}4m · written just now`]],
  [23, ['the whole poke']],
] as const)('a poke card %i columns wide', (columns, expected) => {
  const card = pokeCard(view, columns, size), drawn = card.type === 'Box' ? card.children.map(text) : [text(card)]; expect(drawn).toEqual(expected);
  if (card.type === 'Box') for (const row of drawn) expect(Array.from(row).length).toBe(columns - 4);
});
test('the status card of a chat poked once says poke, not pokes, and keeps its totals on one narrow line', () => {
  const spent: any = { warms: 1, spent: 22900, allowance: 38200 }, session: any = { warms: 1, spent: 22900, estimatedNet: 8400 };
  const status: StatusView = { enabled: true, source: 'launch', reason: 'nothing-pending', items: [], now: NOW, warms: 1, nextInMs: 0, ttl: '5m', ttlSource: 'env', context: 38049, ledger: spent, session, lastOutcome: null };
  const card = statusCard(status, null, [], 60)!; expect(card.type === 'Box' ? card.children.map(text).slice(-2) : []).toEqual(['this wait: 1 poke, 22.9k spent to save 38.2k', 'this chat: 1 poke, 22.9k spent, about 8.4k saved']);
});
test.each([
  { name: 'the count and the spend agree', used: 1, rows: ['this wait: 1 poke, 16.7k spent to save 45.5k'] },
  { name: 'an item finished since the poke', used: 0, rows: ['this wait: 1 poke, 16.7k spent to save 45.5k', 'the count starts again whenever the wait changes'] },
])('the status card explains a restarted count: $name', ({ used, rows }) => {
  const ledger: any = { warms: 1, spent: 16700, allowance: 45500 }, session: any = { warms: 0, spent: 0, estimatedNet: 0 };
  const status: StatusView = { enabled: true, source: 'launch', reason: 'eligible', items: [], now: NOW, warms: 1, nextInMs: 60000, ttl: '5m', ttlSource: 'env', context: 42000, ledger, session, lastOutcome: null };
  const wait: any = { reason: 'eligible', now: NOW, sentAt: NOW - 180000, nextAt: NOW + 60000, pokes: { count: used, max: 4 }, items: [] };
  const card = statusCard(status, wait, [], 60)!; expect(card.type === 'Box' ? card.children.map(text).slice(2) : []).toEqual(rows);
});
const FULL = /^Keep-warm poke 1\/4, 50k tokens: .*\n- agent `a`/, SHORT = 'Keep-warm poke 1/4: check what you wait on, as its note says.';
test('the poke whose text went ahead as a note is the plugin\'s own turn, settles and re-arms', async () => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); h.placed = []; await h.arm(); await h.advance(240000);
  expect(h.submits).toEqual([{ text: SHORT }]); expect(h.notes).toHaveLength(1); expect(h.notes[0]).toMatch(FULL); expect(h.placed).toHaveLength(1);
  await h.pokeReply(); expect(h.pending).toHaveLength(1); await h.advance(240000); expect(h.submits.at(-1)!.text).toBe(SHORT.replace('1/4', '2/4')); expect(h.kept.get('professor/cards')?.value).toHaveLength(2);
});
test('a note the session refuses sends the whole poke as its prompt, with one warning row', async () => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); h.placed = []; h.noteAnswer = () => ({ deny: 'policy' }); await h.arm(); await h.advance(240000);
  expect(h.submits).toHaveLength(1); expect(h.submits[0]!.text).toMatch(FULL);
  expect(h.writes.map(w => JSON.parse(w)).filter((r: any) => r.event === 'draw-failed').map((r: any) => r.msg)).toEqual(["drawing the poke card failed: Error: the poke's note was refused: policy"]);
});
