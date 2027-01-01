//go:build jail

package source

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// A real daemon whose binary is replaced twice, as two installs do, while a
// chat asks without a pause: no ask fails, and the process stays the same one.
// The second replacement lands while the daemon still turns into the first: the
// new image must not take it for the build it runs.
func TestNoAskFailsWhileTheDaemonsBinaryIsReplaced(t *testing.T) {
	built, err := testjail.PFMBinary(filepath.Join("..", "..", ".."), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(built)
	if err != nil {
		t.Fatal(err)
	}
	home := testjail.ShortRoot(t)
	if output, err := exec.CommandContext(t.Context(), "git", "init", "-q", home).CombinedOutput(); err != nil {
		t.Fatalf("git init %s: %v\n%s", home, err, output)
	}
	binary := filepath.Join(home, "pfm")
	builds := []string{binary, binary + ".1", binary + ".2"}
	for _, build := range builds {
		if err := testjail.WriteExecutable(build, body, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	log := &sharedLog{}
	daemon := exec.CommandContext(t.Context(), binary, "internal", Verb)
	daemon.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
	daemon.Stderr = log
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	left := make(chan error, 1)
	go func() { left <- daemon.Wait() }()

	reader := &Reader{Socket: Socket(home), Warn: log, Start: func() error { return nil }}
	ask := func() error {
		_, err := reader.Ask("git", home)
		return err
	}
	testwait.Until(t, "the daemon answering", func() (bool, string) { return ask() == nil, log.String() })
	started := log.String()
	stop, asked := make(chan struct{}), make(chan error, 1)
	go func() {
		for {
			select {
			case <-stop:
				asked <- nil
				return
			default:
			}
			if err := ask(); err != nil {
				asked <- err
				return
			}
		}
	}()
	for installs := 1; installs <= 2; installs++ {
		if err := os.Rename(builds[installs], binary); err != nil {
			t.Fatal(err)
		}
		testwait.Until(t, "the daemon going on as the new build", func() (bool, string) {
			return strings.Count(log.String(), "going on as it\n") == installs, log.String()
		})
	}
	testwait.Until(t, "the second new build answering", func() (bool, string) { return ask() == nil, log.String() })
	close(stop)
	if err, _ := testwait.Receive(t, "the asking chat ending", asked); err != nil {
		t.Fatalf("ask during the installs: %v; log %q", err, log.String())
	}
	select {
	case err := <-left:
		t.Fatalf("the daemon left: %v; log %q", err, log.String())
	default:
	}
	if err := daemon.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err, _ := testwait.Receive(t, "the daemon leaving", left); err != nil {
		t.Fatalf("the daemon left with %v; log %q", err, log.String())
	}
	const line = "pfm internal statusline-source: own executable was replaced by a new build; going on as it\n"
	if got := strings.TrimPrefix(log.String(), started); got != line+line {
		t.Fatalf("log %q, want only %q twice", got, line)
	}
	if _, err := os.Lstat(Socket(home)); !os.IsNotExist(err) {
		t.Fatalf("the daemon left its socket behind: %v", err)
	}
}
