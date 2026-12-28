---
paths:
  - "pfm/**/*_test.go"
  - "pfm/**/testdata/**"
  - "pfm/e2e/**"
  - "pfm/journey/**"
  - "pfm/scripts/*_test.sh"
  - "infra/**/*_test.sh"
  - "infra/**/tests/**"
  - "infra/fence/journey/**"
  - "infra/fence/gate-fixtures/**"
  - "scripts/test-*.sh"
  - "scripts/shtest*.sh"
  - "scripts/fresh-install-test.sh"
  - ".claude/scripts/test.sh"
---

# A pfm test runs through `test.sh`, in its own tier, on nothing it did not create

Binds every agent writing or running pfm's tests or a shell test; the commands are root `CLAUDE.md` § Fence.

- `test.sh` is done when its first line begins `VERDICT PASS`; at exit 3 type the same command again, never hunt its log. Any runner, `go test` inside `iso run` too, that exits 0 with no test run is red.
- Green verdicts nothing touched are kept: after its last fix, a red gate's too, the lander goes straight to `--full`.
- `test.sh` does not prove a journey step (it only vets it; run its branch: `bash infra/fence/journey/run.sh -run 'Journey/{node path}$'`), coverage (`.claude/scripts/dev.sh iso cover pfm`, floors `pfm/.testcoverage.yml`; `--full` skips it too) or a plugin named by path (no argument runs the plugin's own check).
- Above the unit tier, a test's home follows what it reaches: a real tmux, process or lock → `{name}_jail_test.go`; the built pfm across installs or processes → `pfm/e2e/`; what the owner types → `pfm/journey/`.
- Never touched, in any tier: a live chat socket, a real engine or provider account, the host's `$HOME` and `~/.local/bin`.
- A new or changed owner-visible command or flow lands in one commit with its journey step, hung in `pfm/journey/tree_test.go` and watched red, a chat verb with its cells in `pfm/journey/doors_cells_test.go`; a removed one takes its step along.
- An escaped bug's fix lands with an assertion on the step or test that walked past it, its comment naming the escape.
- A journey step reads machine-wide state (schedules, picker rows, the chats list) only through an id it created.
- A missing tool is never a skip; any other skip is a row with its reason in `pfm/scripts/known-skips.tsv`.
- A test guarding a race joins `CHECKS_PFM_RACE_TESTS` (`infra/fence/checks.sh`), else no gate runs it under `-race`; an added `t.Parallel` is proven by `.claude/scripts/dev.sh iso run 'cd pfm && CGO_ENABLED=1 go test -race -count=3 ./{package}'`.
- A package may run split across processes: a test relies on no other top-level test having run, and on no fixed port, path or name.
- A tmux or unix socket directory is `testjail.ShortRoot(t)`: `t.TempDir()` carries the test's name, and the too-long path fails like a tmux bug.
- A file the test runs is written by `testjail.WriteExecutable`: beside a parallel fork, `os.WriteFile` makes it ETXTBSY.
- A parallel test's fork keeps a closed listener or flock alive until its exec: a test expecting a refused dial stays serial, one expecting a busy account guard calls `acquireAccountGuardWithin(dir, false, 0)`.
- A test counting allocations or heap is serial and calls `testjail.PauseFlightRecorder(t)` first.
- Goldens: the fence mounts the checkout read-only, so `PFM_UPDATE_GOLDENS=1` runs on a scratch copy inside `iso run`; read the diff, then apply it on the host.
- An engine probe runs `command codex` (`codex` is a shell function) with `</dev/null`, or it hangs.
- `PFM_TEST_PROFILE=cpu` kills exec'd children: only on one package that starts none, never in a gate.
