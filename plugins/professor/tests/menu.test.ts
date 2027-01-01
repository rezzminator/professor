import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { VERSION } from '../plugins/professor/src/version.ts';
import MenuSurface from '../plugins/professor/hooks/menu-surface.ts';
import { register } from '../plugins/professor/hooks/professor.ts';
import type { MenuChat } from '../plugins/professor/src/door.ts';
import type { MenuView } from '../plugins/professor/src/menu-keys.ts';
import type { MenuProps } from '../plugins/professor/src/menu-props.ts';
import { HERE, HIDDEN, MENU_ANSWER, MENU_AT, PLAIN, uid } from './menu-scene.ts';

// The chat menu's round trip: the hooks the module registers driven the way Claude Code drives them, pfm answered by
// the test, and the drawing thread's module driven through a stand-in surface.
type Hook = (...args: any[]) => any;
type Run = { exitCode: number; stdout: string; stderr: string };
type Node = { type: string; props: Record<string, any> };

const ok = (stdout: string): Run => ({ exitCode: 0, stdout, stderr: '' });
const answer = (rows: MenuChat[] = MENU_ANSWER.rows, contract = 1): Run => ok(`${JSON.stringify({ ...MENU_ANSWER, contract, rows })}\n`);
const refused = (line: string): Run => ({ exitCode: 1, stdout: '', stderr: `${line}\n` });
const LIST = ['pfm', 'ls', '--menu'];
const PANE = 'ui.render {"component":"Pane","requestId":"pfm-menu"}';
const KEY = 'ui.key {"component":"Prompt","key":"return"}';
const LOGS = '/u/.local/state/professor/logs';

/** Polls `met`, each turn after pending callbacks. */
async function until(what: string, met: () => boolean): Promise<void> {
  for (let turn = 0; turn < 500; turn += 1) {
    if (met()) return;
    await new Promise((resolve) => setImmediate(resolve));
  }
  throw new Error(`never happened: ${what}`);
}

