package harness

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
	"github.com/creack/pty"
	"golang.org/x/sys/unix"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// session is one open terminal: the PTY's controller end, the login shell leading its session, and
// the screen emulator both pumps run through.
type session struct {
	name   string
	master *os.File
	cmd    *exec.Cmd
	emu    *vt.SafeEmulator
	done   chan struct{} // closed once the shell has exited and been reaped

	// drawing is held by whatever changes the emulator's screen (draw, resize) while it changes it and
	// shows it; updating, under it, is set while a synchronized update is open.
	drawing  sync.Mutex
	updating bool

	mu    sync.Mutex
	raw   []byte
	shown string // the emulator's screen as show last took it: every read of the screen
}

// openSession starts shell as the leader of a new session on a fresh PTY, with env as its whole
// environment plus TERM, in env's HOME. creack/pty needs an *exec.Cmd and a session leader with a
// controlling terminal, which deps.RealRunner.Start cannot express (arch exception C22).
func openSession(name string, shell, env []string) (*session, error) {
	if len(shell) == 0 {
		return nil, errors.New("no login shell: Hooks.Shell is empty")
	}
	cmd := exec.Command(shell[0], shell[1:]...)
	cmd.Env = append(append([]string(nil), env...), "TERM=xterm-256color")
	for _, entry := range env {
		if home, ok := strings.CutPrefix(entry, "HOME="); ok {
			cmd.Dir = home
		}
	}
	master, err := pty.StartWithAttrs(
		cmd, &pty.Winsize{Rows: Rows, Cols: Cols}, &syscall.SysProcAttr{Setsid: true, Setctty: true},
	)
	if err != nil {
		return nil, fmt.Errorf("start %q on a pty: %w", shell, err)
	}
	if master, err = pollable(master); err != nil {
		return nil, errors.Join(err, cmd.Process.Kill(), cmd.Wait())
	}
	s := &session{name: name, master: master, cmd: cmd, emu: vt.NewSafeEmulator(Cols, Rows)}
	s.followUpdates()
	s.done = make(chan struct{})
	go s.pumpOut()
	go func() { _, _ = io.Copy(master, s.emu) }() // the emulator's replies: device attributes, cursor reports
	go func() {
		_ = cmd.Wait() // the shell's exit status is not evidence; its screen is
		close(s.done)
	}()
	return s, nil
}

