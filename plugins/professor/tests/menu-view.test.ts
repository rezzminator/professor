import { describe, expect, it } from 'vitest';
import { menuFrame, menuKey, menuViewStart, type MenuView } from '../plugins/professor/src/menu-keys.ts';
import { MenuKeys, menuProps, type MenuProps, type MenuPropsInput } from '../plugins/professor/src/menu-props.ts';
import { menuAge, menuScreen, menuView, type MenuSpan } from '../plugins/professor/src/menu-view.ts';
import { cells } from '../plugins/professor/src/text.ts';
import type { MenuChat } from '../plugins/professor/src/door.ts';
import { bigFleet, HERE, MENU_ANSWER, MENU_AT, PLAIN, uid } from './menu-scene.ts';

const build = (change: Partial<MenuPropsInput> = {}): MenuProps => menuProps({
  open: 1, seat: 'full', answer: { at: MENU_AT, hiddenWindowDays: 7, rows: MENU_ANSWER.rows }, failure: '', hereId: HERE, switchedFrom: '', hiddenHere: new Map(), outcome: null, busy: '', acked: 0, wheel: 0, listed: 1, ...change,
}, new MenuKeys());
const FLEET = build();
const WAIT = build({ answer: undefined });
const SIZES = [[149, 52], [80, 24], [40, 8]] as const;
const typed = (query: string, props: MenuProps = FLEET): MenuView => [...query].reduce((view, key) => menuKey(view, { key }, menuFrame(props, view, 24), MENU_AT).view, menuViewStart(props));
const lines = (props: MenuProps, view: MenuView, [columns, rows]: readonly [number, number], still = false) => menuScreen(menuFrame(props, view, rows), view, { columns, rows }, MENU_AT, still);
const textOf = (line: readonly MenuSpan[]) => line.map((span) => span.text).join('');

/** The screen as text, each row trimmed, a run of blank rows as one line naming its count; every row held to the width. */
function screen(props: MenuProps, view: MenuView, size: readonly [number, number]): string {
  const drawn = lines(props, view, size).map(textOf);
  expect(drawn.length).toBe(size[1]);
  expect(drawn.filter((line) => cells(line) > size[0])).toEqual([]);
  const out: string[] = [];
  let blank = 0;
  for (const line of drawn.map((each) => each.trimEnd())) {
    if (line === '') { blank += 1; continue; }
    if (blank > 0) out.push(blank === 1 ? '' : `(${blank} blank rows)`);
    blank = 0;
    out.push(line);
  }
  if (blank > 0) out.push(`(${blank} blank rows)`);
  return `\n${out.join('\n')}\n`;
}

