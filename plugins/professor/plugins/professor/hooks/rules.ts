import type { EngineInterface, HookFailure, On } from 'claude-code';
import { abortOnly, untilAborted } from '../src/abort';
import { AgentTypes } from '../src/agent-types';
import { createLimit, type Limit, type Rows } from '../src/bounded-calls';
import { causeText } from '../src/failure-screen';
import type { PluginLogLevel } from '../src/plugin-log';
import { compactionStart, compactStartNamesLoop } from '../src/rules-compaction';
import { ancestorDirs, nestedPath, render, rulesFor, splitShared, targeted, type Rule, type Tier } from '../src/rules-delivery';
import { admits, MAIN, readRule } from '../src/rules-visible-to';
import { failureCause } from '../src/visibility-failures';
import { failureShown, hookFailed as doorsHookFailed, logWrite as doorsLogWrite, message, plog as doorsPlog, PLUGIN, report as doorsReport, type DoorsState } from './doors';

// Rule delivery's adapter, registered from professor.ts: every decision lives in src/rules-*.ts. Claude Code answers the shared
// instruction context once for every loop, so a targeted rule leaves it and
// reaches each loop it names on its own: main at each SessionStart, a sub-agent
// at SubagentStart. A compaction drops what a loop was given; Claude Code then
// fires SessionStart (compact) into the compacted loop, naming a sub-agent in its
// agent_id from 2.1.330 on; before it nothing names the loop, so each
// session.compact, which names its loop, is paired with the next start.
// A failure is logged with its context and the rule goes on reaching every loop; on screen, one line per failure
// cause (failure-screen.ts, through doors.ts). Every wait on what is not a hook's own `$` or `next` call ends at its
// abort signal (abort.ts), and the hook then passes its event on whole. The plugin log and the failure screen are the
// plugin's own, in doors.ts; this file's rows name `hooks/rules.ts`.

const FILE = 'rules.ts';

type Snapshot = { rules: Map<string, Rule>; byAlias: Map<string, Rule> };
export type RulesState = State;
type State = {
  snapshot?: Promise<Snapshot>;
  /** Rules read on demand for a `nested_memory` attachment, by the path it names. */
  nested: Map<string, Promise<Rule | undefined>>;
  /** Rules main was given at its last session start. */
  mainGiven: Set<string>;
  /** Files the engine put in the last shared context; undefined before the first. */
  engineLoaded?: Set<string>;
  /** Rules the last shared context left out; undefined before the first, when every targeted rule is handed on. */
  dropped?: Set<string>;
  /** The loops compacting (an agent id, or `main`), oldest first, each waiting for its SessionStart (compact). */
  compacting: string[];
  /** Whether this engine's SessionStart (compact) names its loop; read once, at the first start. */
  namesLoop?: Promise<boolean>;
  /** Bumped by each start and each failure, so a hook that outlived its budget changes nothing. */
  startGen: number;
  contextGen: number;
  types: AgentTypes;
  /** The plugin's log, its problems logged and its failure screen. */
  doors: DoorsState;
};

function missing(error: unknown): boolean {
  if (typeof error === 'object' && error !== null && 'code' in error && typeof error.code === 'string') return error.code === 'ENOENT';
  // Claude Code words it `<plugin>: $.fs.list(<path>) failed: ENOENT`, with no code.
  return /\bENOENT\b/.test(message(error));
}

// Error rows show on screen too; every row goes to the plugin log.
function plog($: EngineInterface, state: State, level: PluginLogLevel, event: string, msg: string, hook: string, detail?: Record<string, unknown>): void {
  doorsPlog($, state.doors, level, event, msg, hook, detail, FILE);
}

// A row to the plugin log alone.
function logWrite($: EngineInterface, state: State, level: PluginLogLevel, event: string, msg: string, hook: string, detail?: Record<string, unknown>): void {
  doorsLogWrite($, state.doors, level, event, msg, hook, detail, FILE);
}

