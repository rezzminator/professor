package chatrouter

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// A Codex chat nobody sits at is started with its own folder marked trusted, unless the person marked it, one
// above it or its repository untrusted, or the home's config cannot be read.
func TestCodexFolderTrustNeverFlipsAPersonsNo(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "my.dot dir")
	repo, tree := filepath.Join(root, "repo"), filepath.Join(root, "tree")
	admin := filepath.Join(repo, ".git", "worktrees", "tree")
	for _, made := range []string{dir, admin, tree} {
		if err := os.MkdirAll(made, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(root, "link")
	for path, content := range map[string]string{
		filepath.Join(tree, ".git"): "gitdir: " + admin + "\n", filepath.Join(admin, "commondir"): "../..\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	trusted := func(folders ...string) []string {
		entries := []string{}
		for _, folder := range folders {
			entries = append(entries, `"`+folder+`"={trust_level="trusted"}`)
		}
		return []string{"-c", "projects={" + strings.Join(entries, ",") + "}"}
	}
	marked := func(folder, level string) string {
		return "[projects.\"" + folder + "\"]\ntrust_level = \"" + level + "\"\n"
	}
	for _, test := range []struct {
		name, directory, config string
		want                    []string
		failed                  bool
	}{
		{name: "no config", directory: dir, want: trusted(dir)},
		{name: "another folder untrusted", directory: dir, config: marked(repo, "untrusted"), want: trusted(dir)},
		{name: "already trusted", directory: dir, config: marked(dir, "trusted"), want: trusted(dir)},
		{name: "through a link", directory: link, want: trusted(link, dir)},
		{name: "marked untrusted", directory: dir, config: marked(dir, "untrusted")},
		{name: "under an untrusted folder", directory: dir, config: marked(root, "untrusted")},
		{name: "a link to an untrusted folder", directory: link, config: marked(dir, "untrusted")},
		{name: "a worktree of an untrusted repository", directory: tree, config: marked(repo, "untrusted")},
		{name: "a config that does not parse", directory: dir, config: "[projects", failed: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			if test.config != "" {
				if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(test.config), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := codexFolderTrust(home, test.directory)
			if !reflect.DeepEqual(got, test.want) || (err != nil) != test.failed {
				t.Errorf("codexFolderTrust = %q, %v; want %q, failed %t", got, err, test.want, test.failed)
			}
		})
	}
}

func TestOnlyAnUnattendedCodexIsStartedTrustingItsFolder(t *testing.T) {
	for _, test := range []struct {
		name     string
		engine   pfmengine.ID
		attended bool
		want     bool
	}{
		{name: "codex", engine: pfmengine.Codex, want: true},
		{name: "codex a person starts", engine: pfmengine.Codex, attended: true},
		{name: "claude", engine: pfmengine.Claude},
	} {
		t.Run(test.name, func(t *testing.T) {
			rig := bearing(t, FakeAnswer{JSON: map[string]any{"address": "w1", "chat_id": "c1"}})
			born, err := rig.verbs.New(context.Background(), NewRequest{
				LaunchInput: LaunchInput{Engine: test.engine, Account: 1, Directory: rig.dir},
				Terminal:    inTmux(), Attended: test.attended,
			})
			if err != nil {
				t.Fatal(err)
			}
			got := slices.ContainsFunc(
				born.Launch.Args,
				func(arg string) bool { return strings.HasPrefix(arg, "projects=") },
			)
			if got != test.want {
				t.Errorf("launch args %q: folder trusted = %t, want %t", born.Launch.Args, got, test.want)
			}
		})
	}
}
