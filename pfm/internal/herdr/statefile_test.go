package herdr

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Only the user's own regular file in their protected dir, no symlink or block; foreign owner: reload's test.
func TestOpenStateFile(t *testing.T) {
	const name = "state.lock"
	for _, test := range []struct {
		name    string
		flag    int
		prepare func(t *testing.T, dir string) string
		want    string
	}{
		{"a missing file is created", os.O_CREATE | os.O_RDWR, protected, ""},
		{"a missing file without O_CREATE is absent", os.O_RDONLY, protected, "no such file or directory"},
		{"a FIFO is no regular file", os.O_CREATE | os.O_RDWR, func(t *testing.T, dir string) string {
			dir = protected(t, dir)
			must(t, syscall.Mkfifo(filepath.Join(dir, name), 0o600))
			return dir
		}, "test file is not a regular file"},
		{"a directory is refused", os.O_CREATE | os.O_RDWR, func(t *testing.T, dir string) string {
			dir = protected(t, dir)
			must(t, os.Mkdir(filepath.Join(dir, name), 0o700))
			return dir
		}, "open test file:"},
		{"a symlinked file is refused", os.O_CREATE | os.O_RDWR, func(t *testing.T, dir string) string {
			dir = protected(t, dir)
			must(t, os.Symlink(filepath.Join(dir, "elsewhere"), filepath.Join(dir, name)))
			return dir
		}, "open test file:"},
		{"a symlinked directory is refused", os.O_CREATE | os.O_RDWR, func(t *testing.T, dir string) string {
			link := filepath.Join(dir, "link")
			must(t, os.Symlink(protected(t, filepath.Join(dir, "real")), link))
			return link
		}, "open test file directory:"},
		{"a directory others can write is refused", os.O_CREATE | os.O_RDWR, func(t *testing.T, dir string) string {
			dir = protected(t, dir)
			must(t, os.Chmod(dir, 0o770))
			return dir
		}, "test file directory is not a protected directory"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := test.prepare(t, t.TempDir())
			file, err := OpenStateFile(dir, name, test.flag, "test file")
			if test.want != "" {
				if err == nil {
					_ = file.Close()
					t.Fatalf("OpenStateFile = a file, want an error naming %q", test.want)
				}
				if !strings.Contains(err.Error(), test.want) {
					t.Fatalf("OpenStateFile error = %v, want it naming %q", err, test.want)
				}
				if test.flag == os.O_RDONLY && !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("OpenStateFile error = %v, want os.ErrNotExist", err)
				}
				return
			}
			must(t, err)
			defer func() {
				if err := file.Close(); err != nil {
					t.Error(err)
				}
			}()
			info := got(os.Lstat(filepath.Join(dir, name)))(t)
			if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
				t.Fatalf("created %s mode %v, want a regular file 0600", name, info.Mode())
			}
		})
	}
}

// Only a creating open that lost a same-moment create ("no such file") is asked again, once.
func TestOpenCreating(t *testing.T) {
	for _, test := range []struct {
		name      string
		flag      int
		answers   []error
		wantCalls int
		wantErr   error
	}{
		{"a first answer is kept", os.O_CREATE | os.O_RDWR, []error{nil}, 1, nil},
		{"a lost create is asked again", os.O_CREATE | os.O_RDWR, []error{syscall.ENOENT, syscall.ENOENT, nil}, 3, nil},
		{
			"a directory that stays gone ends absent", os.O_CREATE | os.O_RDWR,
			[]error{syscall.ENOENT, syscall.ENOENT, syscall.ENOENT, nil},
			3, syscall.ENOENT,
		},
		{"an open that creates nothing is asked once", os.O_RDONLY, []error{syscall.ENOENT, nil}, 1, syscall.ENOENT},
		{"another error is not asked again", os.O_CREATE | os.O_RDWR, []error{syscall.ELOOP, nil}, 1, syscall.ELOOP},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			fd, err := openCreating(test.flag, func() (int, error) {
				answer := test.answers[calls]
				calls++
				if answer != nil {
					return -1, answer
				}
				return 7, nil
			})
			wantFD := 7
			if test.wantErr != nil {
				wantFD = -1
			}
			if calls != test.wantCalls || err != test.wantErr || fd != wantFD {
				t.Fatalf("openCreating = fd %d, err %v after %d call(s), want fd %d, err %v after %d",
					fd, err, calls, wantFD, test.wantErr, test.wantCalls)
			}
		})
	}
}

// protected makes dir (created when missing) a directory only its owner can write.
func protected(t *testing.T, dir string) string {
	t.Helper()
	must(t, os.MkdirAll(dir, 0o700))
	must(t, os.Chmod(dir, 0o700))
	return dir
}
