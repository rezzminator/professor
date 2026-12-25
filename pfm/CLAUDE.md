# pfm — the Go fleet engine: one binary that indexes, lists, names, kills, attaches, calls and drives every live and resumable Claude Code and Codex chat on the box

It reads and writes the user's real chat state: a destructive operation on a live socket is not recoverable by a rerun, so verify the target resolves before acting, and prefer refusing to guessing.

# Vocabulary

- fake engine: what it plays and the real-engine flows no suite plays · `internal/mockengine/README.md`
- CLI adapters: stdlib `flag` dispatch plus the end-to-end jail tests; a file name starts with its unit (`chat_` is the one multi-file unit), so `ls cmd/pfm/{unit}_*` lists a unit; `pfm help` lists the subcommands · `cmd/pfm/`
- package map: each package's front door, `{package}.go` (`main.go` for `package main`), opens with its `// Package` menu per the flights coding rule, C31 ratcheting it; `go list -f '{{.ImportPath}}: {{.Doc}}' ./internal/...` prints the map · `internal/doctor/`, `internal/hookentry/`, `internal/picker/`, `internal/update/`, `internal/professor/`
- tagged e2e: the `-tags e2e` tier · `e2e/`
- journey: the live tier, one tree of owner steps on a disposable machine · `journey/`
- jail: a test run with every filesystem location redirected by `PFM_*` overrides (§ Environment Variables); reference harness `testdata/e2e.sh`, fixtures `testdata/{claude-store|codex-store|crumbs|proc|golden}/`
- eval protocol (K1): the binary prints one shell line on stdout for the shim to `eval`, never execing the final tmux attach itself
- K3: one implementation per rule — naming precedence, the kill ratchet, row classification, run-string synthesis — each in exactly one package with table-driven tests
- façades: the one door per cross-cutting primitive — `atomicfile.Write` (whole-file replace), `sqlitedb` (every SQLite open), `tmux.Exec` and `tmux.Socket` over it (every tmux call on a chat socket), `internal/herdr/` (every herdr socket call), `internal/chat/` (the chat verbs a surface calls typed), `gather.Door` (every signal to a pid: identity re-read before it sends, a pidfd on Linux; C28 counts any other site), `internal/servicemanager/` (every launchd and `systemctl --user` call), `paths.TempDir` (every temp location, asked by purpose) · `internal/atomicfile/`, `internal/sqlitedb/`, `internal/tmux/`, `internal/gather/signal.go`, `internal/paths/temp.go`
- architecture ratchet: the numbered `C{N}` checks the script's header lists, against baselines that only shrink; `--measure` locks a shrink · `scripts/arch-check.sh`, `.arch/`
- lint law: gofumpt + gci + golines at 120, plus dupl, goconst, gocritic, revive, staticcheck; coverage thresholds · `.golangci.yml`, `.testcoverage.yml`, tools pinned in `infra/fence/tools.env`
- shim: the thin zsh wrapper that `eval`s the eval-protocol line, sourced in place from the clone · `internal/installer/assets/shim/pfm.zsh`, its tests `internal/installer/shim/`
- installer: stages every host asset embedded from `internal/installer/assets/`; the shim is read from the clone instead · `internal/installer/`
- generated prompts: the fleet prompt per engine, shared head + engine middle + tail, written before any consumer reads it, regenerated and committed with every part edit, which the full gate holds · `harness-prompts/generated/{claude|codex|opencode}.md` · generated from the clone's `harness-prompts/` parts (the binary's embedded copy when the clone holds none) by `pfm install` or `pfm generate`
- machine config: gitignored `{clone}/pfm.config.json`, seeded from `example.pfm.config.json`; `PFM_CONFIG` overrides · design `docs/design/engines/pfm-home.md`
- launch registry: every flag, env value and `--settings` key a Claude chat starts with · `internal/claudelaunch/` · design `docs/design/engines/claude-launch.md`
- cost ledger: every Claude API call's price, `{session_id}.jsonl` joined from the OpenTelemetry log and span a per-chat `pfm internal cost-sink` receives on loopback; the one source of the status line's dollars, `pfm tokens` and callmeter · `internal/costledger/`, `internal/costsink/` · design `docs/design/engines/cost-ledger.md`
- status-line source daemon: the one process per user that fetches what every chat's status line shares (git state, Codex quota, `statusline.sources` commands); a new shared reading is a `Source` added in `daemonSources`, never a fetch in a render · `internal/statusline/source/`, `internal/statusline/source_daemon.go`
- workbench: a nested sub-project marked by `.professor/workbench.json`, its own picker group `{project} › {title}`, every launch door running on its prompt · `internal/workbench/` · manual `/pfm:workbench` · design `docs/design/engines/workbench.md`
- `deps.Registry`: the single place a platform difference is declared; `deps.Resolve` refuses a gated name off-platform even when it is on PATH · `internal/deps/registry.go`
- config: account identity, emoji, theme and permission posture · `internal/config/`
- lineage: folds a Codex subagent thread into its parent seat · `internal/store/lineage.go`
- migrations: additive, numbered `migration_v{N}.sql` files, each with its `go:embed` · `internal/store/schema.sql`
- `tmp/bin/pfm.dev`: the local build `make -C pfm build` writes into the repo's gitignored `tmp/`, printing `built: {absolute path}` as its last line; never the shipped path; the host mirror build is `make host-install` (root § Host), which stamps `-X main.version` from `VERSION`

