package installer

import (
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// TestCallmeterBinaryPath: the path follows the wrapper's own resolution.
func TestCallmeterBinaryPath(t *testing.T) {
	for _, test := range []struct {
		name   string
		values map[string]string
		want   string
	}{
		{"CALLMETER_HOME", map[string]string{"CALLMETER_HOME": "/cm", "XDG_STATE_HOME": "/state"}, "/cm/bin/1.0/callmeter"},
		{"absolute XDG_STATE_HOME", map[string]string{"XDG_STATE_HOME": "/state"}, "/state/callmeter/bin/1.0/callmeter"},
		{"relative XDG_STATE_HOME is ignored", map[string]string{"XDG_STATE_HOME": "state"}, "/u/.local/state/callmeter/bin/1.0/callmeter"},
		{"home", nil, "/u/.local/state/callmeter/bin/1.0/callmeter"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := callmeterBinaryPath(&paths.MapEnv{Values: test.values}, "/u", "1.0")
			if err != nil || got != test.want {
				t.Fatalf("got %q, %v want %q", got, err, test.want)
			}
		})
	}
}
