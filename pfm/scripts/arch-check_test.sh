#!/usr/bin/env bash
# shellcheck disable=SC2015,SC2016,SC2059 # planted bodies are literal printf formats and unexpanded shell
# Proves the CHECK lines of arch-check.sh: each row plants a violation (or its clean twin) in a throwaway
# git repo and runs only the check under test (--only), asserting the whole CHECK line and the exit
# status; the last rows run the whole script, for order, the exit fold and a killed job.
set -uo pipefail

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
SUT="${SUT:-$ROOT/scripts/arch-check.sh}"
SHTEST_TAG=pfm-arch-check-test
# shellcheck source=../../scripts/shtest.sh
source "$ROOT/../scripts/shtest.sh"

# put <file> <printf format>: writes it under $R; add appends.
put() { case $1 in */*) mkdir -p "$R/${1%/*}" ;; esac; printf -- "$2" > "$R/$1"; }
add() { printf -- "$2" >> "$R/$1"; }
# fresh <name>: a copy of the base fixture, named by $R.
fresh() { R="$T/$1"; mkdir -p "$R" && cp -a "$T/base/." "$R/"; }
# arch [arg...]: the script over $R. The fixture is its own git repo, so the fence's mounted-repo
# overrides are dropped: with them set, repo_git enumerates the MOUNTED repo and lists no file here.
arch() { env -u PFM_DEV_REPO_GIT_DIR -u PFM_DEV_REPO_WORK_TREE PFM="$R" bash "$SUT" "$@" </dev/null 2>/dev/null; }
status_of() { case $1 in FAIL) echo 1 ;; ERROR) echo 2 ;; *) echo 0 ;; esac; }
line_of() { printf 'CHECK %-22s %-7s %s' "$1" "$2" "$3"; }
# check <name> <id> <verdict> <detail> [arg...]: that check alone over $R: its whole line and exit status.
check() {
  local name=$1 id=$2 out rc
  out=$(arch --only "${id%%-*}" "${@:5}"); rc=$?
  eq "$name" "$(line_of "$id" "$3" "$4") rc=$(status_of "$3")" "$(grep "^CHECK $id " <<<"$out") rc=$rc"
}
# listing <name> <verdict> <id> <detail> <sites> <arg...>: a listing mode's whole output.
listing() {
  local name=$1 out rc
  out=$(arch "${@:6}"); rc=$?
  eq "$name" "${5:+$5$'\n'}$(line_of "$3" "$2" "$4") rc=$(status_of "$2")" "$out rc=$rc"
}
# stub <tool> <shell lines...>: a $R/bin/<tool> running those lines before the real tool.
stub() {
  local tool=$1; shift
  mkdir -p "$R/bin"
  printf '%s\n' '#!/usr/bin/env bash' "$@" "exec $(command -v "$tool") \"\$@\"" > "$R/bin/$tool"
  chmod +x "$R/bin/$tool"
}

# ---- the base fixture: three packages that log, a git repo, an empty .arch --

R="$T/base"
mkdir -p "$R/.arch"
for p in loud obs; do put "internal/$p/$p.go" "package $p\n\nimport \"log\"\n\nfunc Shout() { log.Printf(\"hello\") }\n"; done
put cmd/pfm/main.go 'package main\n\nimport (\n\t"fmt"\n\t"os"\n)\n\nfunc main() { fmt.Fprintln(os.Stderr, "usage") }\n'
git -C "$R" init -q && git -C "$R" -c user.email=t@example.invalid -c user.name=t add -A || { bad "could not build the git fixture"; shtest_end; exit 1; }

# ---- C31: every package has a commented front door --------------------------

fresh front-door
c31() { check "C31: $1" C31-front-door "$2" "$3"; }
: > "$R/.arch/front-door.txt"
c31 "a package with no commented front door is counted" FAIL "cmd/pfm (new 1) internal/loud (new 1) internal/obs (new 1) "
sed -i '1i// Package obs is the fixture log.' "$R/internal/obs/obs.go"
sed -i '1i// Package main is the fixture CLI.' "$R/cmd/pfm/main.go"
put internal/loud/loud.go '// Package loud shouts.\n//\n// bigwhisper.go: quiet.\npackage loud\n'
put internal/loud/whisper.go 'package loud\n'
c31 "a menu naming only a longer file name misses the file" FAIL "internal/loud (new 1) "
put internal/loud/loud.go '// Package loud shouts.\n//\n//   - whisper.go: quiet.\npackage loud\n'
put internal/two-words/twowords.go '// Package twowords is named for its package clause.\npackage twowords\n'
c31 "a full menu, and a door named for the package clause, pass" PASS "0 in 0 keys, none above baseline"
put .arch/front-door.txt 'internal/loud 1\n'
put internal/loud/loud.go '// Package loud shouts.\npackage loud\n'
c31 "a baselined gap passes" PASS "1 in 1 keys, none above baseline"
put internal/loud/hush.go 'package loud\n'
c31 "a gap over its baseline fails" FAIL "internal/loud (1->2) "
put internal/loud/loud.go '// Package loud shouts: whisper.go, hush.go.\n\npackage loud\n'
put internal/gone/other.go '// Package gone has no gone.go.\npackage gone\n'
c31 "a comment cut off from the package clause, and a missing door file" FAIL "internal/gone (new 2) internal/loud (1->3) "

# ---- setup: no Go sources ---------------------------------------------------

fresh no-sources
find "$R" -name '*.go' -delete
out=$(arch); rc=$?
eq "setup: a tree without Go sources is ERROR, never a clean pass" "$(line_of setup ERROR "no Go sources listed under $R — the enumerator did not run") rc=2" "$out rc=$rc"

# ---- C12: pfm/CLAUDE.md cites only what exists ------------------------------

fresh claude-pointers
c12() { check "C12: $1" C12-claude-pointers "$2" "$3"; }
: > "$R/.arch/claude-dangling.txt"
put CLAUDE.md 'PFM_NOT_READ\n'
c12 "a knob absent from production sources" FAIL "new: PFM_NOT_READ "
put internal/loud/loud.go 'package loud\nconst X = "PFM_X"\n'
put CLAUDE.md 'PFM_X\n'
c12 "a declaration without a use" FAIL "new: PFM_X "
add internal/loud/loud.go 'var _ = X\n'
c12 "a declaration with a use passes" PASS "0 baselined, 0 new"
put CLAUDE.md 'PFM_X\n`croot/`\n'
c12 "a directory that does not exist" FAIL "new: croot/ "
mkdir -p "$T/croot"
c12 "a directory at the repo root passes" PASS "0 baselined, 0 new"
put CLAUDE.md 'PFM_X\n`gen/`\n'
printf '/gen/\n' > "$T/.gitignore"
c12 "a gitignored generated directory passes" PASS "0 baselined, 0 new"
rm -f "$T/.gitignore"

# ---- C1: the size ceiling and its ROOM lines --------------------------------

fresh ceiling
export CEIL_SRC=10 CEIL_FRONT=20
: > "$R/.arch/ceiling-src.txt"
blank() { printf 'package loud\n'; for ((i = 0; i < $1; i++)); do echo; done; }
blank 19 > "$R/internal/loud/loud.go"
blank 10 > "$R/internal/loud/whisper.go"
blank 9 > "$R/internal/loud/hush.go"
check "C1: a sibling over its ceiling fails; a door at its own, higher one passes" C1-ceiling-src FAIL "internal/loud/whisper.go (new 11) "
blank 14 > "$R/internal/loud/grown.go"
blank 0 > "$R/internal/loud/tiny.go"
blank 7 > "$R/internal/loud/hush_test.go"
put .arch/ceiling-src.txt 'internal/loud/grown.go 12\n'
: > "$R/.arch/ceiling-test.txt"
rooms=$(CEIL_ROOM=2 CEIL_TEST=10 arch --only C1,C2 | grep '^ROOM ' | sort | paste -sd, -)
eq "C1/C2: ROOM lines for every file within CEIL_ROOM of its ceiling or baseline" \
  "ROOM internal/loud/grown.go 2,ROOM internal/loud/hush.go 0,ROOM internal/loud/hush_test.go 2,ROOM internal/loud/loud.go 0,ROOM internal/loud/whisper.go -1" "$rooms"
rm "$R"/internal/loud/{grown,tiny,hush_test}.go
: > "$R/.arch/ceiling-src.txt"
echo >> "$R/internal/loud/loud.go"
check "C1: a door over its ceiling fails too" C1-ceiling-src FAIL "internal/loud/loud.go (new 21) internal/loud/whisper.go (new 11) "
unset CEIL_SRC CEIL_FRONT

# ---- C23: log through internal/obs ------------------------------------------

fresh bare-log
c23() { check "C23: $1" C23-bare-log "$2" "$3" "${@:4}"; }
c23 "a missing baseline is ERROR, never a pass" ERROR "baseline .arch/bare-log.txt missing — cannot tell new from old"
put .arch/bare-log.txt 'internal/loud/loud.go 1\n'
c23 "a baselined site passes" PASS "1 in 1 keys, none above baseline"
add internal/loud/loud.go 'func Again() { log.Fatalf("bye") }\n'
c23 "a site over the baseline fails" FAIL "internal/loud/loud.go (1->2) "
fresh bare-log-new
: > "$R/.arch/bare-log.txt"
out=$(arch --only C23 | grep -B1 -A1 '^CHECK C23-bare-log ')
eq "C23: a new site prints its line above the CHECK line and the fix below it" \
  "internal/loud/loud.go:5: func Shout() { log.Printf(\"hello\") }"$'\n'"$(line_of C23-bare-log FAIL "internal/loud/loud.go (new 1) ")"$'\n'"FIX log through internal/obs" "$out"
# shellcheck disable=SC2016 # the stub's own $ expressions, written unexpanded
stub cp 'case "${!#}" in' '  */bare-log.txt) exit 7 ;;' 'esac'
rm "$R/.arch/bare-log.txt"
PATH="$R/bin:$PATH" c23 "a baseline that cannot be written under --measure is ERROR" ERROR "could not write .arch/bare-log.txt" --measure
rm "$R/bin/cp"
put .arch/bare-log.txt 'internal/loud/loud.go 1\n'
# shellcheck disable=SC2016
stub mv 'case "${!#}" in' '  */bare-log.txt) exit 7 ;;' 'esac'
PATH="$R/bin:$PATH" c23 "a baseline that cannot be updated under --measure is ERROR" ERROR "could not update .arch/bare-log.txt" --measure

