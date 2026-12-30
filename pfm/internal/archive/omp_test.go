package archive

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
)

// ompProc is one omp process holding open open for writing, its argv naming another session.
type ompProc struct {
	emptyProc
	open string
}

func (ompProc) PIDs() ([]int, error) { return []int{7}, nil }
func (ompProc) Cmdline(int) ([]string, error) {
	return []string{"omp", "--session-id", "019f0000-0000-7000-8000-0000000000ff"}, nil
}

func (proc ompProc) FDLinks(int) ([]gather.FDLink, error) {
	return []gather.FDLink{{Target: proc.open}}, nil
}

// A killed omp chat moves to the archive and back; one a running omp still writes, though its argv names the chat
// it was started with, stays.
func TestArchiveMovesAnOMPChat(t *testing.T) {
	const id = "019f0000-0000-7000-8000-00000000000a"
	for _, live := range []bool{false, true} {
		values := archiveJail(t)
		root := filepath.Join(values.Home, ".omp", "agent")
		values.Roots[pfmengine.OMP] = []string{root}
		name := filepath.Join("-fixture", "2030-01-02T03-04-05-006Z_"+id+".jsonl")
		source, target := filepath.Join(root, "sessions", name), filepath.Join(values.ArchiveDir, "omp", name)
		if err := os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(source, []byte(`{"type":"session","id":"`+id+`"}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		dependencies := Dependencies{
			Paths: values, Proc: emptyProc{}, Kills: &fakeKills{rows: []KilledChat{{ID: id, Engine: pfmengine.OMP}}},
		}
		if live {
			dependencies.Proc = ompProc{open: source}
		}
		runner, err := New(dependencies)
		if err != nil {
			t.Fatal(err)
		}
		report, err := runner.Run(t.Context(), Options{Apply: true})
		if err != nil {
			t.Fatal(err)
		}
		if live {
			if len(report.Live) != 1 || len(report.Moves) != 0 {
				t.Errorf("a chat an omp process writes was decided %+v", report)
			}
			continue
		}
		if len(report.Moves) != 1 || !report.Moves[0].Applied || report.Moves[0].Target != target {
			t.Fatalf("archive of an omp chat = %+v, want it at %s", report, target)
		}
		if _, err := Restore(values.ArchiveDir, id); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(source); err != nil {
			t.Errorf("the restored chat is not where it was: %v", err)
		}
	}
}

// screenProc is one omp process on its screen, from the readings after the first quiet ones on.
type screenProc struct {
	emptyProc
	argv  []string
	links []gather.FDLink
	fdErr error
	quiet int
}

const screenBirth = 1_800_000_000

func (proc *screenProc) PIDs() ([]int, error) {
	if proc.quiet > 0 {
		proc.quiet--
		return nil, nil
	}
	return []int{7}, nil
}
func (proc *screenProc) Cmdline(int) ([]string, error)        { return proc.argv, nil }
func (proc *screenProc) FDLinks(int) ([]gather.FDLink, error) { return proc.links, proc.fdErr }
func (proc *screenProc) Birth(int) (int64, error)             { return screenBirth, nil }

// An idle omp screen holds no file and its arguments name no chat, or an older one: omp's note for its terminal
// does. Where nothing does, or its files cannot be read, every omp kill stays, and only those.
func TestArchiveKeepsTheChatOfAnIdleOMPScreen(t *testing.T) {
	const id, other = "019f0000-0000-7000-8000-00000000000a", "33333333-3333-4333-8333-333333333333"
	terminal := []gather.FDLink{{FD: 0, Target: "/dev/ttys009"}}
	const unknown = "it may be the chat of a running omp: omp process 7: "
	const unnamed = unknown + "neither an open file nor its terminal's note names the chat on its screen"
	for _, test := range []struct {
		name  string
		proc  screenProc
		noted time.Duration // the note's age after the omp began, 0 for none
		live  bool
		cause string // why the omp kill is unresolved, "" when it is not
	}{
		{name: "continued", proc: screenProc{argv: []string{"omp", "-c"}, links: terminal}, noted: time.Second, live: true},
		{name: "no note", proc: screenProc{argv: []string{"omp", "-c"}, links: terminal}, cause: unnamed},
		{
			name: "an earlier omp's note", noted: -time.Hour, cause: unnamed,
			proc: screenProc{argv: []string{"omp", "--session-id", "019f0000-0000-7000-8000-0000000000ff"}, links: terminal},
		},
		{name: "no terminal", proc: screenProc{argv: []string{"omp"}}, noted: time.Second, cause: unnamed},
		{
			name: "files unread", proc: screenProc{argv: []string{"omp"}, fdErr: errors.New("denied")},
			cause: unknown + "its open files could not be read: denied",
		},
		{name: "ended meanwhile", proc: screenProc{argv: []string{"omp"}, fdErr: fs.ErrNotExist}},
		{name: "no chat on screen", proc: screenProc{argv: []string{"omp", "config"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			values := archiveJail(t)
			root := filepath.Join(values.Home, ".omp", "agent")
			values.Roots[pfmengine.OMP] = []string{root}
			source := filepath.Join(root, "sessions", "-fixture", "2030-01-02T03-04-05-006Z_"+id+".jsonl")
			writeFile(t, source, `{"type":"session","id":"`+id+`"}`+"\n")
			writeFile(t, filepath.Join(values.Roots[pfmengine.Claude][0], "-p", other+".jsonl"), "{}\n")
			if test.noted != 0 {
				note, at := filepath.Join(
					root,
					"terminal-sessions",
					"ttys009",
				), time.Unix(screenBirth, 0).
					Add(test.noted)
				writeFile(t, note, "/fixture\n"+source+"\n")
				if err := os.Chtimes(note, at, at); err != nil {
					t.Fatal(err)
				}
			}
			kills := &fakeKills{
				rows: []KilledChat{{ID: id, Engine: pfmengine.OMP}, {ID: other, Engine: pfmengine.Claude}},
			}
			runner, err := New(Dependencies{Paths: values, Proc: &test.proc, Kills: kills})
			if err != nil {
				t.Fatal(err)
			}
			report, err := runner.Run(t.Context(), Options{Apply: true})
			if err != nil {
				t.Fatal(err)
			}
			moved := []string{}
			for index := range report.Moves {
				if report.Moves[index].Applied {
					moved = append(moved, report.Moves[index].ID)
				}
			}
			want := []string{other}
			if !test.live && test.cause == "" {
				want = []string{id, other}
			}
			if !slices.Equal(moved, want) || (len(report.Live) == 1) != test.live ||
				report.UnresolvedErrors[id] != test.cause || slices.Contains(kills.unkilled, id) != (test.cause == "") {
				t.Errorf("moved %q, live %q, unresolved %q, retired %q; want moved %q, live %v, unresolved %q",
					moved, report.Live, report.UnresolvedErrors, kills.unkilled, want, test.live, test.cause)
			}
		})
	}
}

// An omp nothing ties to its chat that starts while the archive runs takes the move back.
func TestArchiveWithdrawsAnOMPMoveForAnUnknownScreen(t *testing.T) {
	const id = "019f0000-0000-7000-8000-00000000000a"
	values := archiveJail(t)
	root := filepath.Join(values.Home, ".omp", "agent")
	values.Roots[pfmengine.OMP] = []string{root}
	source := filepath.Join(root, "sessions", "-fixture", "2030-01-02T03-04-05-006Z_"+id+".jsonl")
	writeFile(t, source, `{"type":"session","id":"`+id+`"}`+"\n")
	kills := &fakeKills{rows: []KilledChat{{ID: id, Engine: pfmengine.OMP}}}
	runner, err := New(Dependencies{Paths: values, Kills: kills, Proc: &screenProc{argv: []string{"omp"}, quiet: 1}})
	if err != nil {
		t.Fatal(err)
	}
	report, err := runner.Run(t.Context(), Options{Apply: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Moves) != 1 || report.Moves[0].Applied || report.Moves[0].Failed == "" || len(kills.unkilled) != 0 {
		t.Errorf("report %+v, retired %q; want the one move failed and its kill kept", report, kills.unkilled)
	}
	if _, err := os.Stat(source); err != nil {
		t.Errorf("the chat is not where it was: %v", err)
	}
}
