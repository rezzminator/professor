package gather

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDetectOMPNamesTheSessionByItsStrongestEvidence(t *testing.T) {
	bare := []string{"omp"}
	for _, test := range []struct {
		name string
		argv []string
		held func(root string) []string
		note func(t *testing.T, root string)
		want string
	}{
		{
			name: "the chat file it holds, not its sub-agent's",
			argv: []string{"omp", "--session-id", ompTwo},
			held: func(root string) []string {
				one := ompFile(root, "-orchard", ompOne)
				return []string{filepath.Join(strings.TrimSuffix(one, ".jsonl"), "Sub.jsonl"), one}
			},
			note: func(t *testing.T, root string) {
				noteOMPTerminal(t, root, ompFile(root, "-orchard", ompTwo), time.Second)
			},
			want: ompOne,
		},
		{
			name: "the terminal's note over the arguments /new left behind",
			argv: []string{"omp", "--session-id", ompTwo},
			note: func(t *testing.T, root string) {
				noteOMPTerminal(t, root, ompFile(root, "-orchard", ompOne), time.Second)
			},
			want: ompOne,
		},
		{
			name: "an earlier omp's note is not believed",
			argv: bare,
			note: func(t *testing.T, root string) {
				noteOMPTerminal(t, root, ompFile(root, "-orchard", ompOne), -time.Hour)
			},
		},
		{
			name: "a note that names a sub-agent is none",
			argv: bare,
			note: func(t *testing.T, root string) {
				noteOMPTerminal(t, root, filepath.Join(strings.TrimSuffix(ompFile(root, "-orchard", ompOne), ".jsonl"), "Sub.jsonl"), time.Second)
			},
		},
		{
			name: "two chat files held name neither",
			argv: bare,
			held: func(root string) []string {
				return []string{ompFile(root, "-orchard", ompOne), ompFile(root, "-orchard", ompTwo)}
			},
		},
		{name: "a launch id not indexed yet", argv: []string{"omp", "--session-id=" + ompTwo, "hello"}, want: ompTwo},
		{name: "a resume by the start of one id", argv: []string{"omp", "--resume", ompOne[:len(ompOne)-1]}, want: ompOne},
		{name: "a resume by file", argv: []string{"omp", "-r", "/x/2026-05-04T03-02-01-000Z_" + ompTwo + ".jsonl"}, want: ompTwo},
		{name: "a fork names its source", argv: []string{"omp", "--fork", ompOne}},
		{name: "a fork under an id of its own", argv: []string{"omp", "--fork", ompOne, "--session-id", ompTwo}, want: ompTwo},
		{name: "a prompt that reads like a flag", argv: []string{"omp", "--", "--session-id", ompTwo}},
		{name: "nothing", argv: bare},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			var held []string
			if test.held != nil {
				held = test.held(root)
			}
			if test.note != nil {
				test.note(t, root)
			}
			sessions := []OMPSession{{ID: ompOne, Path: ompFile(root, "-orchard", ompOne)}}
			seats, warnings, err := DetectOMP(
				ompTable(test.argv, held...),
				[]string{root},
				[]ProbePane{ompPane()},
				sessions,
			)
			must(t, err)
			want := LiveOMP{
				Socket:      ompSocket,
				SessionName: "s",
				PaneID:      "%0",
				PID:         101,
				PanePID:     100,
				CWD:         "/work/orchard",
				SessionID:   test.want,
			}
			if len(seats) != 1 || seats[0] != want || len(warnings) != 0 {
				t.Fatalf("seats = %+v, warnings %q; want %+v", seats, warnings, want)
			}
		})
	}
}
