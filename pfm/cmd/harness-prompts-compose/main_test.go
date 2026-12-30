package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestMain(m *testing.M) { os.Exit(testjail.Run(m)) }

// writeTree writes a clone's harness-prompt tree: the shared head and tail and,
// per long name given, its middle, whose text is the long name itself.
func writeTree(t *testing.T, clone string, middles []string) string {
	t.Helper()
	tree := filepath.Join(clone, "pfm", "harness-prompts")
	files := map[string]string{"share/head.md": "head\n", "share/tail.md": "tail\n\n"}
	for _, long := range middles {
		files[long+"/professor.md"] = long + " middle\n"
	}
	for name, body := range files {
		path := filepath.Join(tree, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return tree
}

func registeredLongNames(t *testing.T) []string {
	t.Helper()
	var longs []string
	for _, id := range pfmengine.All() {
		if id != pfmengine.OMP { // omp keeps its own context: the output directory holds no file for it
			longs = append(longs, pfmengine.MustLookup(id).LongName)
		}
	}
	if len(longs) == 0 {
		t.Fatal("no engine is registered")
	}
	return longs
}

func TestRunComposesEveryEngineUnderTheRoot(t *testing.T) {
	t.Parallel()
	longs := registeredLongNames(t)
	clone, root := t.TempDir(), t.TempDir()
	// Even a clone that holds a middle for omp yields no file for it: omp's context is its own.
	omp := pfmengine.MustLookup(pfmengine.OMP).LongName
	writeTree(t, clone, append(slices.Clone(longs), omp))
	var stdout, stderr bytes.Buffer
	if code := composeAll([]string{clone, root}, &stdout, &stderr); code != 0 {
		t.Fatalf("run exit %d, stderr %q", code, stderr.String())
	}
	dir := filepath.Join(root, "pfm", "harness-prompts", "generated")
	wantOut := ""
	for _, long := range longs {
		path := filepath.Join(dir, long+".md")
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if want := "head\n\n" + long + " middle\n\ntail\n"; string(got) != want {
			t.Fatalf("%s:\nexpected %q\nactual   %q", path, want, got)
		}
		wantOut += "composed " + path + "\n"
	}
	if stdout.String() != wantOut || stderr.String() != "" {
		t.Fatalf("stdout:\nexpected %q\nactual   %q\nstderr %q", wantOut, stdout.String(), stderr.String())
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != len(longs) {
		t.Fatalf("%s holds %d entries (err %v), expected %d", dir, len(entries), err, len(longs))
	}
	if _, err := os.Lstat(filepath.Join(dir, omp+".md")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a fleet prompt was composed for omp: %v", err)
	}
}

func TestRunRefusesWhatItCannotCompose(t *testing.T) {
	t.Parallel()
	first := pfmengine.All()[0]
	clone := t.TempDir()
	tree := writeTree(t, clone, nil) // the shared parts alone: no engine has a middle
	cases := []struct {
		name, wantErr string
		args          []string
		code          int
	}{
		{name: "no arguments", args: nil, code: 2, wantErr: usage + "\n"},
		{name: "one argument", args: []string{clone}, code: 2, wantErr: usage + "\n"},
		{name: "empty root", args: []string{clone, ""}, code: 2, wantErr: usage + "\n"},
		{
			name: "missing middle", args: []string{clone, t.TempDir()}, code: 1,
			wantErr: "harness-prompts-compose: compose " + string(first) + ": read " + tree + " harness prompt " +
				pfmengine.MustLookup(first).LongName + "/professor.md: open " + pfmengine.MustLookup(first).LongName +
				"/professor.md: no such file or directory\n",
		},
	}
	for _, tc := range cases {
		var stdout, stderr bytes.Buffer
		code := composeAll(tc.args, &stdout, &stderr)
		if code != tc.code || stderr.String() != tc.wantErr || stdout.String() != "" {
			t.Fatalf("%s: exit %d stdout %q stderr\nexpected %q\nactual   %q",
				tc.name, code, stdout.String(), tc.wantErr, stderr.String())
		}
	}
}
