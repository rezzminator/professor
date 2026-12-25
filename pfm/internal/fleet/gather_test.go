package fleet

import (
	"bytes"
	"context"
	"io"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// TestPrintWarnNamesTheProbe pins the one-shot warning line operators grep for.
func TestPrintWarnNamesTheProbe(t *testing.T) {
	var stderr bytes.Buffer
	PrintWarn(&stderr)("socket cc-3 did not answer")
	if got := stderr.String(); got != "pfm: tmux probe warning: socket cc-3 did not answer\n" {
		t.Fatalf("PrintWarn wrote %q", got)
	}
}

// TestKillDependenciesCopiesTheClaudeRoots pins the kill manager's view of the
// runtime, and that it owns its copy of the Claude roots: the manager must
// never alias a slice the caller keeps mutating.
func TestKillDependenciesCopiesTheClaudeRoots(t *testing.T) {
	runtime := pfmconfig.Runtime{
		Config: pfmconfig.Config{
			Path:          "/c/config.toml",
			CodexAccounts: []pfmconfig.CodexAccount{{ID: 1, Home: "/c/codex-1"}},
		},
		Paths: paths.Values{Roots: map[pfmengine.ID][]string{pfmengine.Claude: {"/c/claude-1"}}},
	}
	dependencies := KillDependencies(runtime)
	runtime.Paths.Roots[pfmengine.Claude][0] = "mutated"
	if len(dependencies.ClaudeRoots) != 1 || dependencies.ClaudeRoots[0] != "/c/claude-1" {
		t.Fatalf("ClaudeRoots = %v, want an independent copy", dependencies.ClaudeRoots)
	}
	if len(dependencies.CodexHomes) != 1 || dependencies.CodexHomes[0] != "/c/codex-1" ||
		dependencies.ConfigPath != "/c/config.toml" {
		t.Fatalf("dependencies = %+v", dependencies)
	}
}

// A read-only pass reads each server's panes and no screen, since a screen
// names a rename alone; a planning pass names the rename and applies none; a
// writing pass applies it. All three answer the same panes otherwise.
func TestGatherReadsAScreenOnlyToRename(t *testing.T) {
	testjail.Fleet(t)
	env, err := ResolveEnv(Request{NoCurrentDir: true})
	if err != nil {
		t.Fatal(err)
	}
	env.Paths.TmuxDir = testjail.ShortRoot(t)
	const socket = "cc-1800000001-42-1"
	listener, err := net.Listen("unix", filepath.Join(env.Paths.TmuxDir, socket))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	database, err := store.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	pane := strings.Join([]string{
		socket, "@1", "zsh", "title", "/dev/pts/7", "77", "%3", "1", "/work", "claude", "0", "0",
	}, "\x1f") + "\n"
	for _, tc := range []struct {
		name       string
		pass       func(ctx context.Context) (gather.Snapshot, error)
		commands   []string
		renames    int
		windowName string
	}{
		{"read-only", func(ctx context.Context) (gather.Snapshot, error) {
			return Gather(ctx, database, env, Data{}, true, func(string) {}, io.Discard)
		}, []string{"list-panes"}, 0, "zsh"},
		{"planned", func(ctx context.Context) (gather.Snapshot, error) {
			return PlanRenames(ctx, database, env, Data{}, func(string) {})
		}, []string{"list-panes display-message capture-pane"}, 1, "zsh"},
		{"writing", func(ctx context.Context) (gather.Snapshot, error) {
			return Gather(ctx, database, env, Data{}, false, func(string) {}, io.Discard)
		}, []string{"list-panes display-message capture-pane", "rename-window"}, 1, "FLEET_LABEL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var commands []string
			fake := &deps.FakeRunner{}
			fake.Handle(nil, func(_ context.Context, call deps.RunCall) (deps.RunResult, error) {
				var verbs []string
				for _, argument := range call.Argv {
					switch argument {
					case "list-panes", "display-message", "capture-pane", "rename-window":
						verbs = append(verbs, argument)
					}
				}
				commands = append(commands, strings.Join(verbs, " "))
				if slices.Equal(verbs, []string{"rename-window"}) &&
					!strings.Contains(strings.Join(call.Argv, " "), " rename-window -t @1 FLEET_LABEL ;") {
					t.Errorf("rename argv %q, want it to name window @1 FLEET_LABEL", call.Argv)
				}
				output := pane
				if len(verbs) == 3 {
					output += "pfm-screen %3\n🥇 acct  🔖 FLEET_LABEL │ 42%\n"
				}
				return deps.RunResult{Stdout: []byte(output)}, nil
			})
			live, err := tc.pass(pfmtmux.WithClientRunner(context.Background(), fake))
			if err != nil || len(live.Panes) != 1 || len(live.Warnings) != 0 {
				t.Fatalf("live = %+v, %v; want the one pane", live, err)
			}
			if !slices.Equal(commands, tc.commands) || len(live.Renames) != tc.renames ||
				live.Panes[0].WindowName != tc.windowName || live.Panes[0].PaneID != "%3" {
				t.Fatalf("commands %q renames %+v pane %+v; want %q, %d renames, window %q",
					commands, live.Renames, live.Panes[0], tc.commands, tc.renames, tc.windowName)
			}
		})
	}
}
