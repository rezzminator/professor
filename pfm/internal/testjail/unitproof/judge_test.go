package main

import (
	"os"
	"slices"
	"testing"
)

// One path under each rule, read and write: what the rules allow and what they do not.
func TestPathsUnderTheRules(t *testing.T) {
	f := newProofFixture(t)
	writeFixture(t, f.checkout+"/pfm/internal/gone2", "x\n")
	if err := os.Symlink("nowhere", f.checkout+"/pfm/internal/gone-link"); err != nil {
		t.Fatal(err)
	}
	pkgdir := f.checkout + "/pfm/internal/x"
	for _, tc := range []struct {
		path        string
		read, write bool
	}{
		{"/dev/null", true, true},
		{"/dev/ptmx", true, true},
		{"/dev/pts/0", true, false},
		{"/dev/tty", true, false},
		{processRoot + "/self/fd/5", true, true},
		{processRoot + "/thread-self/fd/5", true, true},
		{processRoot + "/self/fd/5/x", true, false},
		{processRoot + "/1/fd/5", true, false},
		{processRoot, true, false},
		{"/processes", false, false},
		{"/sys/kernel", true, false},
		{"/etc/ld.so.cache", true, false},
		{"/etc/ld.so.conf.d/x", true, false},
		{"/etc/localtime", true, false},
		{"/etc/nsswitch.conf", true, false},
		{"/etc/passwd", true, false},
		{"/etc/hostname", false, false},
		{"/", true, false},
		{"/etc", false, false},
		{f.root + "/goroot/src/fmt/print.go", true, false},
		{f.root + "/goroots", false, false},
		{f.root + "/work/b001/importcfg", true, false},
		{f.root + "/work/b002/x", true, false},
		{f.root + "/workshop", false, false},
		{f.root, true, false},
		{f.systmp, true, false},
		{f.systmp + "/keep", false, false},
		{f.out + "/profile", true, true},
		{f.out + "/profile/x/cpu", true, true},
		{f.out + "/profiles", false, false},
		{f.out, true, false},
		{f.out + "/tests.json", false, false},
		{f.out + "/shared1", true, true},
		{f.out + "/shared", false, false},
		{"/.dockerenv", true, false},
		{pkgdir + "/x.go", true, false},
		{pkgdir, true, false},
		{pkgdir + "/ignored.go", false, false},
		{pkgdir + "/[vdso]", true, false},
		{pkgdir + "/[vsyscall]", true, false},
		{pkgdir + "/[vvar]", true, false},
		{pkgdir + "/[vvar_vclock]", true, false},
		{pkgdir + "/[other]", false, false},
		{f.checkout + "/pfm/internal/y/[vdso]", false, false},
		{f.checkout + "/pfm/internal/z", true, false},
		{f.checkout + "/pfm/internal/z/below", false, false},
		{f.checkout + "/pfm/internal/gone1", true, false},
		{f.checkout + "/pfm/internal/gone/below", true, false},
		{f.checkout + "/pfm/internal/gone2", false, false},
		{f.checkout + "/pfm/internal/gone2/below", true, false},
		{f.checkout + "/pfm/internal/gone-link", false, false},
		{f.root + "/.wk", true, false},
		{f.checkout + "/.wk", false, false},
		{f.checkout + "/pfm/.wk", false, false},
	} {
		j, err := newJudge(f.out, pkgdir, f.binary)
		if err != nil {
			t.Fatal(err)
		}
		for mode, want := range map[access]bool{reads: tc.read, writes: tc.write} {
			for range 2 { // the second answer may come from the memo
				if got := j.allows(tc.path, mode); got != want {
					t.Errorf("allows(%s, %c) = %v, want %v", tc.path, mode, got, want)
				}
			}
		}
	}
}

// An absent row is looked up at every call: the path it allowed is a reach once something is there.
func TestAnAbsentRowEndsWhenItsPathAppears(t *testing.T) {
	f := newProofFixture(t)
	j, err := newJudge(f.out, f.checkout+"/pfm/internal/x", f.binary)
	if err != nil {
		t.Fatal(err)
	}
	path := f.checkout + "/pfm/internal/gone3"
	got := []bool{j.allows(path, reads)}
	writeFixture(t, path, "x\n")
	if got = append(got, j.allows(path, reads)); !slices.Equal(got, []bool{true, false}) {
		t.Errorf("allowed %v before and after it was there, want true and false", got)
	}
	// {above} holds up to the filesystem root, looked up nowhere here
	if got := j.rule("/.wk", reads); got != ifAbsent {
		t.Errorf("the root's own row rules %d, want %d", got, ifAbsent)
	}
}
