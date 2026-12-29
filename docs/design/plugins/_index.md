# Plugins design

| Topic | File | Covers |
| --- | --- | --- |
| Plugin doctor | [doctor.md](doctor.md) | The health check every Professor plugin ships as `libexec/doctor`: invocation, read-only rules, the output grammar, the base checks, what a plugin logs at error and warning level, how `pfm doctor` runs and folds every plugin's lines, the TypeScript plugin log lock both sides share |
| Standing text | [standing-text.md](standing-text.md) | Where a plugin puts text that must stay in every chat's context: a working tool's description, the homes rejected and why, the size cut, audience, the guard |