function engine(pfm: (argv: string[]) => Promise<Run> | Run, { id = HERE, store = new Map<string, unknown>(), surfaces = ['terminal'], placed = { isPlaced: true } as Record<string, unknown>, refuse = '' } = {}) {
  const hooks = new Map<string, Hook>();
  const catches = new Map<string, Hook>();
  const runs: Array<{ argv: string[]; timeoutMs: number | undefined }> = [];
  const logRuns: string[][] = [];
  const opened: unknown[] = [];
  const closed: unknown[] = [];
  const redraws: string[] = [];
  const screen: string[] = [];
  const registered: unknown[] = [];
  const filled: unknown[] = [];
  const prompt = { draft: '' as string | Error, reads: 0, wait: new AbortController(), late: false };
  const el = (type: string) => (props: Record<string, unknown>): Node => ({ type, props });
  const env = new Map([['HOME', '/u']]);
  // The menu's fixture can refuse its own store key without breaking keep-warm's session snapshots.
  const sessions = new Map<string, unknown>();
  const storeFor = (key: string) => key.startsWith('session:') ? sessions : store;
  const $ = {
    clock: {
      now: async () => MENU_AT,
      sleep: (_ms: number, { signal }: { signal?: AbortSignal } = {}) => {
        const { promise, reject } = Promise.withResolvers<never>();
        if (signal?.aborted) reject(signal.reason);
        else signal?.addEventListener('abort', () => reject(signal.reason), { once: true });
        return promise;
      },
    },
    env: {
      get: async (name: string) => env.get(name),
      set: async (name: string, value: string | undefined) => { if (value === undefined) env.delete(name); else env.set(name, value); },
    },
    plugin: { root: '/plugin/professor' },
    tool: { register: async ({ name }: { name: string }) => ({ tool: `mcp__professor__${name}` }) },
    agent: { list: async () => [] },
    session: { id: async () => id, surfaces: async () => surfaces },
    process: {
      run: async (argv: string[], options?: { timeoutMs?: number }) => {
        if (argv[0] === 'pfm' || argv[0]!.endsWith('/pfm')) { runs.push({ argv, timeoutMs: options?.timeoutMs }); return pfm(argv); }
        if (argv[3] === 'plugin-log') logRuns.push(argv);
        return ok('');
      },
    },
    // The marketplace auto-update's stamp is there: a session start adds no row of its own.
    fs: { exists: async () => true, stat: async (path: string) => { throw new Error(`$.fs.stat(${path}) failed: ENOENT`); }, read: async (path: string) => { throw new Error(`$.fs.read(${path}) failed: ENOENT`); } },
    command: {
      register: async (spec: { name: string }) => {
        registered.push(spec);
        if (spec.name === 'chats' && refuse !== '') throw new Error(refuse);
        return { command: spec.name, dispose: async () => {} };
      },
    },
    prompt: {
      read: async () => {
        prompt.reads += 1;
        // A read that outlasts the key's wait: the engine has let the key go on, so the hook's signal aborts.
        if (prompt.late) prompt.wait.abort();
        if (prompt.draft instanceof Error) throw prompt.draft;
        return { text: prompt.draft, cursor: prompt.draft.length };
      },
      fill: async (args: unknown) => { filled.push(args); return { isFilled: true }; },
    },
    state: { get: async ({ plugin }: { plugin: string }) => ({ value: plugin === 'engine' ? [] : undefined, version: 1 }), set: async () => ({ isSet: true, version: 2 }) },
    store: {
      get: async (key: string) => storeFor(key).get(key),
      set: async (key: string, value: unknown) => { storeFor(key).set(key, JSON.parse(JSON.stringify(value))); return { isSet: true, version: 1 }; },
      keys: async () => [...sessions.keys(), ...store.keys?.() ?? []],
      delete: async (key: string) => { storeFor(key).delete(key); },
    },
    ui: {
      log: (text: string, options?: { to?: string }) => { if (options?.to !== 'debug') screen.push(text); },
      status: () => {},
      toast: (text: string) => { screen.push(text); },
      invalidate: (event: string) => { redraws.push(event); },
      open: async (args: unknown) => { opened.push(args); return placed; },
      close: async (args: unknown) => { closed.push(args); },
      resolve: () => ({ Box: el('Box'), Text: el('Text'), Client: el('Client') }),
    },
  };
  const on = (name: string, filterOrHook: unknown, maybeHook?: Hook) => {
    const key = maybeHook ? `${name} ${JSON.stringify(filterOrHook)}` : name;
    hooks.set(key, (maybeHook ?? filterOrHook) as Hook);
    return { catch: (handler: Hook) => { catches.set(key, handler); } };
  };
  register(on as never, {} as never);
  const pane = (placement = 'full', surface = 'terminal') => ({ surface, component: 'Pane', requestId: 'pfm-menu', props: { placement, bodyColumns: 149, isFocused: true, scroll: { offset: 0, bodyRows: 20 } }, viewport: { rows: 53, columns: 82 } });
  const eng = {
    runs, opened, closed, redraws, screen, store, registered, filled, prompt,
    /** Starts the session as the engine does. */
    start: () => hooks.get('session.start')!($, { source: 'startup' }, async () => ({})),
    /** Runs `/{name} {args}` as the engine does: the hook, and its catch when it throws. */
    command: async (args: string, origin: Record<string, unknown> = { kind: 'composer' }, name = 'pfm') => {
      const key = `command.run {"command":"${name}"}`;
      const e = { command: name, args, origin, presentation: { isFullscreen: true, columns: 149 } };
      const passed: unknown[] = [];
      const next = Object.assign(async (given: unknown) => { passed.push(given); return { text: `the /${name} command ran` }; }, { called: false });
      try { return { e, passed, result: await hooks.get(key)!($, e, next) }; } catch (error) {
        return { e, passed, result: await catches.get(key)!($, e, Object.assign(next, { called: passed.length > 0, error: { kind: 'throw', message: (error as Error).message } })) };
      }
    },
    /** Presses Enter at the prompt over `draft`, bound to `action`: the hook, and its catch when it throws. */
    enter: async (draft: string | Error, action: string | undefined = 'chat:submit', late = false) => {
      prompt.draft = draft;
      prompt.reads = 0;
      prompt.wait = new AbortController();
      prompt.late = late;
      const e = { surface: 'terminal', component: 'Prompt', requestId: 'site:prompt', key: 'return', action };
      const passed: unknown[] = [];
      const next = Object.assign(async (given: unknown) => { passed.push(given); return { passedOn: true }; }, { called: false, signal: prompt.wait.signal });
      try { return { e, passed, result: await hooks.get(KEY)!($, e, next) }; } catch (error) {
        return { e, passed, result: await catches.get(KEY)!($, e, Object.assign(next, { called: passed.length > 0, error: { kind: 'throw', message: (error as Error).message } })) };
      }
    },
    /** The pane's drawing at a seat. */
    draw: (placement = 'full', surface = 'terminal'): Promise<Node> => hooks.get(PANE)!($, pane(placement, surface), async () => ({})),
    /** The props the menu's Client is handed now. */
    props: async (): Promise<MenuProps> => (await eng.draw()).props.children[0].props.props,
    message: (data: unknown, requestId = 'pfm-menu') => hooks.get('ui.message')!($, { surface: 'terminal', component: 'Pane', requestId, element: 'menu-1', module: 'hooks/menu-surface.ts', data }, async () => ({ passedOn: true })),
    /** Closes the pane as the engine does: the `ui.close` hook, then the engine's own close. */
    close: (kind = 'person') => hooks.get('ui.close {"id":"pfm-menu"}')!($, { id: 'pfm-menu', origin: { kind } }, async () => undefined),
    scroll: (by: number, kind = 'person', requestId = 'pfm-menu') => hooks.get('ui.scroll')!($, { component: 'Pane', requestId, offset: 0, by, bodyRows: 52, contentRows: 52, origin: { kind } }, async () => ({ passedOn: true })),
    /** Settles the log the way session end does, then every row written, without its time. */
    rows: async () => {
      await hooks.get('session.end')!($, {}, async () => ({}));
      return logRuns.flatMap((argv) => {
        const out: Array<{ file: string; dir: string; row: Record<string, unknown> }> = [];
        for (let at = 10; at < argv.length; at += 2) {
          const { ts: _ts, ...row } = JSON.parse(argv[at + 1]!);
          // The other features' normal rows aren't menu rows; any unexpected errors still fail these assertions.
          if (String(row.where).startsWith('hooks/visibility.ts#')) continue;
          if (row.event === 'loaded' && row.where === 'hooks/keepwarm.ts#log' ||
              row.event === 'reseed-skipped' && row.where === 'hooks/keepwarm.ts#session.start') continue;
          out.push({ dir: argv[4]!, file: argv[at]!, row });
        }
        return out;
      });
    },
  };
  return eng;
}

