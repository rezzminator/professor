//go:build e2e

package e2e

import (
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

// e2eSubmoduleFile is a file every fixture plugin repository tracks at its root.
const e2eSubmoduleFile = "README.md"

// submoduleOrigin is the stand-in for the repository a plugin submodule
// path is cloned from, beside fixture.
func submoduleOrigin(fixture, submodule string) string {
	return filepath.Join(filepath.Dir(fixture), "submodules", filepath.Base(submodule))
}

// stageGitlinks stages the plugin submodules fixture's .gitmodules lists, which
// a staged source tree leaves out, each pinned to a commit of its own for tag:
// a release moves every pin, as real ones do.
func stageGitlinks(t *testing.T, fixture, tag string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(fixture, ".gitmodules")); os.IsNotExist(err) {
		return
	}
	for _, submodule := range submodulePaths(t, fixture) {
		origin := submoduleOrigin(fixture, submodule[1])
		if _, err := os.Stat(origin); os.IsNotExist(err) {
			runGitFixture(t, filepath.Dir(fixture), "init", "-q", origin)
			if err := cheapGitObjects(origin); err != nil {
				t.Fatal(err)
			}
			runGitFixture(t, origin, "config", "user.email", "fixture.invalid")
			runGitFixture(t, origin, "config", "user.name", "fixture-identity")
		}
		name := path.Base(submodule[1])
		for file, body := range map[string]string{
			e2eSubmoduleFile: name + " for " + tag + "\n",
			filepath.Join("plugins", name, ".claude-plugin", "plugin.json"): `{"name":"` + name + `","version":"` +
				strings.TrimPrefix(tag, "v") + `"}` + "\n",
		} {
			target := filepath.Join(origin, file)
			if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		runGitFixture(t, origin, "add", "-A")
		runGitFixture(t, origin, "commit", "-qm", tag)
		pin := runGit(origin, "rev-parse", "HEAD")
		if pin.err != nil {
			t.Fatalf("read the pin of %s: %v: %s", submodule[1], pin.err, pin.stderr)
		}
		runGitFixture(t, fixture, "update-index", "--add", "--cacheinfo",
			"160000,"+strings.TrimSpace(pin.stdout)+","+submodule[1])
	}
}

// submodulePaths is each {name, path} fixture's .gitmodules lists, at least one.
func submodulePaths(t *testing.T, fixture string) [][2]string {
	t.Helper()
	listed := runGit(fixture, "config", "-f", ".gitmodules", "--get-regexp", `^submodule\..*\.path$`)
	if listed.err != nil {
		t.Fatalf("list the submodules of %s: %v: %s", fixture, listed.err, listed.stderr)
	}
	var paths [][2]string
	for _, line := range strings.Split(strings.TrimSpace(listed.stdout), "\n") {
		key, value, _ := strings.Cut(line, " ")
		paths = append(paths, [2]string{strings.TrimSuffix(strings.TrimPrefix(key, "submodule."), ".path"), value})
	}
	return paths
}

// initSubmodules initialises every plugin submodule at the commit HEAD pins,
// as INSTALL.md's `git submodule update --init` does, from the local origins.
func initSubmodules(t *testing.T, fixture string) {
	t.Helper()
	for _, submodule := range submodulePaths(t, fixture) {
		runGitFixture(t, fixture, "config", "submodule."+submodule[0]+".url", submoduleOrigin(fixture, submodule[1]))
	}
	runGitFixture(t, fixture, "-c", "protocol.file.allow=always", "submodule", "--quiet", "update", "--init")
}

// gitlinks is the submodule paths revision pins, with their commits.
func gitlinks(t *testing.T, repo, revision string) map[string]string {
	t.Helper()
	tree := runGit(repo, "ls-tree", "-r", revision)
	if tree.err != nil {
		t.Fatalf("read the tree of %s: %v: %s", revision, tree.err, tree.stderr)
	}
	links := map[string]string{}
	for _, line := range strings.Split(tree.stdout, "\n") {
		if entry, submodule, found := strings.Cut(line, "\t"); found && strings.HasPrefix(entry, "160000 ") {
			links[submodule] = strings.Fields(entry)[2]
		}
	}
	return links
}
