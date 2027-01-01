import { afterEach, beforeEach, describe as suite, expect, it, vi } from 'vitest';
import { newDoorsState } from '../plugins/professor/hooks/doors.ts';
import { workerNote } from '../plugins/professor/hooks/worker.ts';
import { execFile } from 'node:child_process';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { promisify } from 'node:util';
import { VERSION } from '../plugins/professor/src/version.ts';
import { register } from '../plugins/professor/hooks/professor.ts';

// A stand-in engine: a file system of definitions and scope files, the
// session's agents and tools, and the hooks the module registers, driven the
// way the engine drives them.
type Hook = (...args: any[]) => any;

const HOME = '/u';
const ROOT = '/work/proj';
const SCOPE = `${ROOT}/.claude/tool-visibility-controller.json`;

const md = (name: string, extra = '') => `---\nname: ${name}\ndescription: ${name} item\n${extra}---\nBody.\n`;

const AGENTS = [
  'Available agent types for the Agent tool:',
  '- Explore: Read-only search agent. (Tools: Read)',
  '- general-purpose: General-purpose agent. (Tools: *)',
  '- scope-child: Child. (Tools: Read)',
  '- scope-parent: Parent. (Tools: Agent, Read)',
  '',
  'When you launch multiple agents for independent work, send them in a single message.',
].join('\n');
const WITHOUT_CHILD = AGENTS.replace('- scope-child: Child. (Tools: Read)\n', '');

const SKILLS = ['The following skills are available for use with the Skill tool:', '', '- greet: Greets.', '- kit:cmd: A nested command.', '- other: Other.'].join('\n');
const MCP = ['# MCP Server Instructions', '', 'The following MCP servers have provided instructions:', '', '## harvester', 'Read a web page → read.', '', '## chat', 'Message a chat → call.', '', '## docs', 'Docs.'].join('\n');
const DEFERRED = ['The following deferred tools are now available via ToolSearch:', 'WebFetch', 'mcp__harvester__search_web', 'mcp__docs__read'].join('\n');
const TOOLS = ['Bash', 'Read', 'WebFetch', 'mcp__harvester__search_web', 'mcp__harvester__read', 'mcp__chat__ls', 'mcp__chat__call', 'mcp__docs__read', 'mcp__my__srv__read'];
const RAN = { result: 'ran', text: 'ran' };

type Options = { latency?: number; failReads?: string[]; env?: Record<string, string>; failRead?: string; missingRead?: string; failList?: boolean; failListAt?: string; failAgentList?: boolean; root?: string; failRoot?: boolean; failSessionId?: boolean; failClock?: boolean; failEnv?: boolean; failEnvName?: string; failRegister?: boolean | string; failCommand?: boolean | string; onCommand?: () => Promise<void>; store?: Map<string, unknown>; state?: Map<string, unknown>; plugins?: Array<{ name: string; scope: string; state: string }> | null; busy?: boolean; build?: string | null; box?: string; holdRoot?: Promise<void>; holdAgentList?: Promise<void>; runProcess?: (argv: readonly string[], init?: { timeoutMs?: number }) => Promise<{ exitCode: number; stdout: string; stderr: string }> };

function engine(files: Record<string, string>, options: Options = {}) {
  const hooks = new Map<string, Hook>();
  const catches = new Map<string, Hook>();
  let spawns = 0;
  const logs: string[] = [];
  const debugs: string[] = [];
  const timers: Array<() => void> = [];
  const agents: Array<{ id: string; type: string; status: string; description: string }> = [];
  let lists = 0;
  const reads: string[] = [];
  const registered: unknown[] = [];
  const commands: unknown[] = [];
  // Every read and fill of the prompt box, and every redraw asked.
  const box: string[] = [];
  const redraws: string[] = [];
  const toasts: string[] = [];
  const stored = options.store ?? new Map<string, unknown>();
  const values = options.state ?? new Map<string, unknown>();
  const sleeps: Array<{ ms: number; resolve: () => void; reject: (error: Error) => void }> = [];
  let asleep = () => {};
  // latency: every file call waits this long on the fake clock; `fly` counts the calls waiting now, `peak` the most at once, `total` all.
  let fly = 0;
  let peak = 0;
  let total = 0;
  const slow = async <T>(call: () => T): Promise<T> => {
    if (options.latency === undefined) return call();
    total += 1;
    fly += 1;
    peak = Math.max(peak, fly);
    await new Promise((resolve) => setTimeout(resolve, options.latency));
    fly -= 1;
    return call();
  };
  const under = (path: string) => Object.keys(files).filter((f) => f.startsWith(`${path}/`));
  const exported = new Map<string, string>();
  const $ = {
    env: {
      get: async (name: string) => { if (options.failEnv || name === options.failEnvName) throw new Error('env unreadable'); return exported.get(name) ?? (options.env ?? { HOME })[name]; },
      set: async (name: string, value: string) => { exported.set(name, value); },
    },
    plugin: { root: async () => '/plugin/professor' },
    session: { root: async () => { if (options.holdRoot) await options.holdRoot; if (options.failRoot) throw new Error('policy root unreadable'); return options.root ?? ROOT; }, version: async () => { if (options.build === null) throw new Error('session.version is not a function'); return { base: options.build ?? '2.1.340', version: `${options.build ?? '2.1.340'}-dev` }; }, id: async () => { if (options.failSessionId) throw new Error('session id unreadable'); return '5f0c2a'; }, info: async () => ({ state: { status: options.busy ? 'busy' : 'idle' } }) },
    store: { get: async (key: string) => stored.get(key), set: async (key: string, value: unknown) => { stored.set(key, value); return { isSet: true, version: 1 }; }, keys: async () => [...stored.keys()], delete: async (key: string) => { stored.delete(key); } },
    // Claude Code's own named values and the plugin's, held by the session past a replaced hooks worker; `plugins: null` is a build with none.
    state: {
      get: async (ref: { plugin: string; key: string }) => {
        if (ref.plugin === 'engine' && options.plugins === null) throw new Error("Cannot read properties of undefined (reading 'get')");
        return ref.plugin === 'engine' ? { value: options.plugins ?? [], version: 1 } : { value: values.get(`${ref.plugin}.${ref.key}`), version: 1 };
      },
      set: async (ref: { plugin: string; key: string }, value: unknown) => { values.set(`${ref.plugin}.${ref.key}`, structuredClone(value)); return { isSet: true, version: 1 }; },
    },
    prompt: { read: async () => { box.push('read'); return { text: options.box ?? '', cursor: 0 }; }, fill: async () => { box.push('fill'); return { isFilled: true }; } },
    clock: {
      now: async () => { if (options.failClock) throw new Error('clock unreadable'); return 1791991231123; },
      after: (_ms: number, fn: () => void) => { timers.push(fn); return { cancel: () => {} }; },
      sleep: (ms: number, { signal }: { signal?: AbortSignal } = {}) => {
        const { promise, resolve, reject } = Promise.withResolvers<void>();
        if (signal === undefined) { sleeps.push({ ms, resolve, reject }); asleep(); }
        else if (signal.aborted) reject(signal.reason);
        else signal.addEventListener('abort', () => reject(signal.reason), { once: true });
        return promise;
      },
    },
    // `mv` is the operating system's step: the stand-in file system takes it.
    process: { run: async (argv: readonly string[], init?: { timeoutMs?: number }) => {
      // The fixture can intercept log writes and reload signal moves, not cache-state maintenance.
      if (options.runProcess && (argv[3] === 'plugin-log' || argv[0] === 'mv' && argv[3]?.endsWith('/reload.json'))) return options.runProcess(argv, init);
      if (argv[0] === 'mv') { files[argv[3]!] = files[argv[2]!]!; delete files[argv[2]!]; }
      return { exitCode: 0, stdout: '', stderr: '' };
    } },
    fs: {
      write: async (path: string, text: string) => { files[path] = text; },
      exists: (path: string) => slow(async () => path in files || under(path).length > 0),
      list: (path: string) => slow(async () => {
        lists += 1;
        if (options.failList || path === options.failListAt) throw new Error(`EACCES: permission denied, scandir '${path}'`);
        const names = new Map<string, string>();
        for (const f of under(path)) {
          const rest = f.slice(path.length + 1);
          const [first] = rest.split('/');
          names.set(first!, rest.includes('/') ? 'dir' : 'file');
        }
        return [...names].map(([name, kind]) => ({ name, kind, size: 1, isLink: false }));
      }),
      read: (path: string) => slow(async () => {
        reads.push(path);
        if (path === options.failRead || options.failReads?.includes(path)) throw new Error(`EACCES: permission denied, open '${path}'`);
        if (path === options.missingRead) throw new Error(`professor: $.fs.read(${path}) failed: ENOENT`);
        const text = files[path];
        if (text === undefined) throw new Error(`ENOENT: ${path}`);
        return text;
      }),
    },
    agent: { list: async () => { if (options.holdAgentList) await options.holdAgentList; if (options.failAgentList) throw new Error('agent list unavailable'); return agents; } },
    tool: {
      list: async () => TOOLS.map((name) => ({ name, description: '' })),
      register: async (spec: { name: string }) => { if (options.failRegister) throw new Error(typeof options.failRegister === 'string' ? options.failRegister : 'session not bound'); registered.push(spec); return { tool: `mcp__professor__${spec.name}` }; },
    },
    // The menu's /chats command registers; the rows here are tool visibility's. As in Claude Code, the plugin's own
    // `run` reaches no `command.run` hook of the plugin.
    command: { register: async () => {}, run: async (input: unknown) => { commands.push(input); await options.onCommand?.(); if (options.failCommand) throw new Error(typeof options.failCommand === 'string' ? options.failCommand : 'command.run: unknown command'); return { text: 'Reloaded: 3 plugins' }; } },
    // Claude Code puts the plugin's name before each line.
    ui: {
      log: (line: string, opts?: { to?: string }) => (opts?.to === 'debug' ? debugs : logs).push(`professor: ${line}`),
      status: () => {},
      toast: (line: string) => { toasts.push(line); },
      invalidate: (event: string) => { redraws.push(event); },
      resolve: () => ({ Text: (props: unknown) => ({ Text: props }) }),
    },
  };
  // The whole plugin registers, as Claude Code loads it: an event's hooks run in registration order, each one's next the
  // one after it, a hook whose matcher the event misses passed over; an event's first catch is tool visibility's.
  register(((name: string, matcherOrHook: Record<string, string | readonly string[]> | Hook, fn?: Hook) => {
    const hook = typeof matcherOrHook === 'function' ? matcherOrHook : fn!;
    const matches = (e: any) => typeof matcherOrHook === 'function' || Object.entries(matcherOrHook).every(([key, value]) => Array.isArray(value) ? value.includes(e[key]) : e[key] === value);
    const before = hooks.get(name);
    const own: Hook = ($, e, next) => matches(e) ? hook($, e, next) : next(e);
    hooks.set(name, before === undefined ? own : ($, e, next) => before($, e, Object.assign((passed: unknown) => own($, passed, next), { signal: next?.signal })));
    return { catch: (handler: Hook) => { if (!catches.has(name)) catches.set(name, handler); } };
  }) as never, {} as never);
  const call = (name: string, e: unknown, next: Hook) => hooks.get(name)!($, e, next);
  return {
    logs,
    debugs,
    toasts,
    fireTimers: () => timers.splice(0).forEach((fn) => fn()),
    lists: () => lists,
    calls: () => ({ peak, total }),
    reads: () => [...reads],
    registered: () => [...registered],
    commands: () => [...commands],
    box: () => [...box],
    redraws: () => [...redraws],
    // The engine fires these on a typed prompt and at a turn's end.
    activity: (event: 'prompt.submit' | 'turn.complete', next: Hook = async () => ({})) => call(event, {}, next),
    sleeping: () => sleeps.map((sleep) => sleep.ms),
    // One period of the reload watch: ends its wait, and returns once it waits again.
    tick: async () => {
      const sleep = sleeps.shift();
      if (sleep === undefined) throw new Error('the reload watch is not waiting');
      const again = new Promise<void>((resolve) => { asleep = resolve; });
      sleep.resolve();
      await again;
    },
    cancelWatch: async () => {
      sleeps.shift()!.reject(new Error('wait cancelled'));
      await new Promise((resolve) => setImmediate(resolve));
    },
    command: async (command: string, next: Hook = async () => ({})) => {
      const e = Object.freeze({ command, args: '', origin: { kind: 'composer' }, presentation: { isFullscreen: true, columns: 120 } });
      return hooks.has('command.run') ? call('command.run', e, next) : next(e);
    },
    sub: (id: string, type: string) => agents.push({ id, type, status: 'running', description: '' }),
    // `signal`: the hook's own next.signal, aborted by the test as the engine aborts it at the hook's budget.
    attach: (type: string, text: string, agentId?: string, signal?: AbortSignal) =>
      call('prompt.attachment', { type, text, origin: { kind: 'engine' }, agentId }, Object.assign(async (e: { text: string }) => ({ text: e.text }), { signal })),
    // A fresh spawn is the Agent tool call's own spawn: its tool.call fires first, under the same tool_use_id.
    spawn: async (subagentType: string, parentAgentId?: string) => {
      const id = `spawn-${++spawns}`;
      await call('tool.call', { tool: 'Agent', tool_use_id: id, subagent_type: subagentType, agentId: parentAgentId }, async () => RAN);
      return call('agent.spawn', { subagentType, parentAgentId, tool_use_id: id, prompt: 'p', description: 'd' }, async () => ({ model: 'm', agentId: 'new' }));
    },
    // A wake resumes an agent outside any Agent tool call, under the waker's loop: absent from main.
    resume: (subagentType: string, tool_use_id = '') =>
      call('agent.spawn', { subagentType, tool_use_id, prompt: 'p', description: 'd' }, async () => ({ model: 'm', agentId: 'old' })),
    tool: (tool: string, input: Record<string, unknown> = {}, agentId?: string, signal?: AbortSignal) =>
      call('tool.call', { tool, tool_use_id: 't1', ...input, agentId }, Object.assign(async () => RAN, { signal })),
    startSession: () => call('session.start', {}, async () => ({})),
    // The start of a conversation: a /clear or a resume inside the process raises this alone, never session.start.
    conversation: (source: string) => call('classic.SessionStart', { source }, async () => ({})),
    // The band above the prompt, asked of the plugin with the view on screen; resolves to what the hook answered and what its next got.
    band: async (view?: unknown, hasSurvey = false) => {
      let passed: unknown;
      const e = Object.freeze({ component: 'AbovePrompt', plugin: 'professor', props: Object.freeze({ hasSurvey, ...(view === undefined ? {} : { view }) }) });
      const answer = await call('ui.render', e, async (next: unknown) => { passed = next; return 'engine row'; });
      return { answer, passed: passed === e };
    },
    endSession: (signal?: AbortSignal) => hooks.has('session.end') ? call('session.end', {}, Object.assign(async () => ({}), { signal })) : Promise.resolve({}),
    // The engine fires these whether or not the plugin hooks them.
    announce: async (event: 'classic.SubagentStart' | 'classic.SubagentStop', id: string, type: string) => {
      if (hooks.has(event)) await call(event, { agent_id: id, agent_type: type }, async () => ({}));
    },
    caught: (name: string, e: unknown, next: Hook, failure: { kind: 'throw' | 'timeout'; message?: string } = { kind: 'throw', message: 'forced hook failure' }) => catches.get(name)!($, e, Object.assign(next, { error: { ...failure, budget: 100 }, called: false })),
  };
}

// Resolves to the hook's answer when it settled by the next turn of the event loop, else 'still running'.
const settled = (hook: Promise<unknown>) => Promise.race([hook, new Promise((resolve) => setImmediate(() => resolve('still running')))]);

const SCOPED = {
  [`${ROOT}/.claude/agents/scope-child.md`]: md('scope-child', 'visibility:\n  visible-to:\n    include: [scope-parent]\n'),
  [`${ROOT}/.claude/agents/scope-parent.md`]: md('scope-parent'),
};

