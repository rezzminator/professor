import { describe, expect, it } from 'vitest';
import type { MenuChat } from '../plugins/professor/src/door.ts';
import { MenuKeys, menuProps, type MenuProps } from '../plugins/professor/src/menu-props.ts';
import { menuFuzzy, menuList, menuRun, menuTight, menuWords, type MenuList } from '../plugins/professor/src/menu-search.ts';
import { HERE, HIDDEN, MENU_ANSWER, MENU_AT, PLAIN, uid } from './menu-scene.ts';

const propsOf = (rows: MenuChat[], change: Partial<MenuProps> = {}): MenuProps => ({
  ...menuProps({ open: 1, seat: 'full', answer: { at: MENU_AT, hiddenWindowDays: 7, rows }, failure: '', hereId: HERE, switchedFrom: '', hiddenHere: new Map(), outcome: null, busy: '', acked: 0, wheel: 0, listed: 1 }, new MenuKeys()),
  ...change,
});
const FLEET = propsOf(MENU_ANSWER.rows);
const M = 60_000;
const D = 86_400_000;
/** A chat of `kind` in `project`, last active `ago` milliseconds before the answer. */
const chatOf = (n: number, kind: 'live' | 'resume', name: string, ago: number, project = 'lab'): MenuChat => ({
  id: uid(n), kind, engine: 'claude', project, cwd: `/srv/${project}`, name, prompts: 2, activity: MENU_AT - ago, state: kind === 'live' ? 'idle' : '', hiddenAt: 0,
});
/** The list as text: `# head`, `key name [matched name code points] {matched project code points}`, `~ note`. */
const text = (list: MenuList) => list.lines.map((line) => (line.kind === 'head' ? `# ${line.text}` : line.kind === 'note' ? `~ ${line.text}` : `${line.row[0]} ${line.row[4]} [${line.name.join(',')}]${line.project.length > 0 ? ` {${line.project.join(',')}}` : ''}`));

describe('menu fuzzy match', () => {
  it.each<[string, string, { score: number; at: number[] } | undefined]>([
    ['chkret', 'Checkout retry design', { score: 146, at: [0, 1, 4, 9, 10, 11] }],
    ['ec', 'Echo cancellation notes', { score: 62, at: [0, 1] }],
    ['CHK', 'checkout', { score: 74, at: [0, 1, 4] }],
    ['設計', 'API 設計 notes', { score: 62, at: [4, 5] }],
    ['über', 'Notes Über alles', { score: 114, at: [6, 7, 8, 9] }],
    ['xyz', 'Checkout retry design', undefined],
    ['ba', 'ab', undefined],
    ['abc', 'ab', undefined],
  ])('scores %j in %j', (query, name, match) => {
    expect(menuFuzzy(menuWords(query)[0]!, name)).toEqual(match);
  });

  it('scores a word start and an unbroken run above scattered letters', () => {
    const [echo] = menuWords('echo');
    expect([menuFuzzy(echo!, 'Echo server rewrite')!.score, menuFuzzy(echo!, 'Benchmark the importer')!.score, menuFuzzy(echo!, 'Ensure cache holds order')!.score]).toEqual([114, 51, 99]);
  });

  it.each<[string, string, number[] | undefined]>([
    ['echo', 'Echo test session', [0, 1, 2, 3]],
    ['test', 'echo TEST session', [5, 6, 7, 8]],
    ['ion', 'onion session', [2, 3, 4]],
    ['ses', 'possess session', [8, 9, 10]],
    ['echo', 'Ensure cache holds order', undefined],
  ])('finds %j in %j only as an unbroken run, a word start preferred', (word, name, at) => {
    expect(menuRun(menuWords(word)[0]!, name)?.at).toEqual(at);
  });

  it.each<[string, string, number[] | undefined]>([
    ['chkret', 'Checkout retry design', [0, 1, 4, 9, 10, 11]],
    ['echo', 'Benchmark the importer', undefined],
    ['lc', 'Local model notes', [0, 2]],
    ['lc', 'Slash command menu', undefined],
    ['rel', 'Proxy reload trace', [6, 7, 8]],
    ['rel', 'repo (deleted)', undefined],
    ['eloa', 'Proxy reload trace', [7, 8, 9, 10]],
    ['nt', 'Benchmark notes', [10, 12]],
    ['cm', 'checkoutMenu', [0, 8]],
    ['ad', 'Abcd', [0, 3]],
    ['ae', 'Abcde', undefined],
    ['ab', 'a-xb', undefined],
  ])('finds %j in %j tightly or not at all', (word, name, at) => {
    expect(menuTight(menuWords(word)[0]!, name)?.at).toEqual(at);
  });

  it('splits a query at blanks into lower-case words, the first 64 characters read', () => {
    expect(menuWords('  Echo  REW ')).toEqual([['e', 'c', 'h', 'o'], ['r', 'e', 'w']]);
    expect(menuWords(`${'a'.repeat(63)}bc`)).toEqual([[...'a'.repeat(63), 'b']]);
  });
});

