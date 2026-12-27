import type { EngineInterface, HookFailure, On } from 'claude-code';
import { abortedRow, untilAborted } from '../src/abort';
import { AgentTypes } from '../src/agent-types';
import { createLimit, inOrder, type Limit, type Rows } from '../src/bounded-calls';
import { VERSION } from '../src/version';
import { levelRow, PLUGIN_LOG_HOLD_ROWS, pluginLogDir, PluginLogQueue, type PluginLogLevel } from '../src/plugin-log';
import { killNames, readSignal, reloadAction, reloadActivityKey, reloadAskDue, reloadAskKey, reloadKillKey, reloadRecordForgotten, RELOAD_ANSWERS, RELOAD_CUT_SHORT, RELOAD_ASK_PREFIX, RELOAD_KILL_PREFIX, RELOAD_KILL_WAITING_LINE, RELOAD_POLL_MS, RELOAD_TOOL, RELOAD_WAITING_LINE, reloadOutgrown, reloadScope, reloadSignalPath, ReloadWatch, signalText, type EngineNeed, type ReloadView } from '../src/reload';
import { agentListFailedText, engineLoopText, failureCause, hookFailureText, missingDefinition, noReloadCommand, registrationRefused, sessionStopped, skillUnnamedText, unresolvedLoopText } from '../src/visibility-failures';
import { readDefinition, SETS, type SetName } from '../src/visibility-frontmatter';
import { filterDeferredTools, filterEntries, filterMcpInstructions } from '../src/visibility-listings';
import { directoryLocation, enabledPlugins, installedRoot, listedRoot, type PluginRef } from '../src/visibility-plugin-roots';
import {
  ancestorDirs,
  buildPolicy,
  decide,
  denyText,
  hasRules,
  isEmpty,
  MAIN,
  mcpServer,
  mergeScopes,
  normalizeServer,
  readScopeFile,
  SCOPE_FILE,
  type Owned,
  type Policy,
  type ScopeFile,
} from '../src/visibility-policy';
import { SpawnCalls } from '../src/visibility-spawns';
import { failureShown, hookFailureEvent, killFound, killPending, killsPending, logIo, message, PLUGIN, show, type DoorsState } from './doors';
import { workerKilled, workerNote, workerRestored } from './worker';

// Tool visibility's adapter, registered from professor.ts: every decision lives in src/visibility-*.ts and the
// plugin-wide src/reload.ts. A failure is logged with its context, and the listing, the call or the spawn goes on as
// it was. Its rows go through its own queue (rows held across a session's start and end, as below) into the plugin's
// log; its screen lines, the queue's own included, through the plugin's one failure screen in doors.ts.

/** The attachments that list what a loop can use. */
// The listings it rewrites, its prompt.attachment matcher: the visible-to rules answer nested_memory, so each keeps its own hook and budget.
const LISTINGS = ['agent_listing_delta', 'skill_listing', 'mcp_instructions_delta', 'deferred_tools_delta'] as const;

/** How deep command subdirectories are read (`a:b:c`). */
const COMMAND_DEPTH = 3;
/** How many directory levels the check of a skipped command directory descends; past it the directory counts as unread. */
const PROBE_DEPTH = 8;

type Logger = { session?: string; warning?: string };
/** `carried`: a row a final step could not write, kept for the next one; its session is unknown. */
type Pending = { level: PluginLogLevel; event: string; msg: string; hook: string; detail?: Record<string, unknown>; at: number; carried?: boolean };
/** `lost` counts rows dropped past the hold before the logger took them; `clockFailing` keeps the clock warning to one row per streak. */
type LogState = { logger?: Promise<Logger>; work: Promise<void>; failing: boolean; clockFailing: boolean; pending: Pending[]; lost: number };
/** One queue for the module's life: rows a failed final flush kept go out with the next session's first write. */
/** `tool`: the reload tool's full name once registered; `watching`: the signal watch runs; `failing` keeps a failing watch to one row per streak. */
/** `waiting`: the reload an idle chat holds for its next message, marked by its signal's or kill's moment; while set, its
 * line is drawn.
 * `submitting`: how many prompts are on their way in, their turn not yet started. `reloading`: a typed /reload-plugins runs.
 * `refusedSaid`: a host mode that takes no tools was said once, for the module's life. `failing` names the streak's kind:
 * a stopped session's refusal does not hide a real failure after it. */
type Reload = { watch: ReloadWatch; tool?: string; watching: boolean; failing: false | 'stopped' | 'absent' | 'failed'; refusedSaid: boolean; waiting?: { mark: number; line: string }; submitting: number; reloading: boolean };
/** `doors`: the plugin's failure screen and log doors, shared with its other features. */
export type VisibilityState = Cache;
type Cache = { policy?: Promise<Policy>; missing: Set<string>; types: AgentTypes; spawns: SpawnCalls; log: LogState; logDrain: Promise<void>; reload: Reload; doors: DoorsState };
type Entry = { name: string; kind: string; isLink?: boolean };
type Read = { name: string; owned: Owned | null };
/** One load's reach into the engine: `limit` bounds its file calls in flight; `emit` takes each row it logs, held and run in input order when a step runs concurrently. */
type Load = { cache: Cache; limit: Limit; emit: (row: () => void) => void };
/** A step of a concurrent join: the load with its own row holder. */
const stepOf = (load: Load, rows: Rows): Load => ({ ...load, emit: (row) => { rows.push(row); } });

const FILE = 'visibility.ts';

// The screen door for error lines and the log's own failing-streak line, never a warning, info or debug row;
// it never interferes with a policy result. Lines of one cause collapse through the plugin's failure screen: a burst
// shows its first line, then one count. `cause`: the key of a line whose cause many lines share (the line by default).
function showOnScreen($: EngineInterface, cache: Cache, text: string, hook: string, cause?: string): void {
  const line = text.startsWith(`${PLUGIN}: `) ? text : `${PLUGIN}: ${text}`;
  failureShown($, cache.doors, cause ?? line, line, hook, FILE);
}

async function loggerOf($: EngineInterface, cache: Cache, state: LogState): Promise<Logger> {
  state.logger ??= (async () => {
    const override = await $.env.get('PLUGIN_LOG_DIR');
    const home = await $.env.get('HOME');
    // One queue for the whole plugin, so its failing streak is said once and one writer serializes every row.
    cache.doors.log.queue ??= new PluginLogQueue(pluginLogDir(override, home, PLUGIN), PLUGIN, VERSION);
    let session: string | undefined;
    let warning: string | undefined;
    try { session = await $.session.id(); } catch (error) {
      warning = `session id unavailable: ${message(error)}; session omitted`;
    }
    return { session, warning };
  })();
  try {
    return await state.logger;
  } catch (error) {
    // A rejected initialization can recover on the next event.
    state.logger = undefined;
    throw error;
  }
}

