package testjail

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// TestReadTier is the tier decision over every build record and every PFM_TEST_TIER: a tag of the
// machine tiers makes a machine binary, a missing record too (fail closed); the variable turns a
// machine binary into the unit tier and nothing else, and off the fence it never lets one run.
func TestReadTier(t *testing.T) {
	const refused = ` REFUSED: only "unit" is a tier a run can ask for; unset, a binary runs the tier its build tags say`
	record := func(tags string) *debug.BuildInfo {
		return &debug.BuildInfo{
			Settings: []debug.BuildSetting{{Key: "-compiler", Value: "gc"}, {Key: "-tags", Value: tags}},
		}
	}
	untagged := &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "-compiler", Value: "gc"}}}
	unset := map[string]string{}
	ask := func(value string) map[string]string { return map[string]string{"PFM_TEST_TIER": value} }
	host := &paths.MapEnv{Values: map[string]string{}}
	absent := filepath.Join(t.TempDir(), "dockerenv")
	for _, tc := range []struct {
		name string
		info *debug.BuildInfo
		env  map[string]string
		want string
	}{
		{"no tag", untagged, unset, "unit binary, unit tier, on a host true, err <nil>"},
		{"another tag", record("pfmfloor"), unset, "unit binary, unit tier, on a host true, err <nil>"},
		{"a tag that only contains the word", record("nojail,jailed"), unset, "unit binary, unit tier, on a host true, err <nil>"},
		{"jail", record("jail"), unset, "machine binary, machine tier, on a host false, err <nil>"},
		{"e2e", record("e2e"), unset, "machine binary, machine tier, on a host false, err <nil>"},
		{"journey", record("journey"), unset, "machine binary, machine tier, on a host false, err <nil>"},
		{"jail among others", record("pfmfloor,jail"), unset, "machine binary, machine tier, on a host false, err <nil>"},
		{"the older space-separated list", record("e2e jail"), unset, "machine binary, machine tier, on a host false, err <nil>"},
		{"no build record", nil, unset, "machine binary, machine tier, on a host false, err <nil>"},
		{"a build record without one setting", &debug.BuildInfo{}, unset, "machine binary, machine tier, on a host false, err <nil>"},
		{"jail asked for the unit tier", record("jail"), ask("unit"), "machine binary, unit tier, on a host false, err <nil>"},
		{"no build record asked for the unit tier", nil, ask("unit"), "machine binary, unit tier, on a host false, err <nil>"},
		{"no tag asked for the unit tier", untagged, ask("unit"), "unit binary, unit tier, on a host true, err <nil>"},
		{
			"no tag asked for the machine tier", untagged, ask("machine"),
			`unit binary, unit tier, on a host true, err PFM_TEST_TIER="machine"` + refused,
		},
		{"jail asked for jail", record("jail"), ask("jail"), `machine binary, unit tier, on a host false, err PFM_TEST_TIER="jail"` + refused},
		{"another case", record("jail"), ask("Unit"), `machine binary, unit tier, on a host false, err PFM_TEST_TIER="Unit"` + refused},
		{"set to nothing", record("jail"), ask(""), `machine binary, unit tier, on a host false, err PFM_TEST_TIER=""` + refused},
	} {
		got := readTier(tc.info, &paths.MapEnv{Values: tc.env})
		text := fmt.Sprintf(
			"%s binary, %s tier, on a host %v, err %v",
			map[bool]string{true: "unit", false: "machine"}[got.unitBinary],
			map[bool]string{true: "unit", false: "machine"}[got.unit],
			runsHere(got.unitBinary, host, absent),
			got.err,
		)
		if text != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.name, text, tc.want)
		}
		tags := ""
		if tc.info != nil && len(tc.info.Settings) > 1 {
			tags = tc.info.Settings[1].Value
		}
		if got.tags != tags {
			t.Errorf("%s: tags %q, want %q", tc.name, got.tags, tags)
		}
	}
}

// TestThisProcessRunsTheTierItWasAsked: the tier of this very binary, read from its own build record
// and environment, is the one the net was laid by: the unit tier's PATH is the net's empty directory.
func TestThisProcessRunsTheTierItWasAsked(t *testing.T) {
	info, ok := debug.ReadBuildInfo()
	if !ok || len(info.Settings) == 0 {
		t.Fatalf("this test binary's build record = %+v, %v; want one with its settings", info, ok)
	}
	if got, want := filepath.Base(os.Getenv("PATH")) == "PATH", UnitNetArmed(); got != want {
		t.Fatalf("PATH %q is the unit net's = %v, UnitNetArmed() = %v, want them equal", os.Getenv("PATH"), got, want)
	}
}

// TestOnlyTheUnitTierArmsTheRealWaitTripwire: unarmed, PFM_TEST_REAL_WAIT set or not, none is
// installed; realwait_test.go holds the armed one.
func TestOnlyTheUnitTierArmsTheRealWaitTripwire(t *testing.T) {
	t.Setenv(realWaitEnv, t.TempDir())
	if wire := armRealWait(false); wire != nil {
		t.Fatalf("armRealWait(false) = %+v, want nil", wire)
	}
}

// TestRefuseUnitTier: the refusal of a helper that starts a real program names the program and the
// helper in the unit tier, and is nil in the machine tier.
func TestRefuseUnitTier(t *testing.T) {
	want := "UNIT-NET REFUSED start: tmux (testjail.TmuxServer) — a unit test starts no process: fake it at the caller's" +
		" runner seam (deps.FakeRunner), or move the test to a _jail_test.go file"
	if err := refuseUnitTier(true, "tmux", "TmuxServer"); err == nil || err.Error() != want {
		t.Errorf("refuseUnitTier in the unit tier = %v, want %q", err, want)
	}
	if err := refuseUnitTier(false, "tmux", "TmuxServer"); err != nil {
		t.Errorf("refuseUnitTier in the machine tier = %v, want nil", err)
	}
}
