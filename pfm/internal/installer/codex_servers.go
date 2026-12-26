package installer

import (
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// codexServerBody is the body pfm writes under a Codex [mcp_servers.<name>]
// table, as the TOML encoder renders it, so the writer and the strip agree byte
// for byte. A family's is `command = "<home>/.local/bin/pfm"` and `args =
// ["mcp", "serve", "--stdio", "--family", "<family>"]`. crosschat's is its own
// plugin's mcp.json: the server whose tools a Codex chat calls and whose waker
// hands it its mail; env_vars are the variables Codex passes on to it.
func codexServerBody(home, name string) ([]string, error) {
	values := []map[string]any{
		{configCommandKey: mcpFamilyBinary(home)}, {configArgsKey: mcpFamilyStdioArgs(name)},
	}
	if name == chatEnginePlugin {
		values = []map[string]any{
			{configCommandKey: paths.CrosschatBinary(paths.OSEnv{}, home)},
			{configArgsKey: []string{mcpCommand, "--engine", pfmengine.MustLookup(pfmengine.Codex).LongName}},
			{"env_vars": []string{
				"CROSSCHAT_STATE", paths.EnvCrosschatHome, "XDG_STATE_HOME", "PLUGIN_LOG_DIR", "CODEX_HOME",
			}},
		}
	}
	body := make([]string, 0, len(values))
	for _, value := range values {
		encoded, err := encodeCodexValues(value)
		if err != nil {
			return nil, err
		}
		body = append(body, strings.TrimSuffix(encoded, "\n"))
	}
	return body, nil
}
