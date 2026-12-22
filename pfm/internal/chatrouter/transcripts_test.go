package chatrouter

import (
	"context"
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// History keeps the last spoken messages of the file crosschat names, tool rows left out.
func TestHistoryIsTheLastSpokenMessages(t *testing.T) {
	const path = "/claude/projects/p/s-1.jsonl"
	verbs, fake := over(t, acting(t), FakeAnswer{Text: path + "\nuser: hi"}, FakeAnswer{
		Text: `[{"role":"user","text":"hi"},{"role":"assistant","text":"ok","at":"2026-01-02T03:04:05Z"},` +
			`{"role":"tool","tool":"Bash","text":"ls"},{"role":"user","text":"bye"}]`,
	})
	source, got, err := verbs.History(context.Background(), "s-1", 2, "p")
	want := []transcript.HistoryMessage{
		{Role: "assistant", Text: "ok", Timestamp: "2026-01-02T03:04:05.000Z"}, {Role: "user", Text: "bye"},
	}
	if err != nil || source != path || !reflect.DeepEqual(got, want) {
		t.Errorf("History = %q, %+v, %v; want %q, %+v", source, got, err, path, want)
	}
	wantAsked := []string{
		`history {"args":["s-1"],"project":"p"}`, `read {"args":["` + path + `"],"json":true,"tail":"1073741824"}`,
	}
	if calls := asked(t, fake); !reflect.DeepEqual(calls, wantAsked) {
		t.Errorf("asked %q, want %q", calls, wantAsked)
	}
}

// A session the first project holds no chat of is looked for in the next; "" asks across all of them.
func TestHistoryTriesTheNextProject(t *testing.T) {
	const path = "/claude/projects/other/s-1.jsonl"
	verbs, fake := over(t, acting(t),
		FakeAnswer{Exit: 4, Text: "crosschat: no chat s-1"},
		FakeAnswer{Text: path + "\nuser: hi"},
		FakeAnswer{Text: `[{"role":"user","text":"hi"}]`},
	)
	source, got, err := verbs.History(context.Background(), "s-1", 2, "p", "")
	if err != nil || source != path || len(got) != 1 {
		t.Errorf("History = %q, %+v, %v; want %q and one message", source, got, err, path)
	}
	wantAsked := []string{
		`history {"args":["s-1"],"project":"p"}`, `history {"args":["s-1"]}`,
		`read {"args":["` + path + `"],"json":true,"tail":"1073741824"}`,
	}
	if calls := asked(t, fake); !reflect.DeepEqual(calls, wantAsked) {
		t.Errorf("asked %q, want %q", calls, wantAsked)
	}
}

// Read says whether earlier entries were left out, by asking for one more than it gives.
func TestReadTellsACutTail(t *testing.T) {
	chat := FakeAnswer{JSON: map[string]any{
		"name": "w1", "engine": "claude", "session_id": "s-1", "state": "idle", "transcript_path": "/p/s-1.jsonl",
	}}
	three := FakeAnswer{Text: `[{"role":"user","text":"a"},{"role":"assistant","text":"b"},{"role":"user","text":"c"}]`}
	for tail, want := range map[int]struct {
		first string
		cut   bool
	}{2: {"b", true}, 3: {"a", false}} {
		verbs, _ := over(t, acting(t), chat, three)
		_, got, cut, err := verbs.Read(context.Background(), "w1", tail)
		if err != nil || len(got) != tail || got[0].Text != want.first || cut != want.cut {
			t.Errorf("Read %d = %+v, cut %v, %v; want from %q, cut %v", tail, got, cut, err, want.first, want.cut)
		}
	}
}

func TestRecoverReadsCrosschatsCounts(t *testing.T) {
	verbs, _ := over(t, acting(t), FakeAnswer{
		Text: "recovered t-1\nfolder: /out\nmessages: 7\ncarried through compaction: 2\nmalformed lines: 1",
	}, FakeAnswer{Text: "recovered t-1"})
	want := Recovered{ThreadID: "t-1", Folder: "/out", Messages: 7, Carried: 2, Malformed: 1}
	if got, err := verbs.Recover(context.Background(), "t-1"); err != nil || got != want {
		t.Errorf("Recover = %+v, %v; want %+v", got, err, want)
	}
	const incomplete = `read crosschat recover: no thread and folder in "recovered t-1"`
	if _, err := verbs.Recover(context.Background(), "t-1"); errText(err) != incomplete {
		t.Errorf("Recover without a folder = %v, want %s", err, incomplete)
	}
}
