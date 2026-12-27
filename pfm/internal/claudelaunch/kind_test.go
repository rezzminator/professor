package claudelaunch

import (
	"strings"
	"testing"
)

func TestKindOfReadsACommandLineAsClaudeCodeDoes(t *testing.T) {
	names := map[Kind]string{KindChat: "chat", KindHeadless: "headless", KindCommand: "command"}
	for _, test := range []struct {
		words string // blank-separated, "_" a blank inside one word
		want  string // the kind, and a chat's first word
	}{
		{"", "chat"},
		{"--", "chat"},
		{"-", "chat -"},
		{"hello", "chat hello"},
		{"fix stop", "chat fix"},
		{"stop_the_server", "chat stop the server"},
		{"stop", "command"},
		{"stop the server", "command"},
		{"-- stop", "command"},
		{"-- fix -p", "chat fix"},
		{"-- --help", "chat --help"},
		{"--verbose doctor", "command"},
		{"mcp add x -- npx -p y", "command"},
		{"--help", "command"},
		{"fix --version", "command"},
		{"-v", "command"},
		{"--bg-anything-new /tmp/s", "command"},
		{"--daemon-anything-new", "command"},
		{"--handle-uri claude-cli://x", "command"},
		{"--runner-declares=x", "command"},
		{"-p", "headless"},
		{"-p stop", "headless"},
		{"fix --print", "headless"},
		{"-cp fix", "headless"},
		{"-ch", "command"},
		{"-c", "chat"},
		{"-rp", "chat"}, // the chat named p
		{"--output-format json fix", "headless"},
		{"--output-format=json", "headless"},
		{"--bg fix", "headless"},
		{"--background", "headless"},
		{"--name -p fix", "chat fix"},
		{"--name logs", "chat"},
		{"--name=x logs", "command"},
		{"--name x logs", "command"},
		{"--name", "chat"},
		{"--resume stop", "chat"},
		{"--resume stop kill", "command"},
		{"--resume --verbose stop", "command"},
		{"-w stop", "chat"},
		{"--add-dir /a stop kill", "chat"},
		{"--add-dir /a --verbose kill", "command"},
	} {
		words := strings.Fields(test.words)
		for index := range words {
			words[index] = strings.ReplaceAll(words[index], "_", " ")
		}
		kind, word := KindOf(words)
		if got := strings.TrimSpace(names[kind] + " " + word); got != test.want {
			t.Errorf("KindOf(%q) = %q, want %q", words, got, test.want)
		}
	}
}
