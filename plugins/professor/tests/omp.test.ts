import { expect, it } from 'vitest';
import waits from '../plugins/professor/omp/waits.ts';
import type { Block, Entry, Message, Omp } from '../plugins/professor/omp/waits.ts';

/** omp with one chat: what its presenter answers for a wait, and which cards it was asked to draw again. */
function chat(kind = 'main') {
  const handlers = new Map<string, Parameters<Omp['on']>[1]>();
  let present: (block: Block) => 'hidden' | undefined = () => undefined;
  const branch: Entry[] = [];
  const redrawn: string[] = [];
  const ctx = {
    mode: 'tui', agent: { kind }, sessionManager: { getBranch: () => branch },
    ui: { refreshTranscript: (ids: readonly string[]) => void redrawn.push(...ids) },
  };
  const load = () =>
    waits({
      on: (event, handler) => void handlers.set(event, handler),
      registerTranscriptPresenter: (presenter) => void (present = presenter),
    });
  load();
  return {
    redrawn,
    say(...messages: Message[]) {
      for (const message of messages) {
        branch.push(message.role === 'custom' ? { type: 'custom_message', customType: message.customType } : { type: 'message', message });
        handlers.get('message_end')?.({ message }, ctx);
      }
    },
    /** `/reload` or a resume: the extension anew, over the stored chat. */
    reload() {
      load();
      handlers.get('session_start')?.({}, ctx);
    },
    shows: (id: string, block: Partial<Block> = {}) =>
      present({ type: 'toolCall', id, toolName: 'wait', isError: false, isPartial: false, result: { details: { interrupted: true } }, ...block }) !== 'hidden',
  };
}
const call = (id: string, name = 'wait'): Message => ({ role: 'assistant', content: [{ type: 'toolCall', id, name }] });
const ended = (id: string, details: unknown = { interrupted: true }): Message => ({ role: 'toolResult', toolCallId: id, toolName: 'wait', details });
const user: Message = { role: 'user', content: 'a question' };
const output: Message = { role: 'custom', customType: 'async-notify' };

it('hides a wait the user ended with a message, also after a reload', () => {
  const omp = chat();
  omp.say(call('w'), ended('w'), user);
  expect(omp.shows('w')).toBe(false);
  omp.reload();
  expect(omp.shows('w')).toBe(false);
});

it('leaves every other card alone', () => {
  const omp = chat();
  expect(omp.shows('w', { isPartial: true, result: undefined })).toBe(true); // still waiting
  expect(omp.shows('w', { isPartial: true })).toBe(true);
  expect(omp.shows('w', { isError: true })).toBe(true);
  expect(omp.shows('w', { result: { details: { jobs: [{ id: 'j' }] } } })).toBe(true); // a job settled
  expect(omp.shows('w', { result: { details: { expired: true } } })).toBe(true);
  expect(omp.shows('w', { toolName: 'bash' })).toBe(true);
  expect(omp.shows('w', { type: 'message' })).toBe(true);
});

it('shows a wait job output woke, whose card holds that output, and has it drawn again', () => {
  const omp = chat();
  omp.say(call('w'), ended('w'));
  expect(omp.shows('w')).toBe(false);
  omp.say(output);
  expect(omp.shows('w')).toBe(true);
  expect(omp.redrawn).toEqual(['w']);
  omp.reload();
  expect(omp.shows('w')).toBe(true);
});

it('shows the next wait too when it takes the output over, and hides again once something came between', () => {
  const omp = chat();
  omp.say(call('a'), ended('a'), output, call('b'), ended('b'), user);
  expect(omp.shows('b')).toBe(true);
  omp.say(call('x', 'bash'), { role: 'toolResult', toolCallId: 'x', toolName: 'bash' }, call('c'), ended('c'), user);
  expect(omp.shows('c')).toBe(false);
});

it('ignores job output that woke no wait', () => {
  const omp = chat();
  omp.say(call('a'), ended('a', { expired: true }), output, call('b'), ended('b'), user);
  expect(omp.shows('b')).toBe(false);
});

it('does nothing on an omp without presenters', () => {
  waits({ on: () => { throw new Error('listens for nothing'); } });
});
