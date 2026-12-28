package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/BurntSushi/toml"
)

// The states of crosschat's server in one Codex home: absent, the table install
// writes, one the user wrote, or unreadable, so doctor cannot mistake a failed
// look for an answer.
const (
	MCPClientAbsent              = "absent"
	MCPClientPFM                 = "pfm"
	MCPClientPlugin              = "plugin" // the engine's own plugin registers the server
	MCPClientForeignRegistration = "foreign-registration"
	MCPClientUnreadable          = "unreadable"
)

// InspectCodexCrosschat classifies crosschat's table in the Codex config.toml at
// path. It is pfm's only when install's own strip takes it out (stripPFMCodexLines):
// one that strip keeps is not pfm's to reinstall away.
func InspectCodexCrosschat(path, home string) (state string, err error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return MCPClientAbsent, nil
	}
	if err != nil {
		return MCPClientUnreadable, fmt.Errorf("read %s: %w", path, err)
	}
	present, err := codexServerPresent(string(raw))
	if err != nil {
		return MCPClientUnreadable, fmt.Errorf("parse %s: %w", path, err)
	}
	if !present {
		registered, err := codexPluginEnabled(string(raw), chatEnginePlugin)
		if err != nil {
			return MCPClientUnreadable, fmt.Errorf("%s: %w", path, err)
		}
		if registered {
			return MCPClientPlugin, nil
		}
		return MCPClientAbsent, nil
	}
	kept, err := stripPFMCodexLines(strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n"), home)
	if err != nil {
		return MCPClientUnreadable, fmt.Errorf("strip pfm's Codex MCP table for %s: %w", path, err)
	}
	foreign, err := codexServerPresent(strings.Join(kept, "\n"))
	if err != nil {
		return MCPClientUnreadable, fmt.Errorf("parse %s without pfm's lines: %w", path, err)
	}
	if foreign {
		return MCPClientForeignRegistration, nil
	}
	return MCPClientPFM, nil
}

func codexServerPresent(content string) (bool, error) {
	var document struct {
		Servers map[string]any `toml:"mcp_servers"`
	}
	if _, err := toml.Decode(content, &document); err != nil {
		return false, err
	}
	_, present := document.Servers[chatEnginePlugin]
	return present, nil
}