describe('menu screens', () => {
  it('draws the fleet with no query at 149×52', () => {
    expect(screen(FLEET, menuViewStart(FLEET), SIZES[0])).toMatchInlineSnapshot(`
      "
       ⌕ type to search                       8 chats · 1 working · 1 waiting for you

       ❯ ● Stock sync                                  shop  here            29p   4m
       waiting for you
         ◆ Invoice export                              shop        codex      3p   2m
       shop
         ⠋ Checkout retry design                                              8p  now
         ● Echo cancellation notes                                           12p   1h
         ↻ Old pricing notes                                                 16p  18d
         ✦ new chat   claude · codex · opencode
       lab
         ↻ Benchmark the importer                                             3p   4m
         ↻ Echo server rewrite                                     opencode   5p   3d
         ↻ untitled                                                           2p   5d
         ✦ new chat   claude
      (36 blank rows)
       ↑↓ move   ⏎ stay here   ^L refresh   esc close
      "
    `);
  });
  it('draws the fleet with no query at 80×24', () => {
    expect(screen(FLEET, menuViewStart(FLEET), SIZES[1])).toMatchInlineSnapshot(`
      "
       ⌕ type to search                       8 chats · 1 working · 1 waiting for you

       ❯ ● Stock sync                                  shop  here            29p   4m
       waiting for you
         ◆ Invoice export                              shop        codex      3p   2m
       shop
         ⠋ Checkout retry design                                              8p  now
         ● Echo cancellation notes                                           12p   1h
         ↻ Old pricing notes                                                 16p  18d
         ✦ new chat   claude · codex · opencode
       lab
         ↻ Benchmark the importer                                             3p   4m
         ↻ Echo server rewrite                                     opencode   5p   3d
         ↻ untitled                                                           2p   5d
         ✦ new chat   claude
      (8 blank rows)
       ↑↓ move   ⏎ stay here   ^L refresh   esc close
      "
    `);
  });
  it('draws the fleet with no query at 40×8', () => {
    expect(screen(FLEET, menuViewStart(FLEET), SIZES[2])).toMatchInlineSnapshot(`
      "
       ⌕ type to search               8 chats
       ❯ ● Stock sync          here  29p   4m
       waiting for you
         ◆ Invoice export             3p   2m
       shop
         ⠋ Checkout retry de…         8p  now

       ⏎ stay here   ^L refresh   esc close
      "
    `);
  });

  it('draws a query with hidden matches at 149×52', () => {
    expect(screen(FLEET, typed('echo'), SIZES[0])).toMatchInlineSnapshot(`
      "
       ⌕ echo▏                                                     2 chats · 2 hidden

       ❯ ● Echo cancellation notes                        shop            12p      1h
         ↻ Echo server rewrite                            lab   opencode   5p      3d
       hidden in the last 7 days
         ◌ Echo cancellation draft                        shop             2p  5h ago
         ◌ Echo test session ×3                           lab              4p  2d ago
      (44 blank rows)
       ↑↓ move   ⏎ switch   ^K hide   ^U clear   esc close
      "
    `);
  });
  it('draws a query with hidden matches at 80×24', () => {
    expect(screen(FLEET, typed('echo'), SIZES[1])).toMatchInlineSnapshot(`
      "
       ⌕ echo▏                                                     2 chats · 2 hidden

       ❯ ● Echo cancellation notes                        shop            12p      1h
         ↻ Echo server rewrite                            lab   opencode   5p      3d
       hidden in the last 7 days
         ◌ Echo cancellation draft                        shop             2p  5h ago
         ◌ Echo test session ×3                           lab              4p  2d ago
      (16 blank rows)
       ↑↓ move   ⏎ switch   ^K hide   ^U clear   esc close
      "
    `);
  });
  it('draws a query with hidden matches at 40×8', () => {
    expect(screen(FLEET, typed('echo'), SIZES[2])).toMatchInlineSnapshot(`
      "
       ⌕ echo▏             2 chats · 2 hidden
       ❯ ● Echo cancellation no…  12p      1h
         ↻ Echo server rewrite     5p      3d
       hidden in the last 7 days
         ◌ Echo cancellation dr…   2p  5h ago
         ◌ Echo test session ×3    4p  2d ago

       ⏎ switch   ^K hide   esc close
      "
    `);
  });

  it('draws the projects holding nothing but their new-chat row under one line, a folded resumable chat once, and names the project of a waiting chat', () => {
    const fresh = (project: string, at: number): MenuChat => ({ ...PLAIN[5 + at]!, project, cwd: `/srv/${project}` });
    const proxy = (n: number, name: string, ago: number): MenuChat => ({ ...PLAIN[8]!, id: uid(n), name, activity: MENU_AT - ago });
    const rows = [PLAIN[1]!, PLAIN[5]!, PLAIN[8]!, proxy(60, 'Proxy notes', 9 * 86_400_000), proxy(61, 'proxy NOTES', 60_000), PLAIN[11]!, fresh('alpha', 0), fresh('alpha', 1), fresh('beta', 0)];
    const props = build({ answer: { at: MENU_AT, hiddenWindowDays: 7, rows } });
    expect(screen(props, menuViewStart(props), SIZES[1])).toMatchInlineSnapshot(`
      "
       ⌕ type to search                                   4 chats · 1 waiting for you

       waiting for you
       ❯ ◆ Invoice export                                         shop  codex  3p  2m
       new chat in
         ✦ shop   claude
       lab
         ↻ Benchmark the importer                                              3p  4m
         ↻ proxy NOTES ×2                                                      3p  1m
         ✦ new chat   claude
       new chat in
         ✦ alpha   claude · codex
         ✦ beta   claude
      (10 blank rows)
       ↑↓ move   ⏎ switch   ^K hide   ^L refresh   esc close
      "
    `);
  });

  it('keeps a chat hidden from this menu on its row, drawn hidden, the selection on it, the outcome naming no key', () => {
    const rows = MENU_ANSWER.rows.map((chat) => (chat.id === uid(5) ? { ...chat, kind: 'hidden' as const, hiddenAt: MENU_AT } : chat));
    const props = build({ answer: { at: MENU_AT, hiddenWindowDays: 7, rows }, hiddenHere: new Map([[uid(5), { chat: PLAIN[4]!, after: uid(4) }]]), outcome: { at: MENU_AT, text: 'hid Old pricing notes', bad: false } });
    const view = ['down', 'down', 'down', 'down'].reduce((at, key) => menuKey(at, { key }, menuFrame(props, at, 24), MENU_AT).view, menuViewStart(props));
    expect(screen(props, view, SIZES[1])).toMatchInlineSnapshot(`
      "
       ⌕ type to search                       7 chats · 1 working · 1 waiting for you

         ● Stock sync                                  shop  here            29p   4m
       waiting for you
         ◆ Invoice export                              shop        codex      3p   2m
       shop
         ⠋ Checkout retry design                                              8p  now
         ● Echo cancellation notes                                           12p   1h
       ❯ ◌ Old pricing notes                                                 16p  now
         ✦ new chat   claude · codex · opencode
       lab
         ↻ Benchmark the importer                                             3p   4m
         ↻ Echo server rewrite                                     opencode   5p   3d
         ↻ untitled                                                           2p   5d
         ✦ new chat   claude
      (7 blank rows)
       ✓ hid Old pricing notes
       ↑↓ move   ⏎ restore and switch   ^K restore   ^L refresh   esc close
      "
    `);
  });

  it.each(SIZES)('draws no match in one line at %i×%i', (columns, rows) => {
    const drawn = screen(FLEET, typed('zzq'), [columns, rows]);
    expect(drawn).toBe({
      149: `\n ⌕ zzq▏${' '.repeat(65)}0 chats\n\n no chat matches “zzq”\n(48 blank rows)\n ^U clear   esc close\n`,
      80: `\n ⌕ zzq▏${' '.repeat(65)}0 chats\n\n no chat matches “zzq”\n(20 blank rows)\n ^U clear   esc close\n`,
      40: `\n ⌕ zzq▏${' '.repeat(25)}0 chats\n no chat matches “zzq”\n(5 blank rows)\n ^U clear   esc close\n`,
    }[columns]);
  });

  it.each(SIZES)('draws the first open\'s quiet wait at %i×%i', (columns, rows) => {
    expect(screen(WAIT, menuViewStart(WAIT), [columns, rows])).toBe({
      149: '\n ⌕ type to search\n\n ⠋ asking pfm for your chats…\n(48 blank rows)\n ^L refresh   esc close\n',
      80: '\n ⌕ type to search\n\n ⠋ asking pfm for your chats…\n(20 blank rows)\n ^L refresh   esc close\n',
      40: '\n ⌕ type to search\n ⠋ asking pfm for your chats…\n(5 blank rows)\n ^L refresh   esc close\n',
    }[columns]);
  });
});

