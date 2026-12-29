package hookentry

import (
	"bytes"
	"context"
	"os"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// TestLaunchAsksTmuxForTheCallerOnlyWhenItDecides counts the tmux reads of a pass-through launch.
func TestLaunchAsksTmuxForTheCallerOnlyWhenItDecides(t *testing.T) {
	testjail.Fleet(t)
	previousExec, previousContext := LaunchExec, launchContext
	t.Cleanup(func() { LaunchExec, launchContext = previousExec, previousContext })
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("TMUX", testjail.Place("/tmp/tmux-1000/cc-1-2-3")+",123,0")
	t.Setenv("TMUX_PANE", "%1")
	t.Setenv("PFM_LAUNCH_PASSTHROUGH", "")
	for _, name := range herdr.PaneEnv() {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []struct {
		name, herdrPane string
		argument        string
		asks            bool
	}{
		{"version", "", "--version", false},
		{"subcommand", "", "doctor", false},
		{"version in a Herdr pane", "w1:p1", "--version", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.herdrPane != "" {
				t.Setenv(herdr.EnvPane, test.herdrPane)
			}
			asked, execs := 0, 0
			tmux := &deps.FakeRunner{}
			tmux.Handle([]string{pfmtmux.Binary}, func(context.Context, deps.RunCall) (deps.RunResult, error) {
				asked++
				return deps.RunResult{ExitCode: 1}, nil
			})
			launchContext = func() context.Context { return pfmtmux.WithClientRunner(context.Background(), tmux) }
			LaunchExec = func(string, []string, []string) error { execs++; return nil }
			var stderr bytes.Buffer
			code := Launch([]string{"--real", "/bin/echo", "--", test.argument},
				&bytes.Buffer{}, &stderr, config.Runtime{}, paths.OSEnv{})
			if code != 0 || execs != 1 || (asked > 0) != test.asks {
				t.Fatalf("Launch = %d, execs %d, tmux reads %d, want reads %t; stderr %q",
					code, execs, asked, test.asks, stderr.String())
			}
		})
	}
}
