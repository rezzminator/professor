# pfm — one entry point for building, gating, installing, and keeping the
# fleet's own processes honest.
#
# This file does NOT reimplement the repo gates. `.claude/scripts/dev.sh` owns
# `test`, `iso`, `verify`, and friends for every project; duplicating them here
# would create a second definition of "green" that drifts from the first. The
# targets below delegate to it, and add only what it does not own: the host
# mirror install, and the stale-process problem that install creates.
#
# THE STALE-PROCESS PROBLEM, stated once because every target below exists
# because of it: replacing ~/.local/bin/pfm does not touch a process already
# running the old image. The kernel keeps the replaced inode alive for it
# (Linux and macOS alike), so a days-old `pfm ls` picker keeps writing
# yesterday's decisions over today's fixes. It fails SILENTLY — the binary on
# disk is new, the behaviour is old, and nothing in between says a word.
# `make install` therefore stops every stale process it can see.

SHELL := /usr/bin/env bash
# Real exit codes: a failing command in a pipe fails the target, instead of the
# last command in the pipe deciding the verdict.
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := help

REPO    := $(abspath $(dir $(abspath $(lastword $(MAKEFILE_LIST))))..)
# The fenced runs' timing base on the host (infra/fence/shared.sh): /tmp/{project}/fence/shared/<worktree>/timing,
# {project} the main checkout's directory and <worktree> this tree's, each minus a leading dot.
FENCE_MAIN := $(abspath $(dir $(shell git -C "$(REPO)" rev-parse --path-format=absolute --git-common-dir 2>/dev/null)))
FENCE_TIMING := /tmp/$(patsubst .%,%,$(notdir $(FENCE_MAIN)))/fence/shared/$(patsubst .%,%,$(notdir $(REPO)))/timing
DEV     := $(REPO)/.claude/scripts/dev.sh
BIN     := $(HOME)/.local/bin/pfm
# The local build artifact lives in the repo's gitignored tmp/, never in the tree.
LOCAL   := $(REPO)/tmp/bin/pfm.dev
# The plugin submodule host-install builds unstamped, installing under its
# own reported version in {engine-sync home} (scripts/install-engine-sync.sh).
ENGINE_SYNC_SRC := $(REPO)/plugins/engine-sync
CROSSCHAT_SRC := $(REPO)/plugins/crosschat
# Stamped into every build below so `pfm --version` names the release it came
# from instead of the bare "dev" a plain `go build` leaves behind (issue #14
# F6). $(REPO)/VERSION, not a bare "VERSION" — this file runs from pfm/.
VERSION := $(shell cat $(REPO)/VERSION 2>/dev/null)
LDFLAGS := -ldflags "-X main.version=$(VERSION)"
# Pinned tools (infra/fence/tools.env): the host keeps them in TOOLS_BIN (gitignored
# tmp/), the fence image in /usr/local/bin. A tool missing from both is
# TOOLCHAIN-MISSING, never "use whatever golangci-lint is on PATH".
# Keyed by OS/arch: the fence mounts this tree read-only from a darwin host,
# so a linux container must never pick the host's binary — it finds nothing
# under its own key and falls through to PATH (/usr/local/bin in the image).
TOOLS_BIN ?= $(REPO)/tmp/tools/$(shell go env GOOS)-$(shell go env GOARCH)/bin
LINT  := $(firstword $(wildcard $(TOOLS_BIN)/golangci-lint) $(shell command -v golangci-lint 2>/dev/null))
COVER := $(firstword $(wildcard $(TOOLS_BIN)/go-test-coverage) $(shell command -v go-test-coverage 2>/dev/null))
# Coverage outputs: the fence mounts the tree read-only, so dev.sh iso points
# COVER_DIR at container HOME; on the host it lands in gitignored tmp/.
COVER_DIR ?= $(REPO)/tmp/cover
# lint-new judges lines changed since this ref — origin/main, the last release,
# for every caller (dev.sh, the gate, CI), so a local green is a CI green.
LINT_BASE ?= origin/main
# Package concurrency follows the fence's CPU cap: PFM_FENCE_TEST_P when the caller sets it
# (infra/fence/shared.sh hands it in), else the container's cgroup quota (/sys/fs/cgroup/cpu.max,
# rounded up), else the configured quota or available cores with no quota — the fenced unit captures in docs/dev/testing/concurrency-sweep.md.
# The tagged e2e suite has independent PFM_FENCE_E2E_* knobs in dev.sh.
# Resolve only when a test target expands TESTFLAGS, never for build/install/help.
# Explicit make variables must reach $(shell) on older GNU make too; quote
# their values as data, so malformed input reaches validation, not the shell.
fence_test_env = $(if $(filter undefined,$(origin $(1))),,$(1)='$(subst ','"'"',$($(1)))')
FENCE_TEST_CONFIG = $(shell $(call fence_test_env,PFM_FENCE_TEST_P) $(call fence_test_env,PFM_FENCE_TEST_PARALLEL) bash -c '. "$(abspath $(dir $(lastword $(MAKEFILE_LIST)))/../infra/fence/shared.sh)" && fence_config_values || exit 1; p="$$(fence_config_test_p)" || exit 1; printf "%s %s\n" "$$p" "$$PFM_FENCE_TEST_PARALLEL"' || echo CONFIG-INVALID)
TEST_P = $(word 1,$(FENCE_TEST_CONFIG))
TESTFLAGS ?= $(if $(findstring CONFIG-INVALID,$(FENCE_TEST_CONFIG)),$(error invalid fence test configuration; see named error above),-p $(TEST_P) -parallel $(word 2,$(FENCE_TEST_CONFIG)))

.PHONY: help build tools fmt fmt-check lint lint-new vet arch cover testflags timing sweep install host-install rollback \
        stale sweep-stale clean

help: ## List every target
	@echo "pfm targets — run as: make <target>"
	@echo
	@grep -hE '^[a-z-]+:.*?## ' $(MAKEFILE_LIST) \
	  | sort \
	  | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}'
	@echo
	@echo "Gates delegate to $(DEV) — this file never redefines them."

