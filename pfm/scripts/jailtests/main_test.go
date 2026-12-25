package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestMain(m *testing.M) { os.Exit(testjail.Run(m)) }

// jailFile opens every jail file of the table.
const jailFile = "//go:build jail\n\npackage a\n\nimport \"testing\"\n\n"

// TestListJailTests: the listing holds each package's jail tests alone, sorted, once; whatever it
// cannot read or tell apart is a named failure with nothing on stdout, never a shorter list.
func TestListJailTests(t *testing.T) {
	for _, tc := range []struct {
		name   string
		files  map[string]string
		dirs   []string
		code   int
		stdout string
		stderr string
	}{
		{
			name: "every kind of test, and nothing that is none",
			files: map[string]string{
				"a/b_jail_test.go": jailFile + "func TestB(t *testing.T) {}\nfunc FuzzB(f *testing.F) {}\nfunc ExampleB() {}\n" +
					"func Test(t *testing.T) {}\nfunc TestÜber(t *testing.T) {}\nfunc Test_low(t *testing.T) {}\n" +
					"func Testing() {}\nfunc TestMain(m *testing.M) {}\nfunc BenchmarkB(b *testing.B) {}\n" +
					"type s struct{}\nfunc (s) TestMethod(t *testing.T) {}\nvar text = `\nfunc TestInAString(t *testing.T) {}\n`\n",
				// Each kernel builds one of the two, and neither builds the third.
				"a/b_jail_linux_test.go":  jailFile + "func TestHere(\n\tt *testing.T,\n) {\n}\n",
				"a/b_jail_darwin_test.go": jailFile + "func TestHere(\n\tt *testing.T,\n) {\n}\n",
				"a/e_jail_test.go":        "//go:build jail && plan9\n\npackage a\n\nfunc TestElsewhere() {}\n",
				"a/x_jail_test.go":        "//go:build jail\n\npackage a_test\n\nfunc ExampleB() {}\n",
				"a/b_test.go":             "package a\n\nfunc TestUnit(t *testing.T) {}\n",
				"a/b_jail.go":             "package a\n\nfunc TestNoTestFile() {}\n",
				"z/z_jail_test.go":        "//go:build jail\n\npackage z\n\nfunc TestZ(t *testing.T) {}\n",
				"u/u_test.go":             "package u\n\nfunc TestU(t *testing.T) {}\n",
			},
			dirs: []string{"z", "u", "a"},
			stdout: "{root}/z\tTestZ\n{root}/a\tExampleB\n{root}/a\tFuzzB\n{root}/a\tTest\n{root}/a\tTestB\n" +
				"{root}/a\tTestHere\n{root}/a\tTest_low\n{root}/a\tTestÜber\n",
		},
		{name: "no directory named", code: 2, stderr: "jailtests: no directory named (usage: jailtests DIR...)\n"},
		{
			name: "a missing directory", dirs: []string{"gone"}, code: 2,
			stderr: "jailtests: open {root}/gone: no such file or directory\n",
		},
		{
			name:  "a jail file that does not parse, after one that does",
			files: map[string]string{"a/a_jail_test.go": jailFile, "a/b_jail_test.go": jailFile + "func TestB(\n"},
			dirs:  []string{"a"}, code: 2,
			stderr: "jailtests: {root}/a/b_jail_test.go:7:13: expected ')', found 'EOF'\n",
		},
		{
			name:  "an empty jail file",
			files: map[string]string{"a/a_jail_test.go": ""},
			dirs:  []string{"a"}, code: 2,
			stderr: "jailtests: {root}/a/a_jail_test.go:1:1: expected 'package', found 'EOF'\n",
		},
		{
			name: "a name a unit test of the package has too",
			files: map[string]string{
				"a/a_jail_test.go": jailFile + "func TestTwice(t *testing.T) {}\n",
				"a/a_test.go":      "package a_test\n\nfunc TestTwice(t *testing.T) {}\n",
			},
			dirs: []string{"a"}, code: 2,
			stderr: "jailtests: {root}/a: TestTwice is declared in a_jail_test.go and in a_test.go: no -run or -skip by name can tell them apart\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for name, text := range tc.files {
				path := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			var dirs []string
			for _, dir := range tc.dirs {
				dirs = append(dirs, filepath.Join(root, dir))
			}
			var stdout, stderr bytes.Buffer
			code := listJailTests(dirs, &stdout, &stderr)
			rooted := func(b *bytes.Buffer) string { return strings.ReplaceAll(b.String(), root, "{root}") }
			if code != tc.code || rooted(&stdout) != tc.stdout || rooted(&stderr) != tc.stderr {
				t.Fatalf("rc %d, want %d\nstdout %q\n  want %q\nstderr %q\n  want %q",
					code, tc.code, rooted(&stdout), tc.stdout, rooted(&stderr), tc.stderr)
			}
		})
	}
	t.Run("a jail file that cannot be opened", func(t *testing.T) {
		root := t.TempDir()
		if err := os.Symlink("gone", filepath.Join(root, "a_jail_test.go")); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		code := listJailTests([]string{root}, &stdout, &stderr)
		want := "jailtests: open " + root + "/a_jail_test.go: no such file or directory\n"
		if code != 2 || stdout.String() != "" || stderr.String() != want {
			t.Fatalf("rc %d, stdout %q, stderr %q; want 2, \"\", %q", code, stdout.String(), stderr.String(), want)
		}
	})
}
