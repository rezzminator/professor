package installer

import (
	"bytes"
	"testing"
)

// TestOMPDefaultKeepsTheUsersOwnChoice: a value the user set, an empty map
// included, survives install and uninstall.
func TestOMPDefaultKeepsTheUsersOwnChoice(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	for name, own := range map[string]map[string]any{"none": {}, "one": {"scout": "long"}} {
		for _, mode := range []Mode{ModeApply, ModeUninstall} {
			runner := &ompSettingsRunner{home: home, values: map[string]any{ompAgentCache.key: own}}
			e := &engine{
				apply:   true,
				options: Options{Mode: mode, Home: home, ProcessRunner: runner, Stdout: &bytes.Buffer{}},
			}
			if err := e.wireOMPDefault(t.Context(), home, ompAgentCache); err != nil {
				t.Fatal(err)
			}
			if got, ok := runner.values[ompAgentCache.key].(map[string]any); !ok || len(got) != len(own) {
				t.Fatalf("%s, mode %v: %v, want the user's %v", name, mode, runner.values[ompAgentCache.key], own)
			}
		}
	}
}