// Rows wait in state.pending until the logger exists, then in the queue until a write lands: a stalled
// worker rejects the `$` calls here, and a rejected step keeps what it had not yet handed over.
// Only the final step (session end or start) gives up what the logger never took, said once on screen.
async function drainLog($: EngineInterface, cache: Cache, state: LogState, final: boolean): Promise<void> {
  if (state.pending.length === 0 && state.lost === 0 && (!final || state.logger === undefined)) return;
  const logger = await loggerOf($, cache, state);
  const queue = cache.doors.log.queue!;
  let clock: number | undefined;
  let clockError: string | undefined;
  try { clock = await $.clock.now(); } catch (error) { clockError = message(error); }
  const now = clock ?? Date.now();
  if (logger.warning !== undefined) {
    queue.add(levelRow({ plugin: PLUGIN, version: VERSION, level: 'warning', event: 'log-session-unavailable', msg: logger.warning, where: 'hooks/visibility.ts#loggerOf' }, now));
    logger.warning = undefined;
  }
  if (clockError !== undefined && !state.clockFailing) {
    queue.add(levelRow({ plugin: PLUGIN, version: VERSION, level: 'warning', event: 'log-clock-unavailable', msg: `engine clock unavailable: ${clockError}; rows carry local time`, where: 'hooks/visibility.ts#drainLog', session: logger.session }, now));
  }
  state.clockFailing = clockError !== undefined;
  if (state.lost > 0) {
    queue.add(levelRow({ plugin: PLUGIN, version: VERSION, level: 'error', event: 'plugin-log-rows-dropped', msg: `${state.lost} unwritten ${state.lost === 1 ? 'row was' : 'rows were'} dropped past the ${PLUGIN_LOG_HOLD_ROWS}-row hold`, where: 'hooks/visibility.ts#plog', session: logger.session, detail: { rows: state.lost } }, now));
    state.lost = 0;
  }
  for (const item of state.pending.splice(0)) {
    queue.add(levelRow({ plugin: PLUGIN, version: VERSION, level: item.level, event: item.event, msg: item.msg, where: `hooks/visibility.ts#${item.hook}`, session: item.carried ? undefined : logger.session, detail: item.detail }, item.carried ? item.at : clock ?? item.at));
  }
  const result = await queue.flush(logIo($));
  if (result.screen !== undefined) showOnScreen($, cache, result.screen, 'drainLog');
  state.failing = false;
}

// A final step keeps what it could not write for the next one: a replaced state hands it to the live state.
function logStepFailed($: EngineInterface, cache: Cache, state: LogState, error: unknown, final: boolean): void {
  if (final) {
    for (const item of state.pending) item.carried = true;
    const live = cache.log;
    if (live !== state) {
      live.pending.unshift(...state.pending.splice(0));
      const over = Math.max(0, live.pending.length - PLUGIN_LOG_HOLD_ROWS);
      live.pending.splice(0, over);
      live.lost += state.lost + over;
      state.lost = 0;
    }
  }
  if (!state.failing) showOnScreen($, cache, `plugin log metadata: ${message(error)}; rows kept for retry`, 'logStepFailed');
  state.failing = true;
}

// `screen` for an error: a cause collapses its burst under that cause; false keeps the row off screen.
function plog($: EngineInterface, cache: Cache, level: PluginLogLevel, event: string, msg: string, hook: string, detail?: Record<string, unknown>, screen?: string | false): void {
  if (level === 'error' && screen !== false) showOnScreen($, cache, msg, hook, screen);
  const state = cache.log;
  state.pending.push({ level, event, msg, hook, detail, at: Date.now() });
  if (state.pending.length > PLUGIN_LOG_HOLD_ROWS) {
    state.pending.shift();
    state.lost += 1;
  }
  state.work = state.work.then(() => drainLog($, cache, state, false)).catch((error) => logStepFailed($, cache, state, error, false));
}

// The last write of a log state, at session end or when a new session replaces it.
function finishLog($: EngineInterface, cache: Cache, state: LogState): Promise<void> {
  state.work = state.work.then(() => drainLog($, cache, state, true)).catch((error) => logStepFailed($, cache, state, error, true));
  return state.work;
}

function newLog(): LogState {
  return { work: Promise.resolve(), failing: false, clockFailing: false, pending: [], lost: 0 };
}

function claudeDir(dir: string): string {
  return `${dir === '/' ? '' : dir}/.claude`;
}

async function entriesOf($: EngineInterface, load: Load, dir: string): Promise<Entry[]> {
  if (!(await load.limit(() => $.fs.exists(dir)))) return [];
  try {
    return await load.limit(() => $.fs.list(dir));
  } catch (error) {
    load.emit(() => plog($, load.cache, 'error', 'agent-dir-unlisted', `${PLUGIN}: listing ${dir} failed: ${message(error)}; the definitions in it are not read`, 'entriesOf', { error: message(error), path: dir }));
    return [];
  }
}

// A missing definition (removed between its listing and its read, as a deleted worktree's) is skipped with one debug
// row per path; it must not mask a farther valid one. Other unreadable files still stand for their name with no rule.
// `namespace` (`plugin:`) prefixes the name of a plugin's definition, as Claude Code names it.
async function readOwned($: EngineInterface, load: Load, path: string, set: 'agents' | 'skills', fallback: string, byPath: boolean, namespace = ''): Promise<Read | null> {
  let text: string;
  try {
    text = await load.limit(() => $.fs.read(path));
  } catch (error) {
    if (missingDefinition(error)) {
      // Decided when the row's turn comes, so a path met twice in one load is said once, at its first turn.
      load.emit(() => {
        if (load.cache.missing.has(path)) return;
        load.cache.missing.add(path);
        plog($, load.cache, 'debug', 'agent-def-missing', `${PLUGIN}: ${path} is gone since it was listed (${message(error)}); definition is skipped; other definitions are still read`, 'readOwned', { error: message(error), path });
      });
      return null;
    }
    load.emit(() => plog($, load.cache, 'error', 'agent-def-unreadable', `${PLUGIN}: reading ${path} failed: ${message(error)}; ${fallback} has no visibility rule; fix: make the file readable, or remove it`, 'readOwned', { error: message(error), path }));
    return { name: `${namespace}${fallback}`, owned: null };
  }
  const definition = readDefinition(text, fallback);
  const name = `${namespace}${byPath ? fallback : definition.name}`;
  for (const problem of definition.problems) load.emit(() => plog($, load.cache, 'error', 'frontmatter-problem', `${PLUGIN}: ${path}: ${problem}; that block is ignored`, 'readOwned', { error: problem, path }));
  const visibility = definition.visibility;
  if (visibility === null) return { name, owned: null };
  if (set !== 'agents') {
    for (const viewed of SETS) {
      if (visibility.sets[viewed] !== undefined) {
        load.emit(() => plog($, load.cache, 'error', 'frontmatter-problem', `${PLUGIN}: ${path}: visibility.${viewed} applies only in agent files; it is ignored here`, 'readOwned', { path }));
      }
    }
  }
  return { name, owned: { set, name, path, visibility } };
}

// A directory's entries are read together; the definitions come back, and their rows are written, in entry order.
async function readAgents($: EngineInterface, load: Load, dir: string, namespace = ''): Promise<Read[]> {
  const entries = (await entriesOf($, load, dir)).filter((entry) => entry.name.endsWith('.md') && entry.kind !== 'dir');
  const read = await inOrder(entries, load.emit, (entry, rows) => readOwned($, stepOf(load, rows), `${dir}/${entry.name}`, 'agents', entry.name.slice(0, -3), false, namespace));
  return read.filter((definition): definition is Read => definition !== null);
}

