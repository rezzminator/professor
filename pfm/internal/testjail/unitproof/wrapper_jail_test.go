//go:build jail && linux

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// A copy of this test binary is the tool under its own verbs, a traced probe under the word `probe`, and the
// five-test binary of the split tests where a plan stands beside its name.
func init() {
	playBinary = func() {
		if len(os.Args) < 2 {
			return
		}
		switch os.Args[1] {
		case "exec", childVerb:
			main()
		case "probe":
			os.Exit(playProbe(os.Args[2], fixtureAt(os.Args[3])))
		}
		if plan, err := os.ReadFile(os.Args[0] + ".plan"); err == nil {
			os.Exit(playSplit(string(plan)))
		}
	}
}

// runTool runs the exec wrapper over the fixture's binary, a link to this one, from the package directory.
func (f proofFixture) runTool(t *testing.T, table string, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, f.root+"/work/b001/importcfg", "")
	if err := os.Symlink(self, f.binary); err != nil && !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	command := exec.Command(self, append([]string{"exec", f.out, f.binary}, args...)...)
	command.Dir = f.checkout + "/pfm/internal/x"
	command.Env = append(os.Environ(), "UNIT_PROOF_SHARDS="+table)
	var out, complaints bytes.Buffer
	command.Stdout, command.Stderr = &out, &complaints
	status = childStatus(command.Run())
	return out.String(), complaints.String(), status
}