describe('menu failures', () => {
  const failures = [
    'pfm is missing: not on PATH or at /u/.local/bin/pfm — /pfm:update installs it',
    'pfm gave no answer within 8 s',
    'pfm is older than this plugin — run /pfm:update',
    'pfm changed since this chat loaded the plugin — type /reload-plugins',
    "pfm's answer is of the wrong shape: answer.rows[3].prompts is not a number",
    'pfm ls: open store: permission denied',
  ];
  it.each(SIZES)('draws each failure of the list in the list, never an empty list, at %i×%i', (columns, rows) => {
    const drawn = failures.map((failure) => { const props = build({ answer: undefined, failure }); return screen(props, menuViewStart(props), [columns, rows]); });
    const failed = (said: string[], rows: number) => `\n ⌕ type to search\n${rows > 8 ? '\n' : ''}${said.join('\n')}\n(${rows - (rows > 8 ? 3 : 2) - said.length} blank rows)\n ^L refresh   esc close\n`;
    expect(drawn).toEqual({
      149: failures.map((failure) => [` ✗ ${failure}`]),
      80: [[' ✗ pfm is missing: not on PATH or at /u/.local/bin/pfm — /pfm:update installs', '   it'], ...failures.slice(1).map((failure) => [` ✗ ${failure}`])],
      40: [
        [' ✗ pfm is missing: not on PATH or at', '   /u/.local/bin/pfm — /pfm:update', '   installs it'],
        [' ✗ pfm gave no answer within 8 s'],
        [' ✗ pfm is older than this plugin — run', '   /pfm:update'],
        [' ✗ pfm changed since this chat loaded', '   the plugin — type /reload-plugins'],
        [" ✗ pfm's answer is of the wrong shape:", '   answer.rows[3].prompts is not a', '   number'],
        [' ✗ pfm ls: open store: permission', '   denied'],
      ],
    }[columns]!.map((said) => failed(said, rows)));
  });

  it.each(SIZES)('draws a refused action on the outcome line over the list at %i×%i', (columns, rows) => {
    const props = { ...FLEET, outcome: { at: MENU_AT, text: 'pfm chat switch: no chat matches 00000000-0000-4000-8000-000000000002', bad: true } };
    const drawn = lines(props, menuViewStart(props), [columns, rows]).map(textOf);
    const clean = lines(FLEET, menuViewStart(FLEET), [columns, rows]).map(textOf);
    expect(drawn.filter((_, at) => at !== rows - 2)).toEqual(clean.filter((_, at) => at !== rows - 2));
    expect(drawn[rows - 2]).toBe(columns > 40 ? ' ✗ pfm chat switch: no chat matches 00000000-0000-4000-8000-000000000002' : ' ✗ pfm chat switch: no chat matches 00…');
  });

  it('keeps the outcome while the selection moves, and clears it at a query edit or an action', () => {
    const props = build({ outcome: { at: MENU_AT, text: 'hid Old pricing notes', bad: false } });
    const press = (view: MenuView, key: string) => menuKey(view, { key }, menuFrame(props, view, 24), MENU_AT + 1).view;
    const outcome = (view: MenuView, shown = props) => textOf(lines(shown, view, [80, 24])[22]!);
    const moved = press(menuViewStart(props), 'down');
    const edited = press(press(moved, 'e'), 'backspace');
    const acted = press(moved, 'return');
    expect([outcome(menuViewStart(props)), outcome(moved), outcome(edited), outcome(acted, { ...props, acked: 1 })]).toEqual([' ✓ hid Old pricing notes', ' ✓ hid Old pricing notes', '', '']);
  });

  it('shows the sign of an ask the person waits on, an opening painted from a held answer or ^L, until a list ends, and says when asking paused', () => {
    const held = build({ listed: 0 });
    const outcome = (shown: MenuProps, view: MenuView) => textOf(lines(shown, view, [80, 24])[22]!);
    const refreshed = menuKey(menuViewStart(FLEET), { key: 'l', ctrl: true }, menuFrame(FLEET, menuViewStart(FLEET), 24), MENU_AT).view;
    expect([
      outcome(held, menuViewStart(held)), outcome(FLEET, menuViewStart(held)), outcome(FLEET, menuViewStart(FLEET)),
      outcome(FLEET, refreshed), outcome(build({ listed: 2 }), refreshed), outcome(FLEET, { ...menuViewStart(FLEET), paused: true }),
    ]).toEqual([' ⠋ asking pfm…', '', '', ' ⠋ asking pfm…', '', ' paused · any key refreshes']);
  });

  it.each(SIZES)('says in a seat that is not full how to give the menu the keys at %i×%i', (columns, rows) => {
    const props = { ...FLEET, seat: 'dock' };
    const drawn = lines(props, menuViewStart(props), [columns, rows]).map(textOf);
    expect(drawn.filter((_, at) => at !== rows - 2)).toEqual(lines(FLEET, menuViewStart(FLEET), [columns, rows]).map(textOf).filter((_, at) => at !== rows - 2));
    expect(drawn[rows - 2]).toBe(columns > 40 ? ' click the menu to give it the keys · esc closes it' : ' click the menu for its keys');
  });
});