suite('agents', () => {
  it("hides an agent from the main chat's listing and keeps it in its parent's", async () => {
    const run = engine(SCOPED);
    run.sub('par1', 'scope-parent');
    run.sub('gp1', 'general-purpose');
    expect(await run.attach('agent_listing_delta', AGENTS)).toEqual({ text: WITHOUT_CHILD });
    expect(await run.attach('agent_listing_delta', AGENTS, 'gp1')).toEqual({ text: WITHOUT_CHILD });
    expect(await run.attach('agent_listing_delta', AGENTS, 'par1')).toEqual({ text: AGENTS });
  });

  it('takes the type SubagentStart announced when the agent list fails, and logs the failure once per loop, on screen once per cause', async () => {
    const run = engine(SCOPED, { failAgentList: true });
    await run.announce('classic.SubagentStart', 'wf1', 'general-purpose');
    expect(await run.attach('agent_listing_delta', AGENTS, 'wf1')).toEqual({ text: WITHOUT_CHILD });
    expect((await run.spawn('scope-child', 'wf1')).deny).toContain('Agent type scope-child is not available to a general-purpose agent');
    expect(await run.attach('agent_listing_delta', AGENTS, 'fork1')).toEqual({ text: AGENTS });
    expect(await run.attach('agent_listing_delta', AGENTS, 'fork1')).toEqual({ text: AGENTS });
    // The visible-to rules list the agents first, at the agent's start; tool visibility's failure is the same cause, so it is counted.
    const first = 'professor: listing agents failed: agent list unavailable at its start; loop wf1 takes its announced type general-purpose';
    expect(run.logs).toEqual([first]);
    run.fireTimers();
    expect(run.logs).toEqual([first, 'professor: 2 more failures of the same cause within 30 s, each written to errors.jsonl (listing agents failed: agent list unavailable; each loop takes its announced type, else is treated as unknown)']);
  });

  it('applies the policy to an agent only SubagentStart or SubagentStop names, as a workflow run or a resumed agent has', async () => {
    const run = engine(SCOPED);
    await run.announce('classic.SubagentStart', 'wf1', 'general-purpose');
    await run.announce('classic.SubagentStop', 'wf2', 'scope-parent');
    expect(await run.attach('agent_listing_delta', AGENTS, 'wf1')).toEqual({ text: WITHOUT_CHILD });
    expect((await run.spawn('scope-child', 'wf1')).deny).toContain('Agent type scope-child is not available to a general-purpose agent');
    expect(await run.spawn('scope-child', 'wf2')).toEqual({ model: 'm', agentId: 'new' });
    expect([...run.logs, ...run.debugs].filter((line) => /no agent type/.test(line))).toEqual([]);
  });

  it('refuses a spawn from a loop it is not visible to, naming the rule, and lets the parent through', async () => {
    const run = engine(SCOPED);
    run.sub('par1', 'scope-parent');
    const result = await run.spawn('scope-child');
    expect(result.deny).toContain('Agent type scope-child is not available to the main chat');
    expect(result.deny).toContain(`visibility.visible-to in ${ROOT}/.claude/agents/scope-child.md`);
    expect(await run.spawn('scope-child', 'par1')).toEqual({ model: 'm', agentId: 'new' });
    expect(await run.spawn('scope-parent')).toEqual({ model: 'm', agentId: 'new' });
  });

  it('lets a wake resume an agent the waking loop may not spawn, and still refuses its fresh spawn', async () => {
    const run = engine(SCOPED);
    run.sub('par1', 'scope-parent');
    expect(await run.spawn('scope-child', 'par1')).toEqual({ model: 'm', agentId: 'new' });
    // Its children finish and the engine wakes it under the main chat's loop, outside any Agent tool call.
    expect(await run.resume('scope-child')).toEqual({ model: 'm', agentId: 'old' });
    expect(await run.resume('scope-child', 'spawn-1')).toEqual({ model: 'm', agentId: 'old' });
    expect((await run.spawn('scope-child')).deny).toContain('Agent type scope-child is not available to the main chat');
  });

  it("applies an agent's own agents block to its listing and its spawns", async () => {
    const run = engine({ [`${ROOT}/.claude/agents/boss.md`]: md('boss', 'visibility:\n  agents:\n    include: [scope-*]\n    exclude: [scope-parent]\n') });
    run.sub('b1', 'boss');
    expect(await run.attach('agent_listing_delta', AGENTS, 'b1')).toEqual({
      text: ['Available agent types for the Agent tool:', '- scope-child: Child. (Tools: Read)', '', 'When you launch multiple agents for independent work, send them in a single message.'].join('\n'),
    });
    expect((await run.spawn('Explore', 'b1')).deny).toContain(`visibility.agents in ${ROOT}/.claude/agents/boss.md admits only scope-*`);
    expect((await run.spawn('scope-parent', 'b1')).deny).toContain('excludes scope-parent');
    expect(await run.spawn('scope-child', 'b1')).toEqual({ model: 'm', agentId: 'new' });
  });

  it('scope-file rules for main and a built-in agent', async () => {
    const run = engine({
      [SCOPE]: JSON.stringify({ loops: { main: { agents: { exclude: ['general-purpose'] } } }, items: { agents: { Explore: { 'visible-to': { exclude: ['main'] } } } } }),
    });
    run.sub('gp1', 'general-purpose');
    expect(await run.attach('agent_listing_delta', AGENTS)).toEqual({
      text: AGENTS.replace('- Explore: Read-only search agent. (Tools: Read)\n', '').replace('- general-purpose: General-purpose agent. (Tools: *)\n', ''),
    });
    expect(await run.attach('agent_listing_delta', AGENTS, 'gp1')).toEqual({ text: AGENTS });
    expect((await run.spawn('Explore')).deny).toContain(`items.agents.Explore.visible-to in ${SCOPE} excludes main`);
    expect(await run.spawn('Explore', 'gp1')).toEqual({ model: 'm', agentId: 'new' });
  });
});

suite('policy reload', () => {
  const path = `${ROOT}/.claude/agents/scope-child.md`;
  const restricted = md('scope-child', 'visibility:\n  visible-to:\n    include: [main]\n');
  const expanded = md('scope-child', 'visibility:\n  visible-to:\n    include: [main, scope-parent]\n');

  it('refreshes child listings and spawns after reload-plugins without session.start, preserving the command result', async () => {
    const files = { [path]: restricted };
    const run = engine(files);
    run.sub('par1', 'scope-parent');
    expect(await run.attach('agent_listing_delta', AGENTS, 'par1')).toEqual({ text: WITHOUT_CHILD });
    expect((await run.spawn('scope-child', 'par1')).deny).toContain('admits only main');
    const result = { text: 'Plugins reloaded', context: ['reload context'], ref: 17, exitCode: 0 };
    let calls = 0;
    expect(await run.command('reload-plugins', async (e: unknown) => {
      calls++;
      expect(e).toEqual({ command: 'reload-plugins', args: '', origin: { kind: 'composer' }, presentation: { isFullscreen: true, columns: 120 } });
      files[path] = expanded;
      // The old snapshot remains in use until the built-in command finishes.
      expect(await run.attach('agent_listing_delta', AGENTS, 'par1')).toEqual({ text: WITHOUT_CHILD });
      return result;
    })).toBe(result);
    expect(calls).toBe(1);
    // No module registration or session.start accompanies an unchanged module's reload.
    expect(await run.attach('agent_listing_delta', AGENTS, 'par1')).toEqual({ text: AGENTS });
    expect(await run.spawn('scope-child', 'par1')).toEqual({ model: 'm', agentId: 'new' });
    expect(run.reads()).toEqual([path, path]);
    expect(run.logs).toEqual([]);
  });

  it('also tightens listings and spawns after reload, keeping exclude stronger than include', async () => {
    const files = { [path]: expanded };
    const run = engine(files);
    run.sub('par1', 'scope-parent');
    expect(await run.attach('agent_listing_delta', AGENTS, 'par1')).toEqual({ text: AGENTS });
    expect(await run.spawn('scope-child', 'par1')).toEqual({ model: 'm', agentId: 'new' });
    files[path] = md('scope-child', 'visibility:\n  visible-to:\n    include: [main, scope-parent]\n    exclude: [scope-parent]\n');
    await run.command('reload-plugins');
    expect(await run.attach('agent_listing_delta', AGENTS, 'par1')).toEqual({ text: WITHOUT_CHILD });
    expect((await run.spawn('scope-child', 'par1')).deny).toContain(`visibility.visible-to in ${path} excludes scope-parent`);
    expect(await run.spawn('scope-child')).toEqual({ model: 'm', agentId: 'new' });
    expect(run.reads()).toEqual([path, path]);
  });

  it('keeps the cached rules and avoids redundant reads without reload or after unrelated commands', async () => {
    const files = { [path]: restricted };
    const run = engine(files);
    run.sub('par1', 'scope-parent');
    expect(await run.attach('agent_listing_delta', AGENTS, 'par1')).toEqual({ text: WITHOUT_CHILD });
    const once = run.lists();
    files[path] = expanded;
    for (const command of [undefined, 'status', 'reload-plugins-extra']) {
      if (command !== undefined) {
        const result = { text: command, ref: 23 };
        let calls = 0;
        expect(await run.command(command, async () => { calls++; return result; })).toBe(result);
        expect(calls).toBe(1);
      }
      expect(await run.attach('agent_listing_delta', AGENTS, 'par1')).toEqual({ text: WITHOUT_CHILD });
      expect((await run.spawn('scope-child', 'par1')).deny).toContain('admits only main');
      expect(run.reads()).toEqual([path]);
      expect(run.lists()).toBe(once);
    }
  });

  it.each(['throw', 'reject'] as const)('resets after a failed reload (%s) and preserves the exact error without retrying the command', async (kind) => {
    const files = { [path]: restricted };
    const run = engine(files);
    run.sub('par1', 'scope-parent');
    expect(await run.attach('agent_listing_delta', AGENTS, 'par1')).toEqual({ text: WITHOUT_CHILD });
    const error = new Error('reload failed');
    let calls = 0;
    await expect(run.command('reload-plugins', () => {
      calls++;
      files[path] = expanded;
      if (kind === 'throw') throw error;
      return Promise.reject(error);
    })).rejects.toBe(error);
    expect(calls).toBe(1);
    expect(await run.attach('agent_listing_delta', AGENTS, 'par1')).toEqual({ text: AGENTS });
    expect(await run.spawn('scope-child', 'par1')).toEqual({ model: 'm', agentId: 'new' });
    expect(run.reads()).toEqual([path, path]);
  });

  // A signal newer than this chat's plugin load, so the watch's next look runs the reload itself.
  const signalWatch = (files: Record<string, string>) => { files[`${HOME}/.local/state/professor/reload.json`] = `{"at":${Date.now() + 1000}}\n`; };

  it.each([
    { failed: false, logs: [] },
    { failed: true, logs: ['professor: the reload watch failed: command.run: unknown command; this chat keeps the plugins it has loaded'] },
  ])("admits a spawn the new definition allows after the reload the watch runs itself (failed: $failed)", async ({ failed, logs }) => {
    const files: Record<string, string> = { [path]: restricted };
    const opts: Options = { failCommand: failed };
    const run = engine(files, opts);
    await run.startSession();
    run.sub('par1', 'scope-parent');
    expect((await run.spawn('scope-child', 'par1')).deny).toContain('admits only main');
    let during: unknown;
    opts.onCommand = async () => {
      // The old snapshot remains in use until the command settles.
      during = await run.attach('agent_listing_delta', AGENTS, 'par1');
      files[path] = expanded;
    };
    signalWatch(files);
    await run.tick();
    expect(run.commands()).toEqual([{ command: 'reload-plugins' }]);
    expect(during).toEqual({ text: WITHOUT_CHILD });
    expect(await run.spawn('scope-child', 'par1')).toEqual({ model: 'm', agentId: 'new' });
    expect(run.logs).toEqual(logs);
  });

  it.each([
    { by: 'hook', failed: false },
    { by: 'hook', failed: true },
    { by: 'watch', failed: false },
    { by: 'watch', failed: true },
  ])('re-arms missing-definition diagnostics after a $by reload (failed: $failed) and reads restored definitions', async ({ by, failed }) => {
    const dir = await logTemp();
    const opts: Options = { missingRead: path, env: { HOME, PLUGIN_LOG_DIR: dir }, runProcess: realProcess };
    const files: Record<string, string> = { [path]: restricted };
    const run = engine(files, opts);
    if (by === 'watch') await run.startSession();
    run.sub('par1', 'scope-parent');
    expect(await run.spawn('scope-child', 'par1')).toEqual({ model: 'm', agentId: 'new' });
    if (by === 'watch') {
      opts.failCommand = failed;
      signalWatch(files);
      await run.tick();
    } else {
      const reload = run.command('reload-plugins', async () => { if (failed) throw new Error('reload failed'); return {}; });
      if (failed) await expect(reload).rejects.toThrow('reload failed');
      else await reload;
    }
    expect(await run.spawn('scope-child', 'par1')).toEqual({ model: 'm', agentId: 'new' });
    opts.missingRead = undefined;
    await run.command('reload-plugins');
    expect(await run.attach('agent_listing_delta', AGENTS, 'par1')).toEqual({ text: WITHOUT_CHILD });
    expect((await run.spawn('scope-child', 'par1')).deny).toContain('admits only main');
    // The watch also reads its signal file.
    expect(run.reads().filter((read) => read === path)).toEqual([path, path, path]);
    await run.endSession();
    expect((await logRows(join(dir, 'professor'), 'debug')).filter((row) => row.event === 'agent-def-missing').map((row) => row.detail.path)).toEqual([path, path]);
    expect(run.logs.filter((line) => line.includes(path))).toEqual([]);
  });

  it('preserves fail-open diagnostics when the refreshed policy cannot be loaded', async () => {
    const opts: Options = {};
    const run = engine({ [path]: restricted }, opts);
    run.sub('par1', 'scope-parent');
    expect((await run.spawn('scope-child', 'par1')).deny).toContain('admits only main');
    await run.command('reload-plugins');
    opts.failRoot = true;
    expect(await run.attach('agent_listing_delta', AGENTS, 'par1')).toEqual({ text: AGENTS });
    expect(await run.spawn('scope-child', 'par1')).toEqual({ model: 'm', agentId: 'new' });
    expect(run.logs.join('\n')).toMatch(/rewriting.*policy root unreadable.*left whole/);
    expect(run.logs.join('\n')).toMatch(/checking.*policy root unreadable.*goes through/);
    opts.failRoot = false;
    expect((await run.spawn('scope-child', 'par1')).deny).toContain('admits only main');
  });
});

suite('skills and commands', () => {
  const FILES = {
    [`${ROOT}/.claude/skills/greet/SKILL.md`]: md('greet', 'visibility:\n  visible-to:\n    include: [helper]\n'),
    [`${HOME}/.claude/commands/kit/cmd.md`]: '---\ndescription: nested\nvisibility:\n  visible-to:\n    exclude: [main]\n---\nBody.\n',
  };

  it('hides a skill and a nested command from loops their visible-to does not admit', async () => {
    const run = engine(FILES);
    run.sub('h1', 'helper');
    expect(await run.attach('skill_listing', SKILLS)).toEqual({ text: SKILLS.replace('- greet: Greets.\n', '').replace('- kit:cmd: A nested command.\n', '') });
    expect(await run.attach('skill_listing', SKILLS, 'h1')).toEqual({ text: SKILLS });
  });

  it('refuses the Skill tool for a skill the loop may not use, by name or with a leading slash', async () => {
    const run = engine(FILES);
    run.sub('h1', 'helper');
    expect((await run.tool('Skill', { skill: 'greet' })).deny).toContain('Skill greet is not available to the main chat');
    expect((await run.tool('Skill', { skill: '/kit:cmd' })).deny).toContain('Skill kit:cmd is not available');
    expect(await run.tool('Skill', { skill: 'greet' }, 'h1')).toEqual(RAN);
    expect(await run.tool('Skill', { skill: 'other' })).toEqual(RAN);
  });

  it('logs a Skill call that names no skill and lets it through, the Skill tool itself checked', async () => {
    const dir = await logTemp();
    const run = engine(FILES, { env: { HOME, PLUGIN_LOG_DIR: dir }, runProcess: realProcess });
    expect(await run.tool('Skill', { skill: '  ' })).toEqual(RAN);
    expect(await run.tool('Skill', { skill: 7 }, 'h1')).toEqual(RAN);
    await run.endSession();
    expect((await logRows(join(dir, 'professor'), 'warnings')).map((row) => [row.event, row.msg])).toEqual([
      ['skill-unnamed', 'professor: a Skill call from loop main names no skill (its skill argument is blank); only the Skill tool itself is checked'],
      ['skill-unnamed', 'professor: a Skill call from loop h1 names no skill (its skill argument is a number); only the Skill tool itself is checked'],
    ]);
  });

  it('reads commands three directories deep and logs each directory past that it does not read', async () => {
    const deep = `${ROOT}/.claude/commands/a/b/c`;
    const run = engine({
      [`${deep}/x.md`]: md('x', 'visibility:\n  visible-to:\n    include: [helper]\n'),
      [`${deep}/d/y.md`]: md('y', 'visibility:\n  visible-to:\n    include: [helper]\n'),
    });
    expect((await run.tool('Skill', { skill: 'a:b:c:x' })).deny).toContain('Skill a:b:c:x is not available');
    expect(await run.tool('Skill', { skill: 'a:b:c:d:y' })).toEqual(RAN);
    expect(run.logs).toEqual([`professor: ${deep}/d is deeper than 3 command directories and is not read; a visibility rule in its commands is not enforced`]);
  });

  it('logs a skipped command directory only when it holds a command file below it or could not be checked', async () => {
    const dir = await logTemp();
    const deep = `${ROOT}/.claude/commands/a/b/c`;
    const run = engine({
      [`${deep}/x.md`]: md('x', 'visibility:\n  visible-to:\n    include: [helper]\n'),
      [`${deep}/nested/m/z.md`]: md('z'),
      [`${deep}/notes/readme.txt`]: 'no command here',
      [`${deep}/notes/inner/more.txt`]: 'nor here',
      [`${deep}/locked/readme.txt`]: 'unlistable',
    }, { env: { HOME, PLUGIN_LOG_DIR: dir }, runProcess: realProcess, failListAt: `${deep}/locked` });
    expect((await run.tool('Skill', { skill: 'a:b:c:x' })).deny).toContain('Skill a:b:c:x is not available');
    await run.endSession();
    expect((await logRows(join(dir, 'professor'), 'errors')).map((row) => [row.event, row.detail])).toEqual([
      ['command-dir-skipped', { path: `${deep}/nested`, depth: 3 }],
      ['command-dir-skipped', { path: `${deep}/locked`, depth: 3, error: `${deep}/locked: EACCES: permission denied, scandir '${deep}/locked'` }],
    ]);
  });

  it("applies an agent's skills block, plugin skills by plugin:name", async () => {
    const run = engine({ [`${ROOT}/.claude/agents/helper.md`]: md('helper', 'visibility:\n  skills:\n    exclude: [kit:*]\n') });
    run.sub('h1', 'helper');
    expect(await run.attach('skill_listing', SKILLS, 'h1')).toEqual({ text: SKILLS.replace('- kit:cmd: A nested command.\n', '') });
    expect((await run.tool('Skill', { skill: 'kit:cmd' }, 'h1')).deny).toContain('excludes kit:*');
  });

  it('logs viewer blocks in a skill file as ignored', async () => {
    const run = engine({ [`${ROOT}/.claude/skills/greet/SKILL.md`]: md('greet', 'visibility:\n  tools:\n    exclude: [Bash]\n') });
    expect(await run.tool('Bash', {})).toEqual(RAN);
    expect(run.logs.join('\n')).toMatch(/SKILL\.md.*visibility\.tools.*only in agent files/);
  });
});

suite('MCP', () => {
  const FILES = {
    [SCOPE]: JSON.stringify({ loops: { main: { mcp: { exclude: ['harvester/*'] } } } }),
    [`${ROOT}/.claude/agents/researcher.md`]: md('researcher', 'visibility:\n  mcp:\n    include: [harvester/search_web]\n'),
  };

  it('refuses an MCP tool call by the loop rules and lets an allowed one through', async () => {
    const run = engine(FILES);
    run.sub('r1', 'researcher');
    expect((await run.tool('mcp__harvester__search_web', { query: 'x' })).deny).toContain(`loops.main.mcp in ${SCOPE} excludes harvester/*`);
    expect(await run.tool('mcp__harvester__search_web', { query: 'x' }, 'r1')).toEqual(RAN);
    expect((await run.tool('mcp__docs__read', {}, 'r1')).deny).toContain('admits only harvester/search_web');
    expect(await run.tool('mcp__docs__read', {})).toEqual(RAN);
    expect(await run.tool('mcp__chat__call', { target: 'scratch', message: 'hello' })).toEqual(RAN);
  });

  it("drops a server's instructions only for a loop that may use none of its tools", async () => {
    const run = engine(FILES);
    run.sub('r1', 'researcher');
    expect(await run.attach('mcp_instructions_delta', MCP)).toEqual({ text: MCP.replace('## harvester\nRead a web page → read.\n\n', '') });
    expect(await run.attach('mcp_instructions_delta', MCP, 'r1')).toEqual({ text: MCP.replace('\n\n## chat\nMessage a chat → call.', '').replace('\n\n## docs\nDocs.', '') });
    const spaced = engine({ [SCOPE]: JSON.stringify({ loops: { main: { mcp: { exclude: ['my  srv'] } } } }) });
    expect(await spaced.attach('mcp_instructions_delta', `${MCP}\n\n## my  srv\nMine.`)).toEqual({ text: MCP });
    expect((await spaced.tool('mcp__my__srv__read', {})).deny).toContain('excludes my  srv');
  });

  it('hides MCP and built-in tools from the deferred list per loop', async () => {
    const run = engine({ ...FILES, [`${ROOT}/.claude/agents/researcher.md`]: md('researcher', 'visibility:\n  tools:\n    exclude: [WebFetch]\n') });
    run.sub('r1', 'researcher');
    expect(await run.attach('deferred_tools_delta', DEFERRED)).toEqual({ text: DEFERRED.replace('mcp__harvester__search_web\n', '') });
    expect(await run.attach('deferred_tools_delta', DEFERRED, 'r1')).toEqual({ text: DEFERRED.replace('WebFetch\n', '') });
  });
});

