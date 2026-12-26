#!/usr/bin/env bash
# unit-proof.sh — builds and runs pfm/internal/testjail/unitproof: pfm's unit tier with every test binary
# inside a planted hostile host (emptied environment, empty HOME, a tripwire under every executable name of
# the caller's PATH) and, on Linux, every path, exec and socket call judged by a seccomp supervisor before
# the kernel runs it, so each reach outside the zones a unit test may touch is a row: the unit net's work
# list while the tier is red, its standing proof once green (the gate step pfm.unit-proof,
# infra/fence/checks.sh). macOS runs untraced. The zones and the hostile ambient are the tool's
# (zones.go, ambient.go, judge.go); extra allowed paths are rows of pfm/.arch/unit-proof-allow.txt,
# `{glob}⇥{r|rw|absent}⇥{reason}`.
#
#   scripts/unit-proof.sh [--out DIR] [package…]   packages default ./...; DIR defaults to
#                                                    /tmp/{project}/unit-proof/{UTC}-{pid}, refused when it holds files
#
# Knobs: PFM_FENCE_TEST_P the package concurrency; UNIT_PROOF_TESTFLAGS more go test flags, winning over it;
# UNIT_PROOF_SHARDS `{package}={parts}` words replacing the split table, empty splitting nothing.
# Output in {out}: reads/{slug}.tsv, tests.json, reach.tsv, causes.tsv. Last stdout line:
#   UNIT-PROOF {PASS|FAIL|ERROR} · tests {p} pass {f} fail {s} skip · reach {n} rows ({e} exec · {r} read ·
#   {w} write · {k} socket · {t} tripwire) · syscalls {traced|not traced ({os})} · {out}
# Exit 0 PASS: no failing test, no reach row, no skip naming a missing tool. 1 FAIL: any of those.
# BROKEN STATE, exit 2 ERROR {why}: the run could not look (the tool does not build, the filter does not
# install, a call or list cannot be read, nothing was judged) — never read as a pass.
set -uo pipefail

PFM="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
die() { echo "UNIT-PROOF ERROR $*"; exit 2; }

tool="$(mktemp -d)" || die "no directory to build the tool in"
trap 'rm -rf -- "$tool"' EXIT
# A linked worktree's .git names a path the fence cannot see, so the build asks git nothing.
go -C "$PFM" build -buildvcs=false -o "$tool/unitproof" ./internal/testjail/unitproof ||
  die "the tool $PFM/internal/testjail/unitproof does not build"
"$tool/unitproof" run "$PFM" "$@"
