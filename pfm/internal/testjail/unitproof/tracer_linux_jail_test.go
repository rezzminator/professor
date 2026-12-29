//go:build jail && linux

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// probe is one small binary the tracer runs for real, and what must be reported of it. In its texts {root} is
// the fixture's directory, {foreign} a directory there that no rule allows.
type probe struct {
	name    string
	run     func(f proofFixture) error
	rows    string // kind target count
	status  int
	blind   string // the one error
	tripped string
}

func (f proofFixture) foreign(name string) string { return f.root + "/foreign/" + name }

func step(err error, allowed ...error) error {
	for _, want := range allowed {
		if errors.Is(err, want) {
			return nil
		}
	}
	return err
}

func first(steps ...func() error) error {
	for i, step := range steps {
		if err := step(); err != nil {
			return fmt.Errorf("step %d: %w", i, err)
		}
	}
	return nil
}

func opened(at int, path string, flags int) error {
	fd, err := unix.Openat(at, path, flags|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	return unix.Close(fd)
}

func socketCall(family int, call func(fd int) error) error {
	fd, err := unix.Socket(family, unix.SOCK_STREAM|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, 0)
	if err != nil {
		return err
	}
	return errors.Join(call(fd), unix.Close(fd))
}

var probes = []probe{
	{name: "nothing", run: func(proofFixture) error { return nil }},
	{
		name: "reads", run: func(f proofFixture) error {
			other := make(chan error)
			go func() { other <- opened(unix.AT_FDCWD, "/etc/hostname", unix.O_RDONLY) }() // another thread
			var stat unix.Stat_t
			return errors.Join(
				<-other,
				opened(unix.AT_FDCWD, "/etc/hostname", unix.O_RDONLY),
				step(unix.Stat("/etc/pfm-nothing", &stat), unix.ENOENT),
				step(
					unix.Access(f.foreign("none/x"), unix.R_OK),
					unix.ENOENT,
				),
				opened(unix.AT_FDCWD, "/etc/passwd", unix.O_RDONLY),
			)
		},
		rows: "read\t/etc/hostname\t2\nread\t/etc/pfm-nothing\t1\nread\t{foreign}/none/x\t1\n",
	},
	{
		name: "writes", run: func(f proofFixture) error {
			fd, err := unix.Openat2(
				unix.AT_FDCWD,
				f.foreign("two"),
				&unix.OpenHow{Flags: unix.O_WRONLY | unix.O_CREAT, Mode: 0o600},
			)
			if err != nil {
				return err
			}
			return errors.Join(
				opened(unix.AT_FDCWD, f.foreign("new"), unix.O_RDONLY|unix.O_CREAT),
				unix.UtimesNanoAt(fd, "", []unix.Timespec{{}, {}}, unix.AT_EMPTY_PATH), unix.Close(fd),
				unix.Chmod(f.foreign("two"), 0o644), unix.Truncate(f.foreign("two"), 0),
			)
		},
		rows: "write\t{foreign}/new\t1\nwrite\t{foreign}/two\t4\n",
	},
	{
		name: "names at both ends", run: func(f proofFixture) error {
			return errors.Join(
				unix.Rename(f.foreign("x"), f.foreign("y")), unix.Link(f.foreign("y"), f.foreign("z")),
				unix.Symlink("/etc/shadow", f.foreign("link")), unix.Unlink(f.foreign("z")),
			)
		},
		rows: "write\t{foreign}/link\t1\nwrite\t{foreign}/x\t1\nwrite\t{foreign}/y\t2\nwrite\t{foreign}/z\t2\n",
	},
	{
		name: "a path relative to where it changed to", run: func(f proofFixture) error {
			var stat unix.Stat_t
			return first(
				func() error { return unix.Chdir(f.foreign("d")) },
				func() error { return step(unix.Stat("a", &stat), unix.ENOENT) },
				func() error { return unix.Chdir("..") },
				func() error { return step(unix.Stat("b", &stat), unix.ENOENT) },
			)
		},
		rows: "read\t{foreign}/b\t1\nread\t{foreign}/d\t1\nread\t{foreign}/d/a\t1\n",
	},
	{
		name: "a path relative to a descriptor, its number given out again", run: func(f proofFixture) error {
			var numbers [2]int
			for i, dir := range []string{f.foreign("d"), f.foreign("e")} {
				fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
				if err != nil {
					return err
				}
				numbers[i] = fd
				if err := errors.Join(step(unix.Unlinkat(fd, "a", 0), unix.ENOENT), unix.Close(fd)); err != nil {
					return err
				}
			}
			if numbers[0] != numbers[1] {
				return fmt.Errorf("descriptors %v, want one number twice", numbers)
			}
			return nil
		},
		rows: "read\t{foreign}/d\t1\nread\t{foreign}/e\t1\nwrite\t{foreign}/d/a\t1\nwrite\t{foreign}/e/a\t1\n",
	},
	{
		name: "a working directory that is gone", run: func(f proofFixture) error {
			var stat unix.Stat_t
			for _, dir := range []string{f.systmp + "/j2", f.foreign("gone")} {
				if err := first(
					func() error { return unix.Mkdir(dir, 0o755) },
					func() error { return unix.Chdir(dir) },
					func() error { return unix.Rmdir(dir) },
					func() error { return step(unix.Stat("x", &stat), unix.ENOENT) },
				); err != nil {
					return err
				}
			}
			return nil
		},
		rows: "read\t{foreign}/gone\t1\nread\t{foreign}/gone/x\t1\nwrite\t{foreign}/gone\t2\n",
	},
	{
		name: "a tree of its own, deeper than a path can name", run: func(f proofFixture) error {
			if err := first(
				func() error { return unix.Mkdir(f.systmp+"/j3", 0o755) },
				func() error { return unix.Chdir(f.systmp + "/j3") },
			); err != nil {
				return err
			}
			for range unix.PathMax/200 + 2 {
				name := strings.Repeat("d", 200)
				if err := errors.Join(unix.Mkdir(name, 0o755), unix.Chdir(name)); err != nil {
					return err
				}
			}
			return opened(unix.AT_FDCWD, "x", unix.O_WRONLY|unix.O_CREAT)
		},
	},
	{
		name: "a started program", run: func(f proofFixture) error {
			command := exec.Command("/bin/sh", "-c", "read x < /etc/hostname; /bin/cat /etc/hostname; exit 0")
			command.Dir = f.foreign("d") // the child changes to it before its exec, still this binary
			return errors.Join(
				command.Run(),
				exec.Command("/bin/true").Run(),
				opened(unix.AT_FDCWD, "/etc/hostname", unix.O_RDONLY),
			)
		},
		rows: "exec\tsh -c read x < /etc/hostname; /bin/cat /etc/hostname; exit 0\t1\nexec\ttrue\t1\n" +
			"read\t/etc/hostname\t1\nread\t{foreign}/d\t2\n", // os/exec looks at the directory first
	},
	{
		name: "a tripwire", run: func(proofFixture) error {
			err := exec.Command(os.Getenv("PATH")+"/git", "status", "a\nb").Run()
			if got := childStatus(err); got != 97 {
				return fmt.Errorf("the tripwire ended with %d: %w", got, err)
			}
			return nil
		},
		rows: "exec\tgit status a b\t1\n", tripped: "git\tstatus a b\n",
	},
	{
		name: "sockets", run: func(f proofFixture) error {
			if err := first(
				func() error { return unix.Mkdir(f.systmp+"/j4", 0o755) },
				func() error { return unix.Chdir(f.systmp + "/j4") },
				func() error {
					return socketCall(
						unix.AF_UNIX,
						func(fd int) error { return unix.Bind(fd, &unix.SockaddrUnix{Name: "s"}) },
					)
				},
				func() error { return unix.Chdir(f.systmp) },
			); err != nil {
				return err
			}
			none := []error{unix.ENOENT, unix.ECONNREFUSED, unix.EINPROGRESS, unix.ENETUNREACH}
			return errors.Join(
				socketCall(unix.AF_UNIX, func(fd int) error {
					return step(unix.Connect(fd, &unix.SockaddrUnix{Name: "tmux-1000/default"}), none...)
				}),
				// The kernel refuses a TCP connect to the broadcast address, so no packet leaves the fence.
				socketCall(unix.AF_INET, func(fd int) error {
					broadcast := &unix.SockaddrInet4{Port: 80, Addr: [4]byte{255, 255, 255, 255}}
					return step(unix.Connect(fd, broadcast), none...)
				}),
				socketCall(unix.AF_INET, func(fd int) error {
					return step(unix.Connect(fd, &unix.SockaddrInet4{Port: 1, Addr: [4]byte{127, 0, 0, 1}}), none...)
				}),
			)
		},
		rows: "socket\t{root}/systmp/tmux-1000/default\t1\n" +
			"socket\t{sa_family=AF_INET, sin_port=htons(80), sin_addr=inet_addr(\"255.255.255.255\")}\t1\n",
	},
	{name: "a binary that fails", run: func(proofFixture) error { return errors.New("as told") }, status: 1},
	{
		name: "a binary that is killed", run: func(proofFixture) error { return unix.Kill(os.Getpid(), unix.SIGKILL) },
		status: 128 + int(unix.SIGKILL),
	},
	{
		name: "a path that cannot be read",
		run: func(proofFixture) error {
			at := unix.AT_FDCWD
			if _, _, errno := unix.RawSyscall(unix.SYS_OPENAT, uintptr(at), 1, 0); errno != unix.EFAULT {
				return errno
			}
			return nil
		},
		status: exitBlind,
		blind:  "internal/x: 1 calls could not be judged, first openat: read 256 bytes at 0x1: bad address",
	},
}

func init() {
	if foreignCalls != 0 {
		probes = append(probes, probe{
			name: "a call of another numbering",
			run: func(proofFixture) error {
				_, _, _ = unix.RawSyscall(uintptr(foreignCalls+unix.SYS_GETPID), 0, 0, 0)
				return nil
			},
			status: exitBlind,
			blind:  "internal/x: 1 calls could not be judged, first syscall 1073741863 of architecture 0xc000003e, which the proof does not know",
		})
	}
}

func playProbe(name string, f proofFixture) int {
	for _, p := range probes {
		if p.name == name {
			if err := p.run(f); err != nil {
				fmt.Fprintln(os.Stderr, name+":", err)
				return 1
			}
			return 0
		}
	}
	fmt.Fprintln(os.Stderr, "no probe", name)
	return 3
}

func TestATracedBinaryAnswersForEachCall(t *testing.T) {
	for _, p := range probes {
		t.Run(p.name, func(t *testing.T) {
			f := newProofFixture(t)
			for _, name := range []string{"x", "d/keep", "e/keep"} {
				writeFixture(t, f.foreign(name), "")
			}
			writeFixture(t, f.root+"/tools/git", "")
			if err := os.Chmod(f.root+"/tools/git", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := plantAmbient(f.out, f.root+"/tools"); err != nil {
				t.Fatal(err)
			}
			_, stderr, status := f.runTool(t, "", "probe", p.name, f.root)
			if status != p.status {
				t.Errorf("exit %d, want %d; stderr %s", status, p.status, stderr)
			}
			var rows strings.Builder
			for line := range strings.Lines(readFixture(t, f.out+"/reach/internal%x.tsv")) {
				rows.WriteString(line[:strings.LastIndexByte(line, '\t')] + "\n")
			}
			expect(
				t,
				"rows",
				rows.String(),
				strings.NewReplacer("{foreign}", f.root+"/foreign", "{root}", f.root).Replace(p.rows),
			)
			for file, want := range map[string]string{"/errors/internal%x": p.blind, "/tripwire.log": strings.TrimSuffix(p.tripped, "\n")} {
				body, err := os.ReadFile(f.out + file)
				if err != nil && !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
				expect(t, file, strings.TrimSuffix(string(body), "\n"), want)
			}
		})
	}
}
