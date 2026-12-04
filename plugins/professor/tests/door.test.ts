import { describe, expect, it } from 'vitest';
import {
  Door, DOOR_EVERY_MS, doorArgv, doorPrograms, doorThrown, MENU_ACTION_TIMEOUT_MS, menuActionArgv, menuListArgv, readActionAnswer, readDoorAnswer, readMenuAnswer,
} from '../plugins/professor/src/door.ts';
import { MENU_ANSWER, MENU_AT, uid } from './menu-scene.ts';
import { ANSWER, LOOK, NOW, TRANSCRIPT } from './scene.ts';

const ESC = String.fromCharCode(0x1b);
const BELL = String.fromCharCode(0x07);
const ok = (answer: unknown) => ({ exitCode: 0, stdout: `${JSON.stringify(answer)}\n`, stderr: '' });
/** ANSWER with one value replaced, by the path of keys to it. */
function withValue(path: Array<string | number>, value: unknown): unknown {
  const copy = JSON.parse(JSON.stringify(ANSWER));
  let at = copy;
  for (const key of path.slice(0, -1)) at = at[key];
  at[path[path.length - 1]!] = value;
  return copy;
}

describe('door command', () => {
  it('asks pfm once for every agent the list names, in its order, each with the model the engine names it by', () => {
    const asks = [{ id: 'a2', model: 'claude-opus-5-5' }, { id: 'a1', model: '' }, { id: 'a3', model: 'odd=model' }];
    expect(doorArgv(TRANSCRIPT, asks)).toEqual(['pfm', 'statusline', '--agents', TRANSCRIPT, 'a2=claude-opus-5-5', 'a1', 'a3']);
    expect(doorArgv(TRANSCRIPT, asks, '/u/.local/bin/pfm')).toEqual(['/u/.local/bin/pfm', 'statusline', '--agents', TRANSCRIPT, 'a2=claude-opus-5-5', 'a1', 'a3']);
  });

  it.each<[string | undefined, string[]]>([
    ['/u', ['pfm', '/u/.local/bin/pfm']],
    ['/u/', ['pfm', '/u/.local/bin/pfm']],
    ['', ['pfm']],
    [undefined, ['pfm']],
  ])('runs pfm by PATH, then where pfm install links it under HOME %j', (home, programs) => {
    expect(doorPrograms(home)).toEqual(programs);
  });
});