// A plugin's skill is named by its directory (`plugin:dir`); a user or project skill by its frontmatter name.
async function readSkills($: EngineInterface, load: Load, dir: string, namespace = ''): Promise<Read[]> {
  const entries = (await entriesOf($, load, dir)).filter((entry) => entry.kind !== 'file');
  const read = await inOrder(entries, load.emit, async (entry, rows) => {
    const path = `${dir}/${entry.name}/SKILL.md`;
    if (!(await load.limit(() => $.fs.exists(path)))) return null;
    return readOwned($, stepOf(load, rows), path, 'skills', entry.name, namespace !== '', namespace);
  });
  return read.filter((definition): definition is Read => definition !== null);
}

// Commands by file, a subdirectory's named `dir:name` as Claude Code lists them.
async function readCommands($: EngineInterface, load: Load, dir: string, prefix: string, depth: number): Promise<Read[]> {
  const entries = await entriesOf($, load, dir);
  const read = await inOrder(entries, load.emit, async (entry, rows): Promise<Read[]> => {
    const step = stepOf(load, rows);
    if (entry.name.endsWith('.md') && entry.kind !== 'dir') {
      const definition = await readOwned($, step, `${dir}/${entry.name}`, 'skills', `${prefix}${entry.name.slice(0, -3)}`, true);
      return definition === null ? [] : [definition];
    }
    if (entry.kind !== 'dir' && entry.isLink !== true) return [];
    if (depth < COMMAND_DEPTH) return readCommands($, step, `${dir}/${entry.name}`, `${prefix}${entry.name}:`, depth + 1);
    await reportSkippedCommands($, step, `${dir}/${entry.name}`);
    return [];
  });
  return read.flat();
}

// Whether a directory past the read depth holds a command file (the `.md` test readCommands applies), looking
// at most PROBE_DEPTH levels down; `error` names why the answer is a guess: a directory that would not list, or
// directories left unlooked at, both count as a loss.
async function holdsCommand($: EngineInterface, limit: Limit, dir: string, left: number): Promise<{ holds: boolean; error?: string }> {
  if (!(await limit(() => $.fs.exists(dir)))) return { holds: false };
  let entries: Entry[];
  try {
    entries = await limit(() => $.fs.list(dir));
  } catch (error) {
    return { holds: true, error: `${dir}: ${message(error)}` };
  }
  if (entries.some((entry) => entry.name.endsWith('.md') && entry.kind !== 'dir')) return { holds: true };
  const subs = entries.filter((entry) => entry.kind === 'dir' || entry.isLink === true);
  if (subs.length > 0 && left === 0) return { holds: true, error: `${dir}: holds directories more than ${PROBE_DEPTH} levels down, not looked at` };
  for (const sub of subs) {
    const found = await holdsCommand($, limit, `${dir}/${sub.name}`, left - 1);
    if (found.holds) return found;
  }
  return { holds: false };
}

/** A command directory past the read depth is an error only when it holds a command file or could not be checked. */
async function reportSkippedCommands($: EngineInterface, load: Load, path: string): Promise<void> {
  const { holds, error } = await holdsCommand($, load.limit, path, PROBE_DEPTH);
  if (holds) load.emit(() => plog($, load.cache, 'error', 'command-dir-skipped', `${PLUGIN}: ${path} is deeper than ${COMMAND_DEPTH} command directories and is not read; a visibility rule in its commands is not enforced`, 'readCommands', { path, depth: COMMAND_DEPTH, ...(error === undefined ? {} : { error }) }));
}

async function readScope($: EngineInterface, load: Load, path: string): Promise<ScopeFile | null> {
  if (!(await load.limit(() => $.fs.exists(path)))) return null;
  let text: string;
  try {
    text = await load.limit(() => $.fs.read(path));
  } catch (error) {
    load.emit(() => plog($, load.cache, 'error', 'scope-unreadable', `${PLUGIN}: reading ${path} failed: ${message(error)}; the file is ignored`, 'readScope', { error: message(error), path }));
    return null;
  }
  const { scope, problems } = readScopeFile(text);
  for (const problem of problems) load.emit(() => plog($, load.cache, 'error', 'scope-problem', `${PLUGIN}: ${path}: ${problem}; ${scope === null ? 'the file is ignored' : 'that block is ignored'}`, 'readScope', { error: problem, path }));
  return scope;
}

// A plugin record that exists but could not be read, parsed or understood: "could not look", never "found nothing".
const UNREADABLE = Symbol('unreadable');

// The one door to the records Claude Code keeps about plugins. Absent file: undefined, silently ("not
// enabled" and "not installed" are answers). A file that exists but cannot be read or parsed is an error
// row with its path and reason, and UNREADABLE, distinct from every absence.
async function pluginRecord($: EngineInterface, cache: Cache, records: Map<string, unknown>, path: string): Promise<unknown> {
  if (records.has(path)) return records.get(path);
  let record: unknown;
  if (await $.fs.exists(path)) {
    try {
      record = JSON.parse(await $.fs.read(path));
    } catch (error) {
      record = UNREADABLE;
      plog($, cache, 'error', 'plugin-record-unreadable', `${PLUGIN}: reading ${path} failed: ${message(error)}; plugin definitions that depend on it are not read`, 'pluginRecord', { error: message(error), path });
    }
  }
  records.set(path, record);
  return record;
}

// Every enabled plugin's root (plugin-agents spec C2): the user config dir's settings.json names the
// enabled `plugin@marketplace` ids; a directory marketplace's root is its install location joined with the
// source its marketplace.json lists, any other root comes from installed_plugins.json, as does a directory
// marketplace's plugin when a record says nothing of it. A record that could not be read gives that key no
// root (its error row says why): for a directory marketplace the installed cache copy is not what Claude Code
// runs. A plugin whose root no record gives is a warning row, never a silent miss.
async function pluginRoots($: EngineInterface, cache: Cache, config: string): Promise<Array<{ plugin: string; root: string }>> {
  const records = new Map<string, unknown>();
  const shapeless = new Set<string>();
  const shaped = async <T>(path: string, read: (record: unknown) => T): Promise<T | undefined | typeof UNREADABLE> => {
    const record = await pluginRecord($, cache, records, path);
    if (record === undefined) return undefined;
    if (record === UNREADABLE || shapeless.has(path)) return UNREADABLE;
    try {
      return read(record);
    } catch (error) {
      shapeless.add(path);
      plog($, cache, 'error', 'plugin-record-unreadable', `${PLUGIN}: ${path} is not a plugin record: ${message(error)}; plugin definitions that depend on it are not read`, 'pluginRoots', { error: message(error), path });
      return UNREADABLE;
    }
  };
  const rootOf = async (ref: PluginRef): Promise<string | undefined | typeof UNREADABLE> => {
    const location = await shaped(`${config}/plugins/known_marketplaces.json`, (known) => directoryLocation(known, ref.marketplace));
    if (location === UNREADABLE) return UNREADABLE;
    if (location !== undefined) {
      const root = await shaped(`${location.replace(/\/+$/, '')}/.claude-plugin/marketplace.json`, (listing) => listedRoot(location, listing, ref.plugin));
      if (root !== undefined) return root;
    }
    return shaped(`${config}/plugins/installed_plugins.json`, (installed) => installedRoot(installed, ref));
  };
  const roots: Array<{ plugin: string; root: string }> = [];
  const enabled = await shaped(`${config}/settings.json`, enabledPlugins);
  for (const ref of enabled === undefined || enabled === UNREADABLE ? [] : enabled) {
    const root = await rootOf(ref);
    if (root === UNREADABLE) continue;
    if (root === undefined) plog($, cache, 'warning', 'plugin-root-unresolved', `${PLUGIN}: plugin ${ref.id} is enabled but no record under ${config}/plugins gives its root; its agents, commands and skills are not read`, 'pluginRoots', { plugin: ref.id, config });
    else roots.push({ plugin: ref.plugin, root });
  }
  return roots;
}

