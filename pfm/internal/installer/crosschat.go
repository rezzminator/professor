package installer

import (
	"bytes"
	"fmt"
	"io/fs"
	"maps"
	"slices"

	"github.com/rezzminator/professor/pfm/internal/agentlauncher"
	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/crosschatsettings"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// engineLauncherMode lets the user's own processes start a launcher, as chatrouter writes its own.
const engineLauncherMode fs.FileMode = 0o700

// CrosschatWiring is what makes the chats crosschat's tools start pfm's: its settings, naming pfm's accounts and
// launchers, and those launchers.
type CrosschatWiring struct {
	settings  crosschatsettings.Part
	launchers map[string][]byte // by path
}

// CrosschatWiringOf is the wiring of runtime's accounts, claudePrimary being the fleet's Claude account.
func CrosschatWiringOf(env paths.Env, runtime pfmconfig.Runtime, claudePrimary int) *CrosschatWiring {
	wiring := &CrosschatWiring{
		settings:  crosschatsettings.PartOf(env, runtime.Paths, runtime.Config, claudePrimary),
		launchers: map[string][]byte{},
	}
	pfm := agentlauncher.ExecTarget(runtime.Paths.Home)
	for name, path := range wiring.settings.Launchers() {
		if engine, err := pfmengine.Parse(name); err == nil {
			wiring.launchers[path] = chatrouter.EngineLauncher(pfm, runtime.Config, engine)
		}
	}
	return wiring
}

// Gaps are the files that differ from the wiring, each with what is wrong; an unreadable settings file is the error.
func (wiring *CrosschatWiring) Gaps() ([]string, error) {
	var gaps []string
	for _, path := range slices.Sorted(maps.Keys(wiring.launchers)) {
		if !sameFile(path, wiring.launchers[path], engineLauncherMode) {
			gaps = append(gaps, "the launcher "+path+" is missing or not what install writes")
		}
	}
	current, wanted, err := wiring.settings.Plan()
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(current, wanted) {
		gaps = append(gaps, wiring.settings.Path+" does not name pfm's accounts and launchers as they are now")
	}
	return gaps, nil
}

// Summary says what crosschat's settings hold of pfm's.
func (wiring *CrosschatWiring) Summary() string {
	return fmt.Sprintf("%s names %d accounts and %d launchers",
		wiring.settings.Path, wiring.settings.Homes(), len(wiring.launchers))
}

// wireCrosschat writes the launchers, then the settings that name them. Removing takes back the settings alone: a
// chat born through a launcher keeps it for life, and without pfm it runs the plain engine (chatrouter.EngineLauncher).
func (installer *engine) wireCrosschat(remove bool) error {
	wiring := installer.options.Crosschat
	if wiring == nil {
		return nil
	}
	if remove {
		return installer.syncCrosschatSettings(wiring.settings.Without())
	}
	for _, path := range slices.Sorted(maps.Keys(wiring.launchers)) {
		content := wiring.launchers[path]
		if sameFile(path, content, engineLauncherMode) {
			installer.ok(path)
			continue
		}
		if err := installer.change("write "+path, func() error {
			return atomicfile.Write(path, content, engineLauncherMode)
		}); err != nil {
			return installer.fail(fmt.Errorf("write crosschat's launcher %s: %w", path, err))
		}
	}
	return installer.syncCrosschatSettings(wiring.settings)
}

func (installer *engine) syncCrosschatSettings(part crosschatsettings.Part) error {
	current, wanted, err := part.Plan()
	switch {
	case err != nil:
		return installer.fail(fmt.Errorf("%w — repair it, then run pfm install --yes", err))
	case bytes.Equal(current, wanted):
		if current != nil {
			installer.ok(part.Path)
		}
		return nil
	}
	message := "write pfm's accounts and launchers in " + part.Path
	if wanted == nil {
		message = "remove " + part.Path
	}
	if err := installer.change(message, func() error {
		_, err := part.Sync()
		return err
	}); err != nil {
		return installer.fail(err)
	}
	return nil
}
