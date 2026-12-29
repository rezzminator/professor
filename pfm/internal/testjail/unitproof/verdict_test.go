package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestVerdictOverARunsFiles(t *testing.T) {
	const (
		passes = `{"Action":"pass","Package":"` + modulePath + `/internal/x","Test":"TestPasses"}` + "\n"
		starts = `{"Action":"output","Package":"` + modulePath + `/internal/x","Test":"TestStarts/one","Output":"    x_test.go:5: UNIT-NET REFUSED start: /usr/bin/git status — fix it\n"}
{"Action":"fail","Package":"` + modulePath + `/internal/x","Test":"TestStarts/one"}
{"Action":"fail","Package":"` + modulePath + `/internal/x","Test":"TestStarts"}
{"Action":"fail","Package":"` + modulePath + `/internal/x"}` + "\n"
		noTmux = `{"Action":"output","Package":"` + modulePath + `/internal/x","Test":"TestSkips","Output":"    x_test.go:9: tmux is not installed\n"}
{"Action":"skip","Package":"` + modulePath + `/internal/x","Test":"TestSkips"}` + "\n"
		macSkip = `{"Action":"output","Package":"` + modulePath + `/internal/x","Test":"TestMac","Output":"    x_test.go:9: macOS alone\n"}
{"Action":"skip","Package":"` + modulePath + `/internal/x","Test":"TestMac"}` + "\n"
		panics = `{"Action":"output","Package":"` + modulePath + `/internal/y","Output":"panic: at init\n"}
{"Action":"fail","Package":"` + modulePath + `/internal/y"}` + "\n"
		line = "UNIT-PROOF %s · syscalls traced · {out}\n"
		none = "reach 0 rows (0 exec · 0 read · 0 write · 0 socket · 0 tripwire)"
	)
	last := func(word, tests, reach string) string { return fmt.Sprintf(line, word+" · tests "+tests+" · "+reach) }
	empty := map[string]string{"reach/internal%x.tsv": ""}
	for _, tc := range []struct {
		name, events  string
		files         map[string]string
		untraced      bool
		exit          int
		report        string
		reach, causes string
	}{
		{name: "nothing failed and nothing was reached", events: passes, files: empty, report: last("PASS", "1 pass 0 fail 0 skip", none)},
		{
			name: "a skip that names no tool passes", events: passes + macSkip, files: empty,
			report: last("PASS", "1 pass 0 fail 1 skip", none),
			causes: "skip:macOS alone\tinternal/x\tTestMac\tx_test.go:9: macOS alone\nskip:macOS alone\t1\n",
		},
		{
			name: "one reach row alone fails", events: passes, files: map[string]string{"reach/internal%x.tsv": "read\t/a\t1\topen\n"},
			exit: 1, report: "read /a ×1 (internal/x)\n" +
				last("FAIL", "1 pass 0 fail 0 skip", "reach 1 rows (0 exec · 1 read · 0 write · 0 socket · 0 tripwire)"),
			reach: "internal/x\tread\t/a\t1\topen\n",
		},
		{
			name: "a skip that names a missing tool alone fails", events: noTmux, files: empty,
			exit: 1, report: last("FAIL", "0 pass 0 fail 1 skip", none),
			causes: "skip:tmux is not installed\tinternal/x\tTestSkips\tx_test.go:9: tmux is not installed\nskip:tmux is not installed\t1\n",
		},
		{
			name: "a failing test, a package that failed with none, parts added up, tripwires", events: passes + starts + panics,
			files: map[string]string{
				"reach/internal%x#1.tsv": "exec\tgit status\t2\tfirst\nread\t/a\t1\topen\n", "reach/internal%x#2.tsv": "read\t/a\t3\tstat\n",
				"reach/..tsv": "socket\t@s\t1\tbind\n", "tripwire.log": "git\tstatus\ngit\tstatus\n",
			},
			exit: 1, report: "socket @s ×1 (.)\nexec git status ×2 (internal/x)\nread /a ×4 (internal/x)\ntripwire git status ×2 (-)\n" +
				"--- FAIL internal/x TestStarts\n    x_test.go:5: UNIT-NET REFUSED start: /usr/bin/git status — fix it\n" +
				"--- FAIL internal/y (package)\n    panic: at init\n" +
				last("FAIL", "1 pass 2 fail 0 skip", "reach 4 rows (1 exec · 1 read · 0 write · 1 socket · 1 tripwire)"),
			reach: ".\tsocket\t@s\t1\tbind\ninternal/x\texec\tgit status\t2\tfirst\ninternal/x\tread\t/a\t4\topen\n-\ttripwire\tgit status\t2\tgit status\n",
			causes: "start:git\tinternal/x\tTestStarts\tx_test.go:5: UNIT-NET REFUSED start: /usr/bin/git status — fix it\n" +
				"unclassified\tinternal/y\t(package)\tpanic: at init\nstart:git\t1\nunclassified\t1\n",
		},
		{
			name: "a wrapper's error is never a pass", events: passes,
			files: map[string]string{"reach/internal%x.tsv": "", "errors/internal%bad": "internal/bad: 2 calls could not be judged\n"},
			exit:  2, report: "UNIT-PROOF ERROR internal/bad: 2 calls could not be judged\n" + last("ERROR", "1 pass 0 fail 0 skip", none),
		},
		{
			name: "no traced binary", events: passes,
			exit: 2, report: "UNIT-PROOF ERROR no traced binary: {out}/reach holds no judged one\n" + last("ERROR", "1 pass 0 fail 0 skip", none),
		},
		{
			name: "no test event", files: empty,
			exit: 2, report: "UNIT-PROOF ERROR no test event in {out}/tests.json\n" + last("ERROR", "0 pass 0 fail 0 skip", none),
		},
		{
			name: "a platform that traces nothing says so", events: passes, untraced: true,
			report: "UNIT-PROOF PASS · tests 1 pass 0 fail 0 skip · " + none + " · syscalls not traced (" + platform + ") · {out}\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := t.TempDir()
			writeFixture(t, out+"/tests.json", tc.events)
			for name, body := range tc.files {
				writeFixture(t, out+"/"+name, body)
			}
			v, err := readVerdict(out, !tc.untraced)
			if err != nil {
				t.Fatal(err)
			}
			if v.exit() != tc.exit {
				t.Errorf("exit %d, want %d", v.exit(), tc.exit)
			}
			expect(t, "report", v.report(), strings.ReplaceAll(tc.report, "{out}", out))
			expect(t, "reach.tsv", readFixture(t, out+"/reach.tsv"), tc.reach)
			expect(t, "causes.tsv", readFixture(t, out+"/causes.tsv"), tc.causes)
		})
	}
}

