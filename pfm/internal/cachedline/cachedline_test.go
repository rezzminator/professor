package cachedline

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReadLineTellsNoLineFromAnUnreadableOne(t *testing.T) {
	files := FilesOf(t.TempDir(), "chat")
	for _, tc := range []struct {
		name, body string
		cut        bool // the file is left empty
		want       Line
		found      bool
		err        string
	}{
		{name: "no file"},
		{name: "cut empty by a crash", cut: true},
		{
			name: "whole", body: `{"v":1,"output":"a\n","finished_at":7,"error":"boom"}`, found: true,
			want: Line{V: 1, Output: "a\n", FinishedAt: 7, Error: "boom"},
		},
		{name: "another version", body: `{"v":2,"output":"a\n"}`},
		{name: "not JSON", body: "\x00", err: "decode paced line " + files.Out + ": invalid character '\\x00' looking for beginning of value"},
	} {
		if tc.body != "" || tc.cut {
			if err := os.WriteFile(files.Out, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		line, found, err := files.ReadLine()
		if line != tc.want || found != tc.found || (err == nil) != (tc.err == "") ||
			err != nil && err.Error() != tc.err {
			t.Errorf("%s: %+v, %t, %v; want %+v, %t, %q", tc.name, line, found, err, tc.want, tc.found, tc.err)
		}
	}
	want := Line{V: Version, Output: "b\n", FinishedAt: 9}
	if err := files.WriteLine(want); err != nil {
		t.Fatal(err)
	}
	if line, found, err := files.ReadLine(); line != want || !found || err != nil {
		t.Errorf("written line reads %+v, %t, %v; want %+v", line, found, err, want)
	}
}

func TestPruneDueOnceAnHour(t *testing.T) {
	dir, now := t.TempDir(), time.Unix(1_800_000_000, 0)
	if due, err := PruneDue(dir, now); !due || err != nil {
		t.Errorf("never pruned: %t, %v; want due", due, err)
	}
	stamp := filepath.Join(dir, PruneStamp)
	if err := os.WriteFile(stamp, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		age  time.Duration
		want bool
	}{{time.Hour - time.Second, false}, {time.Hour, true}, {time.Hour + time.Second, true}} {
		if err := os.Chtimes(stamp, now.Add(-tc.age), now.Add(-tc.age)); err != nil {
			t.Fatal(err)
		}
		if due, err := PruneDue(dir, now); due != tc.want || err != nil {
			t.Errorf("pruned %s ago: %t, %v; want %t", tc.age, due, err, tc.want)
		}
	}
}
