package installer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
)

// harvester's MCP server on Codex and OpenCode, registered while Claude Code has the plugin enabled. Claude
// Code runs it from the plugin itself. Codex holds it in the installer-owned fence, OpenCode as the entry
// pfm's receipt records; a registration the user made by hand stands in its place.
// harvesterServer is what this install knows of harvester. enabled false takes pfm's entries back; argv
// nil beside enabled keeps them as they are, since what to write could not be told.
type harvesterServer struct {
	enabled bool
	argv    []string
	envVars []string
}

// planHarvesterServer reads whether Claude Code has harvester enabled and, when it does, what the other
// engines run. An error means it could not look, and then nothing pfm wrote is taken back.
func (installer *engine) planHarvesterServer() (harvesterServer, error) {
	keep := harvesterServer{enabled: true}
	dirs := slices.Clone(installer.options.RosterConfigDirs)
	for _, account := range installer.options.ClaudeAccounts {
		dirs = append(dirs, account.ConfigDir)
	}
	if installer.options.PrimaryConfigDir != "" {
		dirs = append([]string{installer.options.PrimaryConfigDir}, dirs...)
	}
	if len(dirs) == 0 {
		dirs = []string{installer.options.ConfigDir}
	}
	dir, id := "", ""
	for _, candidate := range dirs {
		if candidate == "" || id != "" {
			continue
		}
		settings, err := readClaudeSettings(filepath.Join(candidate, claudeSettingsName))
		if err != nil {
			return keep, fmt.Errorf("harvester: cannot tell whether Claude Code has it enabled: %w", err)
		}
		enabled, _ := settings[claudeEnabledPlugins].(map[string]any)
		for key := range enabled {
			if strings.HasPrefix(key, harvesterPlugin+"@") && enabled[key] == true && (id == "" || key < id) {
				dir, id = candidate, key
			}
		}
	}
	if id == "" {
		return harvesterServer{}, nil
	}
	installs, err := readClaudeInstalls(dir)
	if err != nil {
		return keep, fmt.Errorf("harvester: read its install record: %w", err)
	}
	if len(installs[id]) == 0 {
		installer.skip("harvester MCP server: " + id + " is enabled in Claude Code but not installed in " + dir)
		return keep, nil
	}
	return installer.harvesterCommand(userInstallPath(installs[id]))
}

// harvesterCommand is the stable link harvester's launcher keeps, which outlives an update, with the
// variables the plugin installed at source has Codex pass on. A link with no binary behind it gets one
// from the launcher.
func (installer *engine) harvesterCommand(source string) (harvesterServer, error) {
	keep := harvesterServer{enabled: true}
	manifest := filepath.Join(source, "mcp.json")
	raw, err := os.ReadFile(manifest)
	if err != nil {
		return keep, fmt.Errorf("harvester: read its Codex manifest: %w", err)
	}
	var declared struct {
		Servers map[string]struct {
			EnvVars []string `json:"env_vars"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &declared); err != nil {
		return keep, fmt.Errorf("harvester: decode %s: %w", manifest, err)
	}
	// The link sits beside the version directories, whatever the version.
	versioned, err := harvesterBinaryPath(installer.goPluginEnvironment(harvesterPlugin), installer.options.Home, "0")
	if err != nil {
		return keep, err
	}
	link := filepath.Join(filepath.Dir(filepath.Dir(versioned)), harvesterPlugin)
	server := harvesterServer{
		enabled: true,
		argv:    []string{link, mcpCommand},
		envVars: declared.Servers[harvesterPlugin].EnvVars,
	}
	if _, err := os.Stat(link); err == nil || !installer.apply {
		return server, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return keep, fmt.Errorf("harvester: inspect %s: %w", link, err)
	}
	launcher := filepath.Join(source, pluginServices[harvesterPlugin].launcher)
	command := pluginServiceCommand{installer: installer, ctx: context.Background(), name: harvesterPlugin}
	if _, err := command.run([]string{launcher, pluginLauncherArg}, "", pluginServiceLaunchTimeout); err != nil {
		return keep, fmt.Errorf("harvester: put its binary in place through %s: %w", launcher, err)
	}
	if _, err := os.Stat(link); err != nil {
		return keep, fmt.Errorf("harvester: %s left no binary: %w", launcher, err)
	}
	return server, installer.change("harvester binary put in place at "+link, nil)
}

// engineOnHost reports whether an engine is here: its binary on PATH, or the state it keeps once used, at
// marker. A lookup that failed is warned of and counts as absent, which adds nothing.
func (installer *engine) engineOnHost(binary, marker string) bool {
	_, err := installer.processRunner().LookPath(binary)
	if err == nil {
		return true
	}
	if !errors.Is(err, exec.ErrNotFound) {
		installer.warn("harvester MCP server: cannot look up "+binary+": "+err.Error(), err)
	}
	_, err = os.Stat(marker)
	return err == nil
}

// userInstallPath is the install path of a plugin's user-scope record, else of its first.
func userInstallPath(installs []claudeplugin.Install) string {
	path := installs[0].InstallPath
	for _, install := range installs {
		if install.Scope == "user" {
			path = install.InstallPath
		}
	}
	return path
}