// pollable reopens the PTY's controller end in non-blocking mode, so Go's poller owns it: a Close then
// wakes the blocked reader and releases the descriptor, which is the hang-up. creack/pty hands back a
// blocking file, whose Close waits behind a Read that never returns while the shell holds the terminal.
func pollable(master *os.File) (*os.File, error) {
	// The copy is close-on-exec, as the original was: a plain dup would hand the controller end to
	// every child started later, so a Close would hang nothing up and, on macOS, the shell would stay
	// stuck exiting behind output nobody reads.
	fd, err := unix.FcntlInt(master.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if closeErr := master.Close(); err != nil || closeErr != nil {
		return nil, fmt.Errorf("reopen the pty: %w", errors.Join(err, closeErr))
	}
	if err := syscall.SetNonblock(fd, true); err != nil {
		return nil, errors.Join(fmt.Errorf("reopen the pty: %w", err), syscall.Close(fd))
	}
	return os.NewFile(uintptr(fd), "/dev/ptmx"), nil
}

// pumpOut feeds the PTY's output to the emulator and keeps its tail.
func (s *session) pumpOut() {
	buf := make([]byte, 32<<10)
	for {
		n, err := s.master.Read(buf)
		if n > 0 {
			s.mu.Lock()
			s.raw = append(s.raw, buf[:n]...)
			if over := len(s.raw) - rawKeep; over > 0 {
				s.raw = append([]byte(nil), s.raw[over:]...)
			}
			s.mu.Unlock()
			s.draw(buf[:n])
		}
		if err != nil {
			// EIO once the last process holding the terminal end has gone, or the master closed: an
			// update nothing is left to end is the terminal's last screen.
			s.drawing.Lock()
			s.updating = false
			s.show()
			s.drawing.Unlock()
			return
		}
	}
}

// followUpdates has the emulator tell the session when a synchronized update (CSI ? 2026 h, ended by
// CSI ? 2026 l) opens and ends. A program brackets one redraw of its screen in one, Herdr every frame,
// and the PTY hands a frame over in several reads (1 KB each on macOS): the screen stays as it was when
// the update opened until it has ended, so a read never lands on a frame half drawn, the row a key is
// then pressed on still an older one.
// The emulator starts with the mode known and reset, so a program that asks first (DECRQM 2026, as Bubble
// Tea and so the picker do) hears that the terminal keeps updates and brackets its frames: the emulator
// knows no mode 2026 of its own, and to a "not recognized" Bubble Tea brackets none.
// shortcut: an update its writer never ends holds the screen until the terminal closes, where a real
// terminal gives up after a pause; end it on the wait door once a step meets one (Raw holds its bytes).
func (s *session) followUpdates() {
	_, _ = s.emu.WriteString(ansi.ResetModeSynchronizedOutput) // before the callbacks: nothing to show yet
	follow := func(open bool) func(ansi.Mode) {
		return func(mode ansi.Mode) {
			if mode != ansi.ModeSynchronizedOutput {
				return
			}
			if open {
				s.show() // what was drawn before it opened; nothing, when one is open already
			}
			s.updating = open
		}
	}
	s.emu.SetCallbacks(vt.Callbacks{EnableMode: follow(true), DisableMode: follow(false)})
}

// draw feeds the emulator out, one read of the PTY, and shows the screen that leaves.
func (s *session) draw(out []byte) {
	s.drawing.Lock()
	defer s.drawing.Unlock()
	_, _ = s.emu.Write(out)
	s.show()
}

// resize gives the emulator its new size and shows the screen that leaves.
func (s *session) resize(cols, rows int) {
	s.drawing.Lock()
	defer s.drawing.Unlock()
	s.emu.Resize(cols, rows)
	s.show()
}

// show makes the emulator's screen the one every read gets, unless a synchronized update is open; its
// caller holds drawing, the emulator's own callbacks through the write that runs them. String is the
// one read the emulator leaves outside its own lock, which that write holds.
func (s *session) show() {
	if s.updating {
		return
	}
	text := s.emu.String()
	s.mu.Lock()
	s.shown = text
	s.mu.Unlock()
}

// close hangs the PTY up and waits on the wait door for the session to end; a session still running
// once the door gives up at its hung-only limit under c's deadline (a foreground job ignoring the
// hang-up) has its process group killed, then is awaited again under the runner's own deadline. No
// pause decides the kill: a slow shell on a loaded machine is waited for, never killed for its pace.
func (s *session) close(c *Ctx) error {
	hangup := s.master.Close()
	if s.ended(c, c.deadline) {
		return errors.Join(hangup, s.emu.Close())
	}
	err := syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
	if err != nil && !deps.GroupGone(s.cmd.Process.Pid, err) {
		return fmt.Errorf("kill the session of %s: %w", s.name, err)
	}
	if !s.ended(c, c.t.Deadline) {
		return fmt.Errorf(
			"terminal %s: its shell (pid %d) outlived SIGKILL past the hung-only limit",
			s.name,
			s.cmd.Process.Pid,
		)
	}
	return errors.Join(hangup, s.emu.Close())
}

// ended reports whether the session's shell exited and was reaped before the wait door gave up under deadline.
func (s *session) ended(c *Ctx, deadline func() (time.Time, bool)) bool {
	return c.door(deadline, func(t testing.TB) {
		testwait.Receive(t, "terminal "+s.name+"'s shell to exit", s.done)
	})
}

func (s *session) screen() string {
	s.mu.Lock()
	shown := s.shown
	s.mu.Unlock()
	lines := strings.Split(shown, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}
