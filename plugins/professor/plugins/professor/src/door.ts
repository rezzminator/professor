// pfm's door for the agent rows: the one command that answers, for every row
// of the list at once, the facts the engine's AgentRow props do not carry, and
// the look the status line draws them in: its colours, the context gauge's
// cells, the pulse's scale and where an amount changes colour. This file
// builds the command, refuses an answer of another contract with what to do
// and one of another shape by the field that is wrong, and holds what was last
// learnt between calls, and names how a call that threw ended. The chat menu's
// calls go through the same program lookup and checks: `pfm ls --menu` under its
// own contract, and the switch, new, hide and restore actions.

import { runAborted } from './plugin-log';
import { cells, clean } from './text';

/**
 * The number of the answer's shape this file reads, pfm's `AgentsContract`: an answer under another one is refused
 * before any other field is read, with what to do, since a chat keeps the plugin it loaded while pfm is replaced
 * under it. Raised with pfm's on every change a reader of the answer sees.
 */
export const DOOR_CONTRACT = 1;
/** The cause of an answer under an older contract, or none: pfm predates this plugin. */
export const DOOR_PFM_OLDER = 'older than this plugin — run /pfm:update';
/** The cause of an answer under a newer contract: pfm changed after this chat loaded the plugin. */
export const DOOR_PFM_NEWER = 'changed since this chat loaded the plugin — type /reload-plugins';
/** The fewest milliseconds between two calls: one per refresh for all rows, never one per row. */
export const DOOR_EVERY_MS = 4_000;
/** How long one call may take before it counts as failed. */
export const DOOR_TIMEOUT_MS = 8_000;

export type DoorSpend = {
  usd: number; usdKnown: boolean; in: number; out: number; tools: number;
  advisorUsd: number; advisorUnpriced: number; floor: boolean; ledger: boolean; apiEquivalent: boolean;
};
export type DoorNested = { total: number; working: number; unknown: number; error?: string };
/** `label`: the model's name as the main status line writes it beside `glyph`, `Opus 5.5`. */
export type DoorText = { glyph: string; label: string; effortBar: string; context: string; in: string; out: string; usd: string };
/** What names an agent's model on its row: pfm's glyph and label, as `DoorText` carries them. */
export type DoorModel = { glyph: string; label: string };
/** One agent the door asks pfm for: its id, and the model the engine names it by, `''` when the engine names none. */
export type DoorAsk = { id: string; model: string };
/**
 * One agent's facts as pfm read them; with `error`, its counts, cache and activity are unknown, never zero.
 * `absent`: pfm found no transcript of it on disk (it has written none yet, or none any more).
 */
export type DoorFacts = {
  id: string; model: string; effort: string;
  tools: number; toolErrors: number; compactions: number;
  cacheHit: number; cacheLifetime: boolean;
  context: number; contextWindow: number; lastActivity: number;
  nested: DoorNested; spend: DoorSpend | null; text: DoorText; error?: string; absent?: true;
};
/** The context gauge: the cell of the window's used part, the cell of its free part, and its width in cells. */
export type DoorGauge = { on: string; off: string; cells: number };
/**
 * The pulse's scale: the cell per growth level, none to most; the cell of a step that shed `dropFrom` tokens or more;
 * the fewest tokens a step must add to reach each level above the first; a main-line cell's wall time; its width in cells.
 */
export type DoorPulse = { glyphs: readonly string[]; drop: string; steps: readonly number[]; dropFrom: number; stepMs: number; cells: number };
/**
 * One form of the context block the main status line and the rows open with: the gauge and the share always, the pulse,
 * the newest step's growth figure and the tokens over the window when set; drawn from `from` terminal cells (the hook's
 * COLUMNS) up to the next fuller form's.
 */
export type DoorContextForm = { from: number; pulse: boolean; growth: boolean; window: boolean };
/** Where an amount turns to the warning colour, and to the bad one, each inclusive. */
export type DoorTone = { warn: number; bad: number };
/** Where a share that is better high turns from bad to the warning colour, and to good, each inclusive. */
export type DoorHitTone = { warn: number; good: number };
/**
 * The status line's look: its SGR sequence per meaning and per effort level for its bar, the context gauge, the
 * pulse's scale, the context block's width table, and the tones of a dollar amount, of a share of the context window and of a cache-hit share.
 */
