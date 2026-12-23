//go:build e2e

package e2e

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/servicemanager"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// Both native manager names are intercepted before the host PATH. The Darwin
// fixture models loaded jobs in this private HOME, never launchd: a KeepAlive
// job runs, any other waits for its interval.
func stageSchedulerFixtures(t *testing.T, home string) {
	t.Helper()
	if err := writeSchedulerFixtures(home); err != nil {
		t.Fatal(err)
	}
}

func writeSchedulerFixtures(home string) error {
	scripts := map[string]string{
		"systemctl": `#!/bin/sh
[ "${PFM_E2E_HOME-}" = "$HOME" ] || exit 64
printf 'systemctl %s\n' "$*" >> "$HOME/scheduler-calls"
if [ "${1-}" = --version ]; then printf 'systemd 253\n'; exit 0; fi
case "$*" in
  *is-active*) exit 3 ;;
  *show-environment*) exit 1 ;;
esac
exit 1
`,
		"launchctl": `#!/bin/sh
[ "${PFM_E2E_HOME-}" = "$HOME" ] || exit 64
printf 'launchctl %s\n' "$*" >> "$HOME/scheduler-calls"
state="$HOME/fixture-launchd"
mkdir -p "$state"
case "${1-}" in
 bootstrap)
  case "${3-}" in "$HOME"/Library/LaunchAgents/com.professor.pfm.*.plist) ;; *) exit 64 ;; esac
  label="${3##*/}"; label="${label%.plist}"
  word='not running'
  if grep -q '<key>KeepAlive</key>' "$3"; then word=running; fi
  printf '%s\n' "$word" > "$state/$label"
  ;;
 print|bootout|kickstart)
  target="${2-}"
  if [ "$1" = kickstart ] && [ "$target" = -k ]; then target="${3-}"; fi
  label="${target##*/}"
  case "$label" in com.professor.pfm.name-sync|com.professor.pfm.mcp|com.professor.pfm.schedule|com.professor.pfm.statusline) ;; *) exit 64 ;; esac
  if [ "$1" = bootout ]; then rm -f "$state/$label"; exit 0; fi
  [ -f "$state/$label" ] || exit 113
  if [ "$1" = kickstart ]; then exit 0; fi
  printf 'state = %s\nlast exit code = 0\n' "$(cat "$state/$label")"
  ;;
 *) exit 64 ;;
esac
`,
	}
	for name, body := range scripts {
		if err := testjail.WriteExecutable(
			filepath.Join(home, ".local", "bin", name),
			[]byte(body),
			0o700,
		); err != nil {
			return fmt.Errorf("write scheduler fixture %s: %w", name, err)
		}
	}
	return nil
}

func TestSchedulerFixturesRunWhileOtherGoroutinesFork(t *testing.T) {
	t.Parallel()
	requireE2EFence(t)
	dir := t.TempDir()
	defer startForkLoad(t)()
	for index := 0; index < forkLoadRuns; index++ {
		home := filepath.Join(dir, fmt.Sprintf("home-%d", index))
		bin := filepath.Join(home, ".local", "bin")
		if err := os.MkdirAll(bin, 0o700); err != nil {
			t.Fatalf("iteration %d: %v", index, err)
		}
		if err := writeSchedulerFixtures(home); err != nil {
			t.Fatalf("iteration %d: %v", index, err)
		}
		env := append(os.Environ(), "HOME="+home, "PFM_E2E_HOME="+home)
		systemctl := exec.Command(filepath.Join(bin, "systemctl"), "--version")
		systemctl.Env = env
		output, err := systemctl.CombinedOutput()
		if err != nil || string(output) != "systemd 253\n" {
			t.Fatalf("iteration %d: systemctl --version beside forking goroutines: %v %q", index, err, output)
		}
		launchctl := exec.Command(filepath.Join(bin, "launchctl"))
		launchctl.Env = env
		output, err = launchctl.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 64 {
			t.Fatalf("iteration %d: launchctl with no argument must reach its own exit 64: %v %q", index, err, output)
		}
	}
}

// The fixture answers every launchctl call install makes, as launchd does: a
// KeepAlive job runs from its bootstrap on, an interval job waits, and a label
// that is not loaded is exit 113.
func TestLaunchctlFixtureRunsAKeepAliveJobAndKickstartsIt(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ label, state string }{
		{"com.professor.pfm.statusline", "running"},
		{"com.professor.pfm.schedule", "not running"},
	} {
		t.Run(test.label, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			plist := filepath.Join(paths.LaunchAgentsDir(home), test.label+".plist")
			body, err := os.ReadFile(
				filepath.Join("..", "internal", "installer", "assets", "launchd", test.label+".plist"),
			)
			if err != nil {
				t.Fatal(err)
			}
			for _, dir := range []string{filepath.Dir(plist), filepath.Join(home, ".local", "bin")} {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(plist, body, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := writeSchedulerFixtures(home); err != nil {
				t.Fatal(err)
			}
			target := "gui/501/" + test.label
			for _, step := range []struct {
				args  string
				code  int
				state string
			}{
				{args: "print " + target, code: 113},
				{args: "kickstart -k " + target, code: 113},
				{args: "bootstrap gui/501 " + plist},
				{args: "print " + target, state: test.state},
				{args: "kickstart -k " + target},
				{args: "print " + target, state: test.state},
				{args: "kickstart -k gui/501/com.example.other", code: 64},
				{args: "bootout " + target},
				{args: "print " + target, code: 113},
			} {
				command := exec.Command(
					filepath.Join(home, ".local", "bin", "launchctl"), strings.Fields(step.args)...,
				)
				command.Env = append(os.Environ(), "HOME="+home, "PFM_E2E_HOME="+home)
				output, err := command.Output()
				answer := servicemanager.Answer{Result: deps.RunResult{Stdout: output}}
				if code := command.ProcessState.ExitCode(); code != step.code || answer.State() != step.state {
					t.Fatalf("launchctl %s exit=%d state=%q err=%v, want exit=%d state=%q",
						step.args, code, answer.State(), err, step.code, step.state)
				}
			}
		})
	}
}

func TestWriteSchedulerFixturesNamesTheStubThatFailedToWrite(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	err := writeSchedulerFixtures(home)
	// The stubs are written from a map, so which one fails first differs per run.
	got := regexp.MustCompile(`launchctl|systemctl`).
		ReplaceAllString(strings.ReplaceAll(fmt.Sprint(err), home, "{home}"), "{stub}")
	if want := "write scheduler fixture {stub}: open {home}/.local/bin/{stub}: no such file or directory"; !errors.Is(
		err,
		fs.ErrNotExist,
	) ||
		got != want {
		t.Fatalf("writeSchedulerFixtures error = %q, want %q", got, want)
	}
}
