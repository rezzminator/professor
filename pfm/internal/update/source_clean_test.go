package update

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// TestRequireCleanSourceNeverTakesAFailedReadForClean: a retired plugin's old
// checkout moves out of the clone once every read of it says nothing can be
// lost; whichever git read fails, nothing moves and the refusal carries git's words.
func TestRequireCleanSourceNeverTakesAFailedReadForClean(t *testing.T) {
	const status = "status --porcelain --untracked-files=all"
	answers := map[string]string{
		status:                                             " M plugins/steady\n?? plugins/former/\n",
		status + " --ignore-submodules=all":                "?? plugins/former/\n",
		"ls-tree HEAD plugins/former":                      "",
		"rev-parse --show-prefix":                          "\n",
		status + " --ignore-submodules=none":               "",
		"rev-list --count HEAD --branches --not --remotes": "0\n",
		"stash list":                                       "",
	}
	for failing, want := range map[string]string{
		"":                                   "",
		status:                               "inspect worktree: {failure}",
		status + " --ignore-submodules=all":  "inspect worktree: {failure}",
		"ls-tree HEAD plugins/former":        "{stays}",
		"rev-parse --show-prefix":            "{stays}",
		status + " --ignore-submodules=none": "{stays}",
		"rev-list --count HEAD --branches --not --remotes": "{stays}",
		"stash list": "{stays}",
	} {
		t.Run("failing "+failing, func(t *testing.T) {
			home, repo := t.TempDir(), t.TempDir()
			checkout := filepath.Join(repo, "plugins", "former")
			for path, content := range map[string]string{
				filepath.Join(checkout, ".git"):                            "gitdir: elsewhere\n",
				filepath.Join(repo, "templates", "global", "retired.json"): `{"names":[],"claudePlugins":{"later":["former@professor"]}}`,
			} {
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			runner := &deps.FakeRunner{}
			runner.Handle([]string{"git"}, func(_ context.Context, call deps.RunCall) (deps.RunResult, error) {
				command := strings.Join(call.Argv[1:], " ")
				answer, known := answers[command]
				if !known {
					t.Errorf("unscripted git %s", command)
				}
				if command == failing {
					return deps.RunResult{ExitCode: 128, Stderr: []byte("fatal: no answer\n")}, nil
				}
				return deps.RunResult{Stdout: []byte(answer)}, nil
			})
			t.Cleanup(StubRunnerForTest(runner))

			var stdout bytes.Buffer
			got := ""
			if err := requireCleanSource(context.Background(), repo, home, &stdout); err != nil {
				got = err.Error()
			}
			want = strings.NewReplacer(
				"{stays}",
				"refuse dirty worktree; "+checkout+" is the old checkout of a retired plugin and stays where it is: "+
					"it could not be read: {failure} — save what you need from it, move it out of the clone, then run pfm update again",
			).Replace(want)
			want = strings.ReplaceAll(want, "{failure}", "git "+failing+": exited 128: fatal: no answer")
			if got != want {
				t.Fatalf("requireCleanSource = %q, want %q", got, want)
			}
			if _, err := os.Lstat(checkout); (err == nil) != (failing != "") {
				t.Fatalf(
					"%s is in the clone: %t (%v), want %t\n%s",
					checkout,
					err == nil,
					err,
					failing != "",
					stdout.String(),
				)
			}
		})
	}
}
