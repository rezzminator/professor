package installer

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

// treeOf is every file under root as {relative path: content}.
func treeOf(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := os.ReadFile(path)
		rel, _ := filepath.Rel(root, path)
		tree[rel] = string(content)
		return err
	})
	must(t, err)
	return tree
}

// Clashes keep the target active and back up the old entry, except journals,
// which hold the old lines followed by the new ones.
func TestMergePluginDir(t *testing.T) {
	for _, tc := range []struct {
		name          string
		old, target   map[string]string
		want, backup  map[string]string
		targetMissing bool
	}{
		{
			name: "target absent: renamed whole", targetMissing: true,
			old:  map[string]string{"app/s1/state.json": "old", "logs/info.jsonl": "a\n"},
			want: map[string]string{"app/s1/state.json": "old", "logs/info.jsonl": "a\n"},
		},
		{
			name:   "both present: a jsonl's repeated lines are kept once",
			old:    map[string]string{"facts/1.jsonl": "a\nb\nc\n", "facts/2.jsonl": "a\nb", "facts/3.jsonl": "a\n\na\n"},
			target: map[string]string{"facts/1.jsonl": "a\nb\nc\nd\n", "facts/2.jsonl": "b\nc\nb\n", "facts/3.jsonl": "a\n"},
			want:   map[string]string{"facts/1.jsonl": "a\nb\nc\nd\n", "facts/2.jsonl": "a\nb\nc\n", "facts/3.jsonl": "a\n\n"},
		},
		{
			name:   "both present: merged, the target newer",
			old:    map[string]string{"app/s1/state.json": "old", "app/s2/state.json": "s2", "install-id": "old-id", "logs/info.jsonl": "a\n", "logs/info.jsonl.1": "x\n", "logs/cut.jsonl": "x"},
			target: map[string]string{"app/s1/state.json": "new", "install-id": "new-id", "logs/info.jsonl": "b\n", "logs/info.jsonl.1": "y\n", "logs/cut.jsonl": "y\n"},
			want: map[string]string{
				"app/s1/state.json": "new", "app/s2/state.json": "s2", "install-id": "new-id",
				"logs/info.jsonl": "a\nb\n", "logs/info.jsonl.1": "x\ny\n", "logs/cut.jsonl": "x\ny\n",
			},
			backup: map[string]string{"app/s1/state.json": "old", "install-id": "old-id"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			old, target := filepath.Join(root, "old"), filepath.Join(root, "state", "new")
			for rel, content := range tc.old {
				writeFixture(t, filepath.Join(old, rel), content)
			}
			for rel, content := range tc.target {
				writeFixture(t, filepath.Join(target, rel), content)
			}
			backup := filepath.Join(root, "backup")
			if held, err := mergePluginDir(old, target, backup); err != nil || held != nil {
				t.Fatalf("mergePluginDir held %v, %v; want nothing held", held, err)
			}
			if tc.backup != nil {
				if got := treeOf(t, backup); !maps.Equal(got, tc.backup) {
					t.Fatalf("%s = %v, want %v", backup, got, tc.backup)
				}
			}
			if got := treeOf(t, target); !maps.Equal(got, tc.want) {
				t.Fatalf("%s = %v, want %v", target, got, tc.want)
			}
			if _, err := os.Lstat(old); !os.IsNotExist(err) {
				t.Fatalf("%s still there after the merge: %v", old, err)
			}
		})
	}
}

// A live keeper's state and a locked log folder stay until the holder is gone.
func TestMergePluginDirLeavesWhatALiveChatHolds(t *testing.T) {
	for _, locked := range []string{"old", "new"} {
		t.Run(locked, func(t *testing.T) {
			root := t.TempDir()
			old, target := filepath.Join(root, "old"), filepath.Join(root, "new")
			holds := func(pid int) {
				writeFixture(t, filepath.Join(old, "state.s1.json"), `{"keeper":`+strconv.Itoa(pid)+`}`)
				writeFixture(t, filepath.Join(root, locked, "logs", ".lock"), strconv.Itoa(pid)+" 1 batch\n")
			}
			holds(os.Getpid())
			writeFixture(t, filepath.Join(old, "logs", "info.jsonl"), "a\n")
			writeFixture(t, filepath.Join(old, "install-id"), "id")
			writeFixture(t, filepath.Join(target, "logs", "info.jsonl"), "b\n")

			backup := filepath.Join(root, "backup")
			held, err := mergePluginDir(old, target, backup)
			want := []string{filepath.Join(old, "logs"), filepath.Join(old, "state.s1.json")}
			if err != nil || !slices.Equal(held, want) {
				t.Fatalf("held %v, %v; want %v", held, err, want)
			}
			if got := treeOf(t, target); got["install-id"] != "id" || got["logs/info.jsonl"] != "b\n" {
				t.Fatalf("%s = %v, want the install id moved and the log untouched", target, got)
			}
			holds(1 << 30) // past any kernel's pid range: no such process
			if held, err := mergePluginDir(old, target, backup); err != nil || held != nil {
				t.Fatalf("after the chat ended: held %v, %v", held, err)
			}
			if got := treeOf(t, target); got["state.s1.json"] == "" || got["logs/info.jsonl"] != "a\nb\n" {
				t.Fatalf("%s = %v, want the state file and both logs' rows", target, got)
			}
		})
	}
}
