package codexmeta

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/rezzminator/professor/pfm/internal/filestat"
)

// Rollout is one rollout file, plain or compressed, a walk found.
type Rollout struct {
	Path    string
	Size    int64
	ModTime time.Time
}

// WalkRollouts lists every rollout file under each named subtree of codexHome,
// subtree by subtree in the order given, each sorted by path, a compressed
// rollout left out when its plain twin is there (PreferPlain). A
// missing subtree holds nothing; one behind a link to a missing target does not. A directory or file that cannot be read is
// one entry of errs and the walk goes on, so the caller holds every rollout it
// could reach and every place it failed to look; a cancelled ctx ends the walk
// with ctx's error last. Symlinked files are skipped: a link is a second name
// for a rollout the walk already counts.
func WalkRollouts(ctx context.Context, codexHome string, subtrees ...string) (rollouts []Rollout, errs []error) {
	for _, subtree := range subtrees {
		root := filepath.Join(codexHome, subtree)
		absolute, err := filepath.Abs(root)
		if err != nil {
			errs = append(errs, fmt.Errorf("make Codex rollout root %q absolute: %w", root, err))
			continue
		}
		resolved, err := filepath.EvalSymlinks(absolute)
		if errors.Is(err, fs.ErrNotExist) {
			if linkErr := danglingLink(absolute); linkErr != nil {
				errs = append(errs, fmt.Errorf("resolve Codex rollout root %q: %w", root, linkErr))
			}
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("resolve Codex rollout root %q: %w", root, err))
			continue
		}
		var paths []string
		var entries []fs.DirEntry
		err = filepath.WalkDir(resolved, func(path string, entry fs.DirEntry, walkErr error) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if walkErr != nil {
				errs = append(errs, walkErr)
				return nil
			}
			name := entry.Name()
			if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || !IsRolloutName(name) {
				return nil
			}
			paths = append(paths, path)
			entries = append(entries, entry)
			return nil
		})
		found := make([]Rollout, 0, len(entries))
		for position, info := range filestat.Entries(entries) {
			if info.Err != nil {
				errs = append(errs, fmt.Errorf("stat %q: %w", paths[position], info.Err))
				continue
			}
			found = append(found, Rollout{Path: paths[position], Size: info.Size(), ModTime: info.ModTime()})
		}
		sort.Slice(found, func(left, right int) bool { return found[left].Path < found[right].Path })
		listed := make(map[string]bool, len(found))
		for _, rollout := range found {
			listed[rollout.Path] = true
		}
		rollouts = append(rollouts, slices.DeleteFunc(found, func(rollout Rollout) bool {
			return shadowed(rollout.Path, listed)
		})...)
		if err != nil {
			return rollouts, append(errs, err)
		}
	}
	// A cancel no walk met, every later subtree being absent, is still one.
	if err := ctx.Err(); err != nil {
		errs = append(errs, err)
	}
	return rollouts, errs
}

// danglingLink tells a missing path that is simply absent (nil) from one whose
// nearest existing part is a link to a missing target, which nobody could look in.
func danglingLink(path string) error {
	for {
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) && path != filepath.Dir(path) {
			path = filepath.Dir(path)
			continue
		}
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			return err
		}
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("link %q points to a missing target", path)
		} else if err != nil {
			return err
		}
		return nil
	}
}
