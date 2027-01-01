import type { ReasonCode } from './decision';
import type { PokeItem } from './facts';
import type { StatusView } from './status';
/** Keep-warm as the person sees it: the line above the prompt, the poke's card and `/keepwarm`'s card, each a tree of plain nodes the
 * adapter makes of the surface's own elements. Colours are the theme's names; every mark also differs by shape, for a plain terminal. */
export interface LookNode { type: 'Box' | 'Text'; props: Record<string, string | number | boolean>; children: (LookNode | string)[] }
type Props = LookNode['props'];
const TONE = { warm: { color: 'claude' }, strong: { color: 'claude', bold: true }, alive: { color: 'success' }, warning: { color: 'warning' }, dim: { dimColor: true }, plain: {} } as const;
type Tone = keyof typeof TONE;
interface Piece { text: string; tone: Tone }
const piece = (text: string, tone: Tone): Piece => ({ text, tone });
/** Terminal cells of `text`. Hand-written: the hooks runtime carries no width table; East Asian wide and emoji blocks count two, combining marks none. */
export function cells(text: string): number {
  return Array.from(text).reduce((n, ch) => n + (/\p{M}|\u200d|\ufe0f/u.test(ch) ? 0 : /[\u1100-\u115f\u2e80-\ua4cf\uac00-\ud7a3\uf900-\ufaff\ufe30-\ufe6f\uff00-\uff60\uffe0-\uffe6\u{1f300}-\u{1faff}\u{20000}-\u{3fffd}]/u.test(ch) ? 2 : 1), 0);
}
export function clip(text: string, columns: number): string {
  if (cells(text) <= columns) return text;
  let out = '';
  for (const ch of Array.from(text)) { if (cells(out + ch) > columns - 1) break; out += ch; }
  return columns < 1 ? '' : `${out.trimEnd()}…`;
}
const width = (pieces: readonly Piece[]): number => pieces.reduce((n, p) => n + cells(p.text), 0);
/** One line of pieces, never wider than `columns`: the piece at the edge is cut, the ones past it dropped. */
function line(pieces: readonly Piece[], columns: number, props: Props = {}): LookNode {
  let room = columns; const children: LookNode[] = [];
  for (const p of pieces) { const text = clip(p.text, room); if (text) children.push({ type: 'Text', props: { ...TONE[p.tone] }, children: [text] }); if (text !== p.text) break; room -= cells(text); }
  return { type: 'Text', props: { wrap: 'truncate', ...props }, children };
}
const column = (props: Props, children: LookNode[]): LookNode => ({ type: 'Box', props: { flexDirection: 'column', ...props }, children });
/** `left`, then `right` flush at the edge; the right pieces, lowest worth last, go one by one until the left keeps its room. */
function split(left: readonly Piece[], right: readonly Piece[][], columns: number, keep: number): LookNode {
  const shown = [...right], need = Math.min(width(left), keep), sized = () => shown.reduce((n, group, i) => n + width(group) + (i ? 3 : 0), 0);
  while (shown.length && need + 2 + sized() > columns) shown.pop();
  if (!shown.length) return line(left, columns);
  const room = columns - sized() - 2, cut: Piece[] = [];
  for (const p of left) { const text = clip(p.text, room - width(cut)); if (text) cut.push({ ...p, text }); if (text !== p.text) break; }
  return line([...cut, piece(' '.repeat(columns - width(cut) - sized()), 'plain'), ...shown.flatMap((group, i) => i ? [piece(' · ', 'dim'), ...group] : group)], columns);
}
const card = (tone: string, columns: number, children: LookNode[]): LookNode => column({ borderStyle: 'round', borderColor: tone, paddingLeft: 1, paddingRight: 1, width: columns }, children);
const BAR = 8;
const bar = (left: number): Piece[] => { const on = Math.max(0, Math.min(BAR, Math.ceil(left * BAR))); return [piece('━'.repeat(on), 'warm'), piece('╌'.repeat(BAR - on), 'dim')]; };
const dots = (count: number, max: number): Piece[] => max > 8 ? [] : [piece('●'.repeat(Math.min(count, max)), 'warm'), piece('○'.repeat(Math.max(0, max - count)), 'dim')];
const thousands = (n: number): string => n < 1000 ? `${n}` : `${Math.round(n / 1000)}k`;
const span = (ms: number): string => { const m = Math.max(0, Math.floor(ms / 60000)); return m < 60 ? `${m}m` : `${Math.floor(m / 60)}h${String(m % 60).padStart(2, '0')}m`; };
const countdown = (ms: number): string => ms < 60000 ? 'under 1m' : span(ms);

