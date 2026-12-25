package cachedline

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/rezzminator/professor/pfm/internal/filelock"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// servable is a chat whose next tick needs only its cached line.
type servable struct {
	env   *paths.MapEnv
	now   time.Time
	dir   string
	files Files
	lock  *os.File
}

const (
	tickInput  = `{"session_id":"chat","model":{"id":"m"},"effort":{"level":"high"},"cost":{"total_duration_ms":2}}`
	tickLine   = "\x1b[32m◆ Opus\x1b[0m │ cached\n2nd row  \n"
	tickRecord = "{\"level\":\"high\",\"model\":\"m\"}\n"
)

func newServable(t *testing.T) *servable {
	t.Helper()
	home, sid := t.TempDir(), t.TempDir()
	chat := &servable{now: time.Unix(1_800_000_000, 0), env: &paths.MapEnv{
		Values: map[string]string{"PFM_HOME": home, "PFM_SID_DIR": sid},
	}}
	var err error
	if chat.dir, err = Dir(filepath.Join(home, "tmp")); err != nil {
		t.Fatal(err)
	}
	chat.files = FilesOf(chat.dir, Key([]byte(tickInput), chat.env))
	stamp := filepath.Join(chat.dir, PruneStamp)
	for path, body := range map[string]string{
		stamp:                             "",
		chat.files.Input:                  "older",
		SessionRecordPath(sid, "chat"):    tickRecord,
		filepath.Join(chat.dir, "x.lock"): "",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(stamp, chat.now, chat.now); err != nil {
		t.Fatal(err)
	}
	if err := chat.files.WriteLine(Line{V: Version, Output: tickLine, FinishedAt: 1}); err != nil {
		t.Fatal(err)
	}
	var free bool
	if chat.lock, free, err = filelock.Take("test lock", chat.files.Lock); err != nil || !free {
		t.Fatalf("hold the worker's lock: free %t, err %v", free, err)
	}
	t.Cleanup(func() {
		if err := chat.lock.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
			t.Error(err)
		}
	})
	return chat
}

// A tick is answered from the cache only while a worker keeps that cache; every
// other state is left to the ordinary command, with the input still whole.
func TestTickAnswersOnlyWhatTheCachedLineAnswers(t *testing.T) {
	sid := func(chat *servable) string { return SessionRecordPath(chat.env.Values["PFM_SID_DIR"], "chat") }
	write := func(path, body string) error { return os.WriteFile(path, []byte(body), 0o600) }
	for _, tc := range []struct {
		name   string
		input  string
		change func(*servable) error
		served bool
	}{
		{name: "worker holds the chat", served: true},
		{name: "no worker", change: func(c *servable) error { return c.lock.Close() }},
		{name: "no line yet", change: func(c *servable) error { return os.Remove(c.files.Out) }},
		{name: "another build's line", change: func(c *servable) error { return write(c.files.Out, `{"v":0,"output":"x"}`) }},
		{name: "torn line", change: func(c *servable) error { return write(c.files.Out, "") }},
		{name: "failed render", change: func(c *servable) error {
			return c.files.WriteLine(Line{V: Version, Output: "kept\n", Error: "boom"})
		}},
		{name: "model switched", change: func(c *servable) error { return write(sid(c), `{"level":"high","model":"n"}`+"\n") }},
		{name: "nothing recorded", change: func(c *servable) error { return os.Remove(sid(c)) }},
		{name: "prune due", change: func(c *servable) error { c.now = c.now.Add(PruneEvery); return nil }},
		{name: "directory not private", change: func(c *servable) error {
			if err := os.Rename(c.dir, c.dir+"-moved"); err != nil {
				return err
			}
			return os.Symlink(c.dir+"-moved", c.dir)
		}},
		{name: "input not writable", change: func(c *servable) error {
			return errors.Join(os.Remove(c.files.Input), os.Mkdir(c.files.Input, 0o700))
		}},
		{name: "terminal resized", change: func(c *servable) error { c.env.Values["COLUMNS"] = "80"; return nil }},
		{name: "chat moved to another account", change: func(c *servable) error { c.env.Values["CLAUDE_CONFIG_DIR"] = "/a/2"; return nil }},
		{name: "names no chat", input: `{"model":{"id":"m"}}`},
		{name: "not json", input: `{`},
		{name: "empty input", input: "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chat, input := newServable(t), tickInput
			if tc.input != "" {
				input = tc.input
			}
			if tc.change != nil {
				if err := tc.change(chat); err != nil {
					t.Fatal(err)
				}
			}
			var stdout, stderr strings.Builder
			raw, served := tick(strings.NewReader(input), &stdout, &stderr, chat.env, chat.now)
			want := ""
			if tc.served {
				want = tickLine
			}
			if served != tc.served || stdout.String() != want || string(raw) != input || stderr.Len() != 0 {
				t.Fatalf("served %t stdout %q input %q stderr %q; want served %t stdout %q input %q", served,
					stdout.String(), raw, stderr.String(), tc.served, want, input)
			}
			if saved, err := os.ReadFile(chat.files.Input); tc.served && (err != nil || string(saved) != input) {
				t.Fatalf("saved input %q (%v); want the tick's, the chat's sign of life", saved, err)
			}
		})
	}
}

func TestTickTellsAStreamItCannotReadOrWrite(t *testing.T) {
	chat := newServable(t)
	var stdout, stderr strings.Builder
	broken := iotest.TimeoutReader(iotest.OneByteReader(strings.NewReader(tickInput)))
	if raw, served := tick(
		broken,
		&stdout,
		&stderr,
		chat.env,
		chat.now,
	); served || string(raw) != "{" ||
		stdout.Len() != 0 {
		t.Fatalf(
			"broken stdin: served %t input %q stdout %q; want the byte read handed on",
			served,
			raw,
			stdout.String(),
		)
	}
	closed, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	if _, served := tick(strings.NewReader(tickInput), closed, &stderr, chat.env, chat.now); !served ||
		stderr.String() != "pfm statusline: write output (fail-open): write "+closed.Name()+": file already closed\n" {
		t.Fatalf("closed stdout: served %t stderr %q; want the failure told, exit 0", served, stderr.String())
	}
}