describe('menu rows', () => {
  it.each<[number, string]>([[-1, ''], [0, 'now'], [59, 'now'], [60, '1m'], [3_599, '59m'], [3_600, '1h'], [86_399, '23h'], [86_400, '1d'], [31_535_999, '364d'], [31_536_000, '1y']])('writes an age of %i s as %j', (seconds, age) => {
    expect(menuAge(seconds)).toBe(age);
  });

  it('draws a name of 200 characters and a name in wide characters cut to the width, the columns right of it held', () => {
    const long = { ...PLAIN[0]!, name: `Checkout ${'retry '.repeat(40)}`.slice(0, 200) };
    const wide = { ...PLAIN[2]!, name: '在庫同期の設計と移行計画について話し合う長いチャット' };
    const props = build({ answer: { at: MENU_AT, hiddenWindowDays: 7, rows: [long, wide] } });
    // At 149 columns the list holds to 100: the counts and ages sit beside the names, not across the window. The wide
    // name is the calling chat's, first with its project in the column, which drops first at 40.
    expect([149, 80, 40].map((columns) => lines(props, menuViewStart(props), [columns, 8]).slice(1, 4).map(textOf))).toEqual([
      [' ❯ ● 在庫同期の設計と移行計画について話し合う長いチャット                      shop  here  29p   4m', ' shop', '   ⠋ Checkout retry retry retry retry retry retry retry retry retry retry retry re…         8p  now'],
      [' ❯ ● 在庫同期の設計と移行計画について話し合う長いチャット  shop  here  29p   4m', ' shop', '   ⠋ Checkout retry retry retry retry retry retry retry retry …         8p  now'],
      [' ❯ ● 在庫同期の設計と…   here  29p   4m', ' shop', '   ⠋ Checkout retry re…         8p  now'],
    ]);
  });

  it('draws the selection, the matched characters, each glyph in its theme key, and holds the spinner still under reduced motion', () => {
    const view = typed('chk');
    const first = lines(FLEET, view, [80, 24])[2]!;
    expect(first).toEqual([
      { text: ' ' }, { text: '❯ ', style: { color: 'suggestion' } }, { text: '⠋', style: { color: 'claude' } }, { text: ' ' },
      { text: 'Ch', style: { bold: true, color: 'claude' } }, { text: 'ec', style: { bold: true } }, { text: 'k', style: { bold: true, color: 'claude' } }, { text: 'out retry design', style: { bold: true } },
      { text: ' '.repeat(40) }, { text: 'shop', style: { dimColor: true } }, { text: '  ' }, { text: '8p', style: { dimColor: true } }, { text: '  ' }, { text: 'now', style: { dimColor: true } },
    ]);
    expect([lines(FLEET, { ...view, frame: 1 }, [80, 24])[2]![2], lines(FLEET, { ...view, frame: 1 }, [80, 24], true)[2]![2]]).toEqual([{ text: '⠙', style: { color: 'claude' } }, { text: '⠿', style: { color: 'claude' } }]);
    const glyphs = lines(FLEET, menuViewStart(FLEET), [80, 24]).slice(2, 16).map((line) => line.find((span) => /^[●◆↻✦◌⠋]$/u.test(span.text)) ?? null).map((span) => span && `${span.text} ${span.style?.color}`);
    expect(glyphs).toEqual(['● success', null, '◆ warning', null, '⠋ claude', '● success', '↻ inactive', '✦ suggestion', null, '↻ inactive', '↻ inactive', '↻ inactive', '✦ suggestion', null]);
  });

  it.each<[string, string[], string[]]>([
    ['a live chat', ['down'], [' ↑↓ move   ⏎ switch   ^K hide   ^L refresh   esc close', ' ⏎ switch   ^K hide   esc close']],
    ['the calling chat', ['up'], [' ↑↓ move   ⏎ stay here   ^L refresh   esc close', ' ⏎ stay here   ^L refresh   esc close']],
    ['a new-chat row', ['down', 'down', 'down', 'down', 'down'], [' ↑↓ move   ←→ engine   ⏎ start   ^L refresh   esc close', ' ←→ engine   ⏎ start   esc close']],
    ['an armed live chat', ['down', 'ctrl+k'], [' ↑↓ move   ⏎ switch   ^K again ends it   ^L refresh   esc close', ' ⏎ switch   ^K again ends it']],
    ['a hidden search result', ['t', 'e', 's', 't'], [' ↑↓ move   ⏎ restore and switch   ^K restore   ^U clear   esc close', ' ⏎ restore and switch   ^K restore']],
  ])('names the keys that apply to %s', (_, keys, footer) => {
    const view = keys.reduce((at, key) => menuKey(at, key === 'ctrl+k' ? { key: 'k', ctrl: true } : { key }, menuFrame(FLEET, at, 24), MENU_AT).view, menuViewStart(FLEET));
    expect([80, 40].map((columns) => textOf(lines(FLEET, view, [columns, 24])[23]!))).toEqual(footer);
  });
});

