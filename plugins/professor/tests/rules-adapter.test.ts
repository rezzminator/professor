import { describe, expect, it, vi } from 'vitest';
import { register } from '../plugins/professor/hooks/professor.ts';
import { MARKER } from '../plugins/professor/src/rules-delivery.ts';

// A stand-in engine: a file system of rule files (links resolved by prefix),
// the session's agents, and the hooks the module registers, driven the way
// Claude Code drives them.
type Hook = (...args: any[]) => any;
type Options = { latency?: number; unreadable?: string[]; env?: Record<string, string>; root?: string; links?: Record<string, string>; agents?: Array<{ id: string; type: string }>; unlistable?: string; rootError?: string; listError?: string; envErrors?: Record<string, number>; engine?: 'names' | 'silent' | 'unreadable'; hold?: Partial<Record<'list' | 'agents' | 'version' | 'run', Promise<void>>> };

const HOME = '/u';
const ROOT = '/w/proj';
const RULES = `${ROOT}/.claude/rules`;
const rule = (frontmatter: string, body: string) => `---\n${frontmatter}\n---\n${body}\n`;

const FILES: Record<string, string> = {
  '/store/rules/user-main.md': rule('visible-to: {include: [main]}', 'USER-MAIN'),
  '/w/.claude/rules/parent.md': rule('visible-to: {include: [planner]}', 'PARENT-AGENT'),
  [`${RULES}/main.md`]: rule('visible-to: {include: [main]}', 'MAIN-ONLY'),
  [`${RULES}/agent.md`]: rule('visible-to:\n  include: [planner]', 'AGENT-ONLY'),
  [`${RULES}/all.md`]: 'EVERYONE\n',
  [`${RULES}/bad.md`]: rule('visible-to:\n  only: [main]', 'BAD-FRONTMATTER'),
  [`${RULES}/scoped.md`]: rule('paths: src/**\nvisible-to: {include: [main]}', 'SCOPED-MAIN'),
  [`${RULES}/sub/nested.md`]: rule('visible-to: {exclude: [planner]}', 'NOT-PLANNER'),
  [`${ROOT}/pkg/.claude/rules/deep.md`]: rule('visible-to: {include: [planner]}', 'DEEP-PLANNER'),
  [`${ROOT}/CLAUDE.md`]: 'Project.\n',
};
const LINKS = { '/u/.claude/rules/user-main.md': '/store/rules/user-main.md' };
// What the engine puts in the shared context: every rule without paths, by real path, and CLAUDE.md.
const SHARED = [`${ROOT}/CLAUDE.md`, '/store/rules/user-main.md', '/w/.claude/rules/parent.md', `${RULES}/agent.md`, `${RULES}/all.md`, `${RULES}/bad.md`, `${RULES}/main.md`, `${RULES}/sub/nested.md`];
const CONVERSATION = [{ role: 'user', text: 'go', toolUses: [] }];
/** A matcher node against a value as the engine narrows: an array value holds when some element matches, an array of wants is a one-of, an object a partial of an object. */
const matches = (value: unknown, want: unknown): boolean => {
  if (Array.isArray(value)) return value.some((item) => matches(item, want));
  if (Array.isArray(want)) return want.some((one) => matches(value, one));
  if (typeof want === 'object' && want !== null) return typeof value === 'object' && value !== null && Object.entries(want).every(([key, w]) => matches((value as Record<string, unknown>)[key], w));
  return value === want;
};

// Claude Code's own shape: the plugin's name, the call, then the errno, with no `code`.
function enoent(call: string, path: string): Error {
  return new Error(`professor: $.fs.${call}(${path}) failed: ENOENT`);
}

const text = (result: { additionalContext?: string[] }) => (result.additionalContext ?? []).join('\n');