suite('built-in tools', () => {
  it("refuses a built-in tool by an agent's tools block and by a scope-file loop rule", async () => {
    const run = engine({
      [`${ROOT}/.claude/agents/researcher.md`]: md('researcher', 'visibility:\n  tools:\n    include: [Read, Web*]\n    exclude: [WebFetch]\n'),
      [SCOPE]: JSON.stringify({ loops: { Explore: { tools: { exclude: ['WebFetch'] } } } }),
    });
    run.sub('r1', 'researcher');
    run.sub('e1', 'Explore');
    expect((await run.tool('Bash', { command: 'ls' }, 'r1')).deny).toContain('Tool Bash is not available to a researcher agent');
    expect((await run.tool('WebFetch', {}, 'r1')).deny).toContain('excludes WebFetch');
    expect(await run.tool('WebSearch', {}, 'r1')).toEqual(RAN);
    expect((await run.tool('WebFetch', {}, 'e1')).deny).toContain(`loops.Explore.tools in ${SCOPE}`);
    expect(await run.tool('WebFetch', {})).toEqual(RAN);
  });
});

suite('plugin tier', () => {
  const CFG = '/cfg';
  const MARKET = '/market';
  const ROOTED = `${MARKET}/plugins/flights`;
  const only = (who: string) => `visibility:\n  visible-to:\n    include: [${who}]\n`;
  const FILES: Record<string, string> = {
    [`${CFG}/settings.json`]: JSON.stringify({ enabledPlugins: { 'flights@professor': true, 'extra@hub': true, 'idle@professor': false } }),
    [`${CFG}/plugins/known_marketplaces.json`]: JSON.stringify({
      professor: { source: { source: 'directory', path: MARKET }, installLocation: MARKET },
      hub: { source: { source: 'github', repo: 'a/hub' }, installLocation: '/hub' },
    }),
    [`${CFG}/plugins/installed_plugins.json`]: JSON.stringify({ version: 2, plugins: { 'extra@hub': [{ scope: 'user', installPath: '/cache/hub/extra/1.0.0' }], 'flights@professor': [{ scope: 'user', installPath: '/cache/stale/flights' }] } }),
    [`${MARKET}/.claude-plugin/marketplace.json`]: JSON.stringify({ plugins: [{ name: 'flights', source: './plugins/flights' }, { name: 'idle', source: './plugins/idle' }] }),
    [`${ROOTED}/agents/diff-checker.md`]: md('diff-checker', only('flights:lander')),
    [`${ROOTED}/agents/lander.md`]: md('lander', only('main')),
    [`${ROOTED}/agents/spec-checker-file.md`]: md('spec-checker', only('flights:lander')),
    [`${ROOTED}/agents/nameless.md`]: `---\ndescription: no name\n${only('main')}---\nBody.\n`,
    [`${ROOTED}/commands/doctor.md`]: `---\ndescription: doctor\n${only('main')}---\nBody.\n`,
    [`${ROOTED}/commands/team/plan.md`]: `---\ndescription: plan\n${only('flights:lander')}---\nBody.\n`,
    [`${ROOTED}/skills/lander-inventory/SKILL.md`]: md('inventory-by-name', only('flights:lander')),
    '/cache/hub/extra/1.0.0/agents/ghost.md': md('ghost', only('boss')),
    '/cache/stale/flights/agents/stale.md': md('stale', only('boss')),
    [`${MARKET}/plugins/idle/agents/idle.md`]: md('idle', only('boss')),
  };
  const ENV = { HOME, CLAUDE_CONFIG_DIR: CFG };
  const LISTED = ['Available agent types for the Agent tool:', '- general-purpose: General-purpose agent. (Tools: *)', '- flights:diff-checker: Hunts. (Tools: Read, Grep)', '- flights:lander: Lands. (Tools: *)', '', 'When you launch multiple agents for independent work, send them in a single message.'].join('\n');
  const DIFF_CHECKER = '- flights:diff-checker: Hunts. (Tools: Read, Grep)\n';
  const LANDER = '- flights:lander: Lands. (Tools: *)\n';
  const INVENTORY = ['The following skills are available for use with the Skill tool:', '', '- greet: Greets.', '- flights:doctor: Doctor.', '- flights:team:plan: Plan.', '- flights:lander-inventory: Inventory of the landing.'].join('\n');

  it("refuses main the plugin agent only the lander may spawn, and lets the lander spawn it", async () => {
    const run = engine(FILES, { env: ENV });
    run.sub('l1', 'flights:lander');
    run.sub('h1', 'flights:diff-checker');
    expect((await run.spawn('flights:diff-checker')).deny).toBe(`Agent type flights:diff-checker is not available to the main chat: visibility.visible-to in ${ROOTED}/agents/diff-checker.md admits only flights:lander. Delegate the task to flights:lander, or choose another agent type.`);
    expect(await run.spawn('flights:diff-checker', 'l1')).toEqual({ model: 'm', agentId: 'new' });
    expect(await run.spawn('flights:lander')).toEqual({ model: 'm', agentId: 'new' });
    expect((await run.spawn('flights:lander', 'h1')).deny).toBe(`Agent type flights:lander is not available to a flights:diff-checker agent: visibility.visible-to in ${ROOTED}/agents/lander.md admits only main. Delegate the task to the main chat, or choose another agent type.`);
  });

  it('names a plugin agent by its frontmatter name, else its file stem, never its file name alone', async () => {
    const run = engine(FILES, { env: ENV });
    expect((await run.spawn('flights:spec-checker')).deny).toContain(`in ${ROOTED}/agents/spec-checker-file.md admits only flights:lander`);
    run.sub('h1', 'flights:diff-checker');
    expect((await run.spawn('flights:nameless', 'h1')).deny).toContain(`in ${ROOTED}/agents/nameless.md admits only main`);
    expect(await run.spawn('flights:spec-checker-file')).toEqual({ model: 'm', agentId: 'new' });
  });

  it('hides a plugin agent from the listing of every loop its visible-to does not admit', async () => {
    const run = engine(FILES, { env: ENV });
    run.sub('l1', 'flights:lander');
    run.sub('h1', 'flights:diff-checker');
    expect(await run.attach('agent_listing_delta', LISTED)).toEqual({ text: LISTED.replace(DIFF_CHECKER, '') });
    expect(await run.attach('agent_listing_delta', LISTED, 'l1')).toEqual({ text: LISTED.replace(LANDER, '') });
    expect(await run.attach('agent_listing_delta', LISTED, 'h1')).toEqual({ text: LISTED.replace(DIFF_CHECKER, '').replace(LANDER, '') });
  });

  it('names plugin skills by directory and commands by path, hides them from the listing and refuses the Skill tool', async () => {
    const run = engine(FILES, { env: ENV });
    run.sub('l1', 'flights:lander');
    expect(await run.attach('skill_listing', INVENTORY)).toEqual({ text: INVENTORY.replace('- flights:team:plan: Plan.\n', '').replace('\n- flights:lander-inventory: Inventory of the landing.', '') });
    expect(await run.attach('skill_listing', INVENTORY, 'l1')).toEqual({ text: INVENTORY.replace('- flights:doctor: Doctor.\n', '') });
    expect((await run.tool('Skill', { skill: 'flights:lander-inventory' })).deny).toBe(`Skill flights:lander-inventory is not available to the main chat: visibility.visible-to in ${ROOTED}/skills/lander-inventory/SKILL.md admits only flights:lander. Delegate the task to flights:lander, or do the task without this skill.`);
    expect((await run.tool('Skill', { skill: '/flights:team:plan' })).deny).toContain(`in ${ROOTED}/commands/team/plan.md admits only flights:lander`);
    expect((await run.tool('Skill', { skill: 'flights:doctor' }, 'l1')).deny).toContain(`in ${ROOTED}/commands/doctor.md admits only main`);
    expect(await run.tool('Skill', { skill: 'flights:lander-inventory' }, 'l1')).toEqual(RAN);
    expect(await run.tool('Skill', { skill: 'flights:doctor' })).toEqual(RAN);
  });

  it('resolves a directory marketplace through its listing, any other kind through installed_plugins.json, and skips plugins that are off', async () => {
    const run = engine(FILES, { env: ENV });
    expect((await run.spawn('extra:ghost')).deny).toContain('in /cache/hub/extra/1.0.0/agents/ghost.md admits only boss');
    expect((await run.spawn('flights:diff-checker')).deny).toContain(`in ${ROOTED}/agents/diff-checker.md`);
    expect(await run.spawn('flights:stale')).toEqual({ model: 'm', agentId: 'new' });
    expect(await run.spawn('idle:idle')).toEqual({ model: 'm', agentId: 'new' });
  });

  it('finds the plugin records under ~/.claude when CLAUDE_CONFIG_DIR is unset', async () => {
    const moved = Object.fromEntries(Object.entries(FILES).map(([path, text]) => [path.replace(CFG, `${HOME}/.claude`), text]));
    const run = engine(moved);
    expect((await run.spawn('flights:diff-checker')).deny).toContain(`in ${ROOTED}/agents/diff-checker.md admits only flights:lander`);
  });

  it('logs a directory marketplace listing that cannot be read as an error with its path and gives its plugin no root, never the cached copy', async () => {
    const dir = await logTemp();
    const listing = `${MARKET}/.claude-plugin/marketplace.json`;
    const run = engine(FILES, { env: { ...ENV, PLUGIN_LOG_DIR: dir }, runProcess: realProcess, failRead: listing });
    expect((await run.spawn('extra:ghost')).deny).toContain('in /cache/hub/extra/1.0.0/agents/ghost.md admits only boss');
    expect(await run.spawn('flights:stale')).toEqual({ model: 'm', agentId: 'new' });
    expect(await run.spawn('flights:diff-checker')).toEqual({ model: 'm', agentId: 'new' });
    await run.endSession();
    const logs = join(dir, 'professor');
    expect((await logRows(logs, 'errors')).map((row) => [row.event, row.msg, row.detail])).toEqual([
      ['plugin-record-unreadable', `professor: reading ${listing} failed: EACCES: permission denied, open '${listing}'; plugin definitions that depend on it are not read`, { error: `EACCES: permission denied, open '${listing}'`, path: listing }],
    ]);
    expect(await logRows(logs, 'warnings')).toEqual([]);
  });

  it('gives no plugin a root when known_marketplaces.json cannot be read, not even one from another marketplace kind', async () => {
    const dir = await logTemp();
    const known = `${CFG}/plugins/known_marketplaces.json`;
    const run = engine(FILES, { env: { ...ENV, PLUGIN_LOG_DIR: dir }, runProcess: realProcess, failRead: known });
    expect(await run.spawn('extra:ghost')).toEqual({ model: 'm', agentId: 'new' });
    expect(await run.spawn('flights:stale')).toEqual({ model: 'm', agentId: 'new' });
    expect(await run.spawn('flights:diff-checker')).toEqual({ model: 'm', agentId: 'new' });
    await run.endSession();
    const logs = join(dir, 'professor');
    expect((await logRows(logs, 'errors')).map((row) => [row.event, row.detail])).toEqual([
      ['plugin-record-unreadable', { error: `EACCES: permission denied, open '${known}'`, path: known }],
    ]);
    expect(await logRows(logs, 'warnings')).toEqual([]);
  });

  it('logs a plugin record of the wrong shape as an error once and gives every plugin that depends on it no root, without a warning', async () => {
    const dir = await logTemp();
    const installed = `${CFG}/plugins/installed_plugins.json`;
    const run = engine({ ...FILES, [installed]: '{"plugins": []}' }, { env: { ...ENV, PLUGIN_LOG_DIR: dir }, runProcess: realProcess });
    expect((await run.spawn('flights:diff-checker')).deny).toContain(`in ${ROOTED}/agents/diff-checker.md admits only flights:lander`);
    expect(await run.spawn('extra:ghost')).toEqual({ model: 'm', agentId: 'new' });
    await run.endSession();
    const logs = join(dir, 'professor');
    expect((await logRows(logs, 'errors')).map((row) => [row.event, row.msg, row.detail])).toEqual([
      ['plugin-record-unreadable', `professor: ${installed} is not a plugin record: plugins is not an object; plugin definitions that depend on it are not read`, { error: 'plugins is not an object', path: installed }],
    ]);
    expect(await logRows(logs, 'warnings')).toEqual([]);
  });

  it('falls back to installed_plugins.json when the directory listing lacks the plugin, and warns of an enabled plugin no record roots, apart from a plugin that is off', async () => {
    const dir = await logTemp();
    const settings = JSON.stringify({ enabledPlugins: { 'flights@professor': true, 'lost@nowhere': true, 'idle@professor': false } });
    const run = engine({ ...FILES, [`${CFG}/settings.json`]: settings, [`${MARKET}/.claude-plugin/marketplace.json`]: '{"plugins": []}' }, { env: { ...ENV, PLUGIN_LOG_DIR: dir }, runProcess: realProcess });
    expect((await run.spawn('flights:stale')).deny).toContain('in /cache/stale/flights/agents/stale.md admits only boss');
    expect(await run.spawn('flights:diff-checker')).toEqual({ model: 'm', agentId: 'new' });
    await run.endSession();
    const logs = join(dir, 'professor');
    expect(await logRows(logs, 'errors')).toEqual([]);
    expect((await logRows(logs, 'warnings')).map((row) => [row.event, row.msg, row.detail])).toEqual([
      ['plugin-root-unresolved', `professor: plugin lost@nowhere is enabled but no record under ${CFG}/plugins gives its root; its agents, commands and skills are not read`, { plugin: 'lost@nowhere', config: CFG }],
    ]);
  });

  it('reads no plugin record and logs nothing when settings.json is absent', async () => {
    const dir = await logTemp();
    const { [`${CFG}/settings.json`]: _settings, ...without } = FILES;
    const present = engine(FILES, { env: ENV });
    expect((await present.spawn('flights:diff-checker')).deny).toContain('admits only flights:lander');
    const run = engine(without, { env: { ...ENV, PLUGIN_LOG_DIR: dir }, runProcess: realProcess });
    expect(await run.spawn('flights:diff-checker')).toEqual({ model: 'm', agentId: 'new' });
    await run.endSession();
    expect(run.reads()).toEqual([]);
    expect(await logRows(join(dir, 'professor'), 'errors')).toEqual([]);
    expect(await logRows(join(dir, 'professor'), 'warnings')).toEqual([]);
  });
});

