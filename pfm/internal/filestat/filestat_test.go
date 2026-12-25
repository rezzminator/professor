package filestat

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestWalkListsWhatStandsOnDisk: every wanted file under a linked root, at any
// depth or the asked one, with the size and time os.Lstat gives it; no link,
// no unwanted name; past one worker's share of directories none is lost.
func TestWalkListsWhatStandsOnDisk(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "link")
	if err := os.Symlink(filepath.Join(base, "real"), root); err != nil {
		t.Fatal(err)
	}
	write := func(name string, size int) {
		t.Helper()
		path := filepath.Join(base, "real", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, time.Time{}, time.Unix(1_700_000_000+int64(size), 123)); err != nil {
			t.Fatal(err)
		}
	}
	var one, two, all []string
	want := func(name string, size int) string {
		write(name, size)
		return fmt.Sprintf("%s %d %d", filepath.Join(root, name), size, (1_700_000_000+int64(size))*1e9+123)
	}
	one = append(one, want("top.jsonl", 1))
	two = append(two, one...)
	for index := range 3 * workers {
		two = append(two, want(fmt.Sprintf("dir%02d/file.jsonl", index), 10+index))
	}
	all = append(append(all, two...), want("dir00/deep/er/file.jsonl", 50))
	write("dir00/notes.txt", 3)
	if err := os.Symlink("file.jsonl", filepath.Join(root, "dir00", "second-name.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("dir00", filepath.Join(root, "second-dir")); err != nil {
		t.Fatal(err)
	}
	for levels, listed := range map[int][]string{1: one, 2: two, 0: all} {
		files, unread, err := Walk(t.Context(), root, levels, func(name string) bool {
			return strings.HasSuffix(name, ".jsonl")
		})
		got := make([]string, 0, len(files))
		for _, file := range files {
			got = append(got, fmt.Sprintf("%s %d %d", file.Path, file.Size, file.MTimeNS))
		}
		slices.Sort(got)
		slices.Sort(listed)
		if err != nil || len(unread) != 0 || !slices.Equal(got, listed) {
			t.Errorf("Walk(levels %d) = %q, unread %v, err %v; want %q", levels, got, unread, err, listed)
		}
	}
}

// A place that cannot be read is named, never taken for an empty one, and a
// cancelled walk ends with its context's error.
func TestWalkNamesWhatItCouldNotRead(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "gone")
	files, unread, err := Walk(t.Context(), gone, 0, func(string) bool { return true })
	if err != nil || len(files) != 0 || len(unread) != 1 || !unread[0].Dir || unread[0].Path != gone ||
		!errors.Is(unread[0].Err, fs.ErrNotExist) {
		t.Fatalf("Walk(gone) = %v, unread %+v, err %v; want %s unread as a missing directory", files, unread, err, gone)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := Walk(
		cancelled,
		t.TempDir(),
		0,
		func(string) bool { return true },
	); !errors.Is(
		err,
		context.Canceled,
	) {
		t.Fatalf("cancelled Walk() error = %v, want %v", err, context.Canceled)
	}
}