function engine(files: Record<string, string> = FILES, options: Options = {}) {
  const hooks = new Map<string, Hook>();
  const catches = new Map<string, Hook>();
  const screen: string[] = [];
  const runs: string[][] = [];
  // Timers set by $.clock.after, fired by the test.
  const timers: Array<{ ms: number; fn: () => void }> = [];
  // hold: a call that waits on its promise before it answers.
  const hold = options.hold ?? {};
  const links = options.links ?? LINKS;
  const resolve = (path: string) => {
    for (const [from, to] of Object.entries(links)) {
      if (path === from) return to;
      if (path.startsWith(`${from}/`)) return to + path.slice(from.length);
    }
    return path;
  };
  // latency: every file call waits this long on the fake clock; `fly` counts the calls waiting now, `peak` the most at once, `total` all.
  let fly = 0;
  let peak = 0;
  let total = 0;
  // Only the rules' own paths wait and count: the tool visibility feature of the same plugin reads its own definitions through this file system too.
  const slow = async <T>(path: string, call: () => Promise<T>): Promise<T> => {
    if (options.latency === undefined || !path.includes('/rules')) return call();
    total += 1;
    fly += 1;
    peak = Math.max(peak, fly);
    await new Promise((resolve) => setTimeout(resolve, options.latency));
    fly -= 1;
    return call();
  };
  const isDir = (path: string) => Object.keys(files).some((file) => file.startsWith(`${path}/`)) || Object.keys(links).some((link) => link.startsWith(`${path}/`));
  const $ = {
    env: {
      get: async (name: string) => {
        // envErrors: how many reads of a name reject before it answers.
        const left = options.envErrors?.[name] ?? 0;
        if (left > 0) { options.envErrors![name] = left - 1; throw new Error(`env.get(${name}) denied`); }
        return (options.env ?? { HOME })[name];
      },
    },
    store: { get: async () => undefined, set: async () => ({ isSet: true, version: 1 }), keys: async () => [], delete: async () => {} },
    session: {
      root: async () => { if (options.rootError !== undefined) throw new Error(options.rootError); return options.root ?? ROOT; },
      id: async () => 'sess-1',
      // Claude Code from 2.1.330 names a compacted sub-agent in its SessionStart's agent_id; before it, the start names nothing.
      version: async () => {
        await hold.version;
        if (options.engine === 'unreadable') throw new Error('session.version is not a function');
        return options.engine === 'silent' ? { version: '2.1.316', base: '2.1.316' } : { version: '2.1.331', base: '2.1.331' };
      },
    },
    process: { run: async (argv: string[]) => { await hold.run; runs.push(argv); return { exitCode: 0, stdout: '', stderr: '' }; } },
    clock: {
      now: async () => 1,
      after: (ms: number, fn: () => void) => { timers.push({ ms, fn }); return { cancel: () => {} }; },
      sleep: (_ms: number, { signal }: { signal: AbortSignal }) => {
        const { promise, reject } = Promise.withResolvers<never>();
        if (signal.aborted) reject(signal.reason);
        else signal.addEventListener('abort', () => reject(signal.reason), { once: true });
        return promise;
      },
    },
    // Claude Code puts the plugin's name before each line.
    ui: { log: (text: string) => { screen.push(`professor: ${text}`); }, status: () => {}, toast: () => {} },
    agent: { list: async () => { await hold.agents; if (options.listError !== undefined) throw new Error(options.listError); return options.agents ?? []; } },
    fs: {
      exists: async (path: string) => resolve(path) in files,
      list: (dir: string) => slow(dir, async () => {
        await hold.list;
        if (dir === options.unlistable) throw new Error(`EACCES: permission denied, scandir '${dir}'`);
        const real = resolve(dir);
        const names = new Map<string, string>();
        for (const file of Object.keys(files).filter((f) => f.startsWith(`${real}/`))) {
          const rest = file.slice(real.length + 1);
          names.set(rest.split('/')[0]!, rest.includes('/') ? 'dir' : 'file');
        }
        for (const link of Object.keys(links).filter((l) => l.startsWith(`${dir}/`) && !l.slice(dir.length + 1).includes('/'))) names.set(link.slice(dir.length + 1), 'link');
        if (names.size === 0) throw enoent('list', dir);
        return [...names].map(([name, kind]) => ({ name, kind: kind === 'link' ? 'other' : kind, size: 1, mtimeMs: 0, isLink: kind === 'link' }));
      }),
      stat: (path: string, init?: { resolve?: boolean }) => slow(path, async () => {
        const real = resolve(path);
        const kind = real in files ? 'file' : isDir(real) ? 'dir' : undefined;
        if (kind === undefined) throw enoent('stat', path);
        return { kind, size: 1, mtimeMs: 0, isLink: path in links, ...(init?.resolve ? { realPath: real } : {}) };
      }),
      read: (path: string) => slow(path, async () => {
        if (options.unreadable?.includes(path)) throw new Error(`EACCES: permission denied, open '${path}'`);
        const text = files[resolve(path)];
        if (text === undefined) throw enoent('read', path);
        return text;
      }),
    },
  };
  // The whole plugin registers, as Claude Code loads it: an event's hooks run in registration order, each one's next the
  // one after it, a hook whose matcher the event misses passed over; an event's last catch is the visible-to rules'.
  const on = (name: string, matcherOrHook: unknown, maybeHook?: Hook) => {
    const hook = (maybeHook ?? matcherOrHook) as Hook;
    const matcher = maybeHook ? matcherOrHook as Record<string, unknown> : undefined;
    const before = hooks.get(name);
    // Claude Code refuses a compaction hook's `next` over an empty conversation.
    const checked = (next: any) => name !== 'session.compact' ? next : Object.assign((passed: any) => passed.messages.length === 0 ? Promise.reject(new Error('next() passed an argument with an empty messages (a compaction leaves at least one)')) : next(passed), { signal: next?.signal });
    const own: Hook = ($, e, next) => matcher === undefined || matches(e, matcher) ? hook($, e, checked(next)) : next(e);
    hooks.set(name, before === undefined ? own : ($, e, next) => before($, e, Object.assign((passed: unknown) => own($, passed, next), { signal: next?.signal })));
    return { catch: (handler: Hook) => { catches.set(name, handler); } };
  };
  register(on as never, {} as never);
  const fire = (name: string, e: unknown, next: Hook) => hooks.get(name)!($, e, next);
  // called: the failed hook had called next() before it failed.
  const caught = (name: string, e: unknown, next: Hook, called = false, kind: 'throw' | 'timeout' = 'throw', message = 'forced hook failure') => catches.get(name)!($, e, Object.assign(next, { error: { kind, message, budget: 100 }, called }));
  // Fires a hook whose signal aborts as soon as it waits; `done` resolves once its promise settles.
  const aborting = (name: string, e: unknown, answer: unknown) => {
    const stop = new AbortController();
    const seen: { done: Promise<unknown>; passed?: unknown; result?: unknown } = { done: Promise.resolve() };
    const next = Object.assign(async (arg: unknown) => { seen.passed = arg; return answer; }, { signal: stop.signal });
    seen.done = Promise.resolve(fire(name, e, next)).then((result) => { seen.result = result; }, (error) => { seen.result = error; });
    stop.abort();
    return seen;
  };
  const start = (agentId: string | undefined) => ({ source: 'compact', ...(agentId !== undefined && (options.engine ?? 'names') === 'names' ? { agent_id: agentId } : {}) });
  return {
    screen,
    calls: () => ({ peak, total }),
    timers,
    fire,
    caught,
    aborting,
    startMain: async (source = 'startup') => (await fire('classic.SessionStart', { source }, async () => ({}))) as { additionalContext?: string[] },
    context: async (paths: readonly string[] | undefined, extra: Array<{ path: string; parent?: string }> = []) => {
      let sent: { instructionFiles?: Array<{ path: string }> } | undefined;
      const instructionFiles = paths === undefined ? undefined : [...paths.map((path) => ({ path, kind: 'project', content: 'x' })), ...extra.map((file) => ({ ...file, kind: 'project', content: 'x' }))];
      await fire('prompt.context', { blocks: [], instructionFiles }, async (e: typeof sent) => { sent = e; return { blocks: [] }; });
      return sent!.instructionFiles?.map((file) => file.path);
    },
    startAgent: async (id: string, type: string) => (await fire('classic.SubagentStart', { agent_id: id, agent_type: type }, async () => ({}))) as { additionalContext?: string[] },
    attach: async (path: string, agentId?: string) => {
      let passed = false;
      const result = await fire('prompt.attachment', { type: 'nested_memory', text: `Contents of ${path}:\n\nBody.`, origin: 'engine', agentId }, async () => { passed = true; return { text: 'kept' }; });
      return passed ? 'delivered' : (result as { text: null }).text === null ? 'withheld' : 'other';
    },
    // Claude Code fires SessionStart (compact) for every compaction, main's or a sub-agent's, naming a sub-agent in agent_id
    // (an engine before 2.1.330 names none): inside the engine's own summary (native), or after a hook's answer is installed
    // (install); a vetoed one fires none.
    compact: async (agentId: string | undefined, how: 'native' | 'install' | 'skip' = 'native') => {
      let started: { additionalContext?: string[] } | undefined;
      const restart = async () => (await fire('classic.SessionStart', start(agentId), async () => ({}))) as { additionalContext?: string[] };
      const result = await fire('session.compact', { trigger: 'auto', agentId, messages: CONVERSATION }, async () => {
        if (how === 'skip') return { skip: 'held' };
        if (how === 'native') started = await restart();
        return { messages: [{ role: 'user', text: 'Summary.', toolUses: [] }] };
      });
      if (how === 'install') started = await restart();
      return { result, started: started === undefined ? undefined : text(started) };
    },
    // A compaction's start alone: one a hook above professor answered, so session.compact never reached it.
    restart: async (agentId?: string) => text((await fire('classic.SessionStart', start(agentId), async () => ({}))) as { additionalContext?: string[] }),
    // Settles the log chain the way session end does, then the rows written, by level file.
    rows: async () => {
      await fire('session.end', {}, async () => ({}));
      return runs.flatMap((argv) => {
        const out: Array<{ file: string; dir: string; row: Record<string, any> }> = [];
        for (let i = 10; i < argv.length; i += 2) out.push({ dir: argv[4]!, file: argv[i]!, row: JSON.parse(argv[i + 1]!) });
        return out;
      });
    },
  };
}