// The user config dir: $CLAUDE_CONFIG_DIR, else ~/.claude; undefined when neither is set.
async function userConfigDir($: EngineInterface, home: string | undefined): Promise<string | undefined> {
  const config = await $.env.get('CLAUDE_CONFIG_DIR');
  return config !== undefined && config !== '' ? config : home !== undefined && home !== '' ? `${home}/.claude` : undefined;
}

// The plugin tier (each enabled plugin's agents, commands and skills as `plugin:name`), the user tier ($CLAUDE_CONFIG_DIR, else ~/.claude), then each project tier
// from below the home directory (else the filesystem root) down to the session
// root: the nearest definition of a name wins, and a nearer scope file's key
// replaces a farther one's.
async function loadPolicy($: EngineInterface, cache: Cache): Promise<Policy> {
  const home = await $.env.get('HOME');
  const tiers: string[] = [];
  const user = await userConfigDir($, home);
  if (user !== undefined) tiers.push(user);
  else plog($, cache, 'error', 'user-tier-skipped', `${PLUGIN}: neither CLAUDE_CONFIG_DIR nor HOME is set; user definitions and scope file are not read`, 'loadPolicy');
  for (const dir of ancestorDirs(await $.session.root(), home)) tiers.push(claudeDir(dir));
  const agents = new Map<string, Owned | null>();
  const skills = new Map<string, Owned | null>();
  const scopes: Array<{ path: string; scope: ScopeFile }> = [];
  const load: Load = { cache, limit: createLimit(), emit: (row) => row() };
  // Every source's directories are read together; their rows and definitions are applied in the order the sources
  // come, plugins first, then tiers, so the nearest definition of a name still wins.
  const sources: Array<{ dir: string; prefix: string; scopeFile: boolean }> = [];
  if (user !== undefined) {
    for (const { plugin, root } of await pluginRoots($, cache, user)) sources.push({ dir: root, prefix: `${plugin}:`, scopeFile: false });
  }
  for (const tier of tiers) sources.push({ dir: tier, prefix: '', scopeFile: true });
  const read = await inOrder(sources, load.emit, async ({ dir, prefix, scopeFile }, rows) => {
    const step = stepOf(load, rows);
    const parts: Array<(part: Load) => Promise<Read[] | ScopeFile | null>> = [
      (part) => readAgents($, part, `${dir}/agents`, prefix),
      (part) => readCommands($, part, `${dir}/commands`, prefix, 0),
      (part) => readSkills($, part, `${dir}/skills`, prefix),
      (part) => (scopeFile ? readScope($, part, `${dir}/${SCOPE_FILE}`) : Promise.resolve(null)),
    ];
    const [agentReads, commandReads, skillReads, scope] = await inOrder(parts, step.emit, (part, partRows) => part(stepOf(load, partRows)));
    return { dir, agentReads: agentReads as Read[], skillReads: [...(commandReads as Read[]), ...(skillReads as Read[])], scope: scope as ScopeFile | null };
  });
  for (const { dir, agentReads, skillReads, scope } of read) {
    for (const { name, owned } of agentReads) agents.set(name, owned);
    for (const { name, owned } of skillReads) skills.set(name, owned);
    if (scope !== null) scopes.push({ path: `${dir}/${SCOPE_FILE}`, scope });
  }
  const owned = [...agents.values(), ...skills.values()].filter((item): item is Owned => item !== null);
  return buildPolicy(owned, mergeScopes(scopes));
}

// What a reload or a new session may have changed is read again at the next use.
function forgetPolicy(cache: Cache): void {
  cache.policy = undefined;
  cache.missing.clear();
}

// Read once until session.start or /reload-plugins; a failed load is retried at the next use. The load is shared:
// a hook waits on it raced against its own signal, so it settles at its abort while the load runs on.
// A hook whose signal already aborted starts no load.
function policyOf($: EngineInterface, cache: Cache, signal: AbortSignal | undefined): Promise<Policy> {
  return untilAborted(() => {
    if (cache.policy === undefined) {
      const load = loadPolicy($, cache);
      cache.policy = load;
      load.catch(() => { if (cache.policy === load) cache.policy = undefined; });
    }
    return cache.policy;
  }, signal);
}

// The loop's name: MAIN for the main chat, else its agent type, found in the
// session's agent list or, for an id no row names, announced by SubagentStart
// or SubagentStop; undefined when neither names the id.
async function loopType($: EngineInterface, cache: Cache, agentId: string | undefined, action: string, signal: AbortSignal | undefined): Promise<string | undefined> {
  if (agentId === undefined) return MAIN;
  const failures: unknown[] = [];
  const type = await untilAborted(() => cache.types.of(agentId, () => $.agent.list(), (error) => failures.push(error)), signal);
  // One row per loop: a list that keeps failing is not repeated at every listing and call.
  if (failures.length > 0 && cache.types.firstMiss(`list-failed:${agentId}`)) plog($, cache, 'error', 'agent-list-failed', agentListFailedText(agentId, action, message(failures[0]), type), 'loopType', { error: message(failures[0]), agentId, ...(type ? { type } : {}) }, failureCause('agent-list-failed', message(failures[0])));
  return type;
}

// A loop with no type is reported once, not at every listing and every call. One no agent list row or
// announcement ever named is the engine's own fork (compaction, memory: the API gives those ids no list row),
// which no rule governs: a debug row. A sub-agent the engine named without a type goes unenforced: an error.
function logUnresolved($: EngineInterface, cache: Cache, agentId: string | undefined, action: string): void {
  const id = String(agentId);
  const named = cache.types.named(id);
  // Latched per outcome: a loop first missed unnamed and named later (a SubagentStop announcement) still raises its error.
  if (!cache.types.firstMiss(named ? `named:${id}` : id)) return;
  if (named) plog($, cache, 'error', 'name-unresolved', unresolvedLoopText(id, action), 'logUnresolved', { agentId, action });
  else plog($, cache, 'debug', 'engine-loop-unchecked', engineLoopText(id, action), 'logUnresolved', { agentId, action });
}

function hider(policy: Policy, set: SetName, loop: string): (name: string) => boolean {
  return (name) => !decide(policy, set, loop, name).allowed;
}

