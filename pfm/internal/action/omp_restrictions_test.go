package action

import (
	"slices"
	"testing"
)

// Every flag that restricts an omp chat comes back with its value, however it was joined, and one that cannot is an
// error naming it.
func TestOMPKeptChoicesKeepsWhatRestrictsTheChat(t *testing.T) {
	_, _, kept, dropped, err := OMPKeptChoices([]string{
		"--approval-mode", "always-ask", "--max-cost=2.5", "--max-time", "1h", "--untrusted-project", "--no-tools",
		"--no-pty", "--", "--no-pty",
	})
	want := []string{
		"--approval-mode", "always-ask", "--max-cost", "2.5", "--max-time", "1h", "--untrusted-project", "--no-tools",
		"--no-pty",
	}
	if err != nil || !slices.Equal(kept, want) || len(dropped) != 0 {
		t.Errorf("kept %q, dropped %q, %v; want %q", kept, dropped, err, want)
	}
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"--approval-mode"}, "the saved launch restricts the chat by --approval-mode without its value"},
		{[]string{"--max-cost="}, "the saved launch restricts the chat by --max-cost without its value"},
		{[]string{"--no-tools=1"}, `the saved launch gives --no-tools a value omp does not take: "1"`},
	} {
		if _, _, _, _, err := OMPKeptChoices(test.args); err == nil || err.Error() != test.want {
			t.Errorf("%q: %v, want %q", test.args, err, test.want)
		}
	}
}

func TestCarryOMPRestrictions(t *testing.T) {
	saved := []string{"-e", "/old/omp.js", "--approval-mode", "always-ask", "--no-pty", "--model", "lab/one"}
	for _, test := range []struct{ args, want []string }{
		{
			[]string{"--resume", "a", "-e", "/x/omp.js"},
			[]string{"--resume", "a", "-e", "/x/omp.js", "--approval-mode", "always-ask", "--no-pty"},
		},
		{
			[]string{"--resume", "a", "--approval-mode=write", "--", "--no-pty"},
			[]string{"--resume", "a", "--approval-mode=write", "--no-pty", "--", "--no-pty"},
		},
	} {
		if got, err := CarryOMPRestrictions(saved, test.args); err != nil || !slices.Equal(got, test.want) {
			t.Errorf("CarryOMPRestrictions(%q) = %q, %v; want %q", test.args, got, err, test.want)
		}
	}
}