# ---------------------------------------------------------------- build ----

build: ## Compile to tmp/bin/pfm.dev (a local artifact, never the shipped path); its absolute path is the last line
	@mkdir -p $(dir $(LOCAL))
	go build $(LDFLAGS) -o $(LOCAL) ./cmd/pfm
	@echo "built: $(LOCAL)"

tools: ## Install the pinned tools from infra/fence/tools.env into TOOLS_BIN
	TOOLS_BIN=$(TOOLS_BIN) bash $(REPO)/infra/fence/tools.sh

# need-tool <var>: name the missing tool as TOOLCHAIN-MISSING instead of a bare
# "command not found" three lines into a recipe.
define need-tool
	@test -x "$($(1))" || { echo "$(1): TOOLCHAIN-MISSING — run 'make tools' (infra/fence/tools.env)" >&2; exit 1; }
endef

fmt: ## Rewrite formatting in place (gofumpt + gci + golines via golangci-lint fmt)
	$(call need-tool,LINT)
	@# golangci-lint fmt sees files for both kernels in one pass, including
	@# build-tagged files. Golines and gofumpt can need another pass to settle.
	@for pass in 1 2 3; do \
	  $(LINT) fmt ./... 2>&1 | grep -v '^level=' || true; \
	  if [ -z "$$($(LINT) fmt --diff ./... 2>/dev/null)" ]; then echo "fmt: stable after $$pass pass(es)"; exit 0; fi; \
	done; echo "fmt: did not converge in 3 passes — a formatter fight; run 'make fmt-check' to see the files" >&2; exit 1

fmt-check: ## Fail if anything is unformatted, naming the files
	$(call need-tool,LINT)
	@bash scripts/fmt-check.sh "$(LINT)"

lint: ## Every finding in the module — the burn-down view
	$(call need-tool,LINT)
	$(LINT) run ./...