/** The key of the row named `name` in `props`. */
const keyOf = (props: MenuProps, name: string) => props.rows.find((row) => row[4] === name)![0];
/** The menu opened over a fleet that answered. */
async function opened(pfm: (argv: string[]) => Promise<Run> | Run = () => answer(), options: Parameters<typeof engine>[1] = {}) {
  const eng = engine(pfm, options);
  expect((await eng.command('')).result).toEqual({});
  await until('the first list lands', () => eng.redraws.length === 1);
  return eng;
}

describe('the /pfm command', () => {
  it.each<[string, string, Record<string, unknown>, string[]]>([
    ['with arguments', 'ls --all', { kind: 'composer' }, ['terminal']],
    ['run by a plugin', '', { kind: 'plugin', name: 'other' }, ['terminal']],
    ['sent through the SDK', '', { kind: 'sdk' }, ['terminal']],
    ['sent over the bridge', '', { kind: 'bridge' }, ['terminal']],
    ['in a session no terminal draws', '', { kind: 'composer' }, ['desktop']],
  ])('passes /pfm %s on to its command untouched', async (_, args, origin, surfaces) => {
    const eng = engine(() => answer(), { surfaces });
    const { e, passed, result } = await eng.command(args, origin);
    expect([passed.length, passed[0] === e, result]).toEqual([1, true, { text: 'the /pfm command ran' }]);
    expect([eng.opened, eng.runs]).toEqual([[], []]);
  });

  it('passes /pfm on when the engine cannot seat the pane, or when the hook throws', async () => {
    const unseated = engine(() => answer(), { placed: { isPlaced: false, reason: 'no fullscreen seat here' } });
    const turned = await unseated.command('');
    expect([turned.passed[0] === turned.e, turned.result, unseated.runs]).toEqual([true, { text: 'the /pfm command ran' }, []]);
    // A throw inside the hook: the engine's store refuses, and the catch passes /pfm on.
    const failing = engine(() => answer(), { store: { get: () => { throw new Error('store is gone'); } } as never });
    const caught = await failing.command('');
    expect([caught.passed[0] === caught.e, caught.result, failing.opened]).toEqual([true, { text: 'the /pfm command ran' }, []]);
    expect(await failing.rows()).toEqual([
      { dir: LOGS, file: 'warnings.jsonl', row: { plugin: 'professor', version: VERSION, level: 'warning', event: 'menu-open-failed', msg: 'professor: opening the chat menu failed (throw: store is gone); /pfm ran its command', where: 'hooks/menu.ts#command.run', session: HERE, detail: { kind: 'throw', error: 'store is gone' } } },
    ]);
    expect(await unseated.rows()).toEqual([
      { dir: LOGS, file: 'info.jsonl', row: { plugin: 'professor', version: VERSION, level: 'info', event: 'menu-not-placed', msg: 'professor: the engine did not seat the chat menu (no fullscreen seat here); /pfm ran its command', where: 'hooks/menu.ts#command.run', session: HERE, detail: { reason: 'no fullscreen seat here' } } },
    ]);
  });

  it.each<[string, string, string]>([
    ['the person\'s bare /pfm', 'pfm', '  '],
    ['/chats, its arguments ignored', 'chats', 'ls --all'],
  ])('opens the full-window menu for %s, waits quietly on a first open, then draws pfm\'s answer', async (_, name, args) => {
    let land!: (run: Run) => void;
    const eng = engine(() => new Promise<Run>((resolve) => { land = resolve; }));
    await eng.start();
    const ran = await eng.command(args, { kind: 'composer' }, name);
    expect([ran.result, ran.passed]).toEqual([{}, []]);
    expect(eng.opened).toEqual([{ id: 'pfm-menu', title: 'chats', focus: true, closeOnEscape: true, placement: 'full' }]);
    const drawn = await eng.draw();
    expect([drawn.type, drawn.props.flexDirection, drawn.props.children[0].type]).toEqual(['Box', 'column', 'Client']);
    const { props, ...client } = drawn.props.children[0].props;
    expect(client).toEqual({ key: 'menu-1', module: './menu-surface.ts', height: 52, autoFocus: true });
    expect([props.wait, props.rows, props.failure, props.seat]).toEqual([true, [], '', 'full']);
    land(answer());
    await until('the answer redraws the menu', () => eng.redraws.length === 1);
    const after = await eng.props();
    expect([after.wait, after.at, after.counts, after.rows.map((row) => row[4])]).toEqual([false, MENU_AT, [8, 1, 1], [
      'Checkout retry design', 'Invoice export', 'Stock sync', 'Echo cancellation notes', 'Old pricing notes', 'new chat', 'Benchmark the importer', 'Echo server rewrite', '', 'new chat',
      'Nightly triage', 'Echo cancellation draft', 'Parser notes', 'Ensure cache holds order', 'Echo test session',
    ]]);
    expect([after.here, after.start]).toEqual([keyOf(after, 'Stock sync'), keyOf(after, 'Stock sync')]);
    expect(eng.runs).toEqual([{ argv: LIST, timeoutMs: 8_000 }]);
  });

  it('registers /chats once at session start to run at once, and turns Enter on a bare /pfm draft into it, one read before deciding, no fill once the key went on', async () => {
    const eng = engine(() => answer());
    const early = await eng.enter('/pfm');
    expect([early.passed[0] === early.e, early.result, eng.prompt.reads, eng.filled]).toEqual([true, { passedOn: true }, 0, []]);
    await eng.start();
    expect(eng.registered.filter((spec) => (spec as { name: string }).name === 'chats')).toEqual([
      { name: 'chats', description: 'Opens the chat menu at once, also while Claude works', immediate: true },
    ]);
    const rewritten = await eng.enter(' /pfm ');
    expect([rewritten.passed[0] === rewritten.e, rewritten.result, eng.prompt.reads, eng.filled]).toEqual([true, { passedOn: true }, 1, [{ text: '/chats', mode: 'replace' }]]);
    for (const [draft, action] of [['/pfm doctor', 'chat:submit'], ['/pfm', 'chat:newline']] as const) {
      const kept = await eng.enter(draft, action);
      expect([kept.passed[0] === kept.e, kept.result, eng.prompt.reads, eng.filled.length]).toEqual([true, { passedOn: true }, 1, 1]);
    }
    const thrown = await eng.enter(new Error('prompt is gone'));
    expect([thrown.passed[0] === thrown.e, thrown.result, eng.filled.length]).toEqual([true, { passedOn: true }, 1]);
    const late = await eng.enter('/pfm', 'chat:submit', true);
    expect([late.passed[0] === late.e, late.result, eng.prompt.reads, eng.filled.length]).toEqual([true, { passedOn: true }, 1, 1]);
    expect(await eng.rows()).toEqual([
      { dir: LOGS, file: 'warnings.jsonl', row: { plugin: 'professor', version: VERSION, level: 'warning', event: 'menu-key-failed', msg: 'professor: reading the draft at Enter failed (throw: prompt is gone); the key went on untouched', where: 'hooks/menu.ts#ui.key', session: HERE, detail: { kind: 'throw', error: 'prompt is gone' } } },
      { dir: LOGS, file: 'info.jsonl', row: { plugin: 'professor', version: VERSION, level: 'info', event: 'menu-key-late', msg: 'professor: reading the draft at Enter outlasted the key\'s wait; /pfm went on as typed', where: 'hooks/menu.ts#ui.key', session: HERE, detail: {} } },
    ]);
  });

  it('logs one row when /chats is refused at session start, leaves Enter untouched and passes the person\'s own /chats on', async () => {
    const eng = engine(() => answer(), { refuse: '"/chats" refused: it is the user\'s /chats' });
    await eng.start();
    const kept = await eng.enter('/pfm');
    expect([kept.passed[0] === kept.e, kept.result, eng.prompt.reads, eng.filled]).toEqual([true, { passedOn: true }, 0, []]);
    const own = await eng.command('', { kind: 'composer' }, 'chats');
    expect([own.passed[0] === own.e, own.result, eng.opened]).toEqual([true, { text: 'the /chats command ran' }, []]);
    expect(await eng.rows()).toEqual([
      { dir: LOGS, file: 'info.jsonl', row: { plugin: 'professor', version: VERSION, level: 'info', event: 'menu-command-refused', msg: 'professor: Claude Code refused the /chats command ("/chats" refused: it is the user\'s /chats); bare /pfm opens the chat menu once Claude is idle', where: 'hooks/menu.ts#session.start', session: HERE, detail: { error: '"/chats" refused: it is the user\'s /chats' } } },
    ]);
  });

  it.each<[string, Parameters<typeof engine>[1], string, Array<Record<string, unknown>>]>([
    ['in a session no terminal draws', { surfaces: ['desktop'] }, 'the chat menu opens only from the prompt of a chat drawn in a terminal', []],
    ['when the engine cannot seat the pane', { placed: { isPlaced: false, reason: 'no fullscreen seat here' } }, 'the chat menu could not open: no fullscreen seat here', [
      { dir: LOGS, file: 'info.jsonl', row: { plugin: 'professor', version: VERSION, level: 'info', event: 'menu-not-placed', msg: 'professor: the engine did not seat the chat menu (no fullscreen seat here); /chats said so', where: 'hooks/menu.ts#command.run', session: HERE, detail: { reason: 'no fullscreen seat here' } } },
    ]],
    ['when the hook throws', { store: { get: () => { throw new Error('store is gone'); } } as never }, 'the chat menu could not open: throw: store is gone', [
      { dir: LOGS, file: 'warnings.jsonl', row: { plugin: 'professor', version: VERSION, level: 'warning', event: 'menu-open-failed', msg: 'professor: opening the chat menu failed (throw: store is gone); /chats said so', where: 'hooks/menu.ts#command.run', session: HERE, detail: { kind: 'throw', error: 'store is gone' } } },
    ]],
  ])('answers /chats in one line %s, as no command stands beneath it', async (_, options, text, rows) => {
    const eng = engine(() => answer(), options);
    await eng.start();
    const ran = await eng.command('', { kind: 'composer' }, 'chats');
    expect([ran.result, ran.passed, eng.runs]).toEqual([{ text }, [], []]);
    expect(await eng.rows()).toEqual(rows);
  });

  it('paints a second open at once from the last answer, then asks pfm again', async () => {
    let calls = 0;
    const eng = await opened(() => (calls += 1) === 1 ? answer() : new Promise<Run>(() => {}));
    await eng.command('');
    const props = await eng.props();
    expect([props.open, props.wait, props.rows.length, eng.runs.length]).toEqual([2, false, 15, 2]);
    expect((await eng.draw()).props.children[0].props.key).toBe('menu-2');
  });

  it('keeps the last answer as the menu closes, and paints a session\'s first open from it at once, asking pfm as always', async () => {
    const eng = await opened();
    await eng.close();
    // The hidden chats a search may show, newest hidden first: none unnamed, unprompted or hidden before the window.
    const shown = [20, 21, 22, 23, 24, 35, 25, 36, 26, 27, 28, 37, 30, 31, 32].map((n) => HIDDEN.find((chat) => chat.id === uid(n)));
    expect(eng.store.get('menuAnswer')).toEqual({ contract: 1, at: MENU_AT, hiddenWindowDays: 7, rows: [...PLAIN, ...shown] });
    const next = engine(() => new Promise<Run>(() => {}), { id: uid(2), store: eng.store });
    expect((await next.command('')).result).toEqual({});
    const props = await next.props();
    expect([props.wait, props.listed, props.rows.length, props.counts, next.runs]).toEqual([false, 0, 15, [8, 1, 1], [{ argv: LIST, timeoutMs: 8_000 }]]);
  });

  it.each<[string, unknown, string[]]>([
    ['stored 10 minutes ago', { ...MENU_ANSWER, at: MENU_AT - 600_000 }, []],
    ['stored in another contract', { ...MENU_ANSWER, contract: 2 }, []],
    ['never stored', undefined, []],
    ['stored in the wrong shape', { ...MENU_ANSWER, rows: 'none' }, ['menu-stored-refused']],
  ])('waits quietly on a first open when the answer was %s, and keeps nothing when the menu closes before pfm answers', async (_, seed, logged) => {
    const store = new Map<string, unknown>(seed === undefined ? [] : [['menuAnswer', seed]]);
    const first = engine(() => new Promise<Run>(() => {}), { store });
    await first.command('');
    await first.close();
    const props = await first.props();
    expect([props.wait, props.rows, store.get('menuAnswer')]).toEqual([true, [], seed]);
    expect((await first.rows()).map((row) => row.row.event)).toEqual(logged);
  });

  it('draws one line in a surface that is not a terminal, and gives a seat that is not full the room\'s rows', async () => {
    const eng = await opened();
    expect(await eng.draw('full', 'desktop')).toEqual({ type: 'Text', props: { dimColor: true, children: 'the chat menu draws in the terminal' } });
    const docked = (await eng.draw('dock')).props.children[0].props;
    expect([docked.height, docked.props.seat]).toEqual([20, 'dock']);
  });
});

