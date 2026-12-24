package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/retired"
)

// requireCleanSource refuses a source clone holding local changes an update
// could run into. Two things an earlier update leaves behind are none:
//   - a submodule away from the commit the clone pins, which no update moves or
//     overwrites: it is named and stays;
//   - the old checkout of a retired plugin, untracked once a release dropped its
//     submodule: it is moved to paths.RetiredPluginsDir when nothing in it can be
//     lost, and is otherwise refused by name.
//
// The next update does this, never the install that ends the current one: its
// rollback goes back to a commit that still pins that submodule.
func requireCleanSource(ctx context.Context, repo, home string, stdout io.Writer) error {
	status := func(options ...string) ([]string, error) {
		output, err := updateGitOutput(ctx, repo,
			append([]string{"status", "--porcelain", "--untracked-files=all"}, options...)...)
		if err != nil {
			return nil, fmt.Errorf("inspect worktree: %w", err)
		}
		return strings.Split(strings.TrimSuffix(output, "\n"), "\n"), nil
	}
	rows, err := status()
	if err != nil || slices.Equal(rows, []string{""}) {
		return err
	}
	var away []string
	const unstaged, untracked = " M ", "?? plugins/"
	if slices.ContainsFunc(rows, func(row string) bool { return strings.HasPrefix(row, unstaged) }) {
		files, err := status("--ignore-submodules=all")
		if err != nil {
			return err
		}
		rows = slices.DeleteFunc(rows, func(row string) bool {
			path, isUnstaged := strings.CutPrefix(row, unstaged)
			if !isUnstaged || slices.Contains(files, row) {
				return false
			}
			away = append(away, path)
			return true
		})
	}
	errDirty := errors.New("refuse dirty worktree; commit or stash changes before update")
	var checkouts []string
	if slices.ContainsFunc(rows, func(row string) bool { return strings.HasPrefix(row, untracked) }) {
		lists, err := retired.ReadLists(repo)
		if err != nil {
			return errors.Join(errDirty,
				fmt.Errorf("whether plugins/ holds a retired plugin's old checkout is unknown: %w", err))
		}
		for _, id := range lists.ClaudePluginsRetired() {
			name, marketplace, _ := strings.Cut(id, "@")
			count := len(rows)
			rows = slices.DeleteFunc(rows, func(row string) bool {
				return marketplace == config.ProfessorMarketplace && strings.HasPrefix(row, untracked+name+"/")
			})
			if len(rows) < count {
				checkouts = append(checkouts, name)
			}
		}
	}
	if len(rows) != 0 {
		return errDirty
	}
	refuse := func(name string, why error) error {
		return fmt.Errorf("refuse dirty worktree; %s is the old checkout of a retired plugin and stays where it is: "+
			"%w — save what you need from it, move it out of the clone, then run pfm update again",
			filepath.Join(repo, "plugins", name), why)
	}
	var refused error
	for _, name := range checkouts {
		if err := retiredCheckoutMovable(ctx, repo, home, name); err != nil {
			refused = errors.Join(refused, refuse(name, err))
		}
	}
	if refused != nil {
		return refused
	}
	for _, name := range checkouts {
		checkout, aside := filepath.Join(repo, "plugins", name), filepath.Join(paths.RetiredPluginsDir(home), name)
		if err := os.MkdirAll(filepath.Dir(aside), 0o700); err != nil {
			return refuse(name, err)
		}
		if err := os.Rename(checkout, aside); err != nil {
			return refuse(name, err)
		}
		fmt.Fprintf(stdout, "pfm update: moved %s, the old checkout of a retired plugin, to %s\n", checkout, aside)
	}
	if len(away) != 0 {
		fmt.Fprintf(stdout, "pfm update: submodules away from the commit this clone pins stay as they are: %s"+
			" — git -C %s submodule update moves them to it\n", strings.Join(away, ", "), repo)
	}
	return nil
}

// retiredCheckoutMovable is nil when plugins/{name} is a git checkout of its own
// that HEAD no longer pins, with no change, no commit any remote lacks and no
// stash, and nothing stands where it goes. A read that fails says so: it is
// never taken for clean.
func retiredCheckoutMovable(ctx context.Context, repo, home, name string) error {
	errPlain := errors.New("it is no git checkout of its own")
	checkout, aside := filepath.Join(repo, "plugins", name), filepath.Join(paths.RetiredPluginsDir(home), name)
	read := func(dir string, args ...string) (string, error) {
		output, err := updateGitOutput(ctx, dir, args...)
		if err != nil {
			return "", fmt.Errorf("it could not be read: %w", err)
		}
		return strings.TrimSpace(output), nil
	}
	if pin, err := read(repo, "ls-tree", "HEAD", "plugins/"+name); err != nil {
		return err
	} else if pin != "" {
		return errors.New("the clone's HEAD still pins it")
	}
	// Without a repository of its own git answers for the clone around it.
	if _, err := os.Lstat(filepath.Join(checkout, ".git")); errors.Is(err, fs.ErrNotExist) {
		return errPlain
	} else if err != nil {
		return fmt.Errorf("it could not be read: %w", err)
	}
	if prefix, err := read(checkout, "rev-parse", "--show-prefix"); err != nil {
		return err
	} else if prefix != "" {
		return errPlain
	}
	if changes, err := read(
		checkout, "status", "--porcelain", "--untracked-files=all", "--ignore-submodules=none",
	); err != nil {
		return err
	} else if changes != "" {
		return errors.New("it holds uncommitted changes")
	}
	// HEAD too: a submodule stands on no branch.
	if unpushed, err := read(
		checkout, "rev-list", "--count", "HEAD", "--branches", "--not", "--remotes",
	); err != nil {
		return err
	} else if unpushed != "0" {
		return errors.New("it holds " + unpushed + " unpushed commit(s)")
	}
	if stash, err := read(checkout, "stash", "list"); err != nil {
		return err
	} else if stash != "" {
		return errors.New("it holds a stash")
	}
	if _, err := os.Lstat(aside); err == nil {
		return errors.New(aside + " already exists")
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("where it goes could not be read: %w", err)
	}
	return nil
}
