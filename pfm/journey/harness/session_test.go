package harness

import (
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"

	"github.com/rezzminator/professor/pfm/internal/testwait"
)

func TestTheScreenShowsOnlyWholeSynchronizedUpdates(t *testing.T) {
	const open, end = "\x1b[?2026h", "\x1b[?2026l"
	type step struct {
		read string // one read of the PTY; none on a resize
		cols int    // a resize to this many columns
		want string // the screen after it
	}
	for _, row := range []struct {
		name  string
		steps []step
	}{
		{"output outside an update shows at once", []step{
			{read: "one", want: "one"},
			{read: " two", want: "one two"},
		}},
		{"an update shows once it has ended", []step{
			{read: open + "half", want: ""},
			{read: " whole" + end, want: "half whole"},
		}},
		{"what was drawn before an update stays while it is open", []step{
			{read: "before " + open + "half", want: "before"},
			{read: end, want: "before half"},
		}},
		{"an update's opening and ending sequences cut by a read", []step{
			{read: "a\x1b[?20", want: "a"},
			{read: "26hb", want: "a"},
			{read: "c\x1b[?20", want: "a"},
			{read: "26l", want: "abc"},
		}},
		{"an update opened again inside itself", []step{
			{read: open + "a", want: ""},
			{read: open + "b", want: ""},
			{read: end, want: "ab"},
		}},
		{"an ended update and the next, still open, in one read", []step{
			{read: open + "a" + end + open + "b", want: "a"},
			{read: end, want: "ab"},
		}},
		{"a resize shows the screen it leaves", []step{
			{read: "abcdef", want: "abcdef"},
			{cols: 3, want: "abc"},
		}},
		{"a resize inside an update waits for its end", []step{
			{read: "abcdef" + open, want: "abcdef"},
			{cols: 3, want: "abcdef"},
			{read: end, want: "abc"},
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			s := &session{emu: vt.NewSafeEmulator(Cols, Rows)}
			s.followUpdates()
			for i, step := range row.steps {
				if step.cols > 0 {
					s.resize(step.cols, Rows)
				} else {
					s.draw([]byte(step.read))
				}
				if got := s.screen(); got != step.want {
					t.Fatalf("after step %d (%+v) the screen is %q, want %q", i+1, step, got, step.want)
				}
			}
		})
	}
}

// TestTheTerminalSaysItKeepsSynchronizedUpdates pins the answer a program gets when it asks whether the
// terminal knows synchronized updates (DECRQM 2026): known and off, so it brackets its frames (Bubble Tea
// brackets none otherwise, and the picker's frames reached the screen half drawn), which followUpdates
// then shows whole.
func TestTheTerminalSaysItKeepsSynchronizedUpdates(t *testing.T) {
	s := &session{emu: vt.NewSafeEmulator(Cols, Rows)}
	s.followUpdates()
	replies := make(chan string, 1)
	go func() {
		buf := make([]byte, 64)
		n, _ := s.emu.Read(buf)
		replies <- string(buf[:n])
	}()
	s.draw([]byte(ansi.RequestModeSynchronizedOutput))
	got, ok := testwait.Receive(t, "the terminal's answer to DECRQM 2026", replies)
	if !ok {
		return
	}
	if want := "\x1b[?2026;2$y"; got != want {
		t.Fatalf("the answer to DECRQM 2026 is %q, want %q (mode known, reset)", got, want)
	}
}
