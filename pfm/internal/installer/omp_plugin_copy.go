package installer

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
)

const (
	ompPluginEntry    = "omp/index.ts"
	ompPluginHashSize = 12
)

type ompPluginPart struct {
	hash  string
	files []ompPluginFile
}

type ompPluginFile struct {
	path    string // slash-separated path from the plugin's root
	content []byte
}

// readOMPPluginPart snapshots and hashes the TypeScript in omp/ and optional core/.
// A nil part without error means the installed plugin predates the entry point.
func readOMPPluginPart(root string) (*ompPluginPart, error) {
	tree := os.DirFS(root)
	info, err := fs.Stat(tree, ompPluginEntry)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("inspect the entry point in %s: %w", root, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s in %s is not a regular file", ompPluginEntry, root)
	}
	part, hash := &ompPluginPart{}, sha256.New()
	entryRead := false
	for _, folder := range []string{"core", path.Dir(ompPluginEntry)} {
		if err := fs.WalkDir(tree, folder, func(name string, entry fs.DirEntry, err error) error {
			if name == "core" && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil || entry.IsDir() || path.Ext(name) != ".ts" {
				return err
			}
			content, err := fs.ReadFile(tree, name)
			if err != nil {
				return err
			}
			fmt.Fprintf(hash, "%s %d\n", name, len(content))
			hash.Write(content)
			part.files = append(part.files, ompPluginFile{path: name, content: content})
			entryRead = entryRead || name == ompPluginEntry
			return nil
		}); err != nil {
			return nil, fmt.Errorf("read the plugin's part for omp in %s: %w", root, err)
		}
	}
	if !entryRead {
		return nil, fmt.Errorf("%s in %s disappeared while reading the plugin", ompPluginEntry, root)
	}
	part.hash = hex.EncodeToString(hash.Sum(nil)[:ompPluginHashSize/2])
	return part, nil
}

func ompPluginCopyOf(name, base string) bool {
	hash, found := strings.CutPrefix(name, base+"-")
	return found && len(hash) == ompPluginHashSize &&
		strings.IndexFunc(hash, func(c rune) bool { return (c < '0' || c > '9') && (c < 'a' || c > 'f') }) < 0
}

// stageOMPPluginCopy only writes missing or damaged files, including those
// left behind if a previous run stopped before it could publish the loader.
func (installer *engine) stageOMPPluginCopy(dir string, part *ompPluginPart) error {
	if info, err := os.Lstat(dir); err == nil && !info.IsDir() {
		return fmt.Errorf("omp copy %s is not a directory", dir)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var missing []ompPluginFile
	for _, file := range part.files {
		current, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(file.path)))
		if err != nil || !bytes.Equal(current, file.content) {
			missing = append(missing, file)
		}
	}
	if len(missing) == 0 {
		installer.ok(dir)
		return nil
	}
	return installer.change("stage "+dir, func() error {
		for _, file := range missing {
			if err := atomicfile.Write(
				filepath.Join(dir, filepath.FromSlash(file.path)),
				file.content,
				0o644,
			); err != nil {
				return err
			}
		}
		return nil
	})
}