describe('the chat menu\'s failures', () => {
  const enoent = () => { throw new Error('professor: $.process.run(pfm) failed: ENOENT'); };
  it.each<[string, (argv: string[]) => Run, string, string]>([
    ['pfm missing', enoent, 'pfm is missing: not on PATH or at /u/.local/bin/pfm — /pfm:update installs it', 'warning'],
    ['pfm slower than its timeout', () => { throw new Error('professor: $.process.run(pfm) aborted: still running after 8000ms'); }, 'pfm gave no answer within 8 s', 'info'],
    ['an older contract', () => answer(MENU_ANSWER.rows, 0), 'pfm is older than this plugin — run /pfm:update', 'warning'],
    ['a newer contract', () => answer(MENU_ANSWER.rows, 2), 'pfm changed since this chat loaded the plugin — type /reload-plugins', 'warning'],
    ['a pfm without ls --menu', () => refused('flag provided but not defined: -menu'), 'pfm is older than this plugin — run /pfm:update', 'warning'],
    ['an answer of the wrong shape', () => answer([{ ...PLAIN[0]!, prompts: 'eight' as never }]), "pfm's answer is of the wrong shape: answer.rows[0].prompts is not a number", 'warning'],
    ['pfm\'s own refusal', () => refused('pfm ls: open store: permission denied'), 'pfm ls: open store: permission denied', 'warning'],
  ])('draws %s in the menu and logs it once', async (_, pfm, failure, level) => {
    const eng = engine(pfm);
    await eng.command('');
    await until('the failure redraws the menu', () => eng.redraws.length === 1);
    await eng.message({ open: 1, list: true, act: null });
    const props = await eng.props();
    expect([props.failure, props.wait, props.rows]).toEqual([failure, false, []]);
    expect(await eng.rows()).toEqual([
      { dir: LOGS, file: `${level === 'info' ? 'info' : 'warnings'}.jsonl`, row: { plugin: 'professor', version: VERSION, level, event: 'menu-list-failed', msg: `professor: the chat menu could not list the chats: ${failure}`, where: 'hooks/menu.ts#list', session: HERE, detail: { error: failure } } },
    ]);
    expect(eng.screen).toEqual([]);
  });
});

