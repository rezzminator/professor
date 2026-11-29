# RR design

| Topic | File | Covers |
| --- | --- | --- |
| rr | [rr.md](rr.md) | The family and the `rr` lead: the members and their caps, the run step by step, the run directory and one writer per file, why each digger writes its own report, the lead-call budget, the plan, the lens, quote-anchored findings, verification, the frontier and the stop rule, the marks, what was left out, the evidence, measuring a run, the surfaces in sync |
| rr-pro | [rr-pro.md](rr-pro.md) | The deeper lead: its caps, how the variant is rendered by pinned section overrides, its cost, when a caller picks it, what its runs measured |
| rr-pro-max | [rr-pro-max.md](rr-pro-max.md) | The exhaustive lead: its caps, no round ceiling and what brakes a run, its cost, running it (the hook matcher, headless runs), what its runs measured |
| rr-mini | [rr-mini.md](rr-mini.md) | The direct reader: when a caller uses it instead of `rr`, its model and effort, what it reads and returns, what it does not do (no sub-agent, no run directory, no RR-DIR hook) |
| sub-rr | [sub-rr.md](sub-rr.md) | The digger: the brief it receives and its lens and edge cases, the fetch path with its retry, the quote-anchored return with its `NOT READ` list, sources and marks, the report and why it writes it, what its runs measured |

The repository lane's digger, `clone-distiller`, serves any caller: [its design](../clone-distiller/clone-distiller.md).
