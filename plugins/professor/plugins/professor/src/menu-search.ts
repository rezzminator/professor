// The chat menu's search and its list, run on the drawing thread at every keystroke with no round trip: a fuzzy scorer
// that answers the characters it matched, the tight matcher a search shows by, the strict one a hidden chat must pass,
// the ranking, and the lines the list draws, grouped by project without a query and flat and ranked with one.

import type { MenuProps, MenuRow } from './menu-props';

/** The most hidden chats a search shows; the rest are counted on one line. */
export const MENU_HIDDEN_SHOWN = 8;
/** The most characters of a query the search reads. */
export const MENU_QUERY_CHARS = 64;

// Hand-written, scored as fzf scores (its v2 algorithm's weights): the drawing thread loads no package.
const SCORE_MATCH = 16;
const GAP_START = -3;
const GAP_EXTENSION = -1;
/** A character opening the text or a word after a blank. */
const BONUS_WORD = 10;
/** A character after a delimiter: `/`, `-`, `.`, `_`. */
const BONUS_DELIMITER = 9;
/** An upper-case letter after a lower-case one, a digit after a letter. */
const BONUS_CAMEL = 7;
const BONUS_CONSECUTIVE = 4;
const FIRST_CHAR_MULTIPLIER = 2;
/** What a word matched in the project rather than the name gives up: the name is what a person searches for. */
const PROJECT_PENALTY = 8;
const NONE = -1e9;
// A tight match's tiers, each above every sum the tiers below it can reach in a query of MENU_QUERY_CHARS characters.
/** Opening at the name's first character. */
const TIGHT_FIRST = 1e6;
/** Each gap: an unbroken run ranks over a gapped match. */
const TIGHT_GAP = -1e4;
/** A word matched in the name: a name match ranks over a match in the project alone. */
const TIGHT_NAME = 5e3;
/** The most characters a tight match skips inside one word. */
const TIGHT_SKIP = 2;

export type MenuMatch = { score: number; at: number[] };
/** Where a row's project shows: under its head, in the dim project column, or as the row's own label (a new-chat row). */
export type MenuProjectAt = 'head' | 'column' | 'label';
/** One line of the list: a project's or a section's head, a chat (the code points of its name and project matched), or a dim note. */
export type MenuLine =
  | { kind: 'head'; text: string }
  | { kind: 'row'; row: MenuRow; name: readonly number[]; project: readonly number[]; projectAt: MenuProjectAt }
  | { kind: 'note'; text: string };
/** The list for one query: its lines, the chats that are not hidden found, and the hidden ones. */
export type MenuList = { lines: MenuLine[]; found: number; hidden: number };

/** A text's lower-case code points, each one's bonus, and the number of the word each sits in (-1 outside every word). */
type Prepared = { lower: string[]; bonus: number[]; words: number[] };
const prepared = new Map<string, Prepared>();
const WORD = /[\p{L}\p{N}]/u;

function prepare(text: string): Prepared {
  let held = prepared.get(text);
  if (held !== undefined) return held;
  const chars = [...text];
  const bonus = chars.map((char, index) => {
    if (!WORD.test(char)) return 0;
    const before = chars[index - 1];
    if (before === undefined || /\s/u.test(before)) return BONUS_WORD;
    if (!WORD.test(before)) return BONUS_DELIMITER;
    if ((/\p{Ll}/u.test(before) && /\p{Lu}/u.test(char)) || (/\p{L}/u.test(before) && /\p{N}/u.test(char))) return BONUS_CAMEL;
    return 0;
  });
  let words = -1;
  held = { lower: chars.map((char) => char.toLowerCase()), bonus, words: chars.map((char, index) => (!WORD.test(char) ? -1 : bonus[index]! > 0 ? (words += 1) : words)) };
  // shortcut: a plain bound on the cache; a fleet past it re-prepares names each keystroke, still within a frame.
  if (prepared.size > 8_000) prepared.clear();
  prepared.set(text, held);
  return held;
}

/** The words of a query, each as its lower-case code points; blanks separate them. */
export function menuWords(query: string): string[][] {
  return [...query].slice(0, MENU_QUERY_CHARS).join('').split(/\s+/u).filter((word) => word !== '').map((word) => [...word].map((char) => char.toLowerCase()));
}

/**
 * The best fuzzy match of `word` in `text`, case aside: every character in order, a word start or an unbroken run
 * scoring above scattered letters; undefined when the characters are not all there in order.
 */
