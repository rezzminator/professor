package paths

import "testing"

// TestProfessorReloadSignal pins the file the professor plugin watches
// (reloadSignalPath in its src/reload.ts): a different path reloads no chat.
func TestProfessorReloadSignal(t *testing.T) {
	if got, want := ProfessorReloadSignal("/home/tester"), "/home/tester/.local/state/professor/reload.json"; got != want {
		t.Fatalf("ProfessorReloadSignal = %q, want %q", got, want)
	}
}
