// Engine file calls started together but never more than LIMIT in flight, pure. Each call is a round trip to the
// engine's main thread, so a load that awaits them one after another takes the sum of its round trips; a load
// that starts its independent calls together under this bound takes about the longest chain of them.

/** The most engine calls a load keeps in flight at once. */
export const LIMIT = 32;

/** A gate for one load: `limit(call)` starts `call` when fewer than `max` of its calls run, else queues it in arrival order. */
export type Limit = <T>(call: () => Promise<T>) => Promise<T>;

export function createLimit(max = LIMIT): Limit {
  let active = 0;
  const queue: Array<() => void> = [];
  return <T>(call: () => Promise<T>) =>
    new Promise<T>((resolve, reject) => {
      const start = () => {
        active += 1;
        (async () => call())().then(resolve, reject).finally(() => {
          active -= 1;
          queue.shift()?.();
        });
      };
      if (active < max) start();
      else queue.push(start);
    });
}

/** A step's rows, held until the step's turn: each row is a closure run in input order, so concurrent steps write what a sequential load wrote. */
export type Rows = Array<() => void>;

/** Runs `task` for every item at once and returns the results in input order. `rows` of item i run, in order, once
 * every item before i has settled; the first task in input order that failed is rethrown after its own rows and
 * those of the items before it ran, so a failed join leaves the rows a sequential loop had written. `emit` takes each row of the whole. */
export async function inOrder<I, T>(items: readonly I[], emit: (row: () => void) => void, task: (item: I, rows: Rows) => Promise<T>): Promise<T[]> {
  const held = items.map((): Rows => []);
  const settled = await Promise.allSettled(items.map((item, index) => task(item, held[index]!)));
  const results: T[] = [];
  for (const [index, outcome] of settled.entries()) {
    for (const row of held[index]!) emit(row);
    if (outcome.status === 'rejected') throw outcome.reason;
    results.push(outcome.value);
  }
  return results;
}
