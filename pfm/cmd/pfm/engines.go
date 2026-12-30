package main

import (
	"github.com/rezzminator/professor/pfm/internal/action"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	claudeengine "github.com/rezzminator/professor/pfm/internal/engine/claude"
	codexengine "github.com/rezzminator/professor/pfm/internal/engine/codex"
	ompengine "github.com/rezzminator/professor/pfm/internal/engine/omp"
	opencodeengine "github.com/rezzminator/professor/pfm/internal/engine/opencode"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/stats"
)

// registerEngines is the single composition root for engine capabilities.
func registerEngines() {
	index.RegisterSource(pfmengine.Claude, claudeengine.Source{})
	index.RegisterSource(pfmengine.Codex, codexengine.Source{})
	index.RegisterSource(pfmengine.OpenCode, opencodeengine.Source{})
	index.RegisterSource(pfmengine.OMP, ompengine.Source{})

	spawn.RegisterLauncher(pfmengine.Claude)
	spawn.RegisterLauncher(pfmengine.Codex)
	spawn.RegisterLauncher(pfmengine.OMP)

	gather.RegisterMatcher(pfmengine.Claude, claudeengine.Matcher{})
	gather.RegisterMatcher(pfmengine.Codex, codexengine.Matcher{})
	gather.RegisterMatcher(pfmengine.OpenCode, opencodeengine.Matcher{})
	gather.RegisterMatcher(pfmengine.OMP, ompengine.Matcher{})

	stats.RegisterUsageSource(pfmengine.Claude, claudeengine.UsageSource{})
	stats.RegisterUsageSource(pfmengine.Codex, codexengine.UsageSource{})

	action.RegisterPlanner(pfmengine.Claude, claudeengine.HeadlessPlanner{})
	action.RegisterPlanner(pfmengine.Codex, codexengine.HeadlessPlanner{})
	action.RegisterPlanner(pfmengine.OpenCode, opencodeengine.HeadlessPlanner{})
	action.RegisterPlanner(pfmengine.OMP, ompengine.HeadlessPlanner{})
}

func init() { registerEngines() }

var engineCapabilityExceptions = map[pfmengine.ID]map[string]bool{
	// OpenCode has an index, process matcher and headless planner, but no
	// usage API or managed launcher.
	pfmengine.OpenCode: {indexCommand: true, "matcher": true, "headless": true},
	// omp has every capability but a usage source: its limits are those of the
	// providers it signs in to, and no single account's.
	pfmengine.OMP: {indexCommand: true, "launcher": true, "matcher": true, "headless": true},
}

func expectedEngineCapabilities(id pfmengine.ID, all []string) map[string]bool {
	if expected, ok := engineCapabilityExceptions[id]; ok {
		return expected
	}
	result := make(map[string]bool, len(all))
	for _, capability := range all {
		result[capability] = true
	}
	return result
}
