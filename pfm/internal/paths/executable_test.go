package paths

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestExecutableFileSaysWhyAPathIsNoProgram(t *testing.T) {
	root := t.TempDir()
	program, plain := filepath.Join(root, "program"), filepath.Join(root, "plain")
	link, missing := filepath.Join(root, "link"), filepath.Join(root, "missing")
	if err := os.WriteFile(plain, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(program, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(program, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(program, link); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		program: "<nil>", link: "<nil>", plain: "not executable", root: "not a regular file (d---------)",
		missing: "stat " + missing + ": no such file or directory",
	} {
		if got := fmt.Sprint(ExecutableFile(path)); got != want {
			t.Errorf("ExecutableFile(%s) = %s, want %s", path, got, want)
		}
	}
}
