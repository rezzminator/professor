package installer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

const (
	mcpOwnershipName = "mcp-ownership.json"
	mcpFenceBegin    = "# BEGIN pfm mcp_servers — installer-owned"
	mcpFenceEnd      = "# END pfm mcp_servers — installer-owned"
	mcpCommand       = "mcp"
	httpProtocol     = "http"
)

type mcpOwnership struct {
	OpenCodePending       map[string]map[string]any `json:"opencodePending,omitempty"`
	OpenCodeRegistrations map[string]map[string]any `json:"opencodeRegistrations,omitempty"`
}

func (installer *engine) mcpOwnershipPath() string {
	return filepath.Join(installer.managedRoot, mcpOwnershipName)
}

// wireMCP gives every Codex home crosschat's server, both other engines harvester's (harvester_mcp.go), and
// takes pfm's retired chat server out of every client; one that fails costs itself alone.
func (installer *engine) wireMCP() error {
	if installer.options.Mode == ModeUninstall {
		return errors.Join(installer.removeMCPCodeConfig(), installer.retireOpenCodeChatServer(),
			installer.wireOpenCodeHarvester(harvesterServer{}))
	}
	harvester, err := installer.planHarvesterServer()
	if err != nil {
		err = installer.fail(err)
	}
	return errors.Join(err, installer.writeMCPCodeConfig(harvester), installer.retireOpenCodeChatServer(),
		installer.wireOpenCodeHarvester(harvester))
}

func (installer *engine) writeMCPCodeConfig(harvester harvesterServer) error {
	// One unreadable or unparseable home costs itself alone.
	var failures []error
	for _, home := range installer.codexHomes() {
		if err := installer.writeMCPCodeConfigAt(filepath.Join(home, "config.toml"), harvester); err != nil {
			failures = append(failures, installer.fail(err))
		}
	}
	return errors.Join(failures...)
}

// codexMCPYield reads the hand-written view before any install step decodes
// the complete config. A matching manual table makes pfm yield its fenced
// registration; wireMCP uses the same view to preserve that table.
func (installer *engine) codexMCPYield(raw string) ([]string, map[string]any, string, error) {
	var lines []string
	if raw != "" {
		lines = strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
	}
	kept, err := stripPFMCodexLines(lines, installer.options.Home)
	if err != nil {
		return nil, nil, "", err
	}
	var foreign struct {
		Servers map[string]any `toml:"mcp_servers"`
	}
	if _, err := toml.Decode(strings.Join(kept, "\n"), &foreign); err != nil {
		return nil, nil, "", fmt.Errorf("parse unmanaged Codex MCP config: %w", err)
	}
	yielded := raw
	inside := false
	for _, line := range lines {
		switch line {
		case mcpFenceBegin:
			inside = true
		case mcpFenceEnd:
			inside = false
		default:
			if inside && strings.HasPrefix(line, "[mcp_servers.") && strings.HasSuffix(line, "]") {
				name := strings.TrimSuffix(strings.TrimPrefix(line, "[mcp_servers."), "]")
				if _, present := foreign.Servers[name]; present {
					yielded = strings.TrimRight(strings.Join(kept, "\n"), "\n") + "\n"
				}
			}
		}
	}
	return kept, foreign.Servers, yielded, nil
}

// stripPFMCodexLines removes every line pfm owns in a Codex config.toml: each
// paired installer fence with its body, every orphan fence marker, and a
// table of its own left outside a fence (its END line deleted by hand) whose
// whole body is one install wrote (codexServerBody, retiredCodexChatBody) — each with one blank line
// right after it, and only with no [mcp_servers.<key>.*] sub-table anywhere in
// the file. A run of blank lines a removal leaves collapses to one. Every other
// line — a hand-written table included — is returned byte-identical. Install
// strips with it, and doctor calls a Codex table pfm's only when it goes.
func stripPFMCodexLines(lines []string, home string) ([]string, error) {
	removed := make([]bool, len(lines))
	open := -1
	for index, line := range lines {
		switch line {
		case mcpFenceBegin:
			open = index
		case mcpFenceEnd:
			if open >= 0 {
				for inner := open; inner <= index; inner++ {
					removed[inner] = true
				}
				open = -1
			}
		}
	}
	for index, line := range lines {
		if line == mcpFenceBegin || line == mcpFenceEnd {
			removed[index] = true
		}
	}
	for name, encode := range map[string]func(string) ([]string, error){
		chatEnginePlugin: codexServerBody, retiredChatServer: retiredCodexChatBody,
	} {
		body, err := encode(home)
		if err != nil {
			return nil, fmt.Errorf("encode Codex MCP registration %s: %w", name, err)
		}
		removeExactCodexTable(lines, removed, name, body)
	}
	kept := make([]string, 0, len(lines))
	cut := false
	for index, line := range lines {
		if removed[index] {
			cut = true
			continue
		}
		blank := strings.TrimSpace(line) == ""
		if blank && cut && len(kept) > 0 && strings.TrimSpace(kept[len(kept)-1]) == "" {
			continue
		}
		if !blank {
			cut = false
		}
		kept = append(kept, line)
	}
	return kept, nil
}

