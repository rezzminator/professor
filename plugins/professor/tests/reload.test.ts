import { describe as suite, expect, it } from 'vitest';
import { failedPlugins, killedPlugin, killNames, killsBack, noteDue, readSignal, reloadAction, reloadKillRepeated, reloadOutgrown, reloadScope, reloadSignalPath, ReloadWatch, signalText } from '../plugins/professor/src/reload.ts';

suite('reload signal file', () => {
  it.each([
    ['/u', '/u/.local/state/professor/reload.json'],
    ['/u///', '/u/.local/state/professor/reload.json'],
    ['', undefined],
    [undefined, undefined],
  ])('home %j gives the path %j', (home, path) => {
    expect(reloadSignalPath(home, 'professor')).toBe(path);
  });

  it.each([
    [1791991231123, '5f0c2a', '{"at":1791991231123,"by":"5f0c2a"}\n'],
    [1791991231123, undefined, '{"at":1791991231123}\n'],
  ])('writes the moment %j and the session %j as %j', (at, session, text) => {
    expect(signalText(at, session)).toBe(text);
  });

  it.each([
    ['{"at":1791991231123,"by":"5f0c2a"}\n', { at: 1791991231123, by: '5f0c2a' }],
    ['{"at":1791991231123}', { at: 1791991231123 }],
    ['{"at":1791991231123,"by":7}', { at: 1791991231123 }],
    ['', { problem: 'not JSON: Unexpected end of JSON input' }],
    ['[1791991231123]', { problem: 'not an object with a numeric "at"' }],
    ['null', { problem: 'not an object with a numeric "at"' }],
    ['{"at":"1791991231123"}', { problem: 'not an object with a numeric "at"' }],
    ['{"at":null}', { problem: 'not an object with a numeric "at"' }],
  ])('reads %j as %j', (text, signal) => {
    expect(readSignal(text)).toEqual(signal);
  });
});

suite('reload scope', () => {
  it.each([
    [undefined, 'all'],
    ['all', 'all'],
    ['self', 'self'],
    ['others', { problem: 'scope must be "all" or "self", got "others"' }],
    [7, { problem: 'scope must be "all" or "self", got 7' }],
  ])('reads %j as %j', (input, scope) => {
    expect(reloadScope(input)).toEqual(scope);
  });
});