# ---- C25: every test package jails its TestMain -----------------------------

JAILED_MAIN='package loud\n\nimport (\n\t"os"\n\t"testing"\n\n\t"pfm/internal/testjail"\n)\n\nfunc TestMain(m *testing.M) { os.Exit(testjail.Run(m)) }\n'
fresh testmain-jail
c25() { check "C25: $1" C25-testmain-jail "$2" "$3"; }
: > "$R/.arch/testmain-jail.txt"
c25 "no test package" PASS "0 test packages"
put internal/loud/loud_test.go 'package loud\n\nimport "testing"\n\nfunc TestShout(t *testing.T) {}\n'
c25 "a test package without TestMain" FAIL "new: internal/loud "
put internal/loud/loud_test.go 'package loud\n\nimport (\n\t"os"\n\t"testing"\n)\n\nfunc TestMain(m *testing.M) { os.Exit(m.Run()) }\n'
c25 "a TestMain that runs unjailed" FAIL "new: internal/loud "
for run in Run RunInJail; do
  put internal/loud/loud_test.go "${JAILED_MAIN/testjail.Run/testjail.$run}"
  c25 "testjail.$run passes" PASS "0 baselined, 0 new"
done
put internal/loud/testdata/fix/fix_test.go 'package fix\n\nimport "testing"\n\nfunc TestFix(t *testing.T) {}\n'
c25 "testdata is not a package" PASS "0 baselined, 0 new"
put internal/testjail/testjail_test.go 'package testjail\n\nimport (\n\t"os"\n\t"testing"\n)\n\nfunc TestMain(m *testing.M) { os.Exit(Run(m)) }\n'
c25 "testjail's own unqualified Run passes" PASS "0 baselined, 0 new"

