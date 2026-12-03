import type { MenuChat } from '../plugins/professor/src/door.ts';

// One invented fleet as `pfm ls --menu` answers it, shared by the menu tests: three projects of chats in every kind
// and state, and the hidden chats the real store holds in its nasty shapes: nine of one project sharing one name,
// names that differ only in case, one with no name, one with no prompts, one hidden before the window, one whose
// project alone holds the word searched, and one whose letters lie scattered.

export const MENU_AT = 1_796_304_000_000;
const S = 1_000;
const M = 60 * S;
const H = 60 * M;
const D = 24 * H;

/** An invented chat id, distinct per number. */
export const uid = (n: number) => `00000000-0000-4000-8000-${String(n).padStart(12, '0')}`;
/** The calling chat: `Stock sync`. */
export const HERE = uid(3);

const chat = (row: Partial<MenuChat> & Pick<MenuChat, 'kind' | 'project' | 'name'>): MenuChat => ({
  id: '', engine: 'claude', cwd: `/srv/${row.project}`, prompts: 0, activity: 0, state: '', hiddenAt: 0, ...row,
});
const live = (n: number, project: string, name: string, state: MenuChat['state'], prompts: number, ago: number, engine: MenuChat['engine'] = 'claude') =>
  chat({ id: uid(n), kind: 'live', project, name, state, prompts, activity: MENU_AT - ago, engine });
const resume = (n: number, project: string, name: string, prompts: number, ago: number, engine: MenuChat['engine'] = 'claude') =>
  chat({ id: uid(n), kind: 'resume', project, name, prompts, activity: MENU_AT - ago, engine });
const fresh = (project: string, engine: MenuChat['engine'], name: string) => chat({ kind: 'new', project, name, engine });
const hidden = (n: number, project: string, name: string, prompts: number, hiddenAgo: number) =>
  chat({ id: uid(n), kind: 'hidden', project, name, prompts, activity: MENU_AT - hiddenAgo - H, hiddenAt: MENU_AT - hiddenAgo });

export const PLAIN: MenuChat[] = [
  live(1, 'shop', 'Checkout retry design', 'working', 8, 20 * S),
  live(2, 'shop', 'Invoice export', 'blocked', 3, 2 * M, 'codex'),
  live(3, 'shop', 'Stock sync', 'idle', 29, 4 * M),
  live(4, 'shop', 'Echo cancellation notes', 'idle', 12, 1 * H),
  resume(5, 'shop', 'Old pricing notes', 16, 18 * D),
  fresh('shop', 'claude', 'New Claude chat'),
  fresh('shop', 'codex', 'New Codex chat'),
  fresh('shop', 'opencode', 'New OpenCode chat'),
  resume(6, 'lab', 'Benchmark the importer', 3, 4 * M),
  resume(7, 'lab', 'Echo server rewrite', 5, 3 * D, 'opencode'),
  resume(8, 'lab', '', 2, 5 * D),
  fresh('lab', 'claude', 'New Claude chat'),
];

export const HIDDEN: MenuChat[] = [
  ...Array.from({ length: 9 }, (_, i) => hidden(20 + i, 'ops', 'Nightly triage', 4, (i + 1) * H)),
  hidden(33, 'lab', '', 6, 1 * D),
  hidden(35, 'shop', 'Echo cancellation draft', 2, 5 * H),
  hidden(36, 'echo-lab', 'Parser notes', 7, 6 * H),
  hidden(37, 'lab', 'Ensure cache holds order', 3, 1 * D),
  hidden(30, 'lab', 'Echo test session', 4, 2 * D),
  hidden(31, 'lab', 'echo TEST session', 5, 3 * D),
  hidden(32, 'lab', 'Echo test session', 4, 4 * D),
  hidden(34, 'lab', 'Echo zero', 0, 4 * D),
  hidden(38, 'lab', 'Echo stale', 4, 8 * D),
];

export const MENU_ANSWER = { contract: 1, at: MENU_AT, hiddenWindowDays: 7, rows: [...PLAIN, ...HIDDEN] };

/** A fleet of `plain` chats, one in fifty live, and `hidden` hidden ones over twelve projects, each name `nameChars` long. */
export function bigFleet(plain: number, hiddenCount: number, nameChars: number): MenuChat[] {
  const name = (n: number) => `Chat ${n} `.padEnd(nameChars, 'x');
  return [
    ...Array.from({ length: plain }, (_, i) => (i % 50 === 0 ? live(1_000 + i, `p${i % 12}`, name(i), 'idle', i, i * M) : resume(1_000 + i, `p${i % 12}`, name(i), i, i * M))),
    ...Array.from({ length: hiddenCount }, (_, i) => hidden(10_000 + i, `p${i % 12}`, name(i), 3, (i + 1) * M)),
  ];
}
