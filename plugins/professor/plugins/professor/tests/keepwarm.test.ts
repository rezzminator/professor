import type { On } from 'claude-code';
import { expect, mock, type Engine } from 'claude-code/testing';
import { test } from './untimed';
const NOW = 1792247410124, POKE = 'Keep-warm poke 1/4, 50k tokens: your prompt cache was about to expire, so this turn keeps it warm. Check the health of what you wait on:\n- command `native-task`: npm test, pending 4m\nTake one cheap look per item, unless the facts above or an earlier poke already answer it: is it alive, moving and on the task you gave it? Read only the end of its file (`tail -c 1500`), never a whole output or transcript.\nHealthy: leave it alone. Stuck, failed, looping, off-task or pointless: act now (fix, message, restart or stop it) and say so. Start no new work and do not poll.\nEnd with one line, the last thing your reader sees: what you wait on, its state and what it brings back. Where your own instructions fix how a waiting reply looks, they win.';
/** A chat that sent one request of `context` tokens and stopped on a shell. */
function world(on: On, { env = {}, context = 48952 }: { env?: Record<string, string>; context?: number } = {}) {
  const clock = mock.clock(on, { now: NOW }), submits: string[] = []; mock.env(on, env); mock.store(on);
  on('session.id', () => ({ value: 'native-session' }));
  on('command.register', () => ({ value: { command: 'keepwarm' } }));
  on('ui.status', () => ({ value: undefined }));
  on('ui.log', () => ({ value: undefined }));
  on('ui.toast', () => ({ value: undefined }));
  on('session.start', (_$, e) => ({ cwd: e.cwd }));
  on('classic.Stop', () => ({}));
  on('agent.list', () => ({ value: [] }));
  on('turn.step', async function* (_$, e) { return { turnId: e.turnId, index: e.index, answer: 'WAITING', toolUses: [], stopReason: 'end_turn', usage: { model: 'claude-haiku-5-5', input_tokens: 2, output_tokens: 807, cache_read_input_tokens: context, cache_creation_input_tokens: 793 } }; });
  on('prompt.submit', (_$, e) => { submits.push(e.text); return { text: e.text }; });
  on('ui.render', async () => ({ type: 'Text', props: {}, children: ['the engine row'] }) as never);
  return { clock, submits };
}
async function wait($: Engine, tasks: { id: string; description: string; command?: string; type: string }[] = [{ id: 'native-task', type: 'shell', description: 'Tests', command: 'npm test' }]) {
  await $.session.start({ cwd: '.', surface: 'terminal', isInteractive: true });
  for await (const _ of $.turn.step({ turnId: 't', index: 0, model: 'claude-haiku-5-5', messageCount: 2 })) { /* pass-through */ }
  await $.classic.Stop({ stop_hook_active: false, background_tasks: tasks.map(task => ({ status: 'running', ...task })) });
}
type Node = { type?: string; props?: Record<string, unknown>; children?: unknown[] };
/** The drawn rows: a Text joins its runs, a column stacks its rows, a border is `╭` and its colour. */
function rows(node: unknown): string[] {
  if (typeof node === 'string') return [node];
  const { type, props = {}, children = [] } = node as Node, drawn = children.map(rows);
  if (type === 'Text') return [drawn.map(d => d.join('')).join('')];
  return props.borderStyle === undefined ? drawn.flat() : [`╭ ${String(props.borderColor)}`, ...drawn.flat()];
}
async function draw($: Engine, component: string, props: Record<string, unknown>, columns: number): Promise<string[]> {
  const ui = await ($ as any).ui.mount({ plugin: 'claude-code', component, requestId: `${component}-${columns}`, surface: 'terminal', viewport: { columns, rows: 30 }, props });
  try { return rows(await ui.drawn()); } finally { await ui.unmount(); }
}
/** The band: this plugin's line, then what the engine puts there. */
const line = ($: Engine, columns: number) => draw($, 'AbovePrompt', { hasSurvey: false, isCollapsed: false, isWorking: false, maxRows: 3, bodyColumns: columns, scroll: { offset: 0, bodyRows: 3 }, view: {} }, columns);
const status = { command: 'keepwarm', args: 'status', origin: { kind: 'composer' }, presentation: { isFullscreen: false, columns: 100 } } as const;
test('native timer poke and immediate command use the registered plugin', async ($, on) => {
  const { clock, submits } = world(on); await wait($);
  const state = await $.command.run(status); expect(state.text).toContain('warming [eligible]');
  await clock.advance(240000); await clock.settle();
  expect(submits).toEqual([POKE]);
  const off = await $.command.run({ ...status, args: 'off' }); expect(off.text).toContain('off (session override)');
  await clock.advance(600000); expect(submits).toHaveLength(1);
});
test('the line above the prompt shows an armed wait at every width, counts down, and goes with the wait', async ($, on) => {
  const { clock } = world(on); await $.session.start({ cwd: '.', surface: 'terminal', isInteractive: true }); expect(await line($, 100)).toEqual(['the engine row']);
  await wait($, [{ id: 'native-task', type: 'shell', description: 'Tests', command: 'npm test' }, { id: 'b', type: 'subagent', description: 'Audit' }]);
  expect({ 100: await line($, 100), 60: await line($, 60), 40: await line($, 40), 26: await line($, 26), 14: await line($, 14) }).toEqual({
    100: ['◆ kept warm ━━━━━━━━ next poke 4m · 0/4 pokes · 50k tokens · npm test +1', 'the engine row'], 60: ['◆ kept warm ━━━━━━━━ next poke 4m · 0/4 pokes · 50k tokens', 'the engine row'], 40: ['◆ kept warm ━━━━━━━━ next poke 4m', 'the engine row'], 26: ['◆ kept warm · next poke 4m', 'the engine row'], 14: ['◆ kept warm ·…', 'the engine row'],
  });
  await clock.advance(150000); expect(await line($, 100)).toEqual(['◆ kept warm ━━━╌╌╌╌╌ next poke 1m · 0/4 pokes · 50k tokens · npm test +1', 'the engine row']);
  await $.prompt.submit({ text: 'typed', origin: { kind: 'composer' } } as never); expect(await line($, 100)).toEqual(['the engine row']);
});
test('a wait that is not protected says so in plain words', async ($, on) => {
  world(on, { context: 9000 }); await wait($);
  expect({ 100: await line($, 100), 50: await line($, 50), 30: await line($, 30) }).toEqual({ 100: ['◇ not kept warm · only 10k tokens, cheap to rebuild · npm test', 'the engine row'], 50: ['◇ not kept warm · only 10k tokens, cheap to rebui…', 'the engine row'], 30: ['◇ not kept warm · only 10k to…', 'the engine row'] });
});
test('the option takes the line away and nothing else', async ($, on) => {
  world(on, { env: { PROFESSOR_KEEPWARM_LINE: '0' } }); await wait($); expect(await line($, 100)).toEqual(['the engine row']); expect((await $.command.run(status)).text).toContain('warming [eligible]');
});
test('a poke is a card in the transcript, its whole text a note only the model reads', async ($, on) => {
  const notes: string[] = [], placed: string[] = [];
  on('session.append', (_$, e, next) => { notes.push(e.message.content.map(b => String(b.text)).join('')); return next(e); });
  on('ui.place', (_$, e) => { placed.push(e.id); return { value: { isPlaced: true, requestId: e.id } } as never; });
  const { clock, submits } = world(on); await wait($); await clock.advance(240000); await clock.settle();
  expect(submits).toEqual(['Keep-warm poke 1/4: check what you wait on, as its note says.']); expect(notes).toEqual([POKE]); expect(placed).toHaveLength(1);
  const card = (id: string, columns: number, plugin = 'professor') => draw($, 'Placed', { id, plugin }, columns);
  expect(await card(placed[0]!, 70)).toEqual(['╭ claude', `◆ Keep-warm poke 1 of 4${' '.repeat(16)}●○○○ · 50k tokens kept warm`, `○ npm test  command${' '.repeat(45)}4m`]);
  expect(await card(placed[0]!, 20)).toEqual([POKE]);
  expect(await card(placed[0]!, 70, 'another')).toEqual(['the engine row']); expect(await card('poke-0', 70)).toEqual(['the engine row']);
});
test('/keepwarm draws its state as a card of the same look', async ($, on) => {
  world(on); await wait($); const { text } = await $.command.run(status), card = (shown: string, columns: number) => draw($, 'CommandOutput', { command: 'keepwarm', args: 'status', text: shown, isErrored: false }, columns);
  expect(await card(`professor: ${text}`, 90)).toEqual(['╭ claude', `◆ Keep-warm keeping this chat warm${' '.repeat(31)}5m cache · 50k tokens`, '━━━━━━━━ next poke 4m  0 of 4 pokes used ○○○○', `○ npm test  command${' '.repeat(65)}0m`, 'this wait: 0 pokes, 0k spent to save 57.2k', 'state directory: HOME unset; session state off', 'keep-warm: plugin log off: no PLUGIN_LOG_DIR and no HOME']);
  expect(await card('Usage: /keepwarm [on|off|status]', 90)).toEqual(['the engine row']);
});