# ---- C26: a test writes no executable outside the fork lock -----------------

# Every shape in one tree: the FAIL detail names exactly the planted writes, so each file it does not
# name (a plain mode, a write under the lock, production source) passed in the same run.
fresh exec-write
: > "$R/.arch/exec-writes.txt"
# source_of <file>: the Go source on stdin, written under $R.
source_of() { mkdir -p "$R/${1%/*}" && cat > "$R/$1"; }
put internal/loud/clean_test.go 'package loud\n'
source_of internal/loud/plain_test.go <<'GO'
package loud

import "os"

// os.WriteFile(path, body, 0o700) in a comment is not a call.
func writeData(path string) error {
	if err := os.WriteFile(path, []byte("0o700)"), 0o600); err != nil {
		return err
	}
	return os.WriteFile(path, []byte("data"), 0644)
}
GO
source_of internal/loud/forklock_test.go <<'GO'
package loud

import (
	"os"
	"syscall"
)

func writeExecutableUnderForkLock(path string, body []byte, mode os.FileMode) error {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	return os.WriteFile(path, body, mode)
}
GO
source_of internal/loud/stub.go <<'GO'
package loud

import "os"

func writeLauncher(path string) error {
	return os.WriteFile(path, []byte("#!/bin/sh\n"), 0o700)
}
GO
check "C26: plain modes, a write under the fork lock and production source pass" C26-exec-write PASS "0 baselined, 0 new"
source_of internal/loud/literal_test.go <<'GO'
package loud

import "os"

func writeStub(path string) error {
	return os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o700)
}
GO
source_of internal/loud/multiline_test.go <<'GO'
package loud

import "os"

func writeStub(path string) error {
	return os.WriteFile(
		path,
		[]byte("#!/bin/sh\nprintf '%s,(%s)\n' \"$1\", x"),
		0755,
	)
}
GO
source_of internal/loud/variable_test.go <<'GO'
package loud

import "os"

func writeFixture(path string, mode os.FileMode) error {
	return os.WriteFile(path, []byte(`raw ( "body", 0o600`), mode)
}
GO
source_of internal/loud/lockends_test.go <<'GO'
package loud

import (
	"os"
	"syscall"
)

func lock() {
	syscall.ForkLock.RLock()
}

func writeStub(path string) error {
	return os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755)
}
GO
source_of internal/testjail/stub.go <<'GO'
package testjail

import (
	"os"
	"path/filepath"
)

// Stubs writes one stub per name into dir.
func Stubs(dir string, names ...string) error {
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("stub"), 0o755); err != nil {
			return err
		}
	}
	return nil
}
GO
check "C26: a literal, multi-line or variable mode, a lock ending with its func and a testjail source fail" C26-exec-write FAIL \
  "new: internal/loud/literal_test.go:6 internal/loud/lockends_test.go:13 internal/loud/multiline_test.go:6 internal/loud/variable_test.go:6 internal/testjail/stub.go:11 "

# ---- C27: identity variables are read only through internal/resolve ---------

fresh identity-env
c27() { check "C27: $1" C27-identity-env "$2" "$3"; }
: > "$R/.arch/identity-env.txt"
put internal/resolve/resolve.go 'package resolve\n\nconst ClaudeSessionEnv = "CLAUDE_CODE_SESSION_ID"\n\nfunc of(get func(string) string) string { return get("TMUX") + get(ClaudeSessionEnv) }\n'
put internal/launch/launch.go 'package launch\n\nfunc env(with func(string, string) []string, pane string) []string {\n\treturn append(with("TMUX", ""), "TMUX_PANE="+pane)\n}\n'
c27 "reads inside resolve and writes elsewhere pass" PASS "0 in 0 keys, none above baseline"
put internal/glance/glance.go 'package glance\n\nimport "os"\n\nconst socketEnv = "HERDR_SOCKET_PATH"\n\nfunc pane(env func(string) string) string { return env("TMUX_PANE") }\n\nfunc sender(environ map[string]string) string { return environ["CHAT_SENDER_LABEL"] }\n\nfunc socket() string { return os.Getenv(socketEnv) }\n'
c27 "a literal, an environ index and a name constant read outside resolve" FAIL "internal/glance/glance.go (new 3) "
put .arch/identity-env.txt 'internal/glance/glance.go 3\n'
c27 "baselined reads pass" PASS "3 in 1 keys, none above baseline"

# ---- C28: a pid is signalled only through internal/gather's signal door ------

