package installer

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
)

// retiredDevCopy is id's copy in the local professor marketplace a checkout
// host installs from (professorDevMarketplace) and that marketplace's
// manifest; both "" for an id of another marketplace or with no home.
func retiredDevCopy(home, id string) (copyPath, manifestPath string) {
	name, marketplace, _ := strings.Cut(id, "@") // validated by retired.ParseLists
	if home == "" || marketplace != pfmconfig.ProfessorMarketplace {
		return "", ""
	}
	root := professorDevMarketplace(home)
	return filepath.Join(root, "plugins", name), filepath.Join(root, ".claude-plugin", "marketplace.json")
}

// devManifestListing reads the local professor marketplace's manifest at path
// and reports whether it lists name. One that is absent, does not parse or
// names another marketplace lists nothing pfm retires: ensureClaudePluginCopy
// rewrites such a one whole. A read that fails is an error, never an answer.
func devManifestListing(path, name string) (claudeplugin.Marketplace, bool, error) {
	var manifest claudeplugin.Marketplace
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return manifest, false, nil
	}
	if err != nil {
		return manifest, false, fmt.Errorf("read %s: %w", path, err)
	}
	if json.Unmarshal(raw, &manifest) != nil || manifest.Name != pfmconfig.ProfessorMarketplace {
		return manifest, false, nil
	}
	listed := slices.ContainsFunc(manifest.Plugins, func(entry claudeplugin.MarketplaceEntry) bool {
		return entry.Name == name
	})
	return manifest, listed, nil
}

// retiredDevTraces names id's entry in the local professor marketplace's
// manifest ("plugins in {manifest}") and its copy there, each while it is
// there; what cannot be read is an error beside the traces found.
func retiredDevTraces(home, id string) ([]string, error) {
	copyPath, manifestPath := retiredDevCopy(home, id)
	if copyPath == "" {
		return nil, nil
	}
	var traces []string
	_, listed, failed := devManifestListing(manifestPath, retiredPluginName(id))
	if listed {
		traces = append(traces, "plugins in "+manifestPath)
	}
	if _, err := os.Lstat(copyPath); err == nil {
		traces = append(traces, copyPath)
	} else if !errors.Is(err, fs.ErrNotExist) {
		failed = errors.Join(failed, err) // the *PathError names copyPath
	}
	return traces, failed
}

// retireDevMarketplaceCopies drops each id's entry from the local professor
// marketplace's manifest, then removes its copy there, so Claude Code never
// reads a listed plugin whose folder is gone. An id that fails keeps its copy
// and costs no other id.
func (installer *engine) retireDevMarketplaceCopies(ids []string) error {
	var failed error
	for _, id := range ids {
		copyPath, manifestPath := retiredDevCopy(installer.options.Home, id)
		if copyPath == "" {
			continue
		}
		name := retiredPluginName(id)
		manifest, listed, err := devManifestListing(manifestPath, name)
		if err != nil {
			failed = errors.Join(failed, installer.fail(fmt.Errorf("claude plugins: retired plugin %s: %w", id, err)))
			continue
		}
		if listed {
			manifest.Plugins = slices.DeleteFunc(manifest.Plugins, func(entry claudeplugin.MarketplaceEntry) bool {
				return entry.Name == name
			})
			message := "remove " + name + " from plugins in " + manifestPath
			if err := installer.writeDevMarketplaceManifest(message, manifestPath, "", manifest); err != nil {
				failed = errors.Join(failed, installer.fail(fmt.Errorf("claude plugins: %s: %w", message, err)))
				continue
			}
		}
		if _, err := os.Lstat(copyPath); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			failed = errors.Join(failed, installer.fail(fmt.Errorf("claude plugins: retired plugin %s: %w", id, err)))
			continue
		}
		installer.markRemoved(copyPath)
		if err := installer.change("remove "+copyPath, func() error { return os.RemoveAll(copyPath) }); err != nil {
			failed = errors.Join(failed, installer.fail(fmt.Errorf("claude plugins: remove %s: %w", copyPath, err)))
		}
	}
	return failed
}
