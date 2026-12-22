package paths

import "path/filepath"

// ProfessorReloadSignal is the professor plugin's reload signal under home
// (reloadSignalPath in its src/reload.ts): every open chat running that plugin
// reloads its plugins once this file's "at" is newer than its last plugin load.
func ProfessorReloadSignal(home string) string {
	return filepath.Join(home, ".local", "state", "professor", "reload.json")
}
