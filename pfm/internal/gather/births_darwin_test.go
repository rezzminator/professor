//go:build darwin

package gather

import "testing"

func TestDarwinTellsNoBirths(t *testing.T) {
	var births Births
	for look := range 4 {
		if pids, known, err := births.Look(); len(pids) != 0 || known || err != nil {
			t.Fatalf("look %d = %d pids, known %t, %v", look, len(pids), known, err)
		}
	}
}