suite('discovery and failure', () => {
  it('changes nothing and logs nothing when no rule exists', async () => {
    const run = engine({ [`${ROOT}/.claude/agents/scope-child.md`]: md('scope-child') });
    expect(await run.attach('agent_listing_delta', AGENTS)).toEqual({ text: AGENTS });
    expect(await run.tool('Bash', {})).toEqual(RAN);
    expect(run.logs).toEqual([]);
  });

  it('leaves another attachment kind untouched without reading anything', async () => {
    const run = engine(SCOPED);
    expect(await run.attach('todo_reminder', AGENTS)).toEqual({ text: AGENTS });
    expect(run.lists()).toBe(0);
  });

  it('reads the user tier from CLAUDE_CONFIG_DIR, else ~/.claude, definitions and scope file alike', async () => {
    const kid = md('kid', 'visibility:\n  visible-to:\n    include: [boss]\n');
    const viaConfig = engine({ '/cfg/agents/kid.md': kid }, { env: { HOME, CLAUDE_CONFIG_DIR: '/cfg' } });
    expect((await viaConfig.spawn('kid')).deny).toContain('admits only boss');
    const viaHome = engine({ [`${HOME}/.claude/tool-visibility-controller.json`]: '{"loops": {"main": {"tools": {"exclude": ["Bash"]}}}}' });
    expect((await viaHome.tool('Bash', {})).deny).toContain(`loops.main.tools in ${HOME}/.claude/tool-visibility-controller.json`);
    const otherAccount = engine({ [`${HOME}/.claude/tool-visibility-controller.json`]: '{"loops": {"main": {"tools": {"exclude": ["Bash"]}}}}' }, { env: { HOME, CLAUDE_CONFIG_DIR: '/cfg' }, root: `${HOME}/proj` });
    expect(await otherAccount.tool('Bash', {})).toEqual(RAN);
  });

  it('the nearest definition of a name wins, its absent key included', async () => {
    const near = engine({
      '/work/.claude/agents/kid.md': md('kid', 'visibility:\n  visible-to:\n    include: [far]\n'),
      [`${ROOT}/.claude/agents/kid.md`]: md('kid', 'visibility:\n  visible-to:\n    include: [near]\n'),
    });
    expect((await near.spawn('kid')).deny).toContain('admits only near');
    const unscoped = engine({ [`${HOME}/.claude/agents/kid.md`]: md('kid', 'visibility:\n  visible-to:\n    include: [boss]\n'), [`${ROOT}/.claude/agents/kid.md`]: md('kid') });
    expect(await unscoped.spawn('kid')).toEqual({ model: 'm', agentId: 'new' });
  });

  it('a nearer scope file replaces a farther one key by key', async () => {
    const run = engine({
      [`${HOME}/.claude/tool-visibility-controller.json`]: '{"loops": {"main": {"tools": {"exclude": ["Bash"]}, "mcp": {"exclude": ["docs"]}}}}',
      [SCOPE]: '{"loops": {"main": {"tools": {"exclude": ["Read"]}}}}',
    });
    expect(await run.tool('Bash', {})).toEqual(RAN);
    expect((await run.tool('Read', {})).deny).toContain(SCOPE);
    expect((await run.tool('mcp__docs__read', {})).deny).toContain(`${HOME}/.claude/tool-visibility-controller.json`);
  });

  it('logs a malformed block with its file and ignores only that block', async () => {
    const run = engine({ [`${ROOT}/.claude/agents/kid.md`]: md('kid', 'visibility:\n  visible-to:\n    include: boss\n  tools:\n    exclude: [Bash]\n') });
    run.sub('k1', 'kid');
    expect(await run.spawn('kid')).toEqual({ model: 'm', agentId: 'new' });
    expect((await run.tool('Bash', {}, 'k1')).deny).toContain('Tool Bash');
    expect(run.logs.join('\n')).toMatch(/kid\.md.*visibility\.visible-to\.include.*not a list.*ignored/);
  });

  it('logs an invalid scope file and ignores it', async () => {
    const run = engine({ [SCOPE]: '{ "loops": ', ...SCOPED });
    expect((await run.spawn('scope-child')).deny).toBeDefined();
    expect(run.logs.join('\n')).toMatch(/tool-visibility-controller\.json.*not valid JSON.*ignored/);
  });

  it('logs an unreadable definition, which still overrides a lower tier', async () => {
    const path = `${ROOT}/.claude/agents/kid.md`;
    const run = engine({ [`${HOME}/.claude/agents/kid.md`]: md('kid', 'visibility:\n  visible-to:\n    include: [boss]\n'), [path]: md('kid') }, { failRead: path });
    expect(await run.spawn('kid')).toEqual({ model: 'm', agentId: 'new' });
    expect(run.logs.join('\n')).toMatch(/kid\.md.*EACCES/);
  });

  // A tree of overriding tiers, every kind of definition, and unreadable and missing files: the policy and the rows are what one call after another gave.
  const OVERRIDING = (): Record<string, string> => ({
    [`${HOME}/.claude/agents/kid.md`]: md('kid', 'visibility:\n  visible-to:\n    include: [boss]\n'),
    [`${ROOT}/.claude/agents/kid.md`]: md('kid'),
    [`${HOME}/.claude/agents/solo.md`]: md('solo', 'visibility:\n  visible-to:\n    include: [boss]\n'),
    [`${HOME}/.claude/agents/a-locked.md`]: md('a-locked'),
    [`${HOME}/.claude/agents/b-locked.md`]: md('b-locked'),
    [`${HOME}/.claude/agents/c-gone.md`]: md('c-gone'),
    [`${HOME}/.claude/commands/ns/deep.md`]: md('deep', 'visibility:\n  visible-to:\n    include: [boss]\n'),
    [`${HOME}/.claude/skills/greet/SKILL.md`]: md('greet', 'visibility:\n  visible-to:\n    include: [boss]\n'),
    [`${HOME}/.claude/skills/locked/SKILL.md`]: md('locked'),
    [`${ROOT}/.claude/skills/greet/SKILL.md`]: md('greet'),
    [`${ROOT}/.claude/skills/bad/SKILL.md`]: md('bad', 'visibility:\n  visible-to:\n    only: [boss]\n'),
    ...SCOPED,
  });

  it('gives the policy and the rows of one file call after another when the tiers override each other and files fail', async () => {
    const files = OVERRIDING();
    const dir = await logTemp();
    const run = engine(files, { env: { HOME, PLUGIN_LOG_DIR: dir }, runProcess: realProcess, failReads: [`${HOME}/.claude/agents/a-locked.md`, `${HOME}/.claude/agents/b-locked.md`, `${HOME}/.claude/skills/locked/SKILL.md`], missingRead: `${HOME}/.claude/agents/c-gone.md` });
    expect((await run.spawn('kid')).agentId).toBe('new');
    expect((await run.spawn('solo')).deny).toContain('admits only boss');
    expect((await run.tool('Skill', { skill: 'ns:deep' })).deny).toContain('admits only boss');
    expect(await run.tool('Skill', { skill: 'greet' })).toEqual(RAN);
    expect((await run.spawn('scope-child')).deny).toContain('scope-parent');
    const refused = (path: string) => `professor: reading ${path} failed: EACCES: permission denied, open '${path}'`;
    expect(run.logs).toEqual([
      `${refused(`${HOME}/.claude/agents/a-locked.md`)}; a-locked has no visibility rule; fix: make the file readable, or remove it`,
      `${refused(`${HOME}/.claude/agents/b-locked.md`)}; b-locked has no visibility rule; fix: make the file readable, or remove it`,
      `${refused(`${HOME}/.claude/skills/locked/SKILL.md`)}; locked has no visibility rule; fix: make the file readable, or remove it`,
      `professor: ${ROOT}/.claude/skills/bad/SKILL.md: visibility.visible-to has an unknown key \"only\"; use include or exclude; that block is ignored`,
    ]);
    await run.endSession();
    const logs = join(dir, 'professor');
    expect((await logRows(logs, 'debug')).filter((row) => row.event === 'agent-def-missing').map((row) => row.msg)).toEqual([`professor: ${HOME}/.claude/agents/c-gone.md is gone since it was listed (professor: $.fs.read(${HOME}/.claude/agents/c-gone.md) failed: ENOENT); definition is skipped; other definitions are still read`]);
    expect((await logRows(logs, 'errors')).map((row) => row.event)).toEqual(['agent-def-unreadable', 'agent-def-unreadable', 'agent-def-unreadable', 'frontmatter-problem']);
  });

  it('keeps its file calls in flight together, never past the bound, and takes far less time than the calls one after another', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    try {
      const files = OVERRIDING();
      for (let n = 0; n < 40; n += 1) files[`${HOME}/.claude/agents/bulk-${n}.md`] = md(`bulk-${n}`);
      for (let n = 0; n < 12; n += 1) files[`${ROOT}/.claude/skills/skill-${n}/SKILL.md`] = md(`skill-${n}`);
      const DELAY = 100;
      const run = engine(files, { latency: DELAY });
      let answered = false;
      void run.attach('agent_listing_delta', AGENTS).then(() => { answered = true; });
      let ticks = 0;
      for (; !answered && ticks < 2000; ticks += 1) await vi.advanceTimersByTimeAsync(DELAY);
      const { peak, total } = run.calls();
      expect({ answered, peak, total, ticks }).toEqual({ answered: true, peak: 32, total: 105, ticks: 7 });
    } finally {
      vi.useRealTimers();
    }
  });

  it('skips a missing definition without masking a farther rule or staling the rest of the inventory', async () => {
    const path = `${ROOT}/.claude/agents/kid.md`;
    const files = {
      [`${HOME}/.claude/agents/kid.md`]: md('kid', 'visibility:\n  visible-to:\n    include: [boss]\n'),
      [path]: md('kid'),
      ...SCOPED,
    };
    const run = engine(files, { missingRead: path });
    expect((await run.spawn('kid')).deny).toContain('admits only boss');
    expect(await run.attach('agent_listing_delta', AGENTS)).toEqual({ text: WITHOUT_CHILD });
    expect((await run.spawn('scope-child')).deny).toContain('scope-parent');
    expect(run.logs.filter((line) => line.includes(path))).toEqual([]);
  });

  it('records a missing path as one debug row even across duplicate tiers, off screen, and reads a restored definition in the next session', async () => {
    const dir = await logTemp();
    const path = `${ROOT}/.claude/agents/kid.md`;
    const opts: Options = { env: { HOME, CLAUDE_CONFIG_DIR: `${ROOT}/.claude`, PLUGIN_LOG_DIR: dir }, missingRead: path, runProcess: realProcess };
    const run = engine({ [path]: md('kid', 'visibility:\n  visible-to:\n    include: [boss]\n'), ...SCOPED }, opts);
    expect(await run.spawn('kid')).toEqual({ model: 'm', agentId: 'new' });
    opts.missingRead = undefined;
    await run.startSession();
    expect((await run.spawn('kid')).deny).toContain('admits only boss');
    opts.missingRead = path;
    await run.startSession();
    expect(await run.spawn('kid')).toEqual({ model: 'm', agentId: 'new' });
    await run.endSession();
    const gone = `professor: ${path} is gone since it was listed (professor: $.fs.read(${path}) failed: ENOENT); definition is skipped; other definitions are still read`;
    const logs = join(dir, 'professor');
    expect((await logRows(logs, 'debug')).filter((row) => row.event === 'agent-def-missing').map((row) => [row.level, row.msg])).toEqual([['debug', gone], ['debug', gone]]);
    expect(await logRows(logs, 'errors')).toEqual([]);
    expect(run.logs).toEqual([]);
  });

  it.each([
    ['agents/kid.md', 'agents/kid.md', 'kid'],
    ['commands/greet.md', 'commands/greet.md', 'greet'],
    ['skills/greet/SKILL.md', 'skills/greet/SKILL.md', 'greet'],
  ])('skips a missing %s without masking the farther visibility rule', async (near, far, name) => {
    const path = `${ROOT}/.claude/${near}`;
    const run = engine({
      [`${HOME}/.claude/${far}`]: md(name, 'visibility:\n  visible-to:\n    include: [boss]\n'),
      [path]: md(name),
    }, { missingRead: path });
    const result = near.startsWith('agents/') ? await run.spawn(name) : await run.tool('Skill', { skill: name });
    expect(result.deny).toContain('admits only boss');
    expect(run.logs.filter((line) => line.includes(path))).toEqual([]);
  });

  it('shows an unresolved identity diagnostic naming the unchecked action and recovery, without restricting work', async () => {
    const run = engine({ ...SCOPED, [SCOPE]: '{"loops":{"main":{"tools":{"exclude":["Bash"]}}}}' });
    await run.announce('classic.SubagentStart', 'ghost', '');
    expect(await run.tool('Bash', {}, 'ghost')).toEqual(RAN);
    expect(await run.attach('agent_listing_delta', AGENTS, 'ghost')).toEqual({ text: AGENTS });
    expect(run.logs.filter((line) => /no agent type/.test(line))).toEqual([
      expect.stringMatching(/ghost.*no agent type.*checking Bash.*unchecked.*restore.*SubagentStart/),
    ]);
  });

  it.each(['tool.call', 'agent.spawn'])('shows a hook failure diagnostic with %s reason, item and loop while proceeding', async (event) => {
    const run = engine(SCOPED);
    let called = 0;
    const e = event === 'tool.call'
      ? { tool: 'Bash', agentId: 'worker1' }
      : { subagentType: 'scope-child', parentAgentId: 'worker1' };
    expect(await run.caught(event, e, async () => { called++; return RAN; })).toEqual(RAN);
    expect(called).toBe(1);
    expect(run.logs).toEqual([
      expect.stringContaining(`${event} failed; proceeding unchecked`),
    ]);
    expect(run.logs[0]).toContain('throw: forced hook failure');
    expect(run.logs[0]).toContain(event === 'tool.call' ? 'Bash' : 'scope-child');
    expect(run.logs[0]).toContain('worker1');
  });

  it.each(['throw', 'timeout'] as const)('reports an attachment hook failure (%s) and preserves the entire result', async (kind) => {
    const run = engine(SCOPED);
    const result = { text: AGENTS, extra: 'kept' };
    let called = 0;
    expect(await run.caught('prompt.attachment', { type: 'agent_listing_delta', agentId: 'worker1' }, async () => { called++; return result; }, { kind, message: 'attachment hook stalled' })).toBe(result);
    expect(called).toBe(1);
    expect(run.logs).toEqual([expect.stringContaining('prompt.attachment failed; proceeding unchecked')]);
    expect(run.logs[0]).toContain(`${kind}: attachment hook stalled`);
    expect(run.logs[0]).toContain('agent_listing_delta');
    expect(run.logs[0]).toContain('worker1');
  });

  it('logs an unlistable directory and leaves the listing whole', async () => {
    const run = engine(SCOPED, { failList: true });
    expect(await run.attach('agent_listing_delta', AGENTS)).toEqual({ text: AGENTS });
    expect(run.logs.join('\n')).toMatch(/EACCES/);
  });

  it('fails open with a visible error when a sub-agent the agent list names resolves to no agent type', async () => {
    const run = engine({ ...SCOPED, [SCOPE]: '{"loops": {"main": {"tools": {"exclude": ["Bash"]}}}}' });
    run.sub('ghost', '');
    expect(await run.attach('agent_listing_delta', AGENTS, 'ghost')).toEqual({ text: AGENTS });
    expect(await run.spawn('scope-child', 'ghost')).toEqual({ model: 'm', agentId: 'new' });
    expect(await run.tool('Bash', {}, 'ghost')).toEqual(RAN);
    expect(run.logs.join('\n')).toMatch(/ghost.*no agent type/);
  });

  it('shows an unresolved-loop error once, whatever its listings, spawns and calls', async () => {
    const run = engine({ ...SCOPED, [SCOPE]: '{"loops": {"main": {"tools": {"exclude": ["Bash"]}}}}' });
    await run.announce('classic.SubagentStart', 'fork1', '');
    await run.announce('classic.SubagentStop', 'fork2', '');
    for (const type of ['deferred_tools_delta', 'skill_listing', 'agent_listing_delta', 'mcp_instructions_delta']) await run.attach(type, AGENTS, 'fork1');
    await run.spawn('scope-child', 'fork1');
    await run.tool('Bash', {}, 'fork1');
    await run.tool('Bash', {}, 'fork1');
    await run.attach('agent_listing_delta', AGENTS, 'fork2');
    expect(run.logs.filter((line) => line.includes('fork1') && /no agent type/.test(line))).toHaveLength(1);
    expect(run.logs.filter((line) => line.includes('fork2') && /no agent type/.test(line))).toHaveLength(1);
  });

  it('keeps an engine-owned loop, an id no agent list row or announcement names, off screen and out of errors', async () => {
    const { dir, run } = await logged({ ...SCOPED, [SCOPE]: '{"loops": {"main": {"tools": {"exclude": ["Bash"]}}}}' });
    await run.startSession();
    for (let i = 0; i < 2; i++) expect(await run.attach('agent_listing_delta', AGENTS, 'a618e522ea6419016')).toEqual({ text: AGENTS });
    expect(await run.tool('Bash', {}, 'a618e522ea6419016')).toEqual(RAN);
    await run.endSession();
    expect(run.logs).toEqual([]);
    const logs = join(dir, 'professor');
    expect(await logRows(logs, 'errors')).toEqual([]);
    expect(await logRows(logs, 'debug')).toEqual([expect.objectContaining({ level: 'debug', event: 'engine-loop-unchecked', where: 'hooks/visibility.ts#logUnresolved', detail: { agentId: 'a618e522ea6419016', action: 'rewriting agent_listing_delta' } })]);
  });

  it('raises the unresolved-loop error for a loop first missed unnamed and announced untyped later', async () => {
    const { run, rows } = await logged({ ...SCOPED, [SCOPE]: '{"loops": {"main": {"tools": {"exclude": ["Bash"]}}}}' });
    await run.startSession();
    expect(await run.tool('Bash', {}, 'late')).toEqual(RAN);
    await run.announce('classic.SubagentStop', 'late', '');
    expect(await run.tool('Bash', {}, 'late')).toEqual(RAN);
    await run.endSession();
    expect(await rows('debug')).toEqual([expect.objectContaining({ event: 'engine-loop-unchecked' })]);
    expect(await rows('errors')).toEqual([expect.objectContaining({ event: 'name-unresolved', detail: { agentId: 'late', action: expect.any(String) } })]);
  });

  it('settles a call and a listing at their abort while the shared policy load still runs, unchecked and off screen; the load still serves later hooks', async () => {
    let release!: () => void;
    const run = engine({ ...SCOPED, [SCOPE]: '{"loops":{"main":{"tools":{"exclude":["Bash"]}}}}' }, { holdRoot: new Promise<void>((resolve) => { release = resolve; }) });
    const [starter, waiter, lister, late] = [new AbortController(), new AbortController(), new AbortController(), new AbortController()];
    const first = run.tool('Bash', {}, undefined, starter.signal);
    const second = run.tool('Bash', {}, undefined, waiter.signal);
    const listing = run.attach('agent_listing_delta', AGENTS, undefined, lister.signal);
    waiter.abort();
    lister.abort();
    expect([await settled(second), await settled(listing)]).toEqual([RAN, { text: AGENTS }]);
    starter.abort();
    expect(await settled(first)).toEqual(RAN);
    late.abort();
    expect(await settled(run.tool('Bash', {}, undefined, late.signal))).toEqual(RAN);
    release();
    expect(await run.tool('Bash')).toEqual({ deny: `Tool Bash is not available to the main chat: loops.main.tools in ${SCOPE} excludes Bash. Use another tool.` });
    expect(run.logs).toEqual([]);
  });

  it('settles a sub-agent call at its abort while its agent-type lookup is held, never denying', async () => {
    let release!: () => void;
    const run = engine({ ...SCOPED, [SCOPE]: '{"loops":{"scope-child":{"tools":{"exclude":["Bash"]}}}}' }, { holdAgentList: new Promise<void>((resolve) => { release = resolve; }) });
    run.sub('w1', 'scope-child');
    const signal = new AbortController();
    const call = run.tool('Bash', {}, 'w1', signal.signal);
    await new Promise((resolve) => setImmediate(resolve));
    signal.abort();
    expect(await settled(call)).toEqual(RAN);
    release();
    expect(await run.tool('Bash', {}, 'w1')).toEqual({ deny: `Tool Bash is not available to a scope-child agent: loops.scope-child.tools in ${SCOPE} excludes Bash. Use another tool.` });
    expect(run.logs).toEqual([]);
  });

  it('reads the definitions once per session and again after a new session starts', async () => {
    const run = engine(SCOPED);
    await run.attach('agent_listing_delta', AGENTS);
    await run.spawn('scope-child');
    const once = run.lists();
    await run.tool('Bash', {});
    expect(run.lists()).toBe(once);
    await run.startSession();
    await run.attach('agent_listing_delta', AGENTS);
    expect(run.lists()).toBe(once * 2);
  });
});