describe('menu tree bounds', () => {
  type Node = { type: string; props: Record<string, unknown>; children: unknown[] };
  const el = {
    Box: (props: Record<string, unknown>) => ({ type: 'Box', props: { ...props, children: undefined }, children: ([] as unknown[]).concat(props.children ?? []) }),
    Text: (props: Record<string, unknown>) => ({ type: 'Text', props: { ...props, children: undefined }, children: ([] as unknown[]).concat(props.children ?? []) }),
  };
  const measure = (node: unknown, depth = 1): { nodes: number; depth: number } => {
    if (typeof node !== 'object' || node === null) return { nodes: 0, depth: depth - 1 };
    return (node as Node).children.reduce<{ nodes: number; depth: number }>((sum, child) => {
      const inner = measure(child, depth + 1);
      return { nodes: sum.nodes + inner.nodes, depth: Math.max(sum.depth, inner.depth) };
    }, { nodes: 1, depth });
  };
  it.each<[number, number, string, number, number]>([[149, 52, 'chat 1', 349, 27_529], [300, 200, 'chat 1', 874, 69_155], [149, 52, '', 199, 16_965], [2_000, 2_000, '', 743, 63_715]])('holds the drawn tree of 2,000 chats named in 200 characters within the engine\'s bounds at %i×%i searching %j', (columns, rows, query, wantNodes, wantChars) => {
    const props = build({ answer: { at: MENU_AT, hiddenWindowDays: 7, rows: bigFleet(2_000, 500, 200) } });
    const tree = menuView(el as never, lines(props, typed(query, props), [columns, rows]));
    const { nodes, depth } = measure(tree);
    expect([nodes <= 20_000, depth <= 32, JSON.stringify(tree).length <= 100_000]).toEqual([true, true, true]);
    expect([nodes, depth, JSON.stringify(tree).length]).toEqual([wantNodes, 3, wantChars]);
  });

  it('draws a line as one Text of its spans and a run of blank rows as one Box of its height', () => {
    const tree = menuView(el as never, [[{ text: ' a' }], [], [], [{ text: 'b', style: { dimColor: true } }], []]);
    expect(JSON.parse(JSON.stringify(tree))).toEqual({ type: 'Box', props: { flexDirection: 'column' }, children: [
      { type: 'Text', props: { wrap: 'truncate-end' }, children: [' a'] },
      { type: 'Box', props: { height: 2 }, children: [] },
      { type: 'Text', props: { wrap: 'truncate-end' }, children: [{ type: 'Text', props: { dimColor: true }, children: ['b'] }] },
      { type: 'Box', props: { height: 1 }, children: [] },
    ] });
  });

  it('leaves the last list lines blank where every letter of a long query lands apart in 400 names', () => {
    const spread = 'a-b-c-d-e-f-g-h-i-j-k-l-m-n-o-p-q-r-s-t-u-v-w-x-y-z-'.repeat(4);
    const rows = Array.from({ length: 400 }, (_, i) => ({ ...PLAIN[4]!, id: `00000000-0000-4000-8000-${String(20_000 + i).padStart(12, '0')}`, name: `${i} ${spread}`.slice(0, 200) }));
    const props = build({ answer: { at: MENU_AT, hiddenWindowDays: 7, rows } });
    const drawn = lines(props, typed('abcdefghijklmnopqrstuvwxyz', props), [2_000, 2_000]);
    const tree = menuView(el as never, drawn);
    const { nodes, depth } = measure(tree);
    expect([nodes <= 20_000, depth <= 32, JSON.stringify(tree).length <= 100_000]).toEqual([true, true, true]);
    expect([nodes, depth, JSON.stringify(tree).length, drawn.filter((line) => line.length > 0).length]).toEqual([1_092, 3, 81_446, 36]);
  });
});
