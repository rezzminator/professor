package exitclose

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// historyLine is one prompt as Claude Code appends it to history.jsonl.
func historyLine(display, session string) string {
	return `{"display":"` + display + `","pastedContents":{},"timestamp":1796324028550,` +
		`"project":"/work/project","sessionId":"` + session + `"}` + "\n"
}

// TestHistoryAsksClose: the last prompt the session typed decides, read from
// the file's tail; another chat's lines, a torn line and a window opening
// mid-line are skipped, a last prompt typed before the run started asks
// nothing, and a missing file or a tail without the session's
// prompt is an error, never a close.
func TestHistoryAsksClose(t *testing.T) {
	const ours, other = "d1039c44-3ec0-4979-98a0-6ee155e39071", "5f0c2b7e-0000-4000-8000-000000000002"
	long := historyLine(strings.Repeat("x", 300), other)
	for _, tc := range []struct {
		name    string
		content *string
		tail    int64
		since   time.Time
		want    bool
		wantErr error
	}{
		{name: "exit d closes", content: ptr(historyLine("hello", ours) + historyLine("/exit d", ours)), want: true},
		{name: "exit e closes", content: ptr(historyLine("/exit e", ours)), want: true},
		{name: "exit e trimmed closes", content: ptr(historyLine(" /exit e ", ours)), want: true},
		{name: "plain exit keeps the shell", content: ptr(historyLine("/exit d", ours) + historyLine("/exit", ours))},
		{name: "exit with another word keeps the shell", content: ptr(historyLine("/exit x", ours))},
		{
			name:    "another session's exit d after ours keeps the shell",
			content: ptr(historyLine("/exit", ours) + historyLine("/exit d", other)),
		},
		{
			name:    "ours after another session's plain exit closes",
			content: ptr(historyLine("/exit", other) + historyLine("/exit d", ours)), want: true,
		},
		{
			name:    "a torn last line is skipped",
			content: ptr(historyLine("/exit e", ours) + `{"display":"/exit","sessionId":"` + ours[:8]), want: true,
		},
		{
			name:    "a line longer than the tail window hides ours",
			content: ptr(historyLine("/exit d", ours) + long), tail: 200, wantErr: errNoPrompt,
		},
		{
			name:    "a window opening mid-line still reads the whole lines after it",
			content: ptr(long + historyLine("/exit d", ours)), tail: 200, want: true,
		},
		{
			name:    "an earlier run's exit d keeps the shell",
			content: ptr(historyLine("/exit d", ours)), since: time.UnixMilli(1796324028551),
		},
		{
			name:    "exit d typed as the run starts closes",
			content: ptr(historyLine("/exit d", ours)), since: time.UnixMilli(1796324028550), want: true,
		},
		{name: "no prompt of the session", content: ptr(historyLine("/exit d", other)), wantErr: errNoPrompt},
		{name: "empty file", content: ptr(""), wantErr: errNoPrompt},
		{name: "missing file", wantErr: fs.ErrNotExist},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), historyFile)
			if tc.content != nil {
				if err := os.WriteFile(path, []byte(*tc.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			tail := tc.tail
			if tail == 0 {
				tail = historyTail
			}
			got, err := historyTailAsks(path, ours, tc.since, tail, closeDisplays)
			if got != tc.want || !errors.Is(err, tc.wantErr) || (tc.wantErr == nil) != (err == nil) {
				t.Fatalf("historyTailAsks(%s) = %t, %v; want %t, %v", path, got, err, tc.want, tc.wantErr)
			}
		})
	}
}

// TestHistoryAsksClearClose: the /clear that ended the session asks a full
// close only as `/clear d` or `/clear e`; a plain /clear, another word, an
// earlier prompt or another session's /clear e asks nothing.
func TestHistoryAsksClearClose(t *testing.T) {
	const ours, other = "d1039c44-3ec0-4979-98a0-6ee155e39071", "5f0c2b7e-0000-4000-8000-000000000002"
	for _, tc := range []struct {
		name    string
		content string
		want    bool
		wantErr error
	}{
		{name: "clear e closes", content: historyLine("hello", ours) + historyLine("/clear e", ours), want: true},
		{name: "clear d closes", content: historyLine("/clear d", ours), want: true},
		{name: "plain clear keeps the chat", content: historyLine("/clear e", ours) + historyLine("/clear", ours)},
		{name: "clear with another word keeps the chat", content: historyLine("/clear x", ours)},
		{name: "exit e is no clear", content: historyLine("/exit e", ours)},
		{
			name:    "another session's clear e after ours keeps the chat",
			content: historyLine("/clear", ours) + historyLine("/clear e", other),
		},
		{name: "no prompt of the session", content: historyLine("/clear e", other), wantErr: errNoPrompt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, historyFile), []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := HistoryAsksClearClose(dir, ours)
			if got != tc.want || !errors.Is(err, tc.wantErr) || (tc.wantErr == nil) != (err == nil) {
				t.Fatalf("HistoryAsksClearClose(%s) = %t, %v; want %t, %v", dir, got, err, tc.want, tc.wantErr)
			}
		})
	}
}

func ptr(value string) *string { return &value }
