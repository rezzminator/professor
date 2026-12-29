# Plugin doctor

Every Professor plugin ships its own health check. `pfm doctor` runs the doctor of every Professor plugin (`{name}@professor`) that is enabled and installed and folds its lines into its own report and tally, so `doctor: clean` means every plugin is clean too; a plugin's `FAIL` counts as a pfm warning, never a failure, so it never rolls back `pfm update`. A plugin never depends on pfm: its doctor also runs standalone, by hand as `"$CLAUDE_PLUGIN_ROOT/libexec/doctor"` (harvester's `/harvester:doctor` reports the same lines).

## Contents

- [Location and language](#location-and-language)
- [Invocation](#invocation)
- [Rules](#rules)
- [Output](#output)
- [Base checks](#base-checks)
- [What a plugin logs](#what-a-plugin-logs)
- [pfm's side](#pfms-side)
- [TypeScript plugin log lock](#typescript-plugin-log-lock)

## Location and language

`{plugin root}/libexec/doctor`, executable (0755), in the shipped plugin directory (the one holding `.claude-plugin/plugin.json`). Never under `bin/`: Claude Code puts `bin/` on the Bash tool's PATH.

It is written in what the plugin already relies on at runtime:

| Plugin kind | Doctor |
| --- | --- |
| TypeScript hook plugins | POSIX `sh` + `awk`; no node, no jq; runs on macOS `/bin/sh` and BSD awk as well as dash, mawk and gawk |
| Go plugins (callmeter, engine-sync, harvester) | a 3-line `sh` wrapper over the plugin's own Go binary |
| flights | `python3 -I -B` |

## Invocation

`libexec/doctor [--since <RFC3339 UTC>]`. Without `--since` it looks back 24 hours.

Environment, all optional, each falling back exactly as the plugin does at runtime:

| Variable | Meaning, and the fallback |
| --- | --- |
| `PLUGIN_LOG_DIR` | the plugin's log folder is `$PLUGIN_LOG_DIR/{plugin}`, else the plugin's own fallback |
| `CLAUDE_PLUGIN_ROOT` | the plugin root, else the doctor's own parent folder |
| `CLAUDE_CONFIG_DIR` | the Claude config dir, else `~/.claude` |
| `HOME` | the home dir |

The working directory is the plugin root.

## Rules

- Read-only: it writes, moves and deletes nothing, starts no daemon and sends nothing over the network. A Go plugin may probe its own local socket or daemon.
- It finishes within 20 seconds on a loaded host.
- A check that could not look says so (`WARN`, or `FAIL … could not read X: cause`), never `ok`.

## Output

stdout carries one line per check and nothing else. Grammar: `^(ok|WARN|FAIL) [a-z0-9][a-z0-9.-]*: .+$`. A fix, when one exists, ends the line after ` — fix: `. A line is one line, control characters removed.

| Status | Meaning |
| --- | --- |
| `ok` | healthy |
| `WARN` | degraded or recent faults; the plugin still works |
| `FAIL` | broken or losing data until fixed |

Exit 0 once it ran, whatever the statuses. Exit 2 when the doctor itself broke (usage, internal error), the cause on stderr.

```
ok log-dir: ~/.local/state/pfm/plugin-logs/thinking-harder writable
WARN errors: 3 state-keeper-failed rows since 2026-11-30T12:00:00Z, last 2026-12-01T10:56:11Z: no pid within 2 s — fix: lower host load; see warnings.jsonl
FAIL lock: ~/.local/state/pfm/plugin-logs/thinking-harder/.lock held by dead pid 4242 since 2026-12-01T10:51:43Z — fix: rm ~/.local/state/pfm/plugin-logs/thinking-harder/.lock
```

## Base checks

Every doctor makes these, then its own. A healthy doctor still prints at least one `ok` line per base check.

| Check | What it reports |
| --- | --- |
| `log-dir` | the resolved log folder exists and is writable; absent is `ok` "no rows yet"; not writable is `FAIL` |
| `errors` | rows of `errors.jsonl` and its rotated `.1` since the cutoff, grouped by event: count, last time, last message cut to 200 characters; status from the plugin's own event table (default `WARN`, a data-losing event `FAIL`) |
| `warnings` | the same over `warnings.jsonl`, but only events the plugin's table names; the rest summed in one `ok warnings: N other warning rows since …` line |
| `lock` | every lock the plugin's writers take whose holder pid is dead or whose token is over 60 s old: `WARN` with the `rm` fix |
| `log-size` | a level file over 80 % of its 20 MiB cap: `WARN` |

The plugin's own checks follow: the state files, binaries, daemons and config it needs.

## What a plugin logs

An error or warning row is written only for a fault the operator must act on, its message naming cause and fix. An expected outcome of the outside world or of a normal state (a remote site's refusal, a map still building, a hook-runtime mode without a session) is written at info or debug. A standing condition is logged at most once per session. This keeps the doctor's `errors` and `warnings` lines meaningful: every row it counts is something to act on.

## pfm's side

`pfm doctor` takes every `{name}@professor` key set `true` in `enabledPlugins` of each Claude config dir it manages that has a user-scope install entry (scope `user` or none) in that dir's `plugins/installed_plugins.json`; a project or local entry belongs to a project this dir never loads.

- The root is the folder Claude Code loads the plugin from: a directory marketplace's folder for it (a checkout host's copy), else the entry's `installPath`, whose cache a same-version update never refreshes. Each distinct root runs once, all in parallel, each killed at 30 s.
- The cwd is the root. The env: `CLAUDE_PLUGIN_ROOT` the root, `CLAUDE_CONFIG_DIR` that dir, then every string, number and boolean (as its text) in that dir's `settings.json` `env` block, as the plugin's hooks get it (`PLUGIN_LOG_DIR`, a binary override such as `ENGINE_SYNC_BIN`), then pfm's `PATH`, `TMPDIR`, `XDG_*`, `LANG`, `LC_ALL`, `USER` and `LOGNAME` where settings set none.
- `--since` is the latest of 24 hours ago, the last update of every install entry sharing the root and, for a directory-marketplace copy, its last refresh (the mtime of its `.claude-plugin/plugin.json`), so faults logged by a build no longer installed never redden the doctor.
- One section per plugin; every `WARN` or `FAIL` line counts as one warning in pfm doctor's tally; blank stdout lines are skipped.
- A plugin with no executable `libexec/doctor` is a `WARN` whose fix is `claude plugin update {name}@professor` (the copy predates plugin doctors); a doctor exiting non-zero or killed at 30 s, no line, or a line outside the grammar is a `FAIL` row naming the cause.
- Leftovers of retired plugins (install entry, settings key, marketplace copy, log folder) are removed by `pfm install`'s retirement and reported by `pfm doctor` as `WARN` until then.

## TypeScript plugin log lock

The contract the writer and the doctor share.

- The writer's lock is a regular file `{log folder}/.lock` holding one line `{pid} {epoch seconds} {batch id}`. The writer rewrites it as `{token} done` right before it removes it.
- A holder whose pid is dead or whose epoch is over 30 s old is stale and broken by the next writer.
- A host may still hold the previous writer's lock, a directory `{log folder}/.lock/` with a `pid` file; the next writer removes it once its holder is dead or over 30 s old.
- A run aborted after its append leaves `{token} done`, which tells the plugin the batch was written so it is not re-queued.
