package paths

import (
	"path/filepath"
	"slices"
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// EnvCrosschatHome moves the crosschat plugin's own directory, for its launcher and for pfm alike.
const EnvCrosschatHome = "CROSSCHAT_HOME"

// EnvCrosschatChat is the chat crosschat started a process for.
const EnvCrosschatChat = "CROSSCHAT_CHAT"

// EnvCrosschatScreenThen names the file in which the engine of a Codex screen leaves the program crosschat's
// wrapper gives the pane to after it.
const EnvCrosschatScreenThen = "CROSSCHAT_SCREEN_THEN"

// CrosschatBinary is the crosschat every caller runs: the stable link `make host-install` and the
// plugin's launcher keep at the installed version.
func CrosschatBinary(env Env, home string) string {
	root := env.Get(EnvCrosschatHome)
	if root == "" {
		root = filepath.Join(home, ".local", "share", "crosschat")
	}
	return filepath.Join(root, "bin", "crosschat")
}

const seatLauncherName = "seat-engine"

// SeatLauncher is the program crosschat starts as the engine of every chat pfm launches, beside pfm's state.
func (values Values) SeatLauncher() string {
	return filepath.Join(filepath.Dir(values.StateDB), seatLauncherName)
}

// EngineLauncher is the program crosschat's settings name for engine (its long name), beside SeatLauncher.
func (values Values) EngineLauncher(engine string) string {
	return values.SeatLauncher() + "-" + engine
}

// IsEngineLauncher reports whether path is an EngineLauncher, of this state directory or an earlier one.
func IsEngineLauncher(path string) bool {
	name, found := strings.CutPrefix(filepath.Base(path), seatLauncherName+"-")
	return found && slices.ContainsFunc(pfmengine.All(), func(id pfmengine.ID) bool {
		return pfmengine.MustLookup(id).LongName == name
	})
}

// CrosschatSettings is crosschat's settings file, which it reads and pfm install writes its accounts into.
func CrosschatSettings(env Env, home string) string {
	root := env.Get("XDG_CONFIG_HOME")
	if root == "" {
		root = filepath.Join(home, ".config")
	}
	return filepath.Join(root, "crosschat", "settings.json")
}
