//go:build jail

package installer

// The staged claude shim is a real shell script: it is the subject, so it runs for real.

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// Without the login default the real Claude writes ~/.claude.json.
func TestClaudeLauncherShimDefaultsConfigDir(t *testing.T) {
	t.Parallel()
	body, err := readAsset("bin/claude")
	must(t, err)
	for _, test := range []struct {
		name, set, want string
		file            bool
	}{
		{"unset", "", "dir=/fixture/acct/1 sentinel=/fixture/acct/1", true},
		{"set", "/fixture/chosen", "dir=/fixture/chosen sentinel=", true},
		{"no-default", "", "dir= sentinel=", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			shim := filepath.Join(home, "shim", "claude")
			for _, dir := range []string{filepath.Dir(shim), filepath.Join(home, ".local", "bin")} {
				makeDirs(t, dir)
			}
			must(t, testjail.WriteExecutable(shim, body, 0o755))
			fake := "#!/bin/sh\nprintf 'dir=%s sentinel=%s args=%s' \"${CLAUDE_CONFIG_DIR:-}\" \"${PFM_CLAUDE_CONFIG_DIR_DEFAULT:-}\" \"$*\"\n"
			must(t, testjail.WriteExecutable(
				filepath.Join(home, ".local", "bin", "pfm"),
				[]byte(fake),
				0o755,
			))
			if test.file {
				path := loginDefaultEnvironmentPath(home)
				makeDirs(t, filepath.Dir(path))
				must(t, os.WriteFile(path, []byte(loginDefaultEnvironment("/fixture/acct/1")), 0o600))
			}
			command := exec.Command(shim, "-p", "hi")
			command.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
			if test.set != "" {
				command.Env = append(command.Env, "CLAUDE_CONFIG_DIR="+test.set)
			}
			output, err := command.CombinedOutput()
			if err != nil {
				t.Fatalf("shim: %v: %s", err, output)
			}
			if want := test.want + " args=internal claude-launch -p hi"; string(output) != want {
				t.Fatalf("shim env=%q, want %q", output, want)
			}
		})
	}
}
