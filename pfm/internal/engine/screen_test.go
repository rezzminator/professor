package engine

import (
	"strings"
	"testing"
)

// A value spelled like a subcommand is none, and neither is a word past "--".
func TestWhatOpensAScreen(t *testing.T) {
	for _, test := range []struct {
		engine ID
		args   string
		want   bool
	}{
		{Codex, "", true},
		{Codex, "resume 1", true},
		{Codex, "-p exec", true},
		{Codex, "-m review fix it", true},
		{Codex, "-- exec", true},
		{Codex, "-p work exec hi", false},
		{Codex, "e hi", false},
		{Codex, "review", false},
		{Codex, "app-server", false},
		{Codex, "--version", false},
		{OpenCode, "", true},
		{OpenCode, "/src", true},
		{OpenCode, "attach http://x", true},
		{OpenCode, "--agent run", true},
		{OpenCode, "--continue", true},
		{OpenCode, "run hi", false},
		{OpenCode, "--log-level INFO serve", false},
		{OpenCode, "plug x", false},
		{OpenCode, "-v", false},
		{OMP, "", true},
		{OMP, "fix the tests", true},
		{OMP, "fix config", true},
		{OMP, "--session-id 0192e4a0-0000-7000-8000-000000000001 -e /x/omp.js", true},
		{OMP, "--resume config", true},
		{OMP, "--model x --thinking high hello", true},
		{OMP, "--no-title -- config", true},
		{OMP, "-- -p", true},
		{OMP, "launch --model x", true},
		{OMP, "config list", false},
		{OMP, "--no-title config", false},
		{OMP, "--cwd /src stats", false},
		{OMP, "-p hi", false},
		{OMP, "hi --print", false},
		{OMP, "--mode rpc", false},
		{OMP, "--mode=json hi", false},
		{OMP, "--help", false},
		{OMP, "--version", false},
		{OMP, "__omp_worker_daemon", false},
	} {
		opens := map[ID]func([]string) bool{
			Codex: CodexOpensScreen, OpenCode: OpenCodeOpensScreen, OMP: OMPOpensScreen,
		}[test.engine]
		if got := opens(strings.Fields(test.args)); got != test.want {
			t.Errorf("%s %q opens a screen = %v, want %v", test.engine, test.args, got, test.want)
		}
	}
}
