package installer

import (
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
)

// One install pass asks each settings and plugin record dozens of questions, so
// every read of one goes through here: a file is read again only once it has
// changed on disk (another inode, size, mode or modification time), whoever
// wrote it. A file that cannot be inspected and a read that failed are never
// remembered. What comes back is shared between callers: read it, never write it.
var (
	settingsReads = recordMemo[map[string]any]{}
	installReads  = recordMemo[map[string][]claudeplugin.Install]{}
	knownReads    = recordMemo[map[string]claudeplugin.KnownMarketplace]{}
	nameReads     = recordMemo[map[string]bool]{}
	// editReads holds an edit's base bytes; each caller decodes its own document.
	editReads = recordMemo[[]byte]{}
)

type recordMemo[T any] struct {
	mutex sync.Mutex
	held  map[string]heldRecord[T]
}

type heldRecord[T any] struct {
	info  fs.FileInfo
	value T
}

func (memo *recordMemo[T]) read(path string, load func() (T, error)) (T, error) {
	info, err := os.Stat(path)
	if err != nil {
		return load() // absent or unreachable: the reader says which
	}
	memo.mutex.Lock()
	defer memo.mutex.Unlock()
	if held, ok := memo.held[path]; ok && os.SameFile(held.info, info) && held.info.Size() == info.Size() &&
		held.info.Mode() == info.Mode() && held.info.ModTime().Equal(info.ModTime()) {
		return held.value, nil
	}
	value, err := load()
	if err != nil {
		return value, err
	}
	if memo.held == nil {
		memo.held = map[string]heldRecord[T]{}
	}
	memo.held[path] = heldRecord[T]{info: info, value: value}
	return value, nil
}

// readClaudeSettings is claudeplugin.ReadSettings.
func readClaudeSettings(path string) (map[string]any, error) {
	return settingsReads.read(path, func() (map[string]any, error) { return claudeplugin.ReadSettings(path) })
}

// readClaudeInstalls is claudeplugin.ReadInstalls.
func readClaudeInstalls(configDir string) (map[string][]claudeplugin.Install, error) {
	path := filepath.Join(configDir, claudePlugins, "installed_plugins.json")
	return installReads.read(path, func() (map[string][]claudeplugin.Install, error) {
		return claudeplugin.ReadInstalls(configDir)
	})
}

// recordedMarketplaces is claudeplugin.ReadKnownMarketplaces.
func recordedMarketplaces(configDir string) (string, map[string]claudeplugin.KnownMarketplace, error) {
	path := filepath.Join(configDir, claudePlugins, "known_marketplaces.json")
	known, err := knownReads.read(path, func() (map[string]claudeplugin.KnownMarketplace, error) {
		_, known, err := claudeplugin.ReadKnownMarketplaces(configDir)
		return known, err
	})
	return path, known, err
}

// recordedMarketplaceNames is claudeplugin.KnownMarketplaceNames.
func recordedMarketplaceNames(configDir string) (map[string]bool, error) {
	path := filepath.Join(configDir, claudePlugins, "known_marketplaces.json")
	return nameReads.read(path, func() (map[string]bool, error) {
		return claudeplugin.KnownMarketplaceNames(configDir)
	})
}

// readSettingsForEdit reads path as an edit's base: its bytes, which the edit
// compares again before its rename, and its document; nil for both when the
// file is absent.
func readSettingsForEdit(path string) ([]byte, map[string]any, error) {
	raw, err := editReads.read(path, func() ([]byte, error) {
		raw, _, err := atomicfile.ReadRegular(path) // never blocks on a FIFO
		return raw, err
	})
	return decodeSettingsForEdit(path, raw, err)
}