suite('reload watch', () => {
  it.each([
    [999, undefined],
    [1000, undefined],
    [1001, 'signal'],
    [undefined, undefined],
  ])('a chat that loaded its plugins at 1000 meets a signal of %j: reloads for %j', (signal, cause) => {
    expect(new ReloadWatch(1000).take(signal)).toBe(cause);
  });

  it('answers one signal once, and the next signal again', () => {
    const watch = new ReloadWatch(1000);
    expect([watch.take(2000), watch.take(2000), watch.take(2001), watch.take(2001)]).toEqual(['signal', undefined, 'signal', undefined]);
  });

  it('counts a reload from anywhere: a signal older than it is not due, a newer one is', () => {
    const watch = new ReloadWatch(1000);
    watch.loaded(3000);
    expect([watch.take(2999), watch.take(3000), watch.take(3001)]).toEqual([undefined, undefined, 'signal']);
  });

  it('never moves back: an older reload does not make an answered signal due again', () => {
    const watch = new ReloadWatch(1000);
    expect(watch.take(2000)).toBe('signal');
    watch.loaded(1500);
    expect(watch.take(2000)).toBe(undefined);
  });

  it("answers the chat's own ask once, with or without a signal, and names a due signal as the cause over it", () => {
    const watch = new ReloadWatch(1000);
    watch.askSelf();
    expect([watch.take(undefined), watch.take(undefined)]).toEqual(['self', undefined]);
    watch.askSelf();
    expect([watch.take(900), watch.take(900)]).toEqual(['self', undefined]);
    watch.askSelf();
    expect([watch.take(2000), watch.take(2000)]).toEqual(['signal', undefined]);
  });

  it("answers a kill's ask once, gives it back with a reload that did not run, and drops it at a reload from anywhere", () => {
    const watch = new ReloadWatch(1000);
    watch.askKill(1500);
    expect([watch.killedAt, watch.take(undefined), watch.take(undefined)]).toEqual([1500, 'kill', undefined]);
    watch.askKill(1600);
    expect(watch.take(undefined)).toBe('kill');
    watch.giveBack();
    expect(watch.take(undefined)).toBe('kill');
    watch.askKill(1700);
    watch.loaded(1800);
    expect(watch.take(undefined)).toBe(undefined);
    watch.askKill(1900);
    expect(watch.take(undefined)).toBe('kill');
    watch.loaded(2000);
    watch.giveBack();
    expect(watch.take(undefined)).toBe(undefined);
  });

  it.each([
    // The same worker, or one that cannot be told from it: what newly failed, and nothing while a reload ran.
    [undefined, ['a'], 900, undefined],
    [null, ['a'], 900, undefined],
    ['x', ['a'], 900, undefined],
    [{ failed: 'b', reloading: false, age: 1000 }, ['a'], 900, undefined],
    [{ failed: [], age: 1000 }, ['a'], 1000, undefined],
    [{ failed: [], reloading: false }, ['a'], 900, 'a'],
    [{ failed: [], reloading: false, age: 1000 }, ['a'], 1000, 'a'],
    [{ failed: ['a'], reloading: false, age: 1000 }, ['a', 'b'], 1000, 'b'],
    [{ failed: ['a'], reloading: false, age: 1000 }, ['a'], 1000, undefined],
    [{ failed: ['a'], reloading: false }, ['a'], 900, undefined],
    [{ failed: [], reloading: true, age: 1000 }, ['a'], 1000, undefined],
    [{ failed: [], reloading: true }, ['a'], 900, undefined],
    // A worker younger than the noted one replaced it: a reload hides nothing, and a plugin failed before may be the one.
    [{ failed: [], reloading: true, age: 1000 }, ['a'], 999, 'a'],
    [{ failed: ['a'], reloading: false, age: 1000 }, ['a', 'b'], 999, 'b'],
    [{ failed: ['a'], reloading: false, age: 1000 }, ['a'], 999, 'a'],
    [{ failed: ['a', 'b'], reloading: true, age: 1000 }, ['a', 'b'], 999, 'a or b'],
    [{ failed: [], reloading: false, age: 1000 }, ['a', 'b'], 999, 'a or b'],
    [{ failed: ['a'], reloading: false, age: 1000 }, [], 999, undefined],
  ])('with the note %j and %j failed now, a worker %j ms old takes %j as ended with the one before', (note, failed, age, killed) => {
    expect(killedPlugin(note, failed, age)).toBe(killed);
  });

  it.each([
    [undefined, true],
    [{ failed: ['a'], reloading: false, age: 1000 }, false],
    [{ failed: ['a'], reloading: false, age: 501 }, false],
    [{ failed: ['a'], reloading: false, age: 500 }, true],
    [{ failed: ['a'], reloading: false, age: 1001 }, true],
    [{ failed: ['a'], reloading: false }, true],
    [{ failed: [], reloading: false, age: 1000 }, true],
    [{ failed: ['a'], reloading: true, age: 1000 }, true],
  ])('a worker 1000 ms old, plugin a failed, writes over the note %j: %j', (note, due) => {
    expect(noteDue(note, { failed: ['a'], reloading: false, age: 1000 })).toBe(due);
  });

  it('takes a kill as answered once Claude Code lists every plugin it may have ended as enabled', () => {
    const list = [{ name: 'a', state: 'enabled' }, { name: 'b', state: 'enabled' }, { name: 'c', state: 'failed' }, { name: 'a c', state: 'disabled' }];
    expect([[], ['a'], ['a', 'b'], ['a or b'], ['a or c'], ['a', 'c'], ['a c'], ['gone']].map((culprits) => killsBack(culprits, list))).toEqual([false, true, true, true, false, false, false, false]);
    expect([killsBack(['a'], undefined), killNames('a or b'), killNames('a')]).toEqual([false, ['a', 'b'], ['a']]);
  });

  it('reads the failed plugins off the list, each once, and an absent list as unread', () => {
    const row = (name: string, state: string) => ({ name, scope: 'user', state });
    expect([failedPlugins([row('a', 'failed'), row('b', 'enabled'), row('c', 'disabled'), row('a', 'failed')]), failedPlugins([]), failedPlugins(undefined)]).toEqual([['a'], [], undefined]);
  });

  it("holds a kill's reload for an idle chat's next message, and off the foot like any other", () => {
    expect([reloadAction('kill', false, true, false), reloadAction('kill', true, true, false), reloadAction('kill', false, false, false), reloadAction('kill', false, false, true)]).toEqual(['wait', 'reload', 'reload', 'hold']);
  });

  it('takes a reload made under 10 minutes ago as repeated, and anything but a finite number as no record', () => {
    expect([599_999, 600_000].map((age) => reloadKillRepeated(1000, 1000 + age))).toEqual([true, false]);
    expect([undefined, 'x', Number.NaN].map((stored) => reloadKillRepeated(stored, 1000))).toEqual([false, false, false]);
  });

  it('takes a reload given back again at the next look, unless a reload was counted meanwhile', () => {
    const watch = new ReloadWatch(1000);
    expect(watch.take(2000)).toBe('signal');
    expect(watch.giveBack()).toBe(true);
    expect([watch.take(2000), watch.take(2000)]).toEqual(['signal', undefined]);
    watch.askSelf();
    expect(watch.take(undefined)).toBe('self');
    watch.giveBack();
    expect([watch.take(undefined), watch.take(undefined)]).toEqual(['self', undefined]);
    expect(watch.take(3000)).toBe('signal');
    watch.loaded(3500);
    expect(watch.giveBack()).toBe(false);
    expect(watch.take(3000)).toBe(undefined);
  });
});

