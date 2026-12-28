package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
)

func validateThirdParty(path string, entries map[string]json.RawMessage) error {
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		entry := bytes.TrimSpace(entries[name])
		if !json.Valid(entry) || len(entry) == 0 || entry[0] != '{' {
			return fmt.Errorf(
				"config %s: mcp.thirdParty.%s must be a JSON object (a Claude mcpServers entry)",
				path,
				name,
			)
		}
	}
	return nil
}