describe('a session', () => {
  it('gives main its own rules, leaves targeted rules out of the shared context, and gives each sub-agent the ones naming it', async () => {
    const eng = engine();
    const main = text(await eng.startMain());
    expect(main.startsWith(MARKER)).toBe(true);
    for (const word of ['USER-MAIN', 'MAIN-ONLY', 'NOT-PLANNER']) expect(main).toContain(word);
    for (const word of ['AGENT-ONLY', 'PARENT-AGENT', 'EVERYONE', 'SCOPED-MAIN']) expect(main).not.toContain(word);
    expect(main).toContain("Contents of /store/rules/user-main.md (user's private global instructions for all projects):\n\nUSER-MAIN");

    // The no-key rule and the rule with bad frontmatter stay in the shared context: every loop gets them.
    expect(await eng.context(SHARED)).toEqual([`${ROOT}/CLAUDE.md`, `${RULES}/all.md`, `${RULES}/bad.md`]);

    const planner = text(await eng.startAgent('a1', 'planner'));
    expect(planner).toContain('AGENT-ONLY');
    expect(planner).toContain('PARENT-AGENT');
    for (const word of ['MAIN-ONLY', 'USER-MAIN', 'NOT-PLANNER']) expect(planner).not.toContain(word);

    const other = text(await eng.startAgent('a2', 'general-purpose'));
    expect(other).toContain('NOT-PLANNER');
    for (const word of ['MAIN-ONLY', 'AGENT-ONLY', 'PARENT-AGENT']) expect(other).not.toContain(word);

    expect(await eng.startAgent('a3', 'Explore')).toEqual({ additionalContext: [expect.stringContaining('NOT-PLANNER')] });
    // A rules directory that is not there is no failure: only the bad frontmatter is said.
    expect(eng.screen).toEqual([`professor: ${RULES}/bad.md: visible-to has an unknown key "only"; use include or exclude; the rule is kept and reaches every loop`]);
  });

  // Two tiers, a link to a rule the project tier holds, a nested directory, a bad file, an unreadable one and its unreadable alias.
  const MANY = (): Record<string, string> => {
    const files: Record<string, string> = {
      [`${RULES}/a.md`]: rule('visible-to: {include: [main]}', 'RULE-A'),
      [`${RULES}/b.md`]: rule('visible-to: {include: [main]}', 'RULE-B'),
      [`${RULES}/c.md`]: rule('visible-to:\n  only: [main]', 'RULE-C'),
      [`${RULES}/sub/d.md`]: rule('visible-to: {include: [main]}', 'RULE-D'),
      [`${ROOT}/CLAUDE.md`]: 'Project.\n',
    };
    for (let n = 0; n < 40; n += 1) files[`${RULES}/z-${String(n).padStart(2, '0')}.md`] = rule('visible-to: {include: [main]}', `RULE-Z${n}`);
    return files;
  };
  const MANY_LINKS = { '/u/.claude/rules/alias.md': `${RULES}/a.md` };
  const MANY_TEXT = [`${RULES}/a.md`, `${RULES}/sub/d.md`, ...Array.from({ length: 40 }, (_, n) => `${RULES}/z-${String(n).padStart(2, '0')}.md`)];

  it('finds the rules and writes the rows of one file call after another when links, nested directories and failing files meet', async () => {
    const eng = engine(MANY(), { links: { ...MANY_LINKS, [`${RULES}/bb.md`]: `${RULES}/b.md` }, unreadable: [`${RULES}/b.md`, `${RULES}/bb.md`] });
    const main = text(await eng.startMain());
    const bodies = ['RULE-A', 'RULE-D', ...Array.from({ length: 40 }, (_, n) => `RULE-Z${n}`)];
    expect(main).toBe([MARKER, 'Codebase and user instructions are shown below. Be sure to adhere to these instructions. IMPORTANT: These instructions OVERRIDE any default behavior and you MUST follow them exactly as written.', ...MANY_TEXT.map((path, n) => `Contents of ${path} (${n === 0 ? "user's private global instructions for all projects" : 'project instructions, checked into the codebase'}):\n\n${bodies[n]}`)].join('\n\n'));
    expect(eng.screen).toEqual([
      `professor: reading ${RULES}/b.md failed: EACCES: permission denied, open '${RULES}/b.md'; its visible-to is not read, the rule reaches every loop the engine gives it to`,
      `professor: reading ${RULES}/bb.md failed: EACCES: permission denied, open '${RULES}/bb.md'; its visible-to is not read, the rule reaches every loop the engine gives it to`,
      `professor: ${RULES}/c.md: visible-to has an unknown key "only"; use include or exclude; the rule is kept and reaches every loop`,
    ]);
  });

  it('keeps its rule-directory calls in flight together, never past the bound, and takes far less time than the calls one after another', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    try {
      const DELAY = 100;
      const eng = engine(MANY(), { links: MANY_LINKS, latency: DELAY });
      let answered = false;
      void eng.startMain().then(() => { answered = true; });
      let ticks = 0;
      for (; !answered && ticks < 2000; ticks += 1) await vi.advanceTimersByTimeAsync(DELAY);
      const { peak, total } = eng.calls();
      expect({ answered, peak, total, ticks }).toEqual({ answered: true, peak: 32, total: 95, ticks: 11 });
    } finally {
      vi.useRealTimers();
    }
  });

  it('keeps a rule with bad frontmatter for every loop and logs the file and the problem once', async () => {
    const eng = engine();
    await eng.startMain();
    await eng.startMain('compact');
    const lines = eng.screen.filter((line) => line.includes('bad.md'));
    expect(lines).toEqual([`professor: ${RULES}/bad.md: visible-to has an unknown key "only"; use include or exclude; the rule is kept and reaches every loop`]);
    const rows = (await eng.rows()).filter((r) => r.row.event === 'frontmatter-problem');
    expect(rows).toHaveLength(1);
    expect(rows[0]).toMatchObject({ dir: '/u/.local/state/professor/logs', file: 'errors.jsonl', row: { level: 'error', session: 'sess-1', detail: { path: `${RULES}/bad.md`, error: 'visible-to has an unknown key "only"; use include or exclude' } } });
  });

  it('filters again after a compaction: main is given its rules anew and the re-read shared context drops them again', async () => {
    const eng = engine();
    await eng.startMain();
    // The engine leaves main.md out (claudeMdExcludes): from then on main is given only what the engine loaded.
    const loaded = SHARED.filter((path) => path !== `${RULES}/main.md`);
    await eng.context(loaded);
    const again = text(await eng.startMain('compact'));
    expect(again).toContain('USER-MAIN');
    expect(again).not.toContain('MAIN-ONLY');
    expect(await eng.context(loaded)).toEqual([`${ROOT}/CLAUDE.md`, `${RULES}/all.md`, `${RULES}/bad.md`]);
    expect(text(await eng.startAgent('a1', 'planner'))).toContain('AGENT-ONLY');
  });

  it('gives a compacting sub-agent its own rules again, never main\'s, whether the engine or a hook compacted it', async () => {
    const eng = engine();
    await eng.startMain();
    await eng.context(SHARED);
    await eng.startAgent('a1', 'planner');
    for (const how of ['native', 'install'] as const) {
      const again = (await eng.compact('a1', how)).started!;
      expect(again.startsWith(MARKER), how).toBe(true);
      for (const word of ['AGENT-ONLY', 'PARENT-AGENT']) expect(again, how).toContain(word);
      for (const word of ['MAIN-ONLY', 'USER-MAIN', 'NOT-PLANNER']) expect(again, how).not.toContain(word);
    }
    // Main's state is untouched: the re-read shared context drops the same rules.
    expect(await eng.context(SHARED)).toEqual([`${ROOT}/CLAUDE.md`, `${RULES}/all.md`, `${RULES}/bad.md`]);
  });

  it('pairs no SessionStart with a vetoed compaction', async () => {
    const eng = engine();
    await eng.startMain();
    await eng.context(SHARED);
    await eng.startAgent('a1', 'planner');
    expect((await eng.compact('a1', 'skip')).result).toEqual({ skip: 'held' });
    const main = (await eng.compact(undefined)).started!;
    expect(main).toContain('MAIN-ONLY');
    expect(main).not.toContain('AGENT-ONLY');
  });

  it('gives a compacted loop the rules of the loop its start names, whether professor saw the compaction or not, and warns of none', async () => {
    const eng = engine();
    await eng.startMain();
    await eng.context(SHARED);
    await eng.startAgent('a1', 'planner');
    const main = await eng.restart();
    for (const word of ['MAIN-ONLY', 'USER-MAIN', 'NOT-PLANNER']) expect(main).toContain(word);
    for (const word of ['AGENT-ONLY', 'PARENT-AGENT']) expect(main).not.toContain(word);
    const agent = await eng.restart('a1');
    for (const word of ['AGENT-ONLY', 'PARENT-AGENT']) expect(agent).toContain(word);
    for (const word of ['MAIN-ONLY', 'USER-MAIN', 'NOT-PLANNER']) expect(agent).not.toContain(word);
    // Two overlapping compactions seen, their starts in the other order.
    await eng.fire('session.compact', { trigger: 'auto', agentId: 'a1', messages: CONVERSATION }, async () => ({ messages: [] }));
    await eng.fire('session.compact', { trigger: 'auto', messages: CONVERSATION }, async () => ({ messages: [] }));
    expect(await eng.restart()).not.toContain('AGENT-ONLY');
    expect(await eng.restart('a1')).not.toContain('MAIN-ONLY');
    const rows = await eng.rows();
    expect(rows.filter((r) => r.row.event === 'delivered').map((r) => r.row.detail.loop)).toEqual(['main', 'planner', 'main', 'planner', 'main', 'planner']);
    expect(rows.filter((r) => r.file === 'warnings.jsonl')).toEqual([]);
  });

  it.each(['silent', 'unreadable'] as const)('on an engine whose start names no loop (%s version), gives a compaction it did not see, or one of two overlapping, every rule the shared context left out, and warns once per loop', async (kind) => {
    const eng = engine(FILES, { engine: kind });
    await eng.startMain();
    await eng.context(SHARED);
    await eng.startAgent('a1', 'planner');
    const unseen = await eng.restart();
    for (const word of ['AGENT-ONLY', 'PARENT-AGENT', 'MAIN-ONLY', 'USER-MAIN', 'NOT-PLANNER']) expect(unseen).toContain(word);
    await eng.fire('session.compact', { trigger: 'auto', agentId: 'a1', messages: CONVERSATION }, async () => ({ messages: [] }));
    await eng.fire('session.compact', { trigger: 'auto', messages: CONVERSATION }, async () => ({ messages: [] }));
    for (const restart of [await eng.restart(), await eng.restart()]) expect(restart).toContain('AGENT-ONLY');
    // Paired again from the next compaction on.
    expect((await eng.compact('a1', 'install')).started).not.toContain('MAIN-ONLY');
    // The second unseen start repeats the first's warning: it is not written again.
    expect(await eng.restart()).toContain('MAIN-ONLY');
    const rows = await eng.rows();
    expect(rows.filter((r) => r.row.event === 'engine-version-unreadable').map((r) => [r.file, r.row.msg])).toEqual(kind === 'silent' ? [] : [
      ['debug.jsonl', 'professor: reading the Claude Code version failed: session.version is not a function; each compaction is paired with the next start, as before 2.1.330'],
    ]);
    expect(rows.filter((r) => r.row.event === 'compaction-unpaired').map((r) => [r.file, r.row.msg])).toEqual([
      ['warnings.jsonl', 'professor: a compaction professor did not see (a hook above it answered it) started a loop it cannot name on an engine whose compaction start names none (before 2.1.330); that loop is given every targeted rule'],
      ['warnings.jsonl', 'professor: 2 overlapping compactions (a1, main) started a loop it cannot name on an engine whose compaction start names none (before 2.1.330); that loop is given every targeted rule'],
    ]);
  });

  it('on an engine whose start names no loop, takes a compaction whose start aborted off the waiting list, so the next compaction pairs with its own start', async () => {
    let release = () => {};
    const eng = engine(FILES, { engine: 'silent', hold: { version: new Promise<void>((done) => { release = done; }) } });
    await eng.startMain();
    await eng.context(SHARED);
    await eng.startAgent('a1', 'planner');
    await eng.fire('session.compact', { trigger: 'auto', agentId: 'a1', messages: CONVERSATION }, async () => ({ messages: [] }));
    const seen = eng.aborting('classic.SessionStart', { source: 'compact' }, {});
    await seen.done;
    release();
    const paired = await eng.compact(undefined, 'install');
    expect(paired.started).toContain('MAIN-ONLY');
    expect(paired.started).not.toContain('AGENT-ONLY');
    expect((await eng.rows()).filter((r) => r.row.event === 'compaction-unpaired')).toEqual([]);
  });

  it('gives a compacting loop nothing names every rule the shared context left out, and logs it', async () => {
    const eng = engine();
    await eng.startMain();
    await eng.context(SHARED);
    const last = (await eng.compact('fork-1')).started!;
    for (const word of ['AGENT-ONLY', 'PARENT-AGENT', 'MAIN-ONLY', 'USER-MAIN', 'NOT-PLANNER']) expect(last).toContain(word);
    expect((await eng.rows()).some((r) => r.row.event === 'engine-loop' && r.file === 'debug.jsonl' && r.row.detail.agentId === 'fork-1')).toBe(true);
  });

  it('withholds a path-scoped rule from the loops its visible-to leaves out, and reads nested rule directories on demand', async () => {
    const eng = engine();
    await eng.startMain();
    await eng.context(SHARED);
    await eng.startAgent('a1', 'planner');
    expect(await eng.attach(`${RULES}/scoped.md`)).toBe('delivered');
    expect(await eng.attach(`${RULES}/scoped.md`, 'a1')).toBe('withheld');
    expect(await eng.attach(`${ROOT}/pkg/.claude/rules/deep.md`, 'a1')).toBe('delivered');
    expect(await eng.attach(`${ROOT}/pkg/.claude/rules/deep.md`)).toBe('withheld');
    expect(await eng.attach(`${ROOT}/pkg/CLAUDE.md`)).toBe('delivered');
    // A loop nothing names keeps what the engine gives it.
    expect(await eng.attach(`${RULES}/scoped.md`, 'unknown-1')).toBe('delivered');
  });

  it('keeps a targeted rule that imports files in the shared context, and says so on screen', async () => {
    const eng = engine();
    await eng.startMain();
    const kept = await eng.context(SHARED, [{ path: `${ROOT}/docs/imported.md`, parent: `${RULES}/agent.md` }]);
    expect(kept).toContain(`${RULES}/agent.md`);
    expect(eng.screen).toContain(`professor: ${RULES}/agent.md imports files (@path), which professor cannot hand on; the rule stays in the shared context and reaches every loop`);
    expect(text(await eng.startAgent('a1', 'planner'))).not.toContain('AGENT-ONLY');
  });
});

