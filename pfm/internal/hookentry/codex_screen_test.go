package hookentry

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// A Codex TUI pfm starts itself runs through `crosschat codex-screen`, the user's arguments untouched;
// without a crosschat that can, it starts as before, and one the user gave a transport is left alone.
func TestCodexLaunchRunsTheChatOnItsOwnServer(t *testing.T) {
	root := testjail.ShortRoot(t)
	binary := filepath.Join(root, "bin", "codex")
	crosschat := filepath.Join(root, "bin", "crosschat")
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{binary, crosschat} {
		if err := testjail.WriteExecutableNeverRun(path, []byte("#!/bin/sh\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(root)
	previous := LaunchExec
	t.Cleanup(func() { LaunchExec = previous })
	wrapped := func(args ...string) []string {
		return append([]string{crosschat, "codex-screen", "--", binary, "--no-daemon"}, args...)
	}
	able := deps.RunResult{ExitCode: 2, Stderr: []byte("crosschat codex-screen: no command line\n")}
	old := deps.RunResult{ExitCode: 2, Stderr: []byte("crosschat: unknown command \"codex-screen\"\nusage:\n")}
	missing := filepath.Join(root, "bin", "absent")
	warned := "launch Codex: starting without native message delivery: " + crosschat + " runs no codex-screen ("
	for _, test := range []struct {
		name   string
		args   []string
		bin    string
		probe  deps.RunResult
		broken error
		want   []string
		stderr string
	}{
		{"bare chat", nil, crosschat, able, nil, wrapped(), ""},
		{
			"the user's flags and a resume",
			[]string{"-m", "x", "--search", "resume", "--last"},
			crosschat, able, nil,
			wrapped("-m", "x", "--search", "resume", "--last"), "",
		},
		{
			"the user's remote",
			[]string{"--remote", "ws://h:1"},
			crosschat, able, nil,
			[]string{binary, "--remote", "ws://h:1"},
			"",
		},
		{"the user's own --no-daemon", []string{"--no-daemon"}, crosschat, able, nil, []string{binary, "--no-daemon"}, ""},
		{"no TUI", []string{"exec", "say hi"}, crosschat, able, nil, []string{binary, "exec", "say hi"}, ""},
		{"no crosschat", nil, missing, able, nil, []string{binary, "--no-daemon"}, ""},
		{
			"a crosschat with no codex-screen", nil, crosschat, old, nil,
			[]string{binary, "--no-daemon"},
			warned + `exit 2: crosschat: unknown command "codex-screen")` + "\n",
		},
		{
			"a crosschat that does not run", nil, crosschat,
			deps.RunResult{ExitCode: -1},
			errors.New("exec format error"),
			[]string{binary, "--no-daemon"},
			warned + "exec format error)\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("CROSSCHAT_BIN", test.bin)
			runner := &deps.FakeRunner{}
			runner.ScriptLookPath("codex", binary, nil)
			runner.Script([]string{crosschat, "codex-screen"}, test.probe, test.broken)
			var path string
			var argv []string
			LaunchExec = func(executable string, arguments, _ []string) error {
				path, argv = executable, append([]string(nil), arguments...)
				return nil
			}
			runtime := config.Runtime{Paths: paths.Values{
				Home: root, StateDB: filepath.Join(root, "state", "pfm.db"),
				SIDDir: filepath.Join(root, "sid"), TmuxDir: filepath.Join(root, "tmux"),
			}}
			var stderr bytes.Buffer
			if code := CodexLaunchWith(test.args, &stderr, runtime, runner); code != 0 {
				t.Fatalf("CodexLaunch code=%d stderr=%q", code, stderr.String())
			}
			if !slices.Equal(argv, test.want) || path != test.want[0] {
				t.Errorf("CodexLaunch(%q) exec %q %q, want %q", test.args, path, argv, test.want)
			}
			if stderr.String() != test.stderr {
				t.Errorf("CodexLaunch(%q) stderr = %q, want %q", test.args, stderr.String(), test.stderr)
			}
		})
	}
}
