//go:build e2e

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
)

// pfm's unit tests run against a fake that takes the flags chatrouter.Usage lists: held here equal to the real
// crosschat's, a flag it refuses fails them.
func TestTheFakeCrosschatTakesTheRealOnesFlagsE2E(t *testing.T) {
	binary := filepath.Join(filepath.Dir(os.Getenv(e2eMockEngineEnv)), "crosschat")
	help, err := exec.Command(binary, "help").Output()
	if err != nil {
		t.Fatalf("%s help: %v", binary, err)
	}
	if string(help) != chatrouter.Usage {
		t.Fatalf(
			"write `crosschat help` to pfm/internal/chatrouter/fake_crosschat_usage.txt; %s prints\n%s\nthe fake holds\n%s",
			binary,
			help,
			chatrouter.Usage,
		)
	}
}