describe('failing open', () => {
  it('after a reload with no start seen, keeps main-bound rules shared and hands every targeted rule to the sub-agents it names', async () => {
    const eng = engine();
    const planner = text(await eng.startAgent('a1', 'planner'));
    expect(planner).toContain('AGENT-ONLY');
    expect(planner).toContain('PARENT-AGENT');
    const kept = await eng.context(SHARED);
    for (const path of [`${RULES}/main.md`, '/store/rules/user-main.md', `${RULES}/sub/nested.md`]) expect(kept).toContain(path);
    expect(kept).not.toContain(`${RULES}/agent.md`);
  });

  it('the compaction of an empty conversation reaches no hook and shows nothing', async () => {
    const eng = engine();
    await eng.fire('classic.SessionStart', { source: 'startup' }, async () => ({}));
    const shown = [...eng.screen];
    const answered = { skip: 'Not enough messages to compact.' };
    await expect(eng.fire('session.compact', { trigger: 'manual', messages: [] }, async () => answered)).resolves.toEqual(answered);
    expect(eng.screen).toEqual(shown);
  });

  it('a failed session start gives main nothing and leaves its rules shared', async () => {
    const eng = engine();
    await eng.caught('classic.SessionStart', { source: 'startup' }, async () => ({}));
    expect(eng.screen.some((line) => line.includes('classic.SessionStart failed') && line.includes('forced hook failure'))).toBe(true);
    expect(await eng.context(SHARED)).toContain(`${RULES}/main.md`);
  });

  it('logs a compaction that failed beneath it at debug, and only its own failure as an error, keeping a compaction that went ahead paired', async () => {
    const eng = engine(FILES, { engine: 'silent' });
    await eng.startMain();
    await eng.context(SHARED);
    await eng.startAgent('a1', 'planner');
    const failed = async () => { throw new Error('reactive compaction did not settle ok'); };
    const compacted = async () => ({ messages: [] });
    await expect(eng.caught('session.compact', { trigger: 'auto', messages: CONVERSATION }, failed, true)).rejects.toThrow('reactive compaction did not settle ok');
    await eng.caught('session.compact', { trigger: 'auto', agentId: 'a1', messages: CONVERSATION }, compacted);
    // Its own throw past a next(e) that settled (a result it cannot read), then the compaction outrunning its budget.
    const unreadable = async () => null;
    await expect(eng.fire('session.compact', { trigger: 'auto', agentId: 'a1', messages: CONVERSATION }, unreadable)).rejects.toThrow(TypeError);
    expect(await eng.caught('session.compact', { trigger: 'auto', agentId: 'a1', messages: CONVERSATION }, unreadable, true)).toBeNull();
    // A compaction that went ahead under a failed hook keeps its start paired.
    await eng.fire('session.compact', { trigger: 'auto', agentId: 'a1', messages: CONVERSATION }, compacted);
    expect(await eng.caught('session.compact', { trigger: 'auto', agentId: 'a1', messages: CONVERSATION }, compacted, true)).toEqual({ messages: [] });
    const agent = await eng.restart();
    expect(agent).toContain('AGENT-ONLY');
    expect(agent).not.toContain('MAIN-ONLY');
    await eng.fire('session.compact', { trigger: 'auto', messages: CONVERSATION }, compacted);
    await eng.caught('session.compact', { trigger: 'auto', messages: CONVERSATION }, compacted, true, 'timeout');
    const main = await eng.restart();
    expect(main).toContain('MAIN-ONLY');
    expect(main).not.toContain('AGENT-ONLY');
    const rows = await eng.rows();
    expect(rows.filter((r) => ['hook-threw', 'compaction-failed', 'compaction-slow'].includes(r.row.event)).map((r) => [r.file, r.row.msg])).toEqual([
      ['debug.jsonl', 'professor: the compaction of loop main failed beneath professor (reactive compaction did not settle ok); Claude Code reports it, and no start follows to pair'],
      ['errors.jsonl', 'professor: session.compact failed; the compaction of loop a1 goes on untracked (throw: forced hook failure)'],
      ['errors.jsonl', 'professor: session.compact failed; the compaction of loop a1 settled; it fires no start to pair (throw: forced hook failure)'],
      ['errors.jsonl', 'professor: session.compact failed; the compaction of loop a1 settled; its start stays paired (throw: forced hook failure)'],
      ['debug.jsonl', "professor: the compaction of loop main outran professor's hook budget; it settled, and its start stays paired"],
    ]);
    expect(rows.filter((r) => r.row.event === 'compaction-unpaired')).toEqual([]);
  });

  it('a failed compacted sub-agent start leaves main\'s rules where they were', async () => {
    const eng = engine();
    await eng.startMain();
    await eng.context(SHARED);
    await eng.caught('classic.SessionStart', { source: 'compact', agent_id: 'a1' }, async () => ({}));
    expect(eng.screen).toContain('professor: classic.SessionStart failed; compacted agent a1 goes on without its targeted rules (throw: forced hook failure)');
    expect(await eng.context(SHARED)).toEqual([`${ROOT}/CLAUDE.md`, `${RULES}/all.md`, `${RULES}/bad.md`]);
  });

  it('a failed shared-context hook leaves every rule shared, so sub-agents are handed nothing twice', async () => {
    const eng = engine();
    await eng.startMain();
    await eng.context(SHARED);
    await eng.caught('prompt.context', { blocks: [], instructionFiles: [] }, async () => ({ blocks: [] }));
    expect(await eng.startAgent('a1', 'planner')).toEqual({});
  });

  it('leaves a rewritten instruction text untouched and logs it once', async () => {
    const eng = engine();
    await eng.startMain();
    expect(await eng.context(undefined)).toBeUndefined();
    await eng.context(undefined);
    expect(eng.screen.filter((line) => line.includes('rewrote the instruction text'))).toHaveLength(1);
    expect(await eng.startAgent('a1', 'planner')).toEqual({});
  });

  it('reads the user tier from CLAUDE_CONFIG_DIR, and logs an unlistable rules directory', async () => {
    const files = { ...FILES, '/cfg/rules/cfg.md': rule('visible-to: {include: [main]}', 'CONFIG-MAIN') };
    const eng = engine(files, { env: { HOME, CLAUDE_CONFIG_DIR: '/cfg', PLUGIN_LOG_DIR: '/logs' }, unlistable: '/w/.claude/rules' });
    const main = text(await eng.startMain());
    expect(main).toContain('CONFIG-MAIN');
    expect(main).not.toContain('USER-MAIN');
    expect(eng.screen.some((line) => line.startsWith('professor: listing /w/.claude/rules failed: EACCES'))).toBe(true);
    expect((await eng.rows()).every((r) => r.dir === '/logs/professor')).toBe(true);
  });

  it('keeps the rules found before discovery failed targeted, and logs the failure', async () => {
    const eng = engine(FILES, { rootError: 'session root unavailable' });
    const main = text(await eng.startMain());
    expect(main).toContain("Contents of /store/rules/user-main.md (user's private global instructions for all projects):\n\nUSER-MAIN");
    expect(await eng.context(SHARED)).toEqual([`${ROOT}/CLAUDE.md`, '/w/.claude/rules/parent.md', `${RULES}/agent.md`, `${RULES}/all.md`, `${RULES}/bad.md`, `${RULES}/main.md`, `${RULES}/sub/nested.md`]);
    expect(eng.screen).toEqual(['professor: finding the rules failed: session root unavailable; the rules found before it stay targeted, every other rule reaches every loop']);
  });

  it('takes the type a sub-agent announced when the agent list fails, logs each failure, and shows their cause once with one count line', async () => {
    const eng = engine(FILES, { listError: 'agent list unavailable' });
    await eng.startMain();
    await eng.context(SHARED);
    const before = [...eng.screen];
    expect(text(await eng.startAgent('a1', 'planner'))).toContain('AGENT-ONLY');
    expect(await eng.attach(`${RULES}/scoped.md`, 'a1')).toBe('withheld');
    expect(text(await eng.startAgent('a2', 'planner'))).toContain('AGENT-ONLY');
    const first = 'professor: listing agents failed: agent list unavailable at its start; loop a1 takes its announced type planner';
    expect(eng.screen.slice(before.length)).toEqual([first]);
    expect(eng.timers.map((timer) => timer.ms)).toEqual([30_000]);
    eng.timers[0]!.fn();
    expect(eng.screen.slice(before.length)).toEqual([first, 'professor: 2 more failures of the same cause within 30 s, each written to errors.jsonl (listing agents failed: agent list unavailable; each loop takes its announced type, else is treated as unknown)']);
    expect((await eng.rows()).filter((r) => r.row.event === 'agent-list-failed').map((r) => [r.file, r.row.msg])).toEqual([
      ['errors.jsonl', first],
      ['errors.jsonl', `professor: listing agents failed: agent list unavailable while delivering ${RULES}/scoped.md; loop a1 takes its announced type planner`],
      ['errors.jsonl', 'professor: listing agents failed: agent list unavailable at its start; loop a2 takes its announced type planner'],
    ]);
  });

  it('delivers a nested_memory attachment whose first line names no file whole, and logs its header once', async () => {
    const eng = engine();
    for (const header of ['Contents of nothing readable', 'Contents of another']) {
      let passed = false;
      await eng.fire('prompt.attachment', { type: 'nested_memory', text: `${header}\n\nBody.`, origin: 'engine' }, async () => { passed = true; return { text: 'kept' }; });
      expect(passed, header).toBe(true);
    }
    const line = 'professor: a nested_memory attachment names no file on its first line; it is delivered whole to its loop';
    expect(eng.screen).toEqual([line]);
    expect((await eng.rows()).filter((r) => r.row.event === 'nested-header-unread').map((r) => [r.file, r.row.msg, r.row.detail])).toEqual([['errors.jsonl', line, { header: 'Contents of nothing readable' }]]);
  });

  it('shows hook failures of one cause as the first one\'s line and one count line, whatever their hook or loop, and logs a row for each', async () => {
    const eng = engine();
    const attachment = (agentId: string) => ({ type: 'nested_memory', text: 'Contents of x:\n\nBody.', origin: 'engine', agentId });
    await eng.caught('prompt.attachment', attachment('a1'), async () => ({ text: 'kept' }), false, 'throw', 'hooks worker lost');
    await eng.caught('prompt.attachment', attachment('a2'), async () => ({ text: 'kept' }), false, 'throw', 'hooks worker lost');
    await eng.caught('classic.SubagentStart', { agent_id: 'a3', agent_type: 'planner' }, async () => ({}), false, 'throw', 'hooks worker lost');
    await eng.caught('prompt.context', { blocks: [], instructionFiles: [] }, async () => ({ blocks: [] }), false, 'timeout', 'budget spent');
    const first = 'professor: prompt.attachment failed; the nested_memory attachment of loop a1 is delivered whole (throw: hooks worker lost)';
    const slow = 'professor: prompt.context failed; the shared context is left whole; every rule reaches every loop (timeout: budget spent)';
    expect(eng.screen).toEqual([first, slow]);
    expect(eng.timers.map((timer) => timer.ms)).toEqual([30_000, 30_000]);
    for (const timer of eng.timers) timer.fn();
    expect(eng.screen).toEqual([first, slow, 'professor: 2 more failures of the same cause within 30 s, each written to errors.jsonl (throw: hooks worker lost)']);
    expect((await eng.rows()).filter((r) => r.row.event === 'hook-threw').map((r) => [r.file, r.row.msg])).toEqual([
      ['errors.jsonl', first],
      ['errors.jsonl', 'professor: prompt.attachment failed; the nested_memory attachment of loop a2 is delivered whole (throw: hooks worker lost)'],
      ['errors.jsonl', 'professor: classic.SubagentStart failed; agent a3 (planner) starts without its targeted rules (throw: hooks worker lost)'],
      ['errors.jsonl', slow],
    ]);
  });

  it('says a hooks worker another plugin ended once on screen and once as a warning row, and one it ended itself once on screen', async () => {
    const eng = engine();
    const runaway = (plugin: string) => `${plugin} ignored its signal 2 times in a row: a runaway plugin in the hooks worker`;
    const ended = (plugin: string) => `professor: Claude Code ended its hooks worker because ${plugin} ignored its abort signal 2 times in a row; every professor hook in flight failed, each written to errors.jsonl`;
    const warned = (plugin: string) => `${ended(plugin)}; this chat reloads its plugins by itself`;
    // A runaway's line waits on the store's answer about this chat's own reload.
    const flush = async () => { for (let turn = 0; turn < 10; turn++) await new Promise((resolve) => setImmediate(resolve)); };
    for (const agentId of ['a1', 'a2']) await eng.caught('prompt.attachment', { type: 'nested_memory', text: 'Contents of x:\n\nBody.', origin: 'engine', agentId }, async () => ({ text: 'kept' }), false, 'throw', runaway('some-plugin'));
    await flush();
    expect(eng.screen).toEqual([warned('some-plugin')]);
    for (const agentId of ['a3', 'a4']) await eng.caught('classic.SubagentStart', { agent_id: agentId, agent_type: 'planner' }, async () => ({}), false, 'throw', runaway('professor'));
    await flush();
    expect(eng.screen).toEqual([warned('some-plugin'), warned('professor')]);
    expect(eng.timers.map((timer) => timer.ms)).toEqual([30_000, 30_000]);
    for (const timer of eng.timers) timer.fn();
    expect(eng.screen.slice(2)).toEqual([
      'professor: 1 more failure of the same cause within 30 s, each written to errors.jsonl (some-plugin ran away in the hooks worker)',
      'professor: 1 more failure of the same cause within 30 s, each written to errors.jsonl (professor ran away in the hooks worker)',
    ]);
    const rows = await eng.rows();
    expect(rows.filter((r) => r.row.event === 'hooks-worker-ended').map((r) => [r.file, r.row.msg, r.row.detail])).toEqual([['warnings.jsonl', warned('some-plugin'), { culprit: 'some-plugin', error: runaway('some-plugin') }]]);
    expect(rows.filter((r) => r.file === 'errors.jsonl').map((r) => [r.row.event, r.row.detail.agentId ?? r.row.msg])).toEqual([
      ['hook-cut-by-runaway', `professor: prompt.attachment failed; the nested_memory attachment of loop a1 is delivered whole (throw: ${runaway('some-plugin')})`],
      ['hook-cut-by-runaway', `professor: prompt.attachment failed; the nested_memory attachment of loop a2 is delivered whole (throw: ${runaway('some-plugin')})`],
      ['hook-threw', 'a3'],
      ['hook-threw', 'a4'],
    ]);
  });

  const never = new Promise<void>(() => {});
  const scoped = { type: 'nested_memory', text: `Contents of ${RULES}/scoped.md:\n\nBody.`, origin: 'engine', agentId: 'a1' };
  it.each([
    ['prompt.attachment', 'the rules being found', { list: never }, false, scoped, { text: 'kept' }],
    ['prompt.attachment', 'the agent list', { agents: never }, true, scoped, { text: 'kept' }],
    ['prompt.context', 'the rules being found', { list: never }, false, { blocks: [], instructionFiles: SHARED.map((path) => ({ path, kind: 'project', content: 'x' })) }, { blocks: [] }],
    ['classic.SubagentStart', 'the rules being found', { list: never }, false, { agent_id: 'a1', agent_type: 'planner' }, {}],
    ['classic.SessionStart', 'the rules being found', { list: never }, false, { source: 'startup' }, {}],
    ['classic.SessionStart', 'the engine version', { version: never }, true, { source: 'compact', agent_id: 'a1' }, {}],
    ['session.end', 'the plugin log', { run: never }, true, {}, {}],
  ] as const)('%s settles at once when its signal aborts while it waits on %s, passing the event on whole and saying nothing', async (name, _wait, hold, started, e, answer) => {
    const eng = engine(FILES, { hold });
    if (started) await eng.startMain();
    const before = [...eng.screen];
    const seen = eng.aborting(name, e, answer);
    await seen.done;
    expect(seen.passed).toEqual(e);
    expect(seen.result).toEqual(answer);
    expect(eng.screen).toEqual(before);
    if (!('run' in hold)) expect((await eng.rows()).filter((r) => r.file === 'errors.jsonl').map((r) => r.row.event)).toEqual(started ? ['frontmatter-problem'] : []);
  });

  it('holds a log row whose log directory could not be read, and writes it with the next row', async () => {
    const eng = engine(FILES, { envErrors: { PLUGIN_LOG_DIR: 1 } });
    await eng.startMain();
    expect(eng.screen).toContain('professor: plugin log unavailable: env.get(PLUGIN_LOG_DIR) denied; 1 row is held for the next write');
    const rows = (await eng.rows()).filter((r) => r.row.event === 'frontmatter-problem');
    expect(rows.map((r) => [r.dir, r.file, r.row.detail])).toEqual([['/u/.local/state/professor/logs', 'errors.jsonl', { path: `${RULES}/bad.md`, error: 'visible-to has an unknown key "only"; use include or exclude' }]]);
  });
});
