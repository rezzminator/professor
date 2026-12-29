import { describe, expect, it } from 'vitest';
import { causeText, FAILURE_WINDOW_MS, FailureScreen, message, runawayCulprit } from '../plugins/professor/src/failure-screen.ts';

const LOCK = { kind: 'throw', message: 'lock held' } as const;
const SLOW = { kind: 'timeout', message: 'budget spent' } as const;
const runaway = (plugin: string) => ({ kind: 'throw', message: `${plugin} ignored its signal 2 times in a row: a runaway plugin in the hooks worker` });
const ended = (plugin: string) => `professor: Claude Code ended its hooks worker because ${plugin} ignored its abort signal 2 times in a row; every professor hook in flight failed, each written to errors.jsonl`;
const count = (n: number, key: string) => `professor: ${n} more ${n === 1 ? 'failure' : 'failures'} of the same cause within 30 s, each written to errors.jsonl (${key})`;

describe('causeText and message', () => {
  it.each([
    [LOCK, 'throw: lock held'],
    [{ kind: 'timeout' }, 'timeout: engine supplied no failure message'],
  ])('%o reads %s', (failure, expected) => {
    expect(causeText(failure)).toBe(expected);
  });

  it.each([
    [new Error('disk full'), 'disk full'],
    [{ message: 'shaped' }, 'shaped'],
    ['plain', 'plain'],
    [{ message: 3 }, '[object Object]'],
    [null, 'null'],
  ])('message of %o is %s', (error, expected) => {
    expect(message(error)).toBe(expected);
  });
});

describe('runawayCulprit', () => {
  it.each([
    ['some-plugin ignored its signal 2 times in a row: a runaway plugin in the hooks worker', { plugin: 'some-plugin', times: 2 }],
    ['professor@professor ignored its signal 4 times in a row: a runaway plugin in the hooks worker', { plugin: 'professor', times: 4 }],
    ['the hooks worker ended: cache-live-control ignored its signal 12 times in a row', { plugin: 'cache-live-control', times: 12 }],
    ['the hooks worker ended (close code 1006)', undefined],
    ['the hook threw', undefined],
    [undefined, undefined],
  ])('%s names %o', (text, expected) => {
    expect(runawayCulprit({ message: text })).toEqual(expected);
  });
});