describe('door answer', () => {
  it('reads every agent, a missing spend, an agent error, an absent agent and the look', () => {
    const answer = readDoorAnswer(ok(ANSWER));
    expect(answer.at).toBe(NOW);
    expect(answer.look).toEqual(LOOK);
    expect(answer.agents.map((agent) => agent.id)).toEqual(['a1', 'a2', 'a3', 'a4']);
    expect([answer.agents[2]!.absent, answer.agents[3]!.absent, answer.agents[3]!.error]).toEqual([undefined, true, 'open agent-a4.jsonl: no such file or directory']);
    expect(answer.agents[0]).toEqual({
      id: 'a1', model: 'claude-opus-9', effort: 'medium', tools: 40, toolErrors: 2, compactions: 1, cacheHit: 94, cacheLifetime: true, context: 170_000, contextWindow: 0,
      lastActivity: NOW - 4_000, nested: { total: 3, working: 1, unknown: 0 },
      spend: { usd: 3.41, usdKnown: true, in: 2_000_000, out: 24_300, tools: 57, advisorUsd: 0, advisorUnpriced: 0, floor: false, ledger: true, apiEquivalent: false },
      text: { glyph: '◆', label: 'Opus 9', effortBar: '▰▰', context: '170.0K', in: '2.0M', out: '24.3K', usd: '$3.41' },
    });
    expect(answer.agents[2]!.spend).toBe(null);
    expect(answer.agents[2]!.error).toBe('open agent-a3.jsonl: permission denied');
  });

  it('reads a gauge and a pulse one cell wide', () => {
    const answer = JSON.parse(JSON.stringify(ANSWER));
    answer.look.gauge.cells = 1;
    answer.look.pulse.cells = 1;
    const { look } = readDoorAnswer(ok(answer));
    expect([look.gauge, look.pulse.cells]).toEqual([{ on: '▰', off: '▱', cells: 1 }, 1]);
  });

  it('takes escape sequences out of the words pfm sends', () => {
    const answer = readDoorAnswer(ok(withValue(['agents', 0, 'text', 'label'], `Op${ESC}]0;title${BELL}us 9${ESC}[31m`)));
    expect(answer.agents[0]!.text.label).toBe('Opus 9');
  });

  it.each<[string, { exitCode: number; stdout: string; stderr: string }, string]>([
    ['pfm says why', { exitCode: 1, stdout: '', stderr: '\npfm statusline --agents: list /c/subagents: permission denied\nmore\n' }, 'list /c/subagents: permission denied'],
    ['pfm warns before it says why', { exitCode: 1, stdout: '', stderr: 'statusline: agents: price table (dollars show $?): offline\npfm statusline --agents: list /c/subagents: permission denied\n' }, 'list /c/subagents: permission denied'],
    ['pfm says no cause line', { exitCode: 2, stdout: '', stderr: 'usage: pfm statusline\n' }, 'usage: pfm statusline'],
    ['pfm fails silent', { exitCode: 2, stdout: '', stderr: '' }, 'pfm exited 2 without a word'],
    ['pfm prints nothing', { exitCode: 0, stdout: '\n', stderr: '' }, 'pfm answered nothing'],
    ['pfm prints no JSON', { exitCode: 0, stdout: 'usage: pfm statusline', stderr: '' }, 'pfm answered no JSON'],
    ['the answer is a list', ok([]), 'answer is not an object'],
    ['agents is no list', ok(withValue(['agents'], {})), 'answer.agents is not a list'],
    ['a count is text', ok(withValue(['agents', 0, 'cacheHit'], '94')), 'answer.agents[0].cacheHit is not a number'],
    ['an id is empty', ok(withValue(['agents', 1, 'id'], '')), 'answer.agents[1].id is empty'],
    ['a flag is missing', ok(withValue(['agents', 1, 'spend', 'usdKnown'], undefined)), 'answer.agents[1].spend.usdKnown is not true or false'],
    ['a word is a number', ok(withValue(['agents', 0, 'text', 'glyph'], 4)), 'answer.agents[0].text.glyph is not text'],
    ['nested is missing', ok(withValue(['agents', 2, 'nested'], undefined)), 'answer.agents[2].nested is not an object'],
    ['a colour is no colour sequence', ok(withValue(['look', 'palette', 'good'], `${ESC}]0;title${BELL}`)), 'answer.look.palette.good is not a colour sequence'],
    ['the look is missing', ok(withValue(['look'], undefined)), 'answer.look is not an object'],
    ['absent is a word', ok(withValue(['agents', 3, 'absent'], 'yes')), 'answer.agents[3].absent is not true or false'],
    ['the pulse is missing', ok(withValue(['look', 'pulse'], undefined)), 'answer.look.pulse is not an object'],
    ['a step is text', ok(withValue(['look', 'pulse', 'steps', 1], '250')), 'answer.look.pulse.steps[1] is not a number'],
    ['the glyphs are none', ok(withValue(['look', 'pulse', 'glyphs'], [])), 'answer.look.pulse.glyphs is not a list of words'],
    ['a glyph is a number', ok(withValue(['look', 'pulse', 'glyphs', 2], 3)), 'answer.look.pulse.glyphs[2] is not text'],
    ['the gauge is missing', ok(withValue(['look', 'gauge'], undefined)), 'answer.look.gauge is not an object'],
    ['the gauge\'s used cell is a number', ok(withValue(['look', 'gauge', 'on'], 1)), 'answer.look.gauge.on is not text'],
    ['the gauge\'s free cell is empty', ok(withValue(['look', 'gauge', 'off'], '')), 'answer.look.gauge.off is not one cell'],
    ['the gauge\'s used cell is two cells wide', ok(withValue(['look', 'gauge', 'on'], '▰▰')), 'answer.look.gauge.on is not one cell'],
    ['a pulse glyph is two cells wide', ok(withValue(['look', 'pulse', 'glyphs', 1], '🟢')), 'answer.look.pulse.glyphs[1] is not one cell'],
    ['the drop mark is empty', ok(withValue(['look', 'pulse', 'drop'], '')), 'answer.look.pulse.drop is not one cell'],
    ['the gauge has no cells', ok(withValue(['look', 'gauge', 'cells'], 0)), 'answer.look.gauge.cells is not a cell count'],
    ['the pulse is part of a cell wide', ok(withValue(['look', 'pulse', 'cells'], 2.5)), 'answer.look.pulse.cells is not a cell count'],
    ['the pulse\'s width is missing', ok(withValue(['look', 'pulse', 'cells'], undefined)), 'answer.look.pulse.cells is not a cell count'],
    ['the drop threshold is missing', ok(withValue(['look', 'pulse', 'dropFrom'], undefined)), 'answer.look.pulse.dropFrom is not a number'],
    ['the context table is missing', ok(withValue(['look', 'context'], undefined)), 'answer.look.context is not a list of forms'],
    ['the context table is empty', ok(withValue(['look', 'context'], [])), 'answer.look.context is not a list of forms'],
    ['a form starts below no columns', ok(withValue(['look', 'context', 0, 'from'], -1)), 'answer.look.context[0].from is not a count of columns'],
    ['a form starts part of a column in', ok(withValue(['look', 'context', 1, 'from'], 99.5)), 'answer.look.context[1].from is not a count of columns'],
    ['a form\'s pulse is a word', ok(withValue(['look', 'context', 2, 'pulse'], 'yes')), 'answer.look.context[2].pulse is not true or false'],
    ['a form is no object', ok(withValue(['look', 'context', 3], 80)), 'answer.look.context[3] is not an object'],
    ['a form is as wide as the one before it', ok(withValue(['look', 'context', 2, 'from'], 100)), 'answer.look.context[2].from is not below the form before it'],
    ['a form is wider than the one before it', ok(withValue(['look', 'context', 1, 'from'], 121)), 'answer.look.context[1].from is not below the form before it'],
    ['the tones are missing', ok(withValue(['look', 'tones'], undefined)), 'answer.look.tones is not an object'],
    ['a tone is text', ok(withValue(['look', 'tones', 'share', 'bad'], '80')), 'answer.look.tones.share.bad is not a number'],
    ['the cache-hit tone is missing', ok(withValue(['look', 'tones', 'cacheHit'], undefined)), 'answer.look.tones.cacheHit is not an object'],
    // The wire contract is read before any other field: pfm of another contract is a notice to act on, never a field error.
    ['the contract is missing', ok(withValue(['contract'], undefined)), 'older than this plugin — run /pfm:update'],
    ['pfm has no --agents flag yet', { exitCode: 2, stdout: '', stderr: 'flag provided but not defined: -agents\nUsage of statusline:\n' }, 'older than this plugin — run /pfm:update'],
    ['the contract is older', ok(withValue(['contract'], 0)), 'older than this plugin — run /pfm:update'],
    ['the contract is a word', ok(withValue(['contract'], '1')), 'older than this plugin — run /pfm:update'],
    ['the contract is newer', ok(withValue(['contract'], 2)), 'changed since this chat loaded the plugin — type /reload-plugins'],
    ['the contract is newer and the agents are of another shape', ok({ ...(withValue(['contract'], 2) as object), agents: [{ text: { family: 'Opus' } }] }),
      'changed since this chat loaded the plugin — type /reload-plugins'],
    ['the contract is missing and the agents are of another shape', ok({ ...(withValue(['contract'], undefined) as object), agents: {} }),
      'older than this plugin — run /pfm:update'],
  ])('refuses an answer when %s', (_name, result, cause) => {
    expect(() => readDoorAnswer(result)).toThrow(new Error(cause));
  });
});

