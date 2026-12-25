package main

import "testing"

func TestCauseOfAFailureOrSkip(t *testing.T) {
	for _, tc := range []struct {
		action, cause, evidence string
		output                  []string
	}{
		{
			"fail", "start:git", "x_test.go:5: UNIT-NET REFUSED start: /usr/bin/git status — fix it",
			[]string{"=== RUN   TestX\n", "    first line\n", "    x_test.go:5: UNIT-NET REFUSED start: /usr/bin/git status — fix it\n"},
		},
		{"fail", "lookup:tmux", "UNIT-NET REFUSED lookup: tmux", []string{"UNIT-PROOF TRIPWIRE git\n", "UNIT-NET REFUSED lookup: tmux\n"}},
		{"fail", "tripwire:git", "UNIT-PROOF TRIPWIRE git status", []string{"open /t/u1/PATH/x\n", "UNIT-PROOF TRIPWIRE git status\n"}},
		{"fail", "net-dir:XDG_STATE_HOME", "open /tmp/u12/XDG_STATE_HOME/pfm: no", []string{"open /tmp/u12/XDG_STATE_HOME/pfm: no\n"}},
		{"skip", "skip:git is not installed", "x_test.go:9: git is not installed", []string{"    x_test.go:9: git is not installed\n"}},
		{"skip", "skip:", "", nil},
		{"fail", "unclassified", "x_test.go:3: got 1", []string{"--- FAIL: TestX (0.00s)\n", "\n", "    x_test.go:3: got 1\n", "FAIL\n"}},
		{"fail", "unclassified", "", []string{"FAIL\tpkg\t0.1s\n", "PASS\n"}},
	} {
		cause, evidence := causeOf(tc.output, tc.action)
		if cause != tc.cause || evidence != tc.evidence {
			t.Errorf(
				"causeOf(%q, %s) = %q, %q; want %q, %q",
				tc.output,
				tc.action,
				cause,
				evidence,
				tc.cause,
				tc.evidence,
			)
		}
	}
}
