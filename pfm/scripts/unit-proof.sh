#!/usr/bin/env bash
# unit-proof.sh — builds and runs pfm/internal/testjail/unitproof: pfm's unit tier with every
# test binary inside a planted hostile host and, on Linux, every path syscall it makes judged before the
# kernel runs it, so each exec, file and socket reach outside the zones a unit test may touch is a row: the
# unit net's work list while the tier is red, its standing proof once green (the gate step pfm.unit-proof,
# infra/fence/checks.sh).
#
#   scripts/unit-proof.sh [--out DIR] [package…]   packages default ./...; DIR defaults to
#                                                    /tmp/{project}/unit-proof/{UTC}-{pid}, refused when it holds files
#
# The run: `go test -count=1 -json [-p N] -exec '{tool} exec {out}' {packages}` from the pfm module,
# its event stream in {out}/tests.json; N is PFM_FENCE_TEST_P where the fence sets it, the unit tier's
# package concurrency; UNIT_PROOF_TESTFLAGS, more go test flags, wins over these. The go tool itself is never
# traced or planted. In the fence and on a hosted runner the build is `-tags jail`, the one the jail tests'
# own run uses: each binary gets PFM_TEST_TIER=unit and skips the jail tests scripts/jailtests lists
# ({out}/jail-tests.tsv). Elsewhere such a binary refuses to run, so the build is untagged.
#
# The hostile ambient, what a lived-in machine would hand the binary:
#   environment  emptied but PFM_TEST_ARTIFACT_DIR, PFM_DEV_FENCE, GITHUB_ACTIONS, RUNNER_ENVIRONMENT, PFM_TEST_TIER;
#                HOME={out}/ambient/home (empty), PATH={out}/ambient/bin, HERDR_BIN_PATH={out}/ambient/bin/herdr,
#                CLAUDECODE=1, CLAUDE_CONFIG_DIR, CODEX_HOME, TMUX, TMUX_PANE and SHELL under {out}/ambient
#   umask        002
#   tripwires    {out}/ambient/bin holds a link to one tripwire under every executable name of the
#                caller's PATH; it appends `{name}⇥{argv}` to {out}/tripwire.log, prints
#                `UNIT-PROOF TRIPWIRE {name} {argv}` on stderr and exits 97, so a red run never
#                reaches the real tool
#   trace        Linux: a seccomp filter on the binary and all it starts stops each call that names a path
#                and each connect and bind until the supervisor has judged it (seccomp_unotify(2)); it needs
#                no privilege. macOS runs untraced.
#   split        Linux: a package the tool's table names runs its binary as that many traced processes at
#                once, the tests a traced `-test.list` run names dealt over them by `-test.run`, each
#                process judged on its own; go test reads their output in part order, and the verdict
#                adds the parts' reach rows up as the package's
#   leftovers    what a started program leaves running when the binary has ended is killed
#
# Judged (each call by its path, before it runs):
#   allowed      under a directory testjail makes directly under the system temp directory (a mkdir of
#                j{N}, u{N}, pfm-jail-home-{N}, pfm-jail-engine-sync-{N} or installer-proc-{N} by the same
#                process where nothing was yet), read and write; {out}/profile (the test
#                profiler's artifacts), read and write; /dev/null, read and write; read only: a checkout
#                file git does not ignore and each directory holding one, GOROOT, /proc, /sys, /dev,
#                /etc/ld.so.*, /etc/localtime, /etc/nsswitch.conf, /etc/passwd, the go tool's work
#                directory holding the binary, each ancestor directory of an allowed root (the path itself
#                only), and each row of pfm/.arch/unit-proof-allow.txt (`{glob}⇥{r|rw|absent}⇥{reason}`, an absent row only while the path does not exist, `*`
#                crossing `/`, a leading `{checkout}` or `{out}` standing for that root, a leading `{above}` for each directory above the checkout); a socket on a loopback address or a unix path under a run-made directory
#   residue      every other path (kind read or write); every exec after the binary's own (kind exec);
#                every other socket address (kind socket); each tripwire.log line (kind tripwire)
#   a relative path resolves against the working directory or descriptor the task holds at that moment, a
#   directory too deep to name spelled as `…` steps under the nearest one that has a name; a relative chdir is
#   no path; an open of an empty path looks nothing up; /proc/self/fd/N (a file the process opened, judged
#   at that open), the Go CPU profiler's open of a kernel mapping name ([vdso], [vsyscall], [vvar]) read
#   from /proc/self/maps, relative in the package directory, is no path; /dev/ptmx and, once the binary
#   opened it, /dev/pts/N (its own pseudo-terminal pair), read and write; a task killed inside a call never
#   ran it
#
# Output, in {out}: reads/{slug}.tsv, every path of the checkout a binary asked for, there or not, `?` for one
# in a directory too deep to name; tests.json; reach.tsv `package⇥kind⇥target⇥count⇥sample`; causes.tsv, one
# `cause⇥package⇥test⇥evidence` row per failing or skipping top-level test (subtests rolled up) then
# `cause⇥count` totals — cause is the first `UNIT-NET REFUSED {door}: {name}` as `{door}:{name}`, else
# `tripwire:{name}`, else `net-dir:{NAME}` for a path under `/u{digits}/{NAME}/`, else `skip:{message}`,
# else `unclassified`, its evidence the output line it came from (else the test's first failure line).
# stdout: on FAIL the first 40 reach rows, then the first 60 failing tests, each `--- FAIL {package}
# {test}` (a package that failed with no failing test: `(package)`) over up to 3 of its output lines;
# then the verdict, always the last line:
#   UNIT-PROOF {PASS|FAIL|ERROR} · tests {p} pass {f} fail {s} skip · reach {n} rows ({e} exec · {r} read ·
#   {w} write · {k} socket · {t} tripwire) · syscalls {traced|not traced ({os})} · {out}
# Exit 0 PASS: no failing test, no reach row, no skip naming a missing tool. 1 FAIL: any of those.
# BROKEN STATE, exit 2 ERROR {why}: the tool does not build, the filter cannot be installed, a call whose
# path cannot be read or named while its task lives, a call of another architecture, no judged binary, the
# checkout's file list or the packages' jail tests unreadable, an allow row without a reason, no test event, a reused out directory, a
# split binary whose test list cannot be read or names no test, a listed test no part started, a
# UNIT_PROOF_SHARDS word that is no `{package}={parts}`, a PFM_FENCE_TEST_P that is no positive integer —
# "could not look" never reads as a pass.
# UNIT_PROOF_SHARDS replaces the split table, `{package}={parts}` words; empty splits nothing.
set -uo pipefail

PFM="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
die() { echo "UNIT-PROOF ERROR $*"; exit 2; }

tool="$(mktemp -d)" || die "no directory to build the tool in"
trap 'rm -rf -- "$tool"' EXIT
# A linked worktree's .git names a path the fence cannot see, so the build asks git nothing.
go -C "$PFM" build -buildvcs=false -o "$tool/unitproof" ./internal/testjail/unitproof ||
  die "the tool $PFM/internal/testjail/unitproof does not build"
"$tool/unitproof" run "$PFM" "$@"
