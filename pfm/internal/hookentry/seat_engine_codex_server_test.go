package hookentry

import (
	"slices"
	"strings"
	"testing"
)

// A start of the Codex program is a chat's app server only by its own verb and flag, never by a chat's words.
func TestCodexServer(t *testing.T) {
	for line, want := range map[string]bool{
		"app-server --listen unix:///s":              true,
		"-c k=v app-server --listen unix:///s":       true,
		"app-server":                                 false,
		"--listen unix:///s app-server":              false,
		"--remote unix:///s":                         false,
		"--remote x -- app-server --listen unix://s": false,
		"": false,
	} {
		if got := codexServer(strings.Fields(line)); got != want {
			t.Errorf("codexServer(%q) = %t, want %t", line, got, want)
		}
	}
}

// Codex refuses a screen's other flags before its app-server: only what every Codex process reads at its start goes.
func TestCodexServerFlags(t *testing.T) {
	got := codexServerFlags([]string{
		"--yolo", "-c", "a=1", "--config=b=2", "-m", "gpt", "--enable", "hooks", "--disable=x", "--strict-config",
		"--dangerously-bypass-hook-trust", "--", "-c", "the prompt",
	})
	want := []string{
		"-c", "a=1", "--config=b=2", "--enable", "hooks", "--disable=x", "--strict-config",
		"--dangerously-bypass-hook-trust",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("codexServerFlags = %q, want %q", got, want)
	}
	if got := codexServerFlags([]string{"--yolo", "--", "-c", "a=1"}); len(got) != 0 {
		t.Fatalf("codexServerFlags of a prompt that reads as flags = %q, want none", got)
	}
	if got := codexServerFlags([]string{"-c", "--", "-c", "p"}); !slices.Equal(got, []string{"-c"}) {
		t.Fatalf("codexServerFlags of a flag before the delimiter = %q, want the flag alone", got)
	}
}