describe('the chat menu\'s actions', () => {
  it('switches to a chat, records the switch across sessions, and closes; the chat switched to, where the list does not hold it, starts on the way back', async () => {
    const eng = await opened((argv) => (argv[1] === 'chat' ? ok('switched to Invoice export\tfocused in its pane\n') : answer()));
    const key = keyOf(await eng.props(), 'Invoice export');
    const step = await eng.message({ open: 1, list: false, act: { n: 1, do: 'switch', key, engine: '' } });
    expect([step.props.busy, step.props.acked]).toEqual(['switching to Invoice export…', 0]);
    await until('the switch closes the menu', () => eng.closed.length === 1);
    expect([eng.closed, eng.runs.slice(1)]).toEqual([[{ id: 'pfm-menu' }], [{ argv: ['pfm', 'chat', 'switch', uid(2)], timeoutMs: 30_000 }]]);
    expect(eng.store.get('menuSwitches')).toEqual({ [uid(2)]: { from: HERE, at: MENU_AT } });
    const there = await opened(() => answer(MENU_ANSWER.rows.filter((chat) => chat.id !== uid(2))), { id: uid(2), store: eng.store });
    const props = await there.props();
    expect([props.here, props.start]).toEqual(['', keyOf(props, 'Stock sync')]);
  });

  it('keeps the menu open with pfm\'s line when the chat opened detached, and asks pfm again; a chat hidden from the menu comes back restored', async () => {
    let rows = MENU_ANSWER.rows;
    const eng = await opened((argv) => {
      if (argv[2] === 'kill') rows = rows.map((chat) => (chat.id === uid(6) ? { ...chat, kind: 'hidden' as const, hiddenAt: MENU_AT } : chat));
      // pfm unhides a chat it switches to.
      if (argv[2] === 'switch') { rows = MENU_ANSWER.rows; return ok('opened Benchmark the importer detached\tpfm chat attach 00000000\n'); }
      return argv[1] === 'chat' ? ok('') : answer(rows);
    });
    const key = keyOf(await eng.props(), 'Benchmark the importer');
    await eng.message({ open: 1, list: false, act: { n: 1, do: 'hide', key, engine: '' } });
    await until('the hide redraws the menu', () => eng.redraws.length === 2);
    expect((await eng.props()).rows.filter((row) => row[0] === key).map((row) => row[1])).toEqual(['x']);
    await eng.message({ open: 1, list: false, act: { n: 2, do: 'switch', key, engine: '' } });
    await until('the outcome redraws the menu', () => eng.redraws.length === 3);
    const props = await eng.props();
    expect([props.outcome, props.busy, props.acked, eng.closed, eng.store.size]).toEqual([{ at: MENU_AT, text: 'opened Benchmark the importer detached · pfm chat attach 00000000', bad: false }, '', 2, [], 0]);
    expect([props.counts, props.rows.filter((row) => row[0] === key).map((row) => row[1])]).toEqual([[8, 1, 1], ['r']]);
    expect(eng.runs.map((run) => run.argv)).toEqual([LIST, ['pfm', 'chat', 'kill', uid(6)], LIST, ['pfm', 'chat', 'switch', uid(6)], LIST]);
  });

  it('draws a refused action in pfm\'s words, logs it once, and takes a re-sent action once', async () => {
    const eng = await opened((argv) => (argv[1] === 'chat' ? refused(`pfm chat switch: no chat matches ${uid(6)}`) : answer()));
    const key = keyOf(await eng.props(), 'Benchmark the importer');
    await eng.message({ open: 1, list: false, act: { n: 1, do: 'switch', key, engine: '' } });
    await eng.message({ open: 1, list: true, act: { n: 1, do: 'switch', key, engine: '' } });
    await until('the outcome redraws the menu', () => eng.redraws.length === 2);
    await eng.message({ open: 1, list: false, act: { n: 2, do: 'switch', key, engine: '' } });
    await until('the second outcome redraws the menu', () => eng.redraws.length === 3);
    expect((await eng.props()).outcome).toEqual({ at: MENU_AT, text: `pfm chat switch: no chat matches ${uid(6)}`, bad: true });
    expect(eng.runs.filter((run) => run.argv[1] === 'chat').length).toBe(2);
    expect(await eng.rows()).toEqual([
      { dir: LOGS, file: 'warnings.jsonl', row: { plugin: 'professor', version: VERSION, level: 'warning', event: 'menu-action-failed', msg: `professor: the chat menu's switch failed: pfm chat switch: no chat matches ${uid(6)}`, where: 'hooks/menu.ts#run', session: HERE, detail: { error: `pfm chat switch: no chat matches ${uid(6)}`, action: 'switch' } } },
    ]);
  });

  it('keeps a chat hidden from the menu on screen as hidden in its place until the menu closes, out of the header\'s count, and restores it', async () => {
    // The project's new-chat rows come before the chat in pfm's order: its row stays below them.
    const fleet = [...PLAIN.slice(0, 4), ...PLAIN.slice(5, 8), PLAIN[4]!, ...PLAIN.slice(8), ...HIDDEN];
    let rows = fleet;
    let end!: () => void;
    const eng = await opened((argv) => {
      if (argv[2] === 'kill') {
        return new Promise<Run>((resolve) => {
          end = () => { rows = rows.map((chat) => (chat.id === uid(5) ? { ...chat, kind: 'hidden' as const, hiddenAt: MENU_AT } : chat)); resolve(ok('')); };
        });
      }
      if (argv[2] === 'unkill') rows = fleet;
      return argv[1] === 'chat' ? ok('') : answer(rows);
    });
    const shop = (props: MenuProps) => [props.counts, props.rows.slice(3, 6).map((row) => [row[1], row[4]])];
    const key = keyOf(await eng.props(), 'Old pricing notes');
    expect(shop(await eng.props())).toEqual([[8, 1, 1], [['i', 'Echo cancellation notes'], ['n', 'new chat'], ['r', 'Old pricing notes']]]);
    await eng.message({ open: 1, list: false, act: { n: 1, do: 'hide', key, engine: '' } });
    await until('pfm ends the chat', () => eng.runs.length === 2);
    // A refresh lands while pfm still lists the chat as it stood: its row is drawn hidden, and so counted out.
    const during = (await eng.message({ open: 1, list: true, act: { n: 1, do: 'hide', key, engine: '' } })).props as MenuProps;
    expect(shop(during)).toEqual([[7, 1, 1], [['i', 'Echo cancellation notes'], ['n', 'new chat'], ['x', 'Old pricing notes']]]);
    end();
    await until('the hide redraws the menu', () => eng.redraws.length === 2);
    const hidden = await eng.props();
    expect([hidden.outcome?.text, ...shop(hidden)]).toEqual(['hid Old pricing notes', [7, 1, 1], [['i', 'Echo cancellation notes'], ['n', 'new chat'], ['x', 'Old pricing notes']]]);
    await eng.message({ open: 1, list: false, act: { n: 2, do: 'restore', key, engine: '' } });
    await until('the restore redraws the menu', () => eng.redraws.length === 3);
    const restored = await eng.props();
    expect([restored.outcome?.text, ...shop(restored)]).toEqual(['restored Old pricing notes', [8, 1, 1], [['i', 'Echo cancellation notes'], ['n', 'new chat'], ['r', 'Old pricing notes']]]);
    expect(eng.runs.map((run) => run.argv.slice(1).join(' '))).toEqual(['ls --menu', `chat kill ${uid(5)}`, 'ls --menu', 'ls --menu', `chat unkill ${uid(5)}`, 'ls --menu']);
    await eng.message({ open: 1, list: false, act: { n: 3, do: 'hide', key, engine: '' } });
    await until('pfm ends the chat again', () => eng.runs.length === 7);
    end();
    await until('the second hide redraws the menu', () => eng.redraws.length === 4);
    await eng.command('');
    // Reopened, the chat is one of the hidden chats a search finds.
    expect((await eng.props()).rows.filter((row) => row[4] === 'Old pricing notes').map((row) => row[1])).toEqual(['h']);
  });

  it('keeps the row of a chat being hidden while pfm ends it, and lets it go as ended once pfm lists it nowhere', async () => {
    let rows = MENU_ANSWER.rows;
    let end!: (run: Run) => void;
    const eng = await opened((argv) => {
      if (argv[2] !== 'kill') return answer(rows);
      rows = rows.filter((chat) => chat.id !== uid(1));
      return new Promise<Run>((resolve) => { end = resolve; });
    });
    const key = keyOf(await eng.props(), 'Checkout retry design');
    await eng.message({ open: 1, list: false, act: { n: 1, do: 'hide', key, engine: '' } });
    // A refresh lands while pfm still ends the chat and lists it nowhere: its row stays, hidden, where it stood.
    const during = (await eng.message({ open: 1, list: true, act: { n: 1, do: 'hide', key, engine: '' } })).props as MenuProps;
    expect([during.busy, during.rows.slice(0, 2).map((row) => [row[1], row[4]])]).toEqual(['hiding Checkout retry design…', [['x', 'Checkout retry design'], ['b', 'Invoice export']]]);
    end(ok(''));
    await until('the hide redraws the menu', () => eng.redraws.length === 2);
    const after = await eng.props();
    expect([after.outcome?.text, after.rows.slice(0, 2).map((row) => [row[1], row[4]])]).toEqual(['ended Checkout retry design', [['b', 'Invoice export'], ['i', 'Stock sync']]]);
  });

  it('starts a new chat in its project with the engine picked and switches to it, recording no switch', async () => {
    const eng = await opened((argv) => (argv[1] === 'chat' ? ok('switched to New Codex chat\tfocused\n') : answer()));
    const key = (await eng.props()).rows.find((row) => row[1] === 'n')![0];
    expect((await eng.message({ open: 1, list: false, act: { n: 1, do: 'new', key, engine: 'x' } })).props.busy).toBe('starting a new codex chat in shop…');
    await until('the switch closes the menu', () => eng.closed.length === 1);
    expect([eng.runs[1], eng.store.size]).toEqual([{ argv: ['pfm', 'chat', 'new', '--engine', 'cx', '--cwd', '/srv/shop', '--switch'], timeoutMs: 30_000 }, 0]);
  });

  it('closes on the calling chat\'s own row, ignores another opening\'s posts and another pane\'s messages', async () => {
    const eng = await opened();
    const key = (await eng.props()).here;
    expect(await eng.message({ open: 0, list: true, act: { n: 1, do: 'close', key, engine: '' } })).toEqual({});
    expect(await eng.message({ open: 1, list: true, act: null }, 'another-pane')).toEqual({ passedOn: true });
    expect(await eng.message({ open: 1, list: false, act: { n: 1, do: 'close', key, engine: '' } })).toEqual({ props: expect.objectContaining({ acked: 1 }) });
    expect([eng.closed, eng.runs.length]).toEqual([[{ id: 'pfm-menu' }], 1]);
    const gone = await eng.message({ open: 1, list: false, act: { n: 2, do: 'switch', key: 'zz', engine: '' } });
    expect([gone.props.outcome, gone.props.acked, eng.runs.length]).toEqual([{ at: MENU_AT, text: 'that chat left the list', bad: true }, 2, 1]);
  });

  it('counts the person\'s wheel turns into the props and redraws, and leaves a plugin\'s scroll and another pane\'s alone', async () => {
    const eng = await opened();
    expect([await eng.scroll(2), await eng.scroll(-1), await eng.scroll(5, 'plugin'), await eng.scroll(1, 'person', 'another-pane')]).toEqual([{}, {}, {}, { passedOn: true }]);
    expect([(await eng.props()).wheel, eng.redraws.length]).toEqual([1, 3]);
  });
});