// A long failure prints its first 40 reach rows and 60 failing tests, each by its first 3 lines, and counts the rest.
func TestALongFailureIsCut(t *testing.T) {
	out := t.TempDir()
	var events, rows, want strings.Builder
	for i := range 61 {
		for _, output := range []string{`one\n`, `two\n`, `three\n`, `four\n`} {
			fmt.Fprintf(&events, `{"Action":"output","Package":"p","Test":"Test%02d","Output":"%s"}`+"\n", i, output)
		}
		fmt.Fprintf(&events, `{"Action":"fail","Package":"p","Test":"Test%02d"}`+"\n", i)
	}
	for i := range 41 {
		fmt.Fprintf(&rows, "read\t/a%02d\t1\topen\n", i)
		if i < 40 {
			fmt.Fprintf(&want, "read /a%02d ×1 (p)\n", i)
		}
	}
	want.WriteString("… 1 more reach rows in " + out + "/reach.tsv\n")
	for i := range 60 {
		fmt.Fprintf(&want, "--- FAIL p Test%02d\n    one\n    two\n    three\n", i)
	}
	want.WriteString(
		"… 1 more failing tests in " + out + "/causes.tsv\nUNIT-PROOF FAIL · tests 0 pass 61 fail 0 skip · " +
			"reach 41 rows (0 exec · 41 read · 0 write · 0 socket · 0 tripwire) · syscalls traced · " + out + "\n",
	)
	writeFixture(t, out+"/tests.json", events.String())
	writeFixture(t, out+"/reach/p.tsv", rows.String())
	v, err := readVerdict(out, true)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "report", v.report(), want.String())
}

func TestAReachFileThatCannotBeReadIsAnError(t *testing.T) {
	for _, tc := range []struct{ row, want string }{
		{"read\t/a\t1\n", "a reach row of x.tsv has 3 cells: read\t/a\t1\n"},
		{"read\t/a\tmany\topen\n", `a reach row of x.tsv: strconv.Atoi: parsing "many": invalid syntax`},
	} {
		out := t.TempDir()
		writeFixture(t, out+"/tests.json", "")
		writeFixture(t, out+"/reach/x.tsv", tc.row)
		if _, err := readVerdict(out, true); err == nil || err.Error() != tc.want {
			t.Errorf("row %q: error %v, want %s", tc.row, err, tc.want)
		}
	}
}
