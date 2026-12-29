---
paths:
  - "{PROJECT_TEST_GLOBS}"
---

# {project}'s tests run through `{PROJECT_TEST_RUNNER}` and touch nothing they did not create

Binds every agent writing or running a test of {project}.

- Affected, after each edit: `{PROJECT_TEST_RUNNER} {path or filter}`, timeout {n} s.
- Full, once per change, right before its commit or merge: `{the one command of every suite}`, timeout {n} s.
- Static, last, on the changed files: `{the one command taking a file list}`; type check `{PROJECT_TYPECHECK}`, lint `{PROJECT_LINT}`, format `{PROJECT_FORMAT}`.
- Tests run only in {the sandbox or environment}, on the tree holding the change.
- Isolation: each run gets its own {tree, database, port, fixtures} through {mechanism}; never side by side: {suites}.
- Gate: {the floor, budget or score a change can fail}, judged by `{command}`.
- A new or changed capability lands in one commit with its {step or test} in {tree file or test home}.
- Real in every test: {boundaries}; {boundary} is faked only through `{helper}`.
- Never touched: {the live system, account or data}.
- {The wrong move}: {what it breaks}; {the right move}.
