package gather

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
)

func TestWorkingDirectoryTellsADeletedFolderFromOneNamedSo(t *testing.T) {
	root := t.TempDir()
	named := filepath.Join(root, "x (deleted)")
	if err := os.Mkdir(named, 0o755); err != nil {
		t.Fatal(err)
	}
	for index, test := range []struct {
		target string // "" for a file where the link belongs
		want   WorkingDirectory
		err    error
	}{
		{target: "/srv/web", want: WorkingDirectory{Path: "/srv/web"}},
		{target: "/srv/web (deleted)", want: WorkingDirectory{Path: "/srv/web", Deleted: true}},
		{target: named, want: WorkingDirectory{Path: named}},
		{err: syscall.EINVAL},
	} {
		link := filepath.Join(root, strconv.Itoa(index+1), "cwd")
		if err := os.Mkdir(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		err := os.WriteFile(link, nil, 0o644)
		if test.target != "" {
			err = errors.Join(os.Remove(link), os.Symlink(test.target, link))
		}
		if err != nil {
			t.Fatal(err)
		}
		got, err := RealProcFS{Root: root}.WorkingDirectory(index + 1)
		if got != test.want || !errors.Is(err, test.err) {
			t.Errorf("%q: WorkingDirectory = %+v, %v; want %+v, %v", test.target, got, err, test.want, test.err)
		}
	}
	if got, err := (RealProcFS{Root: root}).WorkingDirectory(99); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("WorkingDirectory of no process = %+v, %v; want %v", got, err, fs.ErrNotExist)
	}
}
