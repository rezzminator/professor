package installer

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

const (
	harvesterReceiptName = "opencode-harvester.json"
	openCodePluginKey    = "plugin"
	openCodeLocalServer  = "local" // an mcp entry's type: a stdio command
)

// harvesterReceipt is the OpenCode entry pfm wrote, by which it knows its own.
type harvesterReceipt struct {
	Config string         `json:"config"`
	Entry  map[string]any `json:"entry"`
}

// wireOpenCodeHarvester adds, updates or takes back OpenCode's mcp.harvester. An entry the receipt does
// not record is the user's, and so is a harvester folder in the plugin array, which registers the server.
func (installer *engine) wireOpenCodeHarvester(server harvesterServer) error {
	path := strings.TrimSpace(installer.options.OpenCodeConfigPath)
	if path == "" {
		return nil
	}
	receiptPath := filepath.Join(installer.managedRoot, harvesterReceiptName)
	var receipt harvesterReceipt
	raw, err := os.ReadFile(receiptPath)
	if err == nil {
		err = json.Unmarshal(raw, &receipt)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read the OpenCode harvester receipt %s: %w", receiptPath, err)
	}
	byHand := false
	if server.enabled { // nothing to register, so no other file of OpenCode's can stop install
		if byHand, err = openCodeHarvesterByHand(path); err != nil {
			return err
		}
	}
	path = physicalSettingsPath(path)
	original, existed, err := readMCPFile(path)
	if err != nil {
		return fmt.Errorf("read OpenCode MCP config %s: %w", path, err)
	}
	base := original
	if !existed {
		base = []byte("{}\n")
	}
	document, err := decodeJSONCObject(base)
	if err != nil {
		return fmt.Errorf("parse OpenCode config %s: %w", path, err)
	}
	servers, isObject := document[mcpCommand].(map[string]any)
	if !isObject && document[mcpCommand] != nil {
		return fmt.Errorf("parse OpenCode config %s: %s is not an object", path, mcpCommand)
	}
	current := servers[harvesterPlugin]
	ours := current != nil && receipt.Config == path && sameJSONValue(current, receipt.Entry)
	var wanted []byte
	switch {
	case !server.enabled || byHand:
		if !ours {
			return installer.dropHarvesterReceipt(receiptPath, receipt.Config == path)
		}
		top, err := parseJSONCObject(base, 0)
		if err != nil {
			return fmt.Errorf("plan OpenCode config %s: %w", path, err)
		}
		wanted, err = removeJSONCProperty(base, top.byName[mcpCommand].valueStart, harvesterPlugin)
		if err != nil {
			return fmt.Errorf("plan OpenCode config %s: %w", path, err)
		}
	case server.argv == nil || (current != nil && !ours):
		return nil
	default:
		descriptor := pfmengine.MustLookup(pfmengine.OpenCode)
		state := filepath.Join(installer.options.Home, ".local", "share", descriptor.LongName)
		if !installer.engineOnHost(descriptor.Binary, state) {
			return nil
		}
		entry := map[string]any{configTypeKey: openCodeLocalServer, configCommandKey: server.argv, "enabled": true}
		if ours && sameJSONValue(current, entry) {
			installer.ok(path + " harvester MCP server")
			return nil
		}
		wanted, err = withOpenCodeServer(base, servers != nil, harvesterPlugin, entry)
		if err != nil {
			return fmt.Errorf("plan OpenCode config %s: %w", path, err)
		}
		// The receipt goes first: one naming an entry never written is harmless.
		if installer.apply {
			encoded, err := json.Marshal(harvesterReceipt{Config: path, Entry: entry})
			if err != nil {
				return fmt.Errorf("encode the OpenCode harvester receipt: %w", err)
			}
			if err := os.MkdirAll(installer.managedRoot, 0o700); err != nil {
				return fmt.Errorf("create %s: %w", installer.managedRoot, err)
			}
			if err := atomicfile.Write(receiptPath, encoded, 0o600); err != nil {
				return fmt.Errorf("write the OpenCode harvester receipt %s: %w", receiptPath, err)
			}
		}
		return installer.changeMCPFile(changeDescription(path, existed), path, original, wanted, existed)
	}
	if err := installer.changeMCPFile(changeDescription(path, existed), path, original, wanted, existed); err != nil {
		return err
	}
	return installer.dropHarvesterReceipt(receiptPath, true)
}

func (installer *engine) dropHarvesterReceipt(path string, recorded bool) error {
	if !recorded {
		return nil
	}
	return installer.change("remove "+path, func() error { return os.Remove(path) })
}

// withOpenCodeServer is raw with mcp.{name} set to entry, every other byte kept.
func withOpenCodeServer(raw []byte, hasServers bool, name string, entry map[string]any) ([]byte, error) {
	var value any = entry
	key, start := name, 0
	if hasServers {
		top, err := parseJSONCObject(raw, 0)
		if err != nil {
			return nil, err
		}
		start = top.byName[mcpCommand].valueStart
	} else {
		key, value = mcpCommand, map[string]any{name: entry}
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return setJSONCProperty(raw, start, key, encoded)
}

// openCodeHarvesterByHand reports whether any of OpenCode's global configs, config and its siblings, loads
// a harvester folder as a plugin, or whether a sibling registers mcp.harvester itself.
func openCodeHarvesterByHand(config string) (bool, error) {
	for _, name := range []string{"config.json", "opencode.json", "opencode.jsonc"} {
		path := filepath.Join(filepath.Dir(config), name)
		raw, _, err := readMCPFile(path)
		if err != nil {
			return false, fmt.Errorf("read OpenCode config %s: %w", path, err)
		}
		if raw == nil {
			continue
		}
		document, err := decodeJSONCObject(raw)
		if err != nil {
			return false, fmt.Errorf("parse OpenCode config %s: %w", path, err)
		}
		servers, _ := document[mcpCommand].(map[string]any)
		if path != config && servers[harvesterPlugin] != nil {
			return true, nil
		}
		plugins, _ := document[openCodePluginKey].([]any)
		if slices.ContainsFunc(plugins, isHarvesterFolder) {
			return true, nil
		}
	}
	return false, nil
}

// isHarvesterFolder reports whether one entry of OpenCode's plugin array, a specifier or a [specifier,
// options] pair, is a path to a folder named harvester or to a file in one.
func isHarvesterFolder(entry any) bool {
	if pair, ok := entry.([]any); ok && len(pair) > 0 {
		entry = pair[0]
	}
	specifier, _ := entry.(string)
	specifier = strings.TrimPrefix(specifier, "file://")
	if !strings.HasPrefix(specifier, "/") && !strings.HasPrefix(specifier, ".") &&
		!strings.HasPrefix(specifier, "~") {
		return false
	}
	specifier = filepath.Clean(specifier)
	if filepath.Ext(specifier) != "" {
		specifier = filepath.Dir(specifier)
	}
	return filepath.Base(specifier) == harvesterPlugin
}