suite('reload action', () => {
  it.each([
    ['signal', false, false, false, 'reload'],
    ['signal', true, true, false, 'reload'],
    ['self', false, true, false, 'reload'],
    ['signal', false, true, false, 'wait'],
    ['signal', false, true, true, 'wait'],
    ['signal', false, false, true, 'hold'],
    ['signal', true, true, true, 'hold'],
    ['self', false, false, true, 'hold'],
    ['self', false, true, true, 'hold'],
  ] as const)('a due %s, busy %j, idle %j, off the foot %j: %s', (cause, busy, idle, offFoot, action) => {
    expect(reloadAction(cause, busy, idle, offFoot)).toBe(action);
  });

  it.each([
    [[], false],
    [[undefined], false],
    [[{}], false],
    [[null], false],
    [[{ agentId: '' }], false],
    [[{ isScrolledBack: false }], false],
    [[{ isScrolledBack: true }], true],
    [[{ agentId: 'a1' }], true],
    [[{ agentId: 'a1', isScrolledBack: false }], true],
    [[{ isScrolledBack: true }, { isScrolledBack: false }], false],
    [[{ isScrolledBack: true }, undefined], false],
  ])('the views %j leave the main transcript off its foot: %j', (views, offFoot) => {
    const watch = new ReloadWatch(1000);
    for (const view of views) watch.seen(view);
    expect(watch.isOffFoot()).toBe(offFoot);
  });
});

suite('reloadOutgrown', () => {
  const need = (range: string) => ({ plugin: 'professor', version: '0.2.2', range });
  it.each([
    ['one below the minimum', '2.1.334', '>=2.1.335', true],
    ['at the minimum', '2.1.335', '>=2.1.335', false],
    ['one above the minimum', '2.1.336', '>=2.1.335', false],
    ['a lower minor', '2.0.999', '>=2.1.335', true],
    ['a higher major', '3.0.0', '>=2.1.335', false],
    ['numeric, not text, per segment', '2.1.99', '>=2.1.335', true],
    ['a dev build below', '2.1.334-dev', '>=2.1.335', true],
    ['a dev build at the minimum', '2.1.335-dev', '>=2.1.335', false],
    ['a range form it cannot read', '2.1.1', '^2.1.335', false],
    ['a bare version range', '2.1.1', '2.1.335', false],
    ['an unparseable build', 'next', '>=2.1.335', false],
    ['no build', undefined, '>=2.1.335', false],
  ])('%s: build %s against %s blocks %s', (_name, base, range, blocked) => {
    expect(reloadOutgrown(base, [need(range)])).toEqual(blocked ? [need(range)] : []);
  });

  it('names only the plugins whose minimum is above the build', () => {
    const old = { plugin: 'a', version: '1.0.0', range: '>=2.1.331' };
    const high = { plugin: 'b', version: '2.0.0', range: '>=2.1.400' };
    expect(reloadOutgrown('2.1.335', [old, high])).toEqual([high]);
  });
});
