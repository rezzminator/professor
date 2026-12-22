package main

import (
	"bytes"
	"context"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/doctor"
	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

const linksCommit = "0123456789abcdef0123456789abcdef01234567"

// installWithLinks runs `pfm install --yes` against a machine file holding twoLinks, the clone's
// HEAD fixed and ssh answered per host; it returns stdout, stderr, the exit code and the ssh commands.
func installWithLinks(
	t *testing.T,
	args []string,
	answer func(host, command string) deps.RunResult,
) (string, string, int, []string) {
	t.Helper()
	testwait.ProcessClock(t, clock.NewFake(time.Unix(1_800_000_000, 0)))
	clone := t.TempDir()
	t.Setenv("PFM_SOURCE_REPO", clone)
	var commands []string
	var mu sync.Mutex
	fake := &deps.FakeRunner{}
	fake.Script(
		[]string{"git", "-C", clone, "rev-parse", "HEAD"},
		deps.RunResult{Stdout: []byte(linksCommit + "\n")},
		nil,
	)
	fake.Handle([]string{"ssh"}, func(_ context.Context, call deps.RunCall) (deps.RunResult, error) {
		host, command := call.Argv[len(call.Argv)-2], call.Argv[len(call.Argv)-1]
		mu.Lock()
		commands = append(commands, host+" "+command)
		mu.Unlock()
		return answer(host, command), nil
	})
	savedRunner, savedInstaller, savedProbe := commandRunner, runInstaller, doctor.DependencyProbeOverride
	commandRunner = fake
	t.Cleanup(func() {
		commandRunner, runInstaller, doctor.DependencyProbeOverride = savedRunner, savedInstaller, savedProbe
	})
	doctor.DependencyProbeOverride = func(context.Context, []deps.Entry, deps.ProbeOptions) []deps.Result { return nil }
	runInstaller = func(context.Context, installer.Options) (installer.Report, error) { return installer.Report{}, nil }
	runtime := commandRuntime{
		Paths: paths.Values{Home: t.TempDir()},
		Config: pfmconfig.Config{LinkConfig: pfmconfig.LinkConfig{Links: map[string]pfmconfig.Link{
			"devbox": {Host: "devbox", PFM: "/srv/op/bin/pfm"},
			"pi":     {Host: "pi.lan", PFM: "/usr/bin/pfm"},
		}}},
	}
	var stdout, stderr bytes.Buffer
	code := runInstall(append([]string{"--yes", "--offline"}, args...), &stdout, &stderr, runtime)
	return stdout.String(), stderr.String(), code, commands
}

func TestInstallUpdatesEveryLinkAndKeepsItsOwnExit(t *testing.T) {
	stdout, stderr, code, commands := installWithLinks(t, nil, func(host, _ string) deps.RunResult {
		if host == "pi.lan" {
			return deps.RunResult{
				ExitCode: 255,
				Stderr:   []byte("ssh: connect to host pi.lan port 22: Connection refused\n"),
			}
		}
		return deps.RunResult{
			Stdout: []byte(
				`{"protocol":1,"version":"0.103.0","self":"devbox","update":{"state":"updated","commit":"` + linksCommit + `"}}`,
			),
		}
	})
	if code != 0 {
		t.Fatalf("exit %d, want 0: a link that is down never fails this machine's install; stderr %q", code, stderr)
	}
	wantLines := []string{
		"link devbox: updated to 0123456",
		"link pi: unreachable (ssh: connect to host pi.lan port 22: Connection refused)",
	}
	if got := linkLines(stdout); !reflect.DeepEqual(got, wantLines) {
		t.Errorf("link lines = %q, want %q (stdout %q)", got, wantLines, stdout)
	}
	if want := "pfm install: 1 of 2 links not updated; this machine's install succeeded\n"; stderr != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
	wantSuffix := " 'update' '--commit' '" + linksCommit + "'"
	sort.Strings(commands)
	wantCommands := []string{
		"devbox PATH=\"$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH\" '/srv/op/bin/pfm' 'internal' 'link' '--protocol' '1'" + wantSuffix,
		"pi.lan PATH=\"$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH\" '/usr/bin/pfm' 'internal' 'link' '--protocol' '1'" + wantSuffix,
	}
	if !reflect.DeepEqual(commands, wantCommands) {
		t.Errorf("ssh commands = %q, want %q", commands, wantCommands)
	}
}

func linkLines(stdout string) []string {
	var lines []string
	for _, line := range strings.Split(stdout, "\n") {
		if strings.HasPrefix(line, "link ") {
			lines = append(lines, line)
		}
	}
	return lines
}

func TestInstallSkipLinksTouchesNoLink(t *testing.T) {
	stdout, _, code, commands := installWithLinks(t, []string{"--skip-links"}, func(string, string) deps.RunResult {
		return deps.RunResult{}
	})
	if code != 0 || len(commands) != 0 || len(linkLines(stdout)) != 0 {
		t.Fatalf("exit %d, ssh %q, stdout %q; want 0, no ssh and no link line", code, commands, stdout)
	}
}
