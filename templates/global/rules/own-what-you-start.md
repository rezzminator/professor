# Whoever starts it keeps it apart and cleans it up, and no failing test eats the machine's memory

Binds every loop.

- Sub-agents of one chat share one scratchpad: each keeps its files there, helper scripts included, in a folder named after its own task.
- Before your work ends, stop every process you started and no longer need (server, watcher, headless browser, background shell, test run) and delete your throwaway copies; only your own, never another chat's or the user's. Your final report names what must keep running.
- Kill a PID only behind a check of its full args: `ps -o args= -p {pid} | grep -qF '{expected args}' && kill {pid}`.
- A test never deep-compares, or puts in an assertion message, a big array, a typed array or an object linked to parents or children; it asserts a count or a short mapped list, whatever another rule says of exact values: `assert.equal(tiles.filter((t) => t.h).length, 0, 'no tile keeps its heights')`, not `assert.deepEqual(tiles.filter((t) => t.h), [])`. On failure Node's diff takes about 8 × lines² bytes outside its heap (200,000 lines: 320 GB), so `--max-old-space-size` does not stop it.
- Before breaking code on purpose to see a test fail, check its assertions for this: that run prints the diff.
