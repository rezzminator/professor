package installer

import (
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// TestHarvesterBinaryPath: the path follows the launcher's own resolution.
func TestHarvesterBinaryPath(t *testing.T) {
	for _, test := range []struct{ name, value, want, wantErr string }{
		{"home", "", "/u/.local/share/harvester/bin/1.0/harvester", ""},
		{"HARVESTER_HOME", "/h", "/h/bin/1.0/harvester", ""},
		{"relative", "h", "", `HARVESTER_HOME must be absolute, as harvester's launcher requires: "h"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := harvesterBinaryPath(
				&paths.MapEnv{Values: map[string]string{"HARVESTER_HOME": test.value}},
				"/u",
				"1.0",
			)
			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			if got != test.want || gotErr != test.wantErr {
				t.Fatalf("got %q, %q want %q, %q", got, gotErr, test.want, test.wantErr)
			}
		})
	}
}