export type DoorLook = {
  palette: Record<string, string>; effortColors: Record<string, string>; gauge: DoorGauge; pulse: DoorPulse;
  /** The context block's forms, fullest first; the first one a width holds is drawn. */
  context: readonly DoorContextForm[];
  tones: { usd: DoorTone; share: DoorTone; cacheHit: DoorHitTone };
};
export type DoorAnswer = { at: number; agents: DoorFacts[]; look: DoorLook };
export type DoorResult = { exitCode: number; stdout: string; stderr: string };

/** Where `pfm install` links pfm under HOME (pfm/internal/installer): a hook's PATH can lack that folder. */
export const DOOR_PFM_HOME_PATH = '.local/bin/pfm';

/** The programs a door call tries, in order: pfm by PATH, then where `pfm install` links it, when HOME is known. */
export function doorPrograms(home: string | undefined): string[] {
  return home ? ['pfm', `${home.replace(/\/+$/, '')}/${DOOR_PFM_HOME_PATH}`] : ['pfm'];
}

/**
 * How a door call that threw ended, from the engine's words `said`, the plugin's name already cut, having tried
 * `programs`: `missing` none of them exists; `slow` it ran past `timeoutMs`, as on a stalled host; `dropped` the
 * engine abandoned it with its hook dispatch, which failed at nothing; `failed` any other cause, said as it came.
 */
export function doorThrown(said: string, programs: readonly string[], timeoutMs = DOOR_TIMEOUT_MS): { kind: 'missing' | 'slow' | 'dropped' | 'failed'; cause: string } {
  // Claude Code words a command that cannot start `<plugin>: $.process.run(pfm) failed: ENOENT`, with no code.
  if (/\bENOENT\b/.test(said)) return { kind: 'missing', cause: `not ${programs.map((program) => (program === 'pfm' ? 'on PATH' : `at ${program}`)).join(' or ')}` };
  if (/ aborted: still running after \d+ms$/.test(said)) return { kind: 'slow', cause: `no answer within ${timeoutMs / 1000} s` };
  if (runAborted(said)) return { kind: 'dropped', cause: said };
  return { kind: 'failed', cause: said };
}

/** A door call that threw, as doorThrown names it. */
export class DoorThrow extends Error {
  constructor(readonly thrown: ReturnType<typeof doorThrown>) { super(thrown.cause); }
}

/** What opens pfm's own line naming why the command failed. */
const DOOR_CAUSE = 'pfm statusline --agents: ';
/** A pfm built before `statusline --agents` existed refuses the flag with this line. */
const DOOR_NO_AGENTS_FLAG = 'flag provided but not defined: -agents';

/**
 * The command that asks pfm for the agents `asks` of the session whose transcript is `transcript`, running or not:
 * each as `id=model`, so pfm names the model of an agent whose transcript names none yet, or as its id alone when the
 * engine names no model or one holding the `=` the argument splits at.
 */
export function doorArgv(transcript: string, asks: readonly DoorAsk[], program = 'pfm'): string[] {
  return [program, 'statusline', '--agents', transcript, ...asks.map(({ id, model }) => (model === '' || model.includes('=') ? id : `${id}=${model}`))];
}

