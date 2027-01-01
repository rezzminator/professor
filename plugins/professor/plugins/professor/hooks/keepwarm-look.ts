import type { EngineInterface, MatchedHook, On, RenderElement, Timer } from 'claude-code';
import { size, type StatusView } from '../src/keepwarm/status';
import { pokeCard, pokeText, statusCard, waitLine, type LookNode, type PokeView, type SubagentView, type WaitView } from '../src/keepwarm/look';
import { untilAborted } from '../src/abort';
import { subLabel, subPokes, view, type State, type SubState } from './keepwarm';
import { plog } from './keepwarm-log';
/** `cards`: what `/keepwarm` printed, by its text, for the row Claude Code draws from that text; `drawn`: the line last asked for; `failed`:
 * the draw failures already logged. */
export interface Look { cards: Map<string, { view: StatusView; wait: WaitView | null; subagents: SubagentView[] }>; drawn: string; tick?: Timer; failed: Set<string> }
const PLUGIN = 'professor', TICK_MS = 15000, /** What Claude Code puts before a plugin command's output. */ PRINTED_BY = /^professor: /, CARDS = 20, FALLBACK_COLUMNS = 80;
function mainWait(s: State): WaitView | null {
  const v = view(s), items = s.episode?.items ?? [];
  return s.busy || s.inFlight || !v.enabled || !items.length ? null : { reason: s.reason, detail: v.detail, now: s.now, sentAt: s.anchor?.at ?? s.now, nextAt: s.nextAt, pokes: v.pokes ?? { count: 0, max: 0 }, context: v.context, labels: items.map(i => i.label) };
}
function subWait(s: State, a: SubState): WaitView | null {
  const armed = !!a.timer, reason = armed ? 'eligible' : a.reason; if (!reason || !a.owned.size) return null;
  return { reason, detail: a.why, now: s.now, sentAt: a.anchor?.at ?? s.now, nextAt: a.nextAt ?? 0, pokes: subPokes(s, a), context: a.anchor?.context ?? null, labels: [...a.owned.values()].map(i => i.label) };
}
const subWaits = (s: State): SubagentView[] => [...s.subagents.values()].flatMap(a => { const wait = subWait(s, a); return wait ? [{ label: subLabel(a), view: wait }] : []; });
/** Remembers what `/keepwarm` answered with `text`, so the row drawn from that text shows the card; returns the text. */
export function lookCard(s: State, text: string): string {
  s.look.cards.delete(text); s.look.cards.set(text, { view: view(s), wait: mainWait(s), subagents: subWaits(s) });
  if (s.look.cards.size > CARDS) s.look.cards.delete(s.look.cards.keys().next().value!);
  return text;
}
/** Asks for the line again when what it says changed. The tick runs only while a poke is armed and the line is on: nothing else counts down. */
export function lookSync($: EngineInterface, s: State) {
  const waits = s.id && s.options.line ? [mainWait(s), ...subWaits(s).map(sub => sub.view)] : [];
  const drawn = waits.some(Boolean) ? JSON.stringify(waits.map(wait => wait && waitLine(wait, 200))) : '';
  if (waits.some(wait => wait?.reason === 'eligible')) s.look.tick ??= $.clock.every(TICK_MS, () => { void $.clock.now().then(now => { s.now = Math.max(s.now, now); lookSync($, s); }).catch((error: unknown) => failed($, s, 'line', String(error))); });
  else { s.look.tick?.cancel(); s.look.tick = undefined; }
  if (drawn === s.look.drawn) return;
  s.look.drawn = drawn;
  try { $.ui.invalidate('ui.render'); } catch (error) { failed($, s, 'line', String(error)); }
}
const cardOf = async ($: EngineInterface, id: string) => (await $.state.get({ plugin: 'professor', key: 'cards' })).value?.find(card => card.id === id);
/** Shows a poke as a card and hands its full text to the model alone; false where this Claude Code cannot, and the poke then goes out as its
 * whole text. A row of its own, since Claude Code never lets a plugin draw the row of a prompt that plugin sent. The text waits for the next
 * request, which the poke's prompt makes; so it is not handed over once the wait it serves no longer `stands`. */
