package testjail

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestFenceArgsDropHostPathFlags(t *testing.T) {
	got := fenceArgs([]string{
		"-test.run=^TestX$", "-test.testlogfile=/tmp/go-build1/testlog.txt", "-test.v=test2json",
		"-test.gocoverdir=/tmp/op/cover", "--test.coverprofile=c.out", "-test.timeout=10m0s", "-test.count=1",
	})
	want := []string{"-test.run=^TestX$", "-test.v=test2json", "-test.timeout=10m0s", "-test.count=1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fenceArgs = %q, want %q", got, want)
	}
}

// TestFenceCommandBuildsTheSameTier: built without the binary's own tags, the package holds none of the tests
// -test.run names and the run is green having run nothing.
func TestFenceCommandBuildsTheSameTier(t *testing.T) {
	for _, tc := range []struct {
		tags string
		args []string
		want string
	}{
		{
			"jail",
			[]string{"-test.run=^TestX$", "-test.testlogfile=/tmp/log"},
			"cd 'pfm/internal/x' && go test -count=1 -tags 'jail' . -args '-test.run=^TestX$'",
		},
		{"pfmfloor,jail", nil, "cd 'pfm/internal/x' && go test -count=1 -tags 'pfmfloor,jail' . -args"},
		{"", nil, "cd 'pfm/internal/x' && go test -count=1 . -args"},
	} {
		if got := fenceCommand("pfm/internal/x", tc.tags, tc.args); got != tc.want {
			t.Errorf("tags %q: %s, want %s", tc.tags, got, tc.want)
		}
	}
}

// TestGateAdmitsOnlyTheFence: a suite runs only where PFM_DEV_FENCE=1 meets the container marker,
// or on a GitHub-hosted runner. A host shell exporting PFM_DEV_FENCE (and PFM_STATE_DB) once ran a
// suite against the live pfm.db: the variable alone is refused, so Run re-runs the package in the
// fence and the exported store is never opened here.
func TestGateAdmitsOnlyTheFence(t *testing.T) {
	// This binary only runs where the guard let it in. The unit net has emptied the environment the guard
	// read, so a tagged binary's unit half (tier.go) cannot ask it again.
	if tier := processTier(); tier.unitBinary == tier.unit && !runsHere(tier.unitBinary, paths.OSEnv{}, fenceMarker) {
		t.Fatal("a test ran where its guard refuses it: the guard failed")
	}
	present := filepath.Join(t.TempDir(), "dockerenv")
	if err := os.WriteFile(present, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	absent := filepath.Join(t.TempDir(), "dockerenv")
	hosted := map[string]string{"GITHUB_ACTIONS": "true", "RUNNER_ENVIRONMENT": "github-hosted"}
	cases := []struct {
		name   string
		env    map[string]string
		marker string
		want   bool
	}{
		{"the fence: the variable inside a container", map[string]string{"PFM_DEV_FENCE": "1"}, present, true},
		{
			"a host shell exporting the fence variable and a store path",
			map[string]string{"PFM_DEV_FENCE": "1", "PFM_STATE_DB": filepath.Join(absent, "pfm.db")},
			absent, false,
		},
		{"a container without the variable", map[string]string{}, present, false},
		{"the variable set to another word", map[string]string{"PFM_DEV_FENCE": "true"}, present, false},
		{"a GitHub-hosted runner", hosted, absent, true},
		{
			"a self-hosted runner",
			map[string]string{"GITHUB_ACTIONS": "true", "RUNNER_ENVIRONMENT": "self-hosted"},
			absent, false,
		},
		{
			"a runner environment outside GitHub Actions",
			map[string]string{"RUNNER_ENVIRONMENT": "github-hosted"},
			absent,
			false,
		},
	}
	for _, tc := range cases {
		if got := admitted(&paths.MapEnv{Values: tc.env}, tc.marker); got != tc.want {
			t.Errorf("%s: admitted(%v, %s) = %v, want %v", tc.name, tc.env, tc.marker, got, tc.want)
		}
	}
}

// TestGuardRunsOnlyAUnitBinaryOffTheFence: a host with no fence marker and no hosted runner runs a
// unit binary, and nothing else; the fence runs every binary.
func TestGuardRunsOnlyAUnitBinaryOffTheFence(t *testing.T) {
	fence := filepath.Join(t.TempDir(), "dockerenv")
	if err := os.WriteFile(fence, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	host := filepath.Join(t.TempDir(), "dockerenv")
	inFence := map[string]string{"PFM_DEV_FENCE": "1"}
	cases := []struct {
		name   string
		unit   bool
		env    map[string]string
		marker string
		want   bool
	}{
		{"a unit binary on a host", true, map[string]string{}, host, true},
		{"a jail binary on a host", false, map[string]string{}, host, false},
		{"a jail binary in the fence", false, inFence, fence, true},
		{"a unit binary in the fence", true, inFence, fence, true},
	}
	for _, tc := range cases {
		if got := runsHere(tc.unit, &paths.MapEnv{Values: tc.env}, tc.marker); got != tc.want {
			t.Errorf(
				"%s: runsHere(unit=%v, %v, %s) = %v, want %v",
				tc.name,
				tc.unit,
				tc.env,
				tc.marker,
				got,
				tc.want,
			)
		}
	}
}

func TestChildOutputDropsOnlyTheCoverageSummary(t *testing.T) {
	for _, tc := range []struct{ name, output, want string }{
		{"uninstrumented", "--- FAIL: TestX (0.00s)\nFAIL\n", "--- FAIL: TestX (0.00s)\nFAIL\n"},
		{"coverage build", "--- FAIL: TestX (0.00s)\nFAIL\ncoverage: 4.1% of statements in ./...\n", "--- FAIL: TestX (0.00s)\nFAIL\n"},
		{"passing coverage build", "PASS\ncoverage: [no statements]\n", "PASS\n"},
		{"a word mid-line", "    x_test.go:9: coverage: 4.1% of statements\n", "    x_test.go:9: coverage: 4.1% of statements\n"},
		{"empty", "", ""},
	} {
		if got := ChildOutput([]byte(tc.output)); got != tc.want {
			t.Errorf("%s: ChildOutput(%q) = %q, want %q", tc.name, tc.output, got, tc.want)
		}
	}
}

func TestRunInFenceRefusesABinaryWithNoBuildRecord(t *testing.T) {
	t.Parallel()
	if code := runInFence(binaryTier{}); code != 1 {
		t.Errorf("code = %d, want 1", code)
	}
}