describe('the chat menu\'s drawing thread', () => {
  // The drawing thread reads the time from Date: held at the moment pfm read the fleet.
  beforeEach(() => { vi.useFakeTimers({ toFake: ['Date'] }); vi.setSystemTime(MENU_AT); });
  afterEach(() => { vi.useRealTimers(); });
  type Surface = ReturnType<typeof fakeSurface>;
  function fakeSurface(reduced = false) {
    const timers: Array<{ ms: number; fn: () => void }> = [];
    const posts: unknown[] = [];
    const surface = {
      state: undefined as MenuView | undefined,
      setState: (next: MenuView) => { surface.state = next; },
      columns: 80, rows: 24, isMotionReduced: reduced, isWindowFocused: true, beneath: [],
      every: (ms: number, fn: () => void) => { timers.push({ ms, fn }); return () => {}; },
      key: (() => {}) as (event: { key: string; ctrl?: true }) => void,
      pointer: (() => {}) as (event: { type: string; x: number; y: number; button?: string }) => void,
      onKey: (fn: (event: { key: string; ctrl?: true }) => void) => { surface.key = fn; return () => {}; },
      onPointer: (fn: (event: { type: string; x: number; y: number; button?: string }) => void) => { surface.pointer = fn; return () => {}; },
      post: (data: unknown) => { posts.push(data); },
      elements: { Box: (props: Record<string, unknown>) => ({ type: 'Box', props }), Text: (props: Record<string, unknown>) => ({ type: 'Text', props }) },
    };
    return Object.assign(surface, { timers, posts });
  }
  const draw = (props: MenuProps, surface: Surface) => MenuSurface(props, surface as never) as unknown as Node;
  async function fleet(): Promise<MenuProps> { return (await opened()).props(); }
  const text = (node: Node): string => {
    const kids = ([] as unknown[]).concat(node.props.children ?? []);
    return kids.map((kid) => (typeof kid === 'string' ? kid : text(kid as Node))).join('');
  };

  it('starts the view, its two timers and a first ask on the first drawing, and draws the window\'s rows', async () => {
    const props = await fleet();
    const surface = fakeSurface();
    const tree = draw(props, surface);
    expect([surface.timers.map((timer) => timer.ms), surface.posts, surface.state?.sel]).toEqual([[100, 4_000], [{ open: 1, list: true, act: null }], '']);
    const lines = (tree.props.children as Node[]).map((node) => (node.type === 'Box' ? `(${node.props.height} blank)` : text(node).trimEnd()));
    expect(lines.slice(0, 5)).toEqual([
      ` ⌕ type to search${' '.repeat(23)}8 chats · 1 working · 1 waiting for you`, '(1 blank)',
      ` ❯ ● Stock sync${' '.repeat(34)}shop  here${' '.repeat(12)}29p   4m`, ' waiting for you', '   ◆ Invoice export                              shop        codex      3p   2m',
    ]);
    draw(props, surface);
    expect(surface.timers.length).toBe(2);
  });

  it('moves on keys, posts the action on return, and re-sends it with each refresh until it is acknowledged', async () => {
    const props = await fleet();
    const surface = fakeSurface();
    draw(props, surface);
    surface.key({ key: 'down' });
    expect(surface.state?.sel).toBe(keyOf(props, 'Invoice export'));
    surface.key({ key: 'return' });
    const act = { n: 1, do: 'switch', key: keyOf(props, 'Invoice export'), engine: '' };
    expect(surface.posts.slice(1)).toEqual([{ open: 1, list: false, act }]);
    surface.timers[1]!.fn();
    draw({ ...props, acked: 1 }, surface);
    surface.timers[1]!.fn();
    expect(surface.posts.slice(2)).toEqual([{ open: 1, list: true, act }, { open: 1, list: true, act: null }]);
  });

  it('asks pfm each refresh tick while the menu is used, eases off after 30 s without input, pauses at 5 minutes, and a key asks at once', async () => {
    const props = await fleet();
    const surface = fakeSurface();
    draw(props, surface);
    const tick = (ms: number) => { vi.setSystemTime(MENU_AT + ms); surface.timers[1]!.fn(); return surface.posts.length; };
    expect([tick(4_000), tick(29_999), tick(34_000), tick(49_998), tick(49_999), tick(300_000), tick(320_000)]).toEqual([2, 3, 3, 3, 4, 4, 4]);
    const paused = draw(props, surface);
    expect((paused.props.children as Node[]).map((node) => (node.type === 'Box' ? '' : text(node).trimEnd())).at(-2)).toBe(' paused · any key refreshes');
    surface.key({ key: 'down' });
    expect([surface.posts.length, surface.posts.at(-1), surface.state?.paused]).toEqual([5, { open: 1, list: true, act: null }, false]);
  });

  it('moves the spinner each tick while a chat works, and holds it still when the person asked for less motion', async () => {
    const props = await fleet();
    const moving = fakeSurface();
    const still = fakeSurface(true);
    draw(props, moving);
    draw(props, still);
    moving.timers[0]!.fn();
    still.timers[0]!.fn();
    expect([moving.state?.frame, still.state?.frame]).toEqual([1, 0]);
  });

  it('moves the selection with the wheel\'s turns and on a click, and acts on a click on the selected row', async () => {
    const props = await fleet();
    const surface = fakeSurface();
    draw(props, surface);
    draw({ ...props, wheel: 2 }, surface);
    expect([surface.state?.sel, surface.state?.wheel]).toEqual([keyOf(props, 'Checkout retry design'), 2]);
    surface.pointer({ type: 'down', x: 10, y: 4, button: 'left' });
    expect(surface.state?.sel).toBe(keyOf(props, 'Invoice export'));
    surface.pointer({ type: 'down', x: 10, y: 4, button: 'left' });
    expect(surface.posts.slice(1)).toEqual([{ open: 1, list: false, act: { n: 1, do: 'switch', key: keyOf(props, 'Invoice export'), engine: '' } }]);
  });
});