// `signal`: the hook's own; at its abort every wait here ends and the listing is left whole.
async function rewritten($: EngineInterface, cache: Cache, type: string, text: string, agentId: string | undefined, signal: AbortSignal | undefined): Promise<string | null> {
  try {
    const policy = await policyOf($, cache, signal);
    if (isEmpty(policy)) return text;
    const loop = await loopType($, cache, agentId, `rewriting ${type}`, signal);
    if (loop === undefined) {
      logUnresolved($, cache, agentId, `rewriting ${type}`);
      return text;
    }
    if (type === 'agent_listing_delta') return hasRules(policy, 'agents') ? filterEntries(text, hider(policy, 'agents', loop), 'agents') : text;
    if (type === 'skill_listing') return hasRules(policy, 'skills') ? filterEntries(text, hider(policy, 'skills', loop), 'skills') : text;
    if (type === 'deferred_tools_delta') {
      if (!hasRules(policy, 'mcp') && !hasRules(policy, 'tools')) return text;
      const mcp = hider(policy, 'mcp', loop);
      const tools = hider(policy, 'tools', loop);
      return filterDeferredTools(text, (tool) => (mcpServer(tool) === undefined ? tools(tool) : mcp(tool)));
    }
    if (!hasRules(policy, 'mcp')) return text;
    const names = (await untilAborted(() => $.tool.list(), signal)).map((tool) => tool.name);
    const mcp = hider(policy, 'mcp', loop);
    return filterMcpInstructions(text, (heading) => {
      const server = normalizeServer(heading);
      const own = names.filter((name) => name.startsWith(`mcp__${server}__`));
      return own.length > 0 && own.every(mcp);
    });
  } catch (error) {
    const aborted = abortedRow(error, `rewriting ${type}`, agentId ?? MAIN);
    if (aborted !== undefined) {
      plog($, cache, aborted.level, aborted.event, aborted.msg, 'rewritten', { agentId });
      return text;
    }
    plog($, cache, 'error', 'rewrite-failed', `${PLUGIN}: rewriting the ${type} of loop ${agentId ?? MAIN} failed: ${message(error)}; it is left whole`, 'rewritten', { error: message(error) }, failureCause('rewrite-failed', message(error)));
    return text;
  }
}

// `signal`: the hook's own; at its abort every wait here ends and the call goes through, never denied.
async function checkCall($: EngineInterface, cache: Cache, targets: ReadonlyArray<[SetName, string]>, agentId: string | undefined, signal: AbortSignal | undefined): Promise<string | undefined> {
  const what = targets.map(([, item]) => item).join(' / ');
  try {
    const policy = await policyOf($, cache, signal);
    const relevant = targets.filter(([set]) => hasRules(policy, set));
    if (relevant.length === 0) return undefined;
    const loop = await loopType($, cache, agentId, `checking ${what}`, signal);
    if (loop === undefined) {
      logUnresolved($, cache, agentId, `checking ${what}`);
      return undefined;
    }
    for (const [set, item] of relevant) {
      const verdict = decide(policy, set, loop, item);
      if (!verdict.allowed) return denyText(set, item, loop, verdict);
    }
    return undefined;
  } catch (error) {
    const aborted = abortedRow(error, `checking ${what}`, agentId ?? MAIN);
    if (aborted !== undefined) {
      plog($, cache, aborted.level, aborted.event, aborted.msg, 'checkCall', { agentId });
      return undefined;
    }
    plog($, cache, 'error', 'check-failed', `${PLUGIN}: checking ${what} from loop ${agentId ?? MAIN} failed: ${message(error)}; it goes through`, 'checkCall', { error: message(error) }, failureCause('check-failed', message(error)));
    return undefined;
  }
}

