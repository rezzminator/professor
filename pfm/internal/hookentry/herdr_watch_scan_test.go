package hookentry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Only a main-thread user entry whose content (a string or a text block) is
// Claude's interrupt marker ends the turn, at the time the entry names; every
// other form Claude writes, or a re-carried copy, does not.
func TestClaudeInterrupt(t *testing.T) {
	cases := []struct {
		name  string
		entry string
		want  bool
		at    int64
	}{
		{"the dialog's interrupt text block", watchInterruptEntry, true, watchInterruptAt},
		{"the model turn's interrupt text block", watchModelInterruptEntry, true, watchModelInterruptAt},
		{
			"the interrupt as string content",
			`{"type":"user","isSidechain":false,"message":{"role":"user","content":"[Request interrupted by user for tool use]"}}`,
			true,
			0,
		},
		{
			"an unreadable timestamp",
			strings.Replace(watchModelInterruptEntry, "2026-10-16T08:57:41.146Z", "yesterday", 1),
			true,
			0,
		},
		{
			"a sub-agent's interrupt",
			strings.Replace(watchInterruptEntry, `"isSidechain":false`, `"isSidechain":true`, 1), false, 0,
		},
		{
			"a sub-agent's model turn interrupt",
			strings.Replace(watchModelInterruptEntry, `"isSidechain":false`, `"isSidechain":true`, 1), false, 0,
		},
		{"the rejection alone", watchRejectionEntry, false, 0},
		{"the next request's blob re-carrying it", `{"type":"api-request-blob","content":[{"type":"text",` +
			`"text":"[Request interrupted by user]"}]}`, false, 0},
		{"an assistant quoting it", `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text",` +
			`"text":"[Request interrupted by user for tool use]"}]}}`, false, 0},
		{"a prompt that mentions it", `{"type":"user","message":{"role":"user","content":` +
			`"why [Request interrupted by user]?"}}`, false, 0},
		{"a torn line", watchInterruptEntry[20:], false, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			at, got := claudeInterrupt([]byte(tc.entry + "\n"))
			stamp := int64(0)
			if !at.IsZero() {
				stamp = at.UnixNano()
			}
			if got != tc.want || stamp != tc.at {
				t.Fatalf("claudeInterrupt(%s) = %d, %v; want %d, %v", tc.entry, stamp, got, tc.at, tc.want)
			}
		})
	}
}

// The scan reads only complete lines past its offset: a line torn by the
// offset is skipped, a line still being written is read once it ends, and a
// line longer than any interrupt entry is passed over without being held.
func TestHerdrWatchScan(t *testing.T) {
	write := func(t *testing.T, path, content string) {
		t.Helper()
		file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = file.Close() }()
		if _, err := file.WriteString(content); err != nil {
			t.Fatal(err)
		}
	}
	scan := func(t *testing.T, watch *herdrWatch, want bool) {
		t.Helper()
		_, got, err := watch.scan()
		if err != nil || got != want {
			t.Fatalf("scan at offset %d = %v, %v; want %v, nil", watch.offset, got, err, want)
		}
	}
	// An interrupt entry is read once: the scan after it goes on past it.
	t.Run("an offset inside a line", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "s.jsonl")
		write(t, path, watchInterruptEntry+"\n")
		watch := &herdrWatch{transcript: path, offset: int64(len(watchInterruptEntry) / 2)}
		scan(t, watch, false)
		write(t, path, watchRejectionEntry+"\n")
		scan(t, watch, false)
		write(t, path, watchInterruptEntry+"\n"+watchToolUseEntry+"\n")
		scan(t, watch, true)
		scan(t, watch, false)
		if size := int64(
			len(watchInterruptEntry)*2 + len(watchRejectionEntry) + len(watchToolUseEntry) + 4,
		); watch.offset != size {
			t.Fatalf("offset after the interrupt = %d, want the file's %d bytes read", watch.offset, size)
		}
	})
	t.Run("a line still being written", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "s.jsonl")
		write(t, path, watchToolUseEntry+"\n")
		watch := &herdrWatch{transcript: path, offset: int64(len(watchToolUseEntry) + 1)}
		write(t, path, watchInterruptEntry[:40])
		scan(t, watch, false)
		if watch.offset != int64(len(watchToolUseEntry)+1) {
			t.Fatalf("offset = %d, want it kept at the unfinished line's start", watch.offset)
		}
		write(t, path, watchInterruptEntry[40:]+"\n")
		scan(t, watch, true)
	})
	t.Run("a line longer than any interrupt entry", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "s.jsonl")
		write(t, path, "")
		watch := &herdrWatch{transcript: path}
		huge := `{"type":"user","message":{"role":"user","content":"` + strings.Repeat("x", 300<<10)
		write(t, path, huge)
		scan(t, watch, false)
		write(t, path, `[Request interrupted by user for tool use]"}}`+"\n")
		scan(t, watch, false)
		write(t, path, watchInterruptEntry+"\n")
		scan(t, watch, true)
	})
}
