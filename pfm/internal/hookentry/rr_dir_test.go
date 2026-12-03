package hookentry

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runRRDir(t *testing.T, payload, home string) (context, stderr string) {
	t.Helper()
	var stdout, errOut bytes.Buffer
	if code := RRDir(strings.NewReader(payload), &stdout, &errOut, home); code != 0 {
		t.Fatalf("exit code = %d, want 0 on every path (fail-open)", code)
	}
	var response struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("stdout is not the hook response: %v\n%s", err, stdout.String())
	}
	if response.HookSpecificOutput.HookEventName != "SubagentStart" {
		t.Fatalf("hookEventName = %q", response.HookSpecificOutput.HookEventName)
	}
	return response.HookSpecificOutput.AdditionalContext, errOut.String()
}

func rrDirPayload(t *testing.T, cwd string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"cwd": cwd, "agent_type": "rr"})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestRRDirNamesTheNearestAncestorLedger(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(root, "outer", "project")
	cwd := filepath.Join(project, "sub", "dir")
	for _, dir := range []string{cwd, filepath.Join(project, ".professor"), filepath.Join(root, "outer", ".professor")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ name, workdir, payload string }{
		{"absolute cwd", root, rrDirPayload(t, cwd)},
		{"relative cwd resolves against the hook's directory", project, rrDirPayload(t, filepath.Join("sub", "dir"))},
		{"absent cwd is the hook's directory", cwd, `{"agent_type":"rr"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(tc.workdir)
			got, stderr := runRRDir(t, tc.payload, filepath.Join(root, "home"))
			if want := "RR-DIR: " + filepath.Join(project, ".professor", "RR"); got != want {
				t.Fatalf("context = %q, want %q", got, want)
			}
			if stderr != "" {
				t.Fatalf("stderr on the found path: %q", stderr)
			}
		})
	}
	if _, err := os.Lstat(filepath.Join(project, ".professor", "RR")); !os.IsNotExist(err) {
		t.Fatalf("the hook created the RR directory (err=%v)", err)
	}
}

func TestRRDirFallsBackInsideTheProjectNeverIntoTheClone(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, root, home string) (cwd, dir string)
	}{
		{"no .professor and no .git above: cwd itself", func(t *testing.T, root, _ string) (string, string) {
			cwd := filepath.Join(root, "unmanaged")
			mustMkdir(t, cwd)
			// A FILE named .professor above is not a ledger.
			if err := os.WriteFile(filepath.Join(root, ".professor"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			return cwd, filepath.Join(cwd, ".professor", "RR")
		}},
		{"git repository, cwd in a subdirectory: the repo root", func(t *testing.T, root, _ string) (string, string) {
			repo := filepath.Join(root, "repo")
			cwd := filepath.Join(repo, "a", "b")
			mustMkdir(t, cwd, filepath.Join(repo, ".git"))
			return cwd, filepath.Join(repo, ".professor", "RR")
		}},
		{".git as a regular file (linked worktree) is the root", func(t *testing.T, root, _ string) (string, string) {
			tree := filepath.Join(root, "tree")
			cwd := filepath.Join(tree, "pkg")
			mustMkdir(t, cwd)
			if err := os.WriteFile(filepath.Join(tree, ".git"), []byte("gitdir: elsewhere\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			return cwd, filepath.Join(tree, ".professor", "RR")
		}},
		{"cwd is home: the pfm data ledger", func(t *testing.T, _, home string) (string, string) {
			mustMkdir(t, home)
			return home, filepath.Join(home, ".local", "share", "pfm", "RR")
		}},
		{"home is a git root and cwd below it: the pfm data ledger", func(t *testing.T, _, home string) (string, string) {
			cwd := filepath.Join(home, "scratch")
			mustMkdir(t, cwd, filepath.Join(home, ".git"))
			return cwd, filepath.Join(home, ".local", "share", "pfm", "RR")
		}},
		{"unmanaged directory under the clone's home: never the clone", func(t *testing.T, _, home string) (string, string) {
			cwd := filepath.Join(home, "work", "unmanaged")
			mustMkdir(t, cwd, filepath.Join(home, ".professor", ".professor"))
			return cwd, filepath.Join(cwd, ".professor", "RR")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			home := filepath.Join(root, "home")
			cwd, dir := tc.setup(t, root, home)
			got, stderr := runRRDir(t, rrDirPayload(t, cwd), home)
			want := "RR-DIR: " + dir + " (fallback: no .professor/ above " + cwd + ")"
			if got != want {
				t.Fatalf("context = %q, want %q", got, want)
			}
			if stderr != "" {
				t.Fatalf("stderr on the fallback path: %q", stderr)
			}
			if _, err := os.Lstat(dir); !os.IsNotExist(err) {
				t.Fatalf("the hook created %s (err=%v)", dir, err)
			}
		})
	}
	t.Run("no home: still answers inside the project", func(t *testing.T) {
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		got, _ := runRRDir(t, rrDirPayload(t, root), "")
		want := "RR-DIR: " + filepath.Join(root, ".professor", "RR") + " (fallback: no .professor/ above " + root + ")"
		if got != want {
			t.Fatalf("context = %q, want %q", got, want)
		}
	})
}

func mustMkdir(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRRDirReportsAFailedLookAsAnErrorLineNeverSilence(t *testing.T) {
	for name, tc := range map[string]struct{ payload, home, want string }{
		"undecodable payload": {"{not json", "/home/x", "RR-DIR-ERROR: decode hook payload"},
		"empty payload":       {"", "/home/x", "RR-DIR-ERROR: decode hook payload"},
	} {
		t.Run(name, func(t *testing.T) {
			got, stderr := runRRDir(t, tc.payload, tc.home)
			if !strings.HasPrefix(got, "RR-DIR-ERROR: ") || !strings.Contains(got, tc.want) {
				t.Fatalf("context = %q, want an RR-DIR-ERROR line containing %q", got, tc.want)
			}
			if !strings.Contains(stderr, "pfm internal rr-dir:") {
				t.Fatalf("the failure was not logged to stderr: %q", stderr)
			}
		})
	}
}

// A .git lookup that fails for a cause other than absence is the error, never
// the cwd fallback. The hook's own .professor walk stats the same directories
// first, so only a race reaches this through RRDir; the root lookup is driven
// directly with a cwd that is a regular file (ENOTDIR for any uid).
func TestRRDirProjectRootReportsAFailedLookNeverTheCwd(t *testing.T) {
	cwd := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(cwd, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := rrDirProjectRoot(cwd)
	gitEntry := filepath.Join(cwd, ".git")
	want := "inspect " + gitEntry + ": lstat " + gitEntry + ": not a directory"
	if err == nil || err.Error() != want || root != "" {
		t.Fatalf("rrDirProjectRoot(%s) = %q, %v; want \"\" and the error %q", cwd, root, err, want)
	}
}

// The blueprint clone is conventionally {home}/.professor — itself a directory
// named .professor. Walking up from an unmanaged directory under home must not
// mistake the clone for a ledger: {clone}/RR is the clone's repo root, never
// where an answer is saved.
func TestRRDirNeverMistakesTheBlueprintCloneForALedger(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	cwd := filepath.Join(home, "work", "unmanaged")
	for _, dir := range []string{cwd, filepath.Join(home, ".professor", ".professor")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Inside the clone, its own ledger is the nearest one and is found as such.
	inside := filepath.Join(home, ".professor", "pfm")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	got, _ := runRRDir(t, rrDirPayload(t, inside), home)
	if want := "RR-DIR: " + filepath.Join(home, ".professor", ".professor", "RR"); got != want {
		t.Fatalf("inside the clone: context = %q, want %q", got, want)
	}
}
