package sqlitedb

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ReleaseTestMemory closes the anchor of every served database whose marker
// was first written under root, so each ends once its last handle closes; a
// marker left behind then names a database this process no longer holds.
func ReleaseTestMemory(root string) error {
	prefix := absolute(root) + string(filepath.Separator)
	return releaseHolds(
		func(path string) bool { return strings.HasPrefix(path, prefix) },
		func(string) string { return "under " + root },
	)
}

// releaseRemovedHomes closes the anchor of every served database whose
// marker's directory is gone, as ReleaseTestMemory does for a released home:
// a test's t.TempDir is removed at its cleanup, and each anchor a process kept
// for one is a goroutine every later stack dump walks (testwait.Drive dumps
// them at every look), slowing every test after it.
func releaseRemovedHomes() error {
	return releaseHolds(
		func(path string) bool {
			_, err := os.Stat(filepath.Dir(path))
			return errors.Is(err, fs.ErrNotExist)
		},
		func(path string) string { return "of removed " + path },
	)
}

// releaseHolds stops serving every database whose marker path matches and
// closes its anchor; where names the database in a close's error.
func releaseHolds(match func(path string) bool, where func(path string) string) error {
	testMemory.mu.Lock()
	var anchors []*sql.DB
	var paths []string
	for name, hold := range testMemory.held {
		if match(hold.path) {
			anchors = append(anchors, hold.anchor)
			paths = append(paths, hold.path)
			delete(testMemory.held, name)
		}
	}
	testMemory.mu.Unlock()
	var errs []error
	for index, anchor := range anchors {
		if err := anchor.Close(); err != nil {
			errs = append(errs, fmt.Errorf("release memory database %s: %w", where(paths[index]), err))
		}
	}
	return errors.Join(errs...)
}
