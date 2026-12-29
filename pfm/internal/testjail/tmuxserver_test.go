package testjail_test

import (
	"fmt"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// TestMachineHelpersFailAUnitTest: TmuxServer ends a test of the unit tier at once with the named
// refusal and opens no allowance, and PTYCommand hands back the refusal and no command; in the
// machine tier both serve the test.
func TestMachineHelpersFailAUnitTest(t *testing.T) {
	const fixes = " — a unit test starts no process: fake it at the caller's runner seam (deps.FakeRunner), or move the" +
		" test to a _jail_test.go file"
	want := "tmux: message \"UNIT-NET REFUSED start: tmux (testjail.TmuxServer)" + fixes + "\" returned false allowed false\n" +
		"pty: command false error UNIT-NET REFUSED start: script (testjail.PTYCommand)" + fixes
	if !testjail.UnitNetArmed() {
		want = "tmux: message \"\" returned true allowed true\npty: command true error <nil>"
	}
	got := ""
	t.Run("helpers", func(t *testing.T) {
		recorder := &fatalRecorder{TB: t}
		returned, done := false, make(chan struct{})
		go func() {
			defer close(done)
			testjail.TmuxServer(recorder)
			returned = true
		}()
		<-done
		got = fmt.Sprintf(
			"tmux: message %q returned %v allowed %v\n",
			recorder.message,
			returned,
			deps.AllowedInTest("tmux"),
		)
		command, err := testjail.PTYCommand("cat")
		got += fmt.Sprintf("pty: command %v error %v", command != nil, err)
	})
	if got != want {
		t.Fatalf("machine helpers:\n got %s\nwant %s", got, want)
	}
}