export function menuFuzzy(word: readonly string[], text: string): MenuMatch | undefined {
  const { lower, bonus } = prepare(text);
  const n = word.length;
  const m = lower.length;
  if (!inOrder(word, lower)) return undefined;
  const score = new Float64Array(n * m).fill(NONE);
  const carried = new Float64Array(n * m);
  const from = new Int32Array(n * m).fill(-1);
  for (let i = 0; i < n; i += 1) {
    // The best end of the character before at least two cells back, the gap since paid for.
    let gap = NONE;
    let gapFrom = -1;
    for (let j = i; j < m; j += 1) {
      if (i > 0 && j >= 2) {
        const opened = score[(i - 1) * m + j - 2]! + GAP_START;
        if (opened > gap + GAP_EXTENSION) { gap = opened; gapFrom = j - 2; } else gap += GAP_EXTENSION;
      }
      if (lower[j] !== word[i]) continue;
      const at = i * m + j;
      if (i === 0) { score[at] = SCORE_MATCH + bonus[j]! * FIRST_CHAR_MULTIPLIER; carried[at] = bonus[j]!; continue; }
      const run = score[at - m - 1]!;
      if (run > NONE / 2) {
        const kept = Math.max(bonus[j]!, BONUS_CONSECUTIVE, carried[at - m - 1]!);
        score[at] = run + SCORE_MATCH + kept;
        carried[at] = kept;
        from[at] = j - 1;
      }
      if (gap > NONE / 2 && gap + SCORE_MATCH + bonus[j]! > score[at]!) {
        score[at] = gap + SCORE_MATCH + bonus[j]!;
        carried[at] = bonus[j]!;
        from[at] = gapFrom;
      }
    }
  }
  let end = -1;
  let best = NONE / 2;
  for (let j = n - 1; j < m; j += 1) if (score[(n - 1) * m + j]! > best) { best = score[(n - 1) * m + j]!; end = j; }
  if (end < 0) return undefined;
  const at = new Array<number>(n);
  for (let i = n - 1, j = end; i >= 0; i -= 1) { at[i] = j; j = from[i * m + j]!; }
  return { score: best, at };
}

/** Whether every character of `word` is in `lower` in order. */
function inOrder(word: readonly string[], lower: readonly string[]): boolean {
  if (word.length === 0 || word.length > lower.length) return false;
  let found = 0;
  for (let j = 0; j < lower.length && found < word.length; j += 1) if (lower[j] === word[found]) found += 1;
  return found === word.length;
}

/** `word` as one unbroken run inside `text`, case aside, scored as menuFuzzy scores a run, the run opening a word preferred; undefined when there is none. */
export function menuRun(word: readonly string[], text: string, first = false): MenuMatch | undefined {
  const { lower, bonus } = prepare(text);
  let best: MenuMatch | undefined;
  for (let j = 0; j + word.length <= lower.length; j += 1) {
    let k = 0;
    while (k < word.length && lower[j + k] === word[k]) k += 1;
    if (k < word.length) continue;
    let score = SCORE_MATCH + bonus[j]! * FIRST_CHAR_MULTIPLIER + (first && j === 0 ? TIGHT_FIRST : 0);
    for (let carried = bonus[j]!, x = 1; x < word.length; x += 1) { carried = Math.max(bonus[j + x]!, BONUS_CONSECUTIVE, carried); score += SCORE_MATCH + carried; }
    if (best === undefined || score > best.score) best = { score, at: Array.from({ length: word.length }, (_, x) => j + x) };
  }
  return best;
}

/**
 * The best tight match of `word` in `text`, case aside; undefined when there is none. Tight: the first character opens
 * a word, or the whole word is one unbroken run; every later character follows the one before, opens a word, or sits
 * at most TIGHT_SKIP characters after it inside its word. Scored as menuFuzzy scores, above that opening at the text's
 * first character (when `first`) and then the fewest gaps.
 */