// One row per distinct problem per module life: a rule read at every start would repeat it.
function report($: EngineInterface, state: State, level: PluginLogLevel, event: string, msg: string, hook: string, detail?: Record<string, unknown>): void {
  doorsReport($, state.doors, level, event, msg, hook, detail, FILE);
}

function failureText(hook: string, failure: Pick<HookFailure, 'kind' | 'message'>, context: string): string {
  return `${PLUGIN}: ${hook} failed; ${context} (${causeText(failure)})`;
}

// A hook's failure: its row in errors.jsonl, and on screen what failure-screen.ts says for its cause.
function hookFailed($: EngineInterface, state: State, hook: string, failure: HookFailure, context: string, detail: Record<string, unknown>): void {
  doorsHookFailed($, state.doors, hook, failure, failureText(hook, failure, context), detail, FILE);
}

// What a hook takes when its main start failed or was aborted: main is given nothing, its rules stay shared.
function mainGivesNothing(state: State): void {
  state.startGen += 1;
  state.mainGiven = new Set();
}

// What a hook takes when the shared context's answer failed or was aborted: it is left whole.
function contextLeftWhole(state: State): void {
  state.contextGen += 1;
  state.dropped = new Set();
}

// `emit` takes its rows: run at once, or held by a concurrent walk until the file's turn.
async function readRuleFile($: EngineInterface, state: State, path: string, real: string, tier: Tier, emit: (row: () => void) => void = (row) => row()): Promise<Rule | undefined> {
  let text: string;
  try {
    text = await $.fs.read(path);
  } catch (error) {
    emit(() => report($, state, 'error', 'rule-unreadable', `${PLUGIN}: reading ${path} failed: ${message(error)}; its visible-to is not read, the rule reaches every loop the engine gives it to`, 'readRuleFile', { error: message(error), path }));
    return undefined;
  }
  const read = readRule(text);
  if (read.problem !== undefined) emit(() => report($, state, 'error', 'frontmatter-problem', `${PLUGIN}: ${path}: ${read.problem}; the rule is kept and reaches every loop`, 'readRuleFile', { error: read.problem, path }));
  return { path: real, tier, ...read };
}

// One entry of a rules directory, resolved: its kind and real path, or the row saying why it is not read.
async function resolved($: EngineInterface, state: State, dir: string, entry: { name: string; kind: string }, rows: Rows): Promise<{ path: string; kind: string; real: string } | undefined> {
  const path = `${dir}/${entry.name}`;
  try {
    const stat = await $.fs.stat(path, { resolve: true });
    return { path, kind: stat.kind, real: stat.realPath ?? path };
  } catch (error) {
    rows.push(() => report($, state, 'error', 'rule-unreadable', `${PLUGIN}: resolving ${path} failed: ${message(error)}; it is not read`, 'walk', { error: message(error), path }));
    return undefined;
  }
}

