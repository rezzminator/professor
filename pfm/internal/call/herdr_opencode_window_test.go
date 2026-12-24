package call

import (
	"context"
	"errors"
	"strings"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
)

// seedOpenCodeChats makes the store pfm reads hold a named chat and its
// sub-agent, a chat of another name, two that share one, and two unnamed.
// It returns the door that writes one more text into it.
func seedOpenCodeChats(t *testing.T) (say func(session, role, text string)) {
	t.Helper()
	root := t.TempDir()
	t.Setenv(paths.EnvOpenCodeRoot, root)
	db, err := sqlitedb.OpenStore(context.Background(), index.OpenCodeStorePath(root))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	exec := func(statement string, args ...any) {
		if _, err := db.Exec(statement, args...); err != nil {
			t.Error(err)
		}
	}
	exec(`CREATE TABLE project(id,worktree);
CREATE TABLE session(id TEXT,project_id TEXT,parent_id TEXT,title TEXT,directory TEXT,time_created INT,time_updated INT,time_archived INT);
CREATE TABLE message(id,session_id,time_created INT,time_updated INT,data TEXT);
CREATE TABLE part(id,message_id,session_id,time_created INT,time_updated INT,data TEXT);
INSERT INTO session VALUES
('ses_labber','p',NULL,'LABBER','/work',1,9,NULL),
('ses_scout','p','ses_labber','Read the shelves','/work',1,8,NULL),
('ses_lab','p',NULL,'LAB','/work',1,7,NULL),
('ses_twin_a','p',NULL,'TWIN','/work',1,6,NULL),
('ses_twin_b','p',NULL,'TWIN','/work',1,5,NULL),
('ses_new_a','p',NULL,'New session - 2026-01-02T03:04:05.678Z','/work',1,4,NULL),
('ses_new_b','p',NULL,'New session - 2026-01-02T03:05:05.678Z','/work',1,3,NULL),
('ses_silent','p',NULL,'New session - 2026-01-02T03:06:05.678Z','/work',1,2,NULL);`)
	said := 0
	say = func(session, role, text string) {
		said++
		exec(`INSERT INTO message VALUES(?1,?2,?1,?1,json_object('role',?3))`, said, session, role)
		exec(`INSERT INTO part VALUES(?1,?1,?2,?1,?1,json_object('type','text','text',?3))`, said, session, text)
	}
	for _, session := range []string{"ses_twin_a", "ses_twin_b", "ses_new_a", "ses_new_b"} {
		say(session, "user", "hello")
	}
	for session, letter := range map[string]string{"ses_twin_a": "a", "ses_twin_b": "b"} {
		say(session, "user", "count the pages of volume "+letter)
		say(session, "assistant", "Volume "+letter+" holds **exactly forty pages**, all numbered.")
	}
	say("ses_new_a", "user", "status?")
	say("ses_new_b", "user", "sweep the attic")
	return say
}

// A caller asking for every window of a server reads each one's chat, the panes
// it owns itself left out, and learns of a store it cannot read.
func TestOpenCodeWindowsNamesTheChatOfEach(t *testing.T) {
	above := ""
	socket := newNativeSocket(t, func(request nativeRequest) (any, string) {
		return nativePaneRead(request, above+openCodeTestScreen("")), ""
	})
	seedOpenCodeChats(t)
	read := func(skip bool) string {
		t.Helper()
		values, err := paths.Resolve()
		if err != nil {
			t.Fatal(err)
		}
		windows, err := OpenCodeWindows(context.Background(), values, socket.path, func(string) bool { return skip })
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, window := range windows {
			row := window.Pane.Pane + "=" + window.Session.ID + "?" + strings.Join(window.Could, ",")
			if window.Home {
				row += " home"
			}
			got = append(got, row)
		}
		return strings.Join(got, " ")
	}
	for _, tc := range []struct {
		title, above string
		skip         bool
		want         string
	}{
		{title: "", want: ""},
		{title: "OC | LABBER", want: "w1:p2=ses_labber?"},
		{title: "OC | LABBER", skip: true, want: ""},
		{title: "OC | Read the shelves", want: "w1:p2=ses_labber?"},
		{title: "OC | a chat of no store", want: "w1:p2=?"},
		{title: "OC | TWIN", want: "w1:p2=?ses_twin_a,ses_twin_b"},
		{title: "OC | TWIN", above: "\n  ┃  count the pages of volume b\n\n", want: "w1:p2=ses_twin_b?"},
		{title: "OpenCode", want: "w1:p2=? home"},
		{title: "OpenCode", above: "\n  ┃  hello\n\n", want: "w1:p2=?ses_new_a,ses_new_b,ses_silent"},
	} {
		socket.show(tc.title)
		above = tc.above
		if got := read(tc.skip); got != tc.want {
			t.Errorf("window %q above %q = %q, want %q", tc.title, tc.above, got, tc.want)
		}
	}

	socket.show("OC | LABBER")
	values, err := paths.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	broken := t.TempDir()
	values.Roots = map[pfmengine.ID][]string{pfmengine.OpenCode: {broken}}
	db, err := sqlitedb.OpenStore(context.Background(), index.OpenCodeStorePath(broken))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE session(id TEXT)"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	windows, err := OpenCodeWindows(context.Background(), values, socket.path, func(string) bool { return false })
	if err == nil || errors.Is(err, index.ErrNoOpenCodeStore) || len(windows) != 0 {
		t.Errorf("unreadable store: %+v, %v; want its error", windows, err)
	}
}

// A pane Herdr listed without its identity is not proved, and a screen that
// could not be read is its own error, not passed off as such a pane.
func TestOpenCodeProofRefusesWhatItCouldNotRead(t *testing.T) {
	socket := newNativeSocket(t, func(nativeRequest) (any, string) { return nil, "pane_read_failed" })
	seedOpenCodeChats(t)
	socket.show("OC | TWIN")
	target := Target{
		Backend: "herdr", SocketPath: socket.path, Pane: "w1:p2", SeatID: "seat",
		Engine: string(pfmengine.OpenCode), ID: "ses_twin_a",
	}

	socket.unidentified = "w1:p2"
	_, err := proveOpenCodeSession(context.Background(), target)
	want := `prove OpenCode window w1:p2: tab panes: incomplete PaneInfo for "w1:p2"`
	if err == nil || err.Error() != want {
		t.Errorf("unidentified pane: %v, want %s", err, want)
	}

	socket.unidentified = "w1:p9"
	_, err = proveOpenCodeSession(context.Background(), target)
	var incomplete *herdr.IncompleteTabPanesError
	if err == nil || errors.As(err, &incomplete) {
		t.Errorf("unreadable screen beside an unidentified pane: %v, want the screen's own error", err)
	}
}