type Json = Record<string, unknown>;
const SGR = /^(?:\x1b\[[0-9;]*m)*$/;

function object(value: unknown, at: string): Json {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`${at} is not an object`);
  return value as Json;
}
function number(from: Json, key: string, at: string): number {
  const value = from[key];
  if (typeof value !== 'number' || !Number.isFinite(value)) throw new Error(`${at}.${key} is not a number`);
  return value;
}
function flag(from: Json, key: string, at: string): boolean {
  const value = from[key];
  if (typeof value !== 'boolean') throw new Error(`${at}.${key} is not true or false`);
  return value;
}
function text(from: Json, key: string, at: string): string {
  const value = from[key];
  if (typeof value !== 'string') throw new Error(`${at}.${key} is not text`);
  return clean(value);
}
function optionalText(from: Json, key: string, at: string): string | undefined {
  return from[key] === undefined ? undefined : text(from, key, at) || undefined;
}
function numbers(from: Json, key: string, at: string): number[] {
  const value = from[key];
  if (!Array.isArray(value)) throw new Error(`${at}.${key} is not a list`);
  return value.map((each: unknown, index) => {
    if (typeof each !== 'number' || !Number.isFinite(each)) throw new Error(`${at}.${key}[${index}] is not a number`);
    return each;
  });
}
function cellCount(from: Json, key: string, at: string): number {
  const value = from[key];
  if (typeof value !== 'number' || !Number.isInteger(value) || value < 1) throw new Error(`${at}.${key} is not a cell count`);
  return value;
}
/** A glyph of the gauge or the pulse: one cell, as every row and the main line count their cells by it. */
function glyph(from: Json, key: string, at: string): string {
  const value = text(from, key, at);
  if (cells(value) !== 1) throw new Error(`${at}.${key} is not one cell`);
  return value;
}
function glyphs(from: Json, key: string, at: string): string[] {
  const value = from[key];
  if (!Array.isArray(value) || value.length === 0) throw new Error(`${at}.${key} is not a list of words`);
  return value.map((each: unknown, index) => {
    if (typeof each !== 'string') throw new Error(`${at}.${key}[${index}] is not text`);
    const clear = clean(each);
    if (cells(clear) !== 1) throw new Error(`${at}.${key}[${index}] is not one cell`);
    return clear;
  });
}
function contextForms(value: unknown, at: string): DoorContextForm[] {
  if (!Array.isArray(value) || value.length === 0) throw new Error(`${at} is not a list of forms`);
  return value.map((each: unknown, index) => {
    const form = object(each, `${at}[${index}]`);
    const from = form.from;
    if (typeof from !== 'number' || !Number.isInteger(from) || from < 0) throw new Error(`${at}[${index}].from is not a count of columns`);
    // Fullest first: the first form a width reaches is drawn, so a form after a narrower one would never be.
    if (index > 0 && from >= (value[index - 1] as { from: number }).from) throw new Error(`${at}[${index}].from is not below the form before it`);
    return { from, pulse: flag(form, 'pulse', `${at}[${index}]`), growth: flag(form, 'growth', `${at}[${index}]`), window: flag(form, 'window', `${at}[${index}]`) };
  });
}
function tone(value: unknown, at: string): DoorTone {
  const from = object(value, at);
  return { warn: number(from, 'warn', at), bad: number(from, 'bad', at) };
}
function hitTone(value: unknown, at: string): DoorHitTone {
  const from = object(value, at);
  return { warn: number(from, 'warn', at), good: number(from, 'good', at) };
}
function colours(value: unknown, at: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [key, sgr] of Object.entries(object(value, at))) {
    if (typeof sgr !== 'string' || !SGR.test(sgr)) throw new Error(`${at}.${key} is not a colour sequence`);
    out[key] = sgr;
  }
  return out;
}

function facts(value: unknown, at: string): DoorFacts {
  const from = object(value, at);
  const id = text(from, 'id', at);
  if (id === '') throw new Error(`${at}.id is empty`);
  const nested = object(from.nested, `${at}.nested`);
  const words = object(from.text, `${at}.text`);
  let spend: DoorSpend | null = null;
  if (from.spend !== null) {
    const bill = object(from.spend, `${at}.spend`);
    const where = `${at}.spend`;
    spend = {
      usd: number(bill, 'usd', where), usdKnown: flag(bill, 'usdKnown', where), in: number(bill, 'in', where), out: number(bill, 'out', where),
      tools: number(bill, 'tools', where), advisorUsd: number(bill, 'advisorUsd', where), advisorUnpriced: number(bill, 'advisorUnpriced', where),
      floor: flag(bill, 'floor', where), ledger: flag(bill, 'ledger', where), apiEquivalent: flag(bill, 'apiEquivalent', where),
    };
  }
  const nestedError = optionalText(nested, 'error', `${at}.nested`);
  const error = optionalText(from, 'error', at);
  const absent = from.absent !== undefined && flag(from, 'absent', at);
  return {
    id, model: text(from, 'model', at), effort: text(from, 'effort', at),
    tools: number(from, 'tools', at), toolErrors: number(from, 'toolErrors', at), compactions: number(from, 'compactions', at),
    cacheHit: number(from, 'cacheHit', at), cacheLifetime: flag(from, 'cacheLifetime', at),
    context: number(from, 'context', at), contextWindow: number(from, 'contextWindow', at), lastActivity: number(from, 'lastActivity', at),
    nested: {
      total: number(nested, 'total', `${at}.nested`), working: number(nested, 'working', `${at}.nested`), unknown: number(nested, 'unknown', `${at}.nested`),
      ...(nestedError === undefined ? {} : { error: nestedError }),
    },
    spend,
    text: {
      glyph: text(words, 'glyph', `${at}.text`), label: text(words, 'label', `${at}.text`), effortBar: text(words, 'effortBar', `${at}.text`),
      context: text(words, 'context', `${at}.text`), in: text(words, 'in', `${at}.text`), out: text(words, 'out', `${at}.text`), usd: text(words, 'usd', `${at}.text`),
    },
    ...(error === undefined ? {} : { error }),
    ...(absent ? { absent: true as const } : {}),
  };
}

