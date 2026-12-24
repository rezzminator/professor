package installer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// A chat loads its plugins' hook modules and tools once, at its start: a
// refreshed or updated plugin reaches a new chat, while a chat already open keeps the code
// it loaded until its plugins reload. The professor plugin's reload signal is
// that reload for every open chat on the host: install writes it after
// refreshing a copy or updating a plugin, so an update reaches the chats it was run for.

// reloadSignalBy is the signal's "by": who asked, where a chat would name its session.
const reloadSignalBy = "pfm install"

// signalPluginReload writes the reload signal when this pass refreshed a plugin
// copy, updated a plugin from its marketplace or replaced a retired one. A failed write is a warning
// naming the manual reload: the new files are in place and every new chat runs them.
func (installer *engine) signalPluginReload(refreshed []string) {
	if len(refreshed) == 0 {
		return
	}
	path := paths.ProfessorReloadSignal(installer.options.Home)
	message := fmt.Sprintf("signal open chats to reload plugins (%s refreshed): write %s",
		strings.Join(refreshed, ", "), path)
	err := installer.change(message, func() error {
		content, err := json.Marshal(map[string]any{"at": installer.now().UnixMilli(), "by": reloadSignalBy})
		if err != nil {
			return fmt.Errorf("encode reload signal: %w", err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
		}
		return atomicfile.Write(path, append(content, '\n'), 0o644)
	})
	if err != nil {
		installer.warn("open chats keep their old plugin code until each runs /reload-plugins", err)
	}
}
