package chatrouter

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/action"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	claudeengine "github.com/rezzminator/professor/pfm/internal/engine/claude"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestWithoutOwnArgsDropsWhatCrosschatSetsItself(t *testing.T) {
	got := withoutOwnArgs([]string{"--session-id", "s-1", "--settings", "{}", "--name", "w1", "-n", "w1", "--verbose"})
	if want := []string{"--settings", "{}", "--verbose"}; !slices.Equal(got, want) {
		t.Fatalf("withoutOwnArgs = %q, want %q", got, want)
	}
}

func TestResolveLaunchCarriesPfmsPlanOrKeepsTheBirth(t *testing.T) {
	action.RegisterPlanner(pfmengine.Claude, claudeengine.HeadlessPlanner{}) // as cmd/pfm's engines.go does
	home := t.TempDir()
	directory := t.TempDir()
	runtime := pfmconfig.Runtime{Config: pfmconfig.Defaults(home, nil), Paths: paths.Values{Home: home}}
	account, found := runtime.Config.Account(1)
	if !found {
		t.Fatalf("default config has no account 1")
	}
	if err := os.MkdirAll(account.ConfigDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name    string
		args    []string
		engine  pfmengine.ID
		dirErr  error
		wantOK  bool
		wantEnv []string // PATH and CLAUDE_CODE_SHELL left out: the jail's own
		// wantModel is the model and effort arguments pfm's plan adds, after its settings
		wantModel []string
	}{
		{
			name: "tmux claude", args: []string{"--name", "w1", "--backend", "tmux", "go"}, engine: pfmengine.Claude,
			wantOK: true, wantEnv: []string{
				"CLAUDE_CONFIG_DIR=" + account.ConfigDir, "CACHE_LIVE_CONTROL_MAIN_TTL=1h",
				"PFM_COST_LEDGER=failed", "PFM_LAUNCH_PASSTHROUGH=1", "HERDR_ENV=", "HERDR_PANE_ID=",
				"HERDR_SOCKET_PATH=", "HERDR_BIN_PATH=", "HERDR_WORKSPACE_ID=", "HERDR_TAB_ID=",
			},
		},
		{
			name: "model and effort", args: []string{
				"--name", "w1", "--backend", "tmux", "--model", "opus", "--effort", "high",
			},
			engine: pfmengine.Claude, wantOK: true, wantEnv: []string{
				"CLAUDE_CONFIG_DIR=" + account.ConfigDir, "CACHE_LIVE_CONTROL_MAIN_TTL=1h",
				"PFM_COST_LEDGER=failed", "PFM_LAUNCH_PASSTHROUGH=1", "HERDR_ENV=", "HERDR_PANE_ID=",
				"HERDR_SOCKET_PATH=", "HERDR_BIN_PATH=", "HERDR_WORKSPACE_ID=", "HERDR_TAB_ID=",
			},
			wantModel: []string{"--model", "opus", "--effort", "high"},
		},
		{
			name: "five-minute cache", args: []string{"--name", "w1", "--backend", "tmux", "--cache", "5m"},
			engine: pfmengine.Claude,
		},
		{
			name: "account", args: []string{"--name", "w1", "--backend", "tmux", "--account", "1"},
			engine: pfmengine.Claude,
		},
		{
			name: "refused effort", args: []string{"--name", "w1", "--backend", "tmux", "--effort", "galactic"},
			engine: pfmengine.Claude,
		},
		{name: "reserved name", args: []string{"--name", "seat:w1", "--backend", "tmux"}, engine: pfmengine.Claude},
		{name: "herdr", args: []string{"--name", "w1", "--backend", "herdr"}, engine: pfmengine.Claude},
		{
			name: "unknown cache", args: []string{"--name", "w1", "--backend", "tmux", "--cache", "2h"},
			engine: pfmengine.Claude,
		},
		{name: "opencode", args: []string{"--name", "w1", "--backend", "tmux"}, engine: pfmengine.OpenCode},
		{
			name: "unresolved directory", args: []string{"--name", "w1", "--backend", "tmux"}, engine: pfmengine.Claude,
			dirErr: errors.New("no such directory"),
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			doors := LaunchDoors{
				Dir: func(string) (string, error) { return directory, test.dirErr },
				EngineAccount: func(string, int, pfmconfig.Config, int, ...paths.Env) (pfmengine.ID, int, error) {
					return test.engine, 1, nil
				},
			}
			parsed, ok := ParseVerb("new", test.args)
			if !ok {
				t.Fatalf("ParseVerb(new %q) kept", test.args)
			}
			launch, ok := ResolveLaunch(context.Background(), parsed, runtime, doors)
			if ok != test.wantOK {
				t.Fatalf("ResolveLaunch(%q) ok = %v, want %v (%+v)", test.args, ok, test.wantOK, launch)
			}
			if !ok {
				return
			}
			env := slices.DeleteFunc(slices.Clone(launch.Env), func(item string) bool {
				return strings.HasPrefix(item, "PATH=") || strings.HasPrefix(item, "CLAUDE_CODE_SHELL=")
			})
			args := slices.Clone(launch.Args)
			if index := slices.Index(args, "--settings"); index >= 0 && index+1 < len(args) {
				args[index+1] = "{settings}"
			}
			wantArgs := slices.Concat([]string{"--remote-control", "w1", "--settings", "{settings}"}, test.wantModel,
				[]string{"--allow-dangerously-skip-permissions", "--dangerously-skip-permissions"})
			if launch.Engine != "claude" || launch.Directory != directory || launch.Home != account.ConfigDir ||
				launch.Bin != "claude" || launch.Terminal != "tmux" || !slices.Equal(env, test.wantEnv) ||
				!slices.Equal(args, wantArgs) {
				t.Fatalf(
					"ResolveLaunch(%q) = %+v\nenv %q args %q\nwant claude %s home %s bin claude tmux env %q args %q",
					test.args,
					launch,
					env,
					args,
					directory,
					account.ConfigDir,
					test.wantEnv,
					wantArgs,
				)
			}
		})
	}
}
