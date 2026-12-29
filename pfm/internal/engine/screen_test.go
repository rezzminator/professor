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
	} {
		opens := map[ID]func([]string) bool{Codex: CodexOpensScreen, OpenCode: OpenCodeOpensScreen}[test.engine]
		if got := opens(strings.Fields(test.args)); got != test.want {
			t.Errorf("%s %q opens a screen = %v, want %v", test.engine, test.args, got, test.want)
		}
	}
}
