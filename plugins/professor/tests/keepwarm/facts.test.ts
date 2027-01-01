import { expect, test } from 'vitest';
import { outputPath, pokeItem } from '../../plugins/professor/src/keepwarm/facts.ts';
import { Harness, pokeText as poke } from './stand-in.ts';
const TEXT = 'Command running in background with ID: b1. Output is being written to: /t/tasks/b1.output. You will be notified when it completes.';
test.each([
  [{ backgroundTaskId: 'b1', backgroundOutputPath: '/t/b1.output' }, undefined, '/t/b1.output'], [{ agentId: 'a1', outputFile: '/t/a1.output' }, '', '/t/a1.output'], [{ backgroundTaskId: 'b1' }, TEXT, '/t/tasks/b1.output'],
  [{ backgroundTaskId: 'b1' }, 'Started.', undefined], [null, undefined, undefined], [{ outputFile: 'relative.output' }, undefined, undefined], [{ outputFile: '/t/`rm`.output' }, undefined, undefined],
] as const)('the output file of a started item is read from its call\'s result %#', (result, text, path) => expect(outputPath(result, text)).toBe(path));
const command = { id: 'b1', kind: 'command', label: 'npm test' }, agent = { id: 'a1', kind: 'agent', label: 'Audit' }, listed = { id: 'a1', status: 'running', description: 'Audit' } as const;
test.each([
  ['a command with its file', { item: command, path: '/t/b1', file: { size: 12, mtimeMs: 500 } }, { ...command, firstSeenAt: 1, path: '/t/b1', size: 12, writtenAt: 500 }],
  ['a command whose file is gone', { item: command, path: '/t/b1' }, { ...command, firstSeenAt: 1 }],
  ['a file with no time', { item: command, path: '/t/b1', file: { size: 0 } }, { ...command, firstSeenAt: 1, path: '/t/b1', size: 0 }],
  ['an agent by the newest of its signs', { item: agent, agent: { ...listed, lastRequest: { at: 700 } }, seenActiveAt: 900, path: '/t/a1', file: { size: 9, mtimeMs: 800 } }, { ...agent, firstSeenAt: 1, status: 'running', activeAt: 900, path: '/t/a1' }],
  ['an agent the roster no longer lists', { item: agent }, { ...agent, firstSeenAt: 1 }],
] as const)('only what is known is kept of %s', (_, input, expected) => expect(pokeItem({ firstSeenAt: 1, ...input })).toEqual(expected));
test('the poke carries what the calls, the roster and the disk said of each item, and leaves out a file it cannot read', async () => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); h.agents = []; await h.start(); await h.step();
  await h.emit('tool.call', { tool: 'Bash', command: 'npm test', run_in_background: true, tool_use_id: '1' }, { result: { backgroundTaskId: 'b1' }, text: TEXT });
  await h.emit('tool.call', { tool: 'Bash', command: 'make', run_in_background: true, tool_use_id: '2' }, { result: { backgroundTaskId: 'b2', backgroundOutputPath: '/gone/b2.output' } });
  await h.emit('tool.call', { tool: 'Agent', description: 'Audit', tool_use_id: '3' }, { result: { status: 'async_launched', agentId: 'a1', outputFile: '/t/tasks/a1.output' } });
  h.agents = [{ id: 'a1', status: 'running', description: 'Audit' }] as any; h.files.set('/t/tasks/b1.output', { size: 2048, mtimeMs: h.now + 60000 }).set('/t/tasks/a1.output', { size: 9, mtimeMs: h.now });
  await h.stop([{ id: 'b1', type: 'shell', status: 'running', description: 'Tests', command: 'npm test' }, { id: 'b2', type: 'shell', status: 'running', description: 'Make', command: 'make' }, { id: 'a1', type: 'subagent', status: 'running', description: 'Audit' }]);
  await h.advance(120000); await h.step(undefined, 'a1', 'a1'); await h.advance(120000);
  expect(h.submits.map(s => s.text)).toEqual([poke('1/4, 50k tokens', '- command `b1`: npm test, pending 4m, output 2 KB, last written 3m ago, `/t/tasks/b1.output`\n- command `b2`: make, pending 4m\n- agent `a1`: Audit, pending 4m, running, last active 2m ago, `/t/tasks/a1.output`')]);
  expect(h.writes.map(w => JSON.parse(w)).filter((r: any) => r.event === 'output-stat-failed').map((r: any) => [r.level, r.detail])).toEqual([['debug', { id: 'b2' }]]);
});
test('the line above the prompt ticks only while a poke is armed, and asks to be drawn only when its words change', async () => {
  const h = new Harness(), ticks = () => h.timers.filter(t => t.active && t.interval).map(t => t.interval);
  await h.start(); await h.step(); expect(ticks()).toEqual([]); expect(h.invalidated).toEqual([]);
  await h.stop(); expect(ticks()).toEqual([15000]); expect(h.invalidated).toEqual(['ui.render']);
  // 3m45s, then 3m30s with a cell of the bar gone, then 3m15s, which reads the same.
  await h.advance(30000); expect(h.invalidated).toHaveLength(3); await h.advance(15000); expect(h.invalidated).toHaveLength(3);
  await h.emit('prompt.submit', { text: 'typed', origin: { kind: 'composer' } }); expect(ticks()).toEqual([]);
  const off = new Harness({ keepwarmLine: false }); await off.arm(); expect(off.pending).toHaveLength(1); expect(off.timers.filter(t => t.active && t.interval)).toEqual([]); expect(off.invalidated).toEqual([]);
});
test('a drawing that fails leaves Claude Code\'s own row and is one warning row', async () => {
  const h = new Harness({}, { PLUGIN_LOG_DIR: 'logs' }); await h.arm(); const now = h.engine.clock.now; h.engine.clock.now = async () => { throw new Error('clock down'); };
  const draw = async () => (await h.emit('ui.render', { component: 'AbovePrompt', props: { bodyColumns: 100, view: {} } }, 'engine row')).result, drawn = [await draw(), await draw()]; h.engine.clock.now = now;
  expect(drawn).toEqual(['engine row', 'engine row']);
  expect(h.writes.map(w => JSON.parse(w)).filter((r: any) => r.event === 'draw-failed').map((r: any) => [r.level, r.msg])).toEqual([['warning', 'drawing the line failed: clock down']]);
});
