package paths

import "path/filepath"

// EnvCrosschatHome moves the crosschat plugin's own directory, for its launcher and for pfm alike.
const EnvCrosschatHome = "CROSSCHAT_HOME"

// EnvCrosschatChat is the chat crosschat started a process for.
const EnvCrosschatChat = "CROSSCHAT_CHAT"

// CrosschatBinary is the crosschat every caller runs: the stable link `make host-install` and the
// plugin's launcher keep at the installed version.
func CrosschatBinary(env Env, home string) string {
	root := env.Get(EnvCrosschatHome)
	if root == "" {
		root = filepath.Join(home, ".local", "share", "crosschat")
	}
	return filepath.Join(root, "bin", "crosschat")
}

// SeatLauncher is the program crosschat starts as the engine of every chat pfm launches, beside pfm's state.
func (values Values) SeatLauncher() string {
	return filepath.Join(filepath.Dir(values.StateDB), "seat-engine")
}
