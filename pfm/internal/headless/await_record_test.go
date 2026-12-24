package headless

import (
	"context"
	"fmt"
	"os"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
)

// An OpenCode chat is awaited on its store: the seat's provisional id holds no
// session until OpenCode binds its own, a step that called a tool is no answer,
// and a message still being written is not read.
func TestAwaitReadsAnOpenCodeAnswerFromItsStore(t *testing.T) {
	root, write := openCodeFixture(t)
	write(openCodeSchema +
		`INSERT INTO session VALUES('ses_other','p',NULL,'','/work',1,1,NULL),('ses_new','p',NULL,'','/work',1,1,NULL);` +
		`INSERT INTO message VALUES('o1','ses_other',1,1,'{"role":"user"}'),` +
		`('o2','ses_other',2,2,'{"role":"assistant","finish":"stop"}');` +
		`INSERT INTO part VALUES('q1','o1','ses_other',1,1,'{"type":"text","text":"theirs"}'),` +
		`('q2','o2','ses_other',2,2,'{"type":"text","text":"not yours"}');`)()
	chat := Chat{Name: "fresh", ID: "6fafd8a7-provisional", Engine: pfmengine.OpenCode, Live: true}
	options := fastOptions()
	options.OpenCodeRoots = []string{t.TempDir(), root}
	run := startAwait(func(context.Context) (Chat, bool, error) { return chat, true, nil }, options)
	settled := int(2 * options.Settle / options.Poll)
	run.quiet(t, settled)
	run.step(t, func() { chat.ID = "ses_new" })
	run.step(t, write(`INSERT INTO message VALUES('m1','ses_new',1,1,'{"role":"user"}');`+
		`INSERT INTO part VALUES('p1','m1','ses_new',1,1,'{"type":"text","text":"ping"}');`))
	run.step(t, write(`INSERT INTO message VALUES('m2','ses_new',2,2,'{"role":"assistant","finish":"tool-calls"}');`+
		`INSERT INTO part VALUES('p2','m2','ses_new',2,2,'{"type":"tool","tool":"bash","state":{"input":{"command":"true"}}}'),`+
		`('p3','m2','ses_new',2,2,'{"type":"text","text":"running it"}');`))
	run.quiet(t, settled)
	run.step(t, write(`INSERT INTO message VALUES('m3','ses_new',3,3,'{"role":"assistant"}');`+
		`INSERT INTO part VALUES('p4','m3','ses_new',3,3,'{"type":"text","text":"po"}');`))
	run.quiet(t, settled)
	run.step(t, write(`UPDATE part SET data='{"type":"text","text":"pong"}' WHERE id='p4';`+
		`UPDATE message SET data='{"role":"assistant","finish":"stop"}' WHERE id='m3';`))
	turn, err := run.result(t)
	if err != nil || turn.Answer != "running it\n\npong" || !turn.Delivered || turn.Tools != 1 ||
		turn.State != StateIdle ||
		turn.Superseded {
		t.Fatalf("Await() = %+v, %v; want the session's own answer after one tool call", turn, err)
	}
}

const openCodeSchema = `CREATE TABLE session(id TEXT,project_id TEXT,parent_id TEXT,title TEXT,directory TEXT,` +
	`time_created INT,time_updated INT,time_archived INT);` +
	`CREATE TABLE message(id,session_id,time_created INT,time_updated INT,data TEXT);` +
	`CREATE TABLE part(id,message_id,session_id,time_created INT,time_updated INT,data TEXT);`

// openCodeFixture is an OpenCode root and the writer of its store, each call of write a later step.
func openCodeFixture(t *testing.T) (root string, write func(string) func()) {
	t.Helper()
	root = t.TempDir()
	store, err := sqlitedb.OpenStore(context.Background(), index.OpenCodeStorePath(root))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return root, func(statements string) func() {
		return func() {
			if _, err := store.Exec(statements); err != nil {
				t.Error(err)
			}
		}
	}
}

// openCodeMessage writes one message of a session and its text, at the given place in it.
func openCodeMessage(session string, at int, data, text string) string {
	id := fmt.Sprintf("%s-%d", session, at)
	return fmt.Sprintf(`INSERT INTO message VALUES('%s','%s',%d,%d,'%s');`+
		`INSERT INTO part VALUES('p%s','%s','%s',%d,%d,'{"type":"text","text":"%s"}');`,
		id, session, at, at, data, id, id, session, at, at, text)
}

const (
	openCodeAsked    = `{"role":"user"}`
	openCodeAnswered = `{"role":"assistant","finish":"stop"}`
)