export function menuTight(word: readonly string[], text: string, first = true): MenuMatch | undefined {
  const { lower, bonus, words } = prepare(text);
  const n = word.length;
  const m = lower.length;
  if (!inOrder(word, lower)) return undefined;
  const score = new Float64Array(n * m).fill(NONE);
  const carried = new Float64Array(n * m);
  const from = new Int32Array(n * m).fill(-1);
  const take = (at: number, value: number, carry: number, back: number) => { if (value > score[at]!) { score[at] = value; carried[at] = carry; from[at] = back; } };
  for (let i = 0; i < n; i += 1) {
    // The best end of the character before at least two cells back, the gap since paid for: a word start takes it.
    let gap = NONE;
    let gapFrom = -1;
    for (let j = i; j < m; j += 1) {
      if (i > 0 && j >= 2) {
        const opened = score[(i - 1) * m + j - 2]! + GAP_START;
        if (opened > gap + GAP_EXTENSION) { gap = opened; gapFrom = j - 2; } else gap += GAP_EXTENSION;
      }
      if (lower[j] !== word[i]) continue;
      const at = i * m + j;
      if (i === 0) {
        if (bonus[j]! > 0) take(at, SCORE_MATCH + bonus[j]! * FIRST_CHAR_MULTIPLIER + (first && j === 0 ? TIGHT_FIRST : 0), bonus[j]!, -1);
        continue;
      }
      const run = score[at - m - 1]!;
      if (run > NONE / 2) {
        const kept = Math.max(bonus[j]!, BONUS_CONSECUTIVE, carried[at - m - 1]!);
        take(at, run + SCORE_MATCH + kept, kept, j - 1);
      }
      if (bonus[j]! > 0) {
        if (gap > NONE / 2) take(at, gap + TIGHT_GAP + SCORE_MATCH + bonus[j]!, bonus[j]!, gapFrom);
        continue;
      }
      for (let back = j - 2; back >= Math.max(0, j - 1 - TIGHT_SKIP); back -= 1) {
        const before = score[(i - 1) * m + back]!;
        if (before > NONE / 2 && words[back]! >= 0 && words[back] === words[j]) take(at, before + GAP_START + GAP_EXTENSION * (j - back - 2) + TIGHT_GAP + SCORE_MATCH, 0, back);
      }
    }
  }
  let end = -1;
  let best = NONE / 2;
  for (let j = n - 1; j < m; j += 1) if (score[(n - 1) * m + j]! > best) { best = score[(n - 1) * m + j]!; end = j; }
  const run = menuRun(word, text, first);
  if (end < 0) return run;
  if (run !== undefined && run.score > best) return run;
  const at = new Array<number>(n);
  for (let i = n - 1, j = end; i >= 0; i -= 1) { at[i] = j; j = from[i * m + j]!; }
  return { score: best, at };
}

type Hit = { row: MenuRow; score: number; name: number[]; project: number[] };

/**
 * A chat that is not hidden, `tight`: each word tight in its name, else in its project, a word in the name ranking the
 * chat above one matched by its project alone. Loose: each word fuzzy in its name or, giving up a little, its project.
 */
function chatHit(row: MenuRow, words: readonly string[][], project: string, tight: boolean): Hit | undefined {
  const hit: Hit = { row, score: 0, name: [], project: [] };
  for (const word of words) {
    const byName = tight ? menuTight(word, row[4]) : menuFuzzy(word, row[4]);
    const byProject = tight ? menuTight(word, project, false) : menuFuzzy(word, project);
    if (byName !== undefined && (tight || byProject === undefined || byName.score >= byProject.score - PROJECT_PENALTY)) { hit.score += byName.score; hit.name.push(...byName.at); }
    else if (byProject !== undefined) { hit.score += byProject.score - (tight ? 0 : PROJECT_PENALTY); hit.project.push(...byProject.at); }
    else return undefined;
  }
  if (tight && hit.name.length > 0) hit.score += TIGHT_NAME;
  return hit;
}

/** A hidden chat: each word an unbroken run inside its name, never scattered letters, never its project. */
function hiddenHit(row: MenuRow, words: readonly string[][]): Hit | undefined {
  const hit: Hit = { row, score: 0, name: [], project: [] };
  for (const word of words) {
    const run = menuRun(word, row[4]);
    if (run === undefined) return undefined;
    hit.score += run.score;
    hit.name.push(...run.at);
  }
  return hit;
}

const recency = (age: number) => (age < 0 ? Infinity : age);
/** A live chat, or one hidden from this menu, which ranks where it stood. */
const live = (row: MenuRow) => ('wibux'.includes(row[1]) ? 0 : 1);
/** Best first; on equal score a live chat first, then the shorter name, then the more recently active. */
const ranked = (a: Hit, b: Hit) => b.score - a.score || live(a.row) - live(b.row) || [...a.row[4]].length - [...b.row[4]].length || recency(a.row[6]) - recency(b.row[6]);
const line = (hit: Hit): MenuLine => ({ kind: 'row', row: hit.row, name: [...new Set(hit.name)].sort((a, b) => a - b), project: [...new Set(hit.project)].sort((a, b) => a - b), projectAt: 'column' });
const plainLine = (row: MenuRow, projectAt: MenuProjectAt): MenuLine => ({ kind: 'row', row, name: [], project: [], projectAt });

let memo: { props: MenuProps; query: string; list: MenuList } | undefined;

