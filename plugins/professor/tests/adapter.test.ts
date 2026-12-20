import { execFile } from 'node:child_process';
import { chmod, mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import { VERSION } from '../plugins/professor/src/version.ts';
import { register } from '../plugins/professor/hooks/professor.ts';
import type { RowAgent } from '../plugins/professor/src/row.ts';
import { plain } from '../plugins/professor/src/text.ts';
import { AGENTS, ANSWER, CHILD, NOW, PLANNER, SESSION_CWD, TRANSCRIPT, UNSTARTED } from './scene.ts';

// A stand-in engine: its clock, timers and waits held by the test, pfm answered by the test, and the hooks the
// module registers driven the way Claude Code drives them: every row of a list asked at once.
type Hook = (...args: any[]) => any;
type Run = { exitCode: number; stdout: string; stderr: string };

const ESC = String.fromCharCode(0x1b);
/** The door command for a list of `ids`. */
const door = (...ids: string[]) => ['pfm', 'statusline', '--agents', TRANSCRIPT, ...ids];
const LOGS = '/u/.local/state/professor/logs';
/** The hook key of the agent row's ui.render. */
const ROW = 'ui.render {"component":"AgentRow"}';
const IDS = AGENTS.map((agent) => agent.id);
/** Each agent of the list with the model its props name; the unstarted one names none. */
const DOOR = door('a1=claude-opus-9', 'a2=claude-sonnet-9', 'a3=claude-haiku-9', 'a4');
const ok = (answer: unknown): Run => ({ exitCode: 0, stdout: `${JSON.stringify(answer)}\n`, stderr: '' });

// The planner's row alone, unbounded: before pfm answers, with its facts, and with the cause of their absence.
const UNANSWERED = ' ▱▱▱▱▱▱▱▱ ······   +4.5K  17% 171.9K/1.0M │ planner │ medium │ running 12m04s │ Σ … │ 💾5m✓3m08s … │ Map the parser › Reading lexer.go';
const ANSWERED = '1/3 ▰▱▱▱▱▱▱▱ ••••••   +4.5K  17% 171.9K/1.0M │ planner │ ◆ Opus 9·▰▰ medium │ running 12m04s │ Σ $3.41 · 2.0M in · 24.3K out · 57 tools │ 💾5m✓3m08s 94% │ 2 errors │ ⟲1 │ Map the parser › Reading lexer.go';
const refused = (cause: string) => ` ▱▱▱▱▱▱▱▱ ······   +4.5K  17% 171.9K/1.0M │ planner │ medium │ running 12m04s │ $0.46 own │ 💾5m✓3m08s ?% │ pfm ✗ ${cause} │ Map the parser › Reading lexer.go`;

const homes: string[] = [];
afterEach(async () => { await Promise.all(homes.splice(0).map((home) => rm(home, { recursive: true, force: true }))); });

/** Polls `met`, each turn after pending callbacks; `ms` bounds a wait on a real child process. */
async function until(what: string, met: () => boolean, ms = 0): Promise<void> {
  const end = Date.now() + ms;
  for (let turn = 0; turn < 200 || Date.now() < end; turn += 1) {
    if (met()) return;
    await new Promise((resolve) => setImmediate(resolve));
  }
  throw new Error(`never happened: ${what}`);
}

function engine(pfm: (argv: string[]) => Promise<Run> | Run = () => ok(ANSWER), home = '/u', cwdGone = false, { refuse = () => false, logHangs = false, files = {}, stopDeny }: { refuse?: (name: string) => boolean; logHangs?: boolean; files?: Record<string, string>; stopDeny?: string } = {}) {
  // Every hook of an event and filter, in registration order: each one's next runs the one after it, as the engine chains a plugin's hooks.
  const hooks = new Map<string, Hook[]>();
  const catches = new Map<string, Hook>();
  /** Each registration, in order: its event and its filter, or none. */
  const filters: Array<[string, unknown]> = [];
  const screen: string[] = [];
  const doorRuns: string[][] = [];
  /** The working directory each pfm door run asked for. */
  const doorCwds: Array<string | undefined> = [];
  const logRuns: string[][] = [];
  /** The working directory each plugin log run asked for. */
  const logCwds: Array<string | undefined> = [];
  const redraws: string[] = [];
  /** Every $.agent.call, in order. */
  const agentCalls: unknown[] = [];
  const sleeps: Array<{ ms: number; signal: AbortSignal | undefined; wake: () => void }> = [];
  const timers: Array<{ ms: number; fn: () => void; cancelled: boolean }> = [];
  // Timers set by $.clock.after, fired by the test.
  const afters: Array<{ ms: number; fn: () => void }> = [];
  const clock = { now: NOW };
  const $ = {
    clock: {
      now: async () => clock.now,
      sleep: (ms: number, options?: { signal?: AbortSignal }) => new Promise<void>((wake) => { sleeps.push({ ms, signal: options?.signal, wake }); }),
      after: (ms: number, fn: () => void) => { afters.push({ ms, fn }); return { cancel: () => {} }; },
      every: (ms: number, fn: () => void) => {
        const timer = { ms, fn, cancelled: false };
        timers.push(timer);
        return { cancel: () => { timer.cancelled = true; } };
      },
    },
    env: { get: async (name: string) => ({ HOME: home } as Record<string, string>)[name] },
    session: { id: async () => 'sess-1', cwd: async () => SESSION_CWD, info: async () => ({ transcriptPath: TRANSCRIPT }) },
    process: {
      run: async (argv: string[], options?: { cwd?: string }) => {
        if (argv[0] === 'pfm' || argv[0]!.endsWith('/pfm')) { doorRuns.push(argv); doorCwds.push(options?.cwd); return pfm(argv); }
        logRuns.push(argv);
        logCwds.push(options?.cwd);
        if (logHangs) return new Promise<Run>(() => {});
        return { exitCode: 0, stdout: '', stderr: '' };
      },
    },
    // No level file and no lock yet: the writer rotates nothing and finds no batch of its own.
    fs: {
      stat: async (path: string) => {
        if (path === SESSION_CWD && !cwdGone) return { size: 4096 };
        throw new Error(`$.fs.stat(${path}) failed: ENOENT`);
      },
      read: async (path: string) => {
        if (path in files) return files[path]!;
        throw new Error(`$.fs.read(${path}) failed: ENOENT`);
      },
    },
    agent: { call: async (args: unknown) => { agentCalls.push(args); return stopDeny === undefined ? { result: { message: 'stopped' } } : { deny: stopDeny }; } },
    // Claude Code puts the plugin's name before each line.
    ui: { log: (text: string) => { screen.push(`professor: ${text}`); }, invalidate: (event: string) => { redraws.push(event); }, resolve: () => ({ Text: (props: unknown) => props }) },
  };
  const on = (name: string, filterOrHook: unknown, maybeHook?: Hook) => {
    if (refuse(name)) throw new Error(`on(${name}) is not available in this build`);
    const key = maybeHook ? `${name} ${JSON.stringify(filterOrHook)}` : name;
    hooks.set(key, [...(hooks.get(key) ?? []), (maybeHook ?? filterOrHook) as Hook]);
    filters.push(maybeHook ? [name, filterOrHook] : [name, undefined]);
    return { catch: (handler: Hook) => { catches.set(key, handler); } };
  };
  register(on as never, {} as never);
  /** Runs the chain of `key`'s hooks with the engine's `next` last. */
  const dispatch = (key: string, $$: unknown, e: unknown, last: Hook & { signal?: AbortSignal }): Promise<any> => {
    const chain = hooks.get(key) ?? [];
    // A hook that throws is passed over, as the engine fails open past it.
    const at = (i: number) => async (event: unknown): Promise<any> => {
      if (i >= chain.length) return last(event);
      try { return await chain[i]!($$, event, Object.assign(at(i + 1), { signal: last.signal })); } catch { return at(i + 1)(event); }
    };
    return at(0)(e);
  };
  const event = (agent: RowAgent, rowIds: string[], columns: number | undefined) => ({ component: 'AgentRow', props: { ...agent, rowIds, columns, isHidden: false } });
  const pass = () => Object.assign(async (e: { props: { body?: string } }) => e, { signal: new AbortController().signal });
  /** The body the hook answers for `agent`'s row. */
  const draw = async (agent: RowAgent, rowIds: string[], columns: number | undefined): Promise<string> => (await dispatch(ROW, $, event(agent, rowIds, columns), pass())).props.body;
  return {
    clock, filters, screen, doorRuns, doorCwds, logCwds, redraws, sleeps, timers, afters, draw, agentCalls,
    /** What classic.SubagentStop's chain passes on for `e`. */
    subagentStop: (e: unknown) => dispatch('classic.SubagentStop', $, e, Object.assign(async (event: unknown) => event, { signal: new AbortController().signal })),
    /** Every row of the four-agent list, asked at once, as the terminal shows them. */
    drawList: async (columns: number) => (await Promise.all(AGENTS.map((agent) => draw(agent, IDS, columns)))).map(plain),
    /** The body the hook's catch answers after the hook threw `error`. */
    caught: async (agent: RowAgent, error: { kind: string; message?: string }): Promise<string> =>
      (await catches.get(ROW)!($, event(agent, [agent.id], undefined), Object.assign(pass(), { error: { ...error, budget: 100 } }))).props.body,
    /** What the catch of hook `key` answers for `e` after the hook failed with `error`, `next` passing the event on. */
    caughtAt: (key: string, e: unknown, error: { kind: string; message?: string }): Promise<unknown> =>
      catches.get(key)!($, e, Object.assign(async (event: unknown) => event, { signal: new AbortController().signal, error: { ...error, budget: 100 } })),
    end: async (signal?: AbortSignal) => { await dispatch('session.end', $, {}, Object.assign(async () => ({}), { signal })); },
    start: async () => { await dispatch('session.start', $, { source: 'startup' }, async () => ({})); },
    /** Settles the log the way session end does, then every row written, without its time. */
    rows: async () => {
      await dispatch('session.end', $, {}, async () => ({}));
      return written();
    },
  };
  function written() {
    return logRuns.flatMap((argv) => {
      const out: Array<{ file: string; dir: string; row: Record<string, unknown> }> = [];
      // /bin/sh -c SCRIPT plugin-log DIR PLUGIN EPOCH BATCH OVER, then FILE ROW pairs.
      for (let at = 10; at < argv.length; at += 2) {
        const { ts: _ts, ...row } = JSON.parse(argv[at + 1]!);
        out.push({ dir: argv[4]!, file: argv[at]!, row });
      }
      return out;
    });
  }
}

describe('the agent list', () => {
  it('asks pfm once for every row of a list and draws each from its answer, to the same cells', async () => {
    const eng = engine();
    // The menu's, tool visibility's, the visible-to rules' and the plugin's own: Claude Code takes one hook per plugin on an
    // event without a matcher, so the events the features share are registered once, by hooks/professor.ts.
    expect(eng.filters).toEqual([
      ['ui.render', { component: 'Pane', requestId: 'pfm-menu' }], ['ui.message', undefined], ['ui.scroll', undefined], ['ui.close', { id: 'pfm-menu' }],
      ['ui.key', { component: 'Prompt', key: 'return' }], ['command.run', { command: 'chats' }], ['command.run', { command: 'pfm' }],
      ['ui.render', { component: 'AbovePrompt' }], ['command.run', { command: 'reload-plugins' }], ['prompt.submit', undefined], ['turn.complete', undefined],
      ['prompt.attachment', { type: ['agent_listing_delta', 'skill_listing', 'mcp_instructions_delta', 'deferred_tools_delta'] }], ['agent.spawn', undefined], ['tool.call', undefined],
      ['classic.SessionStart', undefined], ['prompt.context', undefined], ['prompt.attachment', { type: 'nested_memory' }], ['session.compact', undefined],
      ['classic.SubagentStart', undefined], ['classic.SubagentStop', undefined], ['ui.render', { component: 'AgentRow' }], ['session.start', undefined], ['session.end', undefined],
    ]);
    expect(await eng.drawList(80)).toEqual([
      '1/3 ▰▱▱▱▱▱▱▱    17%│planner│running 12m04s│2 err│⟲1│Map the parser › Reading le…',
      '    ▰▰▰▰▰▰▰▱    86%│door·flight…│running 1m01s│idle 3m20s│Build the d… › Runnin…',
      '    ▰▱▱▱▱▱▱▱   5%│Explore│done│pfm ✗ open agent-a3.jsonl: pe…│Find the callers',
      '    ▱▱▱▱▱▱▱▱     ?%│general-pur…│pending│Wait for the build',
    ]);
    expect(eng.doorRuns).toEqual([DOOR]);
    expect(eng.redraws).toEqual(['ui.render']);
  });

  it('asks pfm again once four seconds have passed, and redraws the rows with its answer', async () => {
    const eng = engine();
    await eng.drawList(80);
    eng.clock.now = NOW + 3_999;
    await eng.drawList(80);
    expect(eng.doorRuns).toEqual([DOOR]);
    eng.clock.now = NOW + 4_000;
    await eng.drawList(80);
    await until('the second answer redraws the rows', () => eng.redraws.length === 2);
    expect(eng.doorRuns).toEqual([DOOR, DOOR]);
  });

  it('draws a first row without pfm\'s facts when its answer takes more than a moment, then redraws it with them', async () => {
    let answer!: (run: Run) => void;
    const eng = engine(() => new Promise<Run>((resolve) => { answer = resolve; }));
    const drawing = eng.draw(PLANNER, ['a1'], undefined);
    await until('the row waits for the first answer', () => eng.sleeps.length === 1);
    expect(eng.sleeps[0]!.ms).toBe(250);
    eng.sleeps[0]!.wake();
    expect(plain(await drawing)).toBe(UNANSWERED);
    answer(ok(ANSWER));
    await until('the answer redraws the rows', () => eng.redraws.length === 1);
    expect(eng.redraws).toEqual(['ui.render']);
    expect(plain(await eng.draw(PLANNER, ['a1'], undefined))).toBe(ANSWERED);
  });

  it.each<[string, () => Run, string]>([
    ['pfm is not installed', () => { throw new Error('professor: $.process.run(pfm) failed: ENOENT'); }, 'not on PATH or at /u/.local/bin/pfm'],
    ['pfm answers no sooner than its timeout', () => { throw new Error('professor: $.process.run(pfm) aborted: still running after 8000ms'); }, 'no answer within 8 s'],
    ['the engine refuses the command', () => { throw new Error('professor: $.process.run(pfm) refused by policy'); }, '$.process.run(pfm) refused by policy'],
    ['pfm exits with its cause', () => ({ exitCode: 1, stdout: '', stderr: 'pfm statusline --agents: list /c/subagents: permission denied\n' }), 'list /c/subagents: permission denied'],
    ['pfm answers another shape', () => ok({ ...ANSWER, agents: {} }), 'answer.agents is not a list'],
  ])('names on the row why it has no pfm facts when %s', async (_name, pfm, cause) => {
    const eng = engine(pfm);
    expect(plain(await eng.draw(PLANNER, ['a1'], undefined))).toBe(refused(cause));
  });

  it.each([
    ['in the session directory while it exists', false, [undefined]],
    ['from `/` while the session directory is gone', true, ['/']],
  ] as const)('runs pfm %s and draws its answer', async (_name, cwdGone, cwds) => {
    const eng = engine(() => ok(ANSWER), '/u', cwdGone);
    expect(plain(await eng.draw(PLANNER, ['a1'], undefined))).toBe(ANSWERED);
    expect(eng.doorRuns).toEqual([door('a1=claude-opus-9')]);
    expect(eng.doorCwds).toEqual(cwds);
  });

  it('logs a pfm failure once while it lasts, and its return', async () => {
    let installed = false;
    const eng = engine(() => {
      if (!installed) throw new Error('professor: $.process.run(pfm) failed: ENOENT');
      return ok(ANSWER);
    });
    await eng.draw(PLANNER, ['a1'], undefined);
    eng.clock.now = NOW + 4_000;
    await eng.draw(PLANNER, ['a1'], undefined);
    await until('the second failure redraws the rows', () => eng.redraws.length === 2);
    installed = true;
    eng.clock.now = NOW + 8_000;
    await eng.draw(PLANNER, ['a1'], undefined);
    await until('the answer redraws the rows', () => eng.redraws.length === 3);
    const home = ['/u/.local/bin/pfm', ...door('a1=claude-opus-9').slice(1)];
    expect(eng.doorRuns).toEqual([door('a1=claude-opus-9'), home, door('a1=claude-opus-9'), home, door('a1=claude-opus-9')]);
    expect(await eng.rows()).toEqual([
      { dir: LOGS, file: 'warnings.jsonl', row: { plugin: 'professor', version: VERSION, level: 'warning', event: 'door-failed', msg: 'professor: pfm\'s agent facts failed: not on PATH or at /u/.local/bin/pfm; the rows show the engine\'s own fields and the cause; install pfm: /pfm:update links it at ~/.local/bin/pfm', where: 'hooks/professor.ts#ask', session: 'sess-1', detail: { error: 'not on PATH or at /u/.local/bin/pfm' } } },
      { dir: LOGS, file: 'info.jsonl', row: { plugin: 'professor', version: VERSION, level: 'info', event: 'door-answers', msg: 'professor: pfm answers again; the rows carry its facts', where: 'hooks/professor.ts#ask', session: 'sess-1' } },
    ]);
    expect(eng.screen).toEqual([]);
    // The writer starts in `/`, so a session directory removed under the chat never fails its spawn.
    expect([...new Set(eng.logCwds)]).toEqual(['/']);
  });

  it('asks again at once after a call the engine abandoned, which is no failure', async () => {
    let calls = 0;
    const eng = engine(() => {
      calls += 1;
      if (calls === 1) throw new Error('professor: $.process.run(pfm) aborted');
      return ok(ANSWER);
    });
    expect(plain(await eng.draw(PLANNER, ['a1'], undefined))).toBe(UNANSWERED);
    expect(plain(await eng.draw(PLANNER, ['a1'], undefined))).toBe(ANSWERED);
    expect(eng.doorRuns).toEqual([door('a1=claude-opus-9'), door('a1=claude-opus-9')]);
    expect(await eng.rows()).toEqual([]);
  });

  it('logs a pfm that answers no sooner than its timeout as info, never on screen, and asks again at the next due call', async () => {
    let calls = 0;
    const eng = engine(() => {
      calls += 1;
      if (calls === 1) throw new Error('professor: $.process.run(pfm) aborted: still running after 8000ms');
      return ok(ANSWER);
    });
    expect(plain(await eng.draw(PLANNER, ['a1'], undefined))).toBe(refused('no answer within 8 s'));
    eng.clock.now = NOW + 4_000;
    await eng.draw(PLANNER, ['a1'], undefined);
    await until('the answer redraws the rows', () => eng.redraws.length === 2);
    expect(eng.doorRuns).toEqual([door('a1=claude-opus-9'), door('a1=claude-opus-9')]);
    expect(await eng.rows()).toEqual([
      { dir: LOGS, file: 'info.jsonl', row: { plugin: 'professor', version: VERSION, level: 'info', event: 'door-slow', msg: 'professor: pfm gave no agent facts within 8 s, as on a loaded host; the rows show the engine\'s own fields until it answers', where: 'hooks/professor.ts#ask', session: 'sess-1', detail: { error: 'no answer within 8 s' } } },
      { dir: LOGS, file: 'info.jsonl', row: { plugin: 'professor', version: VERSION, level: 'info', event: 'door-answers', msg: 'professor: pfm answers again; the rows carry its facts', where: 'hooks/professor.ts#ask', session: 'sess-1' } },
    ]);
    expect(eng.screen).toEqual([]);
  });

  it('runs pfm where pfm install links it when the hook\'s PATH lacks that folder, and keeps running it there', async () => {
    const home = await mkdtemp(join(tmpdir(), 'professor-home-'));
    homes.push(home);
    await mkdir(join(home, '.local/bin'), { recursive: true });
    await writeFile(join(home, '.local/bin/pfm'), `#!/bin/sh\ncat <<'JSON'\n${JSON.stringify(ANSWER)}\nJSON\n`);
    await chmod(join(home, '.local/bin/pfm'), 0o755);
    // The engine's own run: the hook process's PATH, which lacks ~/.local/bin; a missing program is its ENOENT throw.
    const run = (argv: string[]) => new Promise<Run>((resolve, reject) => {
      execFile(argv[0]!, argv.slice(1), { env: { PATH: '/usr/bin:/bin', HOME: home } }, (error, stdout, stderr) => {
        if (error && (error as NodeJS.ErrnoException).code === 'ENOENT') reject(new Error(`professor: $.process.run(${argv[0]}) failed: ENOENT`));
        else resolve({ exitCode: error ? Number(error.code) : 0, stdout, stderr });
      });
    });
    const eng = engine(run, home);
    eng.sleeps.length = 0;
    const drawing = eng.draw(PLANNER, ['a1'], undefined);
    await until('the answer redraws the rows', () => eng.redraws.length === 1, 2_000);
    eng.sleeps[0]?.wake();
    await drawing;
    expect(plain(await eng.draw(PLANNER, ['a1'], undefined))).toBe(ANSWERED);
    eng.clock.now = NOW + 4_000;
    await eng.draw(PLANNER, ['a1'], undefined);
    await until('the second answer redraws the rows', () => eng.redraws.length === 2, 2_000);
    const pfm = `${home}/.local/bin/pfm`;
    expect(eng.doorRuns).toEqual([door('a1=claude-opus-9'), [pfm, ...door('a1=claude-opus-9').slice(1)], [pfm, ...door('a1=claude-opus-9').slice(1)]]);
    expect(await eng.rows()).toEqual([]);
  });

  it('lays a row out with the agents the list still holds', async () => {
    const eng = engine();
    await eng.drawList(80);
    expect(plain(await eng.draw(UNSTARTED, ['a4'], 80))).toBe(' ▱▱▱▱▱▱▱▱   ?% │ general-purpose │ pending │ Σ … │ 💾– │ Wait for the build');
  });

  it('asks pfm for the agent whose row is drawn though the list does not name it yet', async () => {
    const eng = engine();
    await eng.draw(PLANNER, ['a2'], undefined);
    expect(eng.doorRuns).toEqual([door('a2', 'a1=claude-opus-9')]);
  });

  it('redraws the rows each second while an agent runs, and stops once no row is asked for', async () => {
    const eng = engine();
    await eng.drawList(80);
    expect(eng.timers.map((timer) => timer.ms)).toEqual([1_000]);
    eng.timers[0]!.fn();
    expect(eng.redraws).toEqual(['ui.render', 'ui.render']);
    // Only an ended agent is left: its row has no clock to count.
    await eng.draw({ ...CHILD, parentId: undefined }, ['a3'], 80);
    for (let ticks = 0; ticks < 15; ticks += 1) eng.timers[0]!.fn();
    expect(eng.redraws).toEqual(['ui.render', 'ui.render']);
    expect(eng.timers[0]!.cancelled).toBe(false);
    eng.timers[0]!.fn();
    expect(eng.timers[0]!.cancelled).toBe(true);
    await eng.draw(PLANNER, ['a1'], 80);
    expect(eng.timers.map((timer) => [timer.ms, timer.cancelled])).toEqual([[1_000, true], [1_000, false]]);
    await eng.end();
    expect(eng.timers[1]!.cancelled).toBe(true);
  });
});

describe('a row whose drawing threw', () => {
  it('draws the cause before the engine\'s own words, and logs it', async () => {
    const eng = engine();
    expect(await eng.caught(PLANNER, { kind: 'throw', message: 'boom' })).toBe(`${ESC}[31mprofessor ✗ throw: boom${ESC}[0m ${ESC}[2m│${ESC}[0m Reading lexer.go`);
    expect(await eng.caught(PLANNER, { kind: 'timeout' })).toBe(`${ESC}[31mprofessor ✗ timeout: the engine gave no cause${ESC}[0m ${ESC}[2m│${ESC}[0m Reading lexer.go`);
    expect(await eng.rows()).toEqual([
      { dir: LOGS, file: 'errors.jsonl', row: { plugin: 'professor', version: VERSION, level: 'error', event: 'hook-threw', msg: 'professor: drawing the row of agent a1 failed (throw: boom); the row shows the cause', where: 'hooks/professor.ts#ui.render', session: 'sess-1', detail: { kind: 'throw', error: 'boom', agentId: 'a1' } } },
      { dir: LOGS, file: 'errors.jsonl', row: { plugin: 'professor', version: VERSION, level: 'error', event: 'hook-threw', msg: 'professor: drawing the row of agent a1 failed (timeout: the engine gave no cause); the row shows the cause', where: 'hooks/professor.ts#ui.render', session: 'sess-1', detail: { kind: 'timeout', agentId: 'a1' } } },
    ]);
    expect(eng.screen).toEqual([
      'professor: drawing the row of agent a1 failed (throw: boom); the row shows the cause',
      'professor: drawing the row of agent a1 failed (timeout: the engine gave no cause); the row shows the cause',
    ]);
  });
});

describe('hooks of every feature failing for one cause', () => {
  const runaway = (plugin: string) => ({ kind: 'throw', message: `${plugin} ignored its signal 2 times in a row: a runaway plugin in the hooks worker` });
  const ended = (plugin: string) => `professor: Claude Code ended its hooks worker because ${plugin} ignored its abort signal 2 times in a row; every professor hook in flight failed, each written to errors.jsonl`;
  // The rows, the menu, the shared sub-agent start, the rules' attachment and tool visibility's call, each failing at once.
  const failAll = async (eng: ReturnType<typeof engine>, cause: { kind: string; message?: string }) => {
    for (const id of ['a1', 'a2', 'a3']) await eng.caughtAt(ROW, { component: 'AgentRow', props: { ...PLANNER, id, rowIds: [id], isHidden: false } }, cause);
    await eng.caughtAt('ui.render {"component":"Pane","requestId":"pfm-menu"}', { props: {} }, cause);
    await eng.caughtAt('classic.SubagentStart', { agent_id: 'a4', agent_type: 'planner' }, cause);
    await eng.caughtAt('prompt.attachment {"type":"nested_memory"}', { type: 'nested_memory', text: 'Contents of x:\n\nBody.', agentId: 'a1' }, cause);
    await eng.caughtAt('tool.call', { tool: 'Bash', agentId: 'a2' }, cause);
  };

  it('shows one line and one count line for another plugin\'s runaway, logs each failure as no fault of its own, and warns once', async () => {
    const eng = engine();
    await failAll(eng, runaway('some-plugin'));
    const fixed = `${ended('some-plugin')}; fix: update some-plugin, or disable it with /plugin until it is fixed`;
    expect(eng.screen).toEqual([fixed]);
    for (const timer of eng.afters.splice(0)) timer.fn();
    expect(eng.screen).toEqual([fixed, 'professor: 6 more failures of the same cause within 30 s, each written to errors.jsonl (some-plugin ran away in the hooks worker)']);
    const rows = await eng.rows();
    // Tool visibility writes through its own queue step, so the order across features is the writers', not the failures'.
    expect(rows.filter((r) => r.file === 'errors.jsonl').map((r) => [r.row.event, r.row.where]).sort()).toEqual([
      ['hook-cut-by-runaway', 'hooks/menu.ts#ui.render'],
      ['hook-cut-by-runaway', 'hooks/professor.ts#ui.render'],
      ['hook-cut-by-runaway', 'hooks/professor.ts#ui.render'],
      ['hook-cut-by-runaway', 'hooks/professor.ts#ui.render'],
      ['hook-cut-by-runaway', 'hooks/rules.ts#classic.SubagentStart'],
      ['hook-cut-by-runaway', 'hooks/rules.ts#prompt.attachment'],
      ['hook-cut-by-runaway', 'hooks/visibility.ts#tool.call'],
    ]);
    expect(rows.filter((r) => r.row.event === 'hooks-worker-ended').map((r) => [r.file, r.row.msg])).toEqual([['warnings.jsonl', fixed]]);
  });

  it('shows one line and one count line for its own runaway, each failure a hook-threw row', async () => {
    const eng = engine();
    await failAll(eng, runaway('professor'));
    for (const timer of eng.afters.splice(0)) timer.fn();
    expect(eng.screen).toEqual([ended('professor'), 'professor: 6 more failures of the same cause within 30 s, each written to errors.jsonl (professor ran away in the hooks worker)']);
    const rows = await eng.rows();
    expect(rows.filter((r) => r.file === 'errors.jsonl').map((r) => r.row.event).sort()).toEqual(['hook-threw', 'hook-threw', 'hook-threw', 'hook-threw', 'hook-threw', 'hook-threw', 'menu-draw-failed']);
    expect(rows.filter((r) => r.row.event === 'hooks-worker-ended')).toEqual([]);
  });
});

describe('a feature this build refuses', () => {
  const info = (event: string, msg: string, error: string) => ({ dir: LOGS, file: 'info.jsonl', row: { plugin: 'professor', version: VERSION, level: 'info', event, msg, where: 'hooks/professor.ts#register', session: 'sess-1', detail: { error } } });
  it.each([
    ['tool.call', info('visibility-refused', "professor: this Claude Code build refused tool visibility's hooks (on(tool.call) is not available in this build); every tool, skill and agent stays visible to every loop", 'on(tool.call) is not available in this build')],
    ['prompt.context', info('rules-refused', "professor: this Claude Code build refused the visible-to rules' hooks (on(prompt.context) is not available in this build); rules reach loops as Claude Code loads them", 'on(prompt.context) is not available in this build')],
  ])('keeps the other features when %s is refused, and logs the refused one at the session start', async (event, row) => {
    const eng = engine(() => ok(ANSWER), '/u', false, { refuse: (name) => name === event });
    await eng.start();
    expect(await eng.drawList(80)).toEqual([
      '1/3 ▰▱▱▱▱▱▱▱    17%│planner│running 12m04s│2 err│⟲1│Map the parser › Reading le…',
      '    ▰▰▰▰▰▰▰▱    86%│door·flight…│running 1m01s│idle 3m20s│Build the d… › Runnin…',
      '    ▰▱▱▱▱▱▱▱   5%│Explore│done│pfm ✗ open agent-a3.jsonl: pe…│Find the callers',
      '    ▱▱▱▱▱▱▱▱     ?%│general-pur…│pending│Wait for the build',
    ]);
    expect((await eng.rows()).filter((written) => written.row.where === 'hooks/professor.ts#register')).toEqual([row]);
  });

  it('logs no refusal when every feature registers', async () => {
    const eng = engine();
    await eng.start();
    expect(eng.filters.filter(([name]) => name === 'tool.call' || name === 'prompt.context')).toEqual([['tool.call', undefined], ['prompt.context', undefined]]);
    expect((await eng.rows()).filter((written) => written.row.where === 'hooks/professor.ts#register')).toEqual([]);
  });
});

describe('the session end', () => {
  it('stops waiting for a log write the engine aborts', async () => {
    const eng = engine(() => ok(ANSWER), '/u', false, { logHangs: true });
    await eng.caught(PLANNER, { kind: 'throw', message: 'boom' });
    const stop = new AbortController();
    const ended = eng.end(stop.signal);
    stop.abort();
    await expect(ended).resolves.toBeUndefined();
  });
});

describe('a stopping sub-agent', () => {
  const PATH = '/c/projects/w-proj/sess/subagents/agent-a2.jsonl';
  const line = (toolUseResult: Record<string, unknown>) => JSON.stringify({ type: 'user', toolUseResult });
  const TRANSCRIPT_A2 = [line({ stdout: '', backgroundTaskId: 'b-find', timedOutAfterMs: 175_000 }), line({ taskId: 'm-watch', timeoutMs: 0, persistent: true })].join('\n');
  const TASKS = [
    { id: 'b-find', type: 'shell', status: 'running', description: 'Find the logs', command: 'find / -name x' },
    { id: 'm-watch', type: 'monitor', status: 'running', description: 'Watch CI' },
    { id: 'b-main', type: 'shell', status: 'running', description: "The main chat's build", command: 'make' },
    { id: 'a9', type: 'subagent', status: 'running', description: 'A sibling' },
  ];
  const stop = { agent_id: 'a2', agent_type: 'flights:foreman', agent_transcript_path: PATH, background_tasks: TASKS };

  it('stops each command the sub-agent started and leaves every other task running, then passes the event on whole', async () => {
    const eng = engine(undefined, undefined, undefined, { files: { [PATH]: TRANSCRIPT_A2 } });
    expect(await eng.subagentStop(stop)).toBe(stop);
    // Each stop is the sub-agent's own call: one the main conversation made would wake it with a task notification.
    expect(eng.agentCalls).toEqual([{ tool: 'TaskStop', input: { task_id: 'b-find' }, agentId: 'a2' }, { tool: 'TaskStop', input: { task_id: 'm-watch' }, agentId: 'a2' }]);
    expect((await eng.rows()).filter((row) => row.file === 'info.jsonl').map((row) => [row.row.event, row.row.msg])).toEqual([
      ['command-stopped', 'professor: stopped background shell b-find of agent a2 (flights:foreman) as it stopped'],
      ['command-stopped', 'professor: stopped background monitor m-watch of agent a2 (flights:foreman) as it stopped'],
    ]);
  });

  it('reads no transcript and stops nothing when no command is in flight', async () => {
    const eng = engine();
    const bare = { ...stop, agent_transcript_path: '/nowhere.jsonl', background_tasks: [TASKS[3]] };
    expect(await eng.subagentStop(bare)).toBe(bare);
    expect(eng.agentCalls).toEqual([]);
    expect(await eng.rows()).toEqual([]);
  });

  it('says on screen and in the error log when a stop is refused or the transcript cannot be read, the event passing on', async () => {
    const denied = engine(undefined, undefined, undefined, { files: { [PATH]: line({ backgroundTaskId: 'b-find' }) }, stopDeny: 'TaskStop is denied' });
    expect(await denied.subagentStop(stop)).toBe(stop);
    expect(denied.screen).toEqual(['professor: stopping background shell b-find of agent a2 (flights:foreman) was refused (TaskStop is denied); it keeps the sub-agent open until it ends']);
    const unread = engine();
    expect(await unread.subagentStop(stop)).toBe(stop);
    expect(unread.agentCalls).toEqual([]);
    expect(unread.screen).toEqual([`professor: reading the transcript of agent a2 (flights:foreman) failed ($.fs.read(${PATH}) failed: ENOENT); its background commands keep running`]);
  });
});