/** Why a wait is not protected, in the words of someone who never read this plugin's reason codes; null when nothing it waits on is left. */
export function plainReason({ reason, detail, context, pokes }: { reason: ReasonCode; detail?: string; context: number | null; pokes?: { count: number; max: number } }): string | null {
  const words: Partial<Record<ReasonCode, string>> = {
    'usage-unknown': detail ?? 'cache size unknown', 'usage-invalid': 'the cache counts or the clock make no sense', small: `only ${thousands(context ?? 0)} tokens, cheap to rebuild`,
    'cache-cold': 'the cache has already expired', 'expiry-safety': 'the cache is about to expire, too late for a poke', '1h-unproven': 'refreshing a 1h cache is not proven here',
    'wake-unknown': 'what it waits on may never wake it', 'cannot-wake': 'what it waits on cannot wake it', 'poke-limit': `all ${pokes?.max ?? ''} pokes are used`.replace('  ', ' '),
    budget: 'another poke would not pay', marginal: 'another poke would save little', 'poke-failed': `the last poke failed${detail ? `: ${detail}` : ''}`, 'timer-failed': 'its timer could not be set',
    'agent-not-waiting': 'this agent is not waiting', stale: 'the wait changed under it', imminent: 'what it waits on is due before the cache expires',
  };
  return words[reason] ?? null;
}
/** One thread's wait, the main chat's or the sub-agent's on screen. */
export interface WaitView { reason: ReasonCode; detail?: string; now: number; sentAt: number; nextAt: number; pokes: { count: number; max: number }; context: number | null; labels: readonly string[] }
/** The one line above the prompt while the thread waits, or null for none. The right facts go first in a narrow pane. */
export function waitLine(view: WaitView, columns: number): LookNode | null {
  if (!view.labels.length || columns < 12) return null;
  const label = `${view.labels[0]}${view.labels.length > 1 ? ` +${view.labels.length - 1}` : ''}`;
  if (view.reason !== 'eligible') {
    const why = plainReason(view); if (why === null) return null;
    const quiet = view.reason === 'small', head = [piece('◇ not kept warm', quiet ? 'dim' : 'warning'), piece(` · ${why}`, 'dim')];
    return line(columns >= width(head) + 3 + Math.min(cells(label), 16) ? [...head, piece(` · ${label}`, 'dim')] : head, columns);
  }
  const left = view.nextAt - view.now, head = [piece('◆ kept warm', 'strong')], next = piece(`next poke ${countdown(left)}`, 'plain');
  const extras = [[piece(' ', 'plain'), ...bar(left / Math.max(1, view.nextAt - view.sentAt)), piece(' ', 'plain'), next], [piece(` · ${view.pokes.count}/${view.pokes.max} pokes`, 'dim')], [piece(` · ${thousands(view.context ?? 0)} tokens`, 'dim')], [piece(` · ${label}`, 'dim')]];
  const shown: Piece[] = [...head];
  if (width(head) + width(extras[0]!) > columns) return line([...head, piece(` · ${next.text}`, 'dim')], columns);
  for (const [i, extra] of extras.entries()) { if (width(shown) + (i === 3 ? Math.min(width(extra), 12) : width(extra)) > columns) break; shown.push(...extra); }
  return line(shown, columns);
}

/** An age past which a running item is marked quiet. */
const QUIET_MS = 15 * 60000;
/** How a file's size reads: the poke text's own wording, passed in since this module imports types alone. */
type SizeText = (bytes: number) => string;
interface CardItem { kind: string; label: string; pending: string; facts: Piece[]; mark: Piece }
const plain = (i: PokeItem, now: number, size: SizeText): CardItem => {
  const at = i.writtenAt ?? i.activeAt, quiet = at !== undefined && now - at > QUIET_MS;
  const mark = at === undefined || i.status === 'waiting' ? piece('○ ', 'dim') : quiet ? piece('◐ ', 'warning') : piece('● ', 'alive');
  const facts = [...(i.status ? [piece(i.status, 'dim')] : []), ...(at === undefined ? [] : [piece(`${i.writtenAt === undefined ? 'active' : 'written'} ${now - at < 60000 ? 'just now' : `${span(now - at)} ago`}`, mark.tone === 'warning' ? 'warning' : 'dim')]), ...(i.size === undefined ? [] : [piece(size(i.size), 'dim')])];
  return { kind: i.kind.toLowerCase(), label: i.label || 'your background work', pending: span(now - i.firstSeenAt), facts, mark };
};
const itemRow = (i: CardItem, columns: number): LookNode => split([i.mark, piece(i.label, 'plain'), piece(`  ${i.kind}`, 'dim')], [[piece(i.pending, 'plain')], ...i.facts.map(fact => [fact])], columns, 22);
/** One poke as its card shows it; `text` is what the model read. */
export interface PokeView { count: number; max: number; context: number; now: number; items: PokeItem[]; text: string }
/** A poke as a card; where a card has no room, the text the model read. */
export function pokeCard({ count, max, context, now, items, text }: PokeView, columns: number, size: SizeText): LookNode {
  if (columns < 24) return pokeText(text);
  const inner = columns - 4;
  return card('claude', columns, [split([piece('◆ Keep-warm', 'strong'), piece(` poke ${count} of ${max}`, 'plain')], [[...dots(count, max)], [piece(`${thousands(context)} tokens kept warm`, 'dim')]].filter(group => group.length), inner, 26), ...items.map(i => itemRow(plain(i, now, size), inner))]);
}
export const pokeText = (text: string): LookNode => ({ type: 'Text', props: { ...TONE.dim, wrap: 'wrap' }, children: [text] });

