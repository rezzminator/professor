package costledger

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// TestFollowerAnswersWhatOneReadWould walks a session's ledger through what
// can happen to it between two reads: the follower's rows are ForSession's, it
// says when they may have changed, and it reads from the top only a file it
// cannot resume.
func TestFollowerAnswersWhatOneReadWould(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, sessionA+".jsonl")
	put := func(r Row) {
		t.Helper()
		if err := Append(dir, r); err != nil {
			t.Fatal(err)
		}
	}
	half := func(join string, cost *int64) Row {
		r := row("", join, cost)
		if r.AgentID = UnknownAgent; join == JoinSpan {
			r.AgentID = "a1"
		}
		return r
	}
	write := func(flags int, body string) {
		t.Helper()
		file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|flags, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.WriteString(body); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	line, err := json.Marshal(row("req_4", JoinLog, micros(4)))
	if err != nil {
		t.Fatal(err)
	}
	var follower Follower
	// No answer changes after it was returned: each is held as it read.
	type answer struct {
		step string
		rows []Row
		read string
	}
	var answers []answer
	read := func(rows []Row) string {
		t.Helper()
		encoded, err := json.Marshal(rows)
		if err != nil {
			t.Fatal(err)
		}
		return string(encoded)
	}
	for _, step := range []struct {
		name    string
		change  func()
		rows    string // each row's request id or agent, and join
		faults  int
		changed bool
		whole   int
	}{
		{"no ledger yet", func() {}, "", 0, true, 0},
		{"still none", func() {}, "", 0, false, 0},
		{"first row", func() { put(row("req_1", JoinSpan, nil)) }, "req_1:span", 0, true, 1},
		{"nothing new", func() {}, "req_1:span", 0, false, 0},
		{"a better join of it", func() { put(row("req_1", JoinLogSpan, micros(1))) }, "req_1:log+span", 0, true, 0},
		{"a call's log half", func() { put(half(JoinLog, micros(9))) }, "req_1:log+span ?:log", 0, true, 1},
		{"its span half", func() { put(half(JoinSpan, nil)) }, "req_1:log+span a1:log+span", 0, true, 0},
		{"a row cut mid-write", func() { write(os.O_APPEND, string(line[:40])) }, "req_1:log+span a1:log+span", 1, true, 0},
		{
			"the cut row completed", func() { write(os.O_APPEND, string(line[40:])+"\n") },
			"req_1:log+span req_4:log a1:log+span", 0, true, 0,
		},
		{
			"a better join cut before its newline",
			func() { write(os.O_APPEND, strings.Replace(string(line), `"join":"log"`, `"join":"log+span"`, 1)) },
			"req_1:log+span req_4:log+span a1:log+span", 0, true, 0,
		},
		{
			"its newline", func() { write(os.O_APPEND, "\n") },
			"req_1:log+span req_4:log+span a1:log+span", 0, true, 0,
		},
		{
			"the first call joined again", func() { put(row("req_1", JoinLogSpan, micros(2))) },
			"req_1:log+span req_4:log+span a1:log+span", 0, true, 0,
		},
		{"the file rewritten shorter", func() { write(os.O_TRUNC, string(line)+"\n") }, "req_4:log a1:log+span", 0, true, 1},
	} {
		step.change()
		whole := 0
		restore := transcript.ObserveWholeReads(func(string) { whole++ })
		ledger, changed, err := follower.ForSession(dir, sessionA)
		restore()
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		for _, earlier := range answers {
			if now := read(earlier.rows); now != earlier.read {
				t.Fatalf("%s: changed the answer of %q:\n%s\nwas\n%s", step.name, earlier.step, now, earlier.read)
			}
		}
		answers = append(answers, answer{step.name, ledger.Rows, read(ledger.Rows)})
		var rows []string
		for _, r := range ledger.Rows {
			name := r.RequestID
			if name == "" {
				name = r.AgentID
			}
			rows = append(rows, name+":"+r.Join)
		}
		if got := strings.Join(
			rows,
			" ",
		); got != step.rows || ledger.Faults != step.faults ||
			changed != step.changed ||
			whole != step.whole {
			t.Fatalf("%s: rows %q faults %d changed %v read from the top %d; want %q %d %v %d",
				step.name, got, ledger.Faults, changed, whole, step.rows, step.faults, step.changed, step.whole)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(ObservationsDir(dir)); err != nil {
		t.Fatal(err)
	}
	if ledger, changed, err := follower.ForSession(dir, sessionA); err != nil || !changed || ledger.Present {
		t.Fatalf("ledger gone: %+v changed %v, %v; want none present and a change", ledger, changed, err)
	}
}
