package accounts

import (
	"os"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	claudeengine "github.com/rezzminator/professor/pfm/internal/engine/claude"
	"github.com/rezzminator/professor/pfm/internal/stats"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// TestMain registers the Claude usage source as the pfm binary does.
func TestMain(m *testing.M) {
	stats.RegisterUsageSource(pfmengine.Claude, claudeengine.UsageSource{})
	os.Exit(testjail.Run(m))
}
