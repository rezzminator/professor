// Package binwatch tells a long-lived pfm process that an install replaced the
// binary it runs: replacing ~/.local/bin/pfm never touches a process already
// running the old image.
//
// Entry points:
//   - Image (OwnImage at start, ImageAt for a path) and Image.Replaced: the one
//     door asking whether the executable a process started from was replaced
//     (new inode, size or mtime); the seat-host and the status line's source
//     daemon re-exec onto the installed build on it.
//   - ExitReplaced: the exit a service leaves with, for its manager to start it
//     on the new build.
package binwatch

import (
	"fmt"
	"os"
)

// ExitReplaced is a service's exit status when its binary was replaced under
// it. Non-zero on purpose: systemd's Restart=on-failure acts on it, and
// launchd's KeepAlive restarts on any exit. 75 is EX_TEMPFAIL — "try again",
// which is exactly what the supervisor does.
const ExitReplaced = 75

// Image is the executable file a process started from, read once at start:
// the one door every long-lived pfm process asks whether an install has
// replaced the binary it runs.
type Image struct {
	// Path is the executable's path, the file an install renames a new build over.
	Path    string
	started os.FileInfo
}

// OwnImage is this process's executable as it is now; call it at start.
func OwnImage() (Image, error) {
	path, err := os.Executable()
	if err != nil {
		return Image{}, err
	}
	return ImageAt(path)
}

// ImageAt is the executable at path as it is now.
func ImageAt(path string) (Image, error) {
	started, err := os.Stat(path)
	if err != nil {
		return Image{}, fmt.Errorf("stat own executable %s: %w", path, err)
	}
	return Image{Path: path, started: started}, nil
}

// Replaced reports whether Path no longer names the file the image started
// from. A rename over the path (make host-install's atomic mv) changes the
// inode; a copy over it changes size or mtime — either one is a replacement.
// A path that cannot be read is an error, never a replacement.
func (image Image) Replaced() (bool, error) {
	current, err := os.Stat(image.Path)
	if err != nil {
		return false, err
	}
	return !os.SameFile(image.started, current) || current.Size() != image.started.Size() ||
		!current.ModTime().Equal(image.started.ModTime()), nil
}