const logDirs: string[] = [];
/** The log writers started and not yet ended. The hooks queue their writes behind session.end, which not every test calls. */
const writing = new Set<Promise<unknown>>();
// Every write is over before its folder goes: the engine stand-in answers in memory, so a writer's next one has started
// by the turn after it ends.
afterEach(async () => {
  do {
    await Promise.allSettled([...writing]);
    await new Promise((resolve) => setImmediate(resolve));
  } while (writing.size > 0);
  await Promise.all(logDirs.splice(0).map((d) => rm(d, { recursive: true, force: true })));
});
const logTemp = async () => { const dir = await mkdtemp(join(tmpdir(), 'visibility-logs-')); logDirs.push(dir); return dir; };
const processExec = promisify(execFile);
const runWriter = async (argv: readonly string[]) => {
  try {
    return { exitCode: 0, ...await processExec(argv[0]!, argv.slice(1)) };
  } catch (error) {
    const failure = error as Error & { code?: number; stdout?: string; stderr?: string };
    return { exitCode: typeof failure.code === 'number' ? failure.code : 1, stdout: failure.stdout ?? '', stderr: failure.stderr ?? failure.message };
  }
};
const realProcess: NonNullable<Options['runProcess']> = (argv, init) => {
  expect(init?.timeoutMs).toBe(15_000);
  const run = runWriter(argv);
  writing.add(run);
  const ended = () => { writing.delete(run); };
  void run.then(ended, ended);
  return run;
};
const logRows = async (dir: string, file: string) => {
  const text = await readFile(join(dir, `${file}.jsonl`), 'utf8').catch((error) => {
    if (error.code === 'ENOENT') return '';
    throw error;
  });
  // The visible-to rules and the cache features have their own log assertions in other fixtures.
  return text.trim() === '' ? [] : text.trim().split('\n').map((row) => JSON.parse(row)).filter((row) =>
    !/^hooks\/(?:rules|cache|keepwarm(?:-[\w-]+)?)\.ts#/.test(String(row.where)) &&
    !(row.event === 'feature-hook-failed' && ['cache control', 'keep-warm'].includes(row.detail?.feature)));
};

/** An engine writing its real log rows into a fresh folder, read back by level; `opts` stays live for the test to change. */
const logged = async (files: Record<string, string>, options: Options = {}) => {
  const dir = await logTemp();
  const opts: Options = { env: { HOME: dir, PLUGIN_LOG_DIR: dir }, runProcess: realProcess, ...options };
  return { dir, opts, run: engine(files, opts), rows: (file: string) => logRows(join(dir, 'professor'), file) };
};

suite('plugin log adapter', () => {
  it.each(['PLUGIN_LOG_DIR', 'fallback'] as const)('writes enforcement errors and denial info under %s', async (source) => {
    const dir = await logTemp();
    const env: Record<string, string> = source === 'PLUGIN_LOG_DIR' ? { HOME: dir, PLUGIN_LOG_DIR: join(dir, 'logs') } : { HOME: dir };
    const logs = source === 'PLUGIN_LOG_DIR' ? join(dir, 'logs/professor') : join(dir, '.local/state/professor/logs');
    const opts: Options = { env, runProcess: realProcess, failRoot: true };
    const run = engine({ ...SCOPED, [SCOPE]: '{ "loops": ' }, opts);
    expect(await run.startSession()).toEqual({});
    await run.announce('classic.SubagentStart', 'ghost', '');
    expect(await run.tool('Bash', { command: 'SECRET TOOL BODY' })).toEqual(RAN);
    opts.failRoot = false;
    expect(await run.tool('Bash')).toEqual(RAN);
    expect(await run.attach('agent_listing_delta', AGENTS, 'ghost')).toEqual({ text: AGENTS });
    expect((await run.spawn('scope-child')).deny).toBeDefined();
    await run.endSession();
    expect(await logRows(logs, 'errors')).toEqual([expect.objectContaining({ ts: '2026-10-14T15:20:31.123Z', plugin: 'professor', version: VERSION, level: 'error', event: 'check-failed', where: 'hooks/visibility.ts#checkCall', session: '5f0c2a', detail: { error: 'policy root unreadable' } }), expect.objectContaining({ level: 'error', event: 'scope-problem' }), expect.objectContaining({ level: 'error', event: 'name-unresolved' })]);
    expect(await logRows(logs, 'warnings')).toEqual([]);
    expect(await logRows(logs, 'info')).toEqual([expect.objectContaining({ level: 'info', event: 'denied', session: '5f0c2a' })]);
    expect(JSON.stringify(await logRows(logs, 'errors'))).not.toContain('SECRET TOOL BODY');
    expect(run.logs.join('\n')).toContain('policy root unreadable; it goes through');
    expect(run.logs.join('\n')).toMatch(/not valid JSON \(.*\); the file is ignored/);
  });

  it.each<{ event: string; files: Record<string, string>; options: Options; where: string; level: string }>([
    { event: 'agent-dir-unlisted', files: SCOPED, options: { failList: true }, where: 'entriesOf', level: 'errors' },
    { event: 'agent-def-unreadable', files: SCOPED, options: { failRead: `${ROOT}/.claude/agents/scope-child.md` }, where: 'readOwned', level: 'errors' },
    { event: 'agent-def-missing', files: SCOPED, options: { missingRead: `${ROOT}/.claude/agents/scope-child.md` }, where: 'readOwned', level: 'debug' },
    { event: 'frontmatter-problem', files: { [`${ROOT}/.claude/agents/kid.md`]: md('kid', 'visibility:\n  tools:\n    include: Bash\n') }, options: {}, where: 'readOwned', level: 'errors' },
    { event: 'frontmatter-problem', files: { [`${ROOT}/.claude/skills/greet/SKILL.md`]: md('greet', 'visibility:\n  tools:\n    exclude: [Bash]\n') }, options: {}, where: 'readOwned', level: 'errors' },
    { event: 'scope-unreadable', files: { [SCOPE]: '{}' }, options: { failRead: SCOPE }, where: 'readScope', level: 'errors' },
    { event: 'scope-problem', files: { [SCOPE]: '{' }, options: {}, where: 'readScope', level: 'errors' },
    { event: 'plugin-record-unreadable', files: { '/cfg/settings.json': '{}' }, options: { env: { HOME, CLAUDE_CONFIG_DIR: '/cfg' }, failRead: '/cfg/settings.json' }, where: 'pluginRecord', level: 'errors' },
    { event: 'plugin-record-unreadable', files: { '/cfg/settings.json': '{ "enabledPlugins": ' }, options: { env: { HOME, CLAUDE_CONFIG_DIR: '/cfg' } }, where: 'pluginRecord', level: 'errors' },
    { event: 'plugin-record-unreadable', files: { '/cfg/settings.json': '[]' }, options: { env: { HOME, CLAUDE_CONFIG_DIR: '/cfg' } }, where: 'pluginRoots', level: 'errors' },
    { event: 'plugin-root-unresolved', files: { '/cfg/settings.json': '{"enabledPlugins": {"ghost@professor": true}}' }, options: { env: { HOME, CLAUDE_CONFIG_DIR: '/cfg' } }, where: 'pluginRoots', level: 'warnings' },
    { event: 'user-tier-skipped', files: {}, options: { env: {} }, where: 'loadPolicy', level: 'errors' },
    { event: 'rewrite-failed', files: SCOPED, options: { failRoot: true }, where: 'rewritten', level: 'errors' },
  ])('records $event at $where without changing the listing', async ({ event, files, options, where, level }) => {
    const dir = await logTemp();
    const run = engine(files, { ...options, env: { ...('env' in options ? options.env : { HOME: dir }), PLUGIN_LOG_DIR: dir }, runProcess: realProcess });
    expect(await run.attach('agent_listing_delta', AGENTS)).toEqual({ text: AGENTS });
    await run.endSession();
    expect(await logRows(join(dir, 'professor'), level)).toContainEqual(expect.objectContaining({ event, where: `hooks/visibility.ts#${where}` }));
  });

  it('records one unresolved name per loop and denial rows for both call and spawn', async () => {
    const { run, rows } = await logged({ ...SCOPED, [SCOPE]: '{"loops":{"main":{"tools":{"exclude":["Bash"]}}}}' });
    await run.startSession();
    await run.announce('classic.SubagentStart', 'ghost', '');
    for (let i = 0; i < 2; i++) {
      expect(await run.attach('agent_listing_delta', AGENTS, 'ghost')).toEqual({ text: AGENTS });
      expect(await run.tool('Bash', {}, 'ghost')).toEqual(RAN);
    }
    expect((await run.tool('Bash')).deny).toContain('Tool Bash is not available');
    expect((await run.spawn('scope-child')).deny).toContain('Agent type scope-child is not available');
    await run.endSession();
    const info = await rows('info');
    expect(info.map((row) => row.event)).toEqual(['denied', 'denied']);
    expect(await rows('errors')).toEqual([expect.objectContaining({ level: 'error', event: 'name-unresolved' })]);
    expect(run.logs.filter((line) => /no agent type/.test(line))).toHaveLength(1);
    expect(run.logs.some((line) => /is not available/.test(line))).toBe(false);
    expect(info.filter((row) => row.event === 'denied').map((row) => row.where)).toEqual(['hooks/visibility.ts#tool.call', 'hooks/visibility.ts#agent.spawn']);
  });

  it.each(['classic.SubagentStop', 'prompt.attachment', 'agent.spawn', 'tool.call'])('logs hook-threw then continues %s', async (event) => {
    const { run, rows } = await logged({});
    let called = 0;
    expect(await run.caught(event, {}, async () => { called++; return RAN; })).toEqual(RAN);
    expect(called).toBe(1);
    expect(run.logs.join('\n')).toContain(`${event} failed; proceeding unchecked`);
    await run.endSession();
    expect(await rows('errors')).toEqual([expect.objectContaining({ event: 'hook-threw', where: `hooks/visibility.ts#${event}`, detail: { kind: 'throw', error: 'forced hook failure' } })]);
  });

  it("says a runaway that ended the hooks worker once per culprit: another plugin's one screen line and one warning row, this plugin's own one screen line; every failure stays an error row", async () => {
    const { dir, run } = await logged({});
    const runaway = (plugin: string) => ({ kind: 'throw' as const, message: `${plugin} ignored its signal 2 times in a row: a runaway plugin in the hooks worker` });
    let called = 0;
    const next = async () => { called++; return RAN; };
    await run.startSession();
    expect(await run.caught('tool.call', { tool: 'Bash' }, next, runaway('quote-reply'))).toEqual(RAN);
    expect(await run.caught('prompt.attachment', { type: 'skill_listing' }, next, runaway('quote-reply'))).toEqual(RAN);
    expect(await run.caught('agent.spawn', { subagentType: 'kid' }, next, runaway('professor'))).toEqual(RAN);
    await run.startSession();
    expect(await run.caught('tool.call', { tool: 'Read' }, next, runaway('quote-reply'))).toEqual(RAN);
    expect(await run.caught('tool.call', { tool: 'Read', agentId: 'w2' }, next, runaway('professor'))).toEqual(RAN);
    await run.endSession();
    expect(called).toBe(5);
    const logs = join(dir, 'professor');
    const ended = (plugin: string) => `professor: Claude Code ended its hooks worker because ${plugin} ignored its abort signal 2 times in a row; every professor hook in flight failed, each written to errors.jsonl`;
    expect((await logRows(logs, 'warnings')).map((row) => [row.event, row.where, row.msg, row.detail])).toEqual([
      ['hooks-worker-ended', 'hooks/visibility.ts#tool.call', `${ended('quote-reply')}; this chat reloads its plugins by itself`, { error: runaway('quote-reply').message, culprit: 'quote-reply' }],
    ]);
    expect((await logRows(logs, 'errors')).map((row) => [row.event, row.where])).toEqual([
      ['hook-cut-by-runaway', 'hooks/visibility.ts#tool.call'], ['hook-cut-by-runaway', 'hooks/visibility.ts#prompt.attachment'], ['hook-threw', 'hooks/visibility.ts#agent.spawn'],
      ['hook-cut-by-runaway', 'hooks/visibility.ts#tool.call'], ['hook-threw', 'hooks/visibility.ts#tool.call'],
    ]);
    expect(run.logs).toEqual([
      `${ended('quote-reply')}; this chat reloads its plugins by itself`,
      `${ended('professor')}; this chat reloads its plugins by itself`,
      'professor: 2 more failures of the same cause within 30 s, each written to errors.jsonl (quote-reply ran away in the hooks worker)',
      'professor: 1 more failure of the same cause within 30 s, each written to errors.jsonl (professor ran away in the hooks worker)',
    ]);
  });

  it('keeps work unchanged, names the directory once at the third failing write in a row and re-arms after success', async () => {
    let failed = false;
    const beforeWrite: number[] = [];
    const { dir, run } = await logged({ [SCOPE]: '{' }, { runProcess: async (argv, init) => {
      if (!failed) return realProcess(argv, init);
      beforeWrite.push(notices().length);
      throw new Error('cannot start');
    } });
    const notices = () => [...run.logs, ...run.toasts].filter((line) => line.includes('plugin log '));
    await run.startSession();
    // Drain both features' startup rows before exercising visibility's own failure reports.
    await run.endSession();
    const third = `professor: plugin log ${dir}/professor failed 3 times in a row: $.process.run failed: cannot start; 1 row is kept for the next write`;
    failed = true;
    expect(await run.caught('tool.call', {}, async () => RAN)).toEqual(RAN);
    await run.endSession();
    expect(beforeWrite.slice(0, 3)).toEqual([0, 0, 0]);
    expect(notices()).toEqual([third]);
    failed = false;
    await run.caught('tool.call', {}, async () => RAN);
    await run.endSession();
    beforeWrite.length = 0;
    failed = true;
    await run.caught('agent.spawn', {}, async () => RAN);
    await run.endSession();
    expect(beforeWrite.slice(0, 3)).toEqual([1, 1, 1]);
    expect(notices()).toEqual([third, third]);
  });

  it.each([
    ['a failing write', { env: { HOME: '/nowhere' }, runProcess: async () => ({ exitCode: 1, stdout: '', stderr: 'disk full' }) }],
    ['no log directory', { env: {} }],
  ] as const)('never shows a warning or info row on screen, with %s', async (_, options) => {
    const run = engine(SCOPED, options as Options);
    // Two sessions: the failing writer says so once, at its third failure in a row.
    for (let i = 0; i < 2; i++) {
      await run.startSession();
      expect((await run.spawn('scope-child')).deny).toBeDefined();
      await run.endSession();
    }
    const screen = [...run.logs, ...run.toasts];
    expect(screen.some((line) => /is not available/.test(line))).toBe(false);
    expect(screen.filter((line) => line.includes('plugin log '))).toHaveLength(1);
  });

  it('names the no-home failure explicitly', async () => {
    const run = engine({}, { env: {} });
    await run.startSession();
    expect(await run.tool('Bash')).toEqual(RAN);
    await run.endSession();
    expect([...run.logs, ...run.toasts].filter((line) => line.includes('plugin log off:'))).toEqual(['keep-warm: plugin log off: no PLUGIN_LOG_DIR and no HOME']);
  });

  it('keeps a session-id warning off screen with the log active', async () => {
    const { run, rows } = await logged(SCOPED, { failSessionId: true });
    await run.startSession();
    expect((await run.spawn('scope-child')).deny).toBeDefined();
    await run.endSession();
    const info = await rows('info');
    expect(info).toEqual([expect.objectContaining({ event: 'denied' })]);
    expect(Object.keys(info[0])).not.toContain('session');
    expect(run.logs).toEqual([]);
    expect(await rows('warnings')).toEqual([expect.objectContaining({ level: 'warning', event: 'log-session-unavailable', msg: expect.stringContaining('session id unreadable') })]);
  });

  it('stamps a row with the local time and keeps it when the engine clock is unavailable', async () => {
    const { run, rows } = await logged({}, { failClock: true });
    await run.startSession();
    const before = Date.now();
    expect(await run.caught('tool.call', {}, async () => RAN)).toEqual(RAN);
    await run.endSession();
    expect(run.logs.join('\n')).not.toContain('clock unreadable');
    const errors = await rows('errors');
    expect(errors).toEqual([expect.objectContaining({ event: 'hook-threw' })]);
    expect(Date.parse(errors[0].ts)).toBeGreaterThanOrEqual(before);
    expect(await rows('warnings')).toEqual([expect.objectContaining({ event: 'log-clock-unavailable', msg: expect.stringContaining('clock unreadable') })]);
  });

  it('keeps a row whose logger setup fails and writes it once the setup recovers', async () => {
    const { opts, run, rows } = await logged({}, { failEnv: true });
    await run.startSession();
    await run.caught('tool.call', {}, async () => RAN);
    await new Promise((resolve) => setImmediate(resolve));
    opts.failEnv = false;
    await run.caught('agent.spawn', {}, async () => RAN);
    await run.endSession();
    expect((await rows('errors')).map((row) => row.where)).toEqual(['hooks/visibility.ts#tool.call', 'hooks/visibility.ts#agent.spawn']);
  });

  it('carries a row the final write of a replaced session could not take into the next session, its session unknown', async () => {
    const { opts, run, rows } = await logged({}, { failEnv: true });
    await run.caught('tool.call', {}, async () => RAN);
    await run.startSession();
    await new Promise((resolve) => setImmediate(resolve));
    opts.failEnv = false;
    await run.caught('agent.spawn', {}, async () => RAN);
    await run.endSession();
    expect((await rows('errors')).map((row) => [row.where, row.session])).toEqual([
      ['hooks/visibility.ts#tool.call', undefined],
      ['hooks/visibility.ts#agent.spawn', '5f0c2a'],
    ]);
    expect(run.logs.filter((line) => line.includes('plugin log metadata'))).toEqual(['professor: plugin log metadata: env unreadable; rows kept for retry']);
  });

  it('shows a burst of one cause once, whatever its hook, tool or loop, then one count naming the cause; every row still lands in errors.jsonl', async () => {
    let stalled = 3;
    const { run, rows } = await logged({}, { runProcess: async (argv, init) => { if (stalled-- > 0) throw new Error('hooks worker stalled'); return realProcess(argv, init); } });
    await run.startSession();
    for (let i = 0; i < 17; i++) {
      const [event, e] = i % 2 === 0 ? ['tool.call', { tool: `T${i}`, agentId: `w${i}` }] : ['agent.spawn', { subagentType: `kid${i}`, parentAgentId: `w${i}` }];
      expect(await run.caught(event, e, async () => RAN)).toEqual(RAN);
      if (i % 3 === 2) await new Promise((resolve) => setImmediate(resolve));
    }
    const first = 'professor: tool.call failed; proceeding unchecked (tool T0, loop w0; throw: forced hook failure)';
    const unchecked = () => run.logs.filter((line) => line.includes('proceeding unchecked') || line.includes('of the same cause'));
    expect(unchecked()).toEqual([first]);
    run.fireTimers();
    expect(unchecked()).toEqual([first, 'professor: 16 more failures of the same cause within 30 s, each written to errors.jsonl (throw: forced hook failure)']);
    await run.endSession();
    const errors = await rows('errors');
    expect(errors).toHaveLength(17);
    expect(new Set(errors.map((row) => row.event))).toEqual(new Set(['hook-threw']));
    expect(run.logs.filter((line) => line.includes('plugin log ')).length).toBeLessThanOrEqual(1);
  });

  it('shows failed checks and rewrites of one cause once each across loops, then one count naming the cause', async () => {
    const run = engine(SCOPED, { failRoot: true });
    for (const loop of ['w1', 'w2', 'w3']) {
      expect(await run.tool('Bash', {}, loop)).toEqual(RAN);
      expect(await run.attach('agent_listing_delta', AGENTS, loop)).toEqual({ text: AGENTS });
    }
    const shown = [
      'professor: checking Bash from loop w1 failed: policy root unreadable; it goes through',
      'professor: rewriting the agent_listing_delta of loop w1 failed: policy root unreadable; it is left whole',
    ];
    expect(run.logs).toEqual(shown);
    run.fireTimers();
    expect(run.logs).toEqual([
      ...shown,
      'professor: 2 more failures of the same cause within 30 s, each written to errors.jsonl (checking calls failed: policy root unreadable; they go through)',
      'professor: 2 more failures of the same cause within 30 s, each written to errors.jsonl (rewriting listings failed: policy root unreadable; they are left whole)',
    ]);
  });

  it('settles session end at its abort while the last log write still runs, its rows left unwritten', async () => {
    let release!: () => void;
    const held = new Promise<void>((resolve) => { release = resolve; });
    const run = engine({}, { env: { HOME: '/nowhere', PLUGIN_LOG_DIR: '/nowhere' }, runProcess: async () => { await held; return { exitCode: 0, stdout: '', stderr: '' }; } });
    await run.startSession();
    for (let i = 0; i < 2; i++) await run.caught('agent.spawn', {}, async () => RAN);
    const signal = new AbortController();
    const ending = run.endSession(signal.signal);
    expect(await settled(ending)).toBe('still running');
    signal.abort();
    expect(await settled(ending)).toEqual({});
    expect(run.logs).toEqual(['professor: agent.spawn failed; proceeding unchecked (agent undefined, loop main; throw: forced hook failure)']);
    release();
  });

  it('flushes the pending burst summary when the session ends', async () => {
    const { dir, run, rows } = await logged({});
    await run.startSession();
    for (let i = 0; i < 3; i++) await run.caught('agent.spawn', {}, async () => RAN);
    await run.endSession();
    expect(run.logs.filter((line) => line.includes('proceeding unchecked') || line.includes('of the same cause'))).toEqual([
      'professor: agent.spawn failed; proceeding unchecked (agent undefined, loop main; throw: forced hook failure)',
      'professor: 2 more failures of the same cause within 30 s, each written to errors.jsonl (throw: forced hook failure)',
    ]);
  });
});

