package installer

import (
	"slices"
	"testing"
)

// Each unit that runs by itself is linked and enabled; one a config key turns on follows its key.
func TestUnitsAreManagedAndEnabled(t *testing.T) {
	t.Parallel()
	for unit, want := range map[string]struct {
		wants    string
		optional bool
	}{
		"pfm-name-sync.path":      {"default.target.wants", false},
		"pfm-name-sync.service":   {"", false},
		"pfm-name-sync.timer":     {"timers.target.wants", false},
		"pfm-schedule.service":    {"", false},
		"pfm-schedule.timer":      {"timers.target.wants", false},
		"pfm-statusline.service":  {"default.target.wants", false},
		"pfm-mcp.service":         {"default.target.wants", true},
		"pfm-chat-memory.service": {"default.target.wants", true},
	} {
		if always, optional := slices.Contains(
			unitNames,
			unit,
		), slices.Contains(
			optionalUnitNames,
			unit,
		); always == want.optional ||
			optional != want.optional {
			t.Errorf(
				"%s is always installed %t, by its key %t; want by its key %t",
				unit,
				always,
				optional,
				want.optional,
			)
		}
		wants := ""
		for _, enablement := range unitEnablements {
			if enablement.unit == unit {
				wants = enablement.wants
			}
		}
		if wants != want.wants {
			t.Errorf("%s is enabled under %q, want %q", unit, wants, want.wants)
		}
		for _, on := range []bool{false, true} {
			installer := &engine{options: Options{MCPEnabled: map[string]bool{chatName: on}}}
			if on {
				installer.options.ChatMemoryLimitGB = 1
			}
			if got := installer.unitWanted(unit); got != (on || !want.optional) {
				t.Errorf("%s wanted = %t with its key set %t", unit, got, on)
			}
		}
	}
}