fresh signal-door
c28() { check "C28: $1" C28-signal-door "$2" "$3"; }
: > "$R/.arch/signal-door.txt"
put internal/gather/signal_darwin.go 'package gather\n\nimport "golang.org/x/sys/unix"\n\nfunc send(pid int) error { return unix.Kill(pid, unix.SIGTERM) }\n'
put internal/gather/pidalive.go 'package gather\n\nimport "syscall"\n\nfunc ProbeProcess(pid int) error { return syscall.Kill(pid, 0) }\n'
c28 "the door's own sends and probe pass" PASS "0 in 0 keys, none above baseline"
put internal/sweep/sweep.go 'package sweep\n\nimport (\n\t"os"\n\t"os/exec"\n\t"syscall"\n)\n\nvar send = syscall.Kill\n\nfunc stop(cmd *exec.Cmd, pid int) {\n\tfound, _ := os.FindProcess(pid)\n\t_ = found\n\t_ = cmd.Process.Signal(os.Interrupt)\n\theld := cmd.Process\n\t_ = held\n}\n'
c28 "a kill value, a found, a signalled and a held process outside the door" FAIL "internal/sweep/sweep.go (new 4) "
put .arch/signal-door.txt 'internal/sweep/sweep.go 4\n'
c28 "baselined signals pass" PASS "4 in 1 keys, none above baseline"

# ---- C29: an OS difference lives inside its door ---------------------------

# registry <rows>: a deps registry holding those rows.
registry() {
  mkdir -p "$R/internal/deps"
  printf 'package deps\n\nvar fixedCommands = []Entry{\n%s}\n' "$1" > "$R/internal/deps/registry.go"
}
C29_ROWS='	{
		Name:      "launchctl",
		Purpose:   "one platform",
		Platforms: []string{platformDarwin},
	},
	{
		Name:      "python3",
		Platforms: []string{platformLinux, platformDarwin},
	},
	{Name: "sh", Purpose: "every platform"},
'
fresh os-door
c29() { check "C29: $1" C29-os-door "$2" "$3"; }
: > "$R/.arch/os-door.txt"
registry "$C29_ROWS"
put internal/deps/foo.go 'package deps\n\nfunc door() {\n\tif runtime.GOOS == "darwin" {\n\t}\n\t_, _ = os.ReadFile("/proc/self/stat")\n\t_ = filepath.Join(root, "cmdline")\n\t_ = exec.Command("launchctl")\n}\n'
put internal/gather/sockets.go 'package gather\n\nfunc unix() string { return filepath.Join(root, "net", "unix") }\n'
put internal/gather/table_darwin.go '//go:build darwin\n\npackage gather\n'
c29 "every class inside a door's own files passes" PASS "0 in 0 keys, none above baseline"
put internal/foo/foo.go 'package foo\n\nfunc f() {\n\tif runtime.GOOS == "darwin" {\n\t}\n}\n'
put internal/foo/foo_darwin.go 'package foo\n\nfunc g() {\n\tif runtime.GOOS == "darwin" {\n\t}\n\t_ = "/proc/self"\n}\n'
put internal/proc/proc.go 'package proc\n\nfunc p(root string, pid int) {\n\t_, _ = os.ReadFile("/proc/self/stat")\n\t_ = filepath.Join(root, strconv.Itoa(pid), "cmdline")\n}\n'
put internal/cmdlit/cmdlit.go 'package cmdlit\n\nfunc c() {\n\t_, _ = runner.Run(ctx, []string{"launchctl", "print"})\n\t_, _ = runner.Run(ctx, []string{"python3"})\n}\n'
put internal/sel/sel.go '// Package sel is selected on Linux.\n//go:build linux\n\npackage sel\n'
put internal/race/race.go '//go:build race\n\npackage race\n\nconst raceEnabled = true\n'
c29 "each class outside the doors, counted per file" FAIL \
  "internal/cmdlit/cmdlit.go (new 1) internal/foo/foo.go (new 1) internal/foo/foo_darwin.go (new 1) internal/proc/proc.go (new 2) internal/sel/sel.go (new 1) "
put .arch/os-door.txt 'internal/cmdlit/cmdlit.go 1\ninternal/foo/foo.go 1\ninternal/foo/foo_darwin.go 1\ninternal/proc/proc.go 2\ninternal/sel/sel.go 1\n'
c29 "baselined branches pass" PASS "6 in 5 keys, none above baseline"
registry '	{
		Name:      "python3",
		Platforms: []string{platformLinux, platformDarwin},
	},
'
c29 "no one-platform command is ERROR" ERROR "no one-platform command derived from internal/deps/registry.go — the enumerator did not run"
rm "$R/internal/deps/registry.go"
c29 "an unreadable registry is ERROR" ERROR "could not read internal/deps/registry.go"

# ---- C32: the OS door in test code -----------------------------------------

fresh os-door-test
c32() { check "C32: $1" C32-os-door-test "$2" "$3"; }
: > "$R/.arch/os-door-test.txt"
registry "$C29_ROWS"
put internal/obs/obs_test.go 'package obs\n\nfunc TestRead(t *testing.T) {\n\t_, _ = os.ReadFile("/proc/self/stat")\n}\n'
put internal/gather/procfs_test.go 'package gather\n\nfunc TestTable(t *testing.T) {\n\t_, _ = os.ReadFile("/proc/self/stat")\n}\n'
put internal/loud/loud_linux_test.go 'package loud\n\nfunc TestLinux(t *testing.T) {\n\t_, _ = os.ReadFile("/proc/self/stat")\n}\n'
put internal/loud/mac_test.go '//go:build darwin\n\npackage loud\n\nfunc TestMac(t *testing.T) {\n\tif runtime.GOOS == "darwin" {\n\t}\n}\n'
put internal/loud/fake_test.go 'package loud\n\nfunc TestFake(t *testing.T) {\n\t_ = os.WriteFile(filepath.Join(dir, "stat"), nil, 0o600)\n\trunner.ScriptLookPath("launchctl", "/bin/launchctl", nil)\n\t_ = exec.Command("launchctl", "print")\n}\n'
put journey/step_test.go '//go:build journey\n\npackage journey\n\nfunc TestStep(t *testing.T) {\n\tif runtime.GOOS == "darwin" {\n\t}\n}\n'
c32 "a proc read, a journey OS branch and a one-OS exec count; door, OS-selected, fake and scripted do not" FAIL \
  "internal/loud/fake_test.go (new 1) internal/obs/obs_test.go (new 1) journey/step_test.go (new 1) "
