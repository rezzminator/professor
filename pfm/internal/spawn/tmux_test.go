package spawn

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/themesync"
	"github.com/rezzminator/professor/pfm/internal/themetmux"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// fakeTmux plays tmux for every call made under the context it returns: each
// exits 0 and prints nothing.
func fakeTmux(ctx context.Context) context.Context {
	return pfmtmux.WithClientRunner(ctx, testjail.TmuxRunner(deps.RunResult{}))
}

// The server crosschat started for one chat is made a chat server around its pane: named as every door
// attaches to it, wearing the chat's name, at the detached size, with the fleet's options.
func TestAdoptServerMakesAChatServer(t *testing.T) {
	const socket = "cc-1800000096-1-1"
	unnamed := []string{"rename-window", "-t", "%4", "Claude"}
	resize := [][]string{
		{"resize-window", "-t", "%4", "-x", "220", "-y", "50"},
		{"set-option", "-w", "-u", "-t", "%4", "window-size"},
	}
	for _, test := range []struct {
		name      string
		chat      string
		automatic bool
		tied      bool
		fails     string // the tmux command that fails
		want      [][]string
		wantLast  []string // the last command, nil when it ties no terminal to the chat
		wantErr   string
	}{
		{name: "an unnamed chat", want: append([][]string{{"rename-session", "-t", "%4", socket}, unnamed}, resize...)},
		{
			name: "a named chat", chat: "Fix: it", want: append([][]string{
				{"rename-session", "-t", "%4", socket},
				gather.ChatNameCommand(socket, "Fix: it"),
				{"rename-window", "-t", "%4", "Fix- it"},
			}, resize...),
		},
		{
			name: "a name no person chose", chat: "BENCH.1", automatic: true, want: append([][]string{
				{"rename-session", "-t", "%4", socket},
				gather.AutomaticChatNameCommand(socket, "BENCH.1"),
				{"rename-window", "-t", "%4", "BENCH-1"},
			}, resize...),
		},
		{
			name: "a chat of one terminal", tied: true,
			want: append([][]string{{"rename-session", "-t", "%4", socket}, unnamed}, resize...),
			wantLast: []string{
				"if-shell", "-F", "-t", "%4", "#{session_attached}",
				"set-option -t " + socket + " destroy-unattached on",
				"set-hook -ga client-attached 'set-option -t " + socket + " destroy-unattached on'",
			},
		},
		{
			name: "a server that refuses", fails: "rename-session", want: [][]string{{"rename-session", "-t", "%4", socket}},
			wantErr: "configure chat server: exit status 1: no such pane\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			fake := &deps.FakeRunner{}
			var asked [][]string
			fake.Handle(nil, func(_ context.Context, call deps.RunCall) (deps.RunResult, error) {
				at := slices.Index(call.Argv, filepath.Join(dir, socket))
				if at < 0 {
					t.Errorf("tmux was asked outside the chat's server: %q", call.Argv)
					return deps.RunResult{}, nil
				}
				asked = append(asked, call.Argv[at+1:])
				if test.fails != "" && slices.Contains(call.Argv, test.fails) {
					return deps.RunResult{Stderr: []byte("no such pane\n"), ExitCode: 1}, nil
				}
				return deps.RunResult{}, nil
			})
			tmux := TmuxAdopter{TmuxDir: dir, Env: &paths.MapEnv{Values: map[string]string{paths.EnvHome: t.TempDir()}}}
			err := tmux.AdoptServer(pfmtmux.WithClientRunner(context.Background(), fake), ChatServer{
				Socket:            socket,
				ChatName:          test.chat,
				ChatNameAutomatic: test.automatic,
				Unnamed:           "Claude",
				Width:             220,
				Height:            50,
				Tied:              test.tied,
			}, "%4")
			if got := errorText(err); got != test.wantErr {
				t.Fatalf("AdoptServer error = %q, want %q", got, test.wantErr)
			}
			if len(asked) < len(test.want) || !reflect.DeepEqual(asked[:len(test.want)], test.want) {
				t.Fatalf("tmux was asked %q, want first %q", asked, test.want)
			}
			last := asked[len(asked)-1]
			if last[0] != "if-shell" {
				last = nil
			}
			if !slices.Equal(last, test.wantLast) {
				t.Fatalf("the chat is tied to its terminal by %q, want %q", last, test.wantLast)
			}
			if configured := len(asked) > len(test.want); configured != (test.wantErr == "") {
				t.Fatalf("the fleet's options were set: %v, want %v (%q)", configured, test.wantErr == "", asked)
			}
			// This home has no theme state: the theme sync is off, and the server keeps its own colours.
			for _, command := range asked {
				if slices.ContainsFunc(
					command,
					func(word string) bool { return strings.Contains(word, "@pfm-theme") },
				) {
					t.Errorf("a theme option was set with the sync off: %q", command)
				}
			}
		})
	}
}