# Runtime

## Fence

- The full gate, `.claude/scripts/test.sh --full`, runs vet, fmt-check, lint-new (lines changed since the Makefile's `LINT_BASE`, origin/main: a develop base judges nothing on a push to develop), the architecture ratchet, the gate scripts' own `scripts/*_test.sh`, and unit plus tagged e2e, each against its timing budget, with the templates rows as concurrent steps in one run, the jail tests sharded by `scripts/test-shard.sh`, the unit tests run by `scripts/unit-proof.sh`, and records a per-step table.
- A package's tests: `.claude/scripts/test.sh internal/{pkg}/{file}.go`; a probe it does not cover: `.claude/scripts/dev.sh iso run '{command}'`, the lint burn-down view `iso run 'make -C pfm lint'`.
- `.claude/scripts/test.sh` formats the files it checks in place; the whole module's `make -C pfm fmt` runs in the fence and lands as a patch: root `.claude/commands/pfm-testing-manual.md` § Run commands.

## Environment Variables

- Test-jail overrides, not a config system (`internal/paths/`): `PFM_HOME` · `PFM_STATE_DB` · `PFM_CACHE_DB` · `PFM_CONFIG` · `PFM_MANAGED_SETTINGS_DIR` · `PFM_SID_DIR` · `PFM_CLAUDE_ROOTS` · `PFM_CODEX_ROOT` · `PFM_TMUX_DIR` · `PFM_PROC_ROOT` · `PFM_TMUX_CONF` · `PFM_SKILL_SOURCES_OFFLINE` (install fetches no source-fetched skill; doctor reports OFFLINE) · `PFM_THEMES_OFFLINE` (install downloads no release profiles; the clone's profiles still install) · `PFM_PRICES_OFFLINE` (no price refresh fetches, `--force` included; the state-file or embedded table serves) · `PFM_COST_LEDGER_DIR` (the cost ledger's directory) · `PFM_WATCH_SNAPSHOT` (the fleet scan snapshot `chat watch` processes share) · `PFM_UPDATE_CHECK_OFFLINE` (the picker's update check asks GitHub nothing) · `PFM_USAGE_OFFLINE` (no usage fetch calls the provider's endpoint) · `PFM_INSTALL_PING_OFFLINE` (no install or daily ping reaches the install counter).
- `PFM_INSTALL_MARK`: a digest of the install's home, set by pfm in its own environment so every process it launches carries it; `gather.Install.Owns` claims a process only by this install's mark, or by no mark and this install's binary · `internal/paths/installmark.go`
- `PFM_MCP_HANDOVER_CHILD=1`: set by pfm on the `pfm mcp serve --stdio --family chat` a chat's stdio MCP server starts from the installed binary once an install replaced its own executable; that child serves and never hands over itself, while the front process stays and pipes every frame to it · `internal/mcpserv/stdio_handover.go`
- `PFM_SEAT_HOST_END`: `{status}` or `{status}:faulted`, set by pfm when a seat-host whose binary an install replaced re-execs the installed pfm after its engine ended; the resumed image clears it, then closes the seat with that status, or, after a clean run on a seat awaiting a reload, starts that reload, never the ended engine again · `internal/hookentry/seathost_image.go`
- `PFM_TMUX_CONF` unset: a chat's tmux server loads the user's own `~/.tmux.conf`, since a chat is a terminal the user lives in; a jail sets it to `/dev/null` so a real machine config never steers a fixture.
- Test knobs outside `internal/paths/`: the scan clock `PFM_TEST_NOW_NS` (`internal/fleet/scan.go`), `PFM_TEST_FRESH_SOCKET` (`internal/spawn/socket.go`).

# Rules

## Live chat state (sacred ground)

- **Tests NEVER touch a live `cc-*` / `cx-*` socket or the real `/tmp/cc-sid`:** every test sets `TMUX_TMPDIR = t.TempDir()`.
- **Destructive commands default to a dry run, and the dry run IS the apply's preview:** `reap`, `archive` and `heal` classify identically with and without `--apply`; every unknown — an unanswerable busy query, a silent socket, a chat writing its transcript right now — resolves toward keeping what exists.
- **No suite runs a real engine or a real credential:** a flow the fake engine cannot play is named `UNPLAYED` in `internal/mockengine/README.md` § Flows the fake engine does not yet play, never run against a real engine and never left quietly uncovered.

## Code Standards

- Eval protocol (K1): the TUI renders on `/dev/tty`, information goes to stderr, exactly one shell line to stdout; the tmux attach runs as the shell's child, so a chat's end or detach hands the shell its prompt back, and a terminal pfm owns (a Herdr pane, a vsct bunker pane) closes only on a full close, `pfm internal exit-close`'s answer.
- A ✦-new Claude row spawns natively through `action.ClaudeSpawn`; a ✦-new Codex row calls the user's own `cx`; emitted lines stay golden-testable.
- K3: a second copy of a K3 rule is a defect; MCP reaches everything outside `internal/chat/` through argv `Dispatch`, never a direct `pfmcall` call; C10 counts both and lets them only shrink.
- Architecture ratchet: `.claude/scripts/test.sh` runs it as `arch` on any `pfm/` path; a new entry is a FAIL to fix; a genuinely new exception is a hand edit to `.arch/` named in the commit message.
- Lint law: `.golangci.yml` and `.testcoverage.yml` are gates — lint-new blocks a wave on the lines it changed, `make lint` is the burn-down view, coverage thresholds only ratchet up.
- A kill is permanent, and the store table keeps its `hidden` name; a kill of a live chat always runs the detached exit choreography, `--exit` its explicit form.
- The ratchet counts prompts, not bytes (K2): kill baselines are `baseline_prompts`; auto-unkill is `prompt_count > baseline`; legacy byte baselines convert once, at import.
- One binary, two kernels: the OS doors and their law live in `.claude/rules/pfm-os-doors.md`.
- Darwin has no `/proc`: the process table comes from `sysctl`, and `ProcFS` dispatches through `gather.NewProcFS`, which still honours an existing root, because that is how the jail feeds it fixtures.
- tmux's ioctl and format-separator spellings differ by kernel: parse through `internal/tmux/format.go`, not against one spelling.
- Darwin has no dead-launchd jail, so the installer's rc 97 gate narrows to "not mid-execution" instead of "manager not live".
- A platform whose constants nobody has confirmed fails to build instead of falling back to a guess.
- `deps.Registry`: an entry with no `Platforms` field applies everywhere; everything ungated (`tmux`, `git`, `sh`, `bash`, `zsh`, `sleep`, `script`, `go`) works identically on both kernels; an entry carries `VersionArgs` only when every platform it applies to accepts them.
- Account identity, emoji, theme and permission posture come from `internal/config/` alone: a hardcoded account count, `.cc/{N}` literal, medal emoji or bypass flag elsewhere is a defect.
- Every Claude launch flag, env value and `--settings` key comes from the launch registry alone; a launch literal elsewhere fails `TestNoLaunchLiteralOutsideRegistry`.
- A seat is identified by lineage, not file recency: Codex writes subagent threads into `~/.codex/sessions` beside real seats, marked `thread_source: subagent` with a `parent_thread_id`; code reading the rollout tree directly checks those two fields first.
- Identity is derived where the chat is, not where the message is delivered: a detached process (the `--then` waiter, any dispatcher a chat backgrounds) is reparented, and a Codex tool shell has neither `$TMUX` nor a session id — it derives nothing, and its message goes out unsigned.
- A chat states its own identity through `CHAT_SENDER_SESSION` / `CHAT_SENDER_LABEL` / `CHAT_SENDER_SID`, which `call` reads from its own environment only — a chat states who it is, never who somebody else is.
- A seat driven by `codex app-server` has no tmux ancestry: its identity comes from `CODEX_THREAD_ID` through the fleet's thread→socket binding, the last rung, since that variable is inherited and never renames a process that has a pane of its own.
- A probe that could not run returns an error, not "nothing found": a pane capture on the wrong socket reads as a quiet chat, and `kill -0` cannot tell a healthy waiter from a reparented deaf one — build the distinguishing signal into the probe; the most common defect class here.
- Errors wrap with context (`fmt.Errorf("…: %w", err)`): a swallowed error in a gather path renders as a missing chat row, which reads as "no such chat".
- A schema change is a new `migration_v{N}.sql` plus its `go:embed`; `internal/store/schema.sql` is never edited for it, since existing databases never see it.
- Behavior belongs in Go, not the shim: a fix that is easier in the shim signals that the Go surface is wrong.
- The CLI stays boring Go for one box: stdlib `flag`, no cobra, no config system, no telemetry but the anonymous install ping (`internal/installping`, off by `"installPing": false`, `PFM_INSTALL_PING_OFFLINE=1` or `DO_NOT_TRACK`); a solved format or protocol (JSONC, semver, UUID) comes from the standard library or a maintained library.
- Storage is modernc.org/sqlite, pure Go with `CGO_ENABLED=0` for a static binary; indexing is on-demand and incremental, with no index daemon.
- The TUI is charm.land/bubbletea, bubbles and lipgloss, all v2: verify the v2 API against upstream before writing UI code, since v1 examples do not compile.
- Go is pinned in `go.mod` (mise: `mise use -g go@1.27`).

## Testing Rules

- Package tests sit beside every package; the end-to-end jail tests under `cmd/pfm/`; tiers per `.claude/commands/pfm-testing-manual.md` § Tiers.
- Keep scratch socket paths short: a long `TMUX_TMPDIR` hits "File name too long", and the failure looks like a tmux bug.
- Every K3 rule gets table-driven tests; every emitted shell line a golden file.
