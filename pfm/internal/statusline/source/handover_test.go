package source

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// An ask made while the daemon turns into the installed build waits for that
// build and is answered by it, through the socket the exec leaves open.
func TestAnAskMadeDuringTheHandoverIsAnsweredByTheNextImage(t *testing.T) {
	t.Setenv(paths.EnvStatuslineListener, "as execed")
	fake := clock.NewFake(epoch)
	server, log := testServer(t, fake)
	server.Replaced = func() (bool, error) { return true, nil }
	next, _ := testServer(t, fake)
	next.Socket = server.Socket
	var conversations sync.WaitGroup
	ended := make(chan error, 1)
	exec := func(binary string, argv, env []string) error {
		if binary != "/installed/pfm" || !slices.Equal(argv, os.Args) {
			t.Errorf("exec %s %q, want /installed/pfm %q", binary, argv, os.Args)
		}
		name, value, _ := strings.Cut(env[len(env)-1], "=")
		number, seen, _ := strings.Cut(value, ":")
		if seen != "1:2:3:4" {
			t.Errorf("handed over the stamp %q, want the one the daemon saw", seen)
		}
		left, err := strconv.Atoi(number)
		if err != nil {
			return err
		}
		if flags, err := unix.FcntlInt(uintptr(left), unix.F_GETFD, 0); err != nil || flags&unix.FD_CLOEXEC != 0 {
			t.Errorf("the socket's descriptor flags are %d, %v; want one that outlives the exec", flags, err)
		}
		copied, err := unix.Dup(left) // this process keeps its own, which an exec would have dropped
		if err != nil {
			return err
		}
		next.Inherited, seen, err = InheritedListener(
			&paths.MapEnv{Values: map[string]string{name: strconv.Itoa(copied) + ":" + seen}},
		)
		if err != nil {
			return err
		}
		if seen != "1:2:3:4" {
			t.Errorf("the next image reads the stamp %q, want the one handed over", seen)
		}
		if _, set := os.LookupEnv(name); set {
			t.Errorf("%s is still set for the next image's children", name)
		}
		listener, _, err := next.listen()
		if err != nil || listener != next.Inherited {
			t.Errorf("the next image listens on %v, %v; want the inherited socket", listener, err)
		}
		go func() { ended <- next.accept(listener, &conversations) }()
		return errors.New("exec returned")
	}
	server.Continue = func(listener *net.UnixListener) error {
		waiting, err := net.Dial("unix", server.Socket)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(waiting, `{"source":"git","key":"/repo"}`+"\n"); err != nil {
			return err
		}
		err = Continue(listener, "/installed/pfm", "1:2:3:4", exec)
		answer := make([]byte, len(`{"source":"git"`))
		if _, readErr := io.ReadFull(waiting, answer); readErr != nil || string(answer) != `{"source":"git"` {
			t.Errorf("the waiting ask got %q, %v; want its answer", answer, readErr)
		}
		err = errors.Join(err, waiting.Close(), next.Inherited.Close())
		acceptErr, _ := testwait.Receive(t, "the next image's accept ending", ended)
		conversations.Wait()
		return errors.Join(err, acceptErr)
	}
	code := -1
	testwait.Drive(t, "the server leaving", fake, func() { code = server.Run(context.Background()) })
	next.Daemon.Close()
	const want = "cannot go on, leaving for the next daemon: run /installed/pfm: exec returned\n"
	if code != 75 || !strings.HasSuffix(log.String(), want) {
		t.Fatalf("left with %d, log %q; want 75 and %q", code, log.String(), want)
	}
}

func TestInheritedListenerNamesWhatIsNoSocket(t *testing.T) {
	file, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	copied, err := unix.Dup(int(file.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		value string
		want  error
	}{
		{"", nil},
		{"three", strconv.ErrSyntax},
		{strconv.Itoa(copied), unix.ENOTSOCK},
	} {
		t.Setenv(paths.EnvStatuslineListener, tc.value)
		env := &paths.MapEnv{Values: map[string]string{paths.EnvStatuslineListener: tc.value}}
		if listener, _, err := InheritedListener(env); listener != nil || !errors.Is(err, tc.want) {
			t.Errorf("InheritedListener with %q = %v, %v; want %v", tc.value, listener, err, tc.want)
		}
	}
}