describe('door state', () => {
  it('asks once at a time and no sooner than DOOR_EVERY_MS after the last call began', () => {
    const door = new Door();
    expect(door.state).toEqual({ state: 'waiting' });
    expect(door.begin(NOW)).toBe(true);
    expect(door.begin(NOW + DOOR_EVERY_MS)).toBe(false);
    door.land(readDoorAnswer(ok(ANSWER)));
    expect(door.state).toEqual({ state: 'ok' });
    expect(door.begin(NOW + DOOR_EVERY_MS - 1)).toBe(false);
    expect(door.begin(NOW + DOOR_EVERY_MS)).toBe(true);
  });

  it('keeps the look and each agent\'s last facts through a failed call and an answer that no longer names it', () => {
    const door = new Door();
    door.land(readDoorAnswer(ok(ANSWER)));
    // An absent agent gives no facts: none before, and the ones before stand.
    expect([[...door.named], door.facts('a4'), door.read('a4')]).toEqual([['a1', 'a2', 'a3'], undefined, undefined]);
    door.land(readDoorAnswer(ok({ ...ANSWER, at: NOW + 4_000, agents: [ANSWER.agents[1], { ...ANSWER.agents[3], id: 'a1' }] })));
    expect([...door.named]).toEqual(['a2']);
    expect(door.facts('a1')!.toolErrors).toBe(2);
    expect([door.read('a1'), door.read('a2'), door.read('a4')]).toEqual([NOW, NOW + 4_000, undefined]);
    door.fail('not on PATH');
    expect(door.state).toEqual({ state: 'failed', cause: 'not on PATH' });
    expect(door.look).toEqual(LOOK);
    expect(door.facts('a2')!.cacheHit).toBe(31);
    door.keep(new Set(['a2']));
    expect([door.facts('a1'), door.read('a1')]).toEqual([undefined, undefined]);
    expect([door.model('a1'), door.model('a2')]).toEqual([undefined, { glyph: '◇', label: 'Sonnet 9' }]);
    expect(door.facts('a2')!.id).toBe('a2');
  });

  it('keeps the model pfm names an agent by from every answer, an absent agent\'s too, and none it never named', () => {
    const door = new Door();
    const absent = { ...ANSWER.agents[3], text: { ...ANSWER.agents[3]!.text, glyph: '◆', label: 'Opus 5.5' } };
    door.land(readDoorAnswer(ok({ ...ANSWER, agents: [ANSWER.agents[0], absent] })));
    expect([door.facts('a4'), door.model('a4'), door.model('a1')]).toEqual([undefined, { glyph: '◆', label: 'Opus 5.5' }, { glyph: '◆', label: 'Opus 9' }]);
    // An answer that names no model leaves the one before standing.
    door.land(readDoorAnswer(ok({ ...ANSWER, agents: [ANSWER.agents[3]] })));
    expect([door.model('a4'), door.model('a9')]).toEqual([{ glyph: '◆', label: 'Opus 5.5' }, undefined]);
  });

  it('asks again at once after a call that ended with no answer and no failure', () => {
    const door = new Door();
    expect(door.begin(NOW)).toBe(true);
    door.drop();
    expect(door.state).toEqual({ state: 'waiting' });
    expect(door.begin(NOW + 1)).toBe(true);
  });
});

