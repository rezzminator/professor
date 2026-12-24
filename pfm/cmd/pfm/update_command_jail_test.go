//go:build jail

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/update"
)

// Jail: update builds the selected tag with the real go toolchain and the test runs the binary it installed.
func TestUpdateBuildsSelectedTagIntoOwnedBinary(t *testing.T) {
	jailTest(t)
	repo := newTaggedBuildFixture(t)
	runtime, err := pfmconfig.LoadRuntime("")
	if err != nil {
		t.Fatal(err)
	}
	canonical := filepath.Join(runtime.Paths.Home, ".local", "bin", "pfm")
	if err := testjail.WriteExecutable(canonical, []byte("old\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := installer.RecordCanonicalBinary(runtime.Paths.Home); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "candidate-argv.log")
	t.Setenv("PFM_UPDATE_CANDIDATE_MARKER", marker)
	t.Cleanup(update.StubBaselineDoctorForTest())

	var stdout, stderr bytes.Buffer
	if code := update.Run(
		[]string{"--to", "v0.10.0", "--repo", repo},
		&stdout,
		&stderr,
		runtime,
	); code != 0 {
		t.Fatalf("update.Run() code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "updated v0.10.0") {
		t.Fatalf("update stdout=%q, want selected tag", stdout.String())
	}
	raw, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("read candidate action marker: %v", err)
	}
	if !strings.Contains(string(raw), "install") {
		t.Fatalf("candidate argv=%q, want install", raw)
	}
	version := exec.Command(canonical, "version")
	output, err := version.CombinedOutput()
	if err != nil {
		t.Fatalf("updated binary version: %v output=%q", err, output)
	}
	if got := strings.TrimSpace(string(output)); got != "pfm v0.10.0" {
		t.Fatalf("updated binary version=%q, want selected tag v0.10.0", got)
	}
	if got := updateGitBranch(t, repo); got != "installed" {
		t.Fatalf("source branch after update = %q, want installed", got)
	}
	if got := updateGitRevision(t, repo, "HEAD"); got != updateGitRevision(t, repo, "v0.10.0") {
		t.Fatalf("source HEAD after update = %q, want v0.10.0", got)
	}
	updatePastRetiredCheckout(t, repo, runtime)
}

// updatePastRetiredCheckout runs the update after the one to v0.10.0, which
// dropped the submodule plugins/former and moved the pin of plugins/steady. The
// checkout left at plugins/former is moved out of the clone when nothing in it
// can be lost; otherwise the update refuses, naming it and why, and changes
// nothing. Each refusal is judged on its own copy of the clone.
func updatePastRetiredCheckout(t *testing.T, repo string, runtime pfmconfig.Runtime) {
	t.Helper()
	const general = "refuse dirty worktree; commit or stash changes before update"
	checkout := func(repo string) string { return filepath.Join(repo, "plugins", "former") }
	aside := filepath.Join(runtime.Paths.Home, ".local", "state", "pfm", "retired-plugins", "former")
	stays := func(why string) string {
		return "refuse dirty worktree; {repo}/plugins/former is the old checkout of a retired plugin and stays where it is: " +
			why + " — save what you need from it, move it out of the clone, then run pfm update again"
	}
	gitMine := func(t *testing.T, dir string, args ...string) {
		t.Helper()
		gitTemp(t, dir, append([]string{"-c", "user.name=mine", "-c", "user.email=mine@example.invalid"}, args...)...)
	}
	const status = " M plugins/steady\n?? plugins/former/\n"
	if got := updateGitStatus(t, repo); got != status {
		t.Fatalf("clone status after the first update = %q, want %q", got, status)
	}
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, repo string)
		want  string
	}{
		{"edited file", func(t *testing.T, repo string) {
			writeUpdateFixture(t, filepath.Join(checkout(repo), "README.md"), "mine\n")
		}, stays("it holds uncommitted changes")},
		{"new file", func(t *testing.T, repo string) {
			writeUpdateFixture(t, filepath.Join(checkout(repo), "note"), "mine\n")
		}, stays("it holds uncommitted changes")},
		{"commit on no branch", func(t *testing.T, repo string) {
			gitMine(t, checkout(repo), "checkout", "-q", "--detach", "HEAD")
			gitMine(t, checkout(repo), "commit", "-q", "--allow-empty", "-m", "mine")
		}, stays("it holds 1 unpushed commit(s)")},
		{"commit on another branch", func(t *testing.T, repo string) {
			gitMine(t, checkout(repo), "checkout", "-q", "-b", "mine")
			gitMine(t, checkout(repo), "commit", "-q", "--allow-empty", "-m", "mine")
			gitMine(t, checkout(repo), "checkout", "-q", "--detach", "HEAD~1")
		}, stays("it holds 1 unpushed commit(s)")},
		{"stash", func(t *testing.T, repo string) {
			writeUpdateFixture(t, filepath.Join(checkout(repo), "README.md"), "mine\n")
			gitMine(t, checkout(repo), "stash", "-q")
		}, stays("it holds a stash")},
		{"plain folder", func(t *testing.T, repo string) {
			if err := os.Remove(filepath.Join(checkout(repo), ".git")); err != nil {
				t.Fatal(err)
			}
		}, stays("it is no git checkout of its own")},
		{"empty git folder", func(t *testing.T, repo string) {
			if err := os.Remove(filepath.Join(checkout(repo), ".git")); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(checkout(repo), ".git"), 0o700); err != nil {
				t.Fatal(err)
			}
		}, stays("it is no git checkout of its own")},
		{"already set aside once", func(t *testing.T, _ string) {
			writeUpdateFixture(t, filepath.Join(aside, "README.md"), "earlier\n")
			t.Cleanup(func() {
				if err := os.RemoveAll(aside); err != nil {
					t.Error(err)
				}
			})
		}, stays(aside + " already exists")},
		{"another local change too", func(t *testing.T, repo string) {
			writeUpdateFixture(t, filepath.Join(repo, "note"), "mine\n")
		}, general},
		{"a plugin folder nobody retired", func(t *testing.T, repo string) {
			writeUpdateFixture(t, filepath.Join(repo, "plugins", "own", "note"), "mine\n")
		}, general},
		{"an edited tracked file", func(t *testing.T, repo string) {
			writeUpdateFixture(t, filepath.Join(repo, ".e2e-current-source"), "mine\n")
		}, general},
		{"a staged submodule move", func(t *testing.T, repo string) {
			gitTemp(t, repo, "add", "plugins/steady")
		}, general},
		{"retired lists unreadable", func(t *testing.T, repo string) {
			if err := os.Remove(filepath.Join(repo, "templates", "global", "retired.json")); err != nil {
				t.Fatal(err)
			}
		}, general + "\nwhether plugins/ holds a retired plugin's old checkout is unknown: " +
			"read retired lists: open {repo}/templates/global/retired.json: " +
			"no such file or directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copied := filepath.Join(t.TempDir(), "clone")
			if err := os.CopyFS(copied, os.DirFS(repo)); err != nil {
				t.Fatal(err)
			}
			tc.setup(t, copied)
			before := updateGitStatus(t, copied)
			var stdout, stderr bytes.Buffer
			code := update.Run([]string{"--to", "v0.11.0", "--repo", copied}, &stdout, &stderr, runtime)
			want := "pfm update: " + strings.ReplaceAll(tc.want, "{repo}", copied) + "\n"
			if code != 5 || stderr.String() != want || stdout.String() != "" {
				t.Fatalf("exit %d stdout=%q stderr=%q, want 5 and %q", code, stdout.String(), stderr.String(), want)
			}
			if after := updateGitStatus(t, copied); after != before {
				t.Fatalf("clone status after the refusal = %q, want %q", after, before)
			}
		})
	}

	writeUpdateFixture(t, filepath.Join(checkout(repo), "build", "out"), "built\n") // ignored: it goes along
	var stdout, stderr bytes.Buffer
	if code := update.Run([]string{"--to", "v0.11.0", "--repo", repo}, &stdout, &stderr, runtime); code != 0 {
		t.Fatalf("second update code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	rows := "pfm update: moved " + checkout(repo) + ", the old checkout of a retired plugin, to " + aside + "\n" +
		"pfm update: submodules away from the commit this clone pins stay as they are: plugins/steady — git -C " + repo +
		" submodule update moves them to it\n"
	if head, _, _ := strings.Cut(stdout.String(), "submodule update moves them to it\n"); head+
		"submodule update moves them to it\n" != rows {
		t.Fatalf("second update stdout=%q, want it to open with %q", stdout.String(), rows)
	}
	if got := updateGitStatus(t, repo); got != " M plugins/steady\n" {
		t.Fatalf("clone status after the second update = %q, want plugins/steady alone", got)
	}
	for file, want := range map[string]string{"README.md": "former one\n", filepath.Join("build", "out"): "built\n"} {
		if got, err := os.ReadFile(filepath.Join(aside, file)); err != nil || string(got) != want {
			t.Fatalf("%s in %s = %q, %v; want %q", file, aside, got, err, want)
		}
	}
	if got := updateGitRevision(t, repo, "HEAD"); got != updateGitRevision(t, repo, "v0.11.0") {
		t.Fatalf("source HEAD after the second update = %q, want v0.11.0", got)
	}
}

// Jail: the candidate binary update builds is run for its post-build actions; the marker it appends is the proof.
func TestUpdateRunsPostBuildActionsThroughTheSelectedCandidate(t *testing.T) {
	jailTest(t)
	repo := newTaggedBuildFixture(t)
	runtime, err := pfmconfig.LoadRuntime("")
	if err != nil {
		t.Fatal(err)
	}
	canonical := filepath.Join(runtime.Paths.Home, ".local", "bin", "pfm")
	if err := testjail.WriteExecutable(canonical, []byte("old\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := installer.RecordCanonicalBinary(runtime.Paths.Home); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "candidate-argv.log")
	t.Setenv("PFM_UPDATE_CANDIDATE_MARKER", marker)
	t.Cleanup(update.StubBaselineDoctorForTest())

	var stdout, stderr bytes.Buffer
	if code := update.Run(
		[]string{"--to", "v0.10.0", "--repo", repo},
		&stdout,
		&stderr,
		runtime,
	); code != 0 {
		t.Fatalf("update.Run() code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	raw, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("read candidate action marker: %v", err)
	}
	if !strings.Contains(string(raw), "install") || !strings.Contains(string(raw), "doctor") {
		t.Fatalf("post-build actions ran outside selected candidate; marker=%q", raw)
	}
}

func newTaggedBuildFixture(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	gitTemp(t, repo, "init", "-q")
	gitTemp(t, repo, "config", "user.email", "fixture.invalid")
	gitTemp(t, repo, "config", "user.name", "fixture-identity")
	mainPath := filepath.Join(repo, "pfm", "cmd", "pfm", "main.go")
	if err := os.MkdirAll(filepath.Dir(mainPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(repo, "pfm", "go.mod"),
		[]byte("module fixture.invalid/pfm\n\ngo 1.24\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mainPath, []byte(
		"package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nvar version = \"dev\"\n\nfunc main() {\n\tif marker := os.Getenv(\"PFM_UPDATE_CANDIDATE_MARKER\"); marker != \"\" {\n\t\tfile, err := os.OpenFile(marker, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)\n\t\tif err != nil { panic(err) }\n\t\tfmt.Fprintln(file, os.Args[1:])\n\t\t_ = file.Close()\n\t}\n\tfmt.Println(\"pfm\", version)\n}\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	// Two plugin submodules, initialised; the retired lists name the one v0.10.0 drops.
	origins := t.TempDir()
	for _, name := range []string{"former", "steady"} {
		origin := filepath.Join(origins, name)
		writeUpdateFixture(t, filepath.Join(origin, "README.md"), name+" one\n")
		writeUpdateFixture(t, filepath.Join(origin, ".gitignore"), "build/\n")
		gitTemp(t, origin, "init", "-q")
		gitTemp(t, origin, "config", "user.email", "fixture.invalid")
		gitTemp(t, origin, "config", "user.name", "fixture-identity")
		gitTemp(t, origin, "add", ".")
		gitTemp(t, origin, "commit", "-qm", "one")
		gitTemp(t, repo, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", origin, "plugins/"+name)
	}
	writeUpdateFixture(t, filepath.Join(repo, "templates", "global", "retired.json"),
		`{"names":[],"claudePlugins":{"later":["former@professor","own@elsewhere"]}}`)
	gitTemp(t, repo, "add", ".")
	gitTemp(t, repo, "commit", "-qm", "fixture previous release")
	gitTemp(t, repo, "tag", "v0.9.0")
	if err := os.WriteFile(filepath.Join(repo, ".e2e-current-source"), []byte("current\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitTemp(t, filepath.Join(origins, "steady"), "commit", "-q", "--allow-empty", "-m", "two")
	gitTemp(t, repo, "config", "-f", ".gitmodules", "--remove-section", "submodule.plugins/former")
	gitTemp(t, repo, "update-index", "--force-remove", "plugins/former")
	gitTemp(t, repo, "update-index", "--cacheinfo",
		"160000,"+updateGitRevision(t, filepath.Join(origins, "steady"), "HEAD")+",plugins/steady")
	gitTemp(t, repo, "add", ".e2e-current-source", ".gitmodules")
	gitTemp(t, repo, "commit", "-qm", "fixture current release")
	gitTemp(t, repo, "tag", "v0.10.0")
	gitTemp(t, repo, "commit", "-q", "--allow-empty", "-m", "fixture later release")
	gitTemp(t, repo, "tag", "v0.11.0")
	remote := filepath.Join(t.TempDir(), "remote.git")
	if err := os.MkdirAll(remote, 0o700); err != nil {
		t.Fatal(err)
	}
	gitTemp(t, remote, "init", "--bare", "-q")
	gitTemp(t, repo, "remote", "add", "origin", remote)
	gitTemp(t, repo, "push", "-q", "origin", "HEAD", "--tags")
	gitTemp(t, repo, "checkout", "-qb", "installed", "v0.9.0")
	return repo
}

func writeUpdateFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func updateGitStatus(t *testing.T, repo string) string {
	t.Helper()
	command := exec.Command("git", "status", "--porcelain", "--untracked-files=all")
	command.Dir = repo
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("read fixture status: %v\n%s", err, output)
	}
	return string(output)
}

func gitTemp(t *testing.T, repo string, args ...string) {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = repo
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, output)
	}
}

func updateGitBranch(t *testing.T, repo string) string {
	t.Helper()
	command := exec.Command("git", "symbolic-ref", "--quiet", "--short", "HEAD")
	command.Dir = repo
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("resolve fixture branch: %v\n%s", err, output)
	}
	return strings.TrimSpace(string(output))
}

func updateGitRevision(t *testing.T, repo, revision string) string {
	t.Helper()
	command := exec.Command("git", "rev-parse", "--verify", revision)
	command.Dir = repo
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("resolve fixture revision %s: %v\n%s", revision, err, output)
	}
	return strings.TrimSpace(string(output))
}