// playSplit is a binary of five tests. Its plan's words: `lose=` a test it never starts, `fail=` one that
// fails and ends the process there, `list=` the whole output of a list run that fails, `none` a list run that
// names no test. Each process reads one foreign path.
func playSplit(plan string) int {
	says := func(key string) string {
		for _, word := range strings.Fields(plan) {
			if value, ok := strings.CutPrefix(word, key+"="); ok {
				return value
			}
		}
		return ""
	}
	_, _ = os.Stat("/srv/part") // the reach is the subject, there or not
	names, run := []string{"TestE", "TestB", "TestC", "TestD", "TestA"}, regexp.MustCompile("")
	skip := regexp.MustCompile("^$")
	for _, arg := range os.Args[1:] {
		if strings.HasPrefix(arg, "-test.list=") {
			switch {
			case says("list") != "":
				fmt.Println(says("list"))
				return 1
			case strings.Contains(plan, "none"):
				names = []string{"no-test-here"}
			}
			fmt.Println(strings.Join(names, "\n") + "\na line that is no test name")
			return 0
		}
		if list, ok := strings.CutPrefix(arg, "-test.run="); ok {
			run = regexp.MustCompile(list)
		}
		if list, ok := strings.CutPrefix(arg, "-test.skip="); ok {
			skip = regexp.MustCompile(list)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		if !run.MatchString(name) || skip.MatchString(name) || name == says("lose") {
			continue
		}
		fmt.Printf("\x16=== RUN   %s\n", name)
		if name == says("fail") {
			fmt.Printf("\x16--- FAIL: %s (0.00s)\nFAIL\n", name)
			return 1
		}
		fmt.Printf("\x16--- PASS: %s (0.00s)\n", name)
	}
	fmt.Println("PASS")
	return 0
}

func TestABinaryRunsWholeOrInParts(t *testing.T) {
	frames := func(names ...string) string {
		var text strings.Builder
		for _, name := range names {
			fmt.Fprintf(&text, "\x16=== RUN   Test%s\n\x16--- PASS: Test%s (0.00s)\n", name, name)
		}
		return text.String() + "PASS\n"
	}
	const row, failed = "read\t/srv/part\t1\tnewfstatat(\"/srv/part\", read)\n", "\x16=== RUN   TestB\n\x16--- FAIL: TestB (0.00s)\nFAIL\n"
	parts := frames("A", "D") + frames("B", "E") + frames("C")
	inParts := map[string]string{}
	for _, part := range []string{"1", "2", "3", "list"} {
		inParts["internal%x#"+part+".tsv"] = row
	}
	for _, tc := range []struct {
		name, table, plan string
		jail              string // the jail tests written down for the run
		status            int
		stdout            string
		reach, errors     map[string]string
	}{
		{name: "split: each test once, the parts in order", table: "internal/x=3", stdout: parts, reach: inParts},
		{
			name: "more parts than tests", table: "internal/x=9",
			stdout: frames("A") + frames("B") + frames("C") + frames("D") + frames("E"),
			reach: map[string]string{
				"internal%x#1.tsv": row, "internal%x#2.tsv": row, "internal%x#3.tsv": row, "internal%x#4.tsv": row,
				"internal%x#5.tsv": row, "internal%x#list.tsv": row,
			},
		},
		{
			name: "a package the table does not name", table: "internal/y=3", stdout: frames("A", "B", "C", "D", "E"),
			reach: map[string]string{"internal%x.tsv": row},
		},
		{
			name: "a listed test no part started", table: "internal/x=3", plan: "lose=TestC", status: 2,
			stdout: frames("A", "D") + frames("B", "E") + frames(), reach: inParts,
			errors: map[string]string{"internal%x#lost": "internal/x: 1 listed test(s) ran in no part, first TestC\n"},
		},
		{
			name: "a failing part, the tests behind it no second error", table: "internal/x=3", plan: "fail=TestB", status: 1,
			stdout: frames("A", "D") + failed + frames("C"), reach: inParts,
		},
		{
			name: "a list run that fails", table: "internal/x=3", plan: "list=broken", status: 2,
			reach:  map[string]string{"internal%x#list.tsv": row},
			errors: map[string]string{"internal%x#names": "internal/x: its test list could not be read: broken\n"},
		},
		{
			name: "a list that names no test", table: "internal/x=3", plan: "none", status: 2,
			reach:  map[string]string{"internal%x#list.tsv": row},
			errors: map[string]string{"internal%x#names": "internal/x: its binary lists no unit test to split\n"},
		},
		{
			name: "split: the jail tests left out", table: "internal/x=3", jail: "{x}\tTestA\n{x}\tTestB\n{x}y\tTestC\n",
			stdout: frames("C") + frames("D") + frames("E"), reach: inParts,
		},
		{
			name: "whole: the jail tests skipped", jail: "{x}\tTestA\n{x}\tTestB\n", stdout: frames("C", "D", "E"),
			reach: map[string]string{"internal%x.tsv": row},
		},
		{
			name: "no jail test list", jail: "-", status: 2,
			errors: map[string]string{
				"internal%x": "read the jail tests' names: open {out}/jail-tests.tsv: no such file or directory\n",
			},
		},
		{
			name: "a malformed word for another package", table: "internal/y:3 internal/x=3", status: 2,
			errors: map[string]string{"internal%x": "UNIT_PROOF_SHARDS: internal/y:3 is no {package}={parts}\n"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newProofFixture(t)
			writeFixture(t, f.binary+".plan", tc.plan)
			writeFixture(t, f.out+"/jail-tests.tsv", strings.ReplaceAll(tc.jail, "{x}", f.checkout+"/pfm/internal/x"))
			if tc.jail == "-" {
				if err := os.Remove(f.out + "/jail-tests.tsv"); err != nil {
					t.Fatal(err)
				}
			}
			stdout, stderr, status := f.runTool(t, tc.table, "-test.v=test2json")
			if status != tc.status {
				t.Errorf("exit %d, want %d; stderr %s", status, tc.status, stderr)
			}
			expect(t, "stdout", stdout, tc.stdout)
			for dir, want := range map[string]map[string]string{"reach": tc.reach, "errors": tc.errors, "parts": nil} {
				got := map[string]string{}
				entries, err := os.ReadDir(f.out + "/" + dir)
				if err != nil && !errors.Is(err, unix.ENOENT) {
					t.Fatal(err)
				}
				for _, entry := range entries {
					got[entry.Name()] = strings.ReplaceAll(
						readFixture(t, f.out+"/"+dir+"/"+entry.Name()),
						f.out,
						"{out}",
					)
				}
				expect(t, dir, fmt.Sprintf("%q", got), fmt.Sprintf("%q", want))
			}
		})
	}
}