// Every `*.md` under a rules directory, links followed, each file once by its real path. A directory's entries are
// resolved together and each file is read ahead (its row and its rule held), then the entries are taken in name order:
// which directory is entered, which file is a known alias and which row comes first are decided in that order, as
// when one call followed another. A file read ahead that an earlier entry already supplied is dropped with its rows;
// one an earlier entry could not read is read again by the later entry's own path.
async function walk($: EngineInterface, state: State, dir: string, tier: Tier, snapshot: Snapshot, seen: Set<string>, limit: Limit): Promise<void> {
  let entries;
  try {
    entries = await limit(() => $.fs.list(dir));
  } catch (error) {
    if (!missing(error)) report($, state, 'error', 'rules-dir-unlisted', `${PLUGIN}: listing ${dir} failed: ${message(error)}; its rules are not read and reach every loop the engine gives them to`, 'walk', { error: message(error), path: dir });
    return;
  }
  const sorted = [...entries].sort((a, b) => a.name.localeCompare(b.name));
  const steps = sorted.map((entry) => {
    const rows: Rows = [];
    return { rows, stat: limit(() => resolved($, state, dir, entry, rows)) };
  });
  const aheadOf = new Map<string, { path: string; rows: Rows; rule: Promise<Rule | undefined> }>();
  for (const [index, entry] of sorted.entries()) {
    const found = await steps[index]!.stat;
    if (found === undefined || found.kind !== 'file' || !entry.name.endsWith('.md') || snapshot.rules.has(found.real) || aheadOf.has(found.real)) continue;
    const rows: Rows = [];
    aheadOf.set(found.real, { path: found.path, rows, rule: limit(() => readRuleFile($, state, found.path, found.real, tier, (row) => { rows.push(row); })) });
  }
  for (const [index, entry] of sorted.entries()) {
    const step = steps[index]!;
    const found = await step.stat;
    for (const row of step.rows) row();
    if (found === undefined) continue;
    const { path, kind, real } = found;
    if (kind === 'dir') {
      if (seen.has(real)) continue;
      seen.add(real);
      await walk($, state, path, tier, snapshot, seen, limit);
    } else if (kind === 'file' && entry.name.endsWith('.md')) {
      const known = snapshot.rules.get(real);
      if (known !== undefined) {
        snapshot.byAlias.set(path, known);
        continue;
      }
      const ahead = aheadOf.get(real)!;
      // A later alias of a file an earlier entry could not read is read again by its own path, as one call after another did.
      const rule = ahead.path === path ? await ahead.rule : await limit(() => readRuleFile($, state, path, real, tier));
      if (ahead.path === path) for (const row of ahead.rows) row();
      if (rule === undefined) continue;
      snapshot.rules.set(real, rule);
      snapshot.byAlias.set(path, rule);
    }
  }
}

// The user tier (`$CLAUDE_CONFIG_DIR/rules`, else `~/.claude/rules`), then `.claude/rules` in the session root and each directory above it, below home.
// Fills `snapshot` as it goes, so a failure part way keeps what was found.
async function discover($: EngineInterface, state: State, snapshot: Snapshot): Promise<Snapshot> {
  const limit = createLimit();
  const home = (await $.env.get('HOME')) || undefined;
  const config = (await $.env.get('CLAUDE_CONFIG_DIR')) || (home === undefined ? undefined : `${home.replace(/\/+$/, '')}/.claude`);
  if (config === undefined) report($, state, 'error', 'user-tier-skipped', `${PLUGIN}: neither CLAUDE_CONFIG_DIR nor HOME is set; user rules are not read and reach every loop`, 'discover');
  else await walk($, state, `${config.replace(/\/+$/, '')}/rules`, 'user', snapshot, new Set(), limit);
  for (const dir of ancestorDirs(await $.session.root(), home)) {
    await walk($, state, `${dir === '/' ? '' : dir}/.claude/rules`, 'project', snapshot, new Set(), limit);
  }
  return snapshot;
}

function snapshotOf($: EngineInterface, state: State, fresh: boolean): Promise<Snapshot> {
  if (fresh || state.snapshot === undefined) {
    state.nested.clear();
    const snapshot: Snapshot = { rules: new Map(), byAlias: new Map() };
    state.snapshot = discover($, state, snapshot).catch((error) => {
      report($, state, 'error', 'discovery-failed', `${PLUGIN}: finding the rules failed: ${message(error)}; the rules found before it stay targeted, every other rule reaches every loop`, 'discover', { error: message(error), found: snapshot.rules.size });
      return snapshot;
    });
  }
  return state.snapshot;
}