// themeBirthCase is one birth of a chat server with the theme door observed.
type themeBirthCase struct {
	name       string
	env        paths.Env
	applyErr   error
	wantCalled bool
	wantWarn   string
}

// TestAdoptServerThemesTheServerNonFatally: an adopted server gets the theme
// through themesync.ApplyTmuxServer (which is itself a no-op while the sync is
// off), on the spawner's own socket directory and the state directory its home
// resolves; a theme failure is a warning in the activity log and the chat
// still opens, and a spawner with no home skips the door with a warning.
func TestAdoptServerThemesTheServerNonFatally(t *testing.T) {
	home := t.TempDir()
	cases := []themeBirthCase{
		{name: "applied", env: &paths.MapEnv{Values: map[string]string{paths.EnvHome: home}}, wantCalled: true},
		{
			name: "failure is a warning",
			env:  &paths.MapEnv{Values: map[string]string{paths.EnvHome: home}},
			applyErr: errors.New(
				"tmux refused the option",
			),
			wantCalled: true,
			wantWarn:   "tmux theme of a chat server failed",
		},
		{
			name: "no home skips with a warning", env: &paths.MapEnv{HomeErr: errors.New("no home")},
			wantWarn: "tmux theme of a chat server skipped: no home",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, recorder := obs.Test(t)
			dir := t.TempDir()
			var gotState, gotSocket string
			called := false
			tmux := TmuxAdopter{TmuxDir: dir, Env: tc.env}
			tmux.applyTheme = func(_ context.Context, servers themesync.TmuxServers, stateDir, socket string) error {
				called, gotState, gotSocket = true, stateDir, socket
				if adapter, ok := servers.(themetmux.Servers); !ok || adapter.TmuxDir != dir {
					t.Errorf("servers = %#v, want the themetmux adapter over %s", servers, dir)
				}
				return tc.applyErr
			}
			err := tmux.AdoptServer(
				fakeTmux(ctx),
				ChatServer{Socket: "cc-1800000099-1-1", Unnamed: "Claude", Width: 80, Height: 24},
				"%4",
			)
			if err != nil {
				t.Fatalf("a theme outcome must never fail the chat: %v", err)
			}
			if called != tc.wantCalled {
				t.Fatalf("applyTheme called = %v, want %v", called, tc.wantCalled)
			}
			if tc.wantCalled && (gotState != themesync.DefaultStateDir(home) || gotSocket != "cc-1800000099-1-1") {
				t.Fatalf(
					"applyTheme(stateDir=%q, socket=%q), want the home's state dir and the chat's socket",
					gotState,
					gotSocket,
				)
			}
			warned := ""
			for _, record := range recorder.Records() {
				if record.Level == "WARN" {
					warned = record.Message
				}
			}
			if warned != tc.wantWarn {
				t.Fatalf("warning = %q, want %q; log: %s", warned, tc.wantWarn, recorder.Raw())
			}
		})
	}
}

// A binary that resolves nowhere, by name on PATH or by absolute path, is refused with how to fix it.
func TestEngineReachableNamesTheUnreachableBinary(t *testing.T) {
	dir := t.TempDir()
	here := filepath.Join(dir, "claude")
	if err := testjail.WriteExecutableNeverRun(here, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	host := &deps.FakeRunner{}
	host.ScriptLookPath("claude", here, nil)
	host.ScriptLookPath("gone", "", errors.New("not found"))
	for _, row := range []struct{ name, binary, want string }{
		{name: "none stated"},
		{name: "a name on PATH", binary: "claude"},
		{name: "an absolute path", binary: "{dir}/claude"},
		{
			"a name on no PATH", "gone",
			`engine binary "gone" is not reachable from this process's PATH: not found — a systemd user service starts ` +
				"with systemd's default PATH; pin an absolute <engine>.binary in the machine config or extend the unit's " +
				"Environment=PATH",
		},
		{
			"a missing absolute path", "{dir}/engines/claude", "engine binary {dir}/engines/claude is not on disk: stat " +
				"{dir}/engines/claude: no such file or directory — fix the configured <engine>.binary path",
		},
		{"a folder", "{dir}", "engine binary {dir} is not an executable file"},
	} {
		err := EngineReachable(host, strings.ReplaceAll(row.binary, "{dir}", dir))
		if got := strings.ReplaceAll(errorText(err), dir, "{dir}"); got != row.want {
			t.Errorf("%s: EngineReachable = %q, want %q", row.name, got, row.want)
		}
	}
}
