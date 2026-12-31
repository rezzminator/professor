# infra — the fence, the plugin lab, and the README cards

Three independent things share this directory; nothing here is one system.

```
infra/
  README.md                      this file — the map
  fence/                         the isolated dev fence — build/test in one shared container, a fresh run per call
  plugin-lab/                    the plugin lab — a plugin checkout in a real, isolated, metered Claude Code session
  readme-cards/                  the README section-card recorder (screenshots/motion clips)
```

## fence/

Development must never destabilize the live box: code changes happen in a git worktree under `.worktrees/`, and every build/test runs inside the one shared `pfm-dev` container (`shared.sh`), each call a `docker exec` with that worktree read-only at `/worktree` and its own namespaces (`shared-run.sh`) — own HOME and `/tmp`, own tmux, no published ports. Files are edited on the host; the container only builds and tests. Design and law: `docs/dev/isolated-dev-foundation.md`.

`docker-compose.yml` + `pfm-dev.Dockerfile` build the image (Go pinned to `pfm/go.mod`, Node to the mirror compilers' minimum); `fence-env.sh` resolves the `PFM_DEV_*` mount contract every caller sources; `tools.env` + `tools.sh` pin the dev tools `make tools` installs on the host and bakes into the image.

The same Dockerfile's `pfm-sim` target is the real-simulation fence: pfm-dev plus Google Chrome, which runs headless only, and 2 GB of shared memory. `sim-entry.sh` builds and installs `pfm` from the worktree, then uses the separately mounted plugin source to build the standalone `harvester` binary and run `harvester setup` with its browser rung on. Harvester state persists per worktree in `pfm-sim-harvest-<worktree>-<cksum>`, `dev.sh iso sim-reset` drops it, and fence housekeeping (`infra/fence/housekeeping.sh`) removes it once its worktree is gone.

`fence/tests/` holds the fence scripts' own tests, run by the gate as `templates.fence.<stem>` steps; `fence/journey/` runs the journey suite (`pfm/journey/`) in a disposable systemd machine.

Entry point — from the worktree checkout:

```bash
.claude/scripts/test.sh                  # everything that differs from develop: formatted, tested, checked, new Go tests proven
.claude/scripts/test.sh <path>...        # the same for those paths alone
.claude/scripts/test.sh --full           # the full gate; again after an edit: only the steps it can reach
.claude/scripts/test.sh --here ...       # on this machine even while it is overloaded; without it the tests then go to GitHub
.claude/scripts/dev.sh iso run '<command>'  # a probe the test command does not cover
.claude/scripts/dev.sh iso shell         # interactive shell, a fresh run
.claude/scripts/dev.sh iso sim 'harvester --refresh --json https://example.com/'  # live traffic, real Chrome
```

A run builds the image only when its image key changed, then prints the fence proof (`fence: container=… HOME=/root work=… run=…`); a run that cannot print it did not run inside the fence. Docker absent reports `TOOLCHAIN-MISSING` — never a silent host fallback.