describe('door call thrown', () => {
  it.each<[string, number | undefined, ReturnType<typeof doorThrown>]>([
    ['$.process.run(pfm) failed: ENOENT', undefined, { kind: 'missing', cause: 'not on PATH or at /u/.local/bin/pfm' }],
    ['$.process.run(pfm) aborted: still running after 8000ms', undefined, { kind: 'slow', cause: 'no answer within 8 s' }],
    ['$.process.run(pfm) aborted: still running after 30000ms', MENU_ACTION_TIMEOUT_MS, { kind: 'slow', cause: 'no answer within 30 s' }],
    ['$.process.run(pfm) failed: EACCES', undefined, { kind: 'failed', cause: '$.process.run(pfm) failed: EACCES' }],
  ])('names a call that threw %j by its kind, the slow one by its own timeout', (said, timeoutMs, thrown) => {
    expect(doorThrown(said, ['pfm', '/u/.local/bin/pfm'], timeoutMs)).toEqual(thrown);
  });
});

describe('menu door', () => {
  it('runs exactly the five commands the contract names, by the program the lookup found', () => {
    expect(menuListArgv()).toEqual(['pfm', 'ls', '--menu']);
    expect(menuListArgv('/u/.local/bin/pfm')).toEqual(['/u/.local/bin/pfm', 'ls', '--menu']);
    expect(menuActionArgv({ do: 'switch', id: uid(1) })).toEqual(['pfm', 'chat', 'switch', uid(1)]);
    expect(menuActionArgv({ do: 'hide', id: uid(1) })).toEqual(['pfm', 'chat', 'kill', uid(1)]);
    expect(menuActionArgv({ do: 'restore', id: uid(1) }, '/u/.local/bin/pfm')).toEqual(['/u/.local/bin/pfm', 'chat', 'unkill', uid(1)]);
    expect(menuActionArgv({ do: 'new', engine: 'claude', cwd: '/srv/my  shop' })).toEqual(['pfm', 'chat', 'new', '--engine', 'cc', '--cwd', '/srv/my  shop', '--switch']);
    expect(menuActionArgv({ do: 'new', engine: 'codex', cwd: '/srv/shop' })[4]).toBe('cx');
    expect(menuActionArgv({ do: 'new', engine: 'opencode', cwd: '/srv/shop' })[4]).toBe('ox');
  });

  it('reads every row of the answer, a working directory as pfm wrote it', () => {
    const answer = readMenuAnswer(ok({ ...MENU_ANSWER, rows: [{ ...MENU_ANSWER.rows[0], cwd: '/srv/my  shop', name: `Retry${ESC}[31m  design` }, MENU_ANSWER.rows[5]] }));
    expect(answer).toEqual({
      at: MENU_AT, hiddenWindowDays: 7,
      rows: [
        { id: uid(1), kind: 'live', engine: 'claude', project: 'shop', cwd: '/srv/my  shop', name: 'Retry design', prompts: 8, activity: MENU_AT - 20_000, state: 'working', hiddenAt: 0 },
        { id: '', kind: 'new', engine: 'claude', project: 'shop', cwd: '/srv/shop', name: 'New Claude chat', prompts: 0, activity: 0, state: '', hiddenAt: 0 },
      ],
    });
    expect(readMenuAnswer(ok(MENU_ANSWER)).rows.length).toBe(MENU_ANSWER.rows.length);
  });

  const row = (change: Record<string, unknown>) => ok({ ...MENU_ANSWER, rows: [MENU_ANSWER.rows[0], { ...MENU_ANSWER.rows[1], ...change }] });
  it.each<[string, { exitCode: number; stdout: string; stderr: string }, string]>([
    ['an older pfm with no --menu', { exitCode: 2, stdout: '', stderr: 'flag provided but not defined: -menu\nUsage: pfm ls\n' }, 'pfm is older than this plugin — run /pfm:update'],
    ['an older contract', ok({ ...MENU_ANSWER, contract: 0 }), 'pfm is older than this plugin — run /pfm:update'],
    ['no contract', ok({ rows: [] }), 'pfm is older than this plugin — run /pfm:update'],
    ['a newer contract', ok({ ...MENU_ANSWER, contract: 2 }), 'pfm changed since this chat loaded the plugin — type /reload-plugins'],
    ['pfm\'s own failure', { exitCode: 1, stdout: '', stderr: 'warning: slow disk\npfm ls: open store: permission denied\n' }, 'pfm ls: open store: permission denied'],
    ['a failure with no word', { exitCode: 3, stdout: '', stderr: '' }, 'pfm exited 3 without a word'],
    ['nothing', { exitCode: 0, stdout: '', stderr: '' }, 'pfm answered nothing'],
    ['no JSON', { exitCode: 0, stdout: 'chats:\n', stderr: '' }, 'pfm answered no JSON'],
    ['a list for an answer', ok([]), "pfm's answer is of the wrong shape: answer is not an object"],
    ['no rows', ok({ ...MENU_ANSWER, rows: {} }), "pfm's answer is of the wrong shape: answer.rows is not a list"],
    ['no time', ok({ ...MENU_ANSWER, at: '1' }), "pfm's answer is of the wrong shape: answer.at is not a number"],
    ['no window', ok({ ...MENU_ANSWER, hiddenWindowDays: null }), "pfm's answer is of the wrong shape: answer.hiddenWindowDays is not a number"],
    ['an unknown kind', row({ kind: 'dead' }), "pfm's answer is of the wrong shape: answer.rows[1].kind is not live, resume, new or hidden"],
    ['an unknown engine', row({ engine: 'gemini' }), "pfm's answer is of the wrong shape: answer.rows[1].engine is not claude, codex or opencode"],
    ['an unknown state', row({ state: 'asleep' }), "pfm's answer is of the wrong shape: answer.rows[1].state is not working, idle, blocked, unknown or empty"],
    ['an empty id', row({ id: '' }), "pfm's answer is of the wrong shape: answer.rows[1].id is empty"],
    ['a broken prompt count', row({ prompts: 2.5 }), "pfm's answer is of the wrong shape: answer.rows[1].prompts is not a whole number"],
    ['a prompt count as text', row({ prompts: '3' }), "pfm's answer is of the wrong shape: answer.rows[1].prompts is not a number"],
    ['no working directory', row({ cwd: null }), "pfm's answer is of the wrong shape: answer.rows[1].cwd is not text"],
    ['no hidden time', row({ hiddenAt: undefined }), "pfm's answer is of the wrong shape: answer.rows[1].hiddenAt is not a number"],
  ])('refuses %s with words the menu draws', (_, result, cause) => {
    expect(() => readMenuAnswer(result)).toThrow(new Error(cause));
  });

  it.each<[string, { exitCode: number; stdout: string; stderr: string }, { switched: boolean; text: string }]>([
    ['a switch', { exitCode: 0, stdout: 'switched to Invoice export\tpane 3 of herdr\n', stderr: '' }, { switched: true, text: 'switched to Invoice export · pane 3 of herdr' }],
    ['a detached open', { exitCode: 0, stdout: 'opened Invoice export detached\ttmux attach -t inv\n', stderr: '' }, { switched: false, text: 'opened Invoice export detached · tmux attach -t inv' }],
    ['a hide', { exitCode: 0, stdout: '', stderr: '' }, { switched: false, text: '' }],
  ])('reads what %s said', (_, result, done) => {
    expect(readActionAnswer(result)).toEqual(done);
  });

  it.each<[string, { exitCode: number; stdout: string; stderr: string }, string]>([
    ['pfm\'s own line', { exitCode: 4, stdout: '', stderr: 'pfm chat switch: no chat matches 00000000\n' }, 'pfm chat switch: no chat matches 00000000'],
    ['an older pfm with no --switch', { exitCode: 2, stdout: '', stderr: 'flag provided but not defined: -switch\n' }, 'pfm is older than this plugin — run /pfm:update'],
    ['no word', { exitCode: 1, stdout: '', stderr: '' }, 'pfm exited 1 without a word'],
  ])('refuses a failed action by %s', (_, result, cause) => {
    expect(() => readActionAnswer(result)).toThrow(new Error(cause));
  });
});
