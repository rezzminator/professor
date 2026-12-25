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

// floorProbe prints the bound a build gives a millisecond, then the one it gives a call to each of two
// servers; the build sees it as a package of this one
// through -overlay, so no probe source sits in the tree.
const floorProbe = `package main

import (
	"fmt"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
)

func main() {
	fmt.Println(clock.Bound(time.Millisecond),
		clock.BoundTo("/t/stopped", time.Millisecond), clock.BoundTo("/t/healthy", time.Millisecond),
		clock.BoundTo("/t/stopped-too", time.Millisecond), clock.BoundTo("", time.Millisecond))
}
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
	const link = "-X github.com/rezzminator/professor/pfm/internal/clock.boundFloorText=1h"
	for _, build := range []struct {
		name, tags, ldflags string
		runs                []struct{ env, stdout, stderr string }
	}{
		{"released", "", "", []struct{ env, stdout, stderr string }{
			{"", "1ms 1ms 1ms 1ms 1ms\n", ""},
			{"/t/stopped", "1ms 1ms 1ms 1ms 1ms\n", ""},
		}},
		{"linked", "", link, []struct{ env, stdout, stderr string }{
			{"", "1h0m0s 1h0m0s 1h0m0s 1h0m0s 1h0m0s\n", ""},
			{"/t/stopped", "1h0m0s 1ms 1h0m0s 1h0m0s 1h0m0s\n", ""},
		}},
		{"linked, not a duration", "", link + "x", []struct{ env, stdout, stderr string }{
			{"", "", `boundFloorText="1hx": time: unknown unit`},
		}},
		{"journey", "pfmfloor", "", []struct{ env, stdout, stderr string }{
			{"", "30m0s 30m0s 30m0s 30m0s 30m0s\n", ""},
			{"/t/stopped", "30m0s 1ms 30m0s 30m0s 30m0s\n", ""},
		}},
	} {
		binary := filepath.Join(dir, strings.ReplaceAll(build.name, " ", "-"))
		if err := testjail.GoBuild(
			"../..", binary, "./internal/clock/floorprobe",
			"-overlay", overlay, "-tags", build.tags, "-ldflags", build.ldflags,
		); err != nil {
			t.Fatal(err)
		}
		for _, run := range build.runs {
			result, err := (deps.RealRunner{}).Run(context.Background(), []string{binary}, deps.RunOptions{
				Env: []string{paths.EnvTestBoundExact + "=" + run.env},
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := string(result.Stdout); got != run.stdout {
				t.Errorf("%s, exact socket %q: stdout = %q, want %q", build.name, run.env, got, run.stdout)
			}
			if got := string(result.Stderr); (run.stderr == "") != (got == "") || !strings.Contains(got, run.stderr) {
				t.Errorf("%s, exact socket %q: stderr = %q, want %q", build.name, run.env, got, run.stderr)
			}
		}
	}
}
