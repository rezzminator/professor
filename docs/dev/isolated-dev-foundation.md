# Isolated Dev Foundation — worktree + container for pfm development

**Rulings:** (a) markdown-only waves stay on `develop` (`main` is release-only, moved by the release PR), code changes only in `.worktrees/`; (b) the mirror runs when a fenced wave fully closes — QA pass, orchestrator review with issues fixed, stable — then gitter merges and the host build runs; (c) one image for dev+e2e, files edited on the HOST worktree, the container mounts it for build/test only, and `infra/` at root holds the compose so the setup replicates every time.

## Contents

- [Problem](#problem)
- [The fence — four layers](#the-fence--four-layers)
- [Mechanics](#mechanics)
- [Fence knobs](#fence-knobs)
- [Unchanged](#unchanged)

## Problem

pfm development happens on the live checkout and ships straight onto the live box. `go build -o ~/.local/bin/pfm` swaps the binary the user's fleet tooling is running mid-session; `pfm install` rewires the live `~/.claude` settings, hooks, and shim; the e2e harness and jail tests, although jailed, share the box with the user's real work. Evidence from one evening: the CLI verb surface changed (#20) while live docs and muscle memory still called the retired forms; the live binary was swapped twice mid-session; a defect in picker synthesis shipped onto the box and produced fleet-invisible chats while the fleet manager itself was being rebuilt underfoot. The instrument being developed IS the instrument the user is holding.

This mirrors the pattern already proven in the user's other projects: development lives in a worktree with a fully isolated environment (own database, own container, own ports) and only verified work mirrors out.

## The fence — four layers

### 1. Worktree — code never changes on the live checkout

All train/code work happens in a `git worktree` under `.worktrees/{train-or-wave}/` (gitignored). The main checkout is the user's stable instrument: its binary, docs, and prompts change only by a gitter merge of verified work. The builder seat's cwd IS the worktree.

### 2. Container — one shared machine, a fresh run inside it

One long-lived dev container (`ubuntu:24.04` + zsh/tmux/git, pinned Go 1.27 carrying golang/go PR 83102's runtime guard (`infra/fence/go-runtime-patch.sh`), and the shellcheck, rumdl, Node and Herdr that `infra/fence/pinned-tools.sh` installs — the same checksum-verified installs CI's `gate` jobs run) per host — per main checkout, image key, compile flags and daemon version — serves every fenced call of every worktree (`infra/fence/shared.sh`). The first caller starts it; creation, admission, a caps update and each run's live reservation are serialized under one short host start lock, and a caps update never lands beneath another live run (§ Caps contract); executions overlap freely and never queue behind each other. Every call enters it with `docker exec` and runs inside namespaces of its own (`infra/fence/shared-run.sh`):

- Own pid and mount namespace, own `$HOME`, `/tmp`, `/var/tmp` and `/dev/shm`, removed when the run ends — `pfm install --yes` runs against that HOME, doctor runs in it, the shim sources into its zshrc. A process scan or a `pkill` sees this run alone.
- Scratch is RAM when the container has room, else disk: each `shared-run.sh` call first reads cgroup v2 `memory.max` and `memory.current` (under `PFM_FENCE_CGROUP_ROOT`, default `/sys/fs/cgroup`) in `scratch_uses_ram` and needs free memory of at least the sum of the six tmpfs caps plus `PFM_FENCE_HEADROOM_MIB`, computed per call from the scratch knobs (defaults: 3410 + 1024 = 4434 MiB). With room it mounts capped tmpfs on `/root` (default 256 MiB, mode 0700), `/tmp` (3072 MiB, 1777) and `/var/tmp` (16 MiB, 1777); when free memory is low or unreadable it binds the run's own disk directories (`home`, `tmp`, `vartmp`, modes 0700, 1777, 1777) over those three paths instead and prints one `shared-run: disk scratch:` line on stderr naming free and needed MiB (a failed read says `cgroup read failed` and `free unknown MiB`). In both cases `/dev/shm` stays a 64 MiB (default), 1777 tmpfs and the `STATE` (`/var/fence`) and `MNT` (`/pfm-fence`) paths are hidden behind 1 MiB (default), 0700 tmpfs each. Every tmpfs mount uses `noswap`, so an unsupported kernel fails closed instead of spilling to swap, and its pages count against the shared container's memory cap (5 GiB desktop, 24 GiB native, whose swap cap is zero: `--memory-swap` equals `--memory`). The persistent Go module, build and lint caches stay on disk under `/cache/{gomod,go-build,lint}`, so scratch never forces a cold rebuild. A run's disk is `/pfm-disk`, a per-run directory removed when the run exits, holding go's build work directory (`GOTMPDIR`); test scratch, the e2e homes and source fixtures among it, stays in `/tmp`. Production `fsync` and durability tests are not disabled.
- Own network namespace, loopback only, for every run, so a fixed test port never collides and the gate's egress verdict covers its own run alone; only `install`, which fetches from outside, and the interactive `iso shell` share the container's network, and `iso run` does only under `PFM_FENCE_NET=shared`.
- Own tmux server, own socket dir — fleet experiments (spawn/call/capture) run against run-local chats, never the live `cc-*`/`cx-*` sockets. The live-box law is physically satisfied, not just promised.
- Nothing publishes a port to the host unless a task explicitly asks.
- Builds land in the run's `~/.local/bin`, never the host's.
- Every run-shaping value is a knob in `fence_config_schema` (`infra/fence/shared.sh`), set per call by env — § Fence knobs.
- A new image key starts a new container. A worktree whose key changed leaves its old key's container; an old container no worktree uses any more drains its live runs, then exits, and two worktrees on different keys each keep their own warm container. Fence housekeeping runs detached, only when a container starts.
- Timing artifacts land on the host under `/tmp/{project}/fence/shared/{worktree}/timing/`.

### 3. The real-simulation fence — live traffic without the host

`dev.sh iso sim '<command>'` runs the `pfm-sim` target of the same image (`infra/fence/pfm-dev.Dockerfile`): pfm-dev plus what a real desktop brings to live traffic.

- Google Chrome from Google's apt repo, native on amd64 and arm64. The harvester's browser sidecar launches only Patchright's `chrome` channel, so Chromium would report MISSING. Google keeps only the current release, so Chrome is the fence's one unpinned tool; its version prints in every run's proof line.
- Real fonts and 2 GB of `/dev/shm`, and no display: the harvester's browser renders headless only. Docker's 64 MB default crashes renderers on heavy pages.
- `infra/fence/sim-entry.sh` bootstraps each run: it builds `pfm` from the worktree, preserves an explicitly supplied simulator config or seeds only a missing default with no Claude accounts/plugins, builds the standalone Harvester binary from `/harvester/cmd/harvester`, and runs `harvester setup` before writing `fetch.browser` on. This browser/converter fixture needs no Claude account or marketplace plugin; real Chrome and Harvester installation failures remain fatal. Any failed step prints `sim: BOOTSTRAP-FAILED — <step>` with its log tail, and the command never runs.
- Harvester state (the converter and browser sidecars) lives under `/root/.local/state/harvester` in a volume keyed by the worktree path, `pfm-sim-harvest-<worktree>-<cksum>`. It provisions once per worktree, and each worktree's atomically published `current` environment is never flipped by another. uv's package cache lives inside the same volume, so uv hardlinks: every sidecar-script edit publishes a new environment (the script is part of its digest) in seconds, instead of copying the full environment per edit. `dev.sh iso sim-reset` drops the volume; fence housekeeping (`infra/fence/housekeeping.sh`, step `checkouts`) removes it once its worktree is gone.

### 4. The mirror — landing on live is explicit and last

gitter merges worktree → develop only after in-fence verification (project gates + walker). The live install (`go build -o ~/.local/bin/pfm` + `pfm install --yes` on the host) is a separate, user-gated mirror step — never a side effect of a task finishing. "Ship = installed" is redefined: ship = installed **in the container**; the host install is the mirror.

## Mechanics

- `dev.sh` provides `iso {install|build|typecheck|verify|test|cover|all|status|e2e|shell} [project]`, `iso sim-reset`, `iso gate` (the full gate, also `.claude/scripts/test.sh --full`) and `iso {run|sim} <command…>`; `.claude/scripts/test.sh [<path>…]` formats, tests and checks what the branch changed since `develop`, or the named paths, in the same fence, and runs each new Go test on the base's code too. It answers in one screen within its hold (110 s, `--hold N`); exit 3 means the check still runs, and the same command joins it again. A green verdict is kept while everything it read is unchanged; when what it read cannot be told, any change to the checkout ends it. `--full` keeps its verdicts by gate step, and by Go package in the unit proof: a step `infra/fence/gate-blind.tsv` names runs in a view without the paths its row hides, so its verdict stands on the files left; any other step's stands on the whole checkout. Every action but `iso sim` is a `docker exec` into the shared container; `iso sim` is a Docker Compose run of its own `pfm-sim` container per call. The active checkout is read-only; Go and golangci-lint caches use container volumes. The engine-sync source (`infra/fence/fence-env.sh`: `$ENGINE_SYNC_SRC`, else the worktree's own `plugins/engine-sync` when it holds a `go.mod` — that checkout as it stands, uncommitted edits included, not necessarily the commit the tree under test pins — else the main checkout's) is mounted read-only at `/engine-sync`, and `infra/fence/engine-sync.sh` builds from it the binary pfm execs for every Codex and OpenCode artifact; an absent source is named by that build, never skipped. An invocation builds the image only when the key of its build inputs (the build context's files, the resolved Compose build block and the platform) differs from the image's `pfm.fence.inputs` label. The base image is pinned by digest; a current image starts without a build or registry lookup. Docker absent → loud `TOOLCHAIN-MISSING`, never a silent host fallback.
- `PFM_NPM_REGISTRY` is an optional image-build argument, empty by default, for dev and sim images. Compose passes `${PFM_NPM_REGISTRY:-}` to `pfm-dev`; `pfm-sim` inherits it. The shared tools-install `RUN` in `infra/fence/pfm-dev.Dockerfile` conditionally exports `NPM_CONFIG_REGISTRY` for that install only; package pins and integrity metadata remain unchanged. Empty leaves npm's default registry unchanged, and host npm policy is untouched. The image-input key includes resolved build arguments, so changing the registry invalidates the image. Mirror network installation is not verified; this override does not guarantee reachability or successful installation.
- `PFM_APT_MIRROR` is the apt twin, an optional image-build argument, empty by default: a network that blocks `archive.ubuntu.com` names its Ubuntu mirror (a URL such as `https://mirror.example/ubuntu`). Compose passes `${PFM_APT_MIRROR:-}` to `pfm-dev`; `pfm-sim` inherits it. A `RUN` before the first `apt-get` in `infra/fence/pfm-dev.Dockerfile` rewrites every Ubuntu archive and security URI in `/etc/apt/sources.list` and `/etc/apt/sources.list.d/*.sources` (the base image's deb822 `ubuntu.sources`) to it, and an arm64 base's `ubuntu-ports` URI to the mirror's `ubuntu-ports` beside it (`https://mirror.example/ubuntu-ports`); the Chrome stage inherits the rewritten sources. Empty leaves the sources unchanged. The image-input key includes resolved build arguments, so changing the mirror invalidates the image. Mirror reachability is not verified.
- `PFM_GOPROXY` is the Go twin, empty by default: a network that intercepts `proxy.golang.org`'s TLS names its Go module proxy. It is runtime only: Compose sets the container's `GOPROXY` from it and every shared-container run's `docker exec` passes it (a container already running takes the caller's current value), never as a build argument, so it stays out of the image-input key and changing it rebuilds nothing. `go.sum` and the checksum database still verify every module, and lanes keep `GOPROXY=off`. Empty is unset to Go, its default proxy. An image build on such a network still needs its TLS interception trusted, since the tools install fetches from `github.com` and `proxy.golang.org` directly: `PFM_EXTRA_CA_CERTS` below.
- `PFM_EXTRA_CA_CERTS` is the trust twin, empty by default: a network whose TLS interception proxy re-signs HTTPS with a private root CA names an absolute path to a PEM file of one or more CA certificates (such as `/etc/corp/root-ca.pem`). `infra/fence/local-env.sh` refuses a relative path, an unreadable file or one without a `-----BEGIN CERTIFICATE-----`, and exports the file's content, never its path, as one line of base64 in `PFM_EXTRA_CA_PEM_B64`; Compose passes `${PFM_EXTRA_CA_PEM_B64:-}` to `pfm-dev` as an image-build argument, `pfm-sim` inheriting it, so the image-input key changes with the certificates. A `RUN` right after the apt step that installs `ca-certificates`, before the first HTTPS download, writes each certificate to `/usr/local/share/ca-certificates/pfm-extra-ca-{n}.crt` and runs `update-ca-certificates`; every later stage and every container from the image inherits the store. curl, git, Go and Ubuntu's `python3` read the system store; the image sets `NODE_EXTRA_CA_CERTS` (Node, npm) and `SSL_CERT_FILE` (uv, the harvester's standalone Python) to `/etc/ssl/certs/ca-certificates.crt` for the tools that keep their own list. Empty leaves the store unchanged. The apt step runs before the certificates join the store, so an `https` `PFM_APT_MIRROR` behind the same proxy is not covered.
- This machine's values for all four live in the main checkout's gitignored `infra/fence/.env`, one `KEY=value` per line, `#` comments allowed. `infra/fence/local-env.sh` loads it for every caller of `infra/fence/fence-env.sh` (`dev.sh iso` and the lanes), from the main checkout and every linked worktree alike; a variable already set in the environment wins. A key other than the four, or a line that is not `KEY=value`, stops the caller with the line named.
- **Broken-state report:** every `iso` run prints the container hostname, the run's `$HOME`, its working directory and its run id as its first line (an `iso sim` run prints its `sim:` line first, and a BOOTSTRAP-FAILED run stops before the command and its fence line) — a run that cannot prove it is inside the fence did not run inside the fence. A host-toolchain fallback is impossible by construction (the verb IS the docker invocation).
- Builder briefs change one clause: all build through `dev.sh iso`, all test through `.claude/scripts/test.sh` as root `CLAUDE.md` § Fence says; never build to the host's `~/.local/bin`; never run `pfm install` on the host.
- CLAUDE.md § Process builds code flights inside the fence; blueprint/docs-only waves are markdown, cannot destabilize the box, and land on `develop` directly — ruling (a).

## Fence knobs

`fence_config_schema` (`infra/fence/shared.sh`) is the one source of run-shaping defaults, one row per knob with four required fields: `name|desktop-default|type|native-default`. A native field of `=` inherits the desktop default; a literal empty native field is an empty native default. Tuning native is one edit to that field — `PFM_FENCE_CPUS|6|cpu|20` to `PFM_FENCE_CPUS|6|cpu|16` — and leaves desktop unchanged. `.claude/scripts/dev.sh` sources `shared.sh` and runs `fence_config_init` before it sources `steps.sh` and `checks.sh`, so the resolved profile picks every default before either fills one: on `iso` always, and on `test`, `e2e`, `all` and `gate` inside the fence; `status`, `build` and `install` never query Docker. `fence_config_init` resolves the profile, then `fence_config_values` fills every unset name with the default of the resolved profile — the native field only under `PFM_FENCE_PROFILE=native` — validates it by type and exports it. An invalid supplied value exits non-zero with `iso: {name} must be {type} (got '{value}')` before any image build, container start or run — never a silent fallback. A name set in the environment, even to empty, keeps its value: an individual env override beats the profile.

### PFM_FENCE_PROFILE

`desktop`, `native` or `auto` (default `auto`); an explicit `desktop` or `native` wins. `auto` reads `docker info` once — `OSType`, `OperatingSystem`, `NCPU`, `MemTotal`, never the hostname: the daemon must be Linux (an `OSType` other than `linux`, or an unreadable one, is refused with the value named); an OS naming `Desktop` is always `desktop`; any other Linux daemon, whatever distribution it names (`Ubuntu`, `CentOS Stream`, `openSUSE`, `SLES`, anything), is `native` only when the daemon's `NCPU` and `MemTotal` cover the native defaults of `PFM_FENCE_CPUS` and `PFM_FENCE_MEM` (20 CPUs, 24g), else `desktop`, so a smaller native daemon keeps the conservative desktop defaults. A failed `docker info`, a CPU or memory report that is not a positive integer, a non-Linux `OSType` or any other profile value is a named `iso: PFM_FENCE_PROFILE …` error. Four native fields differ from desktop — `PFM_FENCE_CPUS` 20, `PFM_FENCE_MEM` 24g, `PFM_FENCE_TEST_P` 6, `STEPS_HEAVY_JOBS` 4 — and every other row inherits (`=`). Native therefore runs a 20-CPU, 24g container with unit `go test -p 6`, as many concurrent steps as its CPU quota (`STEPS_JOBS` stays empty) and 4 heavy steps at once; `PFM_FENCE_CPUSET` and `PFM_FENCE_GOMAXPROCS` stay empty. Desktop keeps the measured baseline (6 CPUs, 5g, scheduler auto). Each declared env override wins over either profile.

The native values are measured on the full gate, whose steps are CPU-bound: they burn about 2,000 CPU-seconds, and under 12 CPUs the container sat at its quota for the first 140 s of a 204 s gate. At equal host contention (tick deficit 45 %) the gate took 250.4 s under 12 CPUs and 12g and 188.8 s under 20 CPUs and 24g, 24.6 % less; under 20 the container took 13.6–14 cores of a host other work was loading. The quota is a ceiling, never a reservation: under contention the kernel divides CPU by cgroup weight whatever the quota, so a higher quota only lets a run use cores nothing else wants. Four heavy steps took the container's memory use to the 12g cap (12,287 of 12,288 MB) with no measurable memory stall; 24g leaves them room, and use peaks at 12.9 GB under it. A cpuset names machine-specific CPU IDs, so native ships none. An unbounded-scheduler candidate with an explicit `GOMAXPROCS` flaked on deadlines and is rejected. Each run's `fence:` line names `profile=`, `cpus=`, `mem=`, `cpuset=` and `GOMAXPROCS=` (`inherited` when unset).

### Types

| Type | Valid value |
| -------------- | ------------------------------------------------------------------------------------------ |
| `uint` | `0`, or a whole number without leading zeros up to 999999999 (Bash arithmetic would read `08` as octal) |
| `int` | positive integer, 1–999999999 |
| `optional_int` | empty, or an `int` |
| `number` | positive decimal, at most 1000000000 |
| `cpu` | decimal 0–1000000; `0` sets no CPU quota |
| `size` | strictly positive: a raw byte count of up to 18 digits (Docker inspect output such as `5GiB` as bytes), or up to 9 digits with a `k`, `m` or `g` suffix |
| `cpuset` | empty, or a Docker CPU list (`0-3,6`): ranges ascending, each CPU at most 1000000 |
| `duration` | positive integer with `ms`, `s`, `m` or `h` |
| `trace` | `err`, `x` or `off` |
| `network` | `private` or `shared` |
| `budget` | `unpinned` (record the wall, never judge it), or an `int` |

### Knob rows

Each default shown is the desktop default; native differs only where the row names it, every other native field inherits (`=`).

| Group | Knob (default) · type | Meaning |
| ------------- | --------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------- |
| Caps | `PFM_FENCE_CPUS` (6; native 20) · cpu; `PFM_FENCE_MEM` (5g; native 24g) · size; `PFM_FENCE_CPUSET` (empty) · cpuset; `PFM_FENCE_PIDS` (4096; native 8192) · uint | shared container CPU quota, memory cap (also `--memory-swap`: no swap), pinned CPUs (empty: unpinned), process limit with threads counted (0: none; native is at least 3 times the measured peak of the whole container, rounded up to a power of two) |
| Go | `PFM_FENCE_GOMAXPROCS` (empty) · optional_int | exported as `GOMAXPROCS` into each run; empty leaves it unset, inherited |
| Go | `PFM_FENCE_TEST_P` (empty; native 6) · optional_int; `PFM_FENCE_TEST_PARALLEL` (4) · int | unit `go test -p` (empty: the CPU cap) and `-parallel` |
| Go | `PFM_FENCE_TEST_COUNT` (1) · int; `PFM_FENCE_TEST_TIMEOUT` (30m) · duration | `go test -count`; unit `-timeout` |
| Go | `PFM_FENCE_AFFECTED_P` (empty), `PFM_FENCE_AFFECTED_PARALLEL` (empty) · optional_int; `PFM_FENCE_AFFECTED_TIMEOUT` (30m) · duration | affected-test (`.claude/scripts/test.sh`) `-p`, `-parallel` (empty: Go's default), `-timeout` |
| Go | `PFM_FENCE_E2E_P` (1) · int; `PFM_FENCE_E2E_PARALLEL` (empty) · optional_int; `PFM_FENCE_E2E_TIMEOUT` (30m) · duration | tagged e2e `-p`, `-parallel` (empty: Go's runtime default), `-timeout` |
| Go | `PFM_FENCE_RACE_TIMEOUT` (30m) · duration | race step `-timeout` |
| Go | `PFM_FENCE_SHARDS_CMD` (4) · int; `PFM_FENCE_SHARDS_UPDATE` (2) · int | test shards of `cmd/pfm` and `internal/update` (`pfm/scripts/test-shard.sh`) |
| Lifecycle | `PFM_FENCE_NET` (private) · network | `iso run` network: `private` is loopback only, `shared` the container's |
| Lifecycle | `PFM_FENCE_IDLE_S` (1800) · int; `PFM_FENCE_DAEMON_POLL_S` (2) · number | container with no live run exits after this long; its idle daemon's poll |
| Lifecycle | `PFM_FENCE_HEARTBEAT_S` (unset) · integer; `PFM_FENCE_BEAT_S` (0.5) · number | unset, only the caller's end of stream kills a run; set, also this long without a beat; feeder beat interval |
| Lifecycle | `PFM_FENCE_LOCK_TICKS` (3000) · int; `PFM_FENCE_LOCK_POLL_S` (0.2) · number | start-lock wait: ticks × poll (600 s) |
| Lifecycle | `PFM_FENCE_IMAGE_ATTEMPTS` (3), `PFM_FENCE_START_ATTEMPTS` (10), `PFM_FENCE_EXEC_ATTEMPTS` (2) · int; `PFM_FENCE_RETRY_S` (2) · number | image, container-start and `docker exec` tries; pause between |
| Lifecycle | `PFM_FENCE_START_RETRY_S` (1) · number; `PFM_FENCE_GONE_TICKS` (10), `PFM_FENCE_FEED_GRACE_TICKS` (30) · int | pause before retrying a start whose name is still in use; lock-poll ticks waiting for a stopped container to go; 0.1 s ticks the feeder waits for the CLI after the caller dies |
| Scratch | `PFM_FENCE_HOME_MIB` (256), `PFM_FENCE_TMP_MIB` (3072), `PFM_FENCE_VARTMP_MIB` (16), `PFM_FENCE_SHM_MIB` (64) · int | tmpfs caps of `/root`, `/tmp`, `/var/tmp`, `/dev/shm` |
| Scratch | `PFM_FENCE_HIDE_MIB` (1), `PFM_FENCE_HEADROOM_MIB` (1024) · int | each `STATE`/`MNT` hide tmpfs; free-memory margin above the caps for RAM scratch |
| Compose | `PFM_FENCE_COMPOSE_MEM` (3g), `PFM_FENCE_SIM_SHM` (2g) · size | Compose service memory and swap cap; `pfm-sim` `/dev/shm` |
| Gate | `PFM_FENCE_GATE_ALL_S` (198), `PFM_FENCE_GATE_PFM_S` (198), `PFM_FENCE_GATE_TEMPLATES_S` (32) · int | gate wall budget per target |
| Gate | `PFM_FENCE_GATE_TOLERANCE` (1.25), `PFM_FENCE_GATE_FAIL_FACTOR` (2) · number | warn above budget × tolerance; fail_factor × limit is named as the fail limit, never red |
| Gate | `PFM_FENCE_STEP_DEFAULT_S` (3600) · int | per-step bound, outside every `go test -timeout`: it catches a hang |
| Gate | `EGRESS_LISTEN_WAIT_S` (120), `EGRESS_END_WAIT_S` (120) · number | egress probe: hang-only bounds on the listener-ready and end-marker waits, each ended earlier by its event or the recorder's exit |
| Gate | `SKILL_TEST_SHARDS` (empty) · optional_int; `PFM_FENCE_SKILL_SHARD_MAX` (8) · int | skill-suite unittest shards (empty: the cores, at most the max) |
| Gate | `PFM_FENCE_HISTORY_LOCK_TICKS` (1200) · int | gate-history ledger append-lock wait, 0.1 s ticks (120 s) |
| Steps | `STEPS_JOBS` (empty) · optional_int; `STEPS_HEAVY_JOBS` (2; native 4) · int | step concurrency (empty: CPU quota rounded up, else `nproc`); heavy steps at once |
| Steps | `STEPS_BOUND_S` (empty) · optional_int | per-step bound (empty: `PFM_FENCE_STEP_DEFAULT_S`) |
| Steps | `STEPPROF_GRACE_TICKS` (20) · uint; `STEPPROF_TRACE` (err) · trace | 0.1 s ticks from TERM to KILL; xtrace mode (`err` failing commands, `x` every command, `off`) |
| Steps | `SAMPLER_INTERVAL_S` (0.5) · number; `SAMPLER_SPIN_ITERS` (10000) · int | sampler row interval; spin-probe loop length |
| Steps | `PFM_FENCE_SAMPLER_READY_TICKS` (50) · int | resource-sampler readiness wait, 0.1 s ticks (5 s) |
| Housekeeping | `PFM_FENCE_CONTAINER_MAX_HOURS` (6), `PFM_FENCE_BUILDCACHE_HOURS` (168), `PFM_FENCE_BUDGET_MINUTES` (120), `PFM_FENCE_SCRATCH_DAYS` (7) · int | forced container age; build-cache age; cache-budget check interval; scratch age |
| Housekeeping | `PFM_FENCE_BUILDCACHE_MINUTES` (1440) · int | interval between builder-prune checks, apart from the `PFM_FENCE_BUILDCACHE_HOURS` age |
| Housekeeping | `PFM_FENCE_BUILDCACHE_MB` (4000) · int | build-cache size limit, cache shared with an image not counted; Docker's build cache is one for the whole machine, so other projects' layers count and go too |
| Housekeeping | `PFM_FENCE_GOCACHE_MB` (4000), `PFM_FENCE_GOMOD_MB` (4000), `PFM_FENCE_LINTCACHE_MB` (2000) · int | cache volume budgets; the journey Go caches share the gocache and gomod ones |
| Housekeeping | `PFM_FENCE_DF_TIMEOUT_S` (120) · int | bound on `docker system df -v` |

The budget rows of `infra/fence/gate-budget.yml` name these env knobs, resolved through the schema; the defaults are the pinned walls. `docker-compose.yml` reads `PFM_FENCE_COMPOSE_MEM` and `PFM_FENCE_SIM_SHM`, required set by `fence_config_init`. The start, image and exec retry loops count their attempts knob. The established `STEPS_`, `STEPPROF_` and `SAMPLER_` names stay as they are, with no `PFM_FENCE_` alias.

### Caps contract

The caps are the one shared container's, shared by every live run. Admission, the caps update and the run's live reservation (`_fence_sh_reserve`) run under the same host start lock. A caller whose caps differ changes the container only when no other run is live; otherwise it changes nothing, prints `fence: CAPS CONFLICT requested cpus=… mem=… cpuset=… pids=… — running under live cpus=… mem=… cpuset=… pids=… (another run is live)` and runs under the live caps. There is no refusal option.

An idle container takes the new caps one of two ways. Docker update ignores a zero CPU quota (`PFM_FENCE_CPUS=0`) and an empty cpuset, so a request that clears a nonzero live quota or a nonempty live cpuset removes and recreates the idle container (`fence: recreating idle {name} to clear CPU quota or cpuset`); the cache volumes and timing data survive the recreation, and a refused removal warns and keeps the live caps. Every other difference goes through `docker update`, after which the container is inspected again: the receipt names the requested caps only when every field applied, else `WARN fence: … update did not apply every requested cap — using inspected live caps …` and the run records those effective caps.

A host run record whose caller is dead is reaped (`_fence_sh_reap_runs`) by removing its directory. The run's live reservation is a file in that directory, so it is released whichever container it was made for, with no docker call. A directory that cannot be removed warns and is retried by the next call.

Every record carries the effective caps, never the requested: each run writes `caps.tsv` (`profile`, `cpus`, `mem`, `cpuset`, `pids`) into its run directory and copies it to the host `.runs/{id}/`; `gate.meta` records `profile`, `cpus`, `mem`, `cpuset`, `gomaxprocs` and `pids`; `infra/fence/gate-history.sh` appends `worktree`, `run` and those six to the ledger sidecar `caps.tsv`, failing with `gate-history: LEDGER-NOT-WRITTEN` when it cannot.

### Fixed by design

These values are hardcoded on purpose, not tuning knobs:

- The canonical lane sequence runs serially, concurrency 1: its lanes accumulate shared state.
- Per-beat storm counts, fixtures and asserted test timing values are scenario data.
- Units, tmpfs modes (0700, 1777), namespace safety flags, paths, ports, cache identities, version pins and signal semantics.
- Per-package `.testtiming.yml` ceilings are regression policy, kept as declared budget files.
- The profiler's 0.1 s and egress readiness's 0.05 s polls are protocol resolution; parser output truncation and display widths.

## Unchanged

gitter-only git writes; the leak gate; the publication boundary; flight verification order.