/**
 * The list for `query`. Without one: the calling chat first, on a line of its own that names its project, then pfm's
 * order under one head per project, the chats waiting on their person lifted
 * into a first group that names their projects, those that hold no prompt yet into a group of their own after it, the projects left with nothing but their new-chat row under one head
 * per run of them, hidden chats left out but those hidden from this menu, which keep their place (a waiting one in the
 * first group). With one: the chats that are not hidden that match tightly (those hidden from this menu among them),
 * ranked, those hidden from this menu that do not match after them, then those hidden within the window that match,
 * at most MENU_HIDDEN_SHOWN, the rest counted; where neither matches, the loose matches under their own head; one line
 * when nothing is listed.
 */
export function menuList(props: MenuProps, query: string): MenuList {
  if (memo !== undefined && memo.props === props && memo.query === query) return memo.list;
  const words = menuWords(query);
  const lines: MenuLine[] = [];
  let found = 0;
  let hidden = 0;
  if (words.length === 0) {
    const here = props.rows.find((row) => row[0] === props.here && row[1] !== 'h');
    if (here !== undefined) lines.push(plainLine(here, 'column'));
    const waits = (row: MenuRow) => row !== here && (row[1] === 'b' || (row[1] === 'x' && props.lifted.includes(row[0])));
    const waiting = props.rows.filter(waits);
    // Blocked before its first prompt, a chat waits at a startup prompt (folder trust, an approval), never on an answer.
    for (const [head, startup] of [['waiting for you', false], ['waiting at a startup prompt', true]] as const) {
      const rows = waiting.filter((row) => (row[5] === 0) === startup);
      if (rows.length > 0) lines.push({ kind: 'head', text: head }, ...rows.map((row) => plainLine(row, 'column')));
    }
    const groups = new Map<number, MenuRow[]>();
    for (const row of props.rows) {
      if (row === here || waits(row) || row[1] === 'h') continue;
      const group = groups.get(row[3]) ?? [];
      group.push(row);
      groups.set(row[3], group);
    }
    let newIn = false;
    for (const [project, rows] of groups) {
      if (rows.length === 1 && rows[0]![1] === 'n') {
        if (!newIn) lines.push({ kind: 'head', text: 'new chat in' });
        newIn = true;
        lines.push(plainLine(rows[0]!, 'label'));
        continue;
      }
      newIn = false;
      lines.push({ kind: 'head', text: props.projects[project] || 'no project' }, ...rows.map((row) => plainLine(row, 'head')));
    }
    if (props.cut > 0) lines.push({ kind: 'note', text: `${props.cut} older ${props.cut === 1 ? 'chat' : 'chats'} not listed here · pfm ls lists every one` });
  } else {
    const chats = props.rows.filter((row) => row[1] !== 'n' && row[1] !== 'h');
    const hitsBy = (tight: boolean) => chats.flatMap((row) => chatHit(row, words, props.projects[row[3]] ?? '', tight) ?? []).sort(ranked);
    let hits = hitsBy(true);
    const hiddenHits = props.rows.flatMap((row) => (row[1] === 'h' ? hiddenHit(row, words) ?? [] : []));
    hiddenHits.sort((a, b) => b.score - a.score || a.row[7] - b.row[7]);
    if (hits.length === 0 && hiddenHits.length === 0) {
      hits = hitsBy(false);
      if (hits.length > 0) lines.push({ kind: 'head', text: 'loose matches' });
    }
    // A chat hidden from this menu stays listed whatever the query, after the matches.
    const kept = chats.filter((row) => row[1] === 'x' && !hits.some((hit) => hit.row === row));
    lines.push(...hits.map(line), ...kept.map((row) => plainLine(row, 'column')));
    if (hiddenHits.length > 0) {
      lines.push({ kind: 'head', text: `hidden in the last ${props.days} ${props.days === 1 ? 'day' : 'days'}` }, ...hiddenHits.slice(0, MENU_HIDDEN_SHOWN).map(line));
      const more = hiddenHits.length - MENU_HIDDEN_SHOWN;
      if (more > 0) lines.push({ kind: 'note', text: `${more} more hidden ${more === 1 ? 'chat matches' : 'chats match'} · type more to narrow` });
    }
    if (lines.length === 0) lines.push({ kind: 'note', text: `no chat matches “${query.trim()}”` });
    found = hits.reduce((sum, hit) => sum + (hit.row[1] === 'x' ? 0 : hit.row[8]), 0);
    hidden = hiddenHits.length + hits.filter((hit) => hit.row[1] === 'x').length + kept.length;
  }
  memo = { props, query, list: { lines, found, hidden } };
  return memo.list;
}
