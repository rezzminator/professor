// A prompt typed over a running turn is queued: `prompt.submit` fires at once, and the transcript's `queue-operation`
// records tell its fate a moment later. The user may pull it back into the prompt bar (`popAll`) before it is
// delivered (`remove`, as a message inside the turn; `dequeue`, as the next turn). Nothing else tells a plugin so.

/** What the transcript says of one queued prompt: `withdrawn` (pulled back), `delivered`, or `pending` (no record yet). */
export type QueueFate = 'withdrawn' | 'delivered' | 'pending';

/** The transcript stamps a queue record a little after the hook ran; a prompt's enqueue may read this much before `since`. */
const SKEW_MS = 5000;

/**
 * The fate of the prompt `text` submitted at `since` (ms): the first queue record after its own `enqueue` that is a
 * `popAll`, `remove` or `dequeue` of the same words. Records of other words, and any before the prompt, are ignored,
 * so the re-sent copy of a withdrawn prompt is judged by its own records.
 */
export function queueFate(transcript: string, text: string, since: number): QueueFate {
  let queued = false;
  for (const line of transcript.split('\n')) {
    if (!line.includes('"queue-operation"')) continue;
    let record: { type?: unknown; operation?: unknown; content?: unknown; timestamp?: unknown };
    try {
      record = JSON.parse(line);
    } catch {
      continue; // a partial first line of a tail, or a line still being written
    }
    if (record.type !== 'queue-operation' || record.content !== text) continue;
    const at = typeof record.timestamp === 'string' ? Date.parse(record.timestamp) : NaN;
    if (!(at >= since - SKEW_MS)) continue;
    if (record.operation === 'enqueue') queued = true;
    else if (queued && record.operation === 'popAll') return 'withdrawn';
    else if (queued && (record.operation === 'remove' || record.operation === 'dequeue')) return 'delivered';
  }
  return 'pending';
}