/** What a tool call invokes: the tool itself, and for the Skill tool the skill or command it names. */
function callTargets(tool: string, skill: unknown): Array<[SetName, string]> {
  const targets: Array<[SetName, string]> = [[mcpServer(tool) === undefined ? 'tools' : 'mcp', tool]];
  if (tool === 'Skill' && typeof skill === 'string' && skill.trim() !== '') targets.push(['skills', skill.trim().replace(/^\//, '')]);
  return targets;
}

// Registered at every session.start: a reload that changed this module starts it afresh.
async function registerReloadTool($: EngineInterface, cache: Cache): Promise<void> {
  try {
    cache.reload.tool = (await $.tool.register(RELOAD_TOOL)).tool;
  } catch (error) {
    if (registrationRefused(error)) {
      if (!cache.reload.refusedSaid) plog($, cache, 'debug', 'reload-tool-unregistered', `${PLUGIN}: the ${RELOAD_TOOL.name} tool is not registered: ${message(error)}; this host mode takes no tools`, 'registerReloadTool', { error: message(error) });
      cache.reload.refusedSaid = true;
      return;
    }
    plog($, cache, 'error', 'reload-tool-unregistered', `${PLUGIN}: registering the ${RELOAD_TOOL.name} tool failed: ${message(error)}; this chat cannot ask for a reload, and still answers a signal`, 'registerReloadTool', { error: message(error) });
  }
}

async function reloadSignalFile($: EngineInterface): Promise<string | undefined> {
  return reloadSignalPath(await $.env.get('HOME'), PLUGIN);
}

// The signal moves into place whole: a chat reading it mid-write would see half a file.
async function sendReloadSignal($: EngineInterface): Promise<void> {
  const path = await reloadSignalFile($);
  if (path === undefined) throw new Error('HOME is not set, so the reload signal has no file');
  let session: string | undefined;
  try { session = await $.session.id(); } catch {
    // The signal goes out unsigned.
  }
  const at = Date.now();
  const draft = `${path}.${at}.tmp`;
  await $.fs.write(draft, signalText(at, session));
  const moved = await $.process.run(['mv', '-f', draft, path], { timeoutMs: 5000 });
  if (moved.exitCode !== 0) throw new Error(`moving the reload signal into place failed: ${moved.stderr.trim() || `mv exit ${moved.exitCode}`}`);
}

// The tool's whole answer. The reload itself is never run from here: Claude Code refuses a command run
// from a tool.call hook, which would wait on the turn the hook is holding. The watch runs it.
async function answerReload($: EngineInterface, cache: Cache, input: unknown): Promise<{ result: string }> {
  const scope = reloadScope(input);
  if (typeof scope !== 'string') return { result: `Nothing reloaded: ${scope.problem}` };
  if (scope === 'self') {
    if (!cache.reload.watching) return { result: "Nothing reloaded: this chat's reload watch is not running; type /reload-plugins" };
    cache.reload.watch.askSelf();
  } else {
    try {
      await sendReloadSignal($);
    } catch (error) {
      plog($, cache, 'error', 'reload-signal-failed', `${PLUGIN}: sending the reload signal failed: ${message(error)}; no chat reloads`, 'answerReload', { error: message(error) });
      return { result: `Nothing reloaded: ${message(error)}` };
    }
  }
  plog($, cache, 'info', 'reload-asked', `${PLUGIN}: a plugin reload of ${scope === 'all' ? 'every open chat' : 'this chat'} was asked for`, 'answerReload', { scope });
  return { result: RELOAD_ANSWERS[scope] };
}

// A turn running counts as activity; a session that cannot say is taken as not working, its last activity deciding.
async function chatBusy($: EngineInterface): Promise<boolean> {
  try { return (await $.session.info()).state?.status === 'busy'; } catch { return false; }
}

// The band is drawn again only when the line appears, changes or goes, never at each look.
function setWaiting($: EngineInterface, cache: Cache, waiting: Reload['waiting']): void {
  const drawn = cache.reload.waiting?.line;
  cache.reload.waiting = waiting;
  if (drawn !== waiting?.line) $.ui.invalidate('ui.render');
}

// Records the reload about to run, or just run, for each pending culprit, adding each to `kept`. Recorded again after
// the run: the bound counts from the reload, not from before the wait for the turn's end.
async function keepKills($: EngineInterface, cache: Cache, kept: Set<string>): Promise<void> {
  for (const culprit of killsPending(cache.doors)) {
    for (const name of killNames(culprit)) await $.store.set(reloadKillKey(await $.session.id(), name), Date.now());
    kept.add(culprit);
  }
}

// A reload ran or was given up: the next report of a culprit it answered is a new kill. `ran`: the culprits that reload
// was made for, so one killed after it stays due; none given, every one.
async function answerKills($: EngineInterface, cache: Cache, ran?: Set<string>): Promise<void> {
  const answered: string[] = [];
  for (const [culprit, answer] of cache.doors.kills.answers) {
    if (ran !== undefined && !ran.has(culprit) && answer.pending) continue;
    cache.doors.kills.answers.delete(culprit);
    answered.push(culprit);
  }
  if (killsPending(cache.doors).length === 0) cache.reload.watch.answerKill();
  try {
    for (const culprit of answered) await $.store.delete(reloadAskKey(await $.session.id(), culprit));
  } catch (error) {
    plog($, cache, 'debug', 'reload-ask-undropped', `${PLUGIN}: an answered reload ask was not dropped from the store: ${message(error)}`, 'answerKills', { error: message(error) });
  }
}

// The asks a replaced hooks worker left unanswered, taken up again.
async function restoreAsks($: EngineInterface, cache: Cache, session: string): Promise<void> {
  try {
    const own = reloadAskKey(session, '');
    for (const key of await $.store.keys()) {
      if (!key.startsWith(own)) continue;
      const culprit = key.slice(own.length);
      if (!reloadAskDue(await $.store.get(key), await $.store.get(reloadKillKey(session, killNames(culprit)[0]!)))) continue;
      killPending(cache.doors, culprit);
      cache.reload.watch.askKill(Date.now());
    }
  } catch (error) {
    plog($, cache, 'debug', 'reload-ask-unread', `${PLUGIN}: whether a reload was still asked for could not be read from the store: ${message(error)}`, 'restoreAsks', { error: message(error) });
  }
}

// Whether a due reload would load plugin code this chat's Claude Code build cannot: the build against each enabled plugin's
// manifest minimum. Said once on screen and in a warning row; a build or manifest that cannot be read is a debug row, and the
// reload goes on (cannot tell is not too old).
async function reloadOutgrownChat($: EngineInterface, cache: Cache): Promise<boolean> {
  try {
    const version = await $.session.version();
    const build = version.base ?? version.version;
    const home = await $.env.get('HOME');
    const user = await userConfigDir($, home);
    const needs: EngineNeed[] = [];
    if (user === undefined) plog($, cache, 'debug', 'reload-manifest-unread', `${PLUGIN}: neither CLAUDE_CONFIG_DIR nor HOME is set; no plugin is checked against this build`, 'reloadOutgrownChat');
    for (const { plugin, root } of user === undefined ? [] : await pluginRoots($, cache, user)) {
      const path = `${root}/.claude-plugin/plugin.json`;
      try {
        const manifest = JSON.parse(await $.fs.read(path)) as { version?: unknown; engines?: Record<string, unknown> };
        const range = manifest.engines?.['claude-code'];
        if (typeof range === 'string') needs.push({ plugin, version: typeof manifest.version === 'string' ? manifest.version : '', range });
      } catch (error) {
        plog($, cache, 'debug', 'reload-manifest-unread', `${PLUGIN}: reading ${path} failed: ${message(error)}; plugin ${plugin} is not checked against this build`, 'reloadOutgrownChat', { error: message(error), path });
      }
    }
    const outgrown = reloadOutgrown(build, needs);
    if (outgrown.length === 0) return false;
    const list = outgrown.map((need) => `${need.plugin}${need.version === '' ? '' : ` ${need.version}`} needs ${need.range}`).join(', ');
    const line = `not reloaded — this chat runs Claude Code ${build} and ${list}; it keeps the plugins it has loaded. Restart this chat to load them.`;
    plog($, cache, 'warning', 'reload-outgrown', `${PLUGIN}: ${line}`, 'reloadOutgrownChat', { build, plugins: outgrown });
    showOnScreen($, cache, line, 'reloadOutgrownChat', 'reload-outgrown');
    return true;
  } catch (error) {
    plog($, cache, 'debug', 'reload-build-unread', `${PLUGIN}: reading the Claude Code build failed: ${message(error)}; the reload goes on`, 'reloadOutgrownChat', { error: message(error) });
    return false;
  }
}

// The session's last activity, kept in the store so a plugin reload and a restart keep it.
async function noteActivity($: EngineInterface, cache: Cache): Promise<void> {
  const at = Date.now();
  cache.reload.watch.touch(at);
  try {
    await $.store.set(reloadActivityKey(await $.session.id()), at);
  } catch (error) {
    plog($, cache, 'debug', 'reload-activity-unkept', `${PLUGIN}: this chat's last activity was not kept in the store: ${message(error)}`, 'noteActivity', { error: message(error) });
  }
}

// A chat with no record gets its first-seen time written once (ifVersion 0: a racing hook's write wins, never
// overwritten); a plugin load never moves the record afterwards.
async function restoreActivity($: EngineInterface, cache: Cache): Promise<void> {
  const session = await $.session.id().catch(() => undefined);
  try {
    if (session === undefined) throw new Error('the session id is unreadable');
    const key = reloadActivityKey(session);
    const stored = await $.store.get(key);
    cache.reload.watch.restore(stored);
    if (typeof stored !== 'number' || !Number.isFinite(stored)) {
      const at = Date.now();
      cache.reload.watch.touch(at);
      await $.store.set(key, at, { ifVersion: 0 });
    }
  } catch (error) {
    plog($, cache, 'debug', 'reload-activity-unread', `${PLUGIN}: this chat's last activity could not be read from the store: ${message(error)}; its plugin load time counts`, 'restoreActivity', { error: message(error) });
  }
  if (session === undefined) return;
  await restoreAsks($, cache, session);
  await forgetActivity($, cache, session);
}

// Once per session.start: other chats' records 30 days old or older go; this session's own never.
async function forgetActivity($: EngineInterface, cache: Cache, session: string): Promise<void> {
  try {
    const own = reloadActivityKey(session);
    const now = Date.now();
    for (const key of await $.store.keys()) {
      if (key === own || ![reloadActivityKey(''), RELOAD_KILL_PREFIX, RELOAD_ASK_PREFIX].some((prefix) => key.startsWith(prefix))) continue;
      if (reloadRecordForgotten(await $.store.get(key), now)) await $.store.delete(key);
    }
  } catch (error) {
    plog($, cache, 'debug', 'reload-activity-unpruned', `${PLUGIN}: old activity records were not dropped from the store: ${message(error)}`, 'forgetActivity', { error: message(error) });
  }
}

// One look at the signal file. Claude Code queues the command and runs it once the chat is idle, so a working
// turn is never interrupted; the wait for it is this watch's own. A due signal is taken before the command
// runs: one that fails is reported, never retried every period; one a stopped session refuses stays due, so it runs
// once the chat has input again.
async function reloadTick($: EngineInterface, cache: Cache): Promise<void> {
  const path = await reloadSignalFile($);
  const signal = path !== undefined && (await $.fs.exists(path)) ? readSignal(await $.fs.read(path)) : undefined;
  const at = signal !== undefined && 'at' in signal ? signal.at : undefined;
  const killedAt = cache.reload.watch.killedAt;
  const cause = cache.reload.watch.take(at);
  const busy = cause !== undefined && (await chatBusy($));
  const action = cause === undefined ? undefined : reloadAction(cause, busy, cache.reload.watch.isIdle(Date.now()), cache.reload.watch.isOffFoot());
  const mark = cause === 'kill' ? killedAt : at;
  // A reload already waiting was checked and logged when the wait began.
  const line = cause === 'kill' ? RELOAD_KILL_WAITING_LINE : RELOAD_WAITING_LINE;
  const stillWaiting = action === 'wait' && mark === cache.reload.waiting?.mark && line === cache.reload.waiting?.line;
  const culprits = cause === 'kill' ? killsPending(cache.doors) : [];
  if (await workerRestored($, culprits)) {
    // The reload that ran when the kill came brought the plugin back: a second one would be one too many.
    await answerKills($, cache, new Set(culprits));
    setWaiting($, cache, undefined);
  } else if (cause !== undefined && action !== 'hold' && !stillWaiting && (await reloadOutgrownChat($, cache))) {
    // The signal counts as taken: no retry every tick.
    await answerKills($, cache);
    setWaiting($, cache, undefined);
  } else if (action === 'wait') {
    if (cache.reload.watch.giveBack() && !stillWaiting) {
      const killed = cause === 'kill';
      plog($, cache, 'debug', 'reload-held', `${PLUGIN}: this chat is idle, so the reload ${killed ? 'after the ended hooks worker' : 'signal'} waits for its next message`, 'reloadTick', killed ? { culprits: killsPending(cache.doors) } : { signal });
      setWaiting($, cache, { mark: mark!, line });
    }
  } else if (action === 'hold' || (cause !== undefined && cache.reload.submitting > 0)) {
    // A prompt on its way in does not read as busy yet: a reload now would run before its turn, not after it.
    // Read here, with no await before the command runs: the reads above leave room for a submit.
    cache.reload.watch.giveBack();
  } else if (cause !== undefined) {
    let text: string | undefined;
    let due = false;
    let ran: Set<string> | undefined;
    const kept = new Set<string>();
    try {
      await keepKills($, cache, kept);
      // Not in a working chat: the command waits for its turn's end, and a kill in that wait must not pass for the reload.
      // Asked again here: a turn can start or end during the reads above.
      if (!(await chatBusy($))) await workerNote($, cache.doors, () => true);
      // A prompt submitted while the record was written: its turn comes first.
      if (cache.reload.submitting > 0) {
        due = true;
        cache.reload.watch.giveBack();
        return;
      }
      // Claude Code hands a plugin no `command.run` hook for its own command, so the hook below never sees this reload.
      ({ text } = await $.command.run({ command: 'reload-plugins' }));
      // A plugin killed while the command waited for the turn's end came back with it.
      await keepKills($, cache, kept).catch((error) => plog($, cache, 'warning', 'reload-kill-unkept', `${PLUGIN}: the reload ran, but its record was not written: ${message(error)}; a kill soon after it may not be bounded`, 'reloadTick', { error: message(error) }));
      ran = kept;
    } catch (error) {
      if (sessionStopped(error)) {
        due = true;
        cache.reload.watch.giveBack();
      }
      throw error;
    } finally {
      await workerNote($, cache.doors, () => cache.reload.reloading);
      if (!due) await answerKills($, cache, ran);
      forgetPolicy(cache);
    }
    setWaiting($, cache, undefined);
    const why = cause === 'signal' ? 'the reload signal' : cause === 'self' ? 'its own ask' : `the hooks worker ended over ${[...kept].join(', ')}`;
    plog($, cache, 'info', 'plugins-reloaded', `${PLUGIN}: reloaded this chat's plugins on ${why}: ${text ?? 'no output'}`, 'reloadTick', { cause, ...(cause === 'signal' ? { signal } : {}), ...(kept.size > 0 ? { culprits: [...kept] } : {}) });
  }
  if (signal !== undefined && 'problem' in signal) throw new Error(`${path} is not a reload signal: ${signal.problem}`);
}

// Runs for the module's life, detached from every hook. A reload that changes this module cancels the wait
// with the old environment, and the new module's session.start starts its own watch.
async function watchReloads($: EngineInterface, cache: Cache): Promise<void> {
  for (;;) {
    try {
      await $.clock.sleep(RELOAD_POLL_MS);
    } catch (error) {
      cache.reload.watching = false;
      plog($, cache, 'debug', 'reload-watch-ended', `${PLUGIN}: the reload watch ended: ${message(error)}`, 'watchReloads', { error: message(error) });
      return;
    }
    try {
      await workerNote($, cache.doors, () => cache.reload.reloading);
      await reloadTick($, cache);
      cache.reload.failing = false;
    } catch (error) {
      const failing = sessionStopped(error) ? 'stopped' : noReloadCommand(error) ? 'absent' : 'failed';
      if (failing === 'absent') {
        if (cache.reload.failing !== failing) plog($, cache, 'info', 'reload-unavailable', `${PLUGIN}: this session offers no /reload-plugins, so nothing is reloaded: ${message(error)}`, 'watchReloads', { error: message(error) });
      } else if (cache.reload.failing !== failing) plog($, cache, failing === 'stopped' ? 'debug' : 'error', 'reload-failed', `${PLUGIN}: the reload watch failed: ${message(error)}; this chat keeps the plugins it has loaded`, 'watchReloads', { error: message(error) });
      cache.reload.failing = failing;
    }
  }
}

// A failed hook's row: an error row for each failure, and on screen what the plugin's failure screen says for its
// cause: one line and one count per cause, a runaway that ended the shared worker said once per culprit (another
// plugin's as a warning row).
function hookFailed($: EngineInterface, cache: Cache, hook: string, failure: HookFailure, context: string): void {
  const line = `${PLUGIN}: ${hookFailureText(hook, failure, context)}`;
  plog($, cache, 'error', hookFailureEvent(failure), line, hook, { kind: failure.kind, error: failure.message }, false);
  failureShown($, cache.doors, failure, line, hook, FILE);
}

/** Registers tool visibility's hooks on the plugin's `on`, its screen lines through `doors`; sets `started.visibility`, its
 * state for the hooks the engine takes once per plugin (session.start, session.end, classic.SubagentStart, classic.SubagentStop), which
 * hooks/professor.ts registers and runs visibilityStart, visibilityEnd and visibilityLearn from. */
export function registerVisibility(on: On, doors: DoorsState, started: { visibility?: VisibilityState }): void {
  const cache: Cache = { missing: new Set(), types: new AgentTypes(), spawns: new SpawnCalls(), log: newLog(), logDrain: Promise.resolve(), reload: { watch: new ReloadWatch(Date.now()), watching: false, failing: false, refusedSaid: false, submitting: 0, reloading: false }, doors };

  // This plugin's own row of the band (the matcher names no `plugin`, so other plugins' rows never come here): records the
  // view on screen, which a scroll flip or a view switch asks again, for the reload watch to hold by, and draws the
  // waiting line on the main view.
  on('ui.render', { component: 'AbovePrompt' }, async ($, e, next) => {
    cache.reload.watch.seen(e.props.view);
    const agentId = (e.props.view as ReloadView | undefined)?.agentId;
    if (cache.reload.waiting === undefined || e.props.hasSurvey || (agentId !== undefined && agentId !== '')) return next(e);
    const { Text } = $.ui.resolve(e) as any;
    return Text({ children: cache.reload.waiting.line });
  });

  // Unchanged modules get no session.start on reload. Invalidate after core finishes,
  // even if it fails: a partial reload may already have changed the definitions.
  on('command.run', { command: 'reload-plugins' }, async ($, e, next) => {
    // Every reload answers the signals sent before it, whoever asked for it.
    cache.reload.watch.loaded(Date.now());
    await answerKills($, cache);
    cache.reload.reloading = true;
    await workerNote($, cache.doors, () => true);
    try {
      return await next(e);
    } finally {
      cache.reload.reloading = false;
      await workerNote($, cache.doors);
      setWaiting($, cache, undefined);
      forgetPolicy(cache);
    }
  });

  // A new conversation in this process drops the values kept for the last one, the note with them: written again at its
  // start, not at the watch's next look. Before the watch runs, session.start has yet to read the note a worker left.
  on('classic.SessionStart', { source: ['clear', 'resume', 'fork'] }, async ($, e, next) => {
    if (cache.reload.watching) await workerNote($, cache.doors, () => cache.reload.reloading);
    return next(e);
  });

  // The chat's activity: a prompt submitted and a turn ended, whatever answers them.
  // `next` answers once the prompt's turn started, or it was queued behind the running one, or it was dropped.
  on('prompt.submit', async ($, e, next) => {
    cache.reload.submitting += 1;
    try {
      await noteActivity($, cache);
      return await next(e);
    } finally {
      cache.reload.submitting -= 1;
    }
  });
  on('turn.complete', async ($, e, next) => {
    await noteActivity($, cache);
    return next(e);
  });

  on('prompt.attachment', { type: LISTINGS }, async ($, e, next) => {
    const result = await next(e);
    if (result.text === null) return result;
    const text = await rewritten($, cache, e.type, result.text, e.agentId, next.signal);
    return text === result.text ? result : { ...result, text };
  }).catch(($, e, next) => {
    hookFailed($, cache, 'prompt.attachment', next.error, `listing ${e.type}, loop ${e.agentId ?? MAIN}`);
    return next(e);
  });

  // A hook that throws or overruns its budget lets the spawn through.
  // Only a fresh spawn is gated: a resume runs under the loop resuming it, not its parent (see src/spawns.ts).
  on('agent.spawn', async ($, e, next) => {
    if (e.workflow === undefined && !cache.spawns.claim(e.tool_use_id)) return next(e);
    const deny = await checkCall($, cache, [['agents', e.subagentType]], e.parentAgentId, next.signal);
    if (deny !== undefined) plog($, cache, 'info', 'denied', deny, 'agent.spawn');
    return deny === undefined ? next(e) : { deny };
  }).catch(($, e, next) => {
    hookFailed($, cache, 'agent.spawn', next.error, `agent ${e.subagentType}, loop ${e.parentAgentId ?? MAIN}`);
    return next(e);
  });

  // A hook that throws or overruns its budget lets the call through.
  on('tool.call', async ($, e, next) => {
    if (e.tool === 'Agent') cache.spawns.note(e.tool_use_id);
    const skill = (e as { skill?: unknown }).skill;
    const targets = callTargets(e.tool, skill);
    if (e.tool === 'Skill' && targets.length === 1) plog($, cache, 'warning', 'skill-unnamed', skillUnnamedText(skill, e.agentId ?? MAIN), 'tool.call', { agentId: e.agentId });
    const deny = await checkCall($, cache, targets, e.agentId, next.signal);
    if (deny !== undefined) plog($, cache, 'info', 'denied', deny, 'tool.call');
    if (deny !== undefined) return { deny };
    if (e.tool !== cache.reload.tool) return next(e);
    // An aborted check starts no new work: the reload's signal write could outlive the abort's grace.
    return next.signal?.aborted ? { result: RELOAD_CUT_SHORT } : answerReload($, cache, (e as { scope?: unknown }).scope);
  }).catch(($, e, next) => {
    hookFailed($, cache, 'tool.call', next.error, `tool ${e.tool}, loop ${e.agentId ?? MAIN}`);
    return next(e);
  });

  started.visibility = cache;
  // A watch not yet started (a fresh worker's hooks can fail before its session.start) takes the ask once it runs.
  doors.kills.ask = () => cache.reload.watch.askKill(Date.now());
}

/** session.start: the policy and the missing-path suppression read again at the next use, the reload tool and watch started
 * once; a kill of the hooks worker before this one, which no hook in flight reported, is answered as one a hook reports. */
export async function visibilityStart($: EngineInterface, cache: VisibilityState): Promise<void> {
  forgetPolicy(cache);
  cache.logDrain = Promise.all([cache.logDrain, finishLog($, cache, cache.log)]).then(() => {});
  cache.log = newLog();
  await registerReloadTool($, cache);
  await restoreActivity($, cache);
  const culprit = await workerKilled($, cache.doors);
  if (culprit !== undefined) killFound($, cache.doors, culprit, 'session.start', FILE);
  if (!cache.reload.watching) {
    cache.reload.watching = true;
    void watchReloads($, cache);
  }
}

/** session.end: the log's last write, raced by the caller against the hook's signal. */
export function visibilityEnd($: EngineInterface, cache: VisibilityState): Promise<unknown> {
  return Promise.all([cache.logDrain, finishLog($, cache, cache.log)]);
}

/** A sub-agent's start or stop names its type; a workflow's agents are never in $.agent.list(), so this is their only source. */
export function visibilityLearn(cache: VisibilityState, agentId: string, agentType: string): void {
  cache.types.learn(agentId, agentType);
}

/** A classic.SubagentStop that failed while tool visibility learned the agent's type: an error row and its screen line. */
export function visibilityLearnFailed($: EngineInterface, cache: VisibilityState, agentId: string, agentType: string, failure: HookFailure): void {
  hookFailed($, cache, 'classic.SubagentStop', failure, `agent ${agentId}, type ${agentType}`);
}

/** A session.start of tool visibility that threw: an error row and its screen line, the session going on. */
export function visibilityStartFailed($: EngineInterface, cache: VisibilityState, error: unknown): void {
  hookFailed($, cache, 'session.start', { kind: 'throw', message: message(error) } as HookFailure, 'the reload tool and watch');
}