put .arch/os-door-test.txt 'internal/loud/fake_test.go 1\ninternal/obs/obs_test.go 1\njourney/step_test.go 1\n'
c32 "baselined test files pass" PASS "3 in 3 keys, none above baseline"
add internal/obs/obs_test.go 'func TestMore(t *testing.T) {\n\t_ = filepath.Join(paths.SystemProcRoot(), "self")\n}\n'
c32 "one more live proc read over the baseline" FAIL "internal/obs/obs_test.go (1->2) "

# ---- C30: a shell OS difference lives inside scripts/platform.sh -----------

# C30 reads the repo root, the parent of PFM, so the fixture is <root>/pfm.
fresh shell-platform/pfm
c30() { check "C30: $1" C30-shell-platform "$2" "$3"; }
: > "$R/.arch/shell-platform.txt"
line='if command -v sha256sum >/dev/null; then'
put ../scripts/platform.sh "$line\n"
put ../scripts/test-x.sh "$line\nuname -s\n"
put scripts/x_test.sh "$line\nuname -s\n"
put scripts/clean.sh 'echo portable\n'
c30 "the door and the shell tests pass" PASS "0 in 0 keys, none above baseline"
put ../scripts/x.sh "# sha256sum is the GNU tool\n$line\n"
put ../.claude/scripts/y.sh 'pgrep -f serve\n'
put Makefile 'restart:\n\tsystemctl --user restart x\n'
c30 "an OS tool in scripts/, .claude/scripts/ and pfm/Makefile, a comment not counted" FAIL \
  ".claude/scripts/y.sh (new 1) pfm/Makefile (new 1) scripts/x.sh (new 1) "
put .arch/shell-platform.txt '.claude/scripts/y.sh 1\npfm/Makefile 1\nscripts/x.sh 1\n'
c30 "baselined lines pass" PASS "3 in 3 keys, none above baseline"
put .arch/shell-platform.txt '.claude/scripts/y.sh 1\npfm/Makefile 1\nscripts/gone.sh 1\nscripts/x.sh 1\n'
c30 "a baselined file that is gone is stale" FAIL "stale: scripts/gone.sh — .arch/shell-platform.txt names a file that no longer exists; run --measure"
fresh shell-none/pfm
: > "$R/.arch/shell-platform.txt"
c30 "no shell source to read is ERROR" ERROR "no shell sources listed under $R/.., or grep could not read them"

# ---- C5: tmux and herdr run only through their façades ---------------------

fresh tmux-runner
c5() { check "C5: $1" C5-tmux-runner "$2" "$3"; }
: > "$R/.arch/tmux-runners.txt"
put internal/tmux/tmux.go 'package tmux\n\nfunc run() []string { return []string{"tmux", "-S", "x"} }\n'
put internal/herdr/herdr.go 'package herdr\n\nfunc run() []string { return []string{"herdr", "agent", "attach"} }\n'
c5 "argv inside the façades passes" PASS "0 baselined, 0 new"
put internal/attach/attach.go 'package attach\n\nfunc argv(pane string) []string { return []string{"herdr", "agent", "attach", pane} }\n'
put internal/glance/glance.go 'package glance\n\nfunc read(run func(string, ...string) error, path string) error {\n\treturn run("tmux", "-S", path, "display-message")\n}\n'
put internal/admin/admin.go 'package admin\n\nfunc find(lookPath func(string) (string, error)) (string, error) { return lookPath("herdr") }\n'
c5 "a herdr argv, a raw tmux -S run and a hand-resolved herdr binary" FAIL "new: internal/admin/admin.go internal/attach/attach.go internal/glance/glance.go "
put .arch/tmux-runners.txt 'internal/admin/admin.go\ninternal/attach/attach.go\ninternal/glance/glance.go\n'
c5 "baselined runners pass" PASS "3 baselined, 0 new"

# ---- C10: MCP reaches chat verbs through internal/chat, never pfmcall --------

fresh mcp-pfmcall
c10() { check "C10: $1" C10-mcp-argv "$2" "$3"; }
: > "$R/.arch/mcp-argv-calls.txt"
put internal/mcpserv/keys.go 'package mcpserv\n\nfunc keys() { _ = 0 }\n'
c10 "a clean mcpserv passes" PASS "0 in 0 keys, none above baseline"
put internal/mcpserv/keys.go 'package mcpserv\n\nfunc keys() error {\n\ttransport, err := pfmcall.New(pfmcall.Dependencies{})\n\tif err != nil {\n\t\treturn err\n\t}\n\treturn transport.SendKey(nil, target, "Enter")\n}\n'
c10 "a direct pfmcall engine inside mcpserv" FAIL "pfmcall:internal/mcpserv/keys.go (new 1) "
put .arch/mcp-argv-calls.txt 'internal/mcpserv/keys.go 1\n'
add internal/mcpserv/keys.go 'func run() { backend.dispatch(nil) }\n'
c10 "the argv count and the pfmcall count of one file are separate keys" FAIL "pfmcall:internal/mcpserv/keys.go (new 1) "
add .arch/mcp-argv-calls.txt 'pfmcall:internal/mcpserv/keys.go 1\n'
c10 "both baselined pass" PASS "2 in 2 keys, none above baseline"

# ---- C33: a jail file's real count only falls -------------------------------

