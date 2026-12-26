---
paths:
  - "**/integration/**"
  - "**/e2e/**"
  - "**/hermetic/**"
  - "**/journey/**"
  - "**/lanes/**"
  - "**/suites/**"
  - "**/*_integration_test.*"
  - "**/*.integration.*"
  - "**/*.e2e.*"
---

# Integration tests walk the owner's real day and prove what no unit test sees

Suite design or restructuring runs `/design:test-suite`; these laws bind every test in a suite, beside the flights testing rule, which the flights foremen, lander and speccer carry in their definitions.

- Above the unit tier, a test holds only what a unit call cannot see: a process boundary, real I/O, a boot path, the built artifact, the owner's path to a decision.
- Boot the production entry point from the build output as its own process on production's config path; the live tier installs the product as the owner does.
- Each external dependency gets one scripted mock speaking its real protocol both ways (replies, and the events and hooks it sends) from a scenario file recorded from the real dependency, re-recorded when a bug traces to a shape it lacked.
- An unscripted request fails the test by name.
- The commit gate holds no credential and calls nothing paid or live; the live tree runs when the owner's ruling in the suite design says, on every OS it lists.
- A change resting on how an external dependency behaves runs once against the real one before its landing starts: by hand, outside every suite and gate, within the project's limits on live writes.
- The live tier is one tree file plus one small file per step; a step chains under another only when it needs what that one left, else it forks.
- A failed step blocks only its descendants.
- Concurrent branches each own what they create under a run-unique name, read only that, and stop what they started when their subtree ends, failed or not.
- Machine-wide checks and steps (install, restart, uninstall) run only at the joins.
- A step acts through the owner's entry (keys typed in a real terminal, a click in a real browser, the public command); a direct command or internal subcommand only reads state, seeds or tears down.
- A step waits for a short literal the owner sees, then reads the state underneath (the product's own listing, its database, the process table) and asserts exact values.
- An undeclared error record in a step's log slice fails it; the consistency check runs at each branch's end and each join.
- A step the product cannot play is left out and named in the suite design, never skipped.
- The live tree runs only on a disposable machine, refusing to start elsewhere.
- A probe reads state, never consumes it (a queue's attributes, never its message).
- A failed step saves every screen (text and raw bytes), the log slice and the process table; a passing step saves nothing.
- LLM output is asserted by its parsed structure and deterministic post-processing, never the model's own claim.