/** One waiting sub-agent as `/keepwarm` lists it. */
export interface SubagentView { label: string; view: WaitView }
const eq = (n: number): string => `${Math.round(n / 100) / 10}k`;
const pokes = (n: number): string => `${n} ${n === 1 ? 'poke' : 'pokes'}`;
/** `/keepwarm`'s state as a card: what is kept warm or why not, the waited items, the spend, then every problem. */
export function statusCard(view: StatusView, wait: WaitView | null, subagents: readonly SubagentView[], columns: number): LookNode | null {
  if (columns < 24) return null;
  const inner = columns - 4, armed = wait?.reason === 'eligible', why = wait && !armed ? plainReason(wait) : null, off = !view.enabled;
  const state = off ? piece('off', 'dim') : armed ? piece('keeping this chat warm', 'plain') : why ? piece('not keeping this chat warm', 'warning') : piece(view.reason === 'in-flight' ? 'poke running' : 'on, nothing to wait for', 'dim');
  const rows: LookNode[] = [split([piece(armed ? '◆ Keep-warm' : '◇ Keep-warm', off ? 'dim' : 'strong'), piece(' ', 'plain'), state], [[piece(`${view.ttl} cache`, 'dim')], [piece(`${view.context === null ? 'unknown' : thousands(view.context)} tokens`, 'dim')]], inner, 40)];
  if (why) rows.push({ type: 'Text', props: { ...TONE.warning, wrap: 'wrap' }, children: [why] });
  if (armed && wait) rows.push(line([...bar((wait.nextAt - wait.now) / Math.max(1, wait.nextAt - wait.sentAt)), piece(` next poke ${countdown(wait.nextAt - wait.now)}`, 'plain'), piece(`  ${wait.pokes.count} of ${wait.pokes.max} pokes used `, 'dim'), ...dots(wait.pokes.count, wait.pokes.max)], inner));
  rows.push(...view.items.map(i => itemRow({ kind: i.kind, label: i.label, pending: span(view.now - i.firstSeenAt), facts: [], mark: piece('○ ', 'dim') }, inner)));
  rows.push(...subagents.map(({ label, view: sub }) => split([piece(sub.reason === 'eligible' ? '◆ ' : '◇ ', sub.reason === 'eligible' ? 'warm' : 'dim'), piece(label, 'plain'), piece('  sub-agent', 'dim')], [[piece(sub.reason === 'eligible' ? `next poke ${countdown(sub.nextAt - sub.now)}` : plainReason(sub) ?? 'not kept warm', 'dim')], [piece(`${sub.pokes.count}/${sub.pokes.max} pokes`, 'dim')]], inner, 14)));
  if (view.ledger) rows.push(line([piece(`this wait: ${pokes(view.ledger.warms)}, ${eq(view.ledger.spent)} spent to save ${eq(view.ledger.allowance)}`, 'dim')], inner));
  if (view.ledger && armed && wait && view.ledger.warms > wait.pokes.count) rows.push({ type: 'Text', props: { ...TONE.dim, wrap: 'wrap' }, children: ['the count starts again whenever the wait changes'] });
  if (view.session.warms) rows.push(line([piece(`this chat: ${pokes(view.session.warms)}, ${eq(view.session.spent)} spent, about ${eq(view.session.estimatedNet)} saved`, 'dim')], inner));
  rows.push(...(view.warnings ?? []).map((text): LookNode => ({ type: 'Text', props: { ...TONE.warning, wrap: 'wrap' }, children: [text] })));
  return card(armed ? 'claude' : why ? 'warning' : 'inactive', columns, rows);
}
