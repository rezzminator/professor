package config

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
)

func RegisteredMCPServers() []string {
	registered := productionMCPServers()
	names := make([]string, 0, len(registered))
	for name := range registered {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// SetMCPServer atomically changes one registered server in the machine file.
// Repeating an already-effective setting is a no-op.
func SetMCPServer(config Config, name string, enabled bool) (bool, error) {
	return writeMCPServer(config, name, enabled, false)
}

// SetMCPServerExplicit records an enabled flag even when its default already matches.
func SetMCPServerExplicit(config Config, name string, enabled bool) (bool, error) {
	return writeMCPServer(config, name, enabled, true)
}

func writeMCPServer(config Config, name string, enabled, explicit bool) (bool, error) {
	server, registered := config.MCPServers[name]
	if !registered {
		return false, fmt.Errorf("unknown MCP server %q", name)
	}
	if config.Path == "" {
		return false, NoConfigPathError(nil)
	}
	if server.Enabled == enabled && (!explicit || config.MCPServerSource(name) == SourceFile) {
		return false, nil
	}

	err := updateMachineFile(config, func(top map[string]json.RawMessage) error {
		mcpObject := make(map[string]json.RawMessage)
		if content := top["mcp"]; len(content) != 0 {
			if err := json.Unmarshal(content, &mcpObject); err != nil {
				return fmt.Errorf("decode config %s mcp for update: %w", config.Path, err)
			}
		}
		servers := make(map[string]json.RawMessage)
		if content := mcpObject["servers"]; len(content) != 0 {
			if err := json.Unmarshal(content, &servers); err != nil {
				return fmt.Errorf("decode config %s mcp.servers for update: %w", config.Path, err)
			}
		}
		serverContent, _ := json.Marshal(map[string]bool{jsonKeyEnabled: enabled})
		servers[name] = serverContent
		serversContent, _ := json.Marshal(servers)
		mcpObject["servers"] = serversContent
		mcpContent, _ := json.Marshal(mcpObject)
		top["mcp"] = mcpContent
		return nil
	})
	return err == nil, err
}

// updateMachineFile is the one read-edit-write of the machine file: edit changes its top-level keys,
// the version is stamped, and the whole file is replaced atomically. A file that does not exist yet
// starts empty.
func updateMachineFile(config Config, edit func(top map[string]json.RawMessage) error) error {
	if config.Path == "" {
		return NoConfigPathError(nil)
	}
	top := make(map[string]json.RawMessage)
	if config.Exists {
		content, err := os.ReadFile(config.Path)
		if err != nil {
			return fmt.Errorf("read config %s for update: %w", config.Path, err)
		}
		if err := json.Unmarshal(content, &top); err != nil {
			return configJSONError(config.Path, err)
		}
	}
	version, _ := json.Marshal(Version)
	top[keyVersion] = version
	if err := edit(top); err != nil {
		return err
	}
	content, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config %s: %w", config.Path, err)
	}
	content = append(content, '\n')
	return atomicfile.Write(config.Path, content, 0o600)
}
