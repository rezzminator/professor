package statusline

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/statusline/source"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// A chat whose directory was deleted says so once per chat and directory, and draws it every time.
func TestGitSegmentSaysADeletedDirectoryOncePerChat(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "gone")
	cache := t.TempDir()
	cause := &fs.PathError{Op: "lstat", Path: missing, Err: syscall.ENOENT}
	line := "statusline: git " + missing + ": " + cause.Error() + "\n"
	for _, tc := range []struct{ session, warned string }{{"s1", line}, {"s1", ""}, {"s2", line}} {
		var warn bytes.Buffer
		got := gitSegment(Runtime{Warn: &warn, CacheDir: cache, Source: func(string, string) (source.Answer, error) {
			return source.Answer{}, nil
		}}, missing, tc.session)
		if drawn := stripANSICodes(got.text(0)); drawn != "dir gone" || warn.String() != tc.warned {
			t.Errorf(
				"%s: segment %q, warned %q; want %q and %q",
				tc.session,
				drawn,
				warn.String(),
				"dir gone",
				tc.warned,
			)
		}
	}
}

// A young agent has no transcript yet: it is said only once a minute old, and then once per chat.
func TestAgentFactsMissingTranscriptIsSaidOnceAndOnlyAfterItsFirstMinute(t *testing.T) {
	session := subagentSession(t, nil, map[string]string{"a1": "builder"})
	path := transcript.SubagentTranscript(transcript.SubagentsDir(session), "a1")
	meta := transcript.SubagentMetaPath(path)
	cache := t.TempDir()
	cause := &fs.PathError{Op: "open", Path: path, Err: syscall.ENOENT}
	line := "statusline: agents: a1: open sub-agent transcript " + path + ": " + cause.Error() + "\n"
	for _, tc := range []struct {
		name   string
		age    time.Duration
		warned string
	}{{"young", time.Minute - time.Second, ""}, {"a minute old", time.Minute, line}, {"said already", time.Hour, ""}} {
		must(t, os.Chtimes(meta, subagentNow.Add(-tc.age), subagentNow.Add(-tc.age)))
		facts, warned := factsFixture(t, agentsFixture{session: session, cacheDir: cache},
			`{"id":"a1","status":"running"}`)
		if warned != tc.warned || !facts["a1"].Absent {
			t.Errorf("%s: warned %q, absent %t; want %q", tc.name, warned, facts["a1"].Absent, tc.warned)
		}
	}
}
