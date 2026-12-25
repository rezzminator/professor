package atomicfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestWriteReplacesWholeWithTheModeAndLeavesNoScratch pins the writer's
// contract: the new content lands whole with exactly the asked permission bits
// (not the process umask, not the old file's), a missing parent is created, and
// nothing but the target remains in the directory.
func TestWriteReplacesWholeWithTheModeAndLeavesNoScratch(t *testing.T) {
	for name, write := range map[string]func(string, []byte, os.FileMode) error{
		"Write": Write, "WriteDisposable": WriteDisposable,
	} {
		t.Run(name, func(t *testing.T) { replacesWholeWithTheMode(t, write) })
	}
}

func replacesWholeWithTheMode(t *testing.T, write func(string, []byte, os.FileMode) error) {
	t.Helper()
	directory := filepath.Join(t.TempDir(), "nested")
	path := filepath.Join(directory, "config.json")
	if err := write(path, []byte("first\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := write(path, []byte("second\n"), 0o600|os.ModeSetuid); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "second\n" {
		t.Fatalf("content = %q, %v; want the second write whole", content, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode() != 0o600 {
		t.Fatalf("mode = %v, %v; want exactly 0600 — only the permission bits", info.Mode(), err)
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 1 {
		t.Fatalf("directory holds %v, %v; want the target alone", entries, err)
	}
}

// TestWriteFailureLeavesTheOldFileAndNoScratch pins the failure half: a write
// that cannot publish — here the target is a directory the rename cannot
// replace — reports which path failed, keeps what was there, and removes its
// scratch file.
func TestWriteFailureLeavesTheOldFileAndNoScratch(t *testing.T) {
	directory := t.TempDir()
	target := filepath.Join(directory, "occupied")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "keep"), []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := Write(target, []byte("new"), 0o600)
	if err == nil || !strings.Contains(err.Error(), target) {
		t.Fatalf("Write over a directory = %v, want an error naming %s", err, target)
	}
	entries, readErr := os.ReadDir(directory)
	if readErr != nil || len(entries) != 1 || entries[0].Name() != "occupied" {
		t.Fatalf("directory holds %v, %v; want only the untouched target", entries, readErr)
	}
	if kept, _ := os.ReadFile(filepath.Join(target, "keep")); string(kept) != "kept" {
		t.Fatalf("the old content was disturbed: %q", kept)
	}
}

// TestWriteFailureReportsAScratchItCouldNotRemove pins that cleanup is not
// swallowed: when the publish fails and the scratch file cannot be removed
// either, the error names both — the caller learns a ".<name>.tmp-*" file was
// left behind instead of being told only that the rename failed.
func TestWriteFailureReportsAScratchItCouldNotRemove(t *testing.T) {
	directory := t.TempDir()
	target := filepath.Join(directory, "occupied")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "keep"), []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	denied := errors.New("unlink denied")
	restore := removeScratch
	removeScratch = func(string) error { return denied }
	t.Cleanup(func() { removeScratch = restore })

	err := Write(target, []byte("new"), 0o600)
	got := regexp.MustCompile(`\.occupied\.tmp-\w+`).
		ReplaceAllString(strings.ReplaceAll(fmt.Sprint(err), directory, "{dir}"),
			".occupied.tmp-{n}")
	if want := "write {dir}/occupied: replace: rename {dir}/.occupied.tmp-{n} {dir}/occupied: file exists\nwrite {dir}/occupied: remove scratch {dir}/.occupied.tmp-{n}: unlink denied"; !errors.Is(
		err,
		denied,
	) ||
		got != want {
		t.Fatalf("Write error = %q, want %q", got, want)
	}
}

// TestWriteFromStreamsUnderTheLimitAndRefusesPastIt: a stream within the limit
// is published whole; one byte past it is ErrTooLarge, the old file stays and
// no scratch remains.
func TestWriteFromStreamsUnderTheLimitAndRefusesPastIt(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "body.bin")
	written, err := WriteFrom(path, strings.NewReader("0123456789"), 0o600, 10)
	if err != nil || written != 10 {
		t.Fatalf("WriteFrom at the limit = (%d, %v), want (10, nil)", written, err)
	}
	if _, err := WriteFrom(path, strings.NewReader("0123456789A"), 0o600, 10); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("WriteFrom one byte past the limit error = %v, want ErrTooLarge", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "0123456789" {
		t.Fatalf("the refused stream replaced the old file: %q, %v", got, err)
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 1 {
		t.Fatalf("scratch left behind after a refused stream: %v, %v", entries, err)
	}
}

func TestCreatePublishesOnceAndPreservesExistingTarget(t *testing.T) {
	for _, shape := range []string{"file", "symlink", "directory"} {
		t.Run(shape, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "target")
			if err := Create(path, []byte("original"), 0o600); err != nil {
				t.Fatal(err)
			}
			if shape != "file" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if shape == "directory" {
					if err := os.Mkdir(path, 0o700); err != nil {
						t.Fatal(err)
					}
				} else {
					if err := os.Symlink("absent", path); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := Create(path, []byte("replacement"), 0o600); !errors.Is(err, os.ErrExist) {
				t.Fatalf("exclusive create error=%v", err)
			}
			if shape == "file" {
				raw, err := os.ReadFile(path)
				if err != nil || string(raw) != "original" {
					t.Fatalf("target=%q err=%v", raw, err)
				}
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 1 {
				t.Fatalf("scratch remains: %v, %v", entries, err)
			}
		})
	}
}

func TestSymlinkPublishesWholeAndPreservesForeignDirectoryOnFailure(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "policy.json")
	if err := os.Symlink("old.json", target); err != nil {
		t.Fatal(err)
	}
	if err := Symlink(target, "new.json"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(target); err != nil || got != "new.json" {
		t.Fatalf("published %q: %v", got, err)
	}
	foreign := filepath.Join(dir, "foreign")
	if err := os.Mkdir(foreign, 0o755); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(foreign, "keep")
	if err := os.WriteFile(keep, []byte("operator"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Symlink(foreign, "new.json"); err == nil {
		t.Fatal("directory replacement unexpectedly succeeded")
	}
	if got, err := os.ReadFile(keep); err != nil || string(got) != "operator" {
		t.Fatalf("operator data %q: %v", got, err)
	}
}

// TestWriteIfPublishesOnlyWhenItsPreconditionHolds: WriteIf runs its
// precondition after the scratch is written, and the precondition's error
// keeps the old content, leaves no scratch and comes back matchable.
func TestWriteIfPublishesOnlyWhenItsPreconditionHolds(t *testing.T) {
	changed := errors.New("changed underneath")
	for _, test := range []struct {
		name      string
		unchanged error
		want      string
	}{
		{"holds", nil, "new\n"},
		{"fails", changed, "old\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory := t.TempDir()
			path := filepath.Join(directory, "settings.json")
			if err := os.WriteFile(path, []byte("old\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			scratches := 0
			err := WriteIf(path, []byte("new\n"), 0o600, func() error {
				entries, err := os.ReadDir(directory)
				if err != nil {
					return err
				}
				scratches = len(entries) - 1
				return test.unchanged
			})
			if !errors.Is(err, test.unchanged) || (test.unchanged == nil) != (err == nil) {
				t.Fatalf("WriteIf = %v, want %v", err, test.unchanged)
			}
			if content, _ := os.ReadFile(path); string(content) != test.want || scratches != 1 {
				t.Fatalf("content %q with %d scratch files at the check, want %q with 1", content, scratches, test.want)
			}
			if entries, err := os.ReadDir(directory); err != nil || len(entries) != 1 {
				t.Fatalf("directory holds %v, %v; want the target alone", entries, err)
			}
		})
	}
}
