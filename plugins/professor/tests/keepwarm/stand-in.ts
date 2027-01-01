import { spawnSync } from 'node:child_process';
import { readFileSync, statSync } from 'node:fs';
import type { EngineInterface, On, PluginOptions } from 'claude-code';
import { newDoorsState } from '../../plugins/professor/hooks/doors.ts';
import { keepwarmState, keepwarmSessionStart, keepwarmPromptSubmit, keepwarmTurnStart, keepwarmTurnStep, keepwarmTurnComplete, keepwarmSessionCompact, keepwarmSessionEnd, keepwarmToolCall, keepwarmSubagentStop, registerKeepwarm } from '../../plugins/professor/hooks/keepwarm.ts';
import { keepwarmAbovePrompt, keepwarmLineFailed } from '../../plugins/professor/hooks/keepwarm-look.ts';
function register(on: On, options: PluginOptions) {
  // Keep-warm alone; the shared dispatch is exercised separately.
  const s = keepwarmState(options, newDoorsState().log);
  registerKeepwarm(on, s, () => true);
  on('tool.call', ($, e, next) => keepwarmToolCall($, e, next, s));
  on('classic.SubagentStop', (_$, e, next) => { keepwarmSubagentStop(e, s); return next(e); });
  on('ui.render', { component: 'AbovePrompt' }, ($, e, next) => keepwarmAbovePrompt($, e, next, s))
    .catch(($, e, next) => { keepwarmLineFailed($, s, next.error.message ?? next.error.kind); return next(e); });
  on('session.start', ($, e, next) => keepwarmSessionStart($, e, next, s));
  on('prompt.submit', ($, e, next) => keepwarmPromptSubmit($, e, next, s));
  on('turn.start', ($, e, next) => keepwarmTurnStart($, e, next, s));
  on('turn.complete', ($, e, next) => keepwarmTurnComplete($, e, next, s));
  on('session.compact', ($, e, next) => keepwarmSessionCompact($, e, next, s));
  on('session.end', ($, e, next) => keepwarmSessionEnd($, e, next, s));
  on('turn.step', async function* ($, e, next) { return yield* keepwarmTurnStep($, e, next, s); });
}
/** The poke whole: `head` is its count and size ("1/4, 50k tokens"), `bullets` its items. */
export const pokeText = (head: string, bullets: string, compact = false) => `Keep-warm poke ${head}: your prompt cache was about to expire, so this turn keeps it warm. Check the health of what you wait on:\n${bullets}\nTake one cheap look per item, unless the facts above or an earlier poke already answer it: is it alive, moving and on the task you gave it? Read only the end of its file (\`tail -c 1500\`), never a whole output or transcript.\nHealthy: leave it alone. Stuck, failed, looping, off-task or pointless: act now (fix, message, restart or stop it) and say so. Start no new work and do not poll.\n${compact ? 'If you will still be waiting at the next poke, call handoff_compaction with cache_1h: true before your line: the compaction rewrites the cache anyway, and the new cache lasts an hour instead of five minutes.\n' : ''}End with one line, the last thing your reader sees: what you wait on, its state and what it brings back. Where your own instructions fix how a waiting reply looks, they win.`;
export class Harness {
  debug: string[] = []; now = 1792247410124; status: string | undefined; statuses: (string | undefined)[] = []; toasts: string[] = [];
  handlers = new Map<string, { matcher: Record<string, unknown>; fn: Function; caught?: Function }[]>();
  timers: { at: number; interval: number; active: boolean; fn: () => unknown }[] = [];
  messages: { role: string; text: string; toolUses: unknown[] }[] = [];
  sends: { to: { agentId: string }; text: string }[] = []; sendImpl: ((input: any) => Promise<any>) | null = null;
  submits: { text: string; asUser?: true }[] = []; submitImpl: ((input: any) => Promise<any>) | null = null; placed: string[] | null = null; notes: string[] = []; noteAnswer: () => object = () => ({ message: {}, uuid: 'n' }); lists = 0; writes: string[] = []; paths: string[] = []; realRun = false; values = new Map<string, unknown>(); commands: unknown[] = [];
  draft = ''; id = 'session-1'; tools: string[] = []; toolsError: Error | null = null; env: Record<string, string> = {}; loadError: unknown;
  agents = [{ id: 'a', status: 'waiting' }]; writeError: Error | null = null; writeImpl: (() => Promise<void>) | null = null; storeError: Error | null = null;
  /** The plugin's one store file as Claude Code locks it: while a write holds it, another writer is refused. */
  storeLock: { held: boolean } | null = null; kept = new Map<string, { value: unknown; version: number }>(); files = new Map<string, { size: number; mtimeMs: number }>();
  contextUsage: { tokens?: number; breakdown?: { totalTokens: number } } = {}; invalidated: string[] = [];
  pokeUsage = { input_tokens: 25, output_tokens: 3, cache_read_input_tokens: 49745, cache_creation_input_tokens: 807, model: 'claude-haiku-5-5' };
  engine: EngineInterface;
  constructor(options: PluginOptions = {}, env: Record<string, string> = {}) {
    this.env = { HOME: '/h', ...env };
    const timer = (ms: number, fn: () => unknown, interval: number) => {
      const t = { at: this.now + ms, fn, interval, active: true }; this.timers.push(t);
      return { cancel: () => { t.active = false; } };
    };
    this.engine = {
      plugin: { root: '/test-plugin' }, process: { run: async (argv: string[]) => argv[0] === '/bin/sh' && argv[3] === 'plugin-log' ? this.pluginLog(argv) : { exitCode: 0, stdout: '', stderr: '' } },
      env: { get: async (name: string) => this.env[name] },
      // The plugin log reads its lock and stats its level files here, synchronously like the append itself: a path the test never wrote is missing.
      fs: { read: async (path: string) => readFileSync(path, 'utf8'), stat: async (path: string) => this.files.get(path) ?? { size: statSync(path).size } },
      clock: { now: async () => this.now, after: (ms: number, fn: () => unknown) => timer(ms, fn, 0), every: (ms: number, fn: () => unknown) => timer(ms, fn, ms),
        sleep: (ms: number, options?: { signal?: AbortSignal }) => new Promise<void>((resolve, reject) => {
          const signal = options?.signal; if (signal?.aborted) { reject(signal.reason); return; }
          const t = timer(ms, resolve, 0); signal?.addEventListener('abort', () => { t.cancel(); reject(signal.reason); }, { once: true });
        }) },
      prompt: { read: async () => ({ text: this.draft }), submit: async (input: any) => { this.submits.push(input); return this.submitImpl ? this.submitImpl(input) : { text: input.text }; } },
      session: { id: async () => this.id, messages: async () => this.messages, usage: async () => ({ context: { window: 200000, ...this.contextUsage } }), append: async (input: any) => { const answer = this.noteAnswer(); if (!('deny' in answer)) this.notes.push(input.message.content[0].text); return answer; }, send: async (input: any) => { this.sends.push(input); return this.sendImpl ? this.sendImpl(input) : { isDelivered: true }; } },
      state: { get: async (ref: { plugin: string; key: string }) => this.kept.get(ref.plugin + '/' + ref.key) ?? { value: undefined, version: 0 }, set: async (ref: { plugin: string; key: string }, value: unknown) => { const key = ref.plugin + '/' + ref.key, version = (this.kept.get(key)?.version ?? 0) + 1; this.kept.set(key, { value: structuredClone(value), version }); return { ok: true, version }; } },
      agent: { list: async () => { this.lists++; return this.agents; } },
      tool: { list: async () => { if (this.toolsError) throw this.toolsError; return this.tools.map(name => ({ name, description: '' })); } },
      store: { get: async (key: string) => { if (this.storeError) throw this.storeError; return this.values.get(key); }, set: async (key: string, value: unknown) => {
        if (this.storeError) throw this.storeError;
        if (this.storeLock?.held) throw new Error('Lock file is already being held');
        if (this.storeLock) { this.storeLock.held = true; await new Promise<void>(resolve => { this.timers.push({ at: this.now + 5, fn: resolve, interval: 0, active: true }); }); this.storeLock.held = false; }
        this.values.set(key, value);
      }, keys: async () => { if (this.storeError) throw this.storeError; return [...this.values.keys()]; }, delete: async (key: string) => { if (this.storeError) throw this.storeError; this.values.delete(key); } },
      command: { register: (value: unknown) => this.commands.push(value) },
      ui: { log: (text: string) => this.debug.push(text), status: (text: string | undefined) => { this.status = text; this.statuses.push(text); }, toast: (text: string) => this.toasts.push(text), invalidate: (event: string) => { this.invalidated.push(event); },
        // Rows only where a terminal draws them (`placed`); elsewhere a poke goes out as its whole text.
        place: async ({ id }: { id: string }) => { if (!this.placed) return { isPlaced: false, reason: 'headless' }; this.placed.push(id); return { isPlaced: true, requestId: id }; } },
    } as unknown as EngineInterface;
    const on = ((event: string, ...args: unknown[]) => {
      const matcher = args.length > 1 ? args[0] as Record<string, unknown> : {};
      const fn = args.at(-1) as Function;
      const handler: { matcher: Record<string, unknown>; fn: Function; caught?: Function } = { matcher, fn };
      this.handlers.set(event, [...this.handlers.get(event) ?? [], handler]);
      return { catch: (caught: Function) => { handler.caught = caught; } };
    }) as unknown as On;
    try { register(on, options); } catch (error) { this.loadError = String(error); }
  }
  /** The plugin-log append script: rows are recorded as written; `realRun` also runs the script. */
  async pluginLog(argv: string[]) {
    if (this.writeError) throw this.writeError;
    if (this.writeImpl) await this.writeImpl();
    for (let i = 10; i < argv.length; i += 2) { this.paths.push(`${argv[4]}/${argv[i]}`); this.writes.push(argv[i + 1]!); }
    if (!this.realRun) return { exitCode: 0, stdout: '', stderr: '' };
    const done = spawnSync(argv[0]!, argv.slice(1), { encoding: 'utf8' });
    return { exitCode: done.status ?? 1, stdout: done.stdout, stderr: done.stderr };
  }
  async emit(event: string, input: any = {}, result: any = {}) {
    let forwarded: unknown;
    for (const { matcher, fn, caught } of this.handlers.get(event) ?? []) {
      if (!Object.entries(matcher).every(([key, value]) => input[key] === value)) continue;
      const next = async (e: unknown) => { forwarded = e; return result; };
      try { forwarded = await fn(this.engine, input, next); }
      catch (error) { if (!caught) throw error; forwarded = await caught(this.engine, input, Object.assign(next, { error: { kind: 'throw', message: (error as Error).message } })); }
    }
    // The rows the hook queued are written off its path, as Claude Code runs them: let those writes land.
    await this.settle();
    return { result: forwarded, input };
  }
  async step(usage: any = { input_tokens: 2, output_tokens: 807, cache_read_input_tokens: 48952, cache_creation_input_tokens: 793, model: 'claude-haiku-5-5' }, agentId?: string, turnId = 't') {
    const e = { turnId, index: 0, model: 'claude-haiku-5-5', messageCount: 5, ...(agentId ? { agentId } : {}) };
    for (const { fn } of this.handlers.get('turn.step') ?? []) {
      const iterator = fn(this.engine, e, async function* (input: unknown) { yield { marker: input }; return { usage }; });
      while (!(await iterator.next()).done) { /* drain unchanged stream */ }
    }
  }
  async start() { await this.emit('session.start', { cwd: '.', surface: 'terminal', isInteractive: true }); }
  async stop(tasks: unknown = [{ id: 'a', type: 'subagent', status: 'running', description: 'Audit sk-test-123' }]) { return this.emit('classic.Stop', { background_tasks: tasks }); }
  async agentWait(id = 'sub', own = true, read?: number) {
    this.agents.push({ id, status: 'waiting', description: 'Worker' } as any); await this.emit('turn.start', { agentId: id, turnId: id, text: 'Do work' });
    await this.step(read ? { input_tokens: 2, output_tokens: 807, cache_read_input_tokens: read, cache_creation_input_tokens: 793, model: 'claude-haiku-5-5' } : undefined, id, id);
    if (own) await this.emit('tool.call', { agentId: id, tool: 'Bash', command: 'sleep 540', run_in_background: true, tool_use_id: 'tool-' + id }, { result: { backgroundTaskId: 'work-' + id } });
    await this.emit('classic.SubagentStop', { agent_id: id, background_tasks: [{ id: 'work-' + id, type: 'shell', status: 'running', description: 'Work', command: 'sleep 540' }] });
    await this.emit('turn.complete', { agentId: id, turnId: id, reason: 'answer', durationMs: 100, answer: 'WAITING' });
  }
  async warmReply(output = 3, id = 'sub') {
    const text = this.sends.findLast(s => s.to.agentId === id)!.text;
    await this.emit('turn.start', { agentId: id, turnId: 'warm-' + id, text });
    await this.emit('session.receive', { agentId: id, text, origin: { kind: 'coordinator', plugin: 'professor' } });
    const usage = { input_tokens: 25, output_tokens: output, cache_read_input_tokens: 49745, cache_creation_input_tokens: 807, model: 'claude-haiku-5-5' };
    await this.step(usage, id, 'warm-' + id);
    await this.emit('turn.complete', { agentId: id, turnId: 'warm-' + id, reason: 'answer', durationMs: 100, usage, answer: 'K' });
  }
  /** The main chat's visible poke turn as Claude Code runs it: the plugin's submit, the turn, its Stop and its completion. */
  async pokeReply({ usage = this.pokeUsage as any, tasks = undefined as unknown, reason = 'answer', order = 'stop-first', hook = true, compact = undefined as 'auto' | undefined, compactEnv = {} as Record<string, string> } = {}) {
    const text = this.submits.at(-1)!.text, turnId = 'poke-' + this.submits.length;
    if (hook) await this.emit('prompt.submit', { text, origin: { kind: 'plugin', name: 'professor' } });
    await this.emit('turn.start', { turnId, text });
    // A compaction may set Claude Code's TTL variables inside the turn, as handoff-compaction's 1h compaction does.
    if (compact) { Object.assign(this.env, compactEnv); await this.emit('session.compact', { trigger: compact, messages: [] }); }
    await this.step(usage ?? this.pokeUsage, undefined, turnId);
    const complete = () => this.emit('turn.complete', { turnId, reason, durationMs: 100, ...(usage ? { usage } : {}), answer: 'waiting' });
    if (order === 'complete-first') { await complete(); await this.stop(tasks); } else { await this.stop(tasks); await complete(); }
  }
  async arm() { await this.start(); await this.step(); await this.stop(); }
  async advance(ms: number) {
    const target = this.now + ms;
    for (let i = 0; i < 1000; i++) {
      const t = this.timers.filter(t => t.active && t.at <= target).sort((a, b) => a.at - b.at)[0];
      if (!t) break;
      this.now = t.at;
      if (t.interval) t.at += t.interval; else t.active = false;
      await t.fn(); await this.settle();
    }
    this.now = target; await this.settle();
  }
  async settle() { for (let i = 0; i < 30; i++) await Promise.resolve(); }
  get pending() { return this.timers.filter(t => t.active && !t.interval); }
  /** The decision rows the plugin logged, each the `detail` of its level row. */
  rows() { return this.writes.map(text => JSON.parse(text).detail); }
  snapshot(id = this.id) { const prefix = `session:${encodeURIComponent(id)}:`; return [...this.values.entries()].filter(([key]) => key.startsWith(prefix)).map(([, value]) => value).at(-1) as any; }
  async command(args: string) { return (await this.emit('command.run', { command: 'keepwarm', args })).result as { text: string }; }
}
