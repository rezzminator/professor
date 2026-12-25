package main

import (
	"errors"
	"os"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// A string is read up to its end, across a page, up to PATH_MAX and never past a page it does not reach.
func TestTextOfATask(t *testing.T) {
	page := os.Getpagesize()
	memory, err := unix.Mmap(-1, 0, 4*page, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_ANON|unix.MAP_PRIVATE)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := unix.Munmap(memory); err != nil {
			t.Error(err)
		}
	})
	if err := unix.Mprotect(memory[3*page:], unix.PROT_NONE); err != nil {
		t.Fatal(err)
	}
	task, self := newTaskReader(), uint32(os.Getpid())
	for _, tc := range []struct {
		name     string
		at, size int
		want     int
		err      error
	}{
		{"empty", 100, 0, 0, nil},
		{"short", 100, 5, 5, nil},
		{"past the first read", 0, 300, 300, nil},
		{"across a page", page - 10, 700, 700, nil},
		{"up to the last readable byte", 3*page - 6, 5, 5, nil},
		{"with no end before the page it cannot read", 3*page - 6, 6, 0, unix.EFAULT},
		{"longer than a path can be", 0, 2 * unix.PathMax, unix.PathMax, nil},
		{"nowhere", 3 * page, 0, 0, unix.EFAULT},
	} {
		clear(memory[:3*page])
		for i := range tc.size {
			memory[tc.at+i] = 'a' + byte(i%26)
		}
		var want strings.Builder
		for i := range tc.want {
			want.WriteByte('a' + byte(i%26))
		}
		got, err := task.text(self, uint64(uintptr(unsafe.Pointer(&memory[0])))+uint64(tc.at))
		if got != want.String() || !errors.Is(err, tc.err) {
			t.Errorf("%s: %q, %v; want %q, %v", tc.name, got, err, want.String(), tc.err)
		}
	}
}

// A directory is named by where it is: removed ones by the name they had, one too deep for a name by the
// nearest above it that has one.
func TestDirectoriesOfATask(t *testing.T) {
	root := t.TempDir()
	step := strings.Repeat("d", 200)
	open := func(at int, name string) int {
		t.Helper()
		fd, err := unix.Openat(at, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		return fd
	}
	under := func(at int, name string) int {
		t.Helper()
		if err := unix.Mkdirat(at, name, 0o755); err != nil {
			t.Fatal(err)
		}
		return open(at, name)
	}
	top := open(unix.AT_FDCWD, root)
	removed, kept := under(top, "removed"), under(top, "kept (deleted)")
	if err := os.Remove(root + "/removed"); err != nil {
		t.Fatal(err)
	}
	deep, steps := top, 0
	for steps*(len(step)+1) <= unix.PathMax {
		deep = under(deep, step)
		steps++
	}
	named := (unix.PathMax - 1 - len(root)) / (len(step) + 1)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	task, self := newTaskReader(), uint32(os.Getpid())
	for _, tc := range []struct {
		name string
		fd   int
		want string
	}{
		{"the working directory", unix.AT_FDCWD, cwd},
		{"a descriptor", top, root},
		{"a removed directory", removed, root + "/removed"},
		{"one whose name looks removed", kept, root + "/kept (deleted)"},
		{"one too deep to name", deep, root + strings.Repeat("/"+step, named) + strings.Repeat("/"+unnamedStep, steps-named)},
	} {
		got, err := task.directory(self, int32(tc.fd))
		if err != nil || got != tc.want {
			t.Errorf("%s: %d bytes %q, %v; want %d bytes %q", tc.name, len(got), got, err, len(tc.want), tc.want)
		}
	}
	if _, err := task.directory(self, 1<<20); !errors.Is(err, unix.ENOENT) {
		t.Errorf("a descriptor nobody holds: %v, want %v", err, unix.ENOENT)
	}
}

func TestImageOfATask(t *testing.T) {
	task := &taskReader{proc: t.TempDir()}
	stat := func(command, code, parent string) string {
		fields := make([]string, 50)
		for i := range fields {
			fields[i] = "0"
		}
		fields[0], fields[1], fields[23], fields[25], fields[44] = "S", parent, code, "77", "99"
		return "7 (" + command + ") " + strings.Join(fields, " ") + "\n"
	}
	for _, tc := range []struct {
		name, stat string
		want       image
		parent     int
		err        string
	}{
		{"a program whose name holds a parenthesis", stat("a) S 9 (b", "55", "4"), image{"55", "77", "99"}, 4, ""},
		{"a line cut short", "7 (x) S 4 0\n", image{}, 0, "{proc}/7/stat has 3 fields"},
		{"a parent that is no number", stat("x", "55", "-"), image{}, 0, `{proc}/7/stat: strconv.Atoi: parsing "-": invalid syntax`},
	} {
		writeFixture(t, task.proc+"/7/stat", tc.stat)
		got, parent, err := task.image(7)
		text := ""
		if err != nil {
			text = err.Error()
		}
		if want := strings.ReplaceAll(
			tc.err,
			"{proc}",
			task.proc,
		); got != tc.want || parent != tc.parent ||
			text != want {
			t.Errorf("%s: %+v, %d, %q; want %+v, %d, %q", tc.name, got, parent, text, tc.want, tc.parent, want)
		}
	}
	if !(image{code: "1", stack: "0", heap: "0"}).hidden() || (image{code: "1", stack: "2", heap: "0"}).hidden() {
		t.Error("an image is hidden exactly when its stack has no address")
	}
}
