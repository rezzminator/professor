package main

import (
	"bytes"
	"strings"
	"testing"
)

// TestRunHeadlessWatchRefusesBadTargetsAsUsage pins the refusals
// runHeadlessWatch owns before any poll, independent of any host door: no
// target at all, and a glob path.Match cannot parse.
func TestRunHeadlessWatchRefusesBadTargetsAsUsage(t *testing.T) {
	t.Parallel()
	for _, testCase := range []struct {
		name string
		args []string
		want string
	}{
		{"no target", nil, "usage: pfm chat watch"},
		{"no target with a flag", []string{"--transitions"}, "usage: pfm chat watch"},
		{"malformed glob", []string{"fine", "["}, `"["`},
		{"quiet-after without transitions", []string{"x", "--quiet-after", "600"}, "require --transitions"},
		{"negative quiet-after", []string{"x", "--transitions", "--quiet-after", "-1"}, "non-negative seconds"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			code := runHeadlessWatch(testCase.args, &stdout, &stderr)
			if code != 2 {
				t.Fatalf("runHeadlessWatch(%q) rc = %d, want 2", testCase.args, code)
			}
			if !strings.Contains(stderr.String(), testCase.want) || stdout.Len() != 0 {
				t.Fatalf(
					"stdout = %q stderr = %q, want stderr naming %q",
					stdout.String(),
					stderr.String(),
					testCase.want,
				)
			}
		})
	}
}

// TestWatchNoWorkingRequiresTransitionsAndAppearsInHelp: --no-working without
// --transitions is a usage error, and --help lists every flag with its own line,
// the --poll line stating the floor and the ten-second default a caller sizes
// its wait by.
func TestWatchNoWorkingRequiresTransitionsAndAppearsInHelp(t *testing.T) {
	const usage = "usage: pfm chat watch <target|glob>... [--transitions [--no-working] [--quiet-after SECS]] " +
		"[--idle-after SECS] [--on-idle CMD] [--on-exit CMD] [--once] [--poll SECS]"
	var stdout, stderr bytes.Buffer
	code := runHeadlessWatch([]string{"ghost", "--no-working"}, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "--no-working require --transitions") {
		t.Fatalf("without transitions: rc=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"chat", "watch", "--help"}, &stdout, &stderr)
	want := usage + "\n" +
		"  -idle-after int\n    \tseconds of idle before IDLE is emitted\n" +
		"  -no-working\n    \twith --transitions: omit WORKING lines and include the last answer on idle lines\n" +
		"  -on-exit string\n    \tshell command to run on EXIT or DEAD\n" +
		"  -on-idle string\n    \tshell command to run on IDLE\n" +
		"  -once\n    \tstop each target after its first IDLE\n" +
		"  -poll int\n    \tseconds between samples (minimum 10; a smaller value runs as 10) (default 10)\n" +
		"  -quiet-after int\n    \twith --transitions: seconds of unchanged transcript before QUIET\n" +
		"  -transitions\n    \tannounce every state change, after one SEEN snapshot per target\n"
	if got := stdout.String(); code != 0 || got != want || stderr.Len() != 0 {
		t.Fatalf("help: rc=%d output=%q, want rc 0 and %q", code, got, want)
	}
}
