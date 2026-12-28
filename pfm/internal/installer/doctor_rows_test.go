package installer

import (
	"bytes"
	"testing"
)

// TestDoctorRowsPrintsTheLevelOfEveryRowItCounts holds the door: one FAIL row a failure, one WARN row a warning, a
// message's own % verbs left as they are, and another check's counts taken over without a row.
func TestDoctorRowsPrintsTheLevelOfEveryRowItCounts(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	rows := doctorRows{w: &output}
	rows.fail("engine-sync", "%s", "agent-fit codex a: 100% unfit")
	rows.fail("rules", "state=CHECK-FAILED error=%v", "gone")
	rows.warn("registry", "DEAD %s", "/x")
	want := "doctor: engine-sync FAIL agent-fit codex a: 100% unfit\n" +
		"doctor: rules FAIL state=CHECK-FAILED error=gone\n" +
		"doctor: registry WARN DEAD /x\n"
	if output.String() != want || rows.failures != 2 || rows.warnings != 1 {
		t.Fatalf("failures=%d warnings=%d rows:\n%s\nwant 2, 1 and:\n%s", rows.failures, rows.warnings, &output, want)
	}
	rows.add(3, 4)
	if output.String() != want || rows.failures != 6 || rows.warnings != 4 {
		t.Fatalf("after add(3, 4): failures=%d warnings=%d rows:\n%s", rows.failures, rows.warnings, &output)
	}
}
