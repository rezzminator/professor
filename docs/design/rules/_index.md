# Rules design

| Topic | File | Covers |
| --- | --- | --- |
| rules | [rules.md](rules.md) | Claude Code `.claude/rules/` carried to Codex and OpenCode: build status, the one source, `templates/global/rules/` linked by `pfm install` and its `doctor: rules` rows (built), global always-on rules in an owned Codex `AGENTS.md` block and an OpenCode `instructions` entry (built), project always-on rules compiled into `AGENTS.md` and global and project path-scoped rules compiled to read-on-match pointers (built), path-scoped rule bodies injected by `engine-sync hook` (designed), agent targeting by the professor plugin's `visible-to:` key (built, Claude Code only) and its engine-sync gap, freshness, checks, the canary probe, the measured reach of path-scoped rules and checks, verified engine facts, open items |