fresh jail-tests
c33() { check "C33: $1" C33-jail-tests "$2" "$3" "${@:4}"; }
put go.mod 'module pfm\n'
put internal/call/engine_test.go 'package call\n\nfunc TestEngine(t *testing.T) { _ = t.TempDir() }\n\nfunc TestStarts(t *testing.T) { _ = exec.Command("sh") }\n'
put internal/call/tmux_jail_test.go 'package call\n\nfunc TestServer(t *testing.T) {}\n'
put .arch/jail-tests.txt 'internal/call/tmux_jail_test.go 1\n'
put .arch/exceptions.md '- C33 `internal/call/tmux_jail_test.go` (1): a real tmux server, kept until a fake or the journey can play it.\n'
c33 "the baselined count passes, a process test outside a jail file counting nowhere" PASS "1 in 1 keys, none above baseline"
add internal/call/tmux_jail_test.go '\nfunc TestSleeps(t *testing.T) { _ = exec.Command("sleep", "1") }\n'
c33 "the same test in a jail file is over the baseline" FAIL "internal/call/tmux_jail_test.go (1->2)"
put .arch/jail-tests.txt 'internal/call/tmux_jail_test.go 2\n'
c33 "a raised row whose reason carries the old count" FAIL "no C33 reason in .arch/exceptions.md for internal/call/tmux_jail_test.go"
sed -i 's/(1)/(2)/' "$R/.arch/exceptions.md"
c33 "the row and its reason raised together pass" PASS "2 in 1 keys, none above baseline"
put internal/loud/seat_jail_linux_test.go 'package loud\n\nfunc TestSeat(t *testing.T) {}\n'
c33 "an OS-selected jail file with no row" FAIL "internal/loud/seat_jail_linux_test.go (new 1)"
# shellcheck disable=SC2016
stub mv 'case "${!#}" in' '  */jail-tests.txt) exit 7 ;;' 'esac'
PATH="$R/bin:$PATH" c33 "a baseline write failure under --measure is ERROR, never MEASURE" ERROR "could not update .arch/jail-tests.txt" --measure

# ---- C34: every jail file carries the jail build tag -------------------------

fresh jail-tag
c34() { check "C34: $1" C34-jail-tag "$2" "$3"; }
put internal/loud/quiet_jail_test.go 'package loud\n'
put internal/loud/kernel_jail_linux_test.go '//go:build jail && linux\n\npackage loud\n'
put internal/loud/procfs_jail_linux_test.go '//go:build linux\n\npackage loud\n'
c34 "a jail file without the jail tag, a GOOS-only line included" FAIL 'no leading `//go:build jail` line: internal/loud/procfs_jail_linux_test.go internal/loud/quiet_jail_test.go'
put internal/loud/quiet_jail_test.go '//go:build jail\n\npackage loud\n'
put internal/loud/procfs_jail_linux_test.go '//go:build jail && linux\n\npackage loud\n'
c34 "every jail file tagged passes" PASS "3 jail files tagged"

# ---- C35: a new substring-only test FAILs; the baseline only shrinks --------

fresh substring-tests
c35() { check "C35: $1" C35-substring-tests "$2" "$3"; }
: > "$R/.arch/substring-tests.txt"
put go.mod 'module pfm\n'
put internal/loud/talk_test.go 'package loud\n\nimport (\n\t"strings"\n\t"testing"\n)\n\nfunc TestTalk(t *testing.T) {\n\tif !strings.Contains(Shout(), "hi") {\n\t\tt.Error("quiet")\n\t}\n}\n'
c35 "a substring-only test the baseline lacks" FAIL "new: internal/loud/talk_test.go TestTalk "
put .arch/substring-tests.txt 'internal/loud/talk_test.go TestTalk\n'
put internal/loud/testdata/x_test.go 'package x\nfunc {\n'
c35 "a baselined one passes; testdata is not read" PASS "1 baselined, 0 new"
sed -i 's/!strings.Contains(Shout(), "hi")/Shout() != "hi"/' "$R/internal/loud/talk_test.go"
c35 "an exact check leaves the baseline, asking for --measure" PASS "0 baselined, 0 new; 1 fixed — run --measure to lock the shrink"
put internal/loud/bad_test.go 'package loud\nfunc {\n'
c35 "a test file that does not parse is ERROR" ERROR "testassert could not look: testassert: parse internal/loud/bad_test.go: $R/internal/loud/bad_test.go:2:6: expected 'IDENT', found '{'"

# ---- C36: every real-clock spelling in a judged file FAILs; no baseline ------

fresh clock-door
CLOCK_DATA="$ROOT/scripts/testdata/arch-check"
# c36 <name> <verdict> <detail> <sites> [path...]
c36() { listing "C36: $1" "$2" C36-clock-door "$3" "$4" --clock "${@:5}"; }
put go.mod 'module pfm\n'
put internal/loud/quiet_test.go 'package loud\n\nimport (\n\t"testing"\n)\n\nfunc TestQuiet(t *testing.T) { _ = t }\n'
put internal/loud/rest_test.go 'package loud\n'
c36 "judged files without a real-clock spelling pass" PASS "2 files, 0 real-clock sites" ""
# the planted sources hold the spellings as their subject: data files beside this test, never shell text
mkdir -p "$R/internal/loud/testdata"
cp "$CLOCK_DATA/clock-door-wait_test.go.txt" "$R/internal/loud/wait_test.go"
put internal/mockengine/tick.go 'package mockengine\n\nimport "time"\n\nfunc tick() { time.NewTicker(1) }\n'
put internal/loud/nap.go 'package loud\n\nimport "time"\n\nfunc Nap() { time.Sleep(1) }\n'
put internal/testwait/testwait.go 'package testwait\n\nimport "time"\n\nfunc Until() { time.Sleep(1) }\n'
{ printf '#!/bin/sh\n'; cat "$CLOCK_DATA/clock-door-engine.txt"; } > "$R/internal/loud/testdata/engine"
cp "$CLOCK_DATA/clock-door-corpus.json.txt" "$R/internal/loud/testdata/corpus.json"
cp "$CLOCK_DATA/clock-door-fixture.py.txt" "$R/internal/loud/testdata/ui.py"
sites=$(printf '%s\n' \
  'internal/loud/testdata/engine:3 door 11 sleep' \
  'internal/loud/testdata/ui.py:3 door 11 select.select(' \
  'internal/loud/wait_test.go:12 door 1 time.Sleep' \
  'internal/loud/wait_test.go:13 door 2 time.After' \
  'internal/loud/wait_test.go:14 door 4 context.WithTimeout' \
  'internal/loud/wait_test.go:15 door 5 time.Now().Before' \
  'internal/loud/wait_test.go:16 door 6 time.Since' \
  'internal/loud/wait_test.go:17 door 7 clock.Real' \
  'internal/loud/wait_test.go:18 door 11 sleep' \
  'internal/mockengine/tick.go:5 door 3 time.NewTicker')
