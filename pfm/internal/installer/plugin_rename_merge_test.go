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
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// TestMergePluginDir: an absent target takes the old folder whole; a present
// one gains each entry it lacks, keeps its own on a clash, holds a *.jsonl
// both hold as old's lines then its own, merges a folder both hold the same
// way; the old folder goes either way.
func TestMergePluginDir(t *testing.T) {
	for _, tc := range []struct {
		name          string
		old, target   map[string]string
		want          map[string]string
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
			if held, err := mergePluginDir(old, target); err != nil || held != nil {
				t.Fatalf("mergePluginDir held %v, %v; want nothing held", held, err)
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

// TestMergePluginDirLeavesWhatALiveChatHolds: a state file whose keeper runs
// and a log folder whose lock a running writer holds, in the old folder or the
// new one, stay where they are and are named; the rest moves, and once the
// holder is gone all of it does.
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

			held, err := mergePluginDir(old, target)
			want := []string{filepath.Join(old, "logs"), filepath.Join(old, "state.s1.json")}
			if err != nil || !slices.Equal(held, want) {
				t.Fatalf("held %v, %v; want %v", held, err, want)
			}
			if got := treeOf(t, target); got["install-id"] != "id" || got["logs/info.jsonl"] != "b\n" {
				t.Fatalf("%s = %v, want the install id moved and the log untouched", target, got)
			}
			holds(1 << 30) // past any kernel's pid range: no such process
			if held, err := mergePluginDir(old, target); err != nil || held != nil {
				t.Fatalf("after the chat ended: held %v, %v", held, err)
			}
			if got := treeOf(t, target); got["state.s1.json"] == "" || got["logs/info.jsonl"] != "a\nb\n" {
				t.Fatalf("%s = %v, want the state file and both logs' rows", target, got)
			}
		})
	}
}