/**
 * pfm's own line naming why a door command failed: the one `cause` opens, else its first (a warning printed before
 * the failure is not its cause); `''` when it said nothing; undefined when pfm predates the door and refused its flag
 * with `noFlag`.
 */
function doorFailedLine(stderr: string, cause: string, noFlag: string): string | undefined {
  const lines = stderr.split('\n').map(clean).filter((line) => line !== '');
  if (lines.includes(noFlag)) return undefined;
  return lines.find((line) => line.startsWith(cause)) ?? lines[0] ?? '';
}
function doorJson(stdout: string): unknown {
  try { return JSON.parse(stdout); } catch { throw new Error(stdout.trim() === '' ? 'pfm answered nothing' : 'pfm answered no JSON'); }
}
/** Why an answer under `contract` is refused when this plugin reads `want`, in words a person can act on; undefined when it is read. */
function doorContractCause(contract: unknown, want: number): string | undefined {
  if (contract === want) return undefined;
  return typeof contract === 'number' && contract > want ? DOOR_PFM_NEWER : DOOR_PFM_OLDER;
}

/**
 * The answer of one finished door command. Throws the cause, in words a row can show, when the command failed
 * (pfm's own stderr line) or answered a shape this file does not know (the field that is wrong).
 */
export function readDoorAnswer(result: DoorResult): DoorAnswer {
  if (result.exitCode !== 0) {
    const said = doorFailedLine(result.stderr, DOOR_CAUSE, DOOR_NO_AGENTS_FLAG);
    if (said === undefined) throw new Error(DOOR_PFM_OLDER);
    throw new Error(said === '' ? `pfm exited ${result.exitCode} without a word` : said.replace(DOOR_CAUSE, ''));
  }
  const answer = object(doorJson(result.stdout), 'answer');
  // The contract first: a field of another contract's answer would be refused by name, a cause no one can act on.
  const older = doorContractCause(answer.contract, DOOR_CONTRACT);
  if (older !== undefined) throw new Error(older);
  if (!Array.isArray(answer.agents)) throw new Error('answer.agents is not a list');
  const look = object(answer.look, 'answer.look');
  const gauge = object(look.gauge, 'answer.look.gauge');
  const scale = object(look.pulse, 'answer.look.pulse');
  const tones = object(look.tones, 'answer.look.tones');
  const at = 'answer.look.pulse';
  return {
    at: number(answer, 'at', 'answer'),
    agents: answer.agents.map((agent, index) => facts(agent, `answer.agents[${index}]`)),
    look: {
      palette: colours(look.palette, 'answer.look.palette'), effortColors: colours(look.effortColors, 'answer.look.effortColors'),
      gauge: { on: glyph(gauge, 'on', 'answer.look.gauge'), off: glyph(gauge, 'off', 'answer.look.gauge'), cells: cellCount(gauge, 'cells', 'answer.look.gauge') },
      pulse: {
        glyphs: glyphs(scale, 'glyphs', at), drop: glyph(scale, 'drop', at), steps: numbers(scale, 'steps', at), dropFrom: number(scale, 'dropFrom', at),
        stepMs: number(scale, 'stepMs', at), cells: cellCount(scale, 'cells', at),
      },
      context: contextForms(look.context, 'answer.look.context'),
      tones: {
        usd: tone(tones.usd, 'answer.look.tones.usd'), share: tone(tones.share, 'answer.look.tones.share'),
        cacheHit: hitTone(tones.cacheHit, 'answer.look.tones.cacheHit'),
      },
    },
  };
}

// The chat menu's doors: `pfm ls --menu`, its list, and the actions on one chat. They run by the same program lookup
// and timeout naming as the agents door, and are refused by the same words for an older or a newer pfm.

