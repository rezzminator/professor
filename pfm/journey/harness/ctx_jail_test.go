//go:build jail

package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadReturnsBothStreamsAndTheExitCode(t *testing.T) {
	var got, torn Result
	argv := []string{"sh", "-c", `echo "out $GREETING"; echo err >&2; exit 3`}
	Run(t, Do("root", func(c *Ctx, in int) int {
		got = c.Read(argv...)
		// A teardown runs after testing has ended the step's own context: its Read still runs.
		c.Cleanup(func() { torn = c.Read(argv...) })
		return in
	}), 0, Hooks{Env: []string{"PATH=" + os.Getenv("PATH"), "GREETING=owner"}})
	want := Result{Stdout: "out owner\n", Stderr: "err\n", Code: 3}
	if got != want || torn != want {
		t.Fatalf("Read = %+v, in a Cleanup %+v, want %+v for both", got, torn, want)
	}
}

// A failed step's kept files are copied into its artifacts under their whole path, one that cannot be read
// leaving the reason; a passing step's are not.
func TestAFailedStepsKeptFilesAreSaved(t *testing.T) {
	out, failed, parent := inChild(t, func(t *testing.T) {
		dir, files := t.TempDir(), t.TempDir()
		kept := filepath.Join(files, "doctor.out")
		if err := os.WriteFile(kept, []byte("rows\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		gone := filepath.Join(files, "gone.out")
		name := func(path string) string {
			return "kept-" + strings.ReplaceAll(strings.TrimPrefix(path, "/"), "/", "_")
		}
		t.Cleanup(func() {
			saved, err := os.ReadFile(filepath.Join(dir, "root", "bad", name(kept)))
			unread, unreadErr := os.ReadFile(filepath.Join(dir, "root", "bad", name(gone)+".unread.txt"))
			passed, passedErr := os.ReadDir(filepath.Join(dir, "root"))
			t.Logf("saved %q %v", saved, err)
			t.Logf("unread %q %v", strings.SplitN(string(unread), "\n", 2)[0], unreadErr)
			t.Logf("root holds %d entries %v", len(passed), passedErr)
		})
		Run(t, Do("root", func(c *Ctx, in int) int { c.Keep(kept); return in },
			Do("bad", func(c *Ctx, in int) int {
				c.Keep(kept)
				c.Keep(gone)
				c.Failf("broken")
				return in
			})), 0, Hooks{Artifacts: dir, Env: []string{"PATH=" + os.Getenv("PATH")}})
	})
	if !parent {
		return
	}
	for marker, want := range map[string]string{
		"saved ":      `saved "rows\n" <nil>`,
		"unread ":     `unread "exit 1" <nil>`,
		"root holds ": "root holds 1 entries <nil>",
	} {
		if got := lineAfter(out, marker); got != want || !failed {
			t.Fatalf("line %q failed=%v, want %q and the child failed\n%s", got, failed, want, out)
		}
	}
}
