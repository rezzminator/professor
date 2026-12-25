package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// playBinary lets the jail tests' copies of this test binary be the tool itself, or a small binary it traces
// (wrapper_jail_test.go); the unit tier starts no such copy.
var playBinary = func() {}

func TestMain(m *testing.M) {
	playBinary()
	os.Exit(testjail.Run(m))
}

func TestExitStatusOfAnEndedChild(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"ended well", nil, 0},
		{"never started", &exec.Error{Name: "x", Err: exec.ErrNotFound}, -1},
	} {
		if got := childStatus(tc.err); got != tc.want {
			t.Errorf("%s: exit status %d, want %d", tc.name, got, tc.want)
		}
	}
}

// proofFixture is one run's out directory over a checkout of two files, with a system temp directory of its own.
type proofFixture struct {
	root, checkout, out, systmp, binary string
}

const fixtureAllow = "# a comment\n\n/.dockerenv\tr\tthe fence container marker\n" +
	"{checkout}/pfm/internal/z\tr\ta directory the allow row names\n" +
	"{checkout}/pfm/internal/gone*\tabsent\ta probe that finds nothing\n" +
	"{above}/.wk*\tabsent\ta walk up past the checkout\n" +
	"{out}/shared?\trw\ta file every binary writes\n"

func fixtureAt(root string) proofFixture {
	return proofFixture{
		root: root, checkout: root + "/co", out: root + "/out", systmp: root + "/systmp",
		binary: root + "/work/b001/x.test",
	}
}

func newProofFixture(t *testing.T) proofFixture {
	t.Helper()
	root := t.TempDir()
	f := fixtureAt(root)
	for path, body := range map[string]string{
		f.checkout + "/pfm/internal/x/x.go":            "package x\n",
		f.checkout + "/pfm/.arch/unit-proof-allow.txt": fixtureAllow,
		f.out + "/files.z":                             "pfm/internal/x/x.go\x00pfm/.arch/unit-proof-allow.txt\x00",
		f.out + "/jail-tests.tsv":                      "",
		f.out + "/zones.tsv":                           "checkout\t" + f.checkout + "\ngoroot\t" + root + "/goroot\nsystmp\t" + f.systmp + "\n",
		f.systmp + "/keep":                             "",
	} {
		writeFixture(t, path, body)
	}
	return f
}

func writeFixture(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(path[:strings.LastIndexByte(path, '/')], 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFixture(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// expect compares two texts whole.
func expect(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s:\n got: %s\nwant: %s", what, got, want)
	}
}