export async function placePoke($: EngineInterface, s: State, view: PokeView, stands: () => boolean): Promise<boolean> {
  const id = `poke-${view.now}`;
  try {
    const { value: cards = [] } = await $.state.get({ plugin: 'professor', key: 'cards' });
    await $.state.set({ plugin: 'professor', key: 'cards' }, [...cards, { id, ...view }].slice(-CARDS));
    const row = await $.ui.place({ id }); if (!row.isPlaced) { plog($, s, 'debug', 'card-not-placed', `nothing draws the poke's card (${row.reason})`, 'hooks/keepwarm-look.ts'); return false; }
    if (!stands()) return false;
    const sent = await $.session.append({ message: { type: 'user', content: [{ type: 'text', text: view.text }] } });
    if (sent.deny !== undefined) throw new Error(`the poke's note was refused: ${sent.deny}`);
    return true;
  } catch (error) { failed($, s, 'poke card', String(error)); return false; }
}
/** A drawing that broke: Claude Code's own shows in its place, and the cause is one row. */
function failed($: EngineInterface, s: State, part: string, error: string) {
  const key = `${part}: ${error}`; if (s.look.failed.has(key)) return;
  s.look.failed.add(key); plog($, s, 'warning', 'draw-failed', `drawing the ${part} failed: ${error}`, 'hooks/keepwarm-look.ts');
}
type Ui = Record<LookNode['type'], (props: never) => unknown>;
function element(ui: Ui, node: LookNode): RenderElement { return ui[node.type]({ ...node.props, children: node.children.map(child => typeof child === 'string' ? child : element(ui, child)) } as never) as RenderElement; }
type AbovePromptArgs = Parameters<MatchedHook<'ui.render', { component: 'AbovePrompt' }>>;
export async function keepwarmAbovePrompt($: EngineInterface, e: AbovePromptArgs[1], next: AbovePromptArgs[2], s: State) {
  if (!s.options.line || e.props.hasSurvey) return next(e);
  const agentId = (e.props.view as { agentId?: string } | undefined)?.agentId, a = agentId === undefined ? undefined : s.subagents.get(agentId);
  const wait = agentId === undefined ? mainWait(s) : a ? subWait(s, a) : null, tree = wait && waitLine({ ...wait, now: await $.clock.now() }, e.props.bodyColumns);
  return tree ? element($.ui.resolve(e) as unknown as Ui, tree) : next(e);
}
export function keepwarmLineFailed($: EngineInterface, s: State, cause: string): void {
  failed($, s, 'line', cause);
}
export function registerKeepwarmLook(on: On, s: State, active: () => boolean) {
  on('ui.render', { component: 'Placed' }, ($, e, next) => active() ? untilAborted(async () => {
    const shown = e.props.plugin === PLUGIN ? await cardOf($, e.props.id) : undefined;
    return shown ? element($.ui.resolve(e) as unknown as Ui, pokeCard(shown, e.viewport?.columns ?? FALLBACK_COLUMNS, size)) : next(e);
  }, next.signal) : next(e)).catch(async ($, e, next) => {
    if (!active()) return next(e);
    failed($, s, 'poke card', next.error.message ?? next.error.kind);
    const shown = e.props.plugin === PLUGIN ? await cardOf($, e.props.id) : undefined;
    return shown ? element($.ui.resolve(e) as unknown as Ui, pokeText(shown.text)) : next(e);
  });
  on('ui.render', { component: 'CommandOutput' }, ($, e, next) => active() ? untilAborted(async () => {
    const shown = e.props.command === 'keepwarm' ? s.look.cards.get(e.props.text.replace(PRINTED_BY, '')) : undefined, tree = shown && statusCard(shown.view, shown.wait, shown.subagents, e.viewport?.columns ?? FALLBACK_COLUMNS);
    return tree ? element($.ui.resolve(e) as unknown as Ui, tree) : next(e);
  }, next.signal) : next(e)).catch(($, e, next) => { if (active()) failed($, s, 'status card', next.error.message ?? next.error.kind); return next(e); });
}