# Inside the fence a linked worktree's .git names a host path; dev.sh iso hands
# the mounted git dir over as PFM_DEV_REPO_GIT_DIR, and golangci-lint's own
# `git diff` gets it through GIT_DIR — scoped to THIS command only: exported
# fence-wide it hijacks every `git init` the test suite runs.
FENCE_GIT := $(if $(PFM_DEV_REPO_GIT_DIR),GIT_DIR=$(PFM_DEV_REPO_GIT_DIR) GIT_WORK_TREE=$(PFM_DEV_REPO_WORK_TREE) GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.directory GIT_CONFIG_VALUE_0=*,)
# LINT_PKGS: the packages lint-new analyzes; empty, scripts/lint-pkgs.sh picks the changed ones.
# .claude/scripts/test.sh passes only its named files' packages.
LINT_PKGS ?=
# GOMEMLIMIT: a change to a widely imported package (testjail, deps) leaves the
# lint cache cold for its importers; golangci-lint then peaked at 1752 MiB and
# was OOM-killed in the 2 GiB fence. Capped at 1000MiB it peaked at 1289 MiB.
lint-new: ## Findings on lines changed since LINT_BASE (origin/main) — the gate view
	$(call need-tool,LINT)
	@pkgs='$(LINT_PKGS)'; \
	if [ -z "$$pkgs" ]; then pkgs="$$($(FENCE_GIT) bash scripts/lint-pkgs.sh '$(LINT_BASE)')" || exit 1; fi; \
	if [ -z "$$pkgs" ]; then echo "lint-new: no Go file changed since $(LINT_BASE) — nothing to lint"; exit 0; fi; \
	set -x; $(FENCE_GIT) GOMEMLIMIT=1000MiB $(LINT) run --new-from-merge-base=$(LINT_BASE) $$pkgs

vet: ## go vet the whole module, the unit tier untagged and the jail tier under -tags jail
	go vet ./...
	go vet -tags jail ./...

# Suites never run on the host: there `cover` runs in the fence instead (scripts/platform.sh platform_in_fence).
IN_FENCE := $(shell . "$(REPO)/scripts/platform.sh" && platform_in_fence && echo 1)
ifneq ($(IN_FENCE),1)
cover:
	bash "$(DEV)" iso cover pfm
else
cover: ## Unit coverage (cross-package) + any e2e GOCOVERDIR run, merged and thresholded
	$(call need-tool,COVER)
	rm -rf "$(COVER_DIR)/unit" && mkdir -p "$(COVER_DIR)/unit"
	go test -tags jail ./... -count=1 -timeout 30m -coverpkg=./... -covermode=atomic -args -test.gocoverdir="$(COVER_DIR)/unit"
	@dirs="$(COVER_DIR)/unit"; \
	if ls "$(COVER_DIR)/e2e"/covmeta.* >/dev/null 2>&1; then dirs="$$dirs,$(COVER_DIR)/e2e"; fi; \
	echo "cover: merging $$dirs"; \
	go tool covdata textfmt -i="$$dirs" -o "$(COVER_DIR)/merged.out"
	$(COVER) --config=.testcoverage.yml --profile="$(COVER_DIR)/merged.out" \
	  --breakdown-file-name="$(COVER_DIR)/breakdown.json"
endif

arch: ## Architecture ratchet: size ceilings, one façade per mechanism, no new twins (baselines in .arch/)
	bash scripts/arch-check.sh

# ----------------------------------------------------------------- gate ----
# Both delegate. dev.sh is the single definition of this project's gate: it
# runs the unit tests (scripts/unit-proof.sh) and the jail tests (scripts/test-shard.sh)
# with $(TESTFLAGS), hands both streams to
# `scripts/test-timing.sh --check` (its own "pfm: test timing (budget)" row —
# a run over pfm/.testtiming.yml's budgets is red, offender named), and the
# e2e row the same way. TESTFLAGS travels through the environment so this
# file stays a delegate, never a second definition of `go test`'s flags.

testflags:
	@printf '%s\n' '$(TESTFLAGS)'