// A `nested_memory` file: a rule found at discovery, else one read now when it sits in a rules directory.
async function ruleAt($: EngineInterface, state: State, path: string, signal: AbortSignal): Promise<Rule | undefined> {
  const snapshot = await untilAborted(() => snapshotOf($, state, false), signal);
  const known = snapshot.byAlias.get(path) ?? snapshot.rules.get(path);
  if (known !== undefined || !path.includes('/.claude/rules/') || !path.endsWith('.md')) return known;
  return untilAborted(() => {
    let read = state.nested.get(path);
    if (read === undefined) {
      read = readRuleFile($, state, path, path, 'project');
      state.nested.set(path, read);
    }
    return read;
  }, signal);
}

// A failed agent list: its row in errors.jsonl, and on screen one line per cause, keyed as tool visibility keys it.
function agentListFailed($: EngineInterface, state: State, error: unknown, action: string, agentId: string, type: string | undefined, hook: string): void {
  const line = `${PLUGIN}: listing agents failed: ${message(error)} ${action}; loop ${agentId} ${type ? `takes its announced type ${type}` : 'is treated as unknown'}`;
  logWrite($, state, 'error', 'agent-list-failed', line, hook, { error: message(error), agentId, ...(type ? { type } : {}) });
  failureShown($, state.doors, failureCause('agent-list-failed', message(error)), line, hook, FILE);
}

// A loop's agent type; undefined, said once per loop, when nothing names it.
async function loopOf($: EngineInterface, state: State, agentId: string, action: string, hook: string, signal: AbortSignal): Promise<string | undefined> {
  const type = await untilAborted(() => {
    const failures: unknown[] = [];
    const typed = state.types.of(agentId, () => $.agent.list(), (error) => failures.push(error));
    // Logged as the list settles, before the hook reads its answer, whether or not the hook was aborted meanwhile.
    void typed.then((known) => { for (const error of failures) agentListFailed($, state, error, action, agentId, known, hook); });
    return typed;
  }, signal);
  if (type) return type;
  if (state.types.firstMiss(agentId)) {
    if (state.types.named(agentId)) plog($, state, 'error', 'loop-unresolved', `${PLUGIN}: loop ${agentId} resolves to no agent type ${action}; its rules are delivered as if every rule named it`, hook, { agentId, action });
    else plog($, state, 'debug', 'engine-loop', `${PLUGIN}: loop ${agentId} is the engine's own (no agent list row or SubagentStart names it) ${action}; its rules are delivered as if every rule named it`, hook, { agentId, action });
  }
  return undefined;
}

// The targeted rules a loop receives; an unknown loop receives every one the shared context left out.
function giveTo(snapshot: Snapshot, state: State, loop: string | undefined): Rule[] {
  if (loop !== undefined) return rulesFor(snapshot.rules.values(), loop, state.dropped);
  return [...snapshot.rules.values()].filter((rule) => targeted(rule) && (state.dropped === undefined || state.dropped.has(rule.path)));
}

// A sub-agent's targeted rules, handed on with the result of its start or its compaction's SessionStart;
// with no agent id, a loop nothing names.
// An abort while it waits hands the result on as it came.
async function handOn<R extends { additionalContext?: string[] }>($: EngineInterface, state: State, agentId: string | undefined, agentType: string | undefined, result: R, when: string, hook: string, signal: AbortSignal): Promise<R> {
  if (agentId !== undefined && agentType) state.types.learn(agentId, agentType);
  let loop: string | undefined;
  let snapshot: Snapshot;
  try {
    loop = (agentId === undefined ? undefined : await loopOf($, state, agentId, `at ${when}`, hook, signal)) ?? (agentType || undefined);
    snapshot = await untilAborted(() => snapshotOf($, state, false), signal);
  } catch (error) {
    abortOnly(error);
    return result;
  }
  const give = giveTo(snapshot, state, loop);
  if (give.length === 0) return result;
  plog($, state, 'info', 'delivered', `${PLUGIN}: ${loop ?? `unknown loop ${agentId}`} given ${give.length} targeted ${give.length === 1 ? 'rule' : 'rules'} at ${when}`, hook, { loop, agentId, rules: give.map((rule) => rule.path) });
  return { ...result, additionalContext: [...(result.additionalContext ?? []), render(give)] };
}

