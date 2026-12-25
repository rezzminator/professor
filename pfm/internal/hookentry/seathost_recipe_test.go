package hookentry

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// TestRefreshSeatRunRewritesTheLaunchMCPFile pins the start door every Herdr
// seat runs: a Claude recipe whose launch MCP file was pruned starts with the
// file present again, holding the current rendering; another engine's recipe
// is left as recorded.
func TestRefreshSeatRunRewritesTheLaunchMCPFile(t *testing.T) {
	for _, tc := range []struct {
		engine pfmengine.ID
		want   string
	}{
		{pfmengine.Claude, `{"mcpServers":{}}`},
		{pfmengine.Codex, ""},
	} {
		t.Run(string(tc.engine), func(t *testing.T) {
			home := t.TempDir()
			file := filepath.Join(paths.ClaudeMCPConfigDir(home), "claude-mcp-5e6f7a8b.json")
			binary := filepath.Join(home, "engine")
			recorded := []string{"--resume", "a-session", "--mcp-config", file}
			run, err := refreshSeatRun(
				fleetdb.SeatRun{Binary: binary, CWD: home, Args: recorded},
				fleetdb.Seat{Name: "desk", Engine: string(tc.engine)},
				config.Runtime{Config: config.Defaults(home, nil), Paths: paths.Values{Home: home}},
				io.Discard,
			)
			if err != nil {
				t.Fatal(err)
			}
			if got := run.Args[len(run.Args)-1]; got != file {
				t.Fatalf("recipe MCP word = %q, want the recorded %q", got, file)
			}
			body, err := os.ReadFile(file)
			if tc.want == "" {
				if err == nil {
					t.Fatalf("%s engine recipe wrote %s: %s", tc.engine, file, body)
				}
				return
			}
			if err != nil || string(body) != tc.want {
				t.Fatalf("launch MCP file %s = %q (%v), want %q", file, body, err, tc.want)
			}
		})
	}
}

// A retry of a failed resume renders its recipe again from the config as it
// stands now and saves it; every other start runs the recipe its door just
// saved, and a config that cannot be read refuses the retry by the chat's name.
func TestSeatStartRunRendersARetriedResumeAgain(t *testing.T) {
	const session = "019f0000-0000-7000-8000-000000000002"
	resume := []string{"--resume", session, "--model", "opus"}
	birth := []string{"--session-id", session, "--model", "opus", "the first prompt"}
	for _, tc := range []struct {
		name    string
		state   string
		reload  bool
		args    []string
		broken  bool
		renders bool
	}{
		{name: "failed resume", state: "failed", args: resume, renders: true},
		{name: "failed birth with its prompt", state: "failed", args: birth},
		{name: "reload just rendered", state: "failed", reload: true, args: resume},
		{name: "restore just rendered", state: "lost", args: resume},
		{name: "broken config", state: "failed", args: resume, broken: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := testjail.Fleet(t)
			values, err := paths.Resolve()
			if err != nil {
				t.Fatal(err)
			}
			account := filepath.Join(values.Home, "account-1")
			if err := os.MkdirAll(account, 0o700); err != nil {
				t.Fatal(err)
			}
			stale, current := filepath.Join(root, "stale-claude"), filepath.Join(root, "current-claude")
			for _, binary := range []string{stale, current} {
				if err := testjail.WriteExecutableNeverRun(binary, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			body, err := json.Marshal(map[string]any{
				"version": config.Version,
				"accounts": []any{map[string]any{
					"id": 1, "configDir": account,
					"claude": map[string]any{"settings": map[string]any{"apiKeyHelper": "/fixture/current-login"}},
				}},
				"claude": map[string]any{"binary": current, "remoteControl": false},
			})
			if err != nil {
				t.Fatal(err)
			}
			// The supervisor started on this config's path before it was edited.
			runtime := config.Runtime{Paths: values, Config: config.Defaults(values.Home, nil)}
			runtime.Config.Path = filepath.Join(root, "machine.config.json")
			if tc.broken {
				body = []byte("{")
			}
			transcript := filepath.Join(root, "claude", "project", session+".jsonl")
			said := `{"type":"user","cwd":"/work","message":{"content":"go on"}}` + "\n"
			for path, content := range map[string]string{runtime.Config.Path: string(body), transcript: said} {
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			db := fleetdb.OpenSharedState(context.Background(), values)
			defer func() {
				if err := db.Close(); err != nil {
					t.Error(err)
				}
			}()
			seat := fleetdb.Seat{
				SeatID: "retry-seat", SessionID: session, Name: "desk", Engine: string(pfmengine.Claude),
				Backend: "herdr", State: tc.state, ReloadPending: tc.reload,
			}
			saved := fleetdb.SeatRun{
				Binary: stale, CWD: values.Home, Args: tc.args, Env: []string{"CLAUDE_CONFIG_DIR=" + account},
			}
			if err := db.WriteSeatRun(seat.SeatID, saved); err != nil {
				t.Fatal(err)
			}
			run, err := seatStartRun(context.Background(), db, seat, runtime, io.Discard)
			after, readErr := db.ReadSeatRun(seat.SeatID)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if tc.broken {
				want := `chat "desk": its launch cannot be rendered from the current config: parse config ` +
					runtime.Config.Path + " at byte 1: unexpected EOF"
				if err == nil || err.Error() != want || !slices.Equal(after.Args, tc.args) {
					t.Fatalf(
						"retry on a broken config: err=%v saved=%q, want %q and the saved recipe kept",
						err,
						after.Args,
						want,
					)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !tc.renders {
				if run.Binary != stale || !slices.Equal(run.Args, tc.args) || !slices.Equal(after.Args, tc.args) {
					t.Fatalf("started %+v over saved %+v, want the saved %s %q", run, after, stale, tc.args)
				}
				return
			}
			parsed, err := claudelaunch.Parse(append([]string{run.Binary}, run.Args...))
			if err != nil {
				t.Fatal(err)
			}
			if run.Binary != current || parsed.Settings["apiKeyHelper"] != "/fixture/current-login" ||
				parsed.Model != "opus" || !slices.Equal(run.Args[:2], resume[:2]) ||
				after.Binary != current || !slices.Equal(after.Args, run.Args) {
				t.Fatalf(
					"retried %+v over saved %+v, want %s resuming on opus with the current login, saved",
					run,
					after,
					current,
				)
			}
		})
	}
}
