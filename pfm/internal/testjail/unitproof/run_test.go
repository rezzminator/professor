package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// The whole run up to its verdict, on a runner that answers go and git.
func TestTheRunsGoTest(t *testing.T) {
	const goTest = "go test -count=1 -json -timeout 60m"
	const jailTest = "go test -tags jail -count=1 -json -timeout 60m -exec '/tool' exec '{out}' ./a ./none"
	listDirs := []string{"go", "list", "-e", "-tags", "jail", "-f", "{{.Dir}}", "./a", "./none"}
	listNames := []string{"go", "run", "./scripts/jailtests", "/co/a dir"}
	packages := []string{"./a", "./none"}
	for _, tc := range []struct {
		name, jobs string
		flags      string // UNIT_PROOF_TESTFLAGS
		tagged     bool
		dirs, rows deps.RunResult // go list's answer and scripts/jailtests'
		args       []string
		goroot     deps.RunResult
		files      deps.RunResult
		want, err  string
	}{
		{name: "its own package concurrency", want: goTest + " -exec '/tool' exec '{out}' ./..."},
		{name: "-p from the fence", jobs: "3", want: goTest + " -p 3 -exec '/tool' exec '{out}' ./..."},
		{name: "named packages", args: []string{"./a", "./b/..."}, want: goTest + " -exec '/tool' exec '{out}' ./a ./b/..."},
		{
			name: "the caller's flags after the run's own", jobs: "3", flags: "-p 6 -parallel 4",
			want: goTest + " -p 3 -p 6 -parallel 4 -exec '/tool' exec '{out}' ./...",
		},
		{
			name: "jail-tagged binaries, their jail tests written down", tagged: true, args: packages, want: jailTest,
			dirs: deps.RunResult{Stdout: []byte("/co/a dir\n\n")}, rows: deps.RunResult{Stdout: []byte("/co/a dir\tTestJ\n")},
		},
		{name: "jail-tagged, a pattern that names no package", tagged: true, args: packages, want: jailTest},
		{
			name: "a directory listing that fails", tagged: true, args: packages,
			dirs: deps.RunResult{ExitCode: 1, Stderr: []byte("no module\n")},
			err:  "the packages' directories: exit 1: no module",
		},
		{
			name: "a jail test listing that fails", tagged: true, args: packages,
			dirs: deps.RunResult{Stdout: []byte("/co/a dir\n")},
			rows: deps.RunResult{ExitCode: 1, Stderr: []byte("jailtests: broken\nexit status 2\n")},
			err:  "the jail tests could not be listed: exit 1: jailtests: broken\nexit status 2",
		},
		{name: "a -p that is no number", jobs: "many", err: "PFM_FENCE_TEST_P must be a positive integer (got 'many')"},
		{name: "a -p of zero", jobs: "0", err: "PFM_FENCE_TEST_P must be a positive integer (got '0')"},
		{name: "an option it does not know", args: []string{"--quick"}, err: "no option --quick"},
		{name: "--out without a directory", args: []string{"--out"}, err: "--out needs a directory"},
		{name: "a used out directory", args: []string{"--out", "{repo}/pfm"}, err: "out directory {repo}/pfm already holds files"},
		{
			name: "a go that fails", goroot: deps.RunResult{ExitCode: 2, Stderr: []byte("no go")},
			err: "go env failed: exit 2: no go",
		},
		{
			name: "a git that lists nothing", files: deps.RunResult{ExitCode: 0, Stdout: []byte{}},
			err: "the checkout file list of {repo} is unreadable: exit 0: ",
		},
		{
			name: "a git that fails", files: deps.RunResult{ExitCode: 128, Stdout: []byte("x"), Stderr: []byte("no repository")},
			err: "the checkout file list of {repo} is unreadable: exit 128: no repository",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := physical(t, t.TempDir())
			repo, out := root+"/repo", root+"/out"
			writeFixture(t, repo+"/pfm/go.mod", "module x\n")
			spell := strings.NewReplacer("{repo}", repo, "{out}", out)
			if tc.goroot.ExitCode == 0 {
				tc.goroot.Stdout = []byte("/go\n")
			}
			if tc.files.Stdout == nil {
				tc.files.Stdout = []byte("pfm/go.mod\x00")
			}
			runner := &deps.FakeRunner{}
			runner.Script([]string{"go", "env", "GOROOT"}, tc.goroot, nil)
			runner.Script(
				[]string{"git", "-C", repo, "ls-files", "-z", "--cached", "--others", "--exclude-standard"},
				tc.files,
				nil,
			)
			runner.Script(listDirs, tc.dirs, nil)
			runner.Script(listNames, tc.rows, nil)
			p := proof{
				pfm: repo + "/pfm", out: out, self: "/tool", runner: runner, tagged: tc.tagged,
				env: &paths.MapEnv{Values: map[string]string{
					"PFM_FENCE_TEST_P": tc.jobs, "UNIT_PROOF_TESTFLAGS": tc.flags, "PATH": root + "/none",
				}},
			}
			for i := range tc.args {
				tc.args[i] = spell.Replace(tc.args[i])
			}
			err := p.readArguments(tc.args)
			if err == nil {
				err = p.testUnits(context.Background())
			}
			if tc.err != "" {
				if err == nil || err.Error() != spell.Replace(tc.err) || len(runner.Starts()) != 0 {
					t.Fatalf(
						"error %v after %d starts, want %s before any",
						err,
						len(runner.Starts()),
						spell.Replace(tc.err),
					)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			starts := runner.Starts()
			if len(starts) != 1 || starts[0].Opts.Dir != repo+"/pfm" {
				t.Fatalf("starts %+v, want one in %s/pfm", starts, repo)
			}
			expect(t, "go test", strings.Join(starts[0].Argv, " "), spell.Replace(tc.want))
			expect(
				t,
				"zones",
				readFixture(t, out+"/zones.tsv"),
				"checkout\t"+repo+"\ngoroot\t/go\nsystmp\t"+physical(t, paths.SystemTempDir())+"\n",
			)
			expect(t, "jail tests", readFixture(t, out+"/jail-tests.tsv"), string(tc.rows.Stdout))
			tier := ""
			for _, entry := range starts[0].Opts.Env {
				if value, ok := strings.CutPrefix(entry, "PFM_TEST_TIER="); ok {
					tier = value
				}
			}
			expect(t, "the tier asked of the binaries", tier, map[bool]string{true: "unit"}[tc.tagged])
			expect(t, "file list", readFixture(t, out+"/files.z"), "pfm/go.mod\x00")
		})
	}
}

func physical(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

// An out directory named through a link is written down by its real path: the rules compare real paths.
func TestTheOutDirectoryIsPhysical(t *testing.T) {
	root := physical(t, t.TempDir())
	if err := os.Mkdir(root+"/real", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", root+"/link"); err != nil {
		t.Fatal(err)
	}
	p := proof{out: root + "/link/new"}
	if err := p.makeOut(); err != nil {
		t.Fatal(err)
	}
	expect(t, "out", p.out, root+"/real/new")
}