timing: ## Print the most recently written suite timing TSV
	@python3 -c 'from pathlib import Path; import sys; files = [p for p in Path(sys.argv[1]).rglob("*.tsv") if p.name.startswith(("unit", "e2e"))]; p = max(files, key=lambda p: p.stat().st_mtime) if files else None; sys.exit("timing: no suite TSV — run the test gate first") if p is None else print(str(p) + "\n" + p.read_text(), end="")' "$(FENCE_TIMING)"

sweep: ## Measure the fenced concurrency sweep and publish its report
	bash scripts/test-sweep.sh --preflight
	cd "$(REPO)" && bash .claude/scripts/dev.sh iso run 'bash pfm/scripts/test-sweep.sh --run --wait-quiet --label fence --out /pfm-timing/sweep-fence.tsv --json /pfm-timing/sweep-json'
	bash scripts/test-sweep.sh --report "$(FENCE_TIMING)/sweep-fence.tsv"

# -------------------------------------------------------------- install ----

install: ## Swap in a new build and sweep obsolete processes, keeping the chat servers open chats still hold
	@$(MAKE) --no-print-directory host-install
	@$(MAKE) --no-print-directory sweep-stale
	@echo
	@echo "install: complete — binary swapped, obsolete processes swept; the chat servers open chats still hold are kept."
	@# Order is the safety: nothing is killed until the new binary is in place.
	@# A failed build or smoke test changes nothing, so a failure never leaves
	@# the host with the old processes gone and no working replacement.

host-install: ## Build engine-sync from plugins/engine-sync unstamped, install into {engine-sync home}/versions/{reported version} and link bin/engine-sync; build + smoke-test a new pfm beside ~/.local/bin/pfm, preview its install (pfm install --check), build crosschat from plugins/crosschat into {crosschat home}/bin/{version} and link bin/crosschat, then swap pfm in atomically (previous kept as pfm.prev); refuses a downgrade unless FORCE=1, and a refusing check unless SKIP_INSTALL_CHECK=1
	@bash "$(REPO)/pfm/scripts/install-downgrade-guard.sh" "$(BIN)" "$(REPO)"
	@# A refusal above (exit 1) or an ERROR (exit 2) stops here, before the
	@# build even starts — $(BIN) is never touched. FORCE=1 in the
	@# environment (`FORCE=1 make host-install`) passes straight through to
	@# the guard and prints a FORCED line instead of refusing.
	@mkdir -p "$$(dirname "$(BIN)")"; \
	tmp="$$(mktemp "$(BIN).new.XXXXXX")"; \
	journal="$$(mktemp -d "$(BIN).engine-sync.XXXXXX")"; \
	completed=0; \
	trap 'if [ "$$completed" = 0 ] && [ -f "$$journal/path" ]; then \
	  es_link="$$(cat "$$journal/path")"; \
	  if [ "$$(readlink "$$es_link" 2>/dev/null || true)" = "$$(readlink "$$journal/installed")" ]; then \
	    if [ -L "$$journal/previous" ]; then \
	      restored=0; cp -P "$$journal/previous" "$$journal/restore" && mv -f "$$journal/restore" "$$es_link" && restored=1; \
	    else restored=0; rm -f "$$es_link" && restored=1; fi; \
	    if [ "$$restored" = 1 ]; then echo "host-install: restored engine-sync stable link $$es_link after refused pfm swap" >&2; \
	    else echo "host-install: FAILED to restore engine-sync stable link $$es_link" >&2; fi; \
	  else echo "host-install: engine-sync stable link changed concurrently; kept $$es_link" >&2; fi; \
	fi; rm -f "$$tmp"; rm -rf "$$journal"' EXIT; \
	ENGINE_SYNC_LINK_JOURNAL="$$journal" bash "$(REPO)/pfm/scripts/install-engine-sync.sh" "$(ENGINE_SYNC_SRC)"; \
	go build $(LDFLAGS) -o "$$tmp" ./cmd/pfm || { echo "host-install: build FAILED — $(BIN) untouched" >&2; exit 1; }; \
	reported="$$("$$tmp" --version 2>&1)" || { echo "host-install: smoke test FAILED ($$reported) — $(BIN) untouched" >&2; exit 1; }; \
	case "$$reported" in *"$(VERSION)"*) ;; \
	  *) echo "host-install: smoke test reported '$$reported', not $(VERSION) — $(BIN) untouched" >&2; exit 1;; esac; \
	if [ "$${SKIP_INSTALL_CHECK:-}" = 1 ]; then \
	  echo "host-install: SKIPPED the install check (SKIP_INSTALL_CHECK=1) — pfm install --check not run" >&2; \
	else \
	  checkrc=0; checked="$$("$$tmp" install --check 2>&1)" || checkrc=$$?; \
	  if [ $$checkrc -eq 0 ]; then echo "$$checked"; else \
	    printf '%s\n' "$$checked" >&2; \
	    echo "host-install: the new binary's install check refuses this host (exit $$checkrc) — $(BIN) untouched; build it with make -C $(REPO)/pfm build and run its doctor for the fixes, or swap anyway with SKIP_INSTALL_CHECK=1" >&2; \
	    exit 1; \
	  fi; \
	fi; \
	bash "$(REPO)/pfm/scripts/install-crosschat.sh" "$(CROSSCHAT_SRC)" || { echo "host-install: the crosschat install FAILED — $(BIN) untouched" >&2; exit 1; }; \
	kept=""; if [ -x "$(BIN)" ]; then cp -f "$(BIN)" "$(BIN).prev" && kept="; previous kept at $(BIN).prev"; fi; \
	mv -f "$$tmp" "$(BIN)"; completed=1; \
	echo "installed: $(BIN) ($$reported$$kept)"
	@# The new binary answers `pfm install --check` before the swap. Any
	@# refusal keeps $(BIN) untouched and prints the check's own answer.
	@# crosschat goes in last before the swap: this pfm runs no chat verb without it, and
	@# nothing after it can refuse, so no rollback ever has to put an older one back.
	@# SKIP_INSTALL_CHECK=1 skips the check; FORCE=1 is the downgrade guard's.
	@# Never write onto the running path directly: an executing binary gives
	@# ETXTBSY. The build lands BESIDE the target — same directory, same
	@# filesystem — so the final mv is a rename(2): atomic, never a
	@# copy-over-the-running-image. Processes already running keep their own
	@# image, which is exactly why the sweep below has to exist.