it('starts a new session without waiting for a prior log flush, then drains policy rows from both sessions', async () => {
  let release!: () => void;
  const blocked = new Promise<void>((resolve) => { release = resolve; });
  const dir = await logTemp();
  const run = engine({}, { env: { HOME: dir, PLUGIN_LOG_DIR: dir }, runProcess: async (argv, init) => { await blocked; return realProcess(argv, init); } });
  await run.startSession();
  await run.caught('tool.call', {}, async () => RAN);
  const second = run.startSession();
  const outcome = await Promise.race([second.then(() => 'started'), new Promise<string>((resolve) => setImmediate(() => resolve('held by log I/O')))]);
  release();
  await second;
  await run.caught('tool.call', {}, async () => RAN);
  await run.endSession();
  expect(outcome).toBe('started');
  expect((await logRows(join(dir, 'professor'), 'errors')).map((row) => row.event)).toEqual(['hook-threw', 'hook-threw']);
});

suite('reload', () => {
  const T0 = 1800000000000;
  const TOOL = 'mcp__professor__reload_plugins';
  const SIGNAL = `${HOME}/.local/state/professor/reload.json`;
  const SENT = 'Reload signal sent: every open chat running this plugin reloads its plugins, an idle chat within about 5 seconds, a working chat when its turn ends, this chat when this turn ends; a chat scrolled back from the bottom of its transcript, or showing an agent\'s, reloads once it is back at the bottom; a chat inactive for 5 hours or more says so above its prompt box and reloads when the turn of its next message ends.';
  const RELOAD = { command: 'reload-plugins' };

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(T0);
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('registers the reload tool at session start and starts one watch, however many sessions start', async () => {
    const run = engine({});
    await run.startSession();
    await run.startSession();
    expect(run.registered()[0]).toEqual({
      name: 'reload_plugins',
      description:
        'Reloads plugins in open chats — after a plugin\'s files changed: `all` (the default) signals every open chat on this machine that runs this plugin, this one included; `self` reloads this chat only. An idle chat reloads within seconds, a working chat when its turn ends, never mid-turn; a chat scrolled back from the bottom of its transcript, or showing an agent\'s, reloads once it is back at the bottom; a chat inactive for 5 hours or more keeps its loaded plugins, says so above its prompt box, and reloads when the turn of its next message ends; a chat whose Claude Code build is older than a plugin\'s stated minimum is not reloaded and says so on screen. Example: {"scope": "all"}. Returns one line saying who reloads; a failure starts `Nothing reloaded:` and names why. A chat that has not loaded this plugin is not reached.',
      inputSchema: { type: 'object', properties: { scope: { type: 'string', enum: ['all', 'self'], description: 'Who reloads: `all` when left out.' } } },
    });
    expect(run.registered()).toHaveLength(2);
    expect(run.sleeping()).toEqual([5000]);
    expect(run.logs).toEqual([]);
  });

  it('a signal reloads the calling chat and every chat open before it once each, and no chat opened after it', async () => {
    const files: Record<string, string> = {};
    const caller = engine(files);
    const other = engine(files);
    await caller.startSession();
    await other.startSession();
    vi.setSystemTime(T0 + 1000);
    expect(await caller.tool(TOOL)).toEqual({ result: SENT });
    expect(files).toEqual({ [SIGNAL]: `{"at":${T0 + 1000},"by":"5f0c2a"}\n` });
    vi.setSystemTime(T0 + 2000);
    const late = engine(files);
    await late.startSession();
    for (const chat of [caller, other, late]) {
      await chat.tick();
      await chat.tick();
    }
    expect([caller.commands(), other.commands(), late.commands()]).toEqual([[RELOAD], [RELOAD], []]);
    expect([...caller.logs, ...other.logs, ...late.logs]).toEqual([]);
  });

  it('answers nothing reloaded and sends no signal when its check was aborted', async () => {
    const files: Record<string, string> = {};
    const caller = engine(files);
    await caller.startSession();
    const signal = new AbortController();
    signal.abort();
    expect(await caller.tool(TOOL, {}, undefined, signal.signal)).toEqual({ result: 'Nothing reloaded: Claude Code cut this call short before the reload started; call the tool again.' });
    expect(files).toEqual({});
    expect(caller.logs).toEqual([]);
  });

  it('reloads only the calling chat for the scope self, and writes no signal', async () => {
    const files: Record<string, string> = {};
    const caller = engine(files);
    const other = engine(files);
    await caller.startSession();
    await other.startSession();
    expect(await caller.tool(TOOL, { scope: 'self' })).toEqual({ result: "This chat reloads its plugins when this turn ends, or, scrolled back from the bottom of its transcript or showing an agent's, once it is back at the bottom." });
    for (const chat of [caller, other]) {
      await chat.tick();
      await chat.tick();
    }
    expect(files).toEqual({});
    expect([caller.commands(), other.commands()]).toEqual([[RELOAD], []]);
  });

  it('counts a reload the person typed: a signal sent before it is answered, a later one reloads', async () => {
    const files: Record<string, string> = {};
    const caller = engine(files);
    const other = engine(files);
    await caller.startSession();
    await other.startSession();
    vi.setSystemTime(T0 + 1000);
    await caller.tool(TOOL);
    vi.setSystemTime(T0 + 2000);
    await other.command('reload-plugins');
    await other.tick();
    expect(other.commands()).toEqual([]);
    vi.setSystemTime(T0 + 3000);
    await caller.tool(TOOL);
    await other.tick();
    expect(other.commands()).toEqual([RELOAD]);
  });

  it.each([[{}], [{ scope: 'self' }]])('holds a reload asked with %j while scrolled back or in an agent view, and runs it at the next look back at the foot', async (input) => {
    const files: Record<string, string> = {};
    const run = engine(files);
    await run.startSession();
    const drawn = await run.band({ isScrolledBack: true });
    vi.setSystemTime(T0 + 1000);
    await run.tool(TOOL, input);
    await run.tick();
    await run.tick();
    await run.band({ agentId: 'a1', isScrolledBack: false });
    await run.tick();
    const held = run.commands();
    await run.band({ isScrolledBack: false });
    await run.tick();
    await run.tick();
    expect([drawn, held, run.commands(), run.logs]).toEqual([{ answer: 'engine row', passed: true }, [], [RELOAD], []]);
  });

  it('reloads at the first look on a build whose band carries no view', async () => {
    const files: Record<string, string> = {};
    const run = engine(files);
    await run.startSession();
    await run.band({ isScrolledBack: true });
    await run.band();
    vi.setSystemTime(T0 + 1000);
    await run.tool(TOOL);
    await run.tick();
    expect(run.commands()).toEqual([RELOAD]);
  });

  it('refuses a scope it does not know, and a self reload without a running watch', async () => {
    const files: Record<string, string> = {};
    const run = engine(files);
    await run.startSession();
    expect(await run.tool(TOOL, { scope: 'others' })).toEqual({ result: 'Nothing reloaded: scope must be "all" or "self", got "others"' });
    await run.cancelWatch();
    expect(await run.tool(TOOL, { scope: 'self' })).toEqual({ result: "Nothing reloaded: this chat's reload watch is not running; type /reload-plugins" });
    expect(run.sleeping()).toEqual([]);
    expect(files).toEqual({});
    await run.startSession();
    expect(run.sleeping()).toEqual([5000]);
  });

  it('answers a failed signal write with its reason and sends nothing', async () => {
    const homeless = engine({}, { env: {} });
    await homeless.startSession();
    expect(await homeless.tool(TOOL)).toEqual({ result: 'Nothing reloaded: HOME is not set, so the reload signal has no file' });
    expect(homeless.logs).toContain('professor: sending the reload signal failed: HOME is not set, so the reload signal has no file; no chat reloads');
    const stuck = engine({}, { runProcess: async () => ({ exitCode: 1, stdout: '', stderr: 'mv: permission denied\n' }) });
    await stuck.startSession();
    expect(await stuck.tool(TOOL)).toEqual({ result: 'Nothing reloaded: moving the reload signal into place failed: mv: permission denied' });
    expect(stuck.logs).toEqual(['professor: sending the reload signal failed: moving the reload signal into place failed: mv: permission denied; no chat reloads']);
  });

  it('refuses the tool to a loop a visibility rule keeps it from', async () => {
    const files: Record<string, string> = { [SCOPE]: '{"loops": {"main": {"mcp": {"exclude": ["professor/reload_plugins"]}}}}' };
    const run = engine(files);
    run.sub('gp1', 'general-purpose');
    await run.startSession();
    vi.setSystemTime(T0 + 1000);
    expect((await run.tool(TOOL)).deny).toContain(SCOPE);
    expect(Object.keys(files)).toEqual([SCOPE]);
    expect(await run.tool(TOOL, {}, 'gp1')).toEqual({ result: SENT });
    expect(Object.keys(files)).toEqual([SCOPE, SIGNAL]);
  });

  it('reports a signal file it cannot read once per streak, and still answers the chat own ask', async () => {
    const files: Record<string, string> = { [SIGNAL]: '{"at":' };
    const run = engine(files);
    await run.startSession();
    await run.tool(TOOL, { scope: 'self' });
    await run.tick();
    await run.tick();
    const unreadable = `professor: the reload watch failed: ${SIGNAL} is not a reload signal: not JSON: Unexpected end of JSON input; this chat keeps the plugins it has loaded`;
    // A second row of the streak would show here as the burst's count line.
    run.fireTimers();
    expect(run.commands()).toEqual([RELOAD]);
    expect(run.logs).toEqual([unreadable]);
    files[SIGNAL] = `{"at":${T0 + 1000}}\n`;
    await run.tick();
    expect(run.commands()).toEqual([RELOAD, RELOAD]);
    files[SIGNAL] = '[]';
    await run.tick();
    expect(run.logs).toEqual([unreadable, `professor: the reload watch failed: ${SIGNAL} is not a reload signal: not an object with a numeric "at"; this chat keeps the plugins it has loaded`]);
  });

  it('reports a reload Claude Code refuses once, and tries again only at the next signal', async () => {
    const files: Record<string, string> = {};
    const caller = engine(files);
    const other = engine(files, { failCommand: true });
    await caller.startSession();
    await other.startSession();
    vi.setSystemTime(T0 + 1000);
    await caller.tool(TOOL);
    await other.tick();
    await other.tick();
    expect(other.commands()).toEqual([RELOAD]);
    expect(other.logs).toEqual(['professor: the reload watch failed: command.run: unknown command; this chat keeps the plugins it has loaded']);
    vi.setSystemTime(T0 + 2000);
    await caller.tool(TOOL);
    await other.tick();
    expect(other.commands()).toEqual([RELOAD, RELOAD]);
  });

  it.each([
    'professor: $.tool.register is not available in this mode: no session is bound in this process (the REPL has not mounted and no headless session is built); catch it and carry on',
    'professor: $.tool.register: this session has no built-in tools (--tools "")',
  ])('records a host mode that takes no tools as one debug row per process, off screen: %s', async (refusal) => {
    const dir = await logTemp();
    const run = engine({}, { failRegister: refusal, env: { HOME: dir, PLUGIN_LOG_DIR: dir }, runProcess: realProcess });
    expect(await run.startSession()).toEqual({});
    expect(await run.startSession()).toEqual({});
    await run.endSession();
    const logs = join(dir, 'professor');
    expect((await logRows(logs, 'debug')).filter((row) => row.event === 'reload-tool-unregistered').map((row) => [row.level, row.msg])).toEqual([
      ['debug', `professor: the reload_plugins tool is not registered: ${refusal}; this host mode takes no tools`],
    ]);
    expect(await logRows(logs, 'errors')).toEqual([]);
    expect(run.logs).toEqual([]);
  });

  suite('after Claude Code ends the hooks worker over a plugin', () => {
    const WINDOW = 10 * 60 * 1000;
    const CULPRIT = 'handoff-compaction';
    const KEY = `reloadKill:5f0c2a:${CULPRIT}`;
    const ended = `professor: Claude Code ended its hooks worker because ${CULPRIT} ignored its abort signal 2 times in a row; every professor hook in flight failed, each written to errors.jsonl`;
    const BY_ITSELF = `${ended}; this chat reloads its plugins by itself`;
    const AGAIN = `${ended}; ${CULPRIT} was killed again within 10 minutes of the automatic reload, so this chat does not reload by itself; type /reload-plugins`;
    const flush = async () => { for (let turn = 0; turn < 10; turn++) await new Promise((resolve) => setImmediate(resolve)); };
    const kill = async (run: ReturnType<typeof engine>, events: string[] = ['tool.call']) => {
      for (const event of events) await run.caught(event, { tool: 'Bash', type: 'skill_listing', subagentType: 'kid' }, async () => RAN, { kind: 'throw', message: `${CULPRIT} ignored its signal 2 times in a row: a runaway plugin in the hooks worker` });
      await flush();
    };
    const ticks = async (run: ReturnType<typeof engine>, count = 2) => { for (let at = 0; at < count; at++) await run.tick(); };
    const open = async (files: Record<string, string> = {}, options: Options = {}) => {
      const run = engine(files, options);
      await run.startSession();
      return run;
    };

    it('reloads this chat alone, once however many hooks reported the kill, and writes no signal', async () => {
      const files: Record<string, string> = {};
      const run = await open(files);
      const other = await open(files);
      await kill(run, ['tool.call', 'prompt.attachment', 'agent.spawn']);
      await ticks(run);
      await ticks(other);
      expect([run.commands(), other.commands(), files, run.logs]).toEqual([[RELOAD], [], {}, [BY_ITSELF]]);
    });

    it('reloads a working chat too, leaving the wait for the turn end to Claude Code\'s command queue', async () => {
      const run = await open({}, { busy: true });
      await kill(run);
      await ticks(run);
      expect(run.commands()).toEqual([RELOAD]);
    });

    it('reloads in a fresh worker whose hooks report the kill before its session started', async () => {
      const run = engine({});
      await kill(run);
      await run.startSession();
      await ticks(run);
      expect(run.commands()).toEqual([RELOAD]);
    });

    it('does not wake a chat inactive for 5 hours: the line above the prompt waits, and the next message runs the reload', async () => {
      const run = await open();
      vi.setSystemTime(T0 + 5 * 60 * 60 * 1000);
      await kill(run);
      await ticks(run);
      const held = [run.commands(), await run.band()];
      await run.activity('turn.complete');
      await ticks(run);
      expect([held, run.commands(), await run.band()]).toEqual([
        [[], { answer: { Text: { children: 'a plugin Claude Code ended comes back after this chat\'s next message, or type /reload-plugins now' } }, passed: false }],
        [RELOAD],
        { answer: 'engine row', passed: true },
      ]);
    });

    it('is answered by a /reload-plugins the person typed first', async () => {
      const run = await open();
      await kill(run);
      await run.command('reload-plugins');
      await ticks(run);
      expect(run.commands()).toEqual([]);
    });

    it.each([
      { after: WINDOW - 1, worker: 'the same', commands: [], line: AGAIN },
      { after: WINDOW - 1, worker: 'a replaced', commands: [], line: AGAIN },
      { after: WINDOW, worker: 'the same', commands: [RELOAD], line: BY_ITSELF },
      { after: WINDOW, worker: 'a replaced', commands: [RELOAD], line: BY_ITSELF },
    ])('bounds a second kill $after ms after its reload in $worker worker to the reloads $commands', async ({ after, worker, commands, line }) => {
      const store = new Map<string, unknown>();
      const first = await open({}, { store });
      await kill(first);
      await ticks(first);
      expect([first.commands(), store.get(KEY)]).toEqual([[RELOAD], T0]);
      vi.setSystemTime(T0 + after);
      // The plugin's own reload keeps this module's memory; a replaced worker has only the store.
      const run = worker === 'the same' ? first : await open({}, { store });
      const before = { commands: run.commands().length, logs: run.logs.length };
      await kill(run, ['tool.call', 'prompt.attachment']);
      await ticks(run);
      expect([run.commands().slice(before.commands), run.logs.slice(before.logs).filter((said) => !said.includes(' more failure'))]).toEqual([commands, [line]]);
    });

    it('logs the kill, the reload and the refused second reload, each naming the culprit', async () => {
      const dir = await logTemp();
      const run = await open({}, { env: { HOME, PLUGIN_LOG_DIR: dir }, runProcess: realProcess });
      await kill(run);
      await ticks(run);
      await kill(run);
      await run.endSession();
      const logs = join(dir, 'professor');
      const named = async (file: string) => (await logRows(logs, file)).filter((row) => ['hooks-worker-ended', 'reload-asked', 'plugins-reloaded', 'reload-kill-refused'].includes(row.event)).map((row) => [row.event, row.msg, row.detail.culprit ?? row.detail.culprits]);
      expect(await named('warnings')).toEqual([
        ['hooks-worker-ended', BY_ITSELF, CULPRIT],
        ['reload-kill-refused', `professor: ${CULPRIT} was killed again within 10 minutes of the automatic reload; no second one`, CULPRIT],
      ]);
      expect(await named('info')).toEqual([
        ['reload-asked', `professor: a plugin reload of this chat was asked for: Claude Code ended its hooks worker over ${CULPRIT}`, CULPRIT],
        ['plugins-reloaded', `professor: reloaded this chat's plugins on the hooks worker ended over ${CULPRIT}: Reloaded: 3 plugins`, [CULPRIT]],
      ]);
    });

    it('reports a reload that fails once and never retries it', async () => {
      const run = await open({}, { failCommand: true });
      await kill(run);
      await ticks(run, 3);
      await kill(run);
      await ticks(run);
      expect(run.commands()).toEqual([RELOAD]);
      expect(run.logs).toEqual([BY_ITSELF, 'professor: the reload watch failed: command.run: unknown command; this chat keeps the plugins it has loaded', AGAIN]);
    });

    it('keeps the reload due while the session is stopped', async () => {
      const options: Options = { failCommand: 'professor: $.command.run: the session was stopped and nobody has sent input since' };
      const run = await open({}, options);
      await kill(run);
      await ticks(run, 1);
      options.failCommand = undefined;
      await ticks(run);
      expect(run.commands()).toEqual([RELOAD, RELOAD]);
    });

    const IDLE = 5 * 60 * 60 * 1000;

    it.each([
      { before: 'nothing answered it', act: async () => {}, commands: [RELOAD] },
      { before: 'a /reload-plugins the person typed', act: async (run: ReturnType<typeof engine>) => { await run.command('reload-plugins'); }, commands: [] },
      { before: 'the reload made for it', act: async (run: ReturnType<typeof engine>) => { await run.activity('turn.complete'); await ticks(run); }, commands: [] },
    ])('takes an ask up again in a replaced worker when $before', async ({ act, commands }) => {
      const store = new Map<string, unknown>();
      const first = await open({}, { store });
      vi.setSystemTime(T0 + IDLE);
      await kill(first);
      await ticks(first);
      await act(first);
      const run = await open({}, { store });
      await run.activity('turn.complete');
      await ticks(run);
      expect(run.commands()).toEqual(commands);
    });

    it('draws its line again over a signal line already waiting', async () => {
      const files: Record<string, string> = {};
      const caller = await open(files);
      const run = await open(files);
      vi.setSystemTime(T0 + IDLE);
      // The kill's reload is due and waits; the signal arriving after it takes the line over.
      await kill(run);
      await ticks(run);
      await caller.tool(TOOL);
      const drawn = run.redraws().length;
      await ticks(run, 1);
      expect([run.redraws().length - drawn, await run.band()]).toEqual([1, { answer: { Text: { children: 'new plugin files are ready: this chat reloads them after its next message, or type /reload-plugins now' } }, passed: false }]);
    });

    /** A store running `during` once, inside the first write of a reload's record. */
    class Recording extends Map<string, unknown> {
      during: (() => void) | undefined;
      override set(key: string, value: unknown) {
        const during = key.startsWith('reloadKill:') ? this.during : undefined;
        if (during !== undefined) { this.during = undefined; during(); }
        return super.set(key, value);
      }
    }

    it('lets a prompt submitted while the record is written start its turn first', async () => {
      const store = new Recording();
      const run = await open({}, { store });
      let start!: () => void;
      let submitted: Promise<unknown> | undefined;
      store.during = () => { submitted = run.activity('prompt.submit', () => new Promise<void>((resolve) => { start = resolve; })); };
      await kill(run);
      await ticks(run, 1);
      const held = run.commands();
      start();
      await submitted;
      await ticks(run);
      expect([held, run.commands()]).toEqual([[], [RELOAD]]);
    });

    it('records the reload when it ran, and keeps a plugin ended while that was written due for its own', async () => {
      const store = new Recording();
      let writes = 0;
      const options: Options = { store, onCommand: async () => {
        options.onCommand = undefined;
        vi.setSystemTime(T0 + 60_000);
        store.during = () => { writes++; void run.caught('tool.call', { tool: 'Bash' }, async () => RAN, { kind: 'throw', message: 'other-plugin ignored its signal 2 times in a row: a runaway plugin in the hooks worker' }); };
      } };
      const run = await open({}, options);
      await kill(run);
      await ticks(run, 1);
      await flush();
      await ticks(run);
      expect([writes, store.get(KEY), run.commands()]).toEqual([1, T0 + 60_000, [RELOAD, RELOAD]]);
    });

    it('does not reload when the record of an earlier reload cannot be read, and says to type the command', async () => {
      class Unreadable extends Map<string, unknown> {
        override get(key: string) {
          if (key.startsWith('reloadKill:')) throw new Error('store unreadable');
          return super.get(key);
        }
      }
      const run = await open({}, { store: new Unreadable() });
      await kill(run);
      await ticks(run);
      expect([run.commands(), run.logs]).toEqual([[], [`${ended}; type /reload-plugins`]]);
    });

    suite('with none of its own hooks in flight', () => {
      const RECORDED = `professor: Claude Code ended the hooks worker over ${CULPRIT}`;
      type Plugins = NonNullable<Options['plugins']>;
      /** How long the hooks worker has run, as every plugin in it reads it off `performance`; a replaced one starts again. */
      const worker = { age: 0 };
      beforeEach(() => { worker.age = 60_000; vi.spyOn(performance, 'now').mockImplementation(() => worker.age); });
      afterEach(() => { vi.restoreAllMocks(); });
      const listed = (state: string): Plugins => [{ name: 'professor', scope: 'user', state: 'enabled' }, { name: CULPRIT, scope: 'user', state }, { name: 'broken', scope: 'user', state: 'failed' }];
      /** One chat's process: its session's values, the plugins Claude Code lists and the plugin's store. */
      const chat = (options: Options = {}): Options & { plugins: Plugins } => ({ store: new Map(), state: new Map(), ...options, plugins: listed('enabled') });
      // Claude Code starts a new worker with every plugin but the one it ended, which it lists as failed, and raises session.start in it.
      const replaced = async (options: Options, files: Record<string, string> = {}) => {
        worker.age = 100;
        return broken(options, files);
      };
      // A new copy of this plugin in the same worker, another plugin failed at the same reload.
      const broken = async (options: Options, files: Record<string, string> = {}) => {
        options.plugins = listed('failed');
        const run = await open(files, options);
        await flush();
        return run;
      };

      it('reloads this chat alone, once, says so and writes no signal', async () => {
        const files: Record<string, string> = {};
        const options = chat();
        const before = await open(files, options);
        const run = await replaced(options, files);
        await ticks(run, 3);
        expect([before.commands(), run.commands(), files, run.logs]).toEqual([[], [RELOAD], {}, [`${RECORDED}; this chat reloads its plugins by itself`]]);
      });

      it('reloads once for a kill a hook in flight reports too', async () => {
        const options = chat();
        await open({}, options);
        const run = engine({}, options);
        await kill(run);
        options.plugins = listed('failed');
        await run.startSession();
        await flush();
        await ticks(run, 3);
        // The kill's window closes with nothing more to count.
        run.fireTimers();
        expect([run.commands(), run.logs]).toEqual([[RELOAD], [BY_ITSELF]]);
      });

      it.each([
        { after: WINDOW - 1, commands: [], line: `${RECORDED}; ${CULPRIT} was killed again within 10 minutes of the automatic reload, so this chat does not reload by itself; type /reload-plugins` },
        { after: WINDOW, commands: [RELOAD], line: `${RECORDED}; this chat reloads its plugins by itself` },
      ])('bounds a second kill $after ms after its reload to the reloads $commands', async ({ after, commands, line }) => {
        const options = chat();
        options.onCommand = async () => { options.plugins = listed('enabled'); };
        await open({}, options);
        const first = await replaced(options);
        await ticks(first);
        expect([first.commands(), options.store!.get(KEY)]).toEqual([[RELOAD], T0]);
        vi.setSystemTime(T0 + after);
        const run = await replaced(options);
        await ticks(run);
        expect([run.commands(), run.logs]).toEqual([commands, [line]]);
      });

      it('waits for the next message in a chat inactive for 5 hours', async () => {
        const options = chat();
        await open({}, options);
        vi.setSystemTime(T0 + 5 * 60 * 60 * 1000);
        const run = await replaced(options);
        await ticks(run);
        const held = run.commands();
        await run.activity('turn.complete');
        await ticks(run);
        expect([held, run.commands()]).toEqual([[], [RELOAD]]);
      });

      it.each<{ noted: string; act: (before: ReturnType<typeof engine>) => Promise<unknown> }>([
        { noted: 'at the watch\'s next look', act: (before) => ticks(before, 1) },
        ...['clear', 'resume', 'fork'].map((source) => ({ noted: `at once, at the conversation's start (${source})`, act: (before: ReturnType<typeof engine>) => before.conversation(source) })),
      ])('finds a kill after a new conversation dropped the values kept, noted again $noted', async ({ act }) => {
        const options = chat();
        const before = await open({}, options);
        options.state!.clear();
        await act(before);
        const run = await replaced(options);
        await ticks(run);
        expect(run.commands()).toEqual([RELOAD]);
      });

      it('finds a kill a conversation\'s start is heard before in the new worker', async () => {
        const options = chat();
        await open({}, options);
        worker.age = 100;
        options.plugins = listed('failed');
        const run = engine({}, options);
        await run.conversation('clear');
        await run.startSession();
        await flush();
        await ticks(run);
        expect(run.commands()).toEqual([RELOAD]);
      });

      it.each<{ reload: string; back: boolean; commands: unknown[]; act: (before: ReturnType<typeof engine>, options: Options, kill: () => Promise<void>) => Promise<unknown> }>([
        { reload: 'a typed reload that did not bring the plugin back', back: false, commands: [RELOAD], act: (before, _options, kill) => before.command('reload-plugins', async () => { await kill(); return {}; }) },
        { reload: 'a typed reload that brought the plugin back', back: true, commands: [], act: (before, _options, kill) => before.command('reload-plugins', async () => { await kill(); return {}; }) },
        { reload: 'its own reload that did not bring the plugin back', back: false, commands: [RELOAD], act: async (before, options, kill) => {
          options.onCommand = async () => { options.onCommand = undefined; await kill(); };
          await before.tool(TOOL, { scope: 'self' });
          await ticks(before, 1);
        } },
      ])('answers a kill during $reload with the reloads $commands', async ({ back, commands, act }) => {
        const options = chat();
        const before = await open({}, options);
        let run!: ReturnType<typeof engine>;
        await act(before, options, async () => { run = await replaced(options); if (back) options.plugins = listed('enabled'); });
        await ticks(run, 3);
        expect([run.commands(), run.logs]).toEqual([commands, [`${RECORDED}; this chat reloads its plugins by itself`]]);
      });

      it('finds a kill of a plugin listed as failed before it, names every one it may have been, and bounds the next', async () => {
        const options = chat();
        options.plugins = listed('failed');
        await open({}, options);
        const first = await replaced(options);
        await ticks(first, 3);
        const either = `professor: Claude Code ended the hooks worker over ${CULPRIT} or broken`;
        expect([first.commands(), first.logs, options.store!.get(KEY), options.store!.get('reloadKill:5f0c2a:broken')]).toEqual([[RELOAD], [`${either}; this chat reloads its plugins by itself`], T0, T0]);
        worker.age = 60_000;
        await ticks(first, 1);
        const second = await replaced(options);
        await ticks(second);
        expect([second.commands(), second.logs]).toEqual([[], [`${either}; ${CULPRIT} or broken was killed again within 10 minutes of the automatic reload, so this chat does not reload by itself; type /reload-plugins`]]);
      });

      it('reloads once for a kill of a plugin failed before that a hook in flight reports too', async () => {
        const options = chat();
        options.plugins = listed('failed');
        await open({}, options);
        worker.age = 100;
        const run = engine({}, options);
        await kill(run);
        await run.startSession();
        await flush();
        await ticks(run, 3);
        run.fireTimers();
        expect([run.commands(), run.logs]).toEqual([[RELOAD], [BY_ITSELF]]);
      });

      it('takes an ask over one of several plugins up again in a replaced worker, unless its reload was recorded', async () => {
        const asked = `reloadAsk:5f0c2a:${CULPRIT} or broken`;
        const commands = async (store: Map<string, unknown>) => { const run = await open({}, { store }); await ticks(run); return run.commands(); };
        expect([await commands(new Map([[asked, T0]])), await commands(new Map([[asked, T0], [KEY, T0]]))]).toEqual([[RELOAD], []]);
      });

      it('finds the next kill when the write that ends a reload failed', async () => {
        let failing = false;
        class Failing extends Map<string, unknown> {
          override set(key: string, value: unknown) {
            if (failing) throw new Error('state unwritable');
            return super.set(key, value);
          }
        }
        const options = chat({ state: new Failing() });
        const before = await open({}, options);
        await before.command('reload-plugins', async () => { failing = true; return {}; });
        await ticks(before, 2);
        failing = false;
        expect(options.state!.get('professor.worker')).toEqual({ failed: ['broken'], reloading: true, age: 60_000 });
        const run = await replaced(options);
        await ticks(run);
        expect(run.commands()).toEqual([RELOAD]);
      });

      it('finds a kill right after a typed /reload-plugins, before the next look', async () => {
        const options = chat();
        const before = await open({}, options);
        await before.command('reload-plugins');
        const run = await replaced(options);
        await ticks(run);
        expect(run.commands()).toEqual([RELOAD]);
      });

      it.each([
        { turn: 'running from the start', idleReads: 0 },
        { turn: 'started while the reload was being made ready', idleReads: 1 },
      ])('finds a kill while its own reload waits for the end of a turn $turn', async ({ idleReads }) => {
        const options = chat();
        let reads = 0;
        Object.defineProperty(options, 'busy', { get: () => reads++ >= idleReads });
        const before = await open({}, options);
        let run!: ReturnType<typeof engine>;
        options.onCommand = async () => { options.onCommand = undefined; run = await replaced(options); };
        await before.tool(TOOL, { scope: 'self' });
        await ticks(before, 1);
        await ticks(run);
        expect(run.commands()).toEqual([RELOAD]);
      });

      it.each<{ start: string; act: (options: Options) => Promise<ReturnType<typeof engine>> }>([
        { start: 'an ordinary start, a plugin failing at it', act: async (options) => replaced(options) },
        { start: 'a resume in a new process, the store kept', act: async (options) => { await open({}, options); options.state = new Map(); return replaced(options); } },
        { start: 'a new copy of this plugin alone', act: async (options) => { await open({}, options); worker.age += 1; return open({}, options); } },
        { start: 'a /clear', act: async (options) => { const run = await open({}, options); options.state!.clear(); await run.conversation('clear'); return run; } },
        { start: 'a typed /reload-plugins that brings a new copy of this plugin and breaks another', act: async (options) => {
          const run = await open({}, options);
          let fresh!: ReturnType<typeof engine>;
          await run.command('reload-plugins', async () => { fresh = await broken(options); return {}; });
          return fresh;
        } },
        { start: 'a typed /reload-plugins still running at a look', act: async (options) => {
          const run = await open({}, options);
          let fresh!: ReturnType<typeof engine>;
          await run.command('reload-plugins', async () => { await ticks(run, 1); fresh = await broken(options); return {}; });
          return fresh;
        } },
        { start: 'its own reload that brings a new copy of this plugin and breaks another', act: async (options) => {
          const run = await open({}, options);
          let fresh!: ReturnType<typeof engine>;
          options.onCommand = async () => { options.onCommand = undefined; fresh = await broken(options); };
          await run.tool(TOOL, { scope: 'self' });
          await ticks(run, 1);
          return fresh;
        } },
        { start: 'a new copy of this plugin after a typed /reload-plugins broke another', act: async (options) => {
          const run = await open({}, options);
          await run.command('reload-plugins', async () => { options.plugins = listed('failed'); return {}; });
          return broken(options);
        } },
        { start: 'an exit, then a new process', act: async (options) => { const run = await open({}, options); await run.endSession(); options.state = new Map(); return replaced(options); } },
      ])('takes $start for no kill', async ({ act }) => {
        const run = await act(chat());
        await ticks(run);
        expect([run.commands(), run.logs]).toEqual([[], []]);
      });

      it('notes a reload that began while the plugin list and the note were read', async () => {
        let reloading = false;
        let written: unknown;
        const $ = { state: { get: async (ref: { plugin: string }) => { if (ref.plugin !== 'engine') reloading = true; return { value: ref.plugin === 'engine' ? [] : undefined }; }, set: async (_ref: unknown, value: unknown) => { written = value; } } };
        await workerNote($ as never, newDoorsState(), () => reloading);
        expect(written).toEqual({ failed: [], reloading: true, age: 60_000 });
      });

      it('keeps the chat as it was on a build that lists no plugins, one debug row saying a kill would go unseen', async () => {
        const dir = await logTemp();
        const run = await open({}, { plugins: null, env: { HOME, PLUGIN_LOG_DIR: dir }, runProcess: realProcess });
        await ticks(run, 3);
        await run.endSession();
        expect([run.commands(), run.logs, (await logRows(join(dir, 'professor'), 'debug')).map((row) => [row.event, row.msg])]).toEqual([[], [], [
          ['worker-record-unread', "professor: the plugins Claude Code lists could not be read or noted: Cannot read properties of undefined (reading 'get'); a plugin it ends with no hook of this plugin in flight does not reload this chat"],
        ]]);
      });
    });
  });

  it('takes a session offering no /reload-plugins as having nothing to repair: an info row, no error and no screen line', async () => {
    const dir = await logTemp();
    const files: Record<string, string> = {};
    const caller = engine(files);
    const absent = 'professor: $.command.run: no command named /reload-plugins in this session';
    const other = engine(files, { failCommand: absent, env: { HOME, PLUGIN_LOG_DIR: dir }, runProcess: realProcess });
    await caller.startSession();
    await other.startSession();
    vi.setSystemTime(T0 + 1000);
    await caller.tool(TOOL);
    await other.tick();
    await other.tick();
    await other.endSession();
    expect(other.commands()).toEqual([RELOAD]);
    const logs = join(dir, 'professor');
    expect((await logRows(logs, 'info')).filter((row) => row.event === 'reload-unavailable').map((row) => row.msg)).toEqual([`professor: this session offers no /reload-plugins, so nothing is reloaded: ${absent}`]);
    expect([await logRows(logs, 'errors'), other.logs]).toEqual([[], []]);
  });

  it('keeps a reload a stopped session refuses due until it runs, one debug row per streak, off screen; a real failure after it still shows', async () => {
    const dir = await logTemp();
    const files: Record<string, string> = {};
    const caller = engine(files);
    const stopped = 'professor: $.command.run: the session was stopped and nobody has sent input since';
    const options: Options = { failCommand: stopped, env: { HOME, PLUGIN_LOG_DIR: dir }, runProcess: realProcess };
    const other = engine(files, options);
    await caller.startSession();
    await other.startSession();
    vi.setSystemTime(T0 + 1000);
    await caller.tool(TOOL);
    await other.tick();
    await other.tick();
    expect(other.commands()).toEqual([RELOAD, RELOAD]);
    options.failCommand = undefined;
    await other.tick();
    await other.tick();
    expect(other.commands()).toEqual([RELOAD, RELOAD, RELOAD]);
    vi.setSystemTime(T0 + 2000);
    await caller.tool(TOOL);
    options.failCommand = stopped;
    await other.tick();
    options.failCommand = true;
    await other.tick();
    await other.endSession();
    expect(other.commands()).toEqual([RELOAD, RELOAD, RELOAD, RELOAD, RELOAD]);
    const logs = join(dir, 'professor');
    expect((await logRows(logs, 'debug')).filter((row) => row.event === 'reload-failed').map((row) => [row.level, row.msg])).toEqual([
      ['debug', `professor: the reload watch failed: ${stopped}; this chat keeps the plugins it has loaded`],
      ['debug', `professor: the reload watch failed: ${stopped}; this chat keeps the plugins it has loaded`],
    ]);
    expect((await logRows(logs, 'info')).filter((row) => row.event === 'plugins-reloaded').map((row) => row.msg)).toEqual(["professor: reloaded this chat's plugins on the reload signal: Reloaded: 3 plugins"]);
    expect((await logRows(logs, 'errors')).map((row) => [row.event, row.msg])).toEqual([
      ['reload-failed', 'professor: the reload watch failed: command.run: unknown command; this chat keeps the plugins it has loaded'],
    ]);
    expect(other.logs).toEqual(['professor: the reload watch failed: command.run: unknown command; this chat keeps the plugins it has loaded']);
  });

  it('starts the session and lets the call through when the tool cannot be registered', async () => {
    const run = engine({}, { failRegister: true });
    expect(await run.startSession()).toEqual({});
    expect(run.logs).toEqual(['professor: registering the reload_plugins tool failed: session not bound; this chat cannot ask for a reload, and still answers a signal']);
    expect(await run.tool(TOOL)).toEqual(RAN);
    expect(run.sleeping()).toEqual([5000]);
  });

  suite('a chat idle for 5 hours', () => {
    const HOUR = 3600 * 1000;
    const LINE = 'new plugin files are ready: this chat reloads them after its next message, or type /reload-plugins now';
    const HELD = { answer: { Text: { children: LINE } }, passed: false };
    const BARE = { answer: 'engine row', passed: true };
    const HELD_ROW = ['reload-held', 'professor: this chat is idle, so the reload signal waits for its next message'];
    const events = async (dir: string, level: 'debug' | 'info') => (await logRows(join(dir, 'professor'), level)).map((row) => [row.event, row.msg]);

    // The chat loads at T0, may submit at `submitAt`, and meets a signal sent at `now`.
    const meet = async (opts: Options & { submitAt?: number; now: number; ticks?: number; view?: unknown; seed?: Record<string, string> }) => {
      const dir = await logTemp();
      const { submitAt, now, ticks = 2, view, seed = {}, ...rest } = opts;
      const files: Record<string, string> = { ...seed };
      // The engine reads this object at each call, so a test turns the chat busy by writing to it.
      const options: Options = { env: { HOME, PLUGIN_LOG_DIR: dir }, runProcess: realProcess, ...rest };
      const run = engine(files, options);
      await run.startSession();
      if (view !== undefined) await run.band(view);
      if (submitAt !== undefined) {
        vi.setSystemTime(submitAt);
        await run.activity('prompt.submit');
      }
      vi.setSystemTime(now);
      files[SIGNAL] = `{"at":${now}}\n`;
      for (let i = 0; i < ticks; i += 1) await run.tick();
      return { run, dir, files, options };
    };
    // The next message: its prompt submitted, its turn running.
    const submit = async ({ run, options }: Awaited<ReturnType<typeof meet>>) => {
      options.busy = true;
      await run.activity('prompt.submit');
    };

    it.each([
      ['5 h minus 1 s after a prompt', T0 + 1000, T0 + 1000 + 5 * HOUR - 1000, [RELOAD], BARE],
      ['exactly 5 h after a prompt', T0 + 1000, T0 + 1000 + 5 * HOUR, [], HELD],
      ['5 h plus 1 s after a prompt', T0 + 1000, T0 + 1000 + 5 * HOUR + 1000, [], HELD],
      ['5 h after the load, no activity recorded', undefined, T0 + 5 * HOUR, [], HELD],
      ['5 h minus 1 s after the load, no activity recorded', undefined, T0 + 5 * HOUR - 1000, [RELOAD], BARE],
    ])('%s: reloads %j, draws %j', async (_name, submitAt, now, commands, band) => {
      const { run } = await meet({ submitAt, now });
      expect([run.commands(), await run.band(), run.box()]).toEqual([commands, band, []]);
    });

    it.each([[''], [' '], ['draft']])('never reads or fills a prompt box holding %j, through many looks: one redraw, one debug row, nothing on screen', async (box) => {
      const { run, dir } = await meet({ now: T0 + 6 * HOUR, ticks: 6, box });
      await run.endSession();
      expect([run.box(), run.commands(), run.redraws(), await events(dir, 'debug'), await events(dir, 'info'), run.logs]).toEqual([[], [], ['ui.render'], [HELD_ROW], [], []]);
    });

    it.each([
      ['the main view', undefined, false, HELD],
      ['the main view scrolled back', { isScrolledBack: true }, false, HELD],
      ['an agent view', { agentId: 'a1' }, false, BARE],
      ['a survey holding the band', undefined, true, BARE],
    ])('the held line on %s', async (_name, view, hasSurvey, band) => {
      const { run } = await meet({ now: T0 + 6 * HOUR });
      expect(await run.band(view, hasSurvey)).toEqual(band);
    });

    it('reloads once, after the next message is submitted, and takes the line away', async () => {
      const chat = await meet({ now: T0 + 6 * HOUR });
      await submit(chat);
      expect(await chat.run.band()).toEqual(HELD);
      await chat.run.tick();
      await chat.run.activity('turn.complete');
      chat.options.busy = false;
      await chat.run.tick();
      await chat.run.tick();
      expect([chat.run.commands(), await chat.run.band(), chat.run.redraws(), chat.run.box()]).toEqual([[RELOAD], BARE, ['ui.render', 'ui.render'], []]);
    });

    it.each([
      ['starts its turn', true],
      ['is dropped', false],
    ])('runs no reload while the next message is still on its way in, then one once it %s', async (_name, starts) => {
      const chat = await meet({ now: T0 + 6 * HOUR });
      let entered = () => {};
      let failed = (_error: Error) => {};
      const submitted = chat.run.activity('prompt.submit', () => new Promise<object>((resolve, reject) => { entered = () => resolve({}); failed = reject; }));
      await chat.run.tick();
      await chat.run.tick();
      expect([chat.run.commands(), await chat.run.band()]).toEqual([[], HELD]);
      if (starts) {
        chat.options.busy = true;
        entered();
        await submitted;
      } else {
        failed(new Error('the prompt was not entered'));
        await expect(submitted).rejects.toThrow('the prompt was not entered');
      }
      await chat.run.tick();
      await chat.run.tick();
      expect([chat.run.commands(), await chat.run.band()]).toEqual([[RELOAD], BARE]);
    });

    it('takes the line away at a reload the person typed, and reloads nothing more', async () => {
      const { run } = await meet({ now: T0 + 6 * HOUR });
      await run.command('reload-plugins');
      expect([await run.band(), run.redraws()]).toEqual([BARE, ['ui.render', 'ui.render']]);
      await run.tick();
      expect(run.commands()).toEqual([]);
    });

    it('gives one reload for two signals met while idle, one debug row each, one redraw', async () => {
      const chat = await meet({ now: T0 + 6 * HOUR });
      vi.setSystemTime(T0 + 7 * HOUR);
      chat.files[SIGNAL] = `{"at":${T0 + 7 * HOUR}}\n`;
      await chat.run.tick();
      await chat.run.tick();
      expect([chat.run.commands(), chat.run.redraws()]).toEqual([[], ['ui.render']]);
      await submit(chat);
      await chat.run.tick();
      await chat.run.tick();
      await chat.run.endSession();
      expect([chat.run.commands(), await events(chat.dir, 'debug')]).toEqual([[RELOAD], [HELD_ROW, HELD_ROW]]);
    });

    it('keeps the hold of a chat scrolled back after the next message, the line with it', async () => {
      const chat = await meet({ now: T0 + 6 * HOUR, view: { isScrolledBack: true } });
      await submit(chat);
      await chat.run.tick();
      expect([chat.run.commands(), await chat.run.band({ isScrolledBack: true })]).toEqual([[], HELD]);
      await chat.run.band({ isScrolledBack: false });
      await chat.run.tick();
      expect([chat.run.commands(), await chat.run.band()]).toEqual([[RELOAD], BARE]);
    });

    it('keeps the line while a stopped session refuses the reload', async () => {
      const chat = await meet({ now: T0 + 6 * HOUR });
      chat.options.failCommand = 'professor: $.command.run: the session was stopped and nobody has sent input since';
      await submit(chat);
      await chat.run.tick();
      expect(await chat.run.band()).toEqual(HELD);
      chat.options.failCommand = false;
      await chat.run.tick();
      expect([chat.run.commands(), await chat.run.band()]).toEqual([[RELOAD, RELOAD], BARE]);
    });

    it('counts a turn end as activity', async () => {
      const files: Record<string, string> = {};
      const run = engine(files);
      await run.startSession();
      vi.setSystemTime(T0 + 6 * HOUR);
      await run.activity('turn.complete');
      vi.setSystemTime(T0 + 6 * HOUR + 5 * HOUR - 1000);
      files[SIGNAL] = `{"at":${T0 + 11 * HOUR - 1000}}\n`;
      await run.tick();
      expect([run.commands(), await run.band()]).toEqual([[RELOAD], BARE]);
    });

    suite('a build older than a plugin minimum', () => {
      const CFG = '/cfg';
      const manifest = (range: string | undefined) => JSON.stringify({ name: 'professor', version: '0.2.2', ...(range === undefined ? {} : { engines: { 'claude-code': range } }) });
      const seed = (range: string | undefined): Record<string, string> => ({
        [`${CFG}/settings.json`]: JSON.stringify({ enabledPlugins: { 'professor@professor': true } }),
        [`${CFG}/plugins/known_marketplaces.json`]: JSON.stringify({ professor: { source: { source: 'directory', path: '/market' }, installLocation: '/market' } }),
        '/market/.claude-plugin/marketplace.json': JSON.stringify({ plugins: [{ name: 'professor', source: './plugins/professor' }] }),
        '/market/plugins/professor/.claude-plugin/plugin.json': manifest(range),
      });
      const env = (dir: string) => ({ HOME, CLAUDE_CONFIG_DIR: CFG, PLUGIN_LOG_DIR: dir });
      const LINE = 'professor: not reloaded — this chat runs Claude Code 2.1.334 and professor 0.2.2 needs >=2.1.335; it keeps the plugins it has loaded. Restart this chat to load them.';

      it.each([
        ['busy chat (command path)', { busy: true }, { busy: true }],
        ['idle chat (hold path)', { now: T0 + 6 * HOUR }, { now: T0 + 6 * HOUR }],
      ])('reloads nothing and draws nothing on a %s, writes one warning row and one screen line, and asks again never', async (_name, _a, extra) => {
        const dir = await logTemp();
        const { run } = await meet({ now: T0 + 1000, ticks: 3, ...extra, env: env(dir), build: '2.1.334', seed: seed('>=2.1.335'), runProcess: realProcess });
        await run.endSession();
        expect([run.commands(), run.redraws(), run.logs]).toEqual([[], [], [LINE]]);
        expect((await logRows(join(dir, 'professor'), 'warnings')).map((row) => [row.event, row.detail])).toEqual([
          ['reload-outgrown', { build: '2.1.334', plugins: [{ plugin: 'professor', version: '0.2.2', range: '>=2.1.335' }] }],
        ]);
      });

      it('checks nothing while the reload is held off the transcript foot', async () => {
        const dir = await logTemp();
        const { run } = await meet({ now: T0 + 1000, busy: true, view: { isScrolledBack: true }, env: env(dir), build: '2.1.334', seed: seed('>=2.1.335'), runProcess: realProcess });
        await run.endSession();
        expect([run.commands(), run.logs, await logRows(join(dir, 'professor'), 'warnings')]).toEqual([[], [], []]);
      });

      it.each([
        ['at the minimum', '2.1.335', '>=2.1.335'],
        ['above it', '2.1.336', '>=2.1.335'],
        ['a dev build at the minimum', '2.1.335-dev', '>=2.1.335'],
        ['a range form it cannot read', '2.1.331', '^2.1.335'],
        ['a manifest with no engines', '2.1.331', undefined],
      ])('reloads as before on %s', async (_name, build, range) => {
        const dir = await logTemp();
        const { run } = await meet({ now: T0 + 1000, env: env(dir), build, seed: seed(range), runProcess: realProcess });
        await run.endSession();
        expect([run.commands(), run.logs, await logRows(join(dir, 'professor'), 'warnings')]).toEqual([[RELOAD], [], []]);
      });

      it('reloads as before, with one debug row, when the build cannot be read', async () => {
        const dir = await logTemp();
        const { run } = await meet({ now: T0 + 1000, env: env(dir), build: null, seed: seed('>=2.1.335'), runProcess: realProcess });
        await run.endSession();
        expect([run.commands(), run.logs, (await logRows(join(dir, 'professor'), 'debug')).map((row) => row.event)]).toEqual([[RELOAD], [], ['reload-build-unread']]);
      });
    });

    it('reloads a chat that is working, however long since its last activity', async () => {
      const { run } = await meet({ now: T0 + 6 * HOUR, busy: true });
      expect([run.commands(), run.box()]).toEqual([[RELOAD], []]);
    });

    it('keeps the last activity in the store, and a reloaded plugin copy restores it', async () => {
      const store = new Map<string, unknown>();
      const first = engine({}, { store });
      await first.startSession();
      vi.setSystemTime(T0 + 7000);
      await first.activity('turn.complete');
      expect([...store]).toEqual([['reloadActivity:5f0c2a', T0 + 7000]]);
      const now = T0 + 7000 + 5 * HOUR;
      const files = { [SIGNAL]: `{"at":${now}}\n` };
      const restored = engine(files, { store });
      await restored.startSession();
      vi.setSystemTime(now);
      await restored.tick();
      expect([restored.commands(), await restored.band()]).toEqual([[], HELD]);
      store.set('reloadActivity:5f0c2a', now - 1000);
      vi.setSystemTime(T0 + 7000);
      const recent = engine(files, { store });
      await recent.startSession();
      vi.setSystemTime(now);
      await recent.tick();
      expect([recent.commands(), await recent.band()]).toEqual([[RELOAD], BARE]);
    });

    suite('the first-seen record', () => {
      const KEY = 'reloadActivity:5f0c2a';
      const DAY = 24 * HOUR;
      // The plugin loads afresh at `at` against the store, as every automatic reload does.
      const load = async (store: Map<string, unknown>, at: number, files: Record<string, string> = {}) => {
        vi.setSystemTime(at);
        const run = engine(files, { store });
        await run.startSession();
        return run;
      };

      it('writes the load time when the store holds no record, and a later load or reload never moves it', async () => {
        const store = new Map<string, unknown>();
        await load(store, T0);
        expect([...store]).toEqual([[KEY, T0]]);
        await load(store, T0 + HOUR);
        expect([...store]).toEqual([[KEY, T0]]);
      });

      it('holds a signal 5 h after the first load, however often the plugin reloaded between', async () => {
        const store = new Map<string, unknown>();
        await load(store, T0);
        await load(store, T0 + HOUR);
        await load(store, T0 + 3 * HOUR);
        const now = T0 + 5 * HOUR;
        const late = await load(store, now - 1000, { [SIGNAL]: `{"at":${now}}\n` });
        vi.setSystemTime(now);
        await late.tick();
        expect([late.commands(), await late.band()]).toEqual([[], HELD]);
      });

      it('reloads at a signal 5 h after the first load once a prompt at T0 + 2 h moved the record', async () => {
        const store = new Map<string, unknown>();
        const first = await load(store, T0);
        vi.setSystemTime(T0 + 2 * HOUR);
        await first.activity('prompt.submit');
        expect([...store]).toEqual([[KEY, T0 + 2 * HOUR]]);
        const now = T0 + 5 * HOUR;
        const later = await load(store, now - 1000, { [SIGNAL]: `{"at":${now}}\n` });
        vi.setSystemTime(now);
        await later.tick();
        expect([later.commands(), await later.band()]).toEqual([[RELOAD], BARE]);
      });

      it('drops other chats\' records 30 days old or older, never one a step younger and never its own', async () => {
        const T = T0 + 40 * DAY;
        const store = new Map<string, unknown>([
          [KEY, T - 31 * DAY],
          ['reloadActivity:old', T - 30 * DAY],
          ['reloadActivity:edge', T - 30 * DAY + 1],
          ['reloadActivity:odd', 'x'],
          ['reloadKill:old:handoff-compaction', T - 30 * DAY],
          ['reloadKill:edge:handoff-compaction', T - 30 * DAY + 1],
          ['other:old', 1],
        ]);
        await load(store, T);
        expect([...store]).toEqual([
          [KEY, T - 31 * DAY],
          ['reloadActivity:edge', T - 30 * DAY + 1],
          ['reloadActivity:odd', 'x'],
          ['reloadKill:edge:handoff-compaction', T - 30 * DAY + 1],
          ['other:old', 1],
        ]);
      });
    });
  });
});