// Whether this engine's compaction start names its loop; an engine whose version cannot be read (one too old for
// $.session.version) is taken as one whose start names none.
async function engineNamesLoop($: EngineInterface, state: State): Promise<boolean> {
  try {
    const version = await $.session.version();
    return compactStartNamesLoop(version.base ?? version.version);
  } catch (error) {
    report($, state, 'debug', 'engine-version-unreadable', `${PLUGIN}: reading the Claude Code version failed: ${message(error)}; each compaction is paired with the next start, as before 2.1.330`, 'classic.SessionStart', { error: message(error) });
    return false;
  }
}

function unpair(state: State, key: string): void {
  const at = state.compacting.lastIndexOf(key);
  if (at >= 0) state.compacting.splice(at, 1);
}

function newState(doors: DoorsState): State {
  return { nested: new Map(), mainGiven: new Set(), compacting: [], startGen: 0, contextGen: 0, types: new AgentTypes(), doors };
}

/** Registers the visible-to rules' hooks on the plugin's `on`, its screen lines through `doors`; sets `started.rules`, its
 * state for rulesSubagentStart: the engine takes one classic.SubagentStart hook per plugin, which hooks/professor.ts registers. */
export function registerRules(on: On, doors: DoorsState, started: { rules?: RulesState }): void {
  const state = newState(doors);

  // Main's targeted rules, at every start: startup, resume, clear, compact, fork, read fresh each time.
  // A compaction's start goes to the loop it names (compaction.ts): a sub-agent's leaves main's state alone.
  on('classic.SessionStart', async ($, e, next) => {
    // Started at the first start, so a compaction's start finds it read.
    const namesLoopRead = (state.namesLoop ??= engineNamesLoop($, state));
    if (e.source === 'compact') {
      let namesLoop: boolean;
      try {
        namesLoop = await untilAborted(() => namesLoopRead, next.signal);
      } catch (error) {
        abortOnly(error);
        // Its compaction is still taken off the waiting list, as on an engine whose start names no loop: on one whose
        // start names it, the list pairs nothing, so a leftover there would only grow it and here misname a later start.
        state.compacting = compactionStart(e.agent_id, false, state.compacting).compacting;
        return next(e);
      }
      const start = compactionStart(e.agent_id, namesLoop, state.compacting);
      state.compacting = start.compacting;
      if (start.loop === undefined) {
        const loops = start.unpaired;
        // The loops in the text: one row per distinct set, a repeat of the same one not written again.
        report($, state, 'warning', 'compaction-unpaired', `${PLUGIN}: ${loops.length === 0 ? `a compaction ${PLUGIN} did not see (a hook above it answered it)` : `${loops.length} overlapping compactions (${loops.join(', ')})`} started a loop it cannot name on an engine whose compaction start names none (before 2.1.330); that loop is given every targeted rule`, 'classic.SessionStart', { loops });
        return handOn($, state, undefined, undefined, await next(e), 'an unpaired compaction', 'classic.SessionStart', next.signal);
      }
      if (start.loop !== MAIN) return handOn($, state, start.loop, e.agent_type, await next(e), 'its compaction', 'classic.SessionStart', next.signal);
    }
    const gen = ++state.startGen;
    const result = await next(e);
    let snapshot: Snapshot;
    try {
      snapshot = await untilAborted(() => snapshotOf($, state, true), next.signal);
    } catch (error) {
      abortOnly(error);
      mainGivesNothing(state);
      return result;
    }
    const loaded = state.engineLoaded;
    const give = rulesFor(snapshot.rules.values(), MAIN).filter((rule) => loaded === undefined || loaded.has(rule.path));
    if (gen !== state.startGen) return result;
    state.mainGiven = new Set(give.map((rule) => rule.path));
    if (give.length === 0) return result;
    plog($, state, 'info', 'delivered', `${PLUGIN}: main given ${give.length} targeted ${give.length === 1 ? 'rule' : 'rules'} at ${e.source}`, 'classic.SessionStart', { loop: MAIN, source: e.source, rules: give.map((rule) => rule.path) });
    return { ...result, additionalContext: [...(result.additionalContext ?? []), render(give)] };
  }).catch(($, e, next) => {
    // A compacted sub-agent's start: main's state is not its to reset.
    if (e.source === 'compact' && e.agent_id) {
      hookFailed($, state, 'classic.SessionStart', next.error, `compacted agent ${e.agent_id} goes on without its targeted rules`, { kind: next.error.kind, error: next.error.message, agentId: e.agent_id });
      return next(e);
    }
    mainGivesNothing(state);
    hookFailed($, state, 'classic.SessionStart', next.error, `main is given no targeted rule at ${e.source}; every rule stays in the shared context`, { kind: next.error.kind, error: next.error.message });
    return next(e);
  });

  // The shared instruction context, answered once for every loop: each targeted rule leaves it.
  on('prompt.context', async ($, e, next) => {
    const gen = ++state.contextGen;
    if (e.instructionFiles === undefined) {
      report($, state, 'error', 'context-rewritten', `${PLUGIN}: a hook above rewrote the instruction text, so its files are unknown; no rule is targeted, every rule reaches every loop`, 'prompt.context');
      state.dropped = new Set();
      return next(e);
    }
    const files = e.instructionFiles;
    let snapshot: Snapshot;
    try {
      snapshot = await untilAborted(() => snapshotOf($, state, false), next.signal);
    } catch (error) {
      abortOnly(error);
      contextLeftWhole(state);
      return next(e);
    }
    const split = splitShared(files, snapshot.rules, state.mainGiven);
    if (gen !== state.contextGen) return next(e);
    state.engineLoaded = new Set(files.map((file) => file.path));
    state.dropped = split.dropped;
    for (const path of split.importers) report($, state, 'error', 'imports-kept', `${PLUGIN}: ${path} imports files (@path), which ${PLUGIN} cannot hand on; the rule stays in the shared context and reaches every loop`, 'prompt.context', { path });
    if (split.dropped.size > 0) plog($, state, 'debug', 'shared-filtered', `${PLUGIN}: ${split.dropped.size} targeted ${split.dropped.size === 1 ? 'rule leaves' : 'rules leave'} the shared context`, 'prompt.context', { rules: [...split.dropped] });
    return next({ ...e, instructionFiles: split.keep });
  }).catch(($, e, next) => {
    contextLeftWhole(state);
    hookFailed($, state, 'prompt.context', next.error, 'the shared context is left whole; every rule reaches every loop', { kind: next.error.kind, error: next.error.message });
    return next(e);
  });

  // A path-scoped rule reaches each loop on its own, as the files it names are touched: withheld where its visible-to leaves the loop out.
  on('prompt.attachment', { type: 'nested_memory' }, async ($, e, next) => {
    const path = nestedPath(e.text);
    if (path === undefined) report($, state, 'error', 'nested-header-unread', `${PLUGIN}: a nested_memory attachment names no file on its first line; it is delivered whole to its loop`, 'prompt.attachment', { header: e.text.split('\n', 1)[0] });
    let rule: Rule | undefined;
    let loop: string | undefined;
    try {
      rule = path === undefined ? undefined : await ruleAt($, state, path, next.signal);
      if (rule?.filter === undefined) return next(e);
      loop = e.agentId === undefined ? MAIN : await loopOf($, state, e.agentId, `while delivering ${path}`, 'prompt.attachment', next.signal);
    } catch (error) {
      abortOnly(error);
      return next(e);
    }
    if (loop === undefined || admits(rule.filter, loop)) return next(e);
    plog($, state, 'debug', 'withheld', `${PLUGIN}: ${path} withheld from ${loop}`, 'prompt.attachment', { loop, agentId: e.agentId, path });
    return { text: null };
  }).catch(($, e, next) => {
    hookFailed($, state, 'prompt.attachment', next.error, `the ${e.type} attachment of loop ${e.agentId ?? MAIN} is delivered whole`, { kind: next.error.kind, error: next.error.message });
    return next(e);
  });

  // Names the loop the next SessionStart (compact) belongs to; a vetoed or precomputed compaction fires none.
  // Matched on a message: over an empty conversation the hook stays out, as `next(e)` there is refused ("empty messages"), and Claude Code answers as with no plugin.
  on('session.compact', { messages: { role: ['user', 'assistant'] } }, async ($, e, next) => {
    const key = e.agentId ?? MAIN;
    state.compacting.push(key);
    const result = await next(e);
    if (result.messages === undefined || e.trigger === 'precompute') unpair(state, key);
    return result;
  }).catch(async ($, e, next) => {
    const loop = e.agentId ?? MAIN;
    const detail = { kind: next.error.kind, error: next.error.message, agentId: e.agentId };
    if (next.called) {
      // The replay is what the compaction beneath settled to. A rejection is the compaction's own failure (the engine's
      // or a hook's beneath): no start follows, and Claude Code reports it.
      let result: Awaited<ReturnType<typeof next>>;
      try {
        result = await next(e);
      } catch (error) {
        unpair(state, loop);
        plog($, state, 'debug', 'compaction-failed', `${PLUGIN}: the compaction of loop ${loop} failed beneath ${PLUGIN} (${message(error)}); Claude Code reports it, and no start follows to pair`, 'session.compact', { ...detail, error: message(error) });
        throw error;
      }
      // Settled: a throw is this feature's own, past next(e); a timeout is the compaction outrunning the hook's budget,
      // as its code past next(e) never waits. The start a compaction that went ahead fires keeps its pairing.
      // `?.`: the result is what this feature's own code may have failed to read.
      const ahead = result?.messages !== undefined && e.trigger !== 'precompute';
      if (!ahead) unpair(state, loop);
      const after = ahead ? 'its start stays paired' : 'it fires no start to pair';
      if (next.error.kind === 'timeout') plog($, state, 'debug', 'compaction-slow', `${PLUGIN}: the compaction of loop ${loop} outran ${PLUGIN}'s hook budget; it settled, and ${after}`, 'session.compact', detail);
      else hookFailed($, state, 'session.compact', next.error, `the compaction of loop ${loop} settled; ${after}`, detail);
      return result;
    }
    unpair(state, loop);
    hookFailed($, state, 'session.compact', next.error, `the compaction of loop ${loop} goes on untracked`, detail);
    return next(e);
  });

  started.rules = state;
}

/** A sub-agent's targeted rules, at its start: hooks/professor.ts's classic.SubagentStart. */
export async function rulesSubagentStart<E extends { agent_id: string; agent_type: string }, R extends { additionalContext?: string[] }>($: EngineInterface, state: RulesState, e: E, next: ((e: E) => Promise<R>) & { signal: AbortSignal }): Promise<R> {
  return handOn($, state, e.agent_id, e.agent_type, await next(e), 'its start', 'classic.SubagentStart', next.signal);
}

/** The catch of hooks/professor.ts's classic.SubagentStart: the agent starts without its targeted rules. */
export function rulesSubagentStartFailed($: EngineInterface, state: RulesState, e: { agent_id: string; agent_type: string }, failure: HookFailure): void {
  hookFailed($, state, 'classic.SubagentStart', failure, `agent ${e.agent_id} (${e.agent_type}) starts without its targeted rules`, { kind: failure.kind, error: failure.message, agentId: e.agent_id });
}
