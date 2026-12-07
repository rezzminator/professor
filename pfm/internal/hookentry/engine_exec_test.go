package hookentry

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/engineaccount"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// useEngineAccount activates the fixture pair pfm-agent (uid 7002), served by this test's own uid,
// for the test; every engine start then passes /usr/bin/sudo.
func useEngineAccount(t *testing.T) {
	t.Helper()
	t.Cleanup(engineaccount.Use(&engineaccount.Pair{
		Account:   engineaccount.Account{Name: "pfm-agent", UID: 7002, GID: 7003},
		LaunchUID: os.Getuid(), Sudo: "/usr/bin/sudo", Pfm: "/opt/fixture/pfm",
	}))
}

func TestEngineExecRunsTheEngineThroughTheAccountDoor(t *testing.T) {
	shim := filepath.Join(t.TempDir(), "claude")
	if err := testjail.WriteExecutableNeverRun(
		shim,
		[]byte("#!/bin/sh\nexec pfm internal claude-launch \"$@\"\n"),
		0o755,
	); err != nil {
		t.Fatal(err)
	}
	codex := filepath.Join(filepath.Dir(shim), "codex")
	if err := testjail.WriteExecutableNeverRun(codex, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	runner := &deps.FakeRunner{}
	runner.ScriptLookPath("codex", codex, nil)
	runner.ScriptLookPath("claude", shim, nil)
	environ := []string{"HOME=/opt/fixture/home", "PATH=/opt/fixture", "CODEX_HOME=/opt/fixture/home/.codex"}
	sudo := []string{
		"/usr/bin/sudo", "-n", "-u", "pfm-agent", "--preserve-env=HOME,PATH,CODEX_HOME",
		"HOME=/opt/fixture/home", "PATH=/opt/fixture", codex, "--yolo",
	}
	for _, test := range []struct {
		name      string
		asAccount bool
		refusing  bool
		args      []string
		code      int
		path      string
		argv      []string
		stderr    string
	}{
		{"no engine account", false, false, []string{"--", "codex", "--yolo"}, 0, codex, []string{codex, "--yolo"}, ""},
		{"engine account", true, false, []string{"--", "codex", "--yolo"}, 0, "/usr/bin/sudo", sudo, ""},
		{"Claude launcher shim stays pfm's", true, false, []string{"--", "claude", "-p", "hi"}, 0, shim, []string{shim, "-p", "hi"}, ""},
		{
			"engine account config that does not load", false, true,
			[]string{"--", "codex", "--yolo"},
			126, "", nil,
			"pfm internal engine-exec: exec " + codex + ": start " + codex +
				": refused, engineAccount names no account to run it as: engineAccount is set but the config does not load\n",
		},
		{"no engine", true, false, []string{"--"}, 2, "", nil, "usage: pfm internal engine-exec -- {engine} [arguments]\n"},
		{
			"engine not found", true, false,
			[]string{"--", "opencode"},
			127, "", nil,
			"pfm internal engine-exec: find opencode: exec: \"opencode\": executable file not found in $PATH\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.asAccount {
				useEngineAccount(t)
			}
			if test.refusing {
				t.Cleanup(
					engineaccount.Use(
						engineaccount.Refusing(
							errors.New("engineAccount is set but the config does not load"),
							"/opt/fixture/pfm",
						),
					),
				)
			}
			var gotPath string
			var gotArgv, gotEnv []string
			previous := LaunchExec
			t.Cleanup(func() { LaunchExec = previous })
			LaunchExec = func(path string, argv, env []string) error {
				gotPath, gotArgv, gotEnv = path, argv, env
				return nil
			}
			var stderr bytes.Buffer
			code := EngineExec(test.args, environ, &stderr, runner)
			if code != test.code || stderr.String() != test.stderr || gotPath != test.path ||
				!reflect.DeepEqual(gotArgv, test.argv) {
				t.Fatalf("EngineExec(%q) = %d %q exec %q %q; want %d %q exec %q %q",
					test.args, code, stderr.String(), gotPath, gotArgv, test.code, test.stderr, test.path, test.argv)
			}
			if test.path != "" && !reflect.DeepEqual(gotEnv, environ) {
				t.Fatalf("EngineExec env = %q, want %q", gotEnv, environ)
			}
		})
	}
}