// removeExactCodexTable marks removed every [mcp_servers.<name>] table not
// already removed whose non-blank body is exactly body, in order, and that has
// no sub-table, together with one blank line right after its last body line.
func removeExactCodexTable(lines []string, removed []bool, name string, body []string) {
	header := "[mcp_servers." + name + "]"
	for index, line := range lines {
		if removed[index] || line != header {
			continue
		}
		found := []int{}
		for next := index + 1; next < len(lines) && !isTOMLTableHeader(lines[next]); next++ {
			if !removed[next] && strings.TrimSpace(lines[next]) != "" {
				found = append(found, next)
			}
		}
		if len(found) != len(body) || hasTOMLSubTable(lines, removed, "mcp_servers."+name) {
			continue
		}
		exact := true
		for position, at := range found {
			exact = exact && lines[at] == body[position]
		}
		if !exact {
			continue
		}
		removed[index] = true
		for _, at := range found {
			removed[at] = true
		}
		if last := found[len(found)-1]; last+1 < len(lines) && !removed[last+1] &&
			strings.TrimSpace(lines[last+1]) == "" {
			removed[last+1] = true
		}
	}
}

func isTOMLTableHeader(line string) bool {
	return strings.HasPrefix(strings.TrimSpace(line), "[")
}

// hasTOMLSubTable is true when a line not already removed opens a sub-table of
// table ([table.x] or [[table.x]]): that sub-table is part of table's body.
func hasTOMLSubTable(lines []string, removed []bool, table string) bool {
	for index, line := range lines {
		trimmed := strings.TrimLeft(strings.TrimSpace(line), "[")
		if !removed[index] && isTOMLTableHeader(line) && strings.HasPrefix(trimmed, table+".") {
			return true
		}
	}
	return false
}

// OpenCodeConfigPath is the machine-scope JSONC registry OpenCode reads.
// OpenCode has one user config, unlike Codex's per-account TOML homes.
func OpenCodeConfigPath(home string) string {
	return filepath.Join(home, ".config", pfmengine.MustLookup(pfmengine.OpenCode).LongName, "opencode.jsonc")
}

func (installer *engine) loadMCPOwnership() (mcpOwnership, error) {
	return readMCPOwnership(installer.mcpOwnershipPath())
}

// readMCPOwnership reads the install's record of every MCP registration it
// wrote. A ledger that is not there records nothing yet and is no error; one
// that cannot be read or decoded names the failure, so no caller reads "could
// not look" as "pfm owns nothing here".
func readMCPOwnership(path string) (mcpOwnership, error) {
	ownership := mcpOwnership{}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ownership, nil
	}
	if err != nil {
		return ownership, fmt.Errorf("read MCP ownership %s: %w", path, err)
	}
	if err := json.Unmarshal(raw, &ownership); err != nil {
		return ownership, fmt.Errorf("decode MCP ownership %s: %w", path, err)
	}
	return ownership, nil
}

func (installer *engine) removeMCPCodeConfig() error {
	for _, home := range installer.codexHomes() {
		if err := installer.removeMCPCodeConfigAt(filepath.Join(home, "config.toml")); err != nil {
			return err
		}
	}
	return nil
}

func (installer *engine) removeMCPCodeConfigAt(path string) error {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read Codex MCP config for removal: %w", err)
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	kept, err := stripPFMCodexLines(lines, installer.options.Home)
	if err != nil {
		return fmt.Errorf("strip Codex MCP config %s: %w", path, err)
	}
	wanted := strings.TrimRight(strings.Join(kept, "\n"), "\n")
	if wanted != "" {
		wanted += "\n"
	}
	if wanted == string(raw) {
		return nil
	}
	return installer.changeMCPFile("rewrite "+path+" (remove pfm MCP registration)", path, raw, []byte(wanted), true)
}

func sameJSONValue(left, right any) bool {
	a, err := json.Marshal(left)
	if err != nil {
		return false
	}
	b, err := json.Marshal(right)
	return err == nil && bytes.Equal(a, b)
}