c36 "every door fails by line; comments, data files, non-support sources and the door pass" FAIL "10 real-clock sites in 4 of 7 files" "$sites"
c36 "named paths judge only the files under them" FAIL "1 real-clock sites in 1 of 2 files" \
  'internal/mockengine/tick.go:5 door 3 time.NewTicker' pfm/internal/mockengine/ internal/loud/quiet_test.go
c36 "the path . judges the whole tree" FAIL "10 real-clock sites in 4 of 7 files" "$sites" .
c36 "a named path holding no judged file is ERROR" ERROR "no judged file under: internal/loud/nap.go" "" internal/loud/nap.go
put internal/loud/rest_test.go 'package loud\nfunc {\n'
c36 "a judged file that does not parse is ERROR" ERROR "testclock could not look: testclock: internal/loud/rest_test.go:2:6: expected 'IDENT', found '{'" "" internal/loud/rest_test.go

# ---- C37: the real-wait listing reads every package's tripwire report -------

# wait_report <package> <rows>: a test package whose TestMain writes the tripwire's report the way
# testjail.Run does, the rows and its closing checked line, into PFM_TEST_REAL_WAIT.
wait_report() {
  local label=${1//\//_}; mkdir -p "$R/$1"
  printf '%s\n' 'package p' '' 'import (' '	"os"' '	"testing"' ')' '' \
    'func TestMain(m *testing.M) {' '	code := m.Run()' \
    "	text := \"$2checked $1\\n\"" \
    "	if err := os.WriteFile(os.Getenv(\"PFM_TEST_REAL_WAIT\")+\"/$label.txt\", []byte(text), 0o644); err != nil {" \
    '		panic(err)' '	}' '	os.Exit(code)' '}' '' 'func TestRuns(t *testing.T) { _ = t }' > "$R/$1/main_test.go"
}
fresh real-wait
# c37 <name> <verdict> <detail> <rows> [package...]
c37() { listing "C37: $1" "$2" C37-real-wait "$3" "$4" --real-wait "${@:5}"; }
put go.mod 'module pfm\n'
wait_report internal/calm ''
wait_report internal/noisy 'internal/noisy TestRuns internal/noisy/wait.go:7\n'
put internal/clock/clock.go 'package clock\n\nvar Real int\n'
put internal/noisy/noisy.go 'package p\n\nimport "pfm/internal/clock"\n\nvar held = clock.Real\n\nfunc read() int { return clock.Real }\n'
put internal/mute/mute_test.go 'package mute\n\nimport "testing"\n\nfunc TestRuns(t *testing.T) { _ = t }\n'
put internal/bare/bare.go 'package bare\n'
put internal/broken/broken_test.go 'package broken\n\nimport "testing"\n\nfunc TestRuns(t *testing.T) { t.Fatal("boom") }\n'
c37 "reports holding no wait pass" PASS "1 packages, 0 real waits" "" internal/calm
c37 "each recorded wait and each start-up copy of clock.Real is a row" FAIL "2 real waits in 1 of 2 packages" \
  'internal/noisy (init-copy) internal/noisy/noisy.go:5'$'\n''internal/noisy TestRuns internal/noisy/wait.go:7' pfm/internal/calm ./internal/noisy/
c37 "a package with tests and no report is ERROR naming it" ERROR "1 of 2 packages could not be looked at (no report): internal/mute" "" internal/calm internal/mute
c37 "a failed package prints its first error line above the ERROR" ERROR "1 of 2 packages could not be looked at (no report): internal/broken" \
  'internal/broken broken_test.go:5: boom' internal/calm internal/broken
c37 "packages holding no test are ERROR" ERROR "no package with tests under: ./internal/bare" "" internal/bare

# ---- C13: a source mirrors to a test file; a baseline names only real files --

fresh test-mirror
c13() { check "C13: $1" C13-test-mirror "$2" "$3"; }
put .arch/untested-sources.txt 'cmd/pfm/main.go\ninternal/loud/loud.go\ninternal/obs/obs.go\n'
put internal/loud/quiet.go 'package loud\n'
put internal/loud/quiet_jail_test.go 'package loud\n'
c13 "x_jail_test.go mirrors x.go" PASS "3 baselined, 0 new"
rm "$R/internal/loud/quiet_jail_test.go"
c13 "a source with neither mirror" FAIL "new: internal/loud/quiet.go "
rm "$R/internal/loud/quiet.go"
add .arch/untested-sources.txt 'internal/gone/gone.go\n'
c13 "a baseline entry for a deleted source is stale" FAIL "stale: internal/gone/gone.go — .arch/untested-sources.txt names a file that no longer exists; run --measure"
put .arch/bare-log.txt 'internal/loud/loud.go 1\nhttp:internal/gone/gone.go 2\n'
check "C23: a counted entry for a deleted file is stale, its kind prefix stripped" C23-bare-log FAIL \
  "stale: internal/gone/gone.go — .arch/bare-log.txt names a file that no longer exists; run --measure"

# ---- --only runs exactly the named checks -----------------------------------

fresh only
out=$(arch --only C99); rc=$?
eq "--only: an unknown id is ERROR" "$(line_of setup ERROR "--only names no check: C99") rc=2" "$out rc=$rc"
out=$(arch --only ' , ,' 2>&1); rc=$?
eq "--only: only commas and spaces is the usage error" " rc=2" "$out rc=$rc"
ran=$(arch --only C23,C5 | awk '$1 == "CHECK" {print $2}' | paste -sd, -)
eq "--only: the named checks alone, in the run's order" "C5-tmux-runner,C23-bare-log" "$ran"

# ---- the whole run: order, exit status, a job that dies ----------------------

# The green tree: the base plus what C12, C14 and C15 parse, an mcpserv package for C10, a deps
# registry for C29, a jailed test for C21 and C25, a module with one test for C33, and the C24 script
# arch-check.sh runs from $PFM/scripts (which C30 reads, so it is <root>/pfm), with every baseline the
# --measure of that tree writes.
fresh green/pfm
mkdir -p "$R/scripts" && cp "$ROOT/scripts/arch-c24.sh" "$ROOT/scripts/repo-git.sh" "$R/scripts/"
: > "$R/CLAUDE.md"
source_of cmd/pfm/main.go <<'GO'
package main

import (
    "fmt"
    "os"
)

func run(args []string) int {
    switch args[0] {
    case "list":
        return 0
    }
    return 1
}

func printUsage() {
    fmt.Fprintln(os.Stderr, "  list the chats")
}

// usage: pfm internal a|b
func runInternalEntry(args []string) {
    if args[0] == "a" || args[0] != "b" {
        return
    }
}

func main() { printUsage() }
GO
put internal/mcpserv/mcpserv.go 'package mcpserv\n'
registry "$C29_ROWS"
put internal/loud/loud_test.go "$JAILED_MAIN"
put go.mod 'module pfm\n'
put internal/loud/quiet_test.go 'package loud\n\nimport "testing"\n\nfunc TestQuiet(t *testing.T) {}\n'
: > "$R/.arch/exceptions.md"
arch --measure >/dev/null || bad "exit: could not measure the green fixture"

# run_all: the whole run over $R: its stdout in $out, its exit status in $rc, its PASS lines counted.
run_all() { out=$(arch); rc=$?; passes=$(grep -c '^CHECK [^ ]* *PASS ' <<<"$out"); }
# C1 … C8, C10 … C23, then C25 … C36, then C24 (its own script, last).
EXPECTED_ORDER="C1-ceiling-src C2-ceiling-test C3-cmd-budget C4-cmd-primitives C5-tmux-runner C6-atomic-write C7-sql-open C8-negation-dirs C10-mcp-argv C11-db-names C12-claude-pointers C13-test-mirror C14-usage-parity C15-internal-usage C16-env-outside-paths C17-dup-functions C18-engine-spellings C19-env-namespace C20-codex-home C21-test-jail C22-host-doors C23-bare-log C25-testmain-jail C26-exec-write C27-identity-env C28-signal-door C29-os-door C30-shell-platform C31-front-door C32-os-door-test C33-jail-tests C34-jail-tag C35-substring-tests C36-clock-door C24-unwrapped-door"
run_all
order=$(awk '$1 == "CHECK" {print $2}' <<<"$out" | paste -sd' ' -)
eq "exit: all 35 PASS exits 0, one line per check in order" "rc=0 passes=35 $EXPECTED_ORDER" "rc=$rc passes=$passes $order"
add internal/loud/loud.go 'func Again() { log.Fatalf("bye") }\n'
run_all
eq "exit: one FAIL and no ERROR exits 1" "rc=1 passes=34 $(line_of C23-bare-log FAIL "internal/loud/loud.go (1->2) ")" \
  "rc=$rc passes=$passes $(grep '^CHECK C23-bare-log ' <<<"$out")"
mv "$R/.arch/ceiling-src.txt" "$R/.arch/ceiling-src.held"
run_all
eq "exit: an ERROR beside a FAIL exits 2, both lines printed" \
  "rc=2 $(line_of C1-ceiling-src ERROR "baseline .arch/ceiling-src.txt missing — cannot tell new from old")"$'\n'"$(line_of C23-bare-log FAIL "internal/loud/loud.go (1->2) ")" \
  "rc=$rc $(grep -E '^CHECK (C1-ceiling-src|C23-bare-log) ' <<<"$out")"
mv "$R/.arch/ceiling-src.held" "$R/.arch/ceiling-src.txt"
sed -i '$d' "$R/internal/loud/loud.go"
# C1 is the only job that hands wc source files as operands (C2's are _test.go, the rest pipe), so
# this wc kills C1's job, the subshell that is its parent, and nothing else.
# shellcheck disable=SC2016
stub wc 'for a in "$@"; do case $a in -*|*_test.go) ;; *) kill -KILL "$PPID"; exit 9 ;; esac; done'
PATH="$R/bin:$PATH" run_all
lines=$(grep -c '^CHECK ' <<<"$out")
line=$(grep '^CHECK C1-ceiling-src ' <<<"$out")
died=no; [[ "$line" == *" ERROR "*"without leaving its CHECK line"* ]] && died=yes
eq "a killed job is its own ERROR line, exit 2, the other 34 PASS" "rc=2 lines=35 passes=34 died=yes" "rc=$rc lines=$lines passes=$passes died=$died"

shtest_end