rollback: ## Restore ~/.local/bin/pfm from pfm.prev atomically, and rerun its pfm install --yes
	@[ -x "$(BIN).prev" ] || { echo "rollback: no $(BIN).prev to restore — $(BIN) left as is" >&2; exit 1; }
	@tmp="$$(mktemp "$(BIN).rollback.XXXXXX")"; \
	cp -f "$(BIN).prev" "$$tmp" && chmod 755 "$$tmp" && mv -f "$$tmp" "$(BIN)" \
	  || { rm -f "$$tmp"; echo "rollback: FAILED to restore $(BIN) from $(BIN).prev" >&2; exit 1; }; \
	echo "rollback: restored $(BIN) from $(BIN).prev"
	@"$(BIN)" install --yes \
	  || echo "rollback: the restored binary's pfm install --yes failed — run pfm doctor" >&2

# --------------------------------------------------------------- stale -----

stale: ## List pfm processes still running a replaced binary (Linux and macOS)
	@"$(BIN)" internal stale --binary "$(BIN)"
	@# One implementation, in Go (internal/stale): a process is stale when the
	@# file it executes — /proc/<pid>/exe on Linux, lsof's program entry on
	@# macOS — is not the file now at $(BIN), by device and inode. "none" and
	@# "could not look" print differently and the latter exits non-zero.

sweep-stale: ## Kill obsolete pfm processes running a replaced binary, keep the chat servers open chats still hold, then prove none obsolete remain
	@"$(BIN)" internal stale --sweep --binary "$(BIN)"
	@# TERM, KILL after 3s, then a re-scan that fails loudly on a survivor. It
	@# signals only images that are not $(BIN), so a process of the binary just
	@# installed is never touched.

clean: ## Remove local build artifacts
	rm -f $(LOCAL)
	@echo "clean: removed $(LOCAL)"