describe('FailureScreen', () => {
  it('shows the first failure of a cause, counts the rest of its window whatever their line, and says the count once', () => {
    const screen = new FailureScreen('professor');
    expect(screen.offer(LOCK, 'line of loop a1', 1_000)).toEqual({ show: ['line of loop a1'], opened: 1_000 });
    expect(screen.offer(LOCK, 'line of loop a2', 2_000)).toEqual({ show: [] });
    expect(screen.offer(SLOW, 'slow line', 2_500)).toEqual({ show: ['slow line'], opened: 2_500 });
    expect(screen.offer(LOCK, 'line of agent a3', 1_000 + FAILURE_WINDOW_MS - 1)).toEqual({ show: [] });
    expect(screen.close(LOCK, 1_000)).toBe(count(2, 'throw: lock held'));
    expect(screen.close(SLOW, 2_500)).toBeUndefined();
    // A closed window opens afresh with the failure's own line.
    expect(screen.offer(LOCK, 'line of loop a4', 40_000)).toEqual({ show: ['line of loop a4'], opened: 40_000 });
    expect(screen.offer(LOCK, 'line of loop a5', 40_001)).toEqual({ show: [] });
    expect(screen.close(LOCK, 40_000)).toBe(count(1, 'throw: lock held'));
  });

  it('closes a window its timer never closed at the next failure past it, and ignores a late timer of an older window', () => {
    const screen = new FailureScreen('professor');
    screen.offer(LOCK, 'first', 0);
    screen.offer(LOCK, 'second', 10);
    expect(screen.offer(LOCK, 'at the bound', FAILURE_WINDOW_MS)).toEqual({ show: [count(1, 'throw: lock held'), 'at the bound'], opened: FAILURE_WINDOW_MS });
    expect(screen.close(LOCK, 0)).toBeUndefined();
    screen.offer(LOCK, 'counted', FAILURE_WINDOW_MS + 1);
    expect(screen.close(LOCK, FAILURE_WINDOW_MS)).toBe(count(1, 'throw: lock held'));
  });

  it('takes a hooks worker a runaway ended as one cause per culprit: its line once, then a count; another plugin\'s culprit also a warning once per module life', () => {
    const screen = new FailureScreen('professor');
    const fixed = (plugin: string) => `${ended(plugin)}; fix: update ${plugin}, or disable it with /plugin until it is fixed`;
    const warned = (plugin: string, at: number) => ({ show: [fixed(plugin)], opened: at, warning: { culprit: plugin, msg: fixed(plugin) } });
    expect(screen.offer(runaway('some-plugin'), 'line 1', 0)).toEqual(warned('some-plugin', 0));
    expect(screen.offer(runaway('some-plugin'), 'line 2', 1)).toEqual({ show: [] });
    expect(screen.offer(runaway('another-plugin'), 'line 3', 2)).toEqual(warned('another-plugin', 2));
    expect(screen.offer(runaway('professor@professor'), 'line 4', 3)).toEqual({ show: [ended('professor')], opened: 3 });
    expect(screen.offer(runaway('professor'), 'line 5', 4)).toEqual({ show: [] });
    expect(screen.close(runaway('professor'), 3)).toBe(count(1, 'professor ran away in the hooks worker'));
    // A later runaway of the same culprit shows again, its warning row not written twice.
    expect(screen.offer(runaway('some-plugin'), 'line 6', 10 * FAILURE_WINDOW_MS)).toEqual({ show: [count(1, 'some-plugin ran away in the hooks worker'), fixed('some-plugin')], opened: 10 * FAILURE_WINDOW_MS });
  });

  it('says what the automatic reload does for a kill, a refusal showing even inside the window of the first line', () => {
    const screen = new FailureScreen('professor');
    const reloads = `${ended('some-plugin')}; this chat reloads its plugins by itself`;
    const again = `${ended('some-plugin')}; some-plugin was killed again within 10 minutes of the automatic reload, so this chat does not reload by itself; type /reload-plugins`;
    expect(screen.offer(runaway('some-plugin'), 'line 1', 0, 'reloads')).toEqual({ show: [reloads], opened: 0, warning: { culprit: 'some-plugin', msg: reloads } });
    expect(screen.offer(runaway('some-plugin'), 'line 2', 1, 'reloads')).toEqual({ show: [] });
    expect(screen.offer(runaway('some-plugin'), 'line 3', 2, 'again')).toEqual({ show: [count(1, 'some-plugin ran away in the hooks worker'), again], opened: 2 });
    expect(screen.offer(runaway('some-plugin'), 'line 4', 3, 'again')).toEqual({ show: [] });
    expect(screen.offer(runaway('professor'), 'line 5', 4, 'unread')).toEqual({ show: [`${ended('professor')}; type /reload-plugins`], opened: 4 });
  });

  it('says a kill known from Claude Code\'s plugin list alone without naming failed hooks, as one cause with a hook\'s report of it', () => {
    const screen = new FailureScreen('professor');
    const reloads = 'professor: Claude Code ended the hooks worker over some-plugin; this chat reloads its plugins by itself';
    expect(screen.offer({ culprit: 'some-plugin' }, '', 0, 'reloads')).toEqual({ show: [reloads], opened: 0, warning: { culprit: 'some-plugin', msg: reloads } });
    expect(screen.offer(runaway('some-plugin'), 'line 1', 1, 'reloads')).toEqual({ show: [] });
    expect(screen.close({ culprit: 'some-plugin' }, 0)).toBe(count(1, 'some-plugin ran away in the hooks worker'));
  });

  it('keeps a named cause and a line that is its own cause apart, the count naming each without the plugin prefix', () => {
    const screen = new FailureScreen('professor');
    const cause = 'checking calls failed: lock held; they go through';
    const line = 'professor: reading /p/a.md failed: EACCES';
    expect(screen.offer(cause, 'professor: checking Bash from loop w1 failed', 0)).toEqual({ show: ['professor: checking Bash from loop w1 failed'], opened: 0 });
    expect(screen.offer(cause, 'professor: checking Read from loop w2 failed', 1)).toEqual({ show: [] });
    expect(screen.offer(line, line, 2)).toEqual({ show: [line], opened: 2 });
    expect(screen.offer(line, line, 3)).toEqual({ show: [] });
    expect(screen.drain()).toEqual([count(1, cause), count(1, 'reading /p/a.md failed: EACCES')]);
    expect(screen.close(cause, 0)).toBeUndefined();
    expect(screen.offer(line, line, 4)).toEqual({ show: [line], opened: 4 });
    expect(screen.drain()).toEqual([]);
  });

  it('forgets a quiet window so the map stays bounded', () => {
    const screen = new FailureScreen('professor');
    for (let i = 0; i < 500; i++) screen.offer(`line ${i}`, `line ${i}`, i);
    expect(screen.size()).toBe(200);
    expect(screen.offer('line 0', 'line 0', FAILURE_WINDOW_MS * 2)).toEqual({ show: ['line 0'], opened: FAILURE_WINDOW_MS * 2 });
    expect(screen.size()).toBe(1);
  });
});
