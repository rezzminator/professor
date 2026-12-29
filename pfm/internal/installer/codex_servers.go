package installer

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// codexServerBody is the body pfm writes under Codex's [mcp_servers.crosschat]
// table, as the TOML encoder renders it, so the writer and the strip agree byte
// for byte. It is crosschat's own plugin's mcp.json: the server whose tools a
// Codex chat calls and whose waker hands it its mail; env_vars are the
// variables Codex passes on to it.
func codexServerBody(home string) ([]string, error) {
	return codexTableBody(
		map[string]any{configCommandKey: paths.CrosschatBinary(paths.OSEnv{}, home)},
		map[string]any{configArgsKey: []string{
			mcpCommand, "--engine", pfmengine.MustLookup(pfmengine.Codex).LongName,
		}},
		map[string]any{"env_vars": []string{
			"CROSSCHAT_STATE",
			paths.EnvCrosschatHome,
			"XDG_STATE_HOME",
			"XDG_CONFIG_HOME",
			"PLUGIN_LOG_DIR",
			"CODEX_HOME",
		}},
	)
}

// codexHarvesterBody is the body of Codex's [mcp_servers.harvester]: argv, and the variables Codex passes on.
func codexHarvesterBody(argv, envVars []string) ([]string, error) {
	return codexTableBody(
		map[string]any{configCommandKey: argv[0]},
		map[string]any{configArgsKey: argv[1:]},
		map[string]any{"env_vars": envVars},
	)
}

// codexPluginEnabled reports a Codex config that enables the plugin called name, of any marketplace: that plugin
// registers its own MCP server, so pfm writes none beside it.
func codexPluginEnabled(content, name string) (bool, error) {
	var document struct {
		Plugins map[string]struct {
			Enabled bool `toml:"enabled"`
		} `toml:"plugins"`
	}
	if _, err := toml.Decode(content, &document); err != nil {
		return false, fmt.Errorf("parse Codex plugins: %w", err)
	}
	for key, plugin := range document.Plugins {
		if strings.HasPrefix(key, name+"@") && plugin.Enabled {
			return true, nil
		}
	}
	return false, nil
}

// codexTableBody is one table's lines, a line per value in the order given.
func codexTableBody(values ...map[string]any) ([]string, error) {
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

func (installer *engine) writeMCPCodeConfigAt(path string, harvester harvesterServer) error {
	raw, existed, err := readMCPFile(path)
	if err != nil {
		return err
	}
	kept, foreign, _, err := installer.codexMCPYield(string(raw))
	if err != nil {
		return fmt.Errorf("read Codex MCP config %s: %w", path, err)
	}
	var fenced []string
	registered, err := codexPluginEnabled(strings.Join(kept, "\n"), chatEnginePlugin)
	if err != nil {
		return fmt.Errorf("read Codex MCP config %s: %w", path, err)
	}
	if registered {
		installer.skip(chatEnginePlugin + "'s Codex plugin registers its server in " + path)
	} else if _, present := foreign[chatEnginePlugin]; present {
		installer.skip("preserve conflicting manual MCP client " + chatEnginePlugin + " in " + path)
	} else {
		body, err := codexServerBody(installer.options.Home)
		if err != nil {
			return fmt.Errorf("encode Codex MCP registration %s: %w", chatEnginePlugin, err)
		}
		fenced = append([]string{"[mcp_servers." + chatEnginePlugin + "]"}, body...)
	}
	table, err := installer.codexHarvesterTable(harvester, filepath.Dir(path), string(raw), kept, foreign)
	if err != nil {
		return fmt.Errorf("read Codex MCP config %s: %w", path, err)
	}
	wantedLines := append([]string{}, kept...)
	if fenced = append(fenced, table...); len(fenced) > 0 {
		wantedLines = append(append(append(wantedLines, mcpFenceBegin), fenced...), mcpFenceEnd)
	}
	wanted := strings.TrimRight(strings.Join(wantedLines, "\n"), "\n") + "\n"
	if string(raw) == wanted {
		installer.ok(path + " wiring")
		return nil
	}
	return installer.changeMCPFile(changeDescription(path, existed), path, raw, []byte(wanted), existed)
}

// codexHarvesterTable is harvester's table inside the fence of the Codex config in home: none while
// harvester is disabled or the user registered it (kept, the file without pfm's lines), the one in raw
// while this install cannot tell what to write.
func (installer *engine) codexHarvesterTable(
	server harvesterServer, home, raw string, kept []string, foreign map[string]any,
) ([]string, error) {
	if !server.enabled {
		return nil, nil
	}
	if registered, err := codexPluginEnabled(strings.Join(kept, "\n"), harvesterPlugin); err != nil || registered {
		return nil, err
	}
	if _, present := foreign[harvesterPlugin]; present {
		return nil, nil
	}
	header := "[mcp_servers." + harvesterPlugin + "]"
	binary := installer.options.CodexBinary
	if binary == "" {
		binary = pfmengine.MustLookup(pfmengine.Codex).Binary
	}
	if server.argv == nil || !installer.engineOnHost(binary, filepath.Join(home, "auth.json")) {
		_, table, found := strings.Cut(raw, header+"\n")
		if !found {
			return nil, nil
		}
		table, _, _ = strings.Cut(table, mcpFenceEnd)
		table, _, _ = strings.Cut(table, "\n[")
		return append([]string{header}, strings.Split(strings.TrimRight(table, "\n"), "\n")...), nil
	}
	body, err := codexHarvesterBody(server.argv, server.envVars)
	if err != nil {
		return nil, fmt.Errorf("encode Codex MCP registration %s: %w", harvesterPlugin, err)
	}
	return append([]string{header}, body...), nil
}
