package paths

import "testing"

// TestProfessorReloadSignal pins the file the professor plugin watches
// (reloadSignalPath in its src/reload.ts): a different path reloads no chat.
func TestProfessorReloadSignal(t *testing.T) {
	want := "/home/tester/.local/state/professor/reload.json"
	if got := ProfessorReloadSignal("/home/tester"); got != want {
		t.Fatalf("ProfessorReloadSignal = %q, want %q", got, want)
	}
}
