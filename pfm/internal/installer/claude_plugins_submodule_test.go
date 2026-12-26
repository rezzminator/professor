package installer

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
)

func TestInitChatEngineSubmodule(t *testing.T) {
	for _, test := range []struct {
		name     string
		listed   string
		apply    bool
		exit     int
		wantRuns int
		wantPlan int
		wantErr  bool
	}{
		{"applied", chatEnginePlugin, true, 0, 1, 1, false},
		{"previewed", chatEnginePlugin, false, 0, 0, 0, false},
		{"git fails", chatEnginePlugin, true, 128, 1, 1, true},
		{"another plugin", "callmeter", true, 0, 0, 1, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			clone, runs := t.TempDir(), 0
			checkout := filepath.Join(clone, "plugins", test.listed)
			writeFixture(t, filepath.Join(clone, ".gitmodules"), "[submodule]\n\tpath = plugins/"+test.listed+"\n")
			runner := &deps.FakeRunner{}
			runner.Handle([]string{"git"}, func(_ context.Context, call deps.RunCall) (deps.RunResult, error) {
				runs++
				want := "git -C " + clone + " submodule update --init -- plugins/" + test.listed
				if got := strings.Join(call.Argv, " "); got != want {
					t.Errorf("ran %q, want %q", got, want)
				}
				if test.exit == 0 {
					writeFixture(
						t,
						filepath.Join(checkout, "plugins", test.listed, ".claude-plugin", "plugin.json"),
						"{}",
					)
				}
				return deps.RunResult{ExitCode: test.exit}, nil
			})
			host := &engine{options: Options{ProcessRunner: runner, Stdout: io.Discard}, apply: test.apply}
			build := ClaudePluginBuild{
				FromCheckout: true, Home: t.TempDir(), SourceRepo: clone,
				Plugins: []pfmconfig.ClaudePlugin{{ID: test.listed}},
			}
			planned, err := host.initChatEngineSubmodule(context.Background(), ClaudePluginTargets(build), build)
			if (err != nil) != test.wantErr || runs != test.wantRuns || len(planned) != test.wantPlan {
				t.Fatalf("planned %d, ran %d, err %v; want %d, %d, error %v",
					len(planned), runs, err, test.wantPlan, test.wantRuns, test.wantErr)
			}
			if local := len(planned) == 1 &&
				planned[0].Local; local != (test.apply && test.exit == 0 && test.wantRuns == 1) {
				t.Fatalf("planned %+v", planned[0])
			}
		})
	}
}

func TestUninitialisedSubmodule(t *testing.T) {
	const registered = "[submodule \"callmeter\"]\n\tpath = plugins/callmeter\n\turl = https://example.invalid/callmeter.git\n"
	for _, test := range []struct {
		name       string
		gitmodules string
		gitEntry   bool
		want       bool
	}{
		{"registered and empty", registered, false, true},
		{"registered and initialised", registered, true, false},
		{"registered under another name", "[submodule \"other\"]\n\tpath = plugins/other\n", false, false},
		{"registered with a quoted path", "[submodule \"callmeter\"]\r\n\tpath = \"plugins/callmeter\"\r\n", false, true},
		{"no gitmodules file", "", false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			clone := t.TempDir()
			must(t, os.MkdirAll(filepath.Join(clone, "plugins", "callmeter"), 0o755))
			if test.gitmodules != "" {
				writeFixture(t, filepath.Join(clone, ".gitmodules"), test.gitmodules)
			}
			if test.gitEntry {
				writeFixture(
					t,
					filepath.Join(clone, "plugins", "callmeter", ".git"),
					"gitdir: ../../.git/modules/callmeter\n",
				)
			}
			if got := uninitialisedSubmodule(clone, "callmeter"); got != test.want {
				t.Fatalf("uninitialisedSubmodule(%s) = %v, want %v", clone, got, test.want)
			}
		})
	}
}