/** The number of `pfm ls --menu`'s answer shape this file reads: an answer under another one is refused before any other field is read. */
export const MENU_CONTRACT = 1;
/** How long `pfm ls --menu` may take before it counts as failed. */
export const MENU_LIST_TIMEOUT_MS = 8_000;
/** How long an action on one chat may take before it counts as failed: a revive starts a chat and waits for it, seconds. */
export const MENU_ACTION_TIMEOUT_MS = 30_000;
/** The engines of a chat, by the name `pfm ls --menu` gives and the one `pfm chat new --engine` takes. */
export const MENU_ENGINES = { claude: 'cc', codex: 'cx', opencode: 'ox' } as const;
export const MENU_KINDS = ['live', 'resume', 'new', 'hidden'] as const;
export const MENU_STATES = ['working', 'idle', 'blocked', 'unknown', ''] as const;
export type MenuEngine = keyof typeof MENU_ENGINES;
export type MenuKind = (typeof MENU_KINDS)[number];
export type MenuChatState = (typeof MENU_STATES)[number];
/** One row of `pfm ls --menu`, as the contract names its fields. */
export type MenuChat = {
  id: string; kind: MenuKind; engine: MenuEngine; project: string; cwd: string; name: string;
  prompts: number; activity: number; state: MenuChatState; hiddenAt: number;
};
export type MenuAnswer = { at: number; hiddenWindowDays: number; rows: MenuChat[] };
/** One action on a chat: switch to it (a hidden one is unhidden first), hide it, restore it, or start one and switch to it. */
export type MenuAction = { do: 'switch' | 'hide' | 'restore'; id: string } | { do: 'new'; engine: MenuEngine; cwd: string };
/** What a finished action said: `switched` when pfm brought the chat before the person, `text` pfm's line, its tab as ` · `. */
export type MenuDone = { switched: boolean; text: string };

/** An older pfm, one with no `ls --menu`, refuses the flag with this line. */
const MENU_NO_LIST_FLAG = 'flag provided but not defined: -menu';
/** An older pfm, one with no `chat new --switch`, refuses the flag with this line. */
const MENU_NO_SWITCH_FLAG = 'flag provided but not defined: -switch';

export function menuListArgv(program = 'pfm'): string[] {
  return [program, 'ls', '--menu'];
}

export function menuActionArgv(action: MenuAction, program = 'pfm'): string[] {
  if (action.do === 'new') return [program, 'chat', 'new', '--engine', MENU_ENGINES[action.engine], '--cwd', action.cwd, '--switch'];
  return [program, 'chat', { switch: 'switch', hide: 'kill', restore: 'unkill' }[action.do], action.id];
}

function oneOf<T extends string>(from: Json, key: string, values: readonly T[], at: string): T {
  const value = from[key];
  if (typeof value !== 'string' || !values.includes(value as T)) {
    const names = values.map((each) => (each === '' ? 'empty' : each));
    throw new Error(`${at}.${key} is not ${names.slice(0, -1).join(', ')} or ${names[names.length - 1]}`);
  }
  return value as T;
}
/** Text kept as pfm wrote it: a working directory is passed back to pfm, never shown. */
function raw(from: Json, key: string, at: string): string {
  const value = from[key];
  if (typeof value !== 'string') throw new Error(`${at}.${key} is not text`);
  return value;
}
function menuChat(value: unknown, at: string): MenuChat {
  const from = object(value, at);
  const kind = oneOf(from, 'kind', MENU_KINDS, at);
  const id = text(from, 'id', at);
  if (kind !== 'new' && id === '') throw new Error(`${at}.id is empty`);
  const prompts = number(from, 'prompts', at);
  if (!Number.isInteger(prompts) || prompts < 0) throw new Error(`${at}.prompts is not a whole number`);
  const state = oneOf(from, 'state', MENU_STATES, at);
  return {
    id, kind, engine: oneOf(from, 'engine', Object.keys(MENU_ENGINES) as MenuEngine[], at), project: text(from, 'project', at), cwd: raw(from, 'cwd', at),
    name: text(from, 'name', at), prompts, activity: number(from, 'activity', at), state: kind === 'live' ? state : '', hiddenAt: number(from, 'hiddenAt', at),
  };
}

/**
 * The answer of one finished `pfm ls --menu`. Throws the cause in words the menu draws: pfm's own line when it
 * failed, the agents door's words for an older or a newer pfm, or the field that is of the wrong shape.
 */
