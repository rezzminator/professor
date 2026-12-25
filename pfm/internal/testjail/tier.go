package testjail

import (
	"fmt"
	"runtime/debug"
	"slices"
	"strings"
	"sync"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// binaryTier is what this test process is and what it was asked to run. No file of this package
// carries the jail, e2e or journey tag, so one build of it serves the test binaries of every tier.
type binaryTier struct {
	unitBinary bool   // built without the machine tiers' tags: it runs on any host (fence.go runsHere)
	unit       bool   // this run is the unit tier's: the unit net and the real-wait tripwire are armed
	tags       string // the build tags as recorded, for a run of the same package elsewhere (fence.go)
	err        error  // PFM_TEST_TIER holds no tier; Run refuses, and until it does the net stays armed
}

// machineTags are the build tags of the tiers whose tests may touch the machine.
var machineTags = []string{"jail", "e2e", "journey"}

// processTier is this process's tier, read once: a test that sets the variable changes nothing.
var processTier = sync.OnceValue(func() binaryTier {
	info, _ := debug.ReadBuildInfo() // nil when the binary carries none
	return readTier(info, paths.OSEnv{})
})

// readTier reads the tier from the build record's -tags and PFM_TEST_TIER. A binary with no record,
// or with one holding no setting at all, is a machine binary: it then refuses a host. PFM_TEST_TIER=unit
// runs a machine binary's unit half; it never makes a machine binary a unit one, so the run stays where
// admitted holds, nor a unit binary a machine one.
func readTier(info *debug.BuildInfo, env paths.Env) binaryTier {
	tier := binaryTier{unitBinary: info != nil && len(info.Settings) > 0}
	if info != nil {
		for _, setting := range info.Settings {
			if setting.Key != "-tags" {
				continue
			}
			tier.tags = setting.Value
			for _, tag := range strings.FieldsFunc(setting.Value, func(r rune) bool { return r == ',' || r == ' ' }) {
				if slices.Contains(machineTags, tag) {
					tier.unitBinary = false
				}
			}
		}
	}
	tier.unit = tier.unitBinary
	if value, set := env.Lookup(paths.EnvTestTier); set {
		tier.unit = true
		if value != paths.TestTierUnit {
			tier.err = fmt.Errorf("%s=%q REFUSED: only %q is a tier a run can ask for; unset, a binary runs the tier"+
				" its build tags say", paths.EnvTestTier, value, paths.TestTierUnit)
		}
	}
	return tier
}

// refuseUnitTier is the refusal of a helper that starts the real program in a unit-tier test, which
// may start none; nil in the machine tier.
func refuseUnitTier(unit bool, program, helper string) error {
	if !unit {
		return nil
	}
	return fmt.Errorf("UNIT-NET REFUSED start: %s (testjail.%s) — %s", program, helper, deps.UnitNetFixes)
}
