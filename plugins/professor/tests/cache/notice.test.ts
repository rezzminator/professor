import { describe, expect, it } from 'vitest';
import { forgetsNotice, noticeText, noticeTtl } from '../../plugins/professor/src/cache/notice.ts';

/** A compaction that ran: its result carries no skip. */
const COMPACTED = {};

describe('noticeTtl', () => {
  it('names the main TTL from wherever it comes', () => {
    expect(noticeTtl({ main: '5m' }, { main: { value: '5m', via: 'command' } })).toBe('5m');
    expect(noticeTtl({ main: '1h' }, { main: { value: '1h', via: 'option' } })).toBe('1h');
    expect(noticeTtl({ main: '5m' }, {})).toBe('5m');
    expect(noticeTtl({ enable1h: '1' }, {})).toBe('1h');
  });

  it('reads only the main chat, never the sub-agents', () => {
    expect(noticeTtl({ main: '1h', agents: '5m' }, {})).toBe('1h');
  });

  it('assumes 1h for an automatic main chat', () => {
    expect(noticeTtl({}, {})).toBe('1h');
    expect(noticeTtl({ main: '' }, {})).toBe('1h');
  });

  it('says 5m whenever FORCE_PROMPT_CACHING_5M is set, over any variable', () => {
    expect(noticeTtl({ main: '1h', force5m: '1' }, {})).toBe('5m');
    expect(noticeTtl({ force5m: 'true' }, {})).toBe('5m');
  });

  it('ignores a FORCE_PROMPT_CACHING_5M that is off', () => {
    expect(noticeTtl({ main: '1h', force5m: '0' }, {})).toBe('1h');
  });

  it('claims nothing for a main variable Claude Code does not take', () => {
    expect(noticeTtl({ main: '2h' }, {})).toBeNull();
  });
});

describe('noticeText', () => {
  it('the 1h note frees waiting, on a sub-agent or a timer, and leaves placement to other instructions', () => {
    expect(noticeText('1h')).toBe(
      "Prompt cache: this chat's cache lives 1 hour, so waiting is free: end the turn while a sub-agent runs and let its return wake you, and wait on slow outside work (a pipeline, a deploy, an approval) with a background shell timer, never a sub-agent that polls. This note is about waiting only: your other instructions decide which work goes to a sub-agent.",
    );
  });

  it('the 5m note prices a long wait at one rewrite and leaves placement to other instructions', () => {
    expect(noticeText('5m')).toBe(
      "Prompt cache: this chat's cache lives 5 minutes. A wait longer than about 4 minutes expires it, and the next request writes this chat's whole context again, once, for about the price of 12 more calls made here. Keep your own waits under 4 minutes; a sub-agent's run is worth that one rewrite. This note is about waiting only: your other instructions decide which work goes to a sub-agent.",
    );
  });
});

describe('forgetsNotice', () => {
  it('a main-chat compaction that ran forgets the note', () => {
    expect(forgetsNotice({}, COMPACTED)).toBe(true);
  });

  it("a sub-agent's compaction leaves it", () => {
    expect(forgetsNotice({ agentId: 'a1' }, COMPACTED)).toBe(false);
  });

  it('a skipped compaction leaves it', () => {
    expect(forgetsNotice({}, { skip: 'blocked' })).toBe(false);
  });
});
