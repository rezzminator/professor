package statusline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/statusline/source"
)

// scriptedCommand answers every command with output and err, keeping the argv.
type scriptedCommand struct {
	output string
	err    error
	argv   []string
}

func (command *scriptedCommand) Output(_ context.Context, name string, args ...string) ([]byte, error) {
	command.argv = append([]string{name}, args...)
	return []byte(command.output), command.err
}

func TestGitSourceReadsPorcelainV2(t *testing.T) {
	const (
		head     = "# branch.oid 0123456789abcdef0123456789abcdef01234567\n# branch.head main\n"
		ordinary = " N... 100644 100644 100644 1111111 2222222 a file.go\n"
	)
	for _, tc := range []struct {
		name, output string
		want         gitStatus
		err          string
	}{
		{name: "clean", output: head, want: gitStatus{Branch: "main"}},
		{name: "upstream and stash headers", output: head + "# branch.upstream origin/main\n# branch.ab +1 -2\n# stash 3\n", want: gitStatus{Branch: "main"}},
		{name: "no commit yet", output: "# branch.oid (initial)\n# branch.head trunk\n1 A." + ordinary, want: gitStatus{Branch: "trunk", Staged: 1}},
		{name: "detached head", output: strings.Replace(head, "main", "(detached)", 1), want: gitStatus{Branch: "0123456"}},
		{name: "staged, modified and both", output: head + "1 M." + ordinary + "1 .M" + ordinary + "1 .D" + ordinary + "1 MM" + ordinary, want: gitStatus{Branch: "main", Staged: 2, Modified: 3}},
		{name: "renames", output: head + "2 R. N... 100644 100644 100644 1 2 R100 new.go\told.go\n2 RM N... 100644 100644 100644 1 2 R90 b.go\ta.go\n", want: gitStatus{Branch: "main", Staged: 2, Modified: 1}},
		{name: "unmerged", output: head + "u UU N... 100644 100644 100644 100644 1 2 3 a.go\nu DU N... 100644 100644 100644 100644 1 2 3 b.go\n", want: gitStatus{Branch: "main", Staged: 2, Modified: 2}},
		{name: "moved submodule", output: head + "1 .M SC.. 160000 160000 160000 1 1 sub\n", want: gitStatus{Branch: "main", Modified: 1}},
		{name: "untracked and ignored", output: head + "? new\n! built\n", want: gitStatus{Branch: "main"}},
		{name: "empty", err: "status names no branch"},
		{name: "cut entry", output: head + "1 M", err: `unreadable status line "1 M"`},
		{name: "unknown entry", output: head + "9 M. x\n", err: `unreadable status line "9 M. x"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			command := &scriptedCommand{output: tc.output}
			got, err := gitSource(command).Fetch(context.Background(), "/repo")
			if tc.err != "" {
				if err == nil || err.Error() != tc.err {
					t.Fatalf("err %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("status = %+v, err %v; want %+v", got, err, tc.want)
			}
			if want := []string{
				"git",
				"-C",
				"/repo",
				"--no-optional-locks",
				"status",
				"--porcelain=v2",
				"--branch",
				"--untracked-files=no",
				"--ignore-submodules=dirty",
			}; !slices.Equal(
				command.argv,
				want,
			) {
				t.Fatalf("argv = %q, want %q", command.argv, want)
			}
		})
	}
	failing := errors.New("exit status 128")
	if _, err := gitSource(
		&scriptedCommand{err: failing},
	).Fetch(context.Background(), "/repo"); !errors.Is(
		err,
		failing,
	) {
		t.Fatalf("a failed git: err %v, want %v", err, failing)
	}
}

func TestGitSegmentDrawsWhatTheDaemonHolds(t *testing.T) {
	repo := testRepository(t, filepath.Join(t.TempDir(), "repo"))
	inside := filepath.Join(repo, "pkg")
	if err := os.Mkdir(inside, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	missing := filepath.Join(outside, "gone")
	for _, tc := range []struct {
		name, directory string
		answer          source.Answer
		err             error
		want, warn      string
		asked           bool
	}{
		{name: "counts", directory: inside, answer: gitAnswer("main", 2, 5), want: "🌿 main +2 ~5", asked: true},
		{name: "clean", directory: repo, answer: gitAnswer("main", 0, 0), want: "🌿 main", asked: true},
		{name: "stale", directory: repo, answer: source.Answer{Value: gitAnswer("main", 0, 3).Value, Error: "git: timed out after 2s"}, want: "🌿 main ~3 stale", asked: true},
		{name: "failed and never read", directory: repo, answer: source.Answer{Error: "git: exit status 128"}, want: "git!", asked: true},
		{name: "first fetch running", directory: repo, want: "🌿 …", asked: true},
		{name: "daemon down", directory: repo, err: errors.New("refused"), want: "🌿 source daemon down", asked: true},
		{name: "unreadable value", directory: repo, answer: source.Answer{Value: json.RawMessage(`7`)}, want: "git!", asked: true, warn: "statusline: git " + repo + ": decode the source's value: json: cannot unmarshal number into Go value of type statusline.gitStatus\n"},
		{name: "outside a repository", directory: outside},
		{name: "missing directory", directory: missing, want: "git!", warn: "statusline: git " + missing + ": lstat " + missing + ": no such file or directory\n"},
		{name: "no directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var warn bytes.Buffer
			var asked []string
			r := Runtime{Warn: &warn, Source: func(name, key string) (source.Answer, error) {
				asked = append(asked, name+" "+key)
				return tc.answer, tc.err
			}}
			got := stripANSICodes(gitSegment(r, tc.directory).text(0))
			if got != tc.want || warn.String() != tc.warn {
				t.Errorf("segment %q, warned %q; want %q and %q", got, warn.String(), tc.want, tc.warn)
			}
			var want []string
			if tc.asked {
				want = []string{"git " + repo}
			}
			if !slices.Equal(asked, want) {
				t.Errorf("asked %q, want %q", asked, want)
			}
		})
	}
}

// testRepository makes top a directory gitroot.Checkout reads as a checkout.
func testRepository(t *testing.T, top string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(top, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(top, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(top)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func gitAnswer(branch string, staged, modified int) source.Answer {
	body, _ := json.Marshal(gitStatus{Branch: branch, Staged: staged, Modified: modified})
	return source.Answer{Value: body}
}