describe('menu list', () => {
  it('puts the calling chat first with no query, its project in the column, then groups pfm order by project, the chat waiting for its person lifted first, hidden chats left out', () => {
    const list = menuList(FLEET, '');
    expect(list.lines[0]).toEqual({ kind: 'row', row: FLEET.rows[2], name: [], project: [], projectAt: 'column' });
    expect(text(list)).toEqual([
      '2 Stock sync []',
      '# waiting for you', '1 Invoice export []',
      '# shop', '0 Checkout retry design []', '3 Echo cancellation notes []', '4 Old pricing notes []', '5 new chat []',
      '# lab', '6 Benchmark the importer []', '7 Echo server rewrite []', '8  []', '9 new chat []',
    ]);
  });

  it('shows no waiting group when no chat waits, and counts the chats past the cap on one line', () => {
    const rows = PLAIN.filter((chat) => chat.id !== uid(2) && chat.project === 'lab');
    expect(text(menuList(propsOf(rows, { cut: 412 }), ''))).toEqual([
      '# lab', '0 Benchmark the importer []', '1 Echo server rewrite []', '2  []', '3 new chat []', '~ 412 older chats not listed here · pfm ls lists every one',
    ]);
  });

  it('ranks with a query: chats that are not hidden best first, then hidden ones matching by unbroken runs in their names alone', () => {
    const list = menuList(FLEET, 'echo');
    // 'Benchmark the importer' and 'Ensure cache holds order' hold the letters scattered, 'Parser notes' only in its project echo-lab: none shows.
    expect(text(list)).toEqual([
      '3 Echo cancellation notes [0,1,2,3]', '7 Echo server rewrite [0,1,2,3]',
      '# hidden in the last 7 days', 'b Echo cancellation draft [0,1,2,3]', 'e Echo test session [0,1,2,3]',
    ]);
    expect([list.found, list.hidden]).toEqual([2, 2]);
  });

  it.each<[string, string]>([
    ['chkret', '0 Checkout retry design [0,1,4,9,10,11]'],
    ['inv', '1 Invoice export [0,1,2]'],
    ['st', '2 Stock sync [0,1]'],
    ['bench', '6 Benchmark the importer [0,1,2,3,4]'],
    ['opn', '4 Old pricing notes [0,4,12]'],
  ])('puts the right chat first after a few letters: %j', (query, first) => {
    expect(text(menuList(FLEET, query))[0]).toBe(first);
  });

  it('matches a project too, the shorter name first on a tie', () => {
    expect(text(menuList(FLEET, 'lab'))).toEqual(['8  [] {0,1,2}', '7 Echo server rewrite [] {0,1,2}', '6 Benchmark the importer [] {0,1,2}']);
  });

  it('takes a blank as words that must all match, in a hidden chat each as its own run', () => {
    expect(text(menuList(FLEET, 'echo rew'))).toEqual(['7 Echo server rewrite [0,1,2,3,12,13,14]']);
    expect(text(menuList(FLEET, 'session echo'))).toEqual(['# hidden in the last 7 days', 'e Echo test session [0,1,2,3,10,11,12,13,14,15,16]']);
  });

  it('shows at most 8 hidden chats and counts the rest on one line', () => {
    const hidden = Array.from({ length: 11 }, (_, i): MenuChat => ({
      id: uid(50 + i), kind: 'hidden', engine: 'claude', project: 'lab', cwd: '/srv/lab', name: `Notes ${i}`, prompts: 2, activity: 0, state: '', hiddenAt: MENU_AT - (i + 1) * 60_000,
    }));
    expect(text(menuList(propsOf(hidden), 'notes'))).toEqual([
      '# hidden in the last 7 days', ...Array.from({ length: 8 }, (_, i) => `${i.toString(36)} Notes ${i} [0,1,2,3,4]`), '~ 3 more hidden chats match · type more to narrow',
    ]);
  });

  it('says in one line, with what was searched, when nothing matches', () => {
    const list = menuList(FLEET, 'zzq ');
    expect([text(list), list.found, list.hidden]).toEqual([['~ no chat matches “zzq”'], 0, 0]);
  });

  it('keeps a chat hidden from this menu in its place with no query, a waiting one in the first group, and with one searches it as a chat that is not hidden, its prompts and its twins aside, listing it when it does not match', () => {
    // Hidden with no prompt, beside a hidden chat of its project and name: either rule would drop or fold a hidden chat.
    const gone = { ...PLAIN[3]!, prompts: 0 };
    const twin: MenuChat = { ...PLAIN[3]!, id: uid(40), kind: 'hidden', state: '', prompts: 2, hiddenAt: MENU_AT - M };
    const rows = [...PLAIN.slice(0, 3), { ...gone, kind: 'hidden' as const, state: '' as const, hiddenAt: MENU_AT }, twin];
    const props = menuProps({ open: 1, seat: 'full', answer: { at: MENU_AT, hiddenWindowDays: 7, rows }, failure: '', hereId: HERE, switchedFrom: '', hiddenHere: new Map([[uid(4), { chat: gone, after: uid(3) }]]), outcome: null, busy: '', acked: 0, wheel: 0, listed: 1 }, new MenuKeys());
    expect(text(menuList(props, ''))).toEqual(['2 Stock sync []', '# waiting for you', '1 Invoice export []', '# shop', '0 Checkout retry design []', '3 Echo cancellation notes []']);
    const list = menuList(props, 'canc');
    expect([text(list), list.found, list.hidden]).toEqual([['3 Echo cancellation notes [5,6,7,8]', '# hidden in the last 7 days', '4 Echo cancellation notes [5,6,7,8]'], 0, 2]);
    const unmatched = menuList(props, 'stock');
    expect([text(unmatched), unmatched.found, unmatched.hidden]).toEqual([['2 Stock sync [0,1,2,3,4]', '3 Echo cancellation notes []'], 1, 1]);
    // Hidden while it waited on its person: it stays in the first group.
    const waited = menuProps({ open: 1, seat: 'full', answer: { at: MENU_AT, hiddenWindowDays: 7, rows: [PLAIN[0]!, { ...PLAIN[1]!, kind: 'hidden', state: '', hiddenAt: MENU_AT }, PLAIN[2]!] }, failure: '', hereId: HERE, switchedFrom: '', hiddenHere: new Map([[uid(2), { chat: PLAIN[1]!, after: uid(1) }]]), outcome: null, busy: '', acked: 0, wheel: 0, listed: 1 }, new MenuKeys());
    expect(text(menuList(waited, ''))).toEqual(['2 Stock sync []', '# waiting for you', '1 Invoice export []', '# shop', '0 Checkout retry design []']);
  });

  it.each<[string, number, number, string[]]>([
    ['a chat blocked before its first prompt in a group of its own', 0, 3, ['# waiting for you', '1 Invoice export []', '# waiting at a startup prompt', '0 Folder trust []']],
    ['a chat blocked after one prompt with the chats waiting for you', 1, 3, ['# waiting for you', '0 Folder trust []', '1 Invoice export []']],
    ['the startup group alone where every waiting chat holds no prompt', 0, 0, ['# waiting at a startup prompt', '0 Folder trust []', '1 Invoice export []']],
  ])('lists %s', (_, startupPrompts, askingPrompts, lines) => {
    const blocked = (n: number, name: string, prompts: number): MenuChat => ({ ...chatOf(n, 'live', name, M), state: 'blocked', prompts });
    expect(text(menuList(propsOf([blocked(50, 'Folder trust', startupPrompts), blocked(51, 'Invoice export', askingPrompts)]), ''))).toEqual(lines);
  });

  it.each<[string, string, MenuChat[], string[]]>([
    ['a live chat named by the word above a resumable one matched at a later word, whatever their ages', 'rel',
      [chatOf(60, 'resume', 'Proxy reload trace', M), chatOf(61, 'live', 'Relocation plan', 30 * D)], ['Relocation plan', 'Proxy reload trace']],
    ['a match at the name\'s first character above one at a later word', 'rel',
      [chatOf(60, 'resume', 'Proxy reload trace', M), chatOf(61, 'resume', 'Release notes for the spring launch', 9 * D)], ['Release notes for the spring launch', 'Proxy reload trace']],
    ['an unbroken run above a gapped match', 'rel',
      [chatOf(60, 'resume', 'Revenue ledger', M), chatOf(61, 'resume', 'Relay notes', 9 * D)], ['Relay notes', 'Revenue ledger']],
    ['an unbroken run inside a word above letters each opening a word', 'log',
      [chatOf(60, 'resume', 'Fix lint on gate', M), chatOf(61, 'resume', 'Fix backlog', 9 * D)], ['Fix backlog', 'Fix lint on gate']],
    ['a name match above a match in the project alone', 'shop',
      [chatOf(60, 'resume', 'Invoice', M, 'shop'), chatOf(61, 'resume', 'Fix shop banner', 9 * D)], ['Fix shop banner', 'Invoice']],
    ['on equal score a live chat first', 'notes',
      [chatOf(60, 'resume', 'Notes ab', M), chatOf(61, 'live', 'Notes abcdef', 9 * D)], ['Notes abcdef', 'Notes ab']],
    ['then the shorter name', 'notes',
      [chatOf(60, 'resume', 'Notes abc', M), chatOf(61, 'resume', 'Notes ab', 9 * D)], ['Notes ab', 'Notes abc']],
    ['then the more recently active', 'notes',
      [chatOf(60, 'resume', 'Notes ab', 9 * D), chatOf(61, 'resume', 'Notes cd', M)], ['Notes cd', 'Notes ab']],
  ])('ranks %s', (_, query, rows, names) => {
    expect(menuList(propsOf(rows), query).lines.map((line) => (line.kind === 'row' ? line.row[4] : `# ${line.text}`))).toEqual(names);
  });

  it('shows the loose matches under their own line only when no chat matches tightly and no hidden chat matches, the header counting them', () => {
    const benchmark = PLAIN[8]!;
    const session = HIDDEN.find((chat) => chat.id === uid(30))!;
    const loose = menuList(propsOf([benchmark]), 'echo');
    const beside = menuList(propsOf([benchmark, session]), 'echo');
    expect([text(loose), loose.found, text(beside), beside.found, beside.hidden]).toEqual([
      ['# loose matches', '0 Benchmark the importer [1,3,4,17]'], 1, ['# hidden in the last 7 days', '1 Echo test session [0,1,2,3]'], 0, 1,
    ]);
  });

  it('counts a folded row as the chats it stands for', () => {
    const list = menuList(propsOf([chatOf(60, 'resume', 'Proxy notes', 9 * D), chatOf(61, 'resume', 'proxy NOTES', M), chatOf(62, 'live', 'Proxy notes', D)]), 'proxy');
    expect([text(list), list.found]).toEqual([['1 Proxy notes [0,1,2,3,4]', '0 proxy NOTES [0,1,2,3,4]'], 3]);
  });

  const fresh = (project: string, at: number): MenuChat => ({ ...PLAIN[5 + at]!, project, cwd: `/srv/${project}` });
  it.each<[string, MenuChat[], string[]]>([
    ['with no calling chat among the rows, no line before the first group', [PLAIN[1]!, PLAIN[5]!, PLAIN[8]!, PLAIN[11]!, fresh('alpha', 0), fresh('alpha', 1), fresh('beta', 0), chatOf(60, 'resume', 'Nightly report', D, 'ops'), fresh('gamma', 2)], [
      '# waiting for you', 'Invoice export · shop · column',
      '# new chat in', 'new chat · shop · label',
      '# lab', 'Benchmark the importer · lab · head', 'new chat · lab · head',
      '# new chat in', 'new chat · alpha · label', 'new chat · beta · label',
      '# ops', 'Nightly report · ops · head',
      '# new chat in', 'new chat · gamma · label',
    ]],
    ['with the calling chat its project\'s only chat, that project left with its new-chat row', [PLAIN[2]!, PLAIN[5]!, PLAIN[8]!, PLAIN[11]!], [
      'Stock sync · shop · column',
      '# new chat in', 'new chat · shop · label',
      '# lab', 'Benchmark the importer · lab · head', 'new chat · lab · head',
    ]],
    ['with the calling chat waiting for its person, listed once, first', [PLAIN[1]!, { ...PLAIN[2]!, state: 'blocked' }, PLAIN[5]!, PLAIN[8]!], [
      'Stock sync · shop · column',
      '# waiting for you', 'Invoice export · shop · column',
      '# new chat in', 'new chat · shop · label',
      '# lab', 'Benchmark the importer · lab · head',
    ]],
    ['with the calling chat hidden, the list as without it', [PLAIN[1]!, { ...PLAIN[2]!, kind: 'hidden', state: '', hiddenAt: MENU_AT - M }, PLAIN[5]!, PLAIN[8]!], [
      '# waiting for you', 'Invoice export · shop · column',
      '# new chat in', 'new chat · shop · label',
      '# lab', 'Benchmark the importer · lab · head',
    ]],
  ])('names the project of a chat lifted out of it, and draws the projects holding nothing but their new-chat row under one line per run of them, %s', (_, rows, lines) => {
    const props = propsOf(rows);
    expect(menuList(props, '').lines.map((line) => (line.kind === 'row' ? `${line.row[4]} · ${props.projects[line.row[3]]} · ${line.projectAt}` : `# ${line.text}`))).toEqual(lines);
  });
});