// A question to an OpenCode chat is answered by what its session holds after it: the frontier counts the
// messages already there, and nothing written before the question is its answer.
func TestAwaitReturnsAnOpenCodeAnswerToTheQuestionJustAsked(t *testing.T) {
	history := openCodeMessage("ses_old", 1, openCodeAsked, "old question") +
		openCodeMessage("ses_old", 2, openCodeAnswered, "old answer")
	for _, tc := range []struct {
		name, history, answeredIn string
		offset                    int64
		undone                    string // run after the frontier, as /undo removes messages
		tool                      bool   // the turn already running writes a tool step
	}{
		{"a finished history", history, "ses_old", 2, "", false},
		{
			"a history the chat then undid", history, "ses_old", 2,
			`DELETE FROM message WHERE session_id='ses_old';`, false,
		},
		{"a turn still running when asked uses a tool", history, "ses_old", 2, "", true},
		{
			"a history an interrupted answer ends",
			history + openCodeMessage("ses_old", 3, `{"role":"assistant"}`, "cut"), "ses_old", 3, "", false,
		},
		{"a session the chat left for a new one", history, "ses_new", 2, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, write := openCodeFixture(t)
			write(openCodeSchema + `INSERT INTO session VALUES('ses_old','p',NULL,'','/work',1,1,NULL),` +
				`('ses_new','p',NULL,'','/work',1,1,NULL);` + tc.history)()
			chat := Chat{Name: "asked", ID: "ses_old", Engine: pfmengine.OpenCode, Live: true}
			options := askStart(t, chat, []string{root})
			if options.Offset != tc.offset {
				t.Fatalf("Frontier().Offset = %d, want %d", options.Offset, tc.offset)
			}
			chat.ID = tc.answeredIn
			if tc.undone != "" {
				write(tc.undone)()
			}
			run := startAwait(func(context.Context) (Chat, bool, error) { return chat, true, nil }, options)
			settled := int(2 * options.Settle / options.Poll)
			run.quiet(t, settled)
			if tc.answeredIn == "ses_old" {
				// The turn already running ends before the question is recorded.
				run.step(t, write(openCodeMessage(tc.answeredIn, 4, openCodeAnswered, "late old answer")))
				run.quiet(t, settled)
			}
			if tc.tool {
				run.step(t, write(`INSERT INTO message VALUES('t1','ses_old',4,4,`+
					`'{"role":"assistant","finish":"tool-calls"}');INSERT INTO part VALUES('pt1','t1','ses_old',4,4,`+
					`'{"type":"tool","tool":"bash","state":{"input":{}}}');`))
				run.quiet(t, settled)
			}
			run.step(t, write(openCodeMessage(tc.answeredIn, 5, openCodeAsked, "new question")))
			run.step(t, write(openCodeMessage(tc.answeredIn, 6, openCodeAnswered, "new answer")))
			turn, err := run.result(t)
			if err != nil || turn.Answer != "new answer" || !turn.Delivered || turn.Superseded ||
				turn.State != StateIdle || turn.Tools != 0 {
				t.Fatalf("Await() = %+v, %v; want only the new answer", turn, err)
			}
		})
	}
}

func askStart(t *testing.T, chat Chat, roots []string) AwaitOptions {
	t.Helper()
	start, err := Frontier(context.Background(), chat, roots)
	if err != nil {
		t.Fatal(err)
	}
	options := fastOptions()
	options.Offset, options.OffsetMessages, options.OpenCodeRoots = start.Offset, start.OffsetMessages, start.OpenCodeRoots
	return options
}

// A frontier that finds no session starts at zero; one that could not look is an error.
func TestFrontierTellsAnUnstartedOpenCodeSessionFromAnUnreadableStore(t *testing.T) {
	chat := Chat{Name: "fresh", ID: "provisional", Engine: pfmengine.OpenCode}
	empty, write := openCodeFixture(t)
	write(openCodeSchema)()
	broken := t.TempDir()
	if err := os.WriteFile(index.OpenCodeStorePath(broken), []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		roots   []string
		refused bool
	}{
		{"no root", nil, false},
		{"a root OpenCode never ran in", []string{t.TempDir()}, false},
		{"a store without the session", []string{empty}, false},
		{"a store that cannot be read", []string{broken}, true},
	} {
		options, err := Frontier(context.Background(), chat, tc.roots)
		if (err != nil) != tc.refused || options.Offset != 0 {
			t.Errorf("%s: Frontier() = %d, %v; want offset 0, refused %t", tc.name, options.Offset, err, tc.refused)
		}
	}
}

// A message the wait has not read and cannot decode ends it with an error, never with silence.
func TestAwaitRefusesAnOpenCodeRowItCannotRead(t *testing.T) {
	for _, tc := range []struct{ name, rows, want string }{
		{
			"a message", openCodeMessage("ses_old", 1, `[]`, "x"),
			"await: OpenCode message ses_old-1: decode opencode message: " +
				"json: cannot unmarshal array into Go value of type index.OpenCodeMessage",
		},
		{
			"a part", `INSERT INTO message VALUES('m1','ses_old',1,1,'{"role":"user"}');` +
				`INSERT INTO part VALUES('p1','m1','ses_old',1,1,'[]');`,
			"await: OpenCode part p1: json: cannot unmarshal array into Go value of type headless.openCodePart",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, write := openCodeFixture(t)
			write(openCodeSchema + `INSERT INTO session VALUES('ses_old','p',NULL,'','/work',1,1,NULL);` + tc.rows)()
			chat := Chat{Name: "asked", ID: "ses_old", Engine: pfmengine.OpenCode, Live: true}
			options := fastOptions()
			options.OpenCodeRoots = []string{root}
			run := startAwait(func(context.Context) (Chat, bool, error) { return chat, true, nil }, options)
			if _, err := run.result(t); err == nil || err.Error() != tc.want {
				t.Fatalf("Await() error = %v, want %q", err, tc.want)
			}
		})
	}
}
