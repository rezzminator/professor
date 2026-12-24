//go:build jail

package clock_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// floorProbe prints the bound a build gives a millisecond; the build sees it as a package of this one
// through -overlay, so no probe source sits in the tree.
const floorProbe = `package main

import (
	"fmt"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
)

func main() { fmt.Println(clock.Bound(time.Millisecond)) }
`

// The floor is a build's property, set before any test code can run, so each build is compiled and run.
func TestBoundFloorOfABuild(t *testing.T) {
	dir := t.TempDir()
	source, overlay := filepath.Join(dir, "main.go"), filepath.Join(dir, "overlay.json")
	target, err := filepath.Abs("floorprobe/main.go")
	if err != nil {
		t.Fatal(err)
	}
	replaced, err := json.Marshal(map[string]map[string]string{"Replace": {target: source}})
	if err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string][]byte{source: []byte(floorProbe), overlay: replaced} {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, build := range []struct {
		tags string
		runs []struct{ env, stdout, stderr string }
	}{
		{"", []struct{ env, stdout, stderr string }{{"1m", "1ms\n", ""}}},
		{"pfmfloor", []struct{ env, stdout, stderr string }{
			{"", "30m0s\n", ""},
			{"1m", "1m0s\n", ""},
			{"5", "", `PFM_TEST_BOUND_FLOOR="5": time: missing unit`},
		}},
	} {
		binary := filepath.Join(dir, "floor"+build.tags)
		if err := testjail.GoBuild(
			"../..", binary, "./internal/clock/floorprobe", "-overlay", overlay, "-tags", build.tags,
		); err != nil {
			t.Fatal(err)
		}
		for _, run := range build.runs {
			result, err := (deps.RealRunner{}).Run(context.Background(), []string{binary}, deps.RunOptions{
				Env: []string{paths.EnvTestBoundFloor + "=" + run.env},
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := string(result.Stdout); got != run.stdout {
				t.Errorf("tags %q, floor %q: stdout = %q, want %q", build.tags, run.env, got, run.stdout)
			}
			if got := string(result.Stderr); (run.stderr == "") != (got == "") || !strings.Contains(got, run.stderr) {
				t.Errorf("tags %q, floor %q: stderr = %q, want %q", build.tags, run.env, got, run.stderr)
			}
		}
	}
}
