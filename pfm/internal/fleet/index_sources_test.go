package fleet

import (
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	claudeengine "github.com/rezzminator/professor/pfm/internal/engine/claude"
	codexengine "github.com/rezzminator/professor/pfm/internal/engine/codex"
	ompengine "github.com/rezzminator/professor/pfm/internal/engine/omp"
	opencodeengine "github.com/rezzminator/professor/pfm/internal/engine/opencode"
	"github.com/rezzminator/professor/pfm/internal/index"
)

// The composition root (cmd/pfm/engines.go) wires the engines in production;
// TestScanRecordsATransition runs a real Scan, so it needs every engine's
// source registered — an index pass refuses an engine it cannot index.
func init() {
	index.RegisterSource(pfmengine.Claude, claudeengine.Source{})
	index.RegisterSource(pfmengine.Codex, codexengine.Source{})
	index.RegisterSource(pfmengine.OpenCode, opencodeengine.Source{})
	index.RegisterSource(pfmengine.OMP, ompengine.Source{})
}