export function readMenuAnswer(result: DoorResult): MenuAnswer {
  if (result.exitCode !== 0) {
    const said = doorFailedLine(result.stderr, 'pfm ls: ', MENU_NO_LIST_FLAG);
    if (said === undefined) throw new Error(`pfm is ${DOOR_PFM_OLDER}`);
    throw new Error(said === '' ? `pfm exited ${result.exitCode} without a word` : said);
  }
  const parsed = doorJson(result.stdout);
  const shape = <T>(read: () => T): T => {
    try { return read(); } catch (error) { throw new Error(`pfm's answer is of the wrong shape: ${(error as Error).message}`); }
  };
  const answer = shape(() => object(parsed, 'answer'));
  const refused = doorContractCause(answer.contract, MENU_CONTRACT);
  if (refused !== undefined) throw new Error(refused === DOOR_PFM_OLDER ? `pfm is ${refused}` : `pfm ${refused}`);
  return shape(() => {
    if (!Array.isArray(answer.rows)) throw new Error('answer.rows is not a list');
    return { at: number(answer, 'at', 'answer'), hiddenWindowDays: number(answer, 'hiddenWindowDays', 'answer'), rows: answer.rows.map((row, index) => menuChat(row, `answer.rows[${index}]`)) };
  });
}

/** What one finished action said. Throws pfm's own line when it failed, the agents door's words when pfm predates `--switch`. */
export function readActionAnswer(result: DoorResult): MenuDone {
  if (result.exitCode !== 0) {
    const said = doorFailedLine(result.stderr, 'pfm chat ', MENU_NO_SWITCH_FLAG);
    if (said === undefined) throw new Error(`pfm is ${DOOR_PFM_OLDER}`);
    throw new Error(said === '' ? `pfm exited ${result.exitCode} without a word` : said);
  }
  const line = result.stdout.split('\n').find((each) => clean(each) !== '') ?? '';
  const text = line.split('\t').map(clean).filter((part) => part !== '').join(' · ');
  return { switched: text.startsWith('switched to '), text };
}

/** `waiting`: no call has finished yet; `failed`: the last call did, by `cause`. */
export type DoorState = { state: 'waiting' } | { state: 'ok' } | { state: 'failed'; cause: string };

/**
 * What the door last said. An agent keeps the facts of the last answer that named it: pfm answers every agent asked
 * for, but a failed call or an agent it found no transcript of (`absent`) leaves the facts before standing, or none.
 * An agent's model, its glyph and label, is kept from every answer that names one, `absent` too. The look, once
 * learnt, outlives a failed call.
 */
export class Door {
  state: DoorState = { state: 'waiting' };
  look: DoorLook | undefined;
  /** Agents the last good answer gave facts of. */
  named = new Set<string>();
  private readonly known = new Map<string, DoorFacts>();
  /** When pfm read each agent's facts: the time of the answer that gave them. */
  private readonly readAt = new Map<string, number>();
  private readonly models = new Map<string, DoorModel>();
  private asked: number | undefined;
  private flying = false;

  /** Whether a call is due at `now`: none in flight, and DOOR_EVERY_MS since the last began. Marks it begun. */
  begin(now: number): boolean {
    if (this.flying || (this.asked !== undefined && now - this.asked < DOOR_EVERY_MS)) return false;
    this.flying = true;
    this.asked = now;
    return true;
  }
  land(answer: DoorAnswer): void {
    this.flying = false;
    this.state = { state: 'ok' };
    this.look = answer.look;
    const read = answer.agents.filter((agent) => !agent.absent);
    this.named = new Set(read.map((agent) => agent.id));
    for (const agent of read) { this.known.set(agent.id, agent); this.readAt.set(agent.id, answer.at); }
    for (const { id, text: { glyph, label } } of answer.agents) { if (glyph !== '' || label !== '') this.models.set(id, { glyph, label }); }
  }
  fail(cause: string): void {
    this.flying = false;
    this.state = { state: 'failed', cause };
  }
  /** The call in flight ended with no answer and no failure: the next `begin` asks again at once. */
  drop(): void {
    this.flying = false;
    this.asked = undefined;
  }
  facts(id: string): DoorFacts | undefined { return this.known.get(id); }
  /** The glyph and label pfm last named `id`'s model by. */
  model(id: string): DoorModel | undefined { return this.models.get(id); }
  /** When pfm read `id`'s facts, in milliseconds since the epoch. */
  read(id: string): number | undefined { return this.readAt.get(id); }
  /** Forgets every agent that has no row any more. */
  keep(ids: ReadonlySet<string>): void {
    for (const id of this.known.keys()) { if (!ids.has(id)) { this.known.delete(id); this.readAt.delete(id); } }
    for (const id of this.models.keys()) { if (!ids.has(id)) this.models.delete(id); }
  }
}
