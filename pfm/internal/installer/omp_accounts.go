package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// ompSharedEntries are what every omp account links from account 1's agent
// directory: the chats and what they point into, archived ones too, since omp's
// cleanup drops the blobs no chat it can see names; then the settings and the
// look. agent.db stays each account's own: it holds the login.
var ompSharedEntries = []StoreEntry{
	{Name: "sessions", Dir: true},
	{Name: "archive", Dir: true},
	{Name: "blobs", Dir: true},
	{Name: "terminal-sessions", Dir: true},
	{Name: "custom-session-files", Dir: true},
	{Name: "extensions", Dir: true},
	{Name: globalCommandsRegistry, Dir: true},
	{Name: "themes", Dir: true},
	{Name: "config.yml"}, // linked before it exists too: omp writes through the link
}

// ompOptionalEntries are the user's own additions, linked once account 1 has them.
var ompOptionalEntries = strings.Fields(`
	APPEND_SYSTEM.md SYSTEM.md SYSTEM_TEMPLATE.md PERSONALITY.md RULES.md AGENTS.md
	keybindings.yml keybindings.json models.yml mcp.json ssh.json
	agents skills rules prompts instructions hooks tools modules memories
`)

// ompLinks is the state of each entry home is to link from store, account 1's
// agent directory; an optional one store lacks is left out.
func ompLinks(store, home string) []LinkState {
	base := paths.PhysicalPath(home)
	links := make([]LinkState, 0, len(ompSharedEntries)+len(ompOptionalEntries))
	for _, entry := range ompSharedEntries {
		links = append(links, InspectAccountLink(store, base, filepath.Join(home, entry.Name), entry.Name))
	}
	for _, name := range ompOptionalEntries {
		if _, err := os.Stat(filepath.Join(store, name)); err == nil {
			links = append(links, InspectAccountLink(store, base, filepath.Join(home, name), name))
		}
	}
	return links
}

// OMPApart names the entries home does not share with store, account 1's agent
// directory; none for store itself.
func OMPApart(store, home string) []string {
	if paths.PhysicalPath(store) == paths.PhysicalPath(home) {
		return nil
	}
	var apart []string
	for _, link := range ompLinks(store, home) {
		if link.State != "ok" {
			apart = append(apart, link.Entry)
		}
	}
	return apart
}

// wireOMPAccounts makes the agent directory of each omp account beside account
// 1 and links ompSharedEntries into it, so an account is a login of its own
// over one set of chats and settings. What a user put there themselves stays.
func (installer *engine) wireOMPAccounts() error {
	homes := installer.options.OMPHomes
	if len(homes) < 2 {
		return nil
	}
	store := homes[0]
	for _, entry := range ompSharedEntries {
		if !entry.Dir {
			continue
		}
		if err := installer.ensureOMPDir(filepath.Join(store, entry.Name)); err != nil {
			return err
		}
	}
	var failed error
	for _, home := range homes[1:] {
		if paths.PhysicalPath(home) == paths.PhysicalPath(store) {
			installer.skip(fmt.Sprintf("omp home %s is %s itself: one login for both accounts", home, store))
			continue
		}
		if err := installer.ensureOMPDir(home); err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		for _, link := range ompLinks(store, home) {
			failed = errors.Join(failed, installer.linkOMPEntry(filepath.Join(store, link.Entry), link))
		}
	}
	return failed
}

func (installer *engine) ensureOMPDir(path string) error {
	info, err := os.Stat(path)
	switch {
	case err == nil && info.IsDir():
		return nil
	case err == nil:
		return fmt.Errorf("omp directory %s is a file", path)
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("inspect omp directory %s: %w", path, err)
	}
	return installer.change("create "+path, func() error { return os.MkdirAll(path, 0o700) })
}

// linkOMPEntry links one entry to target. An empty directory, which omp leaves
// in a home it ran in once, gives way; anything else of the user's stays.
func (installer *engine) linkOMPEntry(target string, link LinkState) error {
	switch link.State {
	case "ok":
		installer.ok(link.Path)
		return nil
	case string(HostOverlayMissing):
		return installer.change(fmt.Sprintf("link %s -> %s", link.Path, target), func() error {
			return os.Symlink(target, link.Path)
		})
	case stateReal:
		if entries, err := os.ReadDir(link.Path); err == nil && len(entries) == 0 {
			return installer.change(fmt.Sprintf("link %s -> %s (was an empty dir)", link.Path, target), func() error {
				if err := os.Remove(link.Path); err != nil {
					return err
				}
				return os.Symlink(target, link.Path)
			})
		}
		installer.skip(fmt.Sprintf("%s has content of its own: kept, not shared with %s", link.Path, target))
		return nil
	case stateUnreadable:
		return fmt.Errorf("inspect omp entry %s: %w", link.Path, link.Err)
	}
	installer.skip(fmt.Sprintf("%s links to %s: kept, not shared with %s", link.Path, link.Target, target))
	return nil
}

// ompHomesDistinct is homes less each whose entry is an earlier one's, by a link.
func ompHomesDistinct(homes []string, entry string) []string {
	var seen, distinct []string
	for _, home := range homes {
		path := paths.PhysicalPath(filepath.Join(home, entry))
		if !slices.Contains(seen, path) {
			seen, distinct = append(seen, path), append(distinct, home)
		}
	}
	return distinct
}

func ompSettingsPath(home string) string {
	return paths.PhysicalPath(filepath.Join(home, "config.yml"))
}

// OMPSettingsHomes is homes less each whose settings are an earlier one's.
func OMPSettingsHomes(homes []string) []string { return ompHomesDistinct(homes, "config.yml") }

// ompHomesPresent are the omp homes on disk: omp cannot be asked about one that
// a preview only plans, or that an uninstall never saw made.
func (installer *engine) ompHomesPresent() []string {
	homes := make([]string, 0, len(installer.options.OMPHomes))
	for index, home := range installer.options.OMPHomes {
		if _, err := os.Stat(home); index > 0 && errors.Is(err, fs.ErrNotExist) {
			continue
		}
		homes = append(homes, home)
	}
	return homes
}
